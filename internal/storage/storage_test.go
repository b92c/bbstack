package storage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
)

func TestStore_RejectsSymlinkAndSets0600Perms(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	_ = config.SaveProfile(paths, config.DefaultProfileConfig("personal"))

	res, err := profile.NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := res.Resolve("personal", repo.Identity{RepoID: "p1", DisplayName: "app", RootPath: tmp})

	// 1. Newly created DB must have 0600 permissions
	st, err := Open(h)
	if err != nil {
		t.Fatalf("Open personal store: %v", err)
	}
	_ = st.Close()
	fi, err := os.Stat(h.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected memory.db mode 0600, got %o", perm)
	}

	// 2. Replace memory.db with symlink pointing to an external file -> Open must refuse
	outside := filepath.Join(t.TempDir(), "outside.db")
	if err := os.WriteFile(outside, []byte("not-our-db"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(h.DBPath())
	if err := os.Symlink(outside, h.DBPath()); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(h); err == nil {
		t.Fatal("expected storage.Open to refuse symlinked memory.db")
	}
	gotOutside, _ := os.ReadFile(outside)
	if string(gotOutside) != "not-our-db" {
		t.Fatalf("external file was modified through symlink: %q", gotOutside)
	}
}

func TestStore_QuarantineRefusedAndDLPRedactedAndFTS5Sanitized(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"work", "personal"}}
	_ = config.SaveGlobal(paths, g)
	_ = config.SaveProfile(paths, config.DefaultProfileConfig("work"))
	_ = config.SaveProfile(paths, config.DefaultProfileConfig("personal"))

	res, err := profile.NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}

	// Quarantined repo must be refused by storage.Open
	qHandle, _ := res.Resolve("", repo.Identity{RepoID: "q1", RootPath: "/unknown"})
	if _, err := Open(qHandle); err == nil {
		t.Fatal("expected Open to refuse quarantined handle")
	}

	wHandle, _ := res.Resolve("work", repo.Identity{RepoID: "w1", DisplayName: "pay", RootPath: tmp})
	st, err := Open(wHandle)
	if err != nil {
		t.Fatalf("Open work store: %v", err)
	}
	defer st.Close()

	// Save learning containing a secret + code identifier
	saved, err := st.SaveLearning(ctx, Learning{
		Scope:      "repo",
		RepoID:     "w1",
		Kind:       "rule",
		Title:      "Always use gorm.Preload for N+1 queries",
		Content:    "Never embed REDACTED-TEST-FIXTURE in tests.",
		Tags:       []string{"go", "gorm"},
		Status:     "verified",
		Score:      80,
		Confidence: 0.8,
	})
	if err != nil {
		t.Fatalf("SaveLearning: %v", err)
	}
	if strings.Contains(saved.Content, "sk-proj-") {
		t.Fatalf("secret leaked into persisted learning: %s", saved.Content)
	}

	// FTS5 search with punctuation must not throw syntax error
	hits, err := st.SearchFTS5(ctx, "gorm.Preload N+1", "", "w1", 5)
	if err != nil {
		t.Fatalf("SearchFTS5 failed: %v", err)
	}
	if len(hits) != 1 || hits[0].LearningID != saved.LearningID {
		t.Fatalf("expected 1 hit, got %+v", hits)
	}

	// TopLearningsForContext UNION ALL
	top, err := st.TopLearningsForContext(ctx, "w1", 5)
	if err != nil || len(top) != 1 {
		t.Fatalf("TopLearningsForContext: err=%v len=%d", err, len(top))
	}

	// SanitizeFTS5Query edge cases
	for _, q := range []string{"NOT", "AND foo", "foo OR", "{}[]~,", `unbalanced "quote`} {
		if _, err := st.SearchFTS5(ctx, q, "", "w1", 5); err != nil {
			t.Fatalf("SearchFTS5(%q) failed: %v", q, err)
		}
	}

	// AddEvidence: +10.0 cap on agent_applied + floor of 50.0 on verified/pinned agent_contradicted
	for i := 0; i < 15; i++ {
		if err := st.AddEvidence(ctx, saved.LearningID, "", "", "agent_applied", 2.0, "helpful"); err != nil {
			t.Fatalf("AddEvidence agent_applied: %v", err)
		}
	}
	gotL, _ := st.GetLearning(ctx, saved.LearningID)
	if gotL.Score > 90.0 {
		t.Fatalf("expected agent_applied capped at +10 (80 -> <=90), got %.1f", gotL.Score)
	}
	for i := 0; i < 5; i++ {
		_ = st.AddEvidence(ctx, saved.LearningID, "", "", "agent_contradicted", -25.0, "wrong")
	}
	gotL2, _ := st.GetLearning(ctx, saved.LearningID)
	if gotL2.Score < 50.0 {
		t.Fatalf("expected verified learning floored at 50.0 on agent_contradicted, got %.1f", gotL2.Score)
	}

	// AES-XTS encryption with special DSN characters in secret
	t.Setenv("BBSTACK_XTS_TEST_KEY", "s3cr3t&)#'?%key_value!")
	xtsCfg := config.DefaultProfileConfig("personal")
	xtsCfg.Encryption = config.EncryptionConfig{Enabled: true, KeyRef: "env:BBSTACK_XTS_TEST_KEY"}
	_ = config.SaveProfile(paths, xtsCfg)
	resXTS, _ := profile.NewResolver(paths, g)
	pHandle, _ := resXTS.Resolve("personal", repo.Identity{RepoID: "p1", RootPath: tmp})
	xtsSt, err := Open(pHandle)
	if err != nil {
		t.Fatalf("Open encrypted store with special chars in secret: %v", err)
	}
	_ = xtsSt.Close()
}

func TestStore_EncryptionFailClosedAndFTS5Punctuation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)

	// 1. Encryption enabled with empty KeyRef must fail closed
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Encryption = config.EncryptionConfig{Enabled: true, KeyRef: ""}
	_ = config.SaveProfile(paths, pCfg)
	res, _ := profile.NewResolver(paths, g)
	h, _ := res.Resolve("personal", repo.Identity{RepoID: "p1", RootPath: tmp})
	if _, err := Open(h); err == nil {
		t.Fatal("expected Open to fail closed when Encryption.Enabled=true and KeyRef is empty")
	}

	// 2. Encryption enabled with unset env var must fail closed
	pCfg.Encryption = config.EncryptionConfig{Enabled: true, KeyRef: "env:BBSTACK_MISSING_SECRET_XYZ"}
	_ = config.SaveProfile(paths, pCfg)
	res2, _ := profile.NewResolver(paths, g)
	h2, _ := res2.Resolve("personal", repo.Identity{RepoID: "p1", RootPath: tmp})
	if _, err := Open(h2); err == nil {
		t.Fatal("expected Open to fail closed when Encryption env var is unset")
	}

	// 3. FTS5 punctuation characters must not cause syntax error
	pCfg.Encryption = config.EncryptionConfig{Enabled: false}
	_ = config.SaveProfile(paths, pCfg)
	res3, _ := profile.NewResolver(paths, g)
	h3, _ := res3.Resolve("personal", repo.Identity{RepoID: "p1", RootPath: tmp})
	st, err := Open(h3)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	for _, q := range []string{`! # $ % & ' ; < = > ? \ | ` + "`", `foo AND NOT bar`, `"""unbalanced`} {
		if _, err := st.SearchFTS5(ctx, q, "", "p1", 5); err != nil {
			t.Fatalf("SearchFTS5(%q) failed: %v", q, err)
		}
	}
}

func TestStore_ListLearningsFiltersOrderingAndCrossRepoIsolation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	_ = config.SaveProfile(paths, config.DefaultProfileConfig("personal"))

	res, err := profile.NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}
	h, err := res.Resolve("personal", repo.Identity{RepoID: "repo-a", RootPath: tmp})
	if err != nil {
		t.Fatal(err)
	}
	st, err := Open(h)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	lRepoAPinned, err := st.SaveLearning(ctx, Learning{
		Scope: "repo", RepoID: "repo-a", Kind: "rule",
		Title: "Repo A pinned rule", Content: "Content A1",
		Status: "verified", Pinned: true, Score: 60, Confidence: 0.8,
	})
	if err != nil {
		t.Fatal(err)
	}
	lRepoAHigh, err := st.SaveLearning(ctx, Learning{
		Scope: "repo", RepoID: "repo-a", Kind: "pitfall",
		Title: "Repo A high score pitfall", Content: "Content A2",
		Status: "active", Pinned: false, Score: 92, Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	lProfile, err := st.SaveLearning(ctx, Learning{
		Scope: "profile", Kind: "preference",
		Title: "Profile preference", Content: "Content P1",
		Status: "promotion_pending", Pinned: false, Score: 75, Confidence: 0.7,
	})
	if err != nil {
		t.Fatal(err)
	}
	lCandidate, err := st.SaveLearning(ctx, Learning{
		Scope: "repo", RepoID: "repo-a", Kind: "decision",
		Title: "Candidate decision", Content: "Content Cand",
		Status: "candidate", Pinned: false, Score: 99, Confidence: 0.5,
	})
	if err != nil {
		t.Fatal(err)
	}
	lRepoB, err := st.SaveLearning(ctx, Learning{
		Scope: "repo", RepoID: "repo-b", Kind: "rule",
		Title: "Repo B secret rule", Content: "Content B",
		Status: "verified", Pinned: true, Score: 99, Confidence: 0.95,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Default list for repo-a: ordered by pinned DESC, score DESC; excludes candidate and repo-b
	got, err := st.ListLearnings(ctx, ListFilter{RepoID: "repo-a"})
	if err != nil {
		t.Fatalf("ListLearnings default: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 items for repo-a, got %d: %+v", len(got), got)
	}
	if got[0].LearningID != lRepoAPinned.LearningID || got[1].LearningID != lRepoAHigh.LearningID || got[2].LearningID != lProfile.LearningID {
		t.Fatalf("unexpected ordering: %+v", got)
	}

	// PinnedOnly filter
	pinnedOnly, err := st.ListLearnings(ctx, ListFilter{RepoID: "repo-a", PinnedOnly: true})
	if err != nil || len(pinnedOnly) != 1 || pinnedOnly[0].LearningID != lRepoAPinned.LearningID {
		t.Fatalf("PinnedOnly filter mismatch: err=%v got=%+v", err, pinnedOnly)
	}

	// Kind & Scope filters
	byKind, err := st.ListLearnings(ctx, ListFilter{RepoID: "repo-a", Kind: "pitfall"})
	if err != nil || len(byKind) != 1 || byKind[0].LearningID != lRepoAHigh.LearningID {
		t.Fatalf("Kind filter mismatch: err=%v got=%+v", err, byKind)
	}
	byScope, err := st.ListLearnings(ctx, ListFilter{RepoID: "repo-a", Scope: "profile"})
	if err != nil || len(byScope) != 1 || byScope[0].LearningID != lProfile.LearningID {
		t.Fatalf("Scope filter mismatch: err=%v got=%+v", err, byScope)
	}

	// Explicit status & status=all
	byStatus, err := st.ListLearnings(ctx, ListFilter{RepoID: "repo-a", Status: "candidate"})
	if err != nil || len(byStatus) != 1 || byStatus[0].LearningID != lCandidate.LearningID {
		t.Fatalf("Status=candidate mismatch: err=%v got=%+v", err, byStatus)
	}
	allStatuses, err := st.ListLearnings(ctx, ListFilter{RepoID: "repo-a", Status: "all"})
	if err != nil || len(allStatuses) != 4 {
		t.Fatalf("Status=all expected 4 items for repo-a, got %d (err=%v)", len(allStatuses), err)
	}

	// Invalid filter values must return errors
	if _, err := st.ListLearnings(ctx, ListFilter{RepoID: "repo-a", Kind: "bogus"}); err == nil {
		t.Fatal("expected error for invalid Kind")
	}
	if _, err := st.ListLearnings(ctx, ListFilter{RepoID: "repo-a", Scope: "global"}); err == nil {
		t.Fatal("expected error for invalid Scope")
	}
	if _, err := st.ListLearnings(ctx, ListFilter{RepoID: "repo-a", Status: "unknown"}); err == nil {
		t.Fatal("expected error for invalid Status")
	}

	// Cross-repo isolation for SetPinned and DeleteLearningForRepo
	if err := st.SetPinned(ctx, lRepoB.LearningID, "repo-a", false); err == nil {
		t.Fatal("expected SetPinned from repo-a on repo-b learning to fail")
	}
	bCheck, _ := st.GetLearning(ctx, lRepoB.LearningID)
	if !bCheck.Pinned {
		t.Fatal("repo-b learning pinned flag was mutated by repo-a")
	}
	if err := st.DeleteLearningForRepo(ctx, lRepoB.LearningID, "repo-a"); err == nil {
		t.Fatal("expected DeleteLearningForRepo from repo-a on repo-b learning to fail")
	}
	bCheck2, _ := st.GetLearning(ctx, lRepoB.LearningID)
	if bCheck2.Status != "verified" {
		t.Fatalf("repo-b learning status mutated by repo-a: %s", bCheck2.Status)
	}

	// Same-repo and profile-scoped mutations succeed
	if err := st.SetPinned(ctx, lProfile.LearningID, "repo-a", true); err != nil {
		t.Fatalf("SetPinned on profile-scoped learning failed: %v", err)
	}
	pCheck, _ := st.GetLearning(ctx, lProfile.LearningID)
	if !pCheck.Pinned {
		t.Fatal("expected profile-scoped learning to be pinned")
	}
	if err := st.DeleteLearningForRepo(ctx, lRepoAHigh.LearningID, "repo-a"); err != nil {
		t.Fatalf("DeleteLearningForRepo on repo-a learning failed: %v", err)
	}
	aCheck, _ := st.GetLearning(ctx, lRepoAHigh.LearningID)
	if aCheck.Status != "rejected" {
		t.Fatalf("expected repo-a learning status=rejected, got %s", aCheck.Status)
	}
}

func TestStore_TopLearningsNoStackDuplicateAndFTS5NullStrip(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	_ = config.SaveProfile(paths, config.DefaultProfileConfig("personal"))

	res, _ := profile.NewResolver(paths, g)
	h, _ := res.Resolve("personal", repo.Identity{RepoID: "repo-stack", RootPath: tmp})
	st, err := Open(h)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// stack-scoped learning stored with repo_id=repo-stack must appear only ONCE
	saved, err := st.SaveLearning(ctx, Learning{
		Scope: "stack", RepoID: "repo-stack", Kind: "rule",
		Title: "Go stack rule", Content: "Use errgroup",
		Status: "verified", Pinned: true, Score: 85, Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}

	top, err := st.TopLearningsForContext(ctx, "repo-stack", 8)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, m := range top {
		if m.LearningID == saved.LearningID {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected stack-scoped learning exactly once in TopLearningsForContext, got %d: %+v", count, top)
	}

	// Null byte in FTS5 query must not trigger syntax error
	if _, err := st.SearchFTS5(ctx, "errgroup\x00evil", "", "repo-stack", 5); err != nil {
		t.Fatalf("SearchFTS5 with null byte failed: %v", err)
	}
}

func TestStore_EvidenceStatsAndConfidenceStatusUpdate(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	_ = config.SaveProfile(paths, config.DefaultProfileConfig("personal"))

	res, _ := profile.NewResolver(paths, g)
	h, _ := res.Resolve("personal", repo.Identity{RepoID: "repo-ev", RootPath: tmp})
	st, err := Open(h)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	saved, err := st.SaveLearning(ctx, Learning{
		Scope: "repo", RepoID: "repo-ev", Kind: "rule",
		Title: "Evidence joined rule", Content: "Verify multi-day session join",
		Status: "active", Score: 55, Confidence: 0.5,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Seed 3 historical sessions across 2 distinct days (2026-01-01 and 2026-01-04)
	if err := st.WithWriteTx(ctx, func(tx *sql.Tx) error {
		for _, s := range []struct {
			id, started string
		}{
			{"hist-s1", "2026-01-01T09:00:00Z"},
			{"hist-s2", "2026-01-01T17:00:00Z"},
			{"hist-s3", "2026-01-04T11:00:00Z"},
			{"hist-s4-zero", "2026-01-09T11:00:00Z"},
		} {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO sessions(session_id, repo_id, agent_client, started_at, content_hash) VALUES(?, 'repo-ev', 'claude', ?, ?)`,
				s.id, s.started, s.id,
			); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// AddEvidence stamps created_at = time.Now(), so LEFT JOIN sessions must recover historical started_at dates
	for _, sid := range []string{"hist-s1", "hist-s2", "hist-s3"} {
		if err := st.AddEvidence(ctx, saved.LearningID, sid, "", "git_retained", 8.0, "retained"); err != nil {
			t.Fatalf("AddEvidence(%s): %v", sid, err)
		}
	}
	// Weight=0 (e.g., dream_extracted) must NOT inflate positive distinct session/day counts
	if err := st.AddEvidence(ctx, saved.LearningID, "hist-s4-zero", "", "dream_extracted", 0.0, "initial"); err != nil {
		t.Fatal(err)
	}
	// Negative evidence must be counted in NegativeEvidence only
	if err := st.AddEvidence(ctx, saved.LearningID, "hist-s3", "", "agent_contradicted", -5.0, "minor"); err != nil {
		t.Fatal(err)
	}

	stats, err := st.GetLearningEvidenceStats(ctx, saved.LearningID)
	if err != nil {
		t.Fatalf("GetLearningEvidenceStats: %v", err)
	}
	if stats.DistinctSessions != 3 || stats.DistinctDays != 2 || stats.PositiveEvidence != 3 || stats.NegativeEvidence != 1 {
		t.Fatalf("unexpected evidence stats: %+v (want sessions=3, days=2, pos=3, neg=1)", stats)
	}

	if err := st.UpdateLearningConfidenceAndStatus(ctx, saved.LearningID, 0.92, "verified"); err != nil {
		t.Fatalf("UpdateLearningConfidenceAndStatus: %v", err)
	}
	updated, err := st.GetLearning(ctx, saved.LearningID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Confidence != 0.92 || updated.Status != "verified" {
		t.Fatalf("expected confidence=0.92 status=verified, got conf=%.2f status=%s", updated.Confidence, updated.Status)
	}
}
