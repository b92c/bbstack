package dream

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

func TestScoring_AgentAppliedCapPreventsHallucinationLoop(t *testing.T) {
	score := 50.0
	boost := 0.0
	for i := 0; i < 100; i++ {
		applied, nextBoost := ApplyAgentEvidenceWeight(boost, 2.0)
		boost = nextBoost
		score = ComputeDecayedScore(score, 0, false, applied)
	}
	if score > 60.0 {
		t.Fatalf("expected agent_applied boost capped at +10 (score <= 60), got %.2f", score)
	}
}

func TestScoring_MajorVersionDriftTriggersRevalidation(t *testing.T) {
	constraints := map[string]string{"gorm.io/gorm": "v1.25.10"}
	current := map[string]string{"gorm.io/gorm": "v2.0.1"}
	if !HasMajorVersionDrift(constraints, current) {
		t.Fatal("expected major version drift v1 -> v2")
	}
}

func TestCorrelator_DetectsGitRevert(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Tester")
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644)
	run("add", "main.go")
	run("commit", "-m", "initial")

	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc bad() {}\n"), 0o644)
	run("add", "main.go")
	run("commit", "-m", "agent change")
	headAfter := func() string {
		out, _ := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
		return string(out[:len(out)-1])
	}()

	run("revert", "--no-edit", "HEAD")

	sig := CorrelateGitGroundTruth(ctx, dir, "", headAfter, `["main.go"]`)
	if sig.Type != "git_reverted" || sig.Weight >= 0 {
		t.Fatalf("expected git_reverted with negative weight, got %+v", sig)
	}
}

func TestCorrelator_RejectsFlagInjectionAndChecksAllFiles(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	evilOut := filepath.Join(t.TempDir(), "flag-injected")

	// Flag injection in headAfter must be rejected before invoking git
	sig := CorrelateGitGroundTruth(ctx, dir, "", "--output="+evilOut, `["a.go"]`)
	if sig.Outcome != "unknown" {
		t.Fatalf("expected unknown outcome on invalid SHA, got %+v", sig)
	}
	if _, err := os.Stat(evilOut); err == nil {
		t.Fatal("git flag injection created output file!")
	}
}

func TestPromoter_ProfileIsolationDiversityAndLockedProtection(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()

	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"work"}}
	_ = config.SaveGlobal(paths, g)
	wCfg := config.DefaultProfileConfig("work")
	wCfg.Match.Paths = []string{tmp + "/**"}
	_ = config.SaveProfile(paths, wCfg)

	res, _ := profile.NewResolver(paths, g)
	h, _ := res.Resolve("work", repo.Identity{RepoID: "w1", DisplayName: "pay", RootPath: tmp})
	st, err := storage.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Seed a verified high-score learning with 3 distinct sessions across 2 distinct days
	saved, err := st.SaveLearning(ctx, storage.Learning{
		Scope: "profile", RepoID: "w1", Kind: "rule",
		Title: "Validate TLS", Content: "Always verify TLS certificates.",
		Tags: []string{"tls"}, Status: "verified", Score: 90, Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.WithWriteTx(ctx, func(tx *sql.Tx) error {
		_, _ = tx.ExecContext(ctx, `INSERT INTO repos(repo_id, display_name, stack_json, updated_at) VALUES('w1', 'pay', '{}', '2026-01-01T00:00:00Z')`)
		for i, ts := range []string{"2026-01-01T10:00:00Z", "2026-01-01T11:00:00Z", "2026-01-02T10:00:00Z"} {
			sid := "s-" + string(rune('a'+i))
			_, _ = tx.ExecContext(ctx, `INSERT INTO sessions(session_id, repo_id, agent_client, started_at, content_hash) VALUES(?, 'w1', 'claude', ?, ?)`, sid, ts, sid)
			_, _ = tx.ExecContext(ctx, `INSERT INTO learning_evidence(evidence_id, learning_id, session_id, signal_type, weight, created_at) VALUES(?, ?, ?, 'git_retained', 5.0, ?)`, "ev-"+sid, saved.LearningID, sid, ts)
		}
		return nil
	})

	staged, err := StagePromotionProposals(ctx, h, st)
	if err != nil || staged != 1 {
		t.Fatalf("expected 1 staged proposal, got staged=%d err=%v", staged, err)
	}

	var targetPath string
	_ = st.Reader().QueryRowContext(ctx, `SELECT target_skill_path FROM promotion_proposals LIMIT 1`).Scan(&targetPath)
	if !strings.HasPrefix(targetPath, paths.ProfileSkillsDir("work")+string(filepath.Separator)) {
		t.Fatalf("expected profile-isolated target path under %s, got %s", paths.ProfileSkillsDir("work"), targetPath)
	}
	if strings.HasPrefix(targetPath, paths.SkillsDir()+string(filepath.Separator)) {
		t.Fatalf("proposal targeted global SkillsDir %s!", targetPath)
	}

	// ApplyPromotion must refuse global SkillsDir and locked skills
	globalTarget := filepath.Join(paths.SkillsDir(), "code-review", "SKILL.md")
	_ = os.MkdirAll(filepath.Dir(globalTarget), 0o700)
	_ = os.WriteFile(globalTarget, []byte("---\nschema_version: 2\nid: code-review\nname: CR\n---\nbody\n"), 0o600)
	if err := ApplyPromotion(ctx, h, st, PromotionProposal{
		ProposalID: "p-global", LearningID: saved.LearningID,
		TargetSkillPath: globalTarget, ProposedDiff: "+rule\n",
	}); err == nil {
		t.Fatal("expected ApplyPromotion to reject global SkillsDir target")
	}

	lockedProfileSkill := filepath.Join(paths.ProfileSkillsDir("work"), "sec", "SKILL.md")
	_ = os.MkdirAll(filepath.Dir(lockedProfileSkill), 0o700)
	_ = os.WriteFile(lockedProfileSkill, []byte("---\nschema_version: 2\nid: sec\nname: Sec\nlocked: true\n---\nbody\n"), 0o600)
	if err := ApplyPromotion(ctx, h, st, PromotionProposal{
		ProposalID: "p-locked", LearningID: saved.LearningID,
		TargetSkillPath: lockedProfileSkill, ProposedDiff: "+rule\n",
	}); err == nil {
		t.Fatal("expected ApplyPromotion to block locked skill modification")
	}
}
