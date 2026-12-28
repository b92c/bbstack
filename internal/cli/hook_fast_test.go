package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
)

func TestExtractCwdFromPayload_WorkspacePaths(t *testing.T) {
	payload := []byte(`{"conversationId":"conv-1","workspacePaths":["/tmp/ws-a","/tmp/ws-b"]}`)
	if got := extractCwdFromPayload(payload); got != "/tmp/ws-a" {
		t.Fatalf("extractCwdFromPayload() = %q, want /tmp/ws-a", got)
	}
}

func TestRunHookFastPath_AntigravityContracts(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "cfg"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "cache"))

	captureOut := func(args []string, stdin string, h HookHandler) string {
		t.Helper()
		origStdout := os.Stdout
		origStdin := os.Stdin
		rOut, wOut, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		rIn, wIn, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(wIn, stdin)
		_ = wIn.Close()
		os.Stdout = wOut
		os.Stdin = rIn
		runErr := RunHookFastPath(args, h)
		_ = wOut.Close()
		os.Stdout = origStdout
		os.Stdin = origStdin
		_ = rIn.Close()
		if runErr != nil {
			t.Fatalf("RunHookFastPath(%v) error: %v", args, runErr)
		}
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, rOut)
		_ = rOut.Close()
		return strings.TrimSpace(buf.String())
	}

	// SessionStart with no config must still emit valid JSON object
	ssFallback := captureOut([]string{"antigravity", "session-start"}, `{"workspacePaths":["`+tmp+`"]}`, nil)
	if ssFallback != "{}" {
		t.Fatalf("session-start fallback = %q, want {}", ssFallback)
	}

	// PostToolUse must emit {} and still invoke captureHandler
	called := false
	ptOut := captureOut([]string{"antigravity", "post-tool"}, `{"conversationId":"c1","toolCall":{"name":"run_command","args":{"CommandLine":"go test"}},"workspacePaths":["`+tmp+`"]}`, func(_ context.Context, agent, event string, payload []byte) error {
		called = agent == "antigravity" && event == "post-tool" && strings.Contains(string(payload), "run_command")
		return nil
	})
	if ptOut != "{}" {
		t.Fatalf("post-tool output = %q, want {}", ptOut)
	}
	if !called {
		t.Fatal("expected captureHandler to be called for post-tool")
	}

	// Stop must emit {"decision":"allow"}
	stopOut := captureOut([]string{"antigravity", "stop"}, `{"conversationId":"c1","workspacePaths":["`+tmp+`"]}`, nil)
	var stopParsed map[string]any
	if err := json.Unmarshal([]byte(stopOut), &stopParsed); err != nil {
		t.Fatalf("invalid stop JSON %q: %v", stopOut, err)
	}
	if stopParsed["decision"] != "allow" {
		t.Fatalf("stop decision = %v, want allow", stopParsed["decision"])
	}
}

func TestRunHookFastPath_NilHandlerAndLatencyTelemetry(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Join(tmp, "repos", "app")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	if err := config.SaveGlobal(paths, g); err != nil {
		t.Fatal(err)
	}
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match.Paths = []string{filepath.ToSlash(filepath.Join(tmp, "repos")) + "/**"}
	if err := config.SaveProfile(paths, pCfg); err != nil {
		t.Fatal(err)
	}

	runHook := func(args []string, stdin string, h HookHandler, useCLI bool) string {
		t.Helper()
		origStdout := os.Stdout
		origStdin := os.Stdin
		rOut, wOut, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		rIn, wIn, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(wIn, stdin)
		_ = wIn.Close()
		os.Stdout = wOut
		os.Stdin = rIn
		var runErr error
		if useCLI {
			runErr = RunHookFastPathCLI(args, h)
		} else {
			runErr = RunHookFastPath(args, h)
		}
		_ = wOut.Close()
		os.Stdout = origStdout
		os.Stdin = origStdin
		_ = rIn.Close()
		if runErr != nil {
			t.Fatalf("runHook(%v) error: %v", args, runErr)
		}
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, rOut)
		_ = rOut.Close()
		return strings.TrimSpace(buf.String())
	}

	// 1. captureHandler == nil on configured repo emits L0 JSON and logs latency-<profile>.jsonl
	payload := `{"cwd":"` + filepath.ToSlash(repoDir) + `","session_id":"s-fast-1"}`
	out := runHook([]string{"claude", "session-start"}, payload, nil, false)
	var claudeResp map[string]any
	if err := json.Unmarshal([]byte(out), &claudeResp); err != nil {
		t.Fatalf("invalid claude session-start output %q: %v", out, err)
	}
	hookOut, ok := claudeResp["hookSpecificOutput"].(map[string]any)
	if !ok || !strings.Contains(hookOut["additionalContext"].(string), "Profile: personal") {
		t.Fatalf("expected L0 context for personal profile, got %v", claudeResp)
	}

	latPath := filepath.Join(tmp, "state", "latency-personal.jsonl")
	latBytes, err := os.ReadFile(latPath)
	if err != nil {
		t.Fatalf("expected latency log at %s: %v", latPath, err)
	}
	var latEntry hookLatencyEntry
	if err := json.Unmarshal(bytes.TrimSpace(latBytes), &latEntry); err != nil {
		t.Fatalf("invalid latency JSONL %q: %v", string(latBytes), err)
	}
	if latEntry.Kind != "hook" || latEntry.Op != "session-start" || latEntry.Agent != "claude" || latEntry.Profile != "personal" {
		t.Fatalf("unexpected latency entry: %+v", latEntry)
	}

	// 2. RunHookFastPathCLI inside *.test binary must NOT self-re-exec; runs handler synchronously
	handlerCalled := false
	_ = runHook([]string{"opencode", "session-start"}, payload, func(_ context.Context, agent, event string, p []byte) error {
		handlerCalled = agent == "opencode" && event == "session-start" && strings.Contains(string(p), "s-fast-1")
		return nil
	}, true)
	if !handlerCalled {
		t.Fatal("expected RunHookFastPathCLI in .test binary to invoke captureHandler synchronously without re-exec loop")
	}

	// 3. Symlink safety: latency-<safeProfile>.jsonl symlink must not be written through
	evilTarget := filepath.Join(tmp, "evil-latency-target.txt")
	quarantineLat := filepath.Join(tmp, "state", "latency-quarantine.jsonl")
	if err := os.Symlink(evilTarget, quarantineLat); err != nil {
		t.Fatal(err)
	}
	recordHookLatency(filepath.Join(tmp, "state"), "session-start", "claude", "../bad/profile", 5_000_000)
	if _, err := os.Stat(evilTarget); err == nil {
		t.Fatal("recordHookLatency followed symlink target!")
	}
}

func TestHookPayloadFileAndProfileSanitization(t *testing.T) {
	// Profile sanitization must restrict to [a-zA-Z0-9_-]
	cases := []struct {
		in   string
		want string
	}{
		{"personal", "personal"},
		{"work_1-prod", "work_1-prod"},
		{"", "quarantine"},
		{".", "quarantine"},
		{"..", "quarantine"},
		{"../evil", "evil"},
		{"bad profile!", "quarantine"},
		{"a;b", "quarantine"},
	}
	for _, tc := range cases {
		if got := sanitizeLatencyProfile(tc.in); got != tc.want {
			t.Errorf("sanitizeLatencyProfile(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// --capture-only + --payload-file (> 8KB) must read payload and clean up temp file
	largeContent := `{"cwd":"/tmp/demo","big":"` + strings.Repeat("a", hookPipeThreshold+1024) + `"}`
	tf, err := os.CreateTemp("", "bbstack-test-payload-*.json")
	if err != nil {
		t.Fatal(err)
	}
	tmpPayload := tf.Name()
	if _, err := tf.WriteString(largeContent); err != nil {
		t.Fatal(err)
	}
	_ = tf.Close()

	var gotPayload []byte
	if err := RunHookFastPath([]string{"claude", "session-start", "--capture-only", "--payload-file", tmpPayload}, func(_ context.Context, agent, event string, payload []byte) error {
		gotPayload = append([]byte(nil), payload...)
		return nil
	}); err != nil {
		t.Fatalf("RunHookFastPath --capture-only --payload-file: %v", err)
	}
	if string(gotPayload) != largeContent {
		t.Fatalf("payload mismatch: got len %d, want len %d", len(gotPayload), len(largeContent))
	}
	if _, err := os.Stat(tmpPayload); !os.IsNotExist(err) {
		t.Fatalf("expected temp payload file %s to be removed after capture-only read", tmpPayload)
	}

	// Pipe threshold (<= 8KB) vs > 8KB check & symlink / outside-temp rejection
	smallFile, err := os.CreateTemp("", "bbstack-small-*.json")
	if err != nil {
		t.Fatal(err)
	}
	smallPath := smallFile.Name()
	smallData := strings.Repeat("b", hookPipeThreshold)
	_, _ = smallFile.WriteString(smallData)
	_ = smallFile.Close()
	if got := readHookPayload(smallPath, true); string(got) != smallData {
		t.Fatalf("readHookPayload(<=8KB) len = %d, want %d", len(got), len(smallData))
	}
	if _, err := os.Stat(smallPath); !os.IsNotExist(err) {
		t.Fatalf("expected small temp file %s removed", smallPath)
	}

	// Symlink inside temp dir must be rejected (not read) and removed when removeAfter=true
	base := t.TempDir()
	scopedTmp := filepath.Join(base, "scoped-tmp")
	outsideDir := filepath.Join(base, "outside-dir")
	_ = os.MkdirAll(scopedTmp, 0o700)
	_ = os.MkdirAll(outsideDir, 0o700)
	t.Setenv("TMPDIR", scopedTmp)

	realOutside := filepath.Join(outsideDir, "outside.json")
	_ = os.WriteFile(realOutside, []byte(`{"secret":"nope"}`), 0o600)
	symInTmp := filepath.Join(scopedTmp, "bbstack-test-sym.json")
	_ = os.Remove(symInTmp)
	if err := os.Symlink(realOutside, symInTmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(symInTmp) }()
	if got := readHookPayload(symInTmp, true); len(got) != 0 {
		t.Fatalf("expected symlink payload-file to be rejected, got %q", string(got))
	}

	// Non-temp path (outside TMPDIR) must be rejected
	if got := readHookPayload(realOutside, false); len(got) != 0 {
		t.Fatalf("expected non-temp payload-file to be rejected, got %q", string(got))
	}
}

func TestHookPayloadFile_CaptureOnlyDoesNotDeleteOutsideTempDir(t *testing.T) {
	base := t.TempDir()
	scopedTmp := filepath.Join(base, "scoped-tmp")
	outsideDir := filepath.Join(base, "outside-dir")
	if err := os.MkdirAll(scopedTmp, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", scopedTmp)

	outsideFile := filepath.Join(outsideDir, "important.json")
	if err := os.WriteFile(outsideFile, []byte(`{"keep":"me"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	called := false
	err := RunHookFastPath([]string{"claude", "session-start", "--capture-only", "--payload-file", outsideFile}, func(_ context.Context, _, _ string, payload []byte) error {
		called = true
		if len(payload) != 0 {
			t.Errorf("expected rejected outside-TMPDIR payload to be empty, got %q", string(payload))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("RunHookFastPath returned error: %v", err)
	}
	if !called {
		t.Fatal("expected captureHandler to run")
	}
	if _, statErr := os.Stat(outsideFile); statErr != nil {
		t.Fatalf("expected outside-TMPDIR file %s NOT to be deleted by --capture-only --payload-file, got stat err: %v", outsideFile, statErr)
	}
}

func TestHookPayloadFile_RejectsParentDirSymlinkOutsideTempDir(t *testing.T) {
	base := t.TempDir()
	scopedTmp := filepath.Join(base, "scoped-tmp")
	outsideDir := filepath.Join(base, "outside-dir")
	if err := os.MkdirAll(scopedTmp, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", scopedTmp)

	outsideTarget := filepath.Join(outsideDir, "target.json")
	if err := os.WriteFile(outsideTarget, []byte(`{"secret":"keep"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	symDir := filepath.Join(scopedTmp, "symdir")
	if err := os.Symlink(outsideDir, symDir); err != nil {
		t.Fatal(err)
	}

	symlinkTraversedPath := filepath.Join(symDir, "target.json")
	called := false
	err := RunHookFastPath([]string{"claude", "session-start", "--capture-only", "--payload-file", symlinkTraversedPath}, func(_ context.Context, _, _ string, payload []byte) error {
		called = true
		if len(payload) != 0 {
			t.Errorf("expected parent-dir symlink payload-file to be rejected, got %q", string(payload))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("RunHookFastPath returned error: %v", err)
	}
	if !called {
		t.Fatal("expected captureHandler to run")
	}
	raw, readErr := os.ReadFile(outsideTarget)
	if readErr != nil || string(raw) != `{"secret":"keep"}` {
		t.Fatalf("expected outsideTarget %s untouched and not deleted, got raw=%q err=%v", outsideTarget, string(raw), readErr)
	}
}
