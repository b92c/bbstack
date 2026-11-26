package adapters

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type AgentName string

const (
	AgentClaude   AgentName = "claude"
	AgentGemini   AgentName = "gemini"
	AgentOpenCode AgentName = "opencode"
)

// SetupAgent idempotently registers bbstack MCP server and lifecycle hooks for a Tier-1 agent.
func SetupAgent(agent AgentName, bbstackBin string) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	if bbstackBin == "" {
		bbstackBin = "bbstack"
	}

	switch agent {
	case AgentClaude:
		return setupClaude(home, bbstackBin)
	case AgentGemini:
		return setupGemini(home, bbstackBin)
	case AgentOpenCode:
		return setupOpenCode(home, bbstackBin)
	default:
		return nil, fmt.Errorf("unsupported agent %q (supported: claude, gemini, opencode)", agent)
	}
}

func setupClaude(home, bin string) ([]string, error) {
	var modified []string
	mcpFile := filepath.Join(home, ".claude.json")
	if err := EditJSONFile(mcpFile, func(root map[string]any) error {
		servers := EnsureMap(root, "mcpServers")
		servers["bbstack"] = map[string]any{
			"command": bin,
			"args":    []string{"mcp", "serve"},
		}
		return nil
	}); err != nil {
		return nil, err
	}
	modified = append(modified, mcpFile)

	settingsFile := filepath.Join(home, ".claude", "settings.json")
	if err := EditJSONFile(settingsFile, func(root map[string]any) error {
		hooks := EnsureMap(root, "hooks")
		upsertClaudeHook(hooks, "SessionStart", bin+" hook claude session-start")
		upsertClaudeHook(hooks, "PostToolUse", bin+" hook claude post-tool")
		upsertClaudeHook(hooks, "Stop", bin+" hook claude stop")
		return nil
	}); err != nil {
		return nil, err
	}
	modified = append(modified, settingsFile)
	return modified, nil
}

func upsertClaudeHook(hooks map[string]any, eventName, command string) {
	rawList, _ := hooks[eventName].([]any)
	for _, entry := range rawList {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if inner, ok := m["hooks"].([]any); ok {
			for _, ih := range inner {
				if ihm, ok := ih.(map[string]any); ok {
					if cmd, _ := ihm["command"].(string); strings.Contains(cmd, "bbstack hook claude") {
						ihm["command"] = command
						return
					}
				}
			}
		}
	}
	rawList = append(rawList, map[string]any{
		"hooks": []any{
			map[string]any{
				"type":    "command",
				"command": command,
			},
		},
	})
	hooks[eventName] = rawList
}

func setupGemini(home, bin string) ([]string, error) {
	settingsFile := filepath.Join(home, ".gemini", "settings.json")
	if err := EditJSONFile(settingsFile, func(root map[string]any) error {
		servers := EnsureMap(root, "mcpServers")
		servers["bbstack"] = map[string]any{
			"command": bin,
			"args":    []string{"mcp", "serve"},
		}
		hooks := EnsureMap(root, "hooks")
		hooks["SessionStart"] = []any{
			map[string]any{
				"name":    "bbstack-session-start",
				"type":    "command",
				"command": bin + " hook gemini session-start",
			},
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return []string{settingsFile}, nil
}

func setupOpenCode(home, bin string) ([]string, error) {
	cfgFile := filepath.Join(home, ".config", "opencode", "opencode.json")
	if err := EditJSONFile(cfgFile, func(root map[string]any) error {
		mcpMap := EnsureMap(root, "mcp")
		mcpMap["bbstack"] = map[string]any{
			"type":    "local",
			"command": []string{bin, "mcp", "serve"},
			"enabled": true,
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return []string{cfgFile}, nil
}
