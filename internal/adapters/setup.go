package adapters

import (
	"bytes"
	"encoding/json"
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
		if err := upsertClaudeHook(hooks, "Stop", qBin+" hook claude stop"); err != nil {
			return err
		}
		return upsertClaudeHook(hooks, "SessionEnd", qBin+" hook claude session-end")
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

	updated := false
	cleaned := make([]any, 0, len(rawList)+1)
	for _, entry := range rawList {
		m, ok := entry.(map[string]any)
		if !ok {
			cleaned = append(cleaned, entry)
			continue
		}
		if inner, ok := m["hooks"].([]any); ok {
			keptInner := make([]any, 0, len(inner))
			for _, ih := range inner {
				ihm, ok := ih.(map[string]any)
				if !ok {
					keptInner = append(keptInner, ih)
					continue
				}
				name, _ := ihm["name"].(string)
				cmd, _ := ihm["command"].(string)
				if name == hookName || cmd == command || isBBStackHookCmd(cmd, "gemini") {
					if !updated {
						ihm["name"] = hookName
						ihm["type"] = "command"
						ihm["command"] = command
						updated = true
						keptInner = append(keptInner, ihm)
					}
					continue
				}
				keptInner = append(keptInner, ih)
			}
			if len(keptInner) > 0 {
				m["hooks"] = keptInner
				cleaned = append(cleaned, m)
			}
			continue
		}

		name, _ := m["name"].(string)
		cmd, _ := m["command"].(string)
		if name == hookName || cmd == command || isBBStackHookCmd(cmd, "gemini") {
			if !updated {
				delete(m, "name")
				delete(m, "type")
				delete(m, "command")
				if matcher, _ := m["matcher"].(string); matcher == "" {
					m["matcher"] = "*"
				}
				m["hooks"] = []any{
					map[string]any{
						"name":    hookName,
						"type":    "command",
						"command": command,
					},
				}
				updated = true
				cleaned = append(cleaned, m)
			}
			continue
		}
		cleaned = append(cleaned, entry)
	}

	if !updated {
		cleaned = append(cleaned, map[string]any{
			"matcher": "*",
			"hooks": []any{
				map[string]any{
					"name":    hookName,
					"type":    "command",
					"command": command,
				},
			},
		})
	}
	hooks[eventName] = cleaned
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

	pluginDir := filepath.Join(home, ".config", "opencode", "plugin")
	pluginFile := filepath.Join(pluginDir, "bbstack.js")
	pluginContent, err := renderOpenCodePluginJS(bin)
	if err != nil {
		return nil, err
	}
	if err := installPluginFileAtomic(pluginDir, pluginFile, pluginContent); err != nil {
		return nil, err
	}
	return []string{cfgFile, pluginFile}, nil
}

func renderOpenCodePluginJS(bin string) ([]byte, error) {
	quotedBin, err := json.Marshal(bin)
	if err != nil {
		return nil, fmt.Errorf("encode binary path: %w", err)
	}
	src := fmt.Sprintf(`// bbstack.js — OpenCode V2 lifecycle plugin for bbstack.
// Captures session-start, post-tool, and stop/error events asynchronously
// without blocking OpenCode.
import { spawn, spawnSync } from "node:child_process"

const BBSTACK_BIN = %s
const HOOK_TIMEOUT_MS = 2000

function invokeHook(hookEvent, payload, onClose) {
  try {
    const child = spawn(BBSTACK_BIN, ["hook", "opencode", hookEvent], {
      stdio: ["pipe", "ignore", "ignore"],
      detached: false,
    })
    const timer = setTimeout(() => {
      try { child.kill() } catch {}
    }, HOOK_TIMEOUT_MS)
    if (typeof timer.unref === "function") timer.unref()
    child.on("error", () => {
      clearTimeout(timer)
    })
    child.on("close", () => {
      clearTimeout(timer)
      if (typeof onClose === "function") {
        try { onClose() } catch {}
      }
    })
    if (child.stdin) {
      child.stdin.on("error", () => {})
      child.stdin.end(JSON.stringify(payload))
    }
    if (typeof child.unref === "function") child.unref()
  } catch {}
}

export default {
  id: "bbstack",
  async setup(ctx) {
    const baseDir = (ctx && ctx.location && ctx.location.directory) || process.cwd()
    const seenSessions = new Set()
    const activeSessions = new Set()

    try {
      await ctx.session.hook("prompt", async (event) => {
        try {
          const sid = (event && (event.sessionID || event.sessionId || event.id)) || ""
          const directory = (event && event.directory) || baseDir
          if (!sid) return
          if (!activeSessions.has(sid)) {
            if (activeSessions.size >= 1000) {
              const oldestActive = activeSessions.values().next().value
              activeSessions.delete(oldestActive)
            }
            activeSessions.add(sid)
          }
          if (seenSessions.has(sid)) return
          if (seenSessions.size >= 1000) {
            const oldest = seenSessions.values().next().value
            seenSessions.delete(oldest)
          }
          seenSessions.add(sid)
          invokeHook("session-start", { session_id: sid, directory })
        } catch {}
      })
    } catch {}

    try {
      await ctx.tool.hook("execute.after", async (event) => {
        try {
          const sid = (event && (event.sessionID || event.sessionId)) || ""
          const directory = (event && event.directory) || baseDir
          const toolName = (event && (event.tool || event.toolName)) || ""
          const toolInput = (event && (event.args ?? event.input ?? {})) ?? {}
          const errText = event && event.error ? String(event.error) : ""
          invokeHook("post-tool", {
            session_id: sid,
            directory,
            tool_name: toolName,
            tool_input: toolInput,
            error: errText,
          })
        } catch {}
      })
    } catch {}

    const controller = new AbortController()
    try {
      if (ctx && ctx.event && typeof ctx.event.subscribe === "function") {
        void (async () => {
          try {
            for await (const ev of ctx.event.subscribe({ signal: controller.signal })) {
              try {
                const t = ev && ev.type
                const p = (ev && ev.properties) || {}
                const info = p.info || {}
                const sid = p.sessionID || info.sessionID || info.id || ""
                const directory = p.directory || info.directory || baseDir
                if (t === "session.idle" || t === "session.error") {
                  if (sid) {
                    invokeHook("stop", { session_id: sid, directory }, () => {
                      activeSessions.delete(sid)
                    })
                  }
                } else if (t === "session.deleted") {
                  if (sid) {
                    seenSessions.delete(sid)
                    activeSessions.delete(sid)
                  }
                }
              } catch {}
            }
          } catch {}
        })()
      }
    } catch {}

    return () => {
      try { controller.abort() } catch {}
      for (const sid of activeSessions) {
        try {
          spawnSync(BBSTACK_BIN, ["hook", "opencode", "stop"], {
            input: JSON.stringify({ session_id: sid, directory: baseDir }),
            timeout: HOOK_TIMEOUT_MS,
            stdio: ["pipe", "ignore", "ignore"],
          })
        } catch {}
      }
      activeSessions.clear()
    }
  },
}
`, string(quotedBin))
	return []byte(src), nil
}

func installPluginFileAtomic(pluginDir, pluginFile string, content []byte) error {
	if info, err := os.Lstat(pluginDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to install plugin into symlink directory %s", pluginDir)
		}
		if !info.IsDir() {
			return fmt.Errorf("plugin path %s exists and is not a directory", pluginDir)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		return err
	}

	if info, err := os.Lstat(pluginFile); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to overwrite symlink %s", pluginFile)
		}
		if info.IsDir() {
			return fmt.Errorf("plugin file %s is a directory", pluginFile)
		}
		existing, rErr := os.ReadFile(pluginFile)
		if rErr != nil {
			return rErr
		}
		if bytes.Equal(existing, content) {
			return nil
		}
		bakPath := pluginFile + ".bbstack.bak"
		if f, bErr := os.OpenFile(bakPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); bErr == nil {
			_, wErr := f.Write(existing)
			cErr := f.Close()
			if wErr != nil {
				return fmt.Errorf("write backup %s: %w", bakPath, wErr)
			}
			if cErr != nil {
				return fmt.Errorf("close backup %s: %w", bakPath, cErr)
			}
		} else if !os.IsExist(bErr) {
			return fmt.Errorf("create backup %s: %w", bakPath, bErr)
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	tmp, err := os.CreateTemp(pluginDir, ".tmp-bbstack-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, pluginFile)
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
