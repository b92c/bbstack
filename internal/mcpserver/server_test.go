package mcpserver

import (
	"context"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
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
}
