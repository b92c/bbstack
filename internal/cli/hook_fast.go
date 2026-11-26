package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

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
		return fmt.Errorf("usage: bbstack hook <claude|gemini|opencode> <session-start|post-tool|stop|session-end>")
	}
	agent := args[0]
	event := args[1]

	payload, _ := io.ReadAll(os.Stdin)

	if event == "session-start" {
		cwd := extractCwdFromPayload(payload)
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		paths, err := config.ResolvePaths()
		if err != nil {
			return nil // Hooks must fail open silently so terminal never breaks
		}
		global, err := config.LoadGlobal(paths)
		if err != nil {
			return nil
		}
		res, err := profile.NewResolver(paths, global)
		if err != nil {
			return nil
		}
		ctx := context.Background()
		id, err := repo.ResolveIdentity(ctx, cwd)
		if err != nil {
			return nil
		}
		h, err := res.Resolve("", id)
		if err != nil {
			return nil
		}
		fp := repo.DetectStack(ctx, id, cwd, paths.IndexCacheDir())
		cat, _ := skills.LoadLayered(paths.SkillsDir(), nil, "")
		matches := skills.Route(cat, fp, "", "")
		l0 := compiler.BuildL0Only(h, id, fp, matches)

		if captureHandler != nil {
			_ = captureHandler(ctx, agent, event, payload)
		}

		// Output L0 context in agent-compatible format
		if agent == "claude" {
			out, _ := json.Marshal(map[string]any{
				"hookSpecificOutput": map[string]any{
					"hookEventName":     "SessionStart",
					"additionalContext": l0,
				},
			})
			fmt.Println(string(out))
		} else {
			fmt.Println(l0)
		}
		return nil
	}

	if captureHandler != nil {
		return captureHandler(context.Background(), agent, event, payload)
	}
	return nil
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
	return ""
}
