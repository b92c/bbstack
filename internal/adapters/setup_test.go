package adapters

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSetupAgent_PreservesExistingKeysAndIdempotent(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	claudeJSON := filepath.Join(fakeHome, ".claude.json")
	_ = os.WriteFile(claudeJSON, []byte(`{"theme":"dark","mcpServers":{"other":{"command":"echo"}}}`), 0o600)

	if _, err := SetupAgent(AgentClaude, "/usr/local/bin/bbstack"); err != nil {
		t.Fatalf("SetupAgent claude 1st run: %v", err)
	}
	if _, err := SetupAgent(AgentClaude, "/usr/local/bin/bbstack"); err != nil {
		t.Fatalf("SetupAgent claude 2nd run: %v", err)
	}

	b, _ := os.ReadFile(claudeJSON)
	var parsed map[string]any
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["theme"] != "dark" {
		t.Fatalf("lost existing top-level key 'theme': %v", parsed)
	}
	servers := parsed["mcpServers"].(map[string]any)
	if _, ok := servers["other"]; !ok {
		t.Fatalf("lost existing mcpServer 'other'")
	}
	if _, ok := servers["bbstack"]; !ok {
		t.Fatalf("missing bbstack mcpServer")
	}
	if _, err := os.Stat(claudeJSON + ".bbstack.bak"); err != nil {
		t.Fatalf("expected backup file: %v", err)
	}
}

func TestSetupGemini_PreservesExistingSessionStartHooks(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	geminiSettings := filepath.Join(fakeHome, ".gemini", "settings.json")
	_ = os.MkdirAll(filepath.Dir(geminiSettings), 0o700)
	_ = os.WriteFile(geminiSettings, []byte(`{
		"hooks": {
			"SessionStart": [
				{"name": "existing-user-hook", "type": "command", "command": "echo hi"}
			]
		}
	}`), 0o600)

	if _, err := SetupAgent(AgentGemini, "/path/with space/bbstack"); err != nil {
		t.Fatalf("SetupAgent gemini: %v", err)
	}
	// Run twice to verify idempotency
	if _, err := SetupAgent(AgentGemini, "/path/with space/bbstack"); err != nil {
		t.Fatalf("SetupAgent gemini 2nd run: %v", err)
	}

	b, _ := os.ReadFile(geminiSettings)
	var parsed map[string]any
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatal(err)
	}
	hooks := parsed["hooks"].(map[string]any)
	ss := hooks["SessionStart"].([]any)
	if len(ss) != 2 {
		t.Fatalf("expected 2 SessionStart hooks (existing + bbstack), got %d: %v", len(ss), ss)
	}
}

func TestSetupAgent_RejectsNewlineRelativeAndBackupSymlink(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	if _, err := SetupAgent(AgentClaude, "/tmp/bad\nbin"); err == nil {
		t.Fatal("expected newline in bin path to be rejected")
	}
	if _, err := SetupAgent(AgentClaude, "bin/bbstack"); err == nil {
		t.Fatal("expected relative bin path to be rejected")
	}

	// Dangling .bbstack.bak symlink must not be followed
	claudeJSON := filepath.Join(fakeHome, ".claude.json")
	_ = os.WriteFile(claudeJSON, []byte(`{"theme":"dark"}`), 0o600)
	targetEvil := filepath.Join(fakeHome, "evil-target.txt")
	_ = os.Symlink(targetEvil, claudeJSON+".bbstack.bak")

	if _, err := SetupAgent(AgentClaude, "/usr/local/bin/bbstack"); err != nil {
		t.Fatalf("SetupAgent with pre-existing dangling .bak symlink: %v", err)
	}
	if _, err := os.Stat(targetEvil); err == nil {
		t.Fatal("EditJSONFile wrote backup through dangling .bbstack.bak symlink!")
	}
}

func TestSetupAntigravity_PreservesExistingMCPAndHooks(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	cfgDir := filepath.Join(fakeHome, ".gemini", "config")
	agDir := filepath.Join(fakeHome, ".gemini", "antigravity")
	_ = os.MkdirAll(cfgDir, 0o700)
	_ = os.MkdirAll(agDir, 0o700)

	mcpFile := filepath.Join(cfgDir, "mcp_config.json")
	_ = os.WriteFile(mcpFile, []byte(`{"mcpServers":{"anchored":{"command":"anchored-mcp"}}}`), 0o600)
	mcpLink := filepath.Join(agDir, "mcp_config.json")
	if err := os.Symlink(mcpFile, mcpLink); err != nil {
		t.Fatal(err)
	}

	hooksFile := filepath.Join(cfgDir, "hooks.json")
	_ = os.WriteFile(hooksFile, []byte(`{"ai-traffic-lights":{"Stop":[{"type":"command","command":"echo ok"}]}}`), 0o600)

	// Invalid profile names must be rejected
	if _, err := SetupAgentWithOptions(AgentAntigravity, "/usr/local/bin/bbstack", SetupOptions{Profile: "../bad"}); err == nil {
		t.Fatal("expected invalid profile '../bad' to be rejected")
	}
	if _, err := SetupAgentWithOptions(AgentAntigravity, "/usr/local/bin/bbstack", SetupOptions{Profile: "-flag"}); err == nil {
		t.Fatal("expected invalid profile '-flag' to be rejected")
	}

	// Run twice to verify idempotency
	for i := 0; i < 2; i++ {
		if _, err := SetupAgentWithOptions(AgentAntigravity, "/usr/local/bin/bbstack", SetupOptions{Profile: "personal"}); err != nil {
			t.Fatalf("SetupAgentWithOptions antigravity run %d: %v", i+1, err)
		}
	}

	// Symlink must be preserved
	fi, err := os.Lstat(mcpLink)
	if err != nil {
		t.Fatalf("lstat symlink: %v", err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("expected ~/.gemini/antigravity/mcp_config.json to remain a symlink")
	}

	// Verify mcp_config.json preserved anchored and pinned --profile personal
	mb, _ := os.ReadFile(mcpFile)
	var mcpParsed map[string]any
	if err := json.Unmarshal(mb, &mcpParsed); err != nil {
		t.Fatal(err)
	}
	servers := mcpParsed["mcpServers"].(map[string]any)
	if _, ok := servers["anchored"]; !ok {
		t.Fatal("lost existing mcpServer 'anchored'")
	}
	bb := servers["bbstack"].(map[string]any)
	argsRaw := bb["args"].([]any)
	wantArgs := []string{"mcp", "serve", "--profile", "personal"}
	if len(argsRaw) != len(wantArgs) {
		t.Fatalf("unexpected bbstack args: %v", argsRaw)
	}
	for i, w := range wantArgs {
		if argsRaw[i].(string) != w {
			t.Fatalf("args[%d] = %v, want %q", i, argsRaw[i], w)
		}
	}

	// Verify hooks.json preserved ai-traffic-lights and registered bbstack events
	hb, _ := os.ReadFile(hooksFile)
	var hooksParsed map[string]any
	if err := json.Unmarshal(hb, &hooksParsed); err != nil {
		t.Fatal(err)
	}
	if _, ok := hooksParsed["ai-traffic-lights"]; !ok {
		t.Fatal("lost existing hook group 'ai-traffic-lights'")
	}
	bbHooks := hooksParsed["bbstack"].(map[string]any)
	for _, ev := range []string{"SessionStart", "PostToolUse", "Stop"} {
		if _, ok := bbHooks[ev]; !ok {
			t.Fatalf("missing bbstack hook event %q", ev)
		}
	}
}
