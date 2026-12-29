package tui

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
	tea "github.com/charmbracelet/bubbletea"
)

type dashboardFixture struct {
	paths    config.Paths
	resolver *profile.Resolver
	repoDir  string
	repoID   repo.Identity
	handle   *profile.Handle
}

func setupDashboardFixture(t *testing.T, profileName string) dashboardFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("BBSTACK_HOME", home)
	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureLayout(); err != nil {
		t.Fatal(err)
	}

	repoDir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	g := config.GlobalConfig{
		Version:         1,
		UnmatchedPolicy: "quarantine",
		Profiles:        []string{profileName},
	}
	if err := config.SaveGlobal(paths, g); err != nil {
		t.Fatal(err)
	}
	pCfg := config.DefaultProfileConfig(profileName)
	pCfg.Match.Paths = []string{repoDir + "/**"}
	pCfg.Context.Embeddings = "disabled"
	if err := config.SaveProfile(paths, pCfg); err != nil {
		t.Fatal(err)
	}

	res, err := profile.NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}
	id, err := repo.ResolveIdentity(context.Background(), repoDir)
	if err != nil {
		t.Fatal(err)
	}
	h, err := res.Resolve("", id)
	if err != nil {
		t.Fatal(err)
	}
	return dashboardFixture{
		paths:    paths,
		resolver: res,
		repoDir:  repoDir,
		repoID:   id,
		handle:   h,
	}
}

func keyStr(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "shift+tab":
		return tea.KeyMsg{Type: tea.KeyShiftTab}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "backspace":
		return tea.KeyMsg{Type: tea.KeyBackspace}
	case " ":
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	default:
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
}

func sendKey(m DashboardModel, key string) (DashboardModel, tea.Cmd) {
	next, cmd := m.Update(keyStr(key))
	return next.(DashboardModel), cmd
}

func TestDashboard_OverviewAndMissingDBDoesNotCreateDB(t *testing.T) {
	fx := setupDashboardFixture(t, "personal")
	m := NewDashboardModel(context.Background(), fx.handle, fx.repoID, fx.repoDir, nil)

	if _, err := os.Stat(fx.handle.DBPath()); !os.IsNotExist(err) {
		t.Fatalf("expected missing memory.db not to be created by dashboard, statErr=%v", err)
	}

	view := m.View()
	for _, want := range []string{"personal", fx.repoID.RepoID, "go", "Token Budget Breakdown", "[1-6] Tab"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in Overview view:\n%s", want, view)
		}
	}

	// Tab & Shift+Tab navigation across all 6 tabs
	for i := 1; i <= 5; i++ {
		m, _ = sendKey(m, "tab")
		if m.ActiveTab() != DashboardTab(i) {
			t.Fatalf("expected tab %d, got %d", i, m.ActiveTab())
		}
	}
	m, _ = sendKey(m, "tab")
	if m.ActiveTab() != TabOverview {
		t.Fatalf("expected wrap to TabOverview, got %d", m.ActiveTab())
	}
	m, _ = sendKey(m, "shift+tab")
	if m.ActiveTab() != TabAudit {
		t.Fatalf("expected shift+tab to TabAudit, got %d", m.ActiveTab())
	}
}

func TestDashboard_MemoriesFilterInspectPinAndForgetConfirm(t *testing.T) {
	ctx := context.Background()
	fx := setupDashboardFixture(t, "personal")
	st, err := storage.Open(fx.handle)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	l1, err := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: fx.repoID.RepoID, Kind: "rule",
		Title: "Use BEGIN IMMEDIATE", Content: "Always start SQLite write tx with IMMEDIATE.",
		Tags: []string{"sqlite"}, Status: "verified", Pinned: false, Score: 80, Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	l2, err := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: fx.repoID.RepoID, Kind: "pitfall",
		Title: "Avoid global mutable state", Content: "Pass dependencies explicitly.",
		Tags: []string{"go"}, Status: "verified", Pinned: false, Score: 70, Confidence: 0.85,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Another repo's learning must never appear
	lOther, err := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: "other-repo-id", Kind: "rule",
		Title: "Secret other repo rule", Content: "Should not leak.",
		Status: "verified", Pinned: true, Score: 99, Confidence: 0.99,
	})
	if err != nil {
		t.Fatal(err)
	}

	m := NewDashboardModel(ctx, fx.handle, fx.repoID, fx.repoDir, st)
	m, _ = sendKey(m, "2")
	if m.ActiveTab() != TabMemories {
		t.Fatalf("expected TabMemories, got %d", m.ActiveTab())
	}
	view := m.View()
	if !strings.Contains(view, l1.LearningID) || !strings.Contains(view, l2.LearningID) {
		t.Fatalf("expected both repo memories in view:\n%s", view)
	}
	if strings.Contains(view, lOther.LearningID) {
		t.Fatalf("other repo learning leaked into Memories view:\n%s", view)
	}

	// Filter with /
	m, _ = sendKey(m, "/")
	for _, ch := range []string{"m", "u", "t", "a", "b", "l", "e"} {
		m, _ = sendKey(m, ch)
	}
	m, _ = sendKey(m, "enter")
	view = m.View()
	if !strings.Contains(view, l2.LearningID) || strings.Contains(view, l1.LearningID) {
		t.Fatalf("expected filter 'mutable' to isolate %s, got:\n%s", l2.LearningID, view)
	}

	// Inspect toggle (enter)
	m, _ = sendKey(m, "enter")
	if !strings.Contains(m.View(), "Pass dependencies explicitly.") {
		t.Fatalf("expected inspect detail content in view:\n%s", m.View())
	}

	// Pin toggle (p)
	m, _ = sendKey(m, "p")
	gotL2, err := st.GetLearning(ctx, l2.LearningID)
	if err != nil || !gotL2.Pinned {
		t.Fatalf("expected %s to be pinned in DB, got pinned=%v err=%v", l2.LearningID, gotL2.Pinned, err)
	}

	// Forget with confirmation modal: 'n' cancels, 'y' deletes
	m, _ = sendKey(m, "f")
	if !strings.Contains(m.View(), "[y/N]") {
		t.Fatalf("expected y/N confirmation modal, got:\n%s", m.View())
	}
	m, _ = sendKey(m, "n")
	stillThere, err := st.GetLearning(ctx, l2.LearningID)
	if err != nil || stillThere.Status == "rejected" {
		t.Fatalf("expected cancel 'n' to preserve learning, got %+v err=%v", stillThere, err)
	}

	m, _ = sendKey(m, "f")
	m, _ = sendKey(m, "y")
	deleted, err := st.GetLearning(ctx, l2.LearningID)
	if err != nil || deleted.Status != "rejected" {
		t.Fatalf("expected confirmed forget 'y' to reject learning, got status=%q err=%v", deleted.Status, err)
	}
	if len(m.filteredMemories) != 0 || strings.Contains(m.View(), l2.Title) || !strings.Contains(m.View(), "No matching memories") {
		t.Fatalf("expected forgotten learning %s to disappear from active list:\n%s", l2.LearningID, m.View())
	}
}

func TestDashboard_SkillsRouteScoreLintAndL1L2Toggle(t *testing.T) {
	fx := setupDashboardFixture(t, "personal")
	skillDir := filepath.Join(fx.paths.SkillsDir(), "go-skill")
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	skillMD := `---
schema_version: 2
id: go-skill
name: Go Skill
priority: 90
match:
  files: ["go.mod"]
composition:
  requires: ["missing-dep"]
budget:
  summary_max_tokens: 100
  full_max_tokens: 500
---

<!-- L1: SUMMARY -->
L1 compact guidance for Go.

<!-- L2: FULL -->
L2 deep detailed rules for Go concurrency and error handling.
`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0o600); err != nil {
		t.Fatal(err)
	}

	m := NewDashboardModel(context.Background(), fx.handle, fx.repoID, fx.repoDir, nil)
	m, _ = sendKey(m, "3")
	view := m.View()
	if !strings.Contains(view, "go-skill") || !strings.Contains(view, "file:go.mod") {
		t.Fatalf("expected routed skill score/reasons in Skills view:\n%s", view)
	}
	if !strings.Contains(view, "requires missing skill") {
		t.Fatalf("expected ValidateCatalog warning in Skills view:\n%s", view)
	}
	for i := 0; i < 6 && !strings.Contains(view, "> [x] go-skill"); i++ {
		m, _ = sendKey(m, "j")
		view = m.View()
	}
	if !strings.Contains(view, "L1 compact guidance for Go.") || strings.Contains(view, "L2 deep detailed rules") {
		t.Fatalf("expected L1 summary initially, not L2:\n%s", view)
	}

	m, _ = sendKey(m, "v")
	view = m.View()
	if !strings.Contains(view, "L2 deep detailed rules for Go concurrency") {
		t.Fatalf("expected L2 body after pressing 'v':\n%s", view)
	}
}

func TestDashboard_SkillsSpaceToggleEnableDisableAndLocked(t *testing.T) {
	fx := setupDashboardFixture(t, "personal")
	m := NewDashboardModel(context.Background(), fx.handle, fx.repoID, fx.repoDir, nil)
	m, _ = sendKey(m, "3")

	// Locked skill cannot be disabled with Space
	view := m.View()
	if !strings.Contains(view, "> [x] security-baseline") {
		t.Fatalf("expected security-baseline selected at row 0:\n%s", view)
	}
	m, _ = sendKey(m, " ")
	if !strings.Contains(m.statusMsg, "locked") {
		t.Fatalf("expected locked warning on Space for security-baseline, got %q", m.statusMsg)
	}

	// Move to inactive built-in skill 'bug-fixer'
	found := false
	for i := 0; i < len(m.skillItems); i++ {
		if m.skillItems[m.skillCursor].Skill.Meta.ID == "bug-fixer" {
			found = true
			break
		}
		m, _ = sendKey(m, "j")
	}
	if !found {
		t.Fatalf("expected inactive catalog skill 'bug-fixer' to be listed in Skills tab")
	}
	if m.skillItems[m.skillCursor].Active {
		t.Fatal("expected 'bug-fixer' to start inactive")
	}

	// Press Space to enable
	m, _ = sendKey(m, " ")
	if !strings.Contains(m.statusMsg, `Enabled skill "bug-fixer"`) {
		t.Fatalf("unexpected status after enable: %q", m.statusMsg)
	}
	if !m.skillItems[m.skillCursor].Active {
		t.Fatal("expected 'bug-fixer' to be active after pressing Space")
	}
	pc, err := config.LoadProfile(fx.paths, "personal")
	if err != nil {
		t.Fatalf("LoadProfile failed: %v", err)
	}
	if !slices.Contains(pc.Skills.Enable, "bug-fixer") {
		t.Fatalf("expected 'bug-fixer' persisted in profile Skills.Enable, got %+v", pc.Skills)
	}

	// Press Space again to disable
	m, _ = sendKey(m, " ")
	if !strings.Contains(m.statusMsg, `Disabled skill "bug-fixer"`) {
		t.Fatalf("unexpected status after disable: %q", m.statusMsg)
	}
	if m.skillItems[m.skillCursor].Active {
		t.Fatal("expected 'bug-fixer' to be inactive after pressing Space again")
	}
	pc, err = config.LoadProfile(fx.paths, "personal")
	if err != nil {
		t.Fatalf("LoadProfile failed: %v", err)
	}
	if !slices.Contains(pc.Skills.Disable, "bug-fixer") {
		t.Fatalf("expected 'bug-fixer' persisted in profile Skills.Disable, got %+v", pc.Skills)
	}
}

func TestDashboard_DreamApproveConfirmRejectAndSkip(t *testing.T) {
	ctx := context.Background()
	fx := setupDashboardFixture(t, "personal")
	st, err := storage.Open(fx.handle)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// Create target skill inside profile skills dir
	targetSkillDir := filepath.Join(fx.paths.ProfileSkillsDir("personal"), "code-review")
	if err := os.MkdirAll(targetSkillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	targetSkillPath := filepath.Join(targetSkillDir, "SKILL.md")
	initialSkill := `---
schema_version: 2
id: code-review
name: Code Review
priority: 80
---

<!-- L1: SUMMARY -->
Check tests.

<!-- L2: FULL -->
- Review error handling.
`
	if err := os.WriteFile(targetSkillPath, []byte(initialSkill), 0o600); err != nil {
		t.Fatal(err)
	}

	lrn1, _ := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: fx.repoID.RepoID, Kind: "rule",
		Title: "Check rows.Err()", Content: "Always check rows.Err() after iteration.",
		Status: "promotion_pending", Score: 90, Confidence: 0.9,
	})
	lrn2, _ := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: fx.repoID.RepoID, Kind: "rule",
		Title: "Rejectable rule", Content: "Bad suggestion.",
		Status: "promotion_pending", Score: 86, Confidence: 0.8,
	})
	now := time.Now().UTC().Format(time.RFC3339)
	_ = st.WithWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO promotion_proposals(proposal_id, learning_id, target_skill_path, proposed_diff, rationale, status, created_at)
			VALUES
				('prop-1', ?, ?, '+- **[rule]** Check rows.Err(): Always check rows.Err() after iteration.', 'score=90.0', 'pending', ?),
				('prop-2', ?, ?, '+- **[rule]** Bad suggestion', 'score=86.0', 'pending', ?)
		`, lrn1.LearningID, targetSkillPath, now, lrn2.LearningID, targetSkillPath, now)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO dream_runs(run_id, started_at, status, provider_used, model_used, sessions_ingested, learnings_created, learnings_merged, estimated_cost_usd)
			VALUES('run-test-1', ?, 'completed', 'ollama', 'qwen2.5-coder', 3, 2, 1, 0.0123)
		`, now)
		return err
	})

	m := NewDashboardModel(ctx, fx.handle, fx.repoID, fx.repoDir, st)
	m, _ = sendKey(m, "5")
	view := m.View()
	if !strings.Contains(view, "prop-1") || !strings.Contains(view, "run-test-1") {
		t.Fatalf("expected proposal and dream run in Dream view:\n%s", view)
	}

	// Skip moves to prop-2, then reject prop-2 (requires y/N confirmation)
	m, _ = sendKey(m, "s")
	if m.propCursor != 1 {
		t.Fatalf("expected cursor at 1 after skip, got %d", m.propCursor)
	}
	m, _ = sendKey(m, "r")
	if !strings.Contains(m.View(), "[y/N]") {
		t.Fatalf("expected y/N confirm modal on reject, got:\n%s", m.View())
	}
	m, _ = sendKey(m, "n")
	var status2Before string
	_ = st.Reader().QueryRowContext(ctx, `SELECT status FROM promotion_proposals WHERE proposal_id = 'prop-2'`).Scan(&status2Before)
	if status2Before != "pending" {
		t.Fatalf("expected cancel 'n' to keep prop-2 pending, got %q", status2Before)
	}
	m, _ = sendKey(m, "r")
	m, _ = sendKey(m, "y")
	var status2 string
	_ = st.Reader().QueryRowContext(ctx, `SELECT status FROM promotion_proposals WHERE proposal_id = 'prop-2'`).Scan(&status2)
	if status2 != "rejected" {
		t.Fatalf("expected prop-2 rejected, got %q", status2)
	}
	gotLrn2, _ := st.GetLearning(ctx, lrn2.LearningID)
	if gotLrn2.Status != "verified" {
		t.Fatalf("expected rejected proposal to restore learning status=verified, got %q", gotLrn2.Status)
	}

	// Approve prop-1 requires y/N confirmation
	m, _ = sendKey(m, "a")
	if !strings.Contains(m.View(), "[y/N]") {
		t.Fatalf("expected y/N confirm modal on approve, got:\n%s", m.View())
	}
	m, _ = sendKey(m, "n")
	rawBefore, _ := os.ReadFile(targetSkillPath)
	if strings.Contains(string(rawBefore), "Check rows.Err()") {
		t.Fatal("cancel 'n' must not patch SKILL.md")
	}

	m, _ = sendKey(m, "a")
	m, _ = sendKey(m, "y")
	rawAfter, _ := os.ReadFile(targetSkillPath)
	if !strings.Contains(string(rawAfter), "Check rows.Err()") {
		t.Fatalf("expected approved promotion patched into SKILL.md, got:\n%s", string(rawAfter))
	}
}

func TestDashboard_QuarantineLockBlocksTabsDBOverrideAuditAndGitStatus(t *testing.T) {
	fx := setupDashboardFixture(t, "personal")

	// Create a dirty git repo outside any matched profile path -> resolves to quarantine
	qDir := filepath.Join(t.TempDir(), "untrusted-repo")
	if err := os.MkdirAll(qDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "t@example.com"},
		{"config", "user.name", "Test"},
	} {
		c := exec.Command("git", args...)
		c.Dir = qDir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	if err := os.WriteFile(filepath.Join(qDir, "dirty.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	qID, err := repo.ResolveIdentity(context.Background(), qDir)
	if err != nil {
		t.Fatal(err)
	}
	qh, err := fx.resolver.Resolve("", qID)
	if err != nil {
		t.Fatal(err)
	}
	if !qh.IsQuarantined() {
		t.Fatalf("expected untrusted repo to be quarantined")
	}

	// Write a secret in quarantine audit path and personal audit path to verify neither is read when quarantined
	_ = os.WriteFile(fx.paths.ProfileAuditLogPath("quarantine"), []byte("QUARANTINE_AUDIT_SHOULD_NOT_READ\n"), 0o600)
	_ = os.WriteFile(fx.paths.ProfileAuditLogPath("personal"), []byte("PERSONAL_AUDIT_SECRET\n"), 0o600)

	m := NewDashboardModel(context.Background(), qh, qID, qDir, nil)
	if len(m.stack.ChangedFiles) != 0 {
		t.Fatalf("quarantined dashboard must never run git status, got changed files %v", m.stack.ChangedFiles)
	}

	// Try switching tabs and triggering mutations
	for _, k := range []string{"2", "3", "4", "5", "6", "tab", "shift+tab", "p", "f", "e", "a", "r", "s", "/", "enter"} {
		m, _ = sendKey(m, k)
		if m.ActiveTab() != TabOverview {
			t.Fatalf("key %q broke quarantine lock and switched to tab %d", k, m.ActiveTab())
		}
		if m.confirm != nil || m.filterActive {
			t.Fatalf("key %q opened modal/filter in quarantine mode", k)
		}
	}

	view := m.View()
	if !strings.Contains(view, "QUARANTINE") {
		t.Fatalf("expected quarantine banner in view:\n%s", view)
	}
	if strings.Contains(view, "QUARANTINE_AUDIT_SHOULD_NOT_READ") || strings.Contains(view, "PERSONAL_AUDIT_SECRET") {
		t.Fatalf("quarantined dashboard leaked audit logs:\n%s", view)
	}
	if _, err := os.Stat(fx.paths.ProfileDBPath("quarantine")); !os.IsNotExist(err) {
		t.Fatalf("quarantined dashboard must not create SQLite DB, statErr=%v", err)
	}
}

func TestDashboard_AuditIsolationAndSingleProfileHealthChecks(t *testing.T) {
	fx := setupDashboardFixture(t, "personal")

	// Create a second profile "work" with broken config AND its own audit log
	workDir := filepath.Join(fx.paths.ProfilesConfigDir(), "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "profile.yaml"), []byte("invalid: [yaml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fx.paths.ProfileAuditLogPath("work"), []byte("WORK_CORP_SECRET_EVENT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fx.paths.ProfileAuditLogPath("personal"), []byte("PERSONAL_DLP_REDACTION\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := NewDashboardModel(context.Background(), fx.handle, fx.repoID, fx.repoDir, nil)
	m, _ = sendKey(m, "6")
	view := m.View()
	if !strings.Contains(view, "PERSONAL_DLP_REDACTION") {
		t.Fatalf("expected personal audit line in Audit view:\n%s", view)
	}
	if strings.Contains(view, "WORK_CORP_SECRET_EVENT") || strings.Contains(view, "work") {
		t.Fatalf("cross-profile audit/health leakage detected:\n%s", view)
	}
	if m.healthReport.Issues != 0 {
		t.Fatalf("expected 0 health issues for personal (work broken YAML must not be checked), got %+v", m.healthReport)
	}
}

func TestDashboard_ViewStripsANSIAndOSCFromAllViews(t *testing.T) {
	ctx := context.Background()
	fx := setupDashboardFixture(t, "personal")
	st, err := storage.Open(fx.handle)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	evilSeq := "\x1b[2J\x1b]52;c;ZXZpbA==\x07\r\x1b[1A\x1b[2K"
	fx.repoID.DisplayName = "repo" + evilSeq + "name"

	_, err = st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: fx.repoID.RepoID, Kind: "rule",
		Title:   "Title" + evilSeq + "Safe",
		Content: "Content" + evilSeq + "Clean",
		Tags:    []string{"tag" + evilSeq + "x"},
		Status:  "verified", Score: 85, Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}

	skillDir := filepath.Join(fx.paths.SkillsDir(), "ansi-skill")
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	skillMD := "---\nschema_version: 2\nid: ansi-skill\nname: ANSI Skill\npriority: 80\nmatch:\n  files: [\"go.mod\"]\n---\n\n<!-- L1: SUMMARY -->\nL1" + evilSeq + "Text\n\n<!-- L2: FULL -->\nL2" + evilSeq + "Body\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0o600); err != nil {
		t.Fatal(err)
	}

	ovPath, err := profile.PrepareOverrideFile(fx.handle, fx.repoID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ovPath, []byte("# Override\nRule"+evilSeq+"OK\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	_ = st.WithWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO promotion_proposals(proposal_id, learning_id, target_skill_path, proposed_diff, rationale, status, created_at)
			SELECT 'prop-ansi', learning_id, ?, ?, ?, 'pending', ? FROM learnings LIMIT 1
		`, filepath.Join(fx.paths.ProfileSkillsDir("personal"), "code-review", "SKILL.md"),
			"+good"+evilSeq+"diff", "rationale"+evilSeq+"ok", now)
		return err
	})

	if err := os.WriteFile(fx.paths.ProfileAuditLogPath("personal"), []byte("audit"+evilSeq+"line\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := NewDashboardModel(ctx, fx.handle, fx.repoID, fx.repoDir, st)
	for tab := TabOverview; tab <= TabAudit; tab++ {
		m.activeTab = tab
		if tab == TabMemories {
			m.memInspect = true
		}
		if tab == TabSkills {
			m.skillPreviewL2 = true
		}
		v := m.View()
		if strings.Contains(v, "\x1b") || strings.Contains(v, "\r") || strings.Contains(v, "\x07") {
			t.Fatalf("tab %d view retained unsafe control sequences: %q", tab, v)
		}
	}
}

func TestOverrideAndEditorHelpers_SecurityChecks(t *testing.T) {
	fx := setupDashboardFixture(t, "personal")

	// PrepareOverrideFile creates regular file atomically
	ovPath, err := profile.PrepareOverrideFile(fx.handle, fx.repoID)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(ovPath) {
		t.Fatalf("expected absolute override path, got %q", ovPath)
	}

	// ReadOverridePreview caps at 64 KiB
	bigData := strings.Repeat("A", (64<<10)+1024)
	if err := os.WriteFile(ovPath, []byte(bigData), 0o600); err != nil {
		t.Fatal(err)
	}
	prev, err := profile.ReadOverridePreview(ovPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(prev) != 64<<10 {
		t.Fatalf("expected preview capped at %d bytes, got %d", 64<<10, len(prev))
	}

	// Symlink rejection in ReadOverridePreview and PrepareOverrideFile
	linkPath := filepath.Join(t.TempDir(), "link.md")
	if err := os.Symlink("/etc/passwd", linkPath); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.ReadOverridePreview(linkPath); err == nil {
		t.Fatal("expected ReadOverridePreview to reject symlink")
	}
	if _, err := profile.ReadOverridePreview("relative.md"); err == nil {
		t.Fatal("expected ReadOverridePreview to reject relative path")
	}

	// BuildEditorCommand validation
	if _, err := profile.BuildEditorCommand(context.Background(), "", ovPath); err == nil {
		t.Fatal("expected empty EDITOR to be rejected")
	}
	if _, err := profile.BuildEditorCommand(context.Background(), "../evil/vim", ovPath); err == nil {
		t.Fatal("expected relative EDITOR with slash to be rejected")
	}
	if _, err := profile.BuildEditorCommand(context.Background(), `evil\vim`, ovPath); err == nil {
		t.Fatal("expected relative EDITOR with backslash to be rejected")
	}
	if _, err := profile.BuildEditorCommand(context.Background(), "vim", "relative.md"); err == nil {
		t.Fatal("expected relative ovFile to be rejected")
	}
	cmd, err := profile.BuildEditorCommand(context.Background(), "vim", ovPath)
	if err != nil {
		t.Fatalf("expected bare EDITOR name 'vim' to succeed: %v", err)
	}
	if len(cmd.Args) != 3 || cmd.Args[1] != "--" || cmd.Args[2] != ovPath {
		t.Fatalf("unexpected BuildEditorCommand args: %v", cmd.Args)
	}

	// Dashboard Override tab pressing 'e' with valid EDITOR returns tea.ExecProcess cmd
	t.Setenv("EDITOR", "code --wait")
	m := NewDashboardModel(context.Background(), fx.handle, fx.repoID, fx.repoDir, nil)
	m, _ = sendKey(m, "4")
	m, execCmd := sendKey(m, "e")
	if execCmd == nil {
		t.Fatalf("expected non-nil tea.ExecProcess cmd on Override 'e', status=%q", m.statusMsg)
	}

	// Dashboard Override tab pressing 'e' with unsafe relative EDITOR fails BEFORE creating override file
	_ = os.Remove(ovPath)
	t.Setenv("EDITOR", "./evil")
	m, badCmd := sendKey(m, "e")
	if badCmd != nil {
		t.Fatal("expected nil cmd when EDITOR is unsafe relative path")
	}
	if !strings.Contains(m.statusMsg, "refusing relative EDITOR path") {
		t.Fatalf("expected refusal status message, got %q", m.statusMsg)
	}
	if _, err := os.Stat(ovPath); !os.IsNotExist(err) {
		t.Fatalf("failed EDITOR check must not create orphan override file, statErr=%v", err)
	}
}

func TestDashboard_PreservesCursorOnPinBoundsHeightAndIsolatesProposals(t *testing.T) {
	ctx := context.Background()
	fx := setupDashboardFixture(t, "personal")
	st, err := storage.Open(fx.handle)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	high, _ := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: fx.repoID.RepoID, Kind: "rule",
		Title: "High unpinned rule", Content: "High score.",
		Status: "verified", Pinned: false, Score: 95, Confidence: 0.9,
	})
	low, _ := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: fx.repoID.RepoID, Kind: "pitfall",
		Title: "Low rule to pin", Content: "Lower score.",
		Status: "verified", Pinned: false, Score: 60, Confidence: 0.9,
	})

	// Proposal belonging to another repo's repo-scoped learning must NOT appear in Tab 5
	otherLrn, _ := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: "other-repo-xyz", Kind: "rule",
		Title: "Other repo secret rule", Content: "Secret other repo content",
		Status: "promotion_pending", Score: 95, Confidence: 0.9,
	})
	now := time.Now().UTC().Format(time.RFC3339)
	_ = st.WithWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO promotion_proposals(proposal_id, learning_id, target_skill_path, proposed_diff, rationale, status, created_at)
			VALUES('prop-other', ?, '/tmp/SKILL.md', '+- Secret other repo content', 'score=95', 'pending', ?)
		`, otherLrn.LearningID, now)
		return err
	})

	// Long L2 skill + 40 audit lines to verify WindowSizeMsg height bounding
	skillDir := filepath.Join(fx.paths.SkillsDir(), "big-skill")
	_ = os.MkdirAll(skillDir, 0o700)
	longL2 := strings.Repeat("- Long rule line\n", 80)
	_ = os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nschema_version: 2\nid: big-skill\nname: Big Skill\npriority: 80\nmatch:\n  files: [\"go.mod\"]\n---\n\n<!-- L1: SUMMARY -->\nShort L1.\n\n<!-- L2: FULL -->\n"+longL2), 0o600)

	var auditBuf strings.Builder
	for i := 0; i < 40; i++ {
		auditBuf.WriteString("audit event line\n")
	}
	_ = os.WriteFile(fx.paths.ProfileAuditLogPath("personal"), []byte(auditBuf.String()), 0o600)

	m := NewDashboardModel(ctx, fx.handle, fx.repoID, fx.repoDir, st)

	// Move to second memory (low), press 'p' -> low jumps to index 0 and cursor must follow it!
	m, _ = sendKey(m, "2")
	m, _ = sendKey(m, "j")
	if m.filteredMemories[m.memCursor].LearningID != low.LearningID {
		t.Fatalf("expected cursor on %s before pin, got %s", low.LearningID, m.filteredMemories[m.memCursor].LearningID)
	}
	_ = high
	m, _ = sendKey(m, "p")
	if m.filteredMemories[m.memCursor].LearningID != low.LearningID {
		t.Fatalf("expected cursor to stay on pinned %s at index %d, got %s", low.LearningID, m.memCursor, m.filteredMemories[m.memCursor].LearningID)
	}

	// Tab 5 must exclude other-repo proposal
	m, _ = sendKey(m, "5")
	if strings.Contains(m.View(), "prop-other") {
		t.Fatalf("other repo proposal leaked into Dream tab:\n%s", m.View())
	}

	// WindowSizeMsg 80x24 bounds Skills (L2) and Audit views within 24 lines and preserves header
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(DashboardModel)
	m, _ = sendKey(m, "3")
	m, _ = sendKey(m, "v")
	skillsView := m.View()
	if gotLines := len(strings.Split(skillsView, "\n")); gotLines > 24 {
		t.Fatalf("Skills L2 view exceeded 24 lines (%d):\n%s", gotLines, skillsView)
	}
	if !strings.Contains(skillsView, "bbstack dashboard") {
		t.Fatalf("header missing from bounded Skills view")
	}

	m, _ = sendKey(m, "6")
	auditView := m.View()
	if gotLines := len(strings.Split(auditView, "\n")); gotLines > 24 {
		t.Fatalf("Audit view exceeded 24 lines (%d):\n%s", gotLines, auditView)
	}
	if !strings.Contains(auditView, "Profile Health Checks") {
		t.Fatalf("Profile Health Checks pushed off-screen in 80x24 Audit view:\n%s", auditView)
	}
}
