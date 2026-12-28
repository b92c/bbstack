package dream

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/b92c/bbstack/internal/storage"
)

const defaultCodeReviewSkillTemplate = `---
schema_version: 2
id: code-review
name: Engineering Code Review
priority: 85
roles: [code-review]
match:
  intents: ["review", "pr", "diff", "refactor"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Prioritize correctness, edge-case guards, concurrency safety, and clear error propagation.
- Flag duplicated logic, silent error swallowing, and missing tests for failure paths.

<!-- L2: FULL -->
## Code Review Checklist
1. Correctness and invariants first; style second.
2. Check boundary conditions, nil/empty inputs, timeouts, and resource cleanup.
3. Verify security: injection, path traversal, secret exposure, and authz checks.
`

type PromotionProposal struct {
	ProposalID      string `json:"proposal_id"`
	LearningID      string `json:"learning_id"`
	TargetSkillPath string `json:"target_skill_path"`
	ProposedDiff    string `json:"proposed_diff"`
	Rationale       string `json:"rationale"`
	Status          string `json:"status"`
}

// StagePromotionProposals creates pending proposals (capped at 5/week) targeting the profile's own skills directory.
func StagePromotionProposals(ctx context.Context, h *profile.Handle, st *storage.Store) (int, error) {
	if h == nil || h.IsQuarantined() {
		return 0, fmt.Errorf("promotion staging refused: profile is quarantined")
	}

	weekAgo := time.Now().UTC().Add(-7 * 24 * time.Hour).Format(time.RFC3339)
	var recentCount int
	if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM promotion_proposals WHERE created_at >= ?`, weekAgo).Scan(&recentCount); err != nil {
		return 0, err
	}
	remainingCap := 5 - recentCount
	if remainingCap <= 0 {
		return 0, nil
	}

	rows, err := st.Reader().QueryContext(ctx, `
		SELECT l.learning_id, l.kind, l.title, l.content, l.score, l.confidence
		FROM learnings l
		WHERE l.status IN ('verified', 'promotion_pending')
		  AND l.score >= 85.0
		  AND l.confidence >= 0.75
		  AND l.negative_evidence = 0
		  AND NOT EXISTS (
		      SELECT 1 FROM promotion_proposals p WHERE p.learning_id = l.learning_id
		  )
		ORDER BY l.score DESC, l.updated_at DESC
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
		if len(cands) >= remainingCap {
			break
		}
		var c candidate
		if err := rows.Scan(&c.id, &c.kind, &c.title, &c.content, &c.score, &c.conf); err == nil {
			stats, sErr := st.GetLearningEvidenceStats(ctx, c.id)
			if sErr == nil && stats.DistinctSessions >= 3 && stats.DistinctDays >= 2 {
				cands = append(cands, c)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(cands) == 0 {
		return 0, nil
	}

	targetSkill := filepath.Join(h.Paths().ProfileSkillsDir(h.Name()), "code-review", "SKILL.md")
	if err := bootstrapProfileCodeReviewSkill(h, targetSkill); err != nil {
		return 0, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	staged := 0

	_ = st.WithWriteTx(ctx, func(tx *sql.Tx) error {
		for _, c := range cands {
			propID := fmt.Sprintf("prop-%s", c.id)
			rawEntry := fmt.Sprintf("- **[%s]** %s: %s", c.kind, c.title, c.content)
			rawLines := strings.Split(rawEntry, "\n")
			diffLines := make([]string, 0, len(rawLines))
			for _, l := range rawLines {
				diffLines = append(diffLines, "+"+l)
			}
			diff := fmt.Sprintf("--- a/%s\n+++ b/%s\n@@ -1,1 +1,%d @@\n%s",
				targetSkill, targetSkill, len(diffLines)+1, strings.Join(diffLines, "\n"))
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

func bootstrapProfileCodeReviewSkill(h *profile.Handle, targetSkill string) error {
	if err := os.MkdirAll(filepath.Dir(targetSkill), 0o700); err != nil {
		return err
	}
	realTarget, err := validateSkillTargetPath(h, targetSkill)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(realTarget); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}

	content := []byte(defaultCodeReviewSkillTemplate)
	globalSkill := filepath.Join(h.Paths().SkillsDir(), "code-review", "SKILL.md")
	if f, _, openErr := dlp.OpenRegularNoFollow(globalSkill); openErr == nil {
		raw, readErr := io.ReadAll(io.LimitReader(f, 256<<10))
		_ = f.Close()
		if readErr == nil {
			if sk, parseErr := skills.ParseAndValidate(realTarget, raw, "profile"); parseErr == nil && !sk.Meta.Locked {
				content = raw
			}
		}
	}
	return writeAtomicFile(realTarget, content)
}

// ApplyPromotion validates target path containment and the patched SKILL.md in memory before atomic write (Guardrail 9).
func ApplyPromotion(ctx context.Context, h *profile.Handle, st *storage.Store, prop PromotionProposal) error {
	if h == nil || h.IsQuarantined() {
		return fmt.Errorf("promotion refused: profile is quarantined")
	}
	realTarget, err := validateSkillTargetPath(h, prop.TargetSkillPath)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(realTarget)
	if err != nil {
		return fmt.Errorf("read target skill %s: %w", realTarget, err)
	}
	existingSkill, err := skills.ParseAndValidate(realTarget, raw, "profile")
	if err != nil {
		return fmt.Errorf("existing SKILL.md invalid: %w", err)
	}
	if existingSkill.Meta.Locked {
		return fmt.Errorf("promotion refused: target skill %q is locked", existingSkill.Meta.ID)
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
	if _, err := skills.ParseAndValidate(realTarget, []byte(patched), "profile"); err != nil {
		return fmt.Errorf("patched SKILL.md failed validation: %w", err)
	}

	bakPath := realTarget + ".bak"
	if info, err := os.Lstat(bakPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("backup path %q must not be a symlink", bakPath)
	}
	if err := writeAtomicFile(bakPath, raw); err != nil {
		return err
	}
	if err := writeAtomicFile(realTarget, []byte(patched)); err != nil {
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

func writeAtomicFile(target string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(target), ".tmp-skill-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, target)
}

func validateSkillTargetPath(h *profile.Handle, target string) (string, error) {
	cleanTarget := filepath.Clean(target)
	if info, err := os.Lstat(cleanTarget); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("target skill path %q must not be a symlink", target)
		}
	}
	if realTarget, err := filepath.EvalSymlinks(cleanTarget); err == nil {
		cleanTarget = realTarget
	} else if realDir, err := filepath.EvalSymlinks(filepath.Dir(cleanTarget)); err == nil {
		cleanTarget = filepath.Join(realDir, filepath.Base(cleanTarget))
	}
	if filepath.Base(cleanTarget) != "SKILL.md" {
		return "", fmt.Errorf("invalid target skill filename %q (must be SKILL.md)", target)
	}
	profileRoot := filepath.Clean(h.Paths().ProfileSkillsDir(h.Name()))
	if realRoot, err := filepath.EvalSymlinks(profileRoot); err == nil {
		profileRoot = realRoot
	}
	if !strings.HasPrefix(cleanTarget, profileRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("target skill path %q escapes profile skills directory %q", target, profileRoot)
	}
	return cleanTarget, nil
}
