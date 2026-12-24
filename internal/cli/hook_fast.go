package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/b92c/bbstack/internal/compiler"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/skills"
)

// HookHandler is an optional Phase 2 handler for post-tool, stop, and session-end capture.
type HookHandler func(ctx context.Context, agent, event string, payload []byte) error

// RunHookFastPath executes agent lifecycle hooks without initializing Cobra or TUI packages.
// It guarantees zero embedding model loading and sub-30ms cold-start for SessionStart.
func RunHookFastPath(args []string, captureHandler HookHandler) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: bbstack hook <claude|gemini|opencode|antigravity> <session-start|post-tool|stop|session-end>")
	}
	agent := args[0]
	event := args[1]

	payload, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))

	if event == "session-start" {
		cwd := extractCwdFromPayload(payload)
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		paths, err := config.ResolvePaths()
		if err != nil {
			if agent == "antigravity" {
				emitAntigravityFallback(event)
			}
			return nil // Hooks must fail open silently so terminal never breaks
		}
		global, err := config.LoadGlobal(paths)
		if err != nil {
			if agent == "antigravity" {
				emitAntigravityFallback(event)
			}
			return nil
		}
		res, err := profile.NewResolver(paths, global)
		if err != nil {
			if agent == "antigravity" {
				emitAntigravityFallback(event)
			}
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		id, err := repo.ResolveIdentity(ctx, cwd)
		if err != nil {
			if agent == "antigravity" {
				emitAntigravityFallback(event)
			}
			return nil
		}
		h, err := res.ResolveAuto(id)
		if err != nil {
			if agent == "antigravity" {
				emitAntigravityFallback(event)
			}
			return nil
		}
		fp := repo.DetectStack(ctx, id, cwd, paths.IndexCacheDir(), h.IsQuarantined())
		cat, _ := skills.LoadLayered(paths.SkillsDir(), nil, "")
		matches := skills.Route(cat, fp, "", "")
		l0 := compiler.BuildL0Only(h, id, fp, matches)

		// Emit L0 context to stdout BEFORE invoking captureHandler so terminal startup never waits on SQLite capture
		switch agent {
		case "claude", "gemini":
			out, _ := json.Marshal(map[string]any{
				"hookSpecificOutput": map[string]any{
					"hookEventName":     "SessionStart",
					"additionalContext": l0,
				},
			})
			fmt.Println(string(out))
		case "antigravity":
			out, _ := json.Marshal(map[string]any{
				"injectSteps": []map[string]any{
					{
						"systemMessage": map[string]any{
							"systemMessage": l0,
						},
					},
				},
			})
			fmt.Println(string(out))
		default:
			fmt.Println(l0)
		}

		if captureHandler != nil {
			capCtx, capCancel := context.WithTimeout(context.Background(), 1*time.Second)
			_ = captureHandler(capCtx, agent, event, payload)
			capCancel()
		}
		return nil
	}

	if agent == "antigravity" {
		emitAntigravityFallback(event)
	}

	if captureHandler != nil {
		capCtx, capCancel := context.WithTimeout(context.Background(), 1*time.Second)
		_ = captureHandler(capCtx, agent, event, payload)
		capCancel()
	}
	return nil
}

func emitAntigravityFallback(event string) {
	if event == "stop" {
		fmt.Println(`{"decision":"allow"}`)
		return
	}
	fmt.Println(`{}`)
}

func extractCwdFromPayload(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(payload, &m) != nil {
		return ""
	}
	if cwd, ok := m["cwd"].(string); ok && cwd != "" {
		return cwd
	}
	if dir, ok := m["directory"].(string); ok && dir != "" {
		return dir
	}
	if ws, ok := m["workspacePaths"].([]any); ok {
		for _, item := range ws {
			if p, ok := item.(string); ok && p != "" {
				return p
			}
		}
	}
	return ""
}
