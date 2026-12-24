package adapters

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type AgentName string

const (
	AgentClaude      AgentName = "claude"
	AgentGemini      AgentName = "gemini"
	AgentOpenCode    AgentName = "opencode"
	AgentAntigravity AgentName = "antigravity"
)

var validProfileNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// SetupOptions configures optional behavior for SetupAgentWithOptions.
type SetupOptions struct {
	Profile string
}

// SetupAgent idempotently registers bbstack MCP server and lifecycle hooks for a Tier-1 agent.
func SetupAgent(agent AgentName, bbstackBin string) ([]string, error) {
	return SetupAgentWithOptions(agent, bbstackBin, SetupOptions{})
}

// SetupAgentWithOptions idempotently registers bbstack MCP server and lifecycle hooks with options.
func SetupAgentWithOptions(agent AgentName, bbstackBin string, opts SetupOptions) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	resolvedBin, err := validateSetupBin(bbstackBin)
	if err != nil {
		return nil, err
	}
	mcpArgs := []string{"mcp", "serve"}
	if opts.Profile != "" {
		if len(opts.Profile) > 64 || !validProfileNameRe.MatchString(opts.Profile) {
			return nil, fmt.Errorf("invalid profile name %q (must match ^[a-zA-Z0-9][a-zA-Z0-9_-]*$, max 64 chars)", opts.Profile)
		}
		mcpArgs = append(mcpArgs, "--profile", opts.Profile)
	}

	switch agent {
	case AgentClaude:
		return setupClaude(home, resolvedBin, mcpArgs)
	case AgentGemini:
		return setupGemini(home, resolvedBin, mcpArgs)
	case AgentOpenCode:
		return setupOpenCode(home, resolvedBin, mcpArgs)
	case AgentAntigravity:
		return setupAntigravity(home, resolvedBin, mcpArgs)
	default:
		return nil, fmt.Errorf("unsupported agent %q (supported: claude, gemini, opencode, antigravity)", agent)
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

func setupClaude(home, bin string, mcpArgs []string) ([]string, error) {
	var modified []string
	mcpFile := filepath.Join(home, ".claude.json")
	if err := EditJSONFile(mcpFile, func(root map[string]any) error {
		servers, err := EnsureMap(root, "mcpServers")
		if err != nil {
			return err
		}
		servers["bbstack"] = map[string]any{
			"command": bin,
			"args":    mcpArgs,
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

func setupGemini(home, bin string, mcpArgs []string) ([]string, error) {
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
			"args":    mcpArgs,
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

func setupOpenCode(home, bin string, mcpArgs []string) ([]string, error) {
	cfgFile := filepath.Join(home, ".config", "opencode", "opencode.json")
	cmd := append([]string{bin}, mcpArgs...)
	if err := EditJSONFile(cfgFile, func(root map[string]any) error {
		mcpMap, err := EnsureMap(root, "mcp")
		if err != nil {
			return err
		}
		mcpMap["bbstack"] = map[string]any{
			"type":    "local",
			"command": cmd,
			"enabled": true,
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return []string{cfgFile}, nil
}

func setupAntigravity(home, bin string, mcpArgs []string) ([]string, error) {
	mcpFile := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if err := EditJSONFile(mcpFile, func(root map[string]any) error {
		servers, err := EnsureMap(root, "mcpServers")
		if err != nil {
			return err
		}
		servers["bbstack"] = map[string]any{
			"command": bin,
			"args":    mcpArgs,
		}
		return nil
	}); err != nil {
		return nil, err
	}

	qBin, err := shellQuote(bin)
	if err != nil {
		return nil, err
	}
	hooksFile := filepath.Join(home, ".gemini", "config", "hooks.json")
	if err := EditJSONFile(hooksFile, func(root map[string]any) error {
		root["bbstack"] = map[string]any{
			"SessionStart": []any{
				map[string]any{
					"type":    "command",
					"command": qBin + " hook antigravity session-start",
					"timeout": 5,
				},
			},
			"PostToolUse": []any{
				map[string]any{
					"matcher": "run_command|write_file|edit_file",
					"hooks": []any{
						map[string]any{
							"type":    "command",
							"command": qBin + " hook antigravity post-tool",
							"timeout": 5,
						},
					},
				},
			},
			"Stop": []any{
				map[string]any{
					"type":    "command",
					"command": qBin + " hook antigravity stop",
					"timeout": 5,
				},
			},
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return []string{mcpFile, hooksFile}, nil
}
