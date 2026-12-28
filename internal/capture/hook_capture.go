package capture

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

var hexSHARe = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

var readOnlyTools = map[string]bool{
	"":                  true,
	"Read":              true,
	"read":              true,
	"Glob":              true,
	"glob":              true,
	"Grep":              true,
	"grep":              true,
	"LS":                true,
	"ls":                true,
	"Task":              true,
	"task":              true,
	"TodoWrite":         true,
	"todowrite":         true,
	"read_file":         true,
	"view_file":         true,
	"view_file_outline": true,
	"view_code_item":    true,
	"list_dir":          true,
	"find_by_name":      true,
	"grep_search":       true,
	"list_resources":    true,
	"read_resource":     true,
	"update_focus":                        true,
	"update_steps":                        true,
	"command_status":                      true,
	"bbstack_get_context":                 true,
	"bbstack_list_skills":                 true,
	"bbstack_load_skill":                  true,
	"bbstack_search_memory":               true,
	"mcp__bbstack__bbstack_get_context":   true,
	"mcp__bbstack__bbstack_list_skills":   true,
	"mcp__bbstack__bbstack_load_skill":    true,
	"mcp__bbstack__bbstack_search_memory": true,
}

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
			if err := upsertRepoTx(ctx, tx, id, now); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `
				INSERT INTO sessions(session_id, repo_id, agent_client, started_at, git_head_before, dream_status, content_hash)
				VALUES(?, ?, ?, ?, ?, 'pending', ?)
				ON CONFLICT(session_id) DO UPDATE SET
					agent_client = CASE WHEN sessions.agent_client IN ('hook','') THEN excluded.agent_client ELSE sessions.agent_client END,
					started_at = MIN(sessions.started_at, excluded.started_at),
					git_head_before = COALESCE(NULLIF(sessions.git_head_before, ''), excluded.git_head_before)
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
		if toolName == "" {
			toolName = strField(parsed, "tool")
			if toolInput == nil {
				toolInput = parsed["args"]
				if toolInput == nil {
					toolInput = parsed["input"]
				}
			}
		}
		if readOnlyTools[toolName] {
			return nil // Filter read-only noise
		}
		if strings.EqualFold(toolName, "Bash") || strings.EqualFold(toolName, "shell") || toolName == "run_command" {
			if isReadOnlyShellCommand(extractShellCommand(toolInput)) {
				return nil
			}
		}

		fullSummary := ""
		var eventFiles []string
		targetPath := extractTargetPath(toolName, toolInput)
		if isFileEditTool(toolName) && targetPath != "" {
			if !filepath.IsAbs(targetPath) {
				targetPath = filepath.Join(cwd, targetPath)
			}
			if isAgentScratchPath(targetPath) {
				return nil // Ignore agent scratch/artifact files
			}
			probeDir := targetPath
			if stInfo, sErr := os.Stat(probeDir); sErr != nil || !stInfo.IsDir() {
				probeDir = filepath.Dir(probeDir)
			}
			targetID, tErr := repo.ResolveIdentity(ctx, probeDir)
			if tErr != nil {
				return nil
			}
			targetH, rErr := res.ResolveAuto(targetID)
			if rErr != nil || targetH.IsQuarantined() || targetH.Name() != h.Name() {
				return nil // Ignore edits outside the active profile (e.g. /tmp scratch or cross-profile paths)
			}
			if !id.IsGit && targetID.IsGit {
				id = targetID
			}
		} else if !id.IsGit && targetPath != "" {
			probeDir := targetPath
			if stInfo, sErr := os.Stat(probeDir); sErr != nil || !stInfo.IsDir() {
				probeDir = filepath.Dir(probeDir)
			}
			if childID, cErr := repo.ResolveIdentity(ctx, probeDir); cErr == nil && childID.IsGit {
				if childH, rErr := res.ResolveAuto(childID); rErr == nil && !childH.IsQuarantined() && childH.Name() == h.Name() {
					id = childID
				}
			}
		}

		if isFileEditTool(toolName) && targetPath != "" {
			var rel string
			if r, rErr := filepath.Rel(id.RootPath, targetPath); rErr == nil && !strings.HasPrefix(r, "..") {
				rel = filepath.ToSlash(r)
			} else {
				rel = filepath.Base(targetPath)
			}
			eventFiles = []string{rel}
			fullSummary = fmt.Sprintf("[%s] %s", toolName, rel)
		} else if strings.EqualFold(toolName, "Bash") || strings.EqualFold(toolName, "shell") || toolName == "run_command" {
			if cmdStr := strings.TrimSpace(extractShellCommand(toolInput)); cmdStr != "" {
				fullSummary = fmt.Sprintf("[%s] %s", toolName, cmdStr)
			} else {
				fullSummary = fmt.Sprintf("[%s] %s", toolName, marshalFullJSON(toolInput))
			}
		} else {
			fullSummary = fmt.Sprintf("[%s] %s", toolName, marshalFullJSON(toolInput))
		}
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

		// Ensure fallback session row preserves agent_client = agent (never "hook")
		// and upgrades non-Git parent sessions to child Git repos with git_head_before.
		var existingAgent, existingRepoID, existingHeadBefore string
		qErr := st.Reader().QueryRowContext(ctx,
			`SELECT agent_client, COALESCE(repo_id, ''), COALESCE(git_head_before, '') FROM sessions WHERE session_id = ?`,
			sessID,
		).Scan(&existingAgent, &existingRepoID, &existingHeadBefore)
		needUpgrade := qErr == sql.ErrNoRows || existingAgent == "" || existingAgent == "hook" || (id.IsGit && existingHeadBefore == "" && existingRepoID != id.RepoID)
		if needUpgrade {
			head := ""
			if id.IsGit {
				head, _ = repo.RunGit(ctx, id.RootPath, "rev-parse", "HEAD")
			}
			sum := sha256.Sum256([]byte(sessID + "|post-tool"))
			if txErr := st.WithWriteTx(ctx, func(tx *sql.Tx) error {
				if err := upsertRepoTx(ctx, tx, id, now); err != nil {
					return err
				}
				_, err := tx.ExecContext(ctx, `
					INSERT INTO sessions(session_id, repo_id, agent_client, started_at, git_head_before, dream_status, content_hash)
					VALUES(?, ?, ?, ?, ?, 'pending', ?)
					ON CONFLICT(session_id) DO UPDATE SET
						agent_client = CASE WHEN sessions.agent_client IN ('hook','') THEN excluded.agent_client ELSE sessions.agent_client END,
						repo_id = CASE WHEN (sessions.git_head_before IS NULL OR sessions.git_head_before = '') AND excluded.git_head_before != '' THEN excluded.repo_id ELSE sessions.repo_id END,
						git_head_before = COALESCE(NULLIF(sessions.git_head_before, ''), excluded.git_head_before)
				`, sessID, id.RepoID, agent, now, head, hex.EncodeToString(sum[:8]))
				return err
			}); txErr != nil {
				return txErr
			}
		}

		_, _, err := st.RecordEvent(ctx, sessID, id, "hook", "tool_exec", truncated, eventFiles)
		return err

	case "stop", "session-end":
		if !id.IsGit {
			var childPath string
			_ = st.Reader().QueryRowContext(ctx, `
				SELECT COALESCE(r.last_known_path, '')
				FROM events e
				JOIN repos r ON r.repo_id = e.repo_id
				WHERE e.session_id = ? AND COALESCE(r.last_known_path, '') != ''
				ORDER BY e.created_at DESC
				LIMIT 1
			`, sessID).Scan(&childPath)
			if childPath != "" {
				if childID, cErr := repo.ResolveIdentity(ctx, childPath); cErr == nil && childID.IsGit {
					if childH, rErr := res.ResolveAuto(childID); rErr == nil && !childH.IsQuarantined() && childH.Name() == h.Name() {
						id = childID
						cwd = childID.RootPath
					}
				}
			}
		}

		var headBefore string
		_ = st.Reader().QueryRowContext(ctx, `
			SELECT COALESCE(git_head_before, '') FROM sessions WHERE session_id = ? AND repo_id = ?
		`, sessID, id.RepoID).Scan(&headBefore)

		headAfter, _ := repo.RunGit(ctx, id.RootPath, "rev-parse", "HEAD")
		fp := repo.DetectStack(ctx, id, cwd, paths.IndexCacheDir(), h.IsQuarantined())

		var changedFiles []string
		seenFiles := make(map[string]struct{})
		addFile := func(f string) {
			f = strings.TrimSpace(f)
			if f == "" {
				return
			}
			if _, ok := seenFiles[f]; !ok {
				seenFiles[f] = struct{}{}
				changedFiles = append(changedFiles, f)
			}
		}
		if id.IsGit && hexSHARe.MatchString(headBefore) && hexSHARe.MatchString(headAfter) && headBefore != headAfter {
			if diffOut, dErr := repo.RunGit(ctx, id.RootPath, "diff", "--name-only", "--no-textconv", "--no-ext-diff", "--end-of-options", headBefore, headAfter); dErr == nil && diffOut != "" {
				for _, line := range strings.Split(diffOut, "\n") {
					addFile(line)
				}
			}
		}
		for _, f := range fp.ChangedFiles {
			addFile(f)
		}

		filesJSON, _ := json.Marshal(changedFiles)
		rawSummary := strings.TrimSpace(strField(parsed, "summary"))
		if rawSummary == "" {
			rawSummary = buildStopSummary(agent, headBefore, headAfter, changedFiles)
		}
		san := st.Redactor().Sanitize(rawSummary)
		if san.Blocked {
			return fmt.Errorf("session summary blocked by DLP policy (rules=%v)", san.RedactedRules)
		}
		sum := sha256.Sum256([]byte(sessID + "|" + headAfter))
		return st.WithWriteTx(ctx, func(tx *sql.Tx) error {
			if err := upsertRepoTx(ctx, tx, id, now); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `
				INSERT INTO sessions(session_id, repo_id, agent_client, started_at, ended_at, git_head_after, files_changed, summary_raw, dream_status, content_hash)
				VALUES(?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?)
				ON CONFLICT(session_id) DO UPDATE SET
					agent_client = CASE WHEN sessions.agent_client IN ('hook','') THEN excluded.agent_client ELSE sessions.agent_client END,
					ended_at = excluded.ended_at,
					git_head_after = excluded.git_head_after,
					files_changed = excluded.files_changed,
					summary_raw = excluded.summary_raw
			`, sessID, id.RepoID, agent, now, now, headAfter, string(filesJSON), san.Text, hex.EncodeToString(sum[:8]))
			return err
		})
	}
	return nil
}

func upsertRepoTx(ctx context.Context, tx *sql.Tx, id repo.Identity, now string) error {
	if id.RepoID == "" {
		return nil
	}
	disp := id.DisplayName
	if disp == "" {
		disp = id.RepoID
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO repos(repo_id, display_name, canonical_remote, last_known_path, stack_json, updated_at)
		VALUES(?, ?, ?, ?, '{}', ?)
		ON CONFLICT(repo_id) DO UPDATE SET
			display_name = excluded.display_name,
			canonical_remote = excluded.canonical_remote,
			last_known_path = excluded.last_known_path,
			updated_at = excluded.updated_at
	`, id.RepoID, disp, id.CanonicalRemote, id.RootPath, now)
	return err
}

func buildStopSummary(agent, headBefore, headAfter string, changedFiles []string) string {
	var parts []string
	parts = append(parts, "agent="+agent)

	shortSHA := func(s string) string {
		if len(s) > 12 {
			return s[:12]
		}
		return s
	}
	if headBefore != "" && headAfter != "" && headBefore != headAfter {
		parts = append(parts, fmt.Sprintf("commits=%s..%s", shortSHA(headBefore), shortSHA(headAfter)))
	} else if headAfter != "" {
		parts = append(parts, "head="+shortSHA(headAfter))
	}

	if len(changedFiles) == 0 {
		parts = append(parts, "files_changed=none")
	} else {
		const maxList = 20
		shown := changedFiles
		suffix := ""
		if len(shown) > maxList {
			suffix = fmt.Sprintf(" (+%d more)", len(shown)-maxList)
			shown = shown[:maxList]
		}
		parts = append(parts, "files_changed="+strings.Join(shown, ", ")+suffix)
	}
	return "session ended (" + strings.Join(parts, "; ") + ")"
}

func extractShellCommand(toolInput any) string {
	if s, ok := toolInput.(string); ok {
		return s
	}
	m, ok := toolInput.(map[string]any)
	if !ok {
		return ""
	}
	for _, k := range []string{"command", "CommandLine", "cmd", "command_line"} {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func isReadOnlyShellCommand(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return true
	}
	segments, safe := splitShellSegments(trimmed)
	if !safe {
		return false
	}
	if len(segments) == 0 {
		return true
	}
	for _, seg := range segments {
		if !isReadOnlySegment(seg) {
			return false
		}
	}
	return true
}

// splitShellSegments splits a shell command into pipeline/chain segments while rejecting
// unquoted output redirections or subshell substitutions.
func splitShellSegments(cmd string) ([][]string, bool) {
	var segments [][]string
	var curTokens []string
	var curTok strings.Builder
	hasToken := false

	flushToken := func() {
		if hasToken || curTok.Len() > 0 {
			curTokens = append(curTokens, curTok.String())
			curTok.Reset()
			hasToken = false
		}
	}
	flushSegment := func() {
		flushToken()
		if len(curTokens) > 0 {
			segments = append(segments, curTokens)
			curTokens = nil
		}
	}

	inSingle := false
	inDouble := false
	escaped := false

	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if escaped {
			curTok.WriteByte(ch)
			hasToken = true
			escaped = false
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				curTok.WriteByte(ch)
			}
			hasToken = true
			continue
		}
		if inDouble {
			switch ch {
			case '\\':
				escaped = true
			case '"':
				inDouble = false
			case '`':
				return nil, false
			case '$':
				if i+1 < len(cmd) && cmd[i+1] == '(' {
					return nil, false
				}
				curTok.WriteByte(ch)
			default:
				curTok.WriteByte(ch)
			}
			hasToken = true
			continue
		}

		// Unquoted context
		switch ch {
		case '\\':
			escaped = true
			hasToken = true
		case '\'':
			inSingle = true
			hasToken = true
		case '"':
			inDouble = true
			hasToken = true
		case ' ', '\t', '\r':
			flushToken()
		case '\n', ';':
			flushSegment()
		case '>':
			return nil, false
		case '<':
			if i+1 < len(cmd) && cmd[i+1] == '(' {
				return nil, false
			}
			curTok.WriteByte(ch)
			hasToken = true
		case '`':
			return nil, false
		case '$':
			if i+1 < len(cmd) && cmd[i+1] == '(' {
				return nil, false
			}
			curTok.WriteByte(ch)
			hasToken = true
		case '&':
			if i+1 < len(cmd) && cmd[i+1] == '&' {
				i++
			}
			flushSegment()
		case '|':
			if i+1 < len(cmd) && cmd[i+1] == '|' {
				i++
			}
			flushSegment()
		default:
			curTok.WriteByte(ch)
			hasToken = true
		}
	}

	if inSingle || inDouble || escaped {
		return nil, false
	}
	flushSegment()
	return segments, true
}

func isReadOnlySegment(tokens []string) bool {
	idx := 0
	for idx < len(tokens) && isEnvAssign(tokens[idx]) {
		idx++
	}
	if idx >= len(tokens) {
		return false
	}
	base := filepath.Base(tokens[idx])
	args := tokens[idx+1:]

	switch base {
	case "cd", "ls", "cat", "head", "tail", "pwd", "which", "echo", "wc", "grep", "rg",
		"stat", "file", "tree", "dirname", "basename", "realpath", "type", "true", "false":
		return true
	case "find":
		for _, a := range args {
			switch a {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls":
				return false
			}
		}
		return true
	case "git":
		return isReadOnlyGitArgs(args)
	case "bbstack":
		return isReadOnlyBBStackArgs(args)
	default:
		return false
	}
}

func isEnvAssign(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	name := tok[:eq]
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
		isDigit := i > 0 && c >= '0' && c <= '9'
		if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

func isReadOnlyGitArgs(args []string) bool {
	i := 0
	for i < len(args) {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			break
		}
		switch a {
		case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--exec-path", "--config-env":
			i += 2
		default:
			i++
		}
	}
	if i >= len(args) {
		return false
	}
	sub := args[i]
	switch sub {
	case "status", "log", "diff", "show", "rev-parse", "ls-files", "describe":
		for _, rest := range args[i+1:] {
			if rest == "--output" || strings.HasPrefix(rest, "--output=") {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func isReadOnlyBBStackArgs(args []string) bool {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			if (a == "--profile" || a == "--repo" || a == "--config" || a == "-p" || a == "-r") && i+1 < len(args) {
				i++
			}
			continue
		}
		pos = append(pos, a)
	}
	if len(pos) == 0 {
		return false
	}
	switch pos[0] {
	case "explain", "audit", "doctor", "version", "status":
		return true
	case "memory":
		return len(pos) >= 2 && (pos[1] == "search" || pos[1] == "list")
	case "dream":
		return len(pos) >= 2 && (pos[1] == "status" || pos[1] == "report")
	case "skills":
		return len(pos) >= 2 && (pos[1] == "list" || pos[1] == "lint")
	case "models":
		return len(pos) >= 2 && pos[1] == "list"
	default:
		return false
	}
}

func isFileEditTool(name string) bool {
	switch name {
	case "edit_file", "write_file", "Edit", "Write", "MultiEdit", "NotebookEdit",
		"replace_file_content", "multi_replace_file_content":
		return true
	default:
		return false
	}
}

func extractTargetPath(toolName string, toolInput any) string {
	if isFileEditTool(toolName) {
		if m, ok := toolInput.(map[string]any); ok {
			for _, k := range []string{"Path", "file_path", "path", "TargetFile", "TargetFilePath"} {
				if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
					return filepath.Clean(strings.TrimSpace(s))
				}
			}
		}
		return ""
	}
	if strings.EqualFold(toolName, "Bash") || strings.EqualFold(toolName, "shell") || toolName == "run_command" {
		segs, safe := splitShellSegments(strings.TrimSpace(extractShellCommand(toolInput)))
		if safe && len(segs) > 0 && len(segs[0]) >= 2 && segs[0][0] == "cd" && filepath.IsAbs(segs[0][1]) {
			return filepath.Clean(segs[0][1])
		}
	}
	return ""
}

func isAgentScratchPath(p string) bool {
	clean := filepath.Clean(p)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cleanHome := filepath.Clean(home)
		for _, sub := range []string{".gemini", ".claude", ".opencode", filepath.Join(".config", "opencode")} {
			prefix := filepath.Join(cleanHome, sub) + string(filepath.Separator)
			if strings.HasPrefix(clean, prefix) {
				return true
			}
		}
	}
	return false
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
