package adapters

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

	// Verify ~/.claude/settings.json registers SessionStart, PostToolUse, Stop, and SessionEnd idempotently
	settingsBytes, err := os.ReadFile(filepath.Join(fakeHome, ".claude", "settings.json"))
	if err != nil {
		t.Fatalf("read claude settings.json: %v", err)
	}
	var settingsParsed map[string]any
	if err := json.Unmarshal(settingsBytes, &settingsParsed); err != nil {
		t.Fatalf("unmarshal claude settings.json: %v", err)
	}
	hooksMap := settingsParsed["hooks"].(map[string]any)
	wantClaudeEvents := map[string]string{
		"SessionStart": "hook claude session-start",
		"PostToolUse":  "hook claude post-tool",
		"Stop":         "hook claude stop",
		"SessionEnd":   "hook claude session-end",
	}
	for ev, wantCmd := range wantClaudeEvents {
		entries, ok := hooksMap[ev].([]any)
		if !ok || len(entries) != 1 {
			t.Fatalf("claude hooks.%s expected 1 entry (idempotent), got %v", ev, hooksMap[ev])
		}
		outer := entries[0].(map[string]any)
		inner := outer["hooks"].([]any)
		cmd, _ := inner[0].(map[string]any)["command"].(string)
		if !strings.Contains(cmd, wantCmd) {
			t.Fatalf("claude hooks.%s command = %q, want substring %q", ev, cmd, wantCmd)
		}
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

func TestSetupOpenCode_PluginAtomicIdempotentPreservesAndRejectsSymlinks(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	ocDir := filepath.Join(fakeHome, ".config", "opencode")
	pluginDir := filepath.Join(ocDir, "plugin")
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(ocDir, "opencode.json")
	_ = os.WriteFile(cfgFile, []byte(`{"theme":"catppuccin","mcp":{"other":{"type":"local","command":["echo"]}}}`), 0o600)

	siblingPlugin := filepath.Join(pluginDir, "ai-traffic-lights.js")
	siblingBody := "export default { id: \"ai-traffic-lights\" }\n"
	_ = os.WriteFile(siblingPlugin, []byte(siblingBody), 0o600)

	// Run twice to verify idempotency
	for i := 0; i < 2; i++ {
		if _, err := SetupAgentWithOptions(AgentOpenCode, "/usr/local/bin/bbstack", SetupOptions{Profile: "personal"}); err != nil {
			t.Fatalf("SetupAgentWithOptions opencode run %d: %v", i+1, err)
		}
	}

	// Verify opencode.json preserved existing keys and added mcp.bbstack
	cb, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	var cfgParsed map[string]any
	if err := json.Unmarshal(cb, &cfgParsed); err != nil {
		t.Fatal(err)
	}
	if cfgParsed["theme"] != "catppuccin" {
		t.Fatalf("lost theme key in opencode.json: %v", cfgParsed)
	}
	mcpMap := cfgParsed["mcp"].(map[string]any)
	if _, ok := mcpMap["other"]; !ok {
		t.Fatal("lost sibling mcp.other entry in opencode.json")
	}
	bbEntry := mcpMap["bbstack"].(map[string]any)
	if bbEntry["type"] != "local" || bbEntry["enabled"] != true {
		t.Fatalf("unexpected mcp.bbstack config: %v", bbEntry)
	}

	// Verify sibling ai-traffic-lights.js untouched
	if gotSib, err := os.ReadFile(siblingPlugin); err != nil || string(gotSib) != siblingBody {
		t.Fatalf("sibling plugin modified or missing: err=%v body=%q", err, string(gotSib))
	}

	// Verify plugin/bbstack.js V2 export contract & synchronous teardown flush
	pluginFile := filepath.Join(pluginDir, "bbstack.js")
	pb, err := os.ReadFile(pluginFile)
	if err != nil {
		t.Fatalf("read bbstack.js: %v", err)
	}
	pluginText := string(pb)
	for _, wantSub := range []string{
		`id: "bbstack"`,
		`async setup(ctx)`,
		`session-start`,
		`post-tool`,
		`stop`,
		`spawnSync`,
		`activeSessions`,
		`activeSessions.add(sid)`,
		`activeSessions.delete(sid)`,
		`spawnSync(BBSTACK_BIN, ["hook", "opencode", "stop"]`,
		`activeSessions.clear()`,
	} {
		if !strings.Contains(pluginText, wantSub) {
			t.Fatalf("expected bbstack.js to contain %q", wantSub)
		}
	}
	if info, err := os.Lstat(pluginFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on bbstack.js, err=%v mode=%v", err, info.Mode())
	}

	// Symlink file rejection
	evilTarget := filepath.Join(fakeHome, "evil-plugin-target.js")
	_ = os.WriteFile(evilTarget, []byte("keep"), 0o600)
	_ = os.Remove(pluginFile)
	if err := os.Symlink(evilTarget, pluginFile); err != nil {
		t.Fatal(err)
	}
	if _, err := SetupAgent(AgentOpenCode, "/usr/local/bin/bbstack"); err == nil {
		t.Fatal("expected SetupAgent(opencode) to reject symlinked bbstack.js")
	}
	if gotEvil, _ := os.ReadFile(evilTarget); string(gotEvil) != "keep" {
		t.Fatal("SetupAgent(opencode) modified symlink target!")
	}

	// Symlink plugin directory rejection
	symHome := t.TempDir()
	t.Setenv("HOME", symHome)
	symOC := filepath.Join(symHome, ".config", "opencode")
	_ = os.MkdirAll(symOC, 0o700)
	evilDir := filepath.Join(symHome, "evil-plugin-dir")
	_ = os.MkdirAll(evilDir, 0o700)
	if err := os.Symlink(evilDir, filepath.Join(symOC, "plugin")); err != nil {
		t.Fatal(err)
	}
	if _, err := SetupAgent(AgentOpenCode, "/usr/local/bin/bbstack"); err == nil {
		t.Fatal("expected SetupAgent(opencode) to reject symlinked plugin directory")
	}
}

func TestSetupGemini_UpgradesLegacyFlatSessionStartWithoutDuplicates(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	geminiSettings := filepath.Join(fakeHome, ".gemini", "settings.json")
	_ = os.MkdirAll(filepath.Dir(geminiSettings), 0o700)
	_ = os.WriteFile(geminiSettings, []byte(`{
		"hooks": {
			"SessionStart": [
				{"name": "bbstack-session-start", "type": "command", "command": "/old/bbstack hook gemini session-start"},
				{"name": "other-tool", "type": "command", "command": "echo keep"}
			]
		}
	}`), 0o600)

	for i := 0; i < 2; i++ {
		if _, err := SetupAgent(AgentGemini, "/usr/local/bin/bbstack"); err != nil {
			t.Fatalf("SetupAgent gemini run %d: %v", i+1, err)
		}
	}

	b, err := os.ReadFile(geminiSettings)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatal(err)
	}
	hooks := parsed["hooks"].(map[string]any)
	ss := hooks["SessionStart"].([]any)
	if len(ss) != 2 {
		t.Fatalf("expected 2 SessionStart entries (upgraded bbstack + other-tool), got %d: %v", len(ss), ss)
	}
	bbstackCount := 0
	for _, item := range ss {
		m := item.(map[string]any)
		if inner, ok := m["hooks"].([]any); ok {
			for _, ih := range inner {
				if ihm, ok := ih.(map[string]any); ok && ihm["name"] == "bbstack-session-start" {
					bbstackCount++
					if cmd, _ := ihm["command"].(string); !strings.Contains(cmd, "/usr/local/bin/bbstack") {
						t.Fatalf("expected upgraded command path, got %q", cmd)
					}
				}
			}
		}
	}
	if bbstackCount != 1 {
		t.Fatalf("expected exactly 1 bbstack-session-start hook after upgrade, got %d", bbstackCount)
	}
}
