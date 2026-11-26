package dream

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
