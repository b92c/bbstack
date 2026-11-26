package dream

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/b92c/bbstack/internal/storage"
)

type PromotionProposal struct {
	ProposalID      string `json:"proposal_id"`
	LearningID      string `json:"learning_id"`
	TargetSkillPath string `json:"target_skill_path"`
	ProposedDiff    string `json:"proposed_diff"`
	Rationale       string `json:"rationale"`
	Status          string `json:"status"`
}

// StagePromotionProposals creates pending proposals (capped at 5/week) without modifying any SKILL.md on disk.
func StagePromotionProposals(ctx context.Context, h *profile.Handle, st *storage.Store) (int, error) {
	rows, err := st.Reader().QueryContext(ctx, `
		SELECT learning_id, kind, title, content, score, confidence
		FROM learnings
		WHERE status = 'verified' AND score >= 85.0 AND confidence >= 0.75 AND negative_evidence = 0
		LIMIT 5
	`)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()

	type candidate struct {
		id, kind, title, content string
		score, conf              float64
	}
	var cands []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.kind, &c.title, &c.content, &c.score, &c.conf); err == nil {
			cands = append(cands, c)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(cands) == 0 {
		return 0, nil
	}

	targetSkill := filepath.Join(h.Paths().SkillsDir(), "code-review", "SKILL.md")
	now := time.Now().UTC().Format(time.RFC3339)
	staged := 0

	_ = st.WithWriteTx(ctx, func(tx *sql.Tx) error {
		for _, c := range cands {
			propID := fmt.Sprintf("prop-%s", c.id)
			diff := fmt.Sprintf("--- a/%s\n+++ b/%s\n@@ -1,1 +1,2 @@\n+- **[%s]** %s: %s",
				targetSkill, targetSkill, c.kind, c.title, c.content)
			rationale := fmt.Sprintf("score=%.1f confidence=%.2f", c.score, c.conf)
			res, err := tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO promotion_proposals(proposal_id, learning_id, target_skill_path, proposed_diff, rationale, status, created_at)
				VALUES(?, ?, ?, ?, ?, 'pending', ?)
			`, propID, c.id, targetSkill, diff, rationale, now)
			if err == nil {
				if n, _ := res.RowsAffected(); n > 0 {
					_, _ = tx.ExecContext(ctx, `UPDATE learnings SET status = 'promotion_pending', updated_at = ? WHERE learning_id = ?`, now, c.id)
					staged++
				}
			}
		}
		return nil
	})
	return staged, nil
}

// ApplyPromotion validates the patched SKILL.md in memory before atomic write (Guardrail 9).
func ApplyPromotion(ctx context.Context, st *storage.Store, prop PromotionProposal) error {
	raw, err := os.ReadFile(prop.TargetSkillPath)
	if err != nil {
		return fmt.Errorf("read target skill %s: %w", prop.TargetSkillPath, err)
	}

	// Extract added lines from unified diff
	var added []string
	for _, line := range strings.Split(prop.ProposedDiff, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			added = append(added, strings.TrimPrefix(line, "+"))
		}
	}
	if len(added) == 0 {
		return fmt.Errorf("no additions found in proposal diff")
	}

	patched := strings.TrimRight(string(raw), "\n") + "\n" + strings.Join(added, "\n") + "\n"

	// Validate in memory before touching disk!
	if _, err := skills.ParseAndValidate(prop.TargetSkillPath, []byte(patched), "global"); err != nil {
		return fmt.Errorf("patched SKILL.md failed validation: %w", err)
	}

	bakPath := prop.TargetSkillPath + ".bak"
	if err := os.WriteFile(bakPath, raw, 0o600); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(prop.TargetSkillPath), ".tmp-skill-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.WriteString(patched); err != nil {
		_ = tmp.Close()
		return err
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, prop.TargetSkillPath); err != nil {
		return err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	return st.WithWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE promotion_proposals SET status = 'approved', reviewed_at = ? WHERE proposal_id = ?`, now, prop.ProposalID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE learnings SET status = 'promoted', updated_at = ? WHERE learning_id = ?`, now, prop.LearningID)
		return err
	})
}
