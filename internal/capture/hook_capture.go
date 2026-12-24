package capture

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

// HandleHook processes passive lifecycle events (session-start, post-tool, stop, session-end)
// without ever loading embedding models. Quarantined repos are silently skipped.
func HandleHook(ctx context.Context, agent, event string, payload []byte) error {
	var parsed map[string]any
	if len(payload) > 0 {
		_ = json.Unmarshal(payload, &parsed)
	}
	cwd := strField(parsed, "cwd")
	if cwd == "" {
		cwd = strField(parsed, "directory")
	}
	if cwd == "" {
		if ws, ok := parsed["workspacePaths"].([]any); ok {
			for _, item := range ws {
				if p, ok := item.(string); ok && p != "" {
					cwd = p
					break
				}
			}
		}
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}

	paths, err := config.ResolvePaths()
	if err != nil {
		return nil
	}
	global, err := config.LoadGlobal(paths)
	if err != nil {
		return nil
	}
	res, err := profile.NewResolver(paths, global)
	if err != nil {
		return nil
	}
	id, err := repo.ResolveIdentity(ctx, cwd)
	if err != nil {
		return nil
	}
	h, err := res.ResolveAuto(id)
	if err != nil || h.IsQuarantined() {
		return nil
	}

	st, err := storage.Open(h)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	sessID := strField(parsed, "session_id")
	if sessID == "" {
		sessID = strField(parsed, "conversationId")
	}
	if sessID == "" {
		sessID = fmt.Sprintf("%s-%s-%d", agent, id.RepoID, time.Now().Unix()/3600)
	}
	now := time.Now().UTC().Format(time.RFC3339)

	switch event {
	case "session-start":
		head, _ := repo.RunGit(ctx, id.RootPath, "rev-parse", "HEAD")
		sum := sha256.Sum256([]byte(sessID + "|" + head))
		return st.WithWriteTx(ctx, func(tx *sql.Tx) error {
			if id.RepoID != "" {
				disp := id.DisplayName
				if disp == "" {
					disp = id.RepoID
				}
				_, _ = tx.ExecContext(ctx, `
					INSERT INTO repos(repo_id, display_name, canonical_remote, last_known_path, stack_json, updated_at)
					VALUES(?, ?, ?, ?, '{}', ?)
					ON CONFLICT(repo_id) DO UPDATE SET
						display_name = excluded.display_name,
						canonical_remote = excluded.canonical_remote,
						last_known_path = excluded.last_known_path,
						updated_at = excluded.updated_at
				`, id.RepoID, disp, id.CanonicalRemote, id.RootPath, now)
			}
			_, err := tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO sessions(session_id, repo_id, agent_client, started_at, git_head_before, dream_status, content_hash)
				VALUES(?, ?, ?, ?, ?, 'pending', ?)
			`, sessID, id.RepoID, agent, now, head, hex.EncodeToString(sum[:8]))
			return err
		})

	case "post-tool":
		toolName := strField(parsed, "tool_name")
		toolInput := parsed["tool_input"]
		if toolName == "" {
			if tc, ok := parsed["toolCall"].(map[string]any); ok {
				toolName = strField(tc, "name")
				toolInput = tc["args"]
			}
		}
		switch toolName {
		case "", "Read", "Glob", "Grep", "read_file", "list_resources", "read_resource", "update_focus", "update_steps":
			return nil // Filter read-only noise
		}
		fullSummary := fmt.Sprintf("[%s] %s", toolName, marshalFullJSON(toolInput))
		if resp, ok := parsed["tool_response"].(map[string]any); ok {
			if code, hasCode := resp["exit_code"]; hasCode {
				fullSummary = fmt.Sprintf("%s (exit=%v)", fullSummary, code)
			}
		}
		if errText := strField(parsed, "error"); errText != "" {
			fullSummary = fmt.Sprintf("%s (error=%s)", fullSummary, errText)
		}
		// Run DLP sanitization on the FULL payload BEFORE 240-byte truncation.
		san := st.Redactor().Sanitize(fullSummary)
		if san.Blocked {
			return fmt.Errorf("post-tool event blocked by DLP policy (rules=%v)", san.RedactedRules)
		}
		truncated := truncateUTF8(san.Text, 240)
		_, _, err := st.RecordEvent(ctx, sessID, id, "hook", "tool_exec", truncated, nil)
		return err

	case "stop", "session-end":
		headAfter, _ := repo.RunGit(ctx, id.RootPath, "rev-parse", "HEAD")
		fp := repo.DetectStack(ctx, id, cwd, paths.IndexCacheDir(), h.IsQuarantined())
		filesJSON, _ := json.Marshal(fp.ChangedFiles)
		rawSummary := strField(parsed, "summary")
		if rawSummary == "" {
			rawSummary = string(payload)
		}
		san := st.Redactor().Sanitize(rawSummary)
		if san.Blocked {
			return fmt.Errorf("session summary blocked by DLP policy (rules=%v)", san.RedactedRules)
		}
		return st.WithWriteTx(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `
				UPDATE sessions
				SET ended_at = ?, git_head_after = ?, files_changed = ?, summary_raw = ?
				WHERE session_id = ? AND repo_id = ?
			`, now, headAfter, string(filesJSON), san.Text, sessID, id.RepoID)
			return err
		})
	}
	return nil
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}

func marshalFullJSON(v any) string {
	if v == nil {
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut] + "..."
}
