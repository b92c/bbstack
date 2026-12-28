package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

func TestMCPServer_LatencyTelemetryAndZeroStdoutPollution(t *testing.T) {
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
	srv := New(Options{Paths: paths, Resolver: res, LockedProfile: "personal", Memory: &stubMemoryBackend{}, Version: "test"})
	t1, t2 := mcp.NewInMemoryTransports()
	go func() {
		_ = srv.MCPServer().Run(ctx, t1)
	}()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-lat", Version: "1.0"}, nil)
	session, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	// Capture os.Stdout around MCP tool calls to guarantee zero non-JSON-RPC pollution
	origStdout := os.Stdout
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = wOut

	_, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "bbstack_get_context",
		Arguments: map[string]any{"repo_path": tmp, "task_hint": "check latency"},
	})
	if err != nil {
		_ = wOut.Close()
		os.Stdout = origStdout
		t.Fatalf("bbstack_get_context: %v", err)
	}
	_, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "bbstack_search_memory",
		Arguments: map[string]any{"repo_path": tmp, "query": "test"},
	})
	if err != nil {
		_ = wOut.Close()
		os.Stdout = origStdout
		t.Fatalf("bbstack_search_memory: %v", err)
	}

	_ = wOut.Close()
	os.Stdout = origStdout
	var stdoutBuf bytes.Buffer
	_, _ = io.Copy(&stdoutBuf, rOut)
	_ = rOut.Close()
	if stdoutBuf.Len() != 0 {
		t.Fatalf("expected 0 bytes written to stdout during MCP tool calls, got %q", stdoutBuf.String())
	}

	latPath := filepath.Join(paths.StateDir, "latency-personal.jsonl")
	b, err := os.ReadFile(latPath)
	if err != nil {
		t.Fatalf("read %s: %v", latPath, err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 MCP latency entries, got %d: %s", len(lines), string(b))
	}
	ops := make(map[string]bool)
	for _, line := range lines {
		var entry mcpLatencyEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("invalid latency line %q: %v", line, err)
		}
		if entry.Kind != "mcp" || entry.Profile != "personal" || entry.DurationMS < 0 {
			t.Fatalf("unexpected latency entry: %+v", entry)
		}
		ops[entry.Op] = true
	}
	if !ops["bbstack_get_context"] || !ops["bbstack_search_memory"] {
		t.Fatalf("missing expected MCP op telemetry: %+v", ops)
	}
}

type stubWarmingMemoryBackend struct {
	stubMemoryBackend
	gate        chan struct{}
	done        chan struct{}
	mu          sync.Mutex
	calls       int
	lastHandle  *profile.Handle
	lastTimeout time.Duration
}

func (s *stubWarmingMemoryBackend) StartWarmProfile(h *profile.Handle, timeout time.Duration) {
	done := make(chan struct{})
	s.mu.Lock()
	s.done = done
	s.mu.Unlock()
	go func() {
		defer close(done)
		if s.gate != nil {
			<-s.gate
		}
		s.mu.Lock()
		s.calls++
		s.lastHandle = h
		s.lastTimeout = timeout
		s.mu.Unlock()
	}()
}

func TestMCPServer_AsyncWarmup(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()

	repoDir := filepath.Join(tmp, "personal-repo")
	outsideDir := t.TempDir()
	_ = os.MkdirAll(repoDir, 0o755)

	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match.Paths = []string{repoDir + "/**"}
	_ = config.SaveProfile(paths, pCfg)

	res, err := profile.NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Explicit LockedProfile warms asynchronously even when cwd is outside match.paths,
	// and New() returns immediately without blocking on StartWarmProfile.
	t.Chdir(outsideDir)
	gate := make(chan struct{})
	warmer := &stubWarmingMemoryBackend{gate: gate}
	start := time.Now()
	_ = New(Options{Paths: paths, Resolver: res, LockedProfile: "personal", Memory: warmer, Version: "test"})
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		close(gate)
		t.Fatalf("New() blocked on async warmup: %v", elapsed)
	}
	warmer.mu.Lock()
	done1 := warmer.done
	warmer.mu.Unlock()
	if done1 == nil {
		close(gate)
		t.Fatal("expected async warmup goroutine to start for LockedProfile")
	}
	close(gate)
	<-done1

	warmer.mu.Lock()
	if warmer.calls != 1 || warmer.lastHandle == nil || warmer.lastHandle.IsQuarantined() || warmer.lastHandle.Name() != "personal" || warmer.lastTimeout != 5*time.Second {
		warmer.mu.Unlock()
		t.Fatalf("unexpected warmup state: calls=%d handle=%+v timeout=%v", warmer.calls, warmer.lastHandle, warmer.lastTimeout)
	}
	warmer.mu.Unlock()

	// 2. Auto-pinned profile from cwd warms asynchronously.
	t.Chdir(repoDir)
	autoWarmer := &stubWarmingMemoryBackend{}
	_ = New(Options{Paths: paths, Resolver: res, Memory: autoWarmer, Version: "test"})
	autoWarmer.mu.Lock()
	done2 := autoWarmer.done
	autoWarmer.mu.Unlock()
	if done2 == nil {
		t.Fatal("expected async warmup goroutine to start for auto-pinned profile")
	}
	<-done2
	autoWarmer.mu.Lock()
	if autoWarmer.calls != 1 || autoWarmer.lastHandle == nil || autoWarmer.lastHandle.Name() != "personal" {
		autoWarmer.mu.Unlock()
		t.Fatalf("unexpected auto warmup state: calls=%d handle=%+v", autoWarmer.calls, autoWarmer.lastHandle)
	}
	autoWarmer.mu.Unlock()

	// 3. Quarantined startup skips warmup entirely.
	t.Chdir(outsideDir)
	qWarmer := &stubWarmingMemoryBackend{}
	_ = New(Options{Paths: paths, Resolver: res, Memory: qWarmer, Version: "test"})
	qWarmer.mu.Lock()
	done3 := qWarmer.done
	calls3 := qWarmer.calls
	qWarmer.mu.Unlock()
	if done3 != nil {
		<-done3
		t.Fatal("expected quarantined session not to start warmup")
	}
	if calls3 != 0 {
		t.Fatalf("expected 0 warmup calls in quarantined session, got %d", calls3)
	}
}
