package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/b92c/bbstack/internal/compiler"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPServer_InMemoryToolsAndResources(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match.Paths = []string{tmp + "/**"}
	_ = config.SaveProfile(paths, pCfg)

	res, err := profile.NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(tmp)
	srv := New(Options{Paths: paths, Resolver: res, Version: "test"})
	t1, t2 := mcp.NewInMemoryTransports()

	go func() {
		_ = srv.MCPServer().Run(ctx, t1)
	}()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	session, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer session.Close()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools.Tools) < 6 {
		t.Fatalf("expected >= 6 tools, got %d", len(tools.Tools))
	}

	callRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "bbstack_get_context",
		Arguments: map[string]any{"repo_path": tmp, "task_hint": "init"},
	})
	if err != nil {
		t.Fatalf("CallTool bbstack_get_context: %v", err)
	}
	if callRes.IsError {
		t.Fatalf("unexpected tool error: %+v", callRes)
	}

	// Test LockedProfile blocks both cross-profile pivots and unmatched/quarantined repos
	workDir := filepath.Join(tmp, "work-repo")
	evilDir := t.TempDir() // Outside tmp so it does not match personal's path glob
	_ = os.MkdirAll(workDir, 0o755)

	g2 := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal", "work"}}
	_ = config.SaveGlobal(paths, g2)
	wCfg := config.DefaultProfileConfig("work")
	wCfg.Match.Paths = []string{workDir + "/**"}
	_ = config.SaveProfile(paths, wCfg)
	res2, _ := profile.NewResolver(paths, g2)

	lockedSrv := New(Options{Paths: paths, Resolver: res2, LockedProfile: "personal", Version: "test"})
	lt1, lt2 := mcp.NewInMemoryTransports()
	go func() { _ = lockedSrv.MCPServer().Run(ctx, lt1) }()
	lClient := mcp.NewClient(&mcp.Implementation{Name: "test-locked", Version: "1.0"}, nil)
	lSess, err := lClient.Connect(ctx, lt2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lSess.Close()

	// Cross-profile pivot to workDir must fail
	if r1, err := lSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "bbstack_get_context",
		Arguments: map[string]any{"repo_path": workDir},
	}); err == nil && (r1 == nil || !r1.IsError) {
		t.Fatalf("expected cross-profile pivot to workDir to fail, got %+v", r1)
	}

	// Unmatched/quarantined evilDir must also fail under LockedProfile
	if r2, err := lSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "bbstack_get_context",
		Arguments: map[string]any{"repo_path": evilDir},
	}); err == nil && (r2 == nil || !r2.IsError) {
		t.Fatalf("expected quarantined evilDir to be rejected under LockedProfile, got %+v", r2)
	}

	// Startup in quarantined directory must pin lockedQuarantine=true and block pivots to non-quarantined repos
	realWorkDir := t.TempDir()
	wCfg2 := config.DefaultProfileConfig("work")
	wCfg2.Match.Paths = []string{realWorkDir + "/**"}
	_ = config.SaveProfile(paths, wCfg2)
	res3, _ := profile.NewResolver(paths, g2)

	t.Chdir(evilDir)
	qSrv := New(Options{Paths: paths, Resolver: res3, Memory: &stubMemoryBackend{}, Version: "test"})
	qt1, qt2 := mcp.NewInMemoryTransports()
	go func() { _ = qSrv.MCPServer().Run(ctx, qt1) }()
	qClient := mcp.NewClient(&mcp.Implementation{Name: "test-quarantine", Version: "1.0"}, nil)
	qSess, err := qClient.Connect(ctx, qt2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer qSess.Close()

	if r3, err := qSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "bbstack_get_context",
		Arguments: map[string]any{"repo_path": realWorkDir},
	}); err == nil && (r3 == nil || !r3.IsError) {
		t.Fatalf("expected quarantined MCP session to block pivot to realWorkDir, got %+v", r3)
	}
}

type stubMemoryBackend struct{}

func (s *stubMemoryBackend) TopMemoriesForContext(context.Context, *profile.Handle, repo.Identity, string, int) ([]compiler.MemorySnippet, error) {
	return nil, nil
}
func (s *stubMemoryBackend) SearchMemory(context.Context, *profile.Handle, string, string, string, int) ([]MemoryRecord, error) {
	return nil, nil
}
func (s *stubMemoryBackend) RecordEvent(context.Context, *profile.Handle, repo.Identity, string, string, []string, string) (RecordEventResult, error) {
	return RecordEventResult{}, nil
}
func (s *stubMemoryBackend) FeedbackMemory(context.Context, *profile.Handle, string, string, string, string) error {
	return nil
}
func (s *stubMemoryBackend) GetMemoryDetails(context.Context, *profile.Handle, string, string) (string, error) {
	return "", nil
}
