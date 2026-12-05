package storage

import (
	"context"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
)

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
		Content:    "Never embed sk-proj-abcdefghijklmnopqrstuvwxyz1234567890 in tests.",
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
