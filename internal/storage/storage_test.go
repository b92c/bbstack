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
	hits, err := st.SearchFTS5(ctx, "gorm.Preload N+1", "", 5)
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
}
