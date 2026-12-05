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
