package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

func TestMemoryListCLI(t *testing.T) {
	ctx := context.Background()
	parentDir := t.TempDir()
	repoA := filepath.Join(parentDir, "repo-a")
	repoB := filepath.Join(parentDir, "repo-b")
	if err := os.MkdirAll(repoA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoB, 0o755); err != nil {
		t.Fatal(err)
	}

	_, res, _ := setupCLITestHome(t, "personal", parentDir, false)
	idA, err := repo.ResolveIdentity(ctx, repoA)
	if err != nil {
		t.Fatal(err)
	}
	idB, err := repo.ResolveIdentity(ctx, repoB)
	if err != nil {
		t.Fatal(err)
	}
	hA, err := res.Resolve("", idA)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Missing DB on disk: exits 0, empty output (plain) and "[]" (--json), without creating memory.db
	var emptyOut bytes.Buffer
	cmdEmpty := newMemoryCmd()
	cmdEmpty.SetOut(&emptyOut)
	cmdEmpty.SetArgs([]string{"list", "--repo", repoA})
	if err := cmdEmpty.Execute(); err != nil {
		t.Fatalf("memory list on missing DB failed: %v", err)
	}
	if emptyOut.String() != "" {
		t.Fatalf("expected empty output on missing DB, got %q", emptyOut.String())
	}
	if _, statErr := os.Stat(hA.DBPath()); !os.IsNotExist(statErr) {
		t.Fatalf("memory list must not create memory.db when missing (statErr=%v)", statErr)
	}

	var emptyJSON bytes.Buffer
	cmdEmptyJSON := newMemoryCmd()
	cmdEmptyJSON.SetOut(&emptyJSON)
	cmdEmptyJSON.SetArgs([]string{"list", "--repo", repoA, "--json"})
	if err := cmdEmptyJSON.Execute(); err != nil {
		t.Fatalf("memory list --json on missing DB failed: %v", err)
	}
	if strings.TrimSpace(emptyJSON.String()) != "[]" {
		t.Fatalf("expected [] for --json on missing DB, got %q", emptyJSON.String())
	}

	// 2. Quarantined profile must be refused
	quarantinedDir := t.TempDir()
	cmdQ := newMemoryCmd()
	cmdQ.SetOut(&bytes.Buffer{})
	cmdQ.SetErr(&bytes.Buffer{})
	cmdQ.SetArgs([]string{"list", "--repo", quarantinedDir})
	if err := cmdQ.Execute(); err == nil {
		t.Fatal("expected memory list to refuse quarantined profile")
	}

	// 3. Empty DB (exists on disk, 0 rows): exits 0, empty output / []
	st, err := storage.Open(hA)
	if err != nil {
		t.Fatal(err)
	}
	var zeroOut bytes.Buffer
	cmdZero := newMemoryCmd()
	cmdZero.SetOut(&zeroOut)
	cmdZero.SetArgs([]string{"list", "--repo", repoA})
	if err := cmdZero.Execute(); err != nil {
		t.Fatalf("memory list on empty DB failed: %v", err)
	}
	if zeroOut.String() != "" {
		t.Fatalf("expected empty output on empty DB, got %q", zeroOut.String())
	}

	// 4. Populate learnings and test ordering, filters, --json, and cross-repo isolation
	lPinned, err := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: idA.RepoID, Kind: "rule",
		Title: "Pinned rule A", Content: "Rule A",
		Status: "verified", Pinned: true, Score: 65, Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	lHigh, err := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: idA.RepoID, Kind: "pitfall",
		Title: "High pitfall A", Content: "Pitfall A",
		Status: "active", Pinned: false, Score: 95, Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	lProfile, err := st.SaveLearning(ctx, storage.Learning{
		Scope: "profile", Kind: "preference",
		Title: "Profile pref", Content: "Pref",
		Status: "verified", Pinned: false, Score: 70, Confidence: 0.8,
	})
	if err != nil {
		t.Fatal(err)
	}
	lCand, err := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: idA.RepoID, Kind: "decision",
		Title: "Candidate decision A", Content: "Decision A",
		Status: "candidate", Pinned: false, Score: 99, Confidence: 0.5,
	})
	if err != nil {
		t.Fatal(err)
	}
	lOtherRepo, err := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: idB.RepoID, Kind: "rule",
		Title: "Repo B private rule", Content: "Private B",
		Status: "verified", Pinned: true, Score: 99, Confidence: 0.95,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	// Default listing: pinned DESC, score DESC, excludes candidate and repo-b
	var listOut bytes.Buffer
	cmdList := newMemoryCmd()
	cmdList.SetOut(&listOut)
	cmdList.SetArgs([]string{"list", "--repo", repoA})
	if err := cmdList.Execute(); err != nil {
		t.Fatalf("memory list failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(listOut.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d:\n%s", len(lines), listOut.String())
	}
	want0 := fmt.Sprintf("[%s] (%.0f | %s | %s) %s", lPinned.LearningID, lPinned.Score, lPinned.Kind, lPinned.Scope, lPinned.Title)
	want1 := fmt.Sprintf("[%s] (%.0f | %s | %s) %s", lHigh.LearningID, lHigh.Score, lHigh.Kind, lHigh.Scope, lHigh.Title)
	want2 := fmt.Sprintf("[%s] (%.0f | %s | %s) %s", lProfile.LearningID, lProfile.Score, lProfile.Kind, lProfile.Scope, lProfile.Title)
	if lines[0] != want0 || lines[1] != want1 || lines[2] != want2 {
		t.Fatalf("unexpected lines:\ngot:\n%s\nwant:\n%s\n%s\n%s", listOut.String(), want0, want1, want2)
	}
	if strings.Contains(listOut.String(), lOtherRepo.LearningID) || strings.Contains(listOut.String(), lCand.LearningID) {
		t.Fatalf("unexpected leakage of repo-b or candidate learning:\n%s", listOut.String())
	}

	// Filters: --kind, --scope, --pinned, --status, --json
	var filterJSON bytes.Buffer
	cmdFiltered := newMemoryCmd()
	cmdFiltered.SetOut(&filterJSON)
	cmdFiltered.SetArgs([]string{"list", "--repo", repoA, "--kind", "rule", "--scope", "repo", "--pinned", "--status", "verified", "--json"})
	if err := cmdFiltered.Execute(); err != nil {
		t.Fatalf("memory list filtered --json failed: %v", err)
	}
	var parsed []storage.Learning
	if err := json.Unmarshal(filterJSON.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal filtered --json: %v\nraw=%s", err, filterJSON.String())
	}
	if len(parsed) != 1 || parsed[0].LearningID != lPinned.LearningID {
		t.Fatalf("expected [%s], got %+v", lPinned.LearningID, parsed)
	}

	// --status candidate
	var candOut bytes.Buffer
	cmdCand := newMemoryCmd()
	cmdCand.SetOut(&candOut)
	cmdCand.SetArgs([]string{"list", "--repo", repoA, "--status", "candidate"})
	if err := cmdCand.Execute(); err != nil {
		t.Fatalf("memory list --status candidate failed: %v", err)
	}
	if !strings.Contains(candOut.String(), lCand.LearningID) {
		t.Fatalf("expected candidate learning %s in output, got %q", lCand.LearningID, candOut.String())
	}

	// --limit validation rejects < 1 and > 500
	for _, badLimit := range []string{"0", "-5", "501"} {
		badCmd := newMemoryCmd()
		badCmd.SetOut(&bytes.Buffer{})
		badCmd.SetErr(&bytes.Buffer{})
		badCmd.SetArgs([]string{"list", "--repo", repoA, "--limit", badLimit})
		if err := badCmd.Execute(); err == nil {
			t.Fatalf("expected --limit %s to fail validation", badLimit)
		}
	}

	// ANSI/BiDi/newline injection in learning title is sanitized in plain memory list output
	st2, err := storage.Open(hA)
	if err != nil {
		t.Fatal(err)
	}
	lEvil, err := st2.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: idA.RepoID, Kind: "rule",
		Title: "Safe\x1b]52;c;ZXZpbA==\x07\u202E\r\nLine2", Content: "Body",
		Status: "verified", Score: 80, Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = st2.Close()

	var sanOut bytes.Buffer
	sanCmd := newMemoryCmd()
	sanCmd.SetOut(&sanOut)
	sanCmd.SetArgs([]string{"list", "--repo", repoA})
	if err := sanCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(sanOut.String(), "\x1b\x07\r\u202E") {
		t.Fatalf("memory list leaked terminal control/BiDi sequences: %q", sanOut.String())
	}
	if !strings.Contains(sanOut.String(), lEvil.LearningID) || !strings.Contains(sanOut.String(), "Safe Line2") {
		t.Fatalf("expected sanitized single-line title in output, got:\n%s", sanOut.String())
	}

	// Repo isolation on memory inspect and bbstack forget
	inspectOther := newMemoryCmd()
	inspectOther.SetOut(&bytes.Buffer{})
	inspectOther.SetErr(&bytes.Buffer{})
	inspectOther.SetArgs([]string{"inspect", "--repo", repoA, lOtherRepo.LearningID})
	if err := inspectOther.Execute(); err == nil {
		t.Fatal("expected memory inspect from repoA on repoB learning to fail")
	}

	forgetOther := newForgetCmd()
	forgetOther.SetOut(&bytes.Buffer{})
	forgetOther.SetErr(&bytes.Buffer{})
	forgetOther.SetArgs([]string{"--repo", repoA, lOtherRepo.LearningID})
	if err := forgetOther.Execute(); err == nil {
		t.Fatal("expected forget from repoA on repoB learning to fail")
	}

	// bbstack override edit ignores BBSTACK_PROFILE when --profile is not passed
	t.Setenv("BBSTACK_PROFILE", "personal")
	ovCmd := newOverrideCmd()
	ovCmd.SetOut(&bytes.Buffer{})
	ovCmd.SetErr(&bytes.Buffer{})
	ovCmd.SetArgs([]string{"edit", "--repo", quarantinedDir})
	if err := ovCmd.Execute(); err == nil {
		t.Fatal("expected override edit without --profile to stay quarantined despite BBSTACK_PROFILE")
	}
}
