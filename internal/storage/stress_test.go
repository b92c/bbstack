package storage

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
)

func TestStore_ConcurrentWALReadersAndWriters(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	_ = config.SaveProfile(paths, config.DefaultProfileConfig("personal"))

	res, _ := profile.NewResolver(paths, g)
	h, _ := res.Resolve("personal", repo.Identity{RepoID: "stress-1", DisplayName: "stress", RootPath: tmp})
	st, err := Open(h)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_, _ = st.SaveLearning(ctx, Learning{
		Scope:   "repo",
		RepoID:  "stress-1",
		Kind:    "rule",
		Title:   "Use BEGIN IMMEDIATE in WAL transactions",
		Content: "Avoid SQLITE_BUSY under concurrent multi-terminal writes.",
		Tags:    []string{"sqlite", "wal"},
		Status:  "verified",
		Score:   80,
	})

	var errCount atomic.Int64
	var wg sync.WaitGroup
	runCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()

	for r := 0; r < 8; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for runCtx.Err() == nil {
				if _, err := st.SearchFTS5(runCtx, "SQLITE_BUSY WAL", "", "stress-1", 5); err != nil && runCtx.Err() == nil {
					errCount.Add(1)
				}
			}
		}()
	}
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			i := 0
			for runCtx.Err() == nil {
				_, _, err := st.RecordEvent(runCtx, fmt.Sprintf("s-%d", id), repo.Identity{RepoID: "stress-1"}, "mcp_agent", "decision", fmt.Sprintf("Event %d-%d", id, i), nil)
				if err != nil && runCtx.Err() == nil {
					errCount.Add(1)
				}
				i++
			}
		}(w)
	}
	wg.Wait()

	if errCount.Load() > 0 {
		t.Fatalf("expected 0 WAL concurrency errors, got %d", errCount.Load())
	}
}
