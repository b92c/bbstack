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
