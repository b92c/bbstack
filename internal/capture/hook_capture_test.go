package capture

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

func TestHandleHook_PreTruncationDLPAndSessionUpsert(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()

	repoDir := filepath.Join(tmp, "work-repo")
	_ = os.MkdirAll(repoDir, 0o755)
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"work"}}
	_ = config.SaveGlobal(paths, g)
	wCfg := config.DefaultProfileConfig("work")
	wCfg.Match.Paths = []string{repoDir + "/**"}
	wCfg.DLP.Mode = "redact_and_log"
	_ = config.SaveProfile(paths, wCfg)

	// 1. session-start on a brand new repo must succeed (upserting repos before sessions FK)
	startPayload, _ := json.Marshal(map[string]any{
		"cwd":        repoDir,
		"session_id": "sess-hook-1",
	})
	if err := HandleHook(ctx, "claude", "session-start", startPayload); err != nil {
		t.Fatalf("session-start failed: %v", err)
	}

	// 2. post-tool with >240-byte payload ending in PEM private key footer must be redacted BEFORE truncation
	pem := "-----BEGIN RSA PRIVATE KEY-----\n" + strings.Repeat("AAAA", 80) + "\n-----END RSA PRIVATE KEY-----"
	toolPayload, _ := json.Marshal(map[string]any{
		"cwd":        repoDir,
		"session_id": "sess-hook-1",
		"tool_name":  "Bash",
		"tool_input": map[string]any{
			"cmd": strings.Repeat("x", 220) + " " + pem,
		},
	})
	if err := HandleHook(ctx, "claude", "post-tool", toolPayload); err != nil {
		t.Fatalf("post-tool failed: %v", err)
	}

	res, _ := profile.NewResolver(paths, g)
	id, _ := repo.ResolveIdentity(ctx, repoDir)
	h, _ := res.ResolveAuto(id)
	st, err := storage.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var storedSummary string
	if err := st.Reader().QueryRowContext(ctx, `SELECT summary FROM events WHERE session_id = 'sess-hook-1' LIMIT 1`).Scan(&storedSummary); err != nil {
		t.Fatalf("query event: %v", err)
	}
	if strings.Contains(storedSummary, "BEGIN RSA PRIVATE KEY") || strings.Contains(storedSummary, "AAAA") {
		t.Fatalf("PEM private key leaked past 240-byte truncation in post-tool: %q", storedSummary)
	}
}

func setupCaptureTestEnv(t *testing.T, initGit bool) (string, config.Paths, config.GlobalConfig) {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()

	repoDir := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if initGit {
		run := func(args ...string) {
			t.Helper()
			c := exec.Command("git", args...)
			c.Dir = repoDir
			if out, err := c.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		run("init", "-b", "main")
		run("config", "user.email", "test@example.com")
		run("config", "user.name", "Tester")
		_ = os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("init\n"), 0o644)
		run("add", "README.md")
		run("commit", "-m", "initial commit")
	}

	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match.Paths = []string{repoDir + "/**"}
	_ = config.SaveProfile(paths, pCfg)
	return repoDir, paths, g
}

func openCaptureStore(t *testing.T, ctx context.Context, paths config.Paths, g config.GlobalConfig, repoDir string) *storage.Store {
	t.Helper()
	res, err := profile.NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}
	id, err := repo.ResolveIdentity(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}
	h, err := res.ResolveAuto(id)
	if err != nil {
		t.Fatal(err)
	}
	st, err := storage.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestHandleHook_AsyncPostToolThenSessionStartBackfill(t *testing.T) {
	ctx := context.Background()
	repoDir, paths, g := setupCaptureTestEnv(t, true)

	// 1. post-tool fires BEFORE session-start: fallback session must have agent_client="claude" (not "hook")
	ptPayload, _ := json.Marshal(map[string]any{
		"cwd":        repoDir,
		"session_id": "sess-race-1",
		"tool_name":  "Bash",
		"tool_input": map[string]any{"command": "go test ./..."},
	})
	if err := HandleHook(ctx, "claude", "post-tool", ptPayload); err != nil {
		t.Fatalf("post-tool: %v", err)
	}

	st := openCaptureStore(t, ctx, paths, g, repoDir)
	var agentClient, headBefore, startedBefore string
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT agent_client, COALESCE(git_head_before, ''), started_at FROM sessions WHERE session_id = 'sess-race-1'`,
	).Scan(&agentClient, &headBefore, &startedBefore); err != nil {
		t.Fatalf("query session after post-tool: %v", err)
	}
	if agentClient != "claude" {
		t.Fatalf("fallback session agent_client = %q, want claude", agentClient)
	}
	if len(headBefore) < 7 {
		t.Fatalf("expected git_head_before populated during post-tool fallback, got %q", headBefore)
	}

	_ = st.Close()

	// 2. session-start completes asynchronously and backfills git_head_before
	ssPayload, _ := json.Marshal(map[string]any{
		"cwd":        repoDir,
		"session_id": "sess-race-1",
	})
	if err := HandleHook(ctx, "claude", "session-start", ssPayload); err != nil {
		t.Fatalf("session-start: %v", err)
	}

	st2 := openCaptureStore(t, ctx, paths, g, repoDir)
	var agentAfter, headAfterStart string
	if err := st2.Reader().QueryRowContext(ctx,
		`SELECT agent_client, COALESCE(git_head_before, '') FROM sessions WHERE session_id = 'sess-race-1'`,
	).Scan(&agentAfter, &headAfterStart); err != nil {
		t.Fatalf("query session after session-start: %v", err)
	}
	if agentAfter != "claude" {
		t.Fatalf("agent_client after session-start = %q, want claude", agentAfter)
	}
	if len(headAfterStart) < 7 {
		t.Fatalf("expected git_head_before to be backfilled, got %q", headAfterStart)
	}

	// 3. Upgrade pre-existing agent_client="hook" -> "claude" on session-start conflict
	_, _, _ = st2.RecordEvent(ctx, "sess-legacy-hook", repo.Identity{RepoID: func() string {
		id, _ := repo.ResolveIdentity(ctx, repoDir)
		return id.RepoID
	}(), RootPath: repoDir, DisplayName: "repo"}, "hook", "tool_exec", "legacy event", nil)
	ssLegacy, _ := json.Marshal(map[string]any{"cwd": repoDir, "session_id": "sess-legacy-hook"})
	if err := HandleHook(ctx, "claude", "session-start", ssLegacy); err != nil {
		t.Fatalf("session-start legacy upgrade: %v", err)
	}
	var upgradedAgent, upgradedHead string
	if err := st2.Reader().QueryRowContext(ctx,
		`SELECT agent_client, COALESCE(git_head_before, '') FROM sessions WHERE session_id = 'sess-legacy-hook'`,
	).Scan(&upgradedAgent, &upgradedHead); err != nil {
		t.Fatal(err)
	}
	if upgradedAgent != "claude" || upgradedHead == "" {
		t.Fatalf("expected legacy 'hook' upgraded to 'claude' with head, got agent=%q head=%q", upgradedAgent, upgradedHead)
	}
}

func TestHandleHook_CommittedFilesChangedAndStructuredStopSummary(t *testing.T) {
	ctx := context.Background()
	repoDir, paths, g := setupCaptureTestEnv(t, true)

	ssPayload, _ := json.Marshal(map[string]any{
		"cwd":        repoDir,
		"session_id": "sess-commit-1",
	})
	if err := HandleHook(ctx, "opencode", "session-start", ssPayload); err != nil {
		t.Fatalf("session-start: %v", err)
	}

	// Create and commit a change during the session so git status is clean at stop
	if err := os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\nfunc ok() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = repoDir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("add", "main.go")
	runGit("commit", "-m", "feat: add ok")

	stopPayload, _ := json.Marshal(map[string]any{
		"cwd":                   repoDir,
		"session_id":            "sess-commit-1",
		"artifactDirectoryPath": "/tmp/boilerplate",
		"continuationActive":    false,
	})
	if err := HandleHook(ctx, "opencode", "stop", stopPayload); err != nil {
		t.Fatalf("stop: %v", err)
	}

	st := openCaptureStore(t, ctx, paths, g, repoDir)
	var filesJSON, summaryRaw string
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT COALESCE(files_changed, '[]'), COALESCE(summary_raw, '') FROM sessions WHERE session_id = 'sess-commit-1'`,
	).Scan(&filesJSON, &summaryRaw); err != nil {
		t.Fatal(err)
	}

	var files []string
	if err := json.Unmarshal([]byte(filesJSON), &files); err != nil {
		t.Fatalf("invalid files_changed JSON %q: %v", filesJSON, err)
	}
	if len(files) != 1 || files[0] != "main.go" {
		t.Fatalf("expected committed files_changed=[\"main.go\"], got %v", files)
	}
	if strings.Contains(summaryRaw, "artifactDirectoryPath") {
		t.Fatalf("summary_raw still contains boilerplate JSON: %q", summaryRaw)
	}
	if !strings.Contains(summaryRaw, "agent=opencode") || !strings.Contains(summaryRaw, "commits=") || !strings.Contains(summaryRaw, "main.go") {
		t.Fatalf("expected structured stop summary with agent/commits/files_changed, got %q", summaryRaw)
	}
}

func TestHandleHook_ChildRepoAttributionAndScratchFiltering(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", filepath.Join(tmp, "bb"))
	fakeHome := filepath.Join(tmp, "home")
	t.Setenv("HOME", fakeHome)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()

	wsDir := filepath.Join(tmp, "repos")
	childDir := filepath.Join(wsDir, "app")
	if err := os.MkdirAll(childDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = childDir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Tester")
	if err := os.WriteFile(filepath.Join(childDir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "main.go")
	runGit("commit", "-m", "initial")

	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, g)
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match.Paths = []string{wsDir + "/**"}
	_ = config.SaveProfile(paths, pCfg)

	// 1. cd + read-only git status must be filtered out
	cdStatusPayload, _ := json.Marshal(map[string]any{
		"conversationId": "sess-parent-1",
		"workspacePaths": []string{wsDir},
		"toolCall": map[string]any{
			"name": "run_command",
			"args": map[string]any{"CommandLine": "cd " + childDir + " && git status --short"},
		},
	})
	if err := HandleHook(ctx, "antigravity", "post-tool", cdStatusPayload); err != nil {
		t.Fatalf("cd git status hook: %v", err)
	}

	// 2. edit_file under ~/.gemini scratch must be ignored
	scratchFile := filepath.Join(fakeHome, ".gemini", "antigravity", "brain", "abc", "PLAN.md")
	scratchPayload, _ := json.Marshal(map[string]any{
		"conversationId": "sess-parent-1",
		"workspacePaths": []string{wsDir},
		"toolCall": map[string]any{
			"name": "edit_file",
			"args": map[string]any{"Path": scratchFile, "Target": "old", "Replacement": "new"},
		},
	})
	if err := HandleHook(ctx, "antigravity", "post-tool", scratchPayload); err != nil {
		t.Fatalf("scratch edit hook: %v", err)
	}

	// 2b. edit_file targeting an unmatched directory outside the profile must also be ignored
	outsideFile := filepath.Join(t.TempDir(), "outside.md")
	outsidePayload, _ := json.Marshal(map[string]any{
		"conversationId": "sess-parent-1",
		"workspacePaths": []string{wsDir},
		"toolCall": map[string]any{
			"name": "edit_file",
			"args": map[string]any{"Path": outsideFile, "Target": "a", "Replacement": "b"},
		},
	})
	if err := HandleHook(ctx, "antigravity", "post-tool", outsidePayload); err != nil {
		t.Fatalf("outside edit hook: %v", err)
	}

	// 3. edit_file inside child Git repo must attribute to childDir, record clean summary & files_json, and backfill git_head_before
	editPayload, _ := json.Marshal(map[string]any{
		"conversationId": "sess-parent-1",
		"workspacePaths": []string{wsDir},
		"toolCall": map[string]any{
			"name": "edit_file",
			"args": map[string]any{
				"Path":        filepath.Join(childDir, "main.go"),
				"Target":      "package main",
				"Replacement": "package main // updated",
			},
		},
	})
	if err := HandleHook(ctx, "antigravity", "post-tool", editPayload); err != nil {
		t.Fatalf("child edit hook: %v", err)
	}

	st := openCaptureStore(t, ctx, paths, g, childDir)
	childID, _ := repo.ResolveIdentity(ctx, childDir)

	var eventCount int
	if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE session_id = 'sess-parent-1'`).Scan(&eventCount); err != nil {
		t.Fatal(err)
	}
	if eventCount != 1 {
		t.Fatalf("expected exactly 1 captured event (filtering cd+status and scratch), got %d", eventCount)
	}

	var evRepoID, evSummary, evFiles string
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT repo_id, summary, COALESCE(files_json, '[]') FROM events WHERE session_id = 'sess-parent-1'`,
	).Scan(&evRepoID, &evSummary, &evFiles); err != nil {
		t.Fatal(err)
	}
	if evRepoID != childID.RepoID {
		t.Fatalf("event repo_id = %q, want child %q", evRepoID, childID.RepoID)
	}
	if evSummary != "[edit_file] main.go" {
		t.Fatalf("event summary = %q, want %q", evSummary, "[edit_file] main.go")
	}
	if evFiles != `["main.go"]` {
		t.Fatalf("event files_json = %q, want [\"main.go\"]", evFiles)
	}

	var sessRepoID, sessHeadBefore string
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT repo_id, COALESCE(git_head_before, '') FROM sessions WHERE session_id = 'sess-parent-1'`,
	).Scan(&sessRepoID, &sessHeadBefore); err != nil {
		t.Fatal(err)
	}
	if sessRepoID != childID.RepoID || len(sessHeadBefore) < 7 {
		t.Fatalf("expected session attributed to child repo with git_head_before, got repo=%q head=%q", sessRepoID, sessHeadBefore)
	}
}

func TestHandleHook_NoiseFiltering(t *testing.T) {
	ctx := context.Background()
	repoDir, paths, g := setupCaptureTestEnv(t, false)

	cases := []struct {
		name        string
		toolName    string
		toolInput   any
		wantCapture bool
	}{
		// Read-only tools skipped
		{name: "view_file", toolName: "view_file", toolInput: map[string]any{"AbsolutePath": "/tmp/a.go"}, wantCapture: false},
		{name: "grep_search", toolName: "grep_search", toolInput: map[string]any{"Query": "HandleHook"}, wantCapture: false},
		{name: "list_dir", toolName: "list_dir", toolInput: map[string]any{"DirectoryPath": "/tmp"}, wantCapture: false},
		{name: "view_file_outline", toolName: "view_file_outline", toolInput: map[string]any{"AbsolutePath": "/tmp/a.go"}, wantCapture: false},
		{name: "find_by_name", toolName: "find_by_name", toolInput: map[string]any{"SearchDirectory": "/tmp"}, wantCapture: false},
		{name: "Read", toolName: "Read", toolInput: map[string]any{"file_path": "/tmp/a.go"}, wantCapture: false},
		{name: "TodoWrite", toolName: "TodoWrite", toolInput: map[string]any{"todos": []string{}}, wantCapture: false},
		{name: "bbstack_get_context", toolName: "bbstack_get_context", toolInput: map[string]any{"repo_path": "/tmp"}, wantCapture: false},
		{name: "mcp__bbstack__bbstack_get_context", toolName: "mcp__bbstack__bbstack_get_context", toolInput: map[string]any{"repo_path": "/tmp"}, wantCapture: false},
		{name: "mcp__bbstack__bbstack_search_memory", toolName: "mcp__bbstack__bbstack_search_memory", toolInput: map[string]any{"query": "sqlite"}, wantCapture: false},
		// Read-only shell commands skipped
		{name: "ls -la", toolName: "Bash", toolInput: map[string]any{"command": "ls -la"}, wantCapture: false},
		{name: "cat foo", toolName: "Bash", toolInput: map[string]any{"command": "cat foo"}, wantCapture: false},
		{name: "git status", toolName: "run_command", toolInput: map[string]any{"CommandLine": "git status"}, wantCapture: false},
		{name: "bbstack doctor", toolName: "Bash", toolInput: map[string]any{"command": "bbstack doctor"}, wantCapture: false},
		{name: "git log pipe head", toolName: "Bash", toolInput: map[string]any{"command": "git log -n 5 | head -n 3"}, wantCapture: false},
		{name: "opencode shell cat", toolName: "shell", toolInput: map[string]any{"command": "cat index.html"}, wantCapture: false},
		{name: "opencode shell git log", toolName: "shell", toolInput: map[string]any{"command": "git log -n 3 --oneline"}, wantCapture: false},
		// Mutating commands captured
		{name: "go test ./...", toolName: "Bash", toolInput: map[string]any{"command": "go test ./..."}, wantCapture: true},
		{name: "opencode shell go test", toolName: "shell", toolInput: map[string]any{"command": "go test ./..."}, wantCapture: true},
		{name: "git commit", toolName: "run_command", toolInput: map[string]any{"CommandLine": "git commit -m fix"}, wantCapture: true},
		{name: "ls > out.txt", toolName: "Bash", toolInput: map[string]any{"command": "ls > out.txt"}, wantCapture: true},
		{name: "write_file", toolName: "write_file", toolInput: map[string]any{"TargetFile": "foo.go"}, wantCapture: true},
	}

	st := openCaptureStore(t, ctx, paths, g, repoDir)
	_ = st.Close()

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sessID := "sess-noise-" + tc.name + "-" + string(rune('a'+i))
			payload, _ := json.Marshal(map[string]any{
				"cwd":        repoDir,
				"session_id": sessID,
				"tool_name":  tc.toolName,
				"tool_input": tc.toolInput,
			})
			if err := HandleHook(ctx, "claude", "post-tool", payload); err != nil {
				t.Fatalf("HandleHook(%s): %v", tc.name, err)
			}

			checkSt := openCaptureStore(t, ctx, paths, g, repoDir)
			var count int
			if err := checkSt.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE session_id = ?`, sessID).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if tc.wantCapture && count != 1 {
				t.Fatalf("case %q: expected event to be captured (count=1), got %d", tc.name, count)
			}
			if !tc.wantCapture && count != 0 {
				t.Fatalf("case %q: expected read-only noise to be skipped (count=0), got %d", tc.name, count)
			}
		})
	}
}
