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
	resolvedBin, err := validateSetupBin(bbstackBin)
	if err != nil {
		return nil, err
	}

	switch agent {
	case AgentClaude:
		return setupClaude(home, resolvedBin)
	case AgentGemini:
		return setupGemini(home, resolvedBin)
	case AgentOpenCode:
		return setupOpenCode(home, resolvedBin)
	default:
		return nil, fmt.Errorf("unsupported agent %q (supported: claude, gemini, opencode)", agent)
	}
}

func validateSetupBin(bbstackBin string) (string, error) {
	if bbstackBin == "" {
		return "", fmt.Errorf("bbstack binary path must not be empty")
	}
	if strings.ContainsAny(bbstackBin, "\n\r\x00") {
		return "", fmt.Errorf("bbstack binary path contains invalid control characters")
	}
	if !filepath.IsAbs(bbstackBin) {
		return "", fmt.Errorf("bbstack binary path %q must be absolute", bbstackBin)
	}
	clean := filepath.Clean(bbstackBin)
	if realBin, err := filepath.EvalSymlinks(clean); err == nil {
		clean = realBin
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("resolve binary path %q: %w", bbstackBin, err)
	}
	if info, err := os.Stat(clean); err == nil && info.IsDir() {
		return "", fmt.Errorf("bbstack binary path %q is a directory", clean)
	}
	return clean, nil
}

func setupClaude(home, bin string) ([]string, error) {
	var modified []string
	mcpFile := filepath.Join(home, ".claude.json")
	if err := EditJSONFile(mcpFile, func(root map[string]any) error {
		servers, err := EnsureMap(root, "mcpServers")
		if err != nil {
			return err
		}
		servers["bbstack"] = map[string]any{
			"command": bin,
			"args":    []string{"mcp", "serve"},
		}
		return nil
	}); err != nil {
		return nil, err
	}
	modified = append(modified, mcpFile)

	qBin, err := shellQuote(bin)
	if err != nil {
		return nil, err
	}
	settingsFile := filepath.Join(home, ".claude", "settings.json")
	if err := EditJSONFile(settingsFile, func(root map[string]any) error {
		hooks, err := EnsureMap(root, "hooks")
		if err != nil {
			return err
		}
		if err := upsertClaudeHook(hooks, "SessionStart", qBin+" hook claude session-start"); err != nil {
			return err
		}
		if err := upsertClaudeHook(hooks, "PostToolUse", qBin+" hook claude post-tool"); err != nil {
			return err
		}
		return upsertClaudeHook(hooks, "Stop", qBin+" hook claude stop")
	}); err != nil {
		return nil, err
	}
	modified = append(modified, settingsFile)
	return modified, nil
}

func upsertClaudeHook(hooks map[string]any, eventName, command string) error {
	var rawList []any
	if existing, exists := hooks[eventName]; exists && existing != nil {
		var ok bool
		rawList, ok = existing.([]any)
		if !ok {
			return fmt.Errorf("expected array for hooks.%s, got %T", eventName, existing)
		}
	}
	for _, entry := range rawList {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if inner, ok := m["hooks"].([]any); ok {
			for _, ih := range inner {
				if ihm, ok := ih.(map[string]any); ok {
					if cmd, _ := ihm["command"].(string); cmd == command || isBBStackHookCmd(cmd, "claude") {
						ihm["command"] = command
						return nil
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
	return nil
}

func setupGemini(home, bin string) ([]string, error) {
	qBin, err := shellQuote(bin)
	if err != nil {
		return nil, err
	}
	settingsFile := filepath.Join(home, ".gemini", "settings.json")
	if err := EditJSONFile(settingsFile, func(root map[string]any) error {
		servers, err := EnsureMap(root, "mcpServers")
		if err != nil {
			return err
		}
		servers["bbstack"] = map[string]any{
			"command": bin,
			"args":    []string{"mcp", "serve"},
		}
		hooks, err := EnsureMap(root, "hooks")
		if err != nil {
			return err
		}
		return upsertGeminiHook(hooks, "SessionStart", "bbstack-session-start", qBin+" hook gemini session-start")
	}); err != nil {
		return nil, err
	}
	return []string{settingsFile}, nil
}

func upsertGeminiHook(hooks map[string]any, eventName, hookName, command string) error {
	var rawList []any
	if existing, exists := hooks[eventName]; exists && existing != nil {
		var ok bool
		rawList, ok = existing.([]any)
		if !ok {
			return fmt.Errorf("expected array for hooks.%s, got %T", eventName, existing)
		}
	}
	for _, entry := range rawList {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if inner, ok := m["hooks"].([]any); ok {
			for _, ih := range inner {
				if ihm, ok := ih.(map[string]any); ok {
					name, _ := ihm["name"].(string)
					cmd, _ := ihm["command"].(string)
					if name == hookName || cmd == command || isBBStackHookCmd(cmd, "gemini") {
						ihm["name"] = hookName
						ihm["type"] = "command"
						ihm["command"] = command
						return nil
					}
				}
			}
		}
		name, _ := m["name"].(string)
		cmd, _ := m["command"].(string)
		if name == hookName || cmd == command || isBBStackHookCmd(cmd, "gemini") {
			delete(m, "name")
			delete(m, "type")
			delete(m, "command")
			m["matcher"] = "*"
			m["hooks"] = []any{
				map[string]any{
					"name":    hookName,
					"type":    "command",
					"command": command,
				},
			}
			return nil
		}
	}
	rawList = append(rawList, map[string]any{
		"matcher": "*",
		"hooks": []any{
			map[string]any{
				"name":    hookName,
				"type":    "command",
				"command": command,
			},
		},
	})
	hooks[eventName] = rawList
	return nil
}

func isBBStackHookCmd(cmd, agent string) bool {
	marker := " hook " + agent
	return strings.Contains(cmd, marker) && (strings.Contains(cmd, "bbstack") || strings.HasSuffix(cmd, marker+" session-start") || strings.HasSuffix(cmd, marker+" post-tool") || strings.HasSuffix(cmd, marker+" stop") || strings.HasSuffix(cmd, marker+" session-end"))
}

func shellQuote(s string) (string, error) {
	if strings.ContainsAny(s, "\n\r\x00") {
		return "", fmt.Errorf("path contains forbidden control characters")
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'", nil
}

func setupOpenCode(home, bin string) ([]string, error) {
	cfgFile := filepath.Join(home, ".config", "opencode", "opencode.json")
	if err := EditJSONFile(cfgFile, func(root map[string]any) error {
		mcpMap, err := EnsureMap(root, "mcp")
		if err != nil {
			return err
		}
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
