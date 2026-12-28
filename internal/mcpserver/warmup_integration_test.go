package mcpserver_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/embeddings"
	"github.com/b92c/bbstack/internal/mcpserver"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/retrieval"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPServer_RealEngineWarmupCloseAndConcurrentGetContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()

	repoDir := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match.Paths = []string{repoDir + "/**"}
	_ = config.SaveProfile(paths, pCfg)

	res, err := profile.NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(repoDir)

	// 1. Immediate eng.Close() right after mcpserver.New(...) must be race-free and leak-free.
	for i := 0; i < 10; i++ {
		eng := retrieval.NewEngine(embeddings.NoopEmbedder{})
		_ = mcpserver.New(mcpserver.Options{
			Paths:         paths,
			Resolver:      res,
			LockedProfile: "personal",
			Memory:        eng,
			Version:       "test",
		})
		eng.Close()
	}

	// 2. Concurrent bbstack_get_context calls racing with StartWarmProfile on a real Engine.
	eng := retrieval.NewEngine(embeddings.NoopEmbedder{})
	defer eng.Close()

	srv := mcpserver.New(mcpserver.Options{
		Paths:         paths,
		Resolver:      res,
		LockedProfile: "personal",
		Memory:        eng,
		Version:       "test",
	})
	t1, t2 := mcp.NewInMemoryTransports()
	go func() {
		_ = srv.MCPServer().Run(ctx, t1)
	}()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-race", Version: "1.0"}, nil)
	session, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer func() { _ = session.Close() }()

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name:      "bbstack_get_context",
				Arguments: map[string]any{"repo_path": repoDir, "task_hint": "warmup race"},
			})
			if err != nil {
				errs <- err
				return
			}
			if res.IsError {
				errs <- os.ErrInvalid
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent bbstack_get_context failed: %v", err)
	}
}
