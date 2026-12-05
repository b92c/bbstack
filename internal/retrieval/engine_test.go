package retrieval

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/embeddings"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

func TestHybridRetrieval_SemanticAndLexicalRRF(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	_ = config.SaveProfile(paths, config.DefaultProfileConfig("personal"))

	// Seed a dummy local model file so LazyLocalEmbedder activates
	_ = os.WriteFile(filepath.Join(paths.ModelsCacheDir(), "bge-small-en-v1.5-q8.bin"), []byte("weights"), 0o600)

	res, _ := profile.NewResolver(paths, g)
	h, _ := res.Resolve("personal", repo.Identity{RepoID: "r1", DisplayName: "app", RootPath: tmp})

	emb := embeddings.NewLazyLocalEmbedder("bge-small-en-v1.5-q8", paths.ModelsCacheDir())
	eng := NewEngine(emb)
	defer eng.Close()

	st, err := eng.StoreFor(ctx, h)
	if err != nil {
		t.Fatal(err)
	}
	l, err := st.SaveLearning(ctx, storage.Learning{
		Scope:      "repo",
		RepoID:     "r1",
		Kind:       "rule",
		Title:      "Always use gorm.Preload in repository layer",
		Content:    "Call db.Preload explicitly instead of lazy loop queries to prevent N+1 database roundtrips.",
		Tags:       []string{"go", "gorm"},
		Status:     "verified",
		Score:      85,
		Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	vec, err := emb.Embed(ctx, l.Title+" "+l.Content)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveEmbedding(ctx, l.LearningID, emb.ModelID(), vec)
	eng.vecCache[h.Name()][l.LearningID] = storage.EmbeddingEntry{Scope: "repo", RepoID: "r1", Vec: vec}

	hits, err := eng.SearchMemory(ctx, h, "r1", "N+1 database roundtrips", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || hits[0].LearningID != l.LearningID {
		t.Fatalf("expected %s at rank 0, got %+v", l.LearningID, hits)
	}
}

func TestEngine_CandidateStatusCrossRepoIsolationAndForgetEviction(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	_ = config.SaveProfile(paths, config.DefaultProfileConfig("personal"))
	_ = os.WriteFile(filepath.Join(paths.ModelsCacheDir(), "bge-small-en-v1.5-q8.bin"), []byte("weights"), 0o600)

	res, _ := profile.NewResolver(paths, g)
	h, _ := res.Resolve("personal", repo.Identity{RepoID: "repo-a", DisplayName: "a", RootPath: tmp})
	emb := embeddings.NewLazyLocalEmbedder("bge-small-en-v1.5-q8", paths.ModelsCacheDir())
	eng := NewEngine(emb)
	defer eng.Close()

	// 1. bbstack_record_event must persist learning as "candidate", NOT "active"
	recRes, err := eng.RecordEvent(ctx, h, repo.Identity{RepoID: "repo-a", DisplayName: "a"}, "decision", "Use explicit context timeouts in repo-a", nil, "unknown")
	if err != nil {
		t.Fatalf("RecordEvent: %v", err)
	}
	st, _ := eng.StoreFor(ctx, h)
	recorded, err := st.GetLearning(ctx, recRes.LearningID)
	if err != nil {
		t.Fatalf("GetLearning: %v", err)
	}
	if recorded.Status != "candidate" {
		t.Fatalf("expected candidate status from RecordEvent, got %q", recorded.Status)
	}

	// 2. Repo-scoped active learning in repo-b must NOT leak into repo-a SearchMemory or FeedbackMemory
	lB, err := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: "repo-b", Kind: "rule",
		Title: "REPO_B_SECRET_ISOLATION_NEEDLE", Content: "Secret rule only for repo-b.",
		Tags: []string{"isolation"}, Status: "verified", Score: 90, Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	vecB, _ := emb.Embed(ctx, lB.Title+" "+lB.Content)
	_ = st.SaveEmbedding(ctx, lB.LearningID, emb.ModelID(), vecB)
	eng.mu.Lock()
	eng.vecCache[h.Name()][lB.LearningID] = storage.EmbeddingEntry{Scope: "repo", RepoID: "repo-b", Vec: vecB}
	eng.mu.Unlock()

	hitsA, err := eng.SearchMemory(ctx, h, "repo-a", "REPO_B_SECRET_ISOLATION_NEEDLE", "", 10)
	if err != nil || len(hitsA) != 0 {
		t.Fatalf("expected 0 hits in repo-a for repo-b learning, got %d (err=%v)", len(hitsA), err)
	}
	if err := eng.FeedbackMemory(ctx, h, "repo-a", lB.LearningID, "wrong", "cross-repo"); err == nil {
		t.Fatal("expected FeedbackMemory from repo-a on repo-b learning to be denied")
	}

	// 3. Forget (DeleteLearningFromSearch) must prevent stale vecCache hits even without restarting Engine
	lA, _ := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: "repo-a", Kind: "rule",
		Title: "FORGOTTEN_NEEDLE_98765", Content: "Should disappear immediately on forget.",
		Tags: []string{"forget"}, Status: "verified", Score: 90, Confidence: 0.9,
	})
	vecA, _ := emb.Embed(ctx, lA.Title+" "+lA.Content)
	_ = st.SaveEmbedding(ctx, lA.LearningID, emb.ModelID(), vecA)
	eng.mu.Lock()
	eng.vecCache[h.Name()][lA.LearningID] = storage.EmbeddingEntry{Scope: "repo", RepoID: "repo-a", Vec: vecA}
	eng.mu.Unlock()

	if err := st.DeleteLearningFromSearch(ctx, lA.LearningID); err != nil {
		t.Fatal(err)
	}
	hitsAfterForget, err := eng.SearchMemory(ctx, h, "repo-a", "FORGOTTEN_NEEDLE_98765", "", 1000000)
	if err != nil {
		t.Fatal(err)
	}
	if len(hitsAfterForget) != 0 {
		t.Fatalf("expected forgotten learning to be evicted from vecCache search, got %+v", hitsAfterForget)
	}
	_ = time.Millisecond
}
