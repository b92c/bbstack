package retrieval

import (
	"context"
	"os"
	"path/filepath"
	"testing"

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
	eng.vecCache[h.Name()][l.LearningID] = vec

	hits, err := eng.SearchMemory(ctx, h, "N+1 database roundtrips", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || hits[0].LearningID != l.LearningID {
		t.Fatalf("expected %s at rank 0, got %+v", l.LearningID, hits)
	}
}
