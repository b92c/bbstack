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
