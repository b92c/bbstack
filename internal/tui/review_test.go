package tui

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/dream"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
	tea "github.com/charmbracelet/bubbletea"
)

func TestReviewModel_ViewStripsANSIAndControlSequences(t *testing.T) {
	m := ReviewModel{
		proposals: []dream.PromotionProposal{
			{
				ProposalID:      "prop-1",
				TargetSkillPath: "/tmp/skills/code-review/SKILL.md\x1b[2J",
				Rationale:       "score=90\x1b]52;c;ZXZpbA==\x07",
				ProposedDiff:    "+good line\r\x1b[1A\x1b[2K+evil hidden line",
			},
		},
	}
	view := m.View()
	if strings.Contains(view, "\x1b") || strings.Contains(view, "\r") || strings.Contains(view, "\x07") {
		t.Fatalf("expected ANSI/OSC/CR control sequences stripped from View, got %q", view)
	}
	if !strings.Contains(view, "+good line+evil hidden line") {
		t.Fatalf("expected visible diff text preserved cleanly, got %q", view)
	}
}

func TestReviewModel_RequiresConfirmAndRejectRestoresVerified(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match.Paths = []string{tmp + "/**"}
	_ = config.SaveProfile(paths, pCfg)

	res, _ := profile.NewResolver(paths, g)
	h, _ := res.Resolve("personal", repo.Identity{RepoID: "rev-1", RootPath: tmp})
	st, err := storage.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	skillDir := filepath.Join(paths.ProfileSkillsDir("personal"), "code-review")
	_ = os.MkdirAll(skillDir, 0o700)
	skillPath := filepath.Join(skillDir, "SKILL.md")
	_ = os.WriteFile(skillPath, []byte("---\nschema_version: 2\nid: code-review\nname: CR\n---\n<!-- L1: SUMMARY -->\nCheck.\n<!-- L2: FULL -->\n- Rule\n"), 0o600)

	lrn1, _ := st.SaveLearning(ctx, storage.Learning{
		Scope: "profile", Kind: "rule", Title: "Rule 1", Content: "Content 1",
		Status: "promotion_pending", Score: 90, Confidence: 0.9,
	})
	lrn2, _ := st.SaveLearning(ctx, storage.Learning{
		Scope: "profile", Kind: "rule", Title: "Rule 2", Content: "Content 2",
		Status: "promotion_pending", Score: 88, Confidence: 0.9,
	})
	now := time.Now().UTC().Format(time.RFC3339)
	_ = st.WithWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO promotion_proposals(proposal_id, learning_id, target_skill_path, proposed_diff, rationale, status, created_at)
			VALUES
				('prop-r1', ?, ?, '+- Rule 1', 'score=90', 'pending', ?),
				('prop-a2', ?, ?, '+- Rule 2', 'score=88', 'pending', ?)
		`, lrn1.LearningID, skillPath, now, lrn2.LearningID, skillPath, now)
		return err
	})

	props, err := dream.LoadPendingProposals(ctx, st, "rev-1")
	if err != nil || len(props) != 2 {
		t.Fatalf("LoadPendingProposals: len=%d err=%v", len(props), err)
	}

	m := ReviewModel{ctx: ctx, handle: h, store: st, proposals: props}

	// Single 'r' must prompt for [y/N] confirmation, not reject immediately
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	m = next.(ReviewModel)
	if !strings.Contains(m.View(), "[y/N]") {
		t.Fatalf("expected [y/N] confirm on 'r', got:\n%s", m.View())
	}
	// Confirm 'n' cancels
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	m = next.(ReviewModel)
	if m.idx != 0 {
		t.Fatalf("expected cancel to stay on idx 0, got %d", m.idx)
	}

	// 'r' + 'y' rejects prop-r1 and restores lrn1.status = 'verified'
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	m = next.(ReviewModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	m = next.(ReviewModel)
	if m.idx != 1 {
		t.Fatalf("expected idx=1 after confirmed reject, got %d (status=%q)", m.idx, m.statusMsg)
	}
	gotL1, _ := st.GetLearning(ctx, lrn1.LearningID)
	if gotL1.Status != "verified" {
		t.Fatalf("expected rejected proposal to restore learning status to 'verified', got %q", gotL1.Status)
	}

	// Single 'a' must prompt for [y/N] confirmation, not patch immediately
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	m = next.(ReviewModel)
	if !strings.Contains(m.View(), "[y/N]") {
		t.Fatalf("expected [y/N] confirm on 'a', got:\n%s", m.View())
	}
	rawBefore, _ := os.ReadFile(skillPath)
	if strings.Contains(string(rawBefore), "Rule 2") {
		t.Fatal("single 'a' without 'y' must not patch SKILL.md")
	}

	// Confirm 'y' patches SKILL.md and finishes
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	m = next.(ReviewModel)
	if !m.done {
		t.Fatal("expected ReviewModel done after last proposal approved")
	}
	rawAfter, _ := os.ReadFile(skillPath)
	if !strings.Contains(string(rawAfter), "Rule 2") {
		t.Fatalf("expected SKILL.md patched after 'a'+'y', got:\n%s", string(rawAfter))
	}
}
