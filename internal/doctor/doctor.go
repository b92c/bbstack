package doctor

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/vfs/xts"
)

// HealthCheckItem represents a single diagnostic check line.
type HealthCheckItem struct {
	Status string // OK | WARN | FAIL
	Detail string
}

// ProfileHealthReport holds single-profile scoped diagnostic results.
type ProfileHealthReport struct {
	Items  []HealthCheckItem
	Issues int
}

// CheckProfileDirNotTracked checks whether a profile's config directory is tracked in ConfigDir's git remote.
// It passes a ConfigDir-relative path (safe for symlinked dotfiles repos), fails closed as WARN on git errors,
// and normalizes remote URLs so embedded credentials are stripped.
func CheckProfileDirNotTracked(ctx context.Context, paths config.Paths, profileName string) *HealthCheckItem {
	remote, err := repo.RunGit(ctx, paths.ConfigDir, "remote", "get-url", "origin")
	if err != nil || remote == "" {
		return nil
	}
	relProfDir := filepath.Join("profiles", filepath.Base(profileName))
	out, err := repo.RunGit(ctx, paths.ConfigDir, "ls-files", "--", relProfDir)
	if err != nil {
		return &HealthCheckItem{
			Status: "WARN",
			Detail: fmt.Sprintf("unable to verify git tracking for %s: %v", relProfDir, err),
		}
	}
	if out != "" {
		return &HealthCheckItem{
			Status: "FAIL",
			Detail: fmt.Sprintf("%s is tracked in git repo (%s)!", relProfDir, repo.NormalizeRemote(remote)),
		}
	}
	return &HealthCheckItem{
		Status: "OK",
		Detail: fmt.Sprintf("%s is not tracked in config git repo", relProfDir),
	}
}

// CheckProfileDB non-destructively checks profile SQLite DB existence and runs PRAGMA quick_check.
func CheckProfileDB(ctx context.Context, paths config.Paths, profileName string) HealthCheckItem {
	dbPath := paths.ProfileDBPath(profileName)
	linfo, err := os.Lstat(dbPath)
	if err != nil {
		if os.IsNotExist(err) {
			return HealthCheckItem{
				Status: "OK",
				Detail: fmt.Sprintf("Profile %q DB: not created yet (lazy on first capture)", profileName),
			}
		}
		return HealthCheckItem{
			Status: "FAIL",
			Detail: fmt.Sprintf("Profile %q DB stat failed: %v", profileName, err),
		}
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return HealthCheckItem{
			Status: "FAIL",
			Detail: fmt.Sprintf("Profile %q DB path must not be a symlink", profileName),
		}
	}
	if !linfo.Mode().IsRegular() {
		return HealthCheckItem{
			Status: "FAIL",
			Detail: fmt.Sprintf("Profile %q DB path is not a regular file", profileName),
		}
	}

	db, err := openReadOnlyProfileDB(ctx, paths, profileName, dbPath)
	if err != nil {
		return HealthCheckItem{
			Status: "FAIL",
			Detail: fmt.Sprintf("Profile %q DB open failed: %v", profileName, err),
		}
	}
	defer func() { _ = db.Close() }()

	var res string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&res); err != nil {
		return HealthCheckItem{
			Status: "FAIL",
			Detail: fmt.Sprintf("Profile %q DB quick_check failed: %v", profileName, err),
		}
	}
	if strings.ToLower(strings.TrimSpace(res)) != "ok" {
		return HealthCheckItem{
			Status: "FAIL",
			Detail: fmt.Sprintf("Profile %q DB quick_check returned %q", profileName, res),
		}
	}
	return HealthCheckItem{
		Status: "OK",
		Detail: fmt.Sprintf("Profile %q DB: quick_check ok", profileName),
	}
}

// CheckProfileDLPAudit summarizes recent DLP and egress audit events for a single profile.
func CheckProfileDLPAudit(paths config.Paths, profileName string) HealthCheckItem {
	auditPath := paths.ProfileAuditLogPath(profileName)
	lines, err := dlp.ReadBoundedTailLines(auditPath, 1000, 1<<20)
	if err != nil {
		if os.IsNotExist(err) {
			return HealthCheckItem{
				Status: "OK",
				Detail: fmt.Sprintf("Profile %q DLP audit: 0 events recorded", profileName),
			}
		}
		return HealthCheckItem{
			Status: "WARN",
			Detail: fmt.Sprintf("Profile %q DLP audit unreadable: %v", profileName, err),
		}
	}
	redactions, egressBlocked := 0, 0
	for _, line := range lines {
		var entry struct {
			Event string `json:"event"`
		}
		if json.Unmarshal([]byte(line), &entry) == nil {
			switch entry.Event {
			case "dlp_redaction":
				redactions++
			case "egress_blocked":
				egressBlocked++
			}
		}
	}
	return HealthCheckItem{
		Status: "OK",
		Detail: fmt.Sprintf("Profile %q DLP audit: %d recent event(s) (redactions=%d, egress_blocked=%d)", profileName, len(lines), redactions, egressBlocked),
	}
}

// CheckProfileLatency computes p50/p95 hook and MCP latencies from StateDir/latency-<safeProfile>.jsonl.
func CheckProfileLatency(paths config.Paths, profileName string) HealthCheckItem {
	safe := sanitizeSafeProfileName(profileName)
	latPath := filepath.Join(paths.StateDir, "latency-"+safe+".jsonl")
	lines, err := dlp.ReadBoundedTailLines(latPath, 500, 1<<20)
	if err != nil {
		if os.IsNotExist(err) {
			return HealthCheckItem{
				Status: "OK",
				Detail: fmt.Sprintf("Profile %q latency: no telemetry recorded yet", profileName),
			}
		}
		return HealthCheckItem{
			Status: "WARN",
			Detail: fmt.Sprintf("Profile %q latency telemetry unreadable: %v", profileName, err),
		}
	}

	var hookDurs, mcpDurs []float64
	for _, line := range lines {
		var entry struct {
			Kind       string  `json:"kind"`
			Op         string  `json:"op"`
			DurationMS float64 `json:"duration_ms"`
		}
		if json.Unmarshal([]byte(line), &entry) != nil || entry.DurationMS < 0 {
			continue
		}
		switch entry.Kind {
		case "hook":
			if entry.Op == "" || entry.Op == "session-start" {
				hookDurs = append(hookDurs, entry.DurationMS)
			}
		case "mcp":
			mcpDurs = append(mcpDurs, entry.DurationMS)
		}
	}

	if len(hookDurs) == 0 && len(mcpDurs) == 0 {
		return HealthCheckItem{
			Status: "OK",
			Detail: fmt.Sprintf("Profile %q latency: 0 valid samples", profileName),
		}
	}

	var parts []string
	status := "OK"
	if len(hookDurs) > 0 {
		p50, p95 := percentiles(hookDurs)
		parts = append(parts, fmt.Sprintf("hook(n=%d p50=%.1fms p95=%.1fms)", len(hookDurs), p50, p95))
		if p95 >= 30.0 {
			status = "WARN"
		}
	}
	if len(mcpDurs) > 0 {
		p50, p95 := percentiles(mcpDurs)
		parts = append(parts, fmt.Sprintf("mcp(n=%d p50=%.1fms p95=%.1fms)", len(mcpDurs), p50, p95))
		if p95 >= 50.0 {
			status = "WARN"
		}
	}
	return HealthCheckItem{
		Status: status,
		Detail: fmt.Sprintf("Profile %q latency: %s", profileName, strings.Join(parts, " ")),
	}
}

// CheckCrossProfileRepoOverlap verifies non-destructively that profile SQLite DBs share zero repo_ids.
func CheckCrossProfileRepoOverlap(ctx context.Context, paths config.Paths, profiles []string) HealthCheckItem {
	repoOwners := make(map[string][]string)
	checkedDBs := 0

	for _, pName := range profiles {
		dbPath := paths.ProfileDBPath(pName)
		linfo, err := os.Lstat(dbPath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return HealthCheckItem{
				Status: "WARN",
				Detail: fmt.Sprintf("Cross-profile isolation: unable to stat %q DB: %v", pName, err),
			}
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			return HealthCheckItem{
				Status: "FAIL",
				Detail: fmt.Sprintf("Cross-profile isolation: %q DB path must not be a symlink", pName),
			}
		}
		db, err := openReadOnlyProfileDB(ctx, paths, pName, dbPath)
		if err != nil {
			return HealthCheckItem{
				Status: "WARN",
				Detail: fmt.Sprintf("Cross-profile isolation: unable to inspect %q DB: %v", pName, err),
			}
		}
		checkedDBs++
		repoIDs, qErr := collectDBRepoIDs(ctx, db)
		_ = db.Close()
		if qErr != nil {
			return HealthCheckItem{
				Status: "WARN",
				Detail: fmt.Sprintf("Cross-profile isolation: unable to query %q DB: %v", pName, qErr),
			}
		}
		for _, rid := range repoIDs {
			repoOwners[rid] = append(repoOwners[rid], pName)
		}
	}

	var overlaps []string
	for rid, owners := range repoOwners {
		if len(owners) > 1 {
			overlaps = append(overlaps, fmt.Sprintf("%s(%s)", rid, strings.Join(owners, ",")))
		}
	}
	slices.Sort(overlaps)
	if len(overlaps) > 0 {
		return HealthCheckItem{
			Status: "FAIL",
			Detail: fmt.Sprintf("Cross-profile repo overlap detected (%d shared repo_id(s)): %s", len(overlaps), strings.Join(overlaps, "; ")),
		}
	}
	return HealthCheckItem{
		Status: "OK",
		Detail: fmt.Sprintf("Cross-profile repo isolation: 0 shared repo_id(s) across %d profile DB(s)", checkedDBs),
	}
}

// CheckTier1AgentIntegrations inspects MCP and lifecycle hook wiring for Claude Code, Gemini CLI, OpenCode, and Antigravity.
func CheckTier1AgentIntegrations() []HealthCheckItem {
	home, err := os.UserHomeDir()
	if err != nil {
		return []HealthCheckItem{{
			Status: "WARN",
			Detail: fmt.Sprintf("Agent integrations: unable to resolve home dir: %v", err),
		}}
	}

	var items []HealthCheckItem

	// 1. Claude Code
	claudeMCP := jsonHasNestedKey(filepath.Join(home, ".claude.json"), "mcpServers", "bbstack")
	claudeHooks := jsonHasAnyString(filepath.Join(home, ".claude", "settings.json"), "hooks", "hook claude")
	items = append(items, formatAgentItem("claude", claudeMCP, claudeHooks))

	// 2. Gemini CLI
	geminiMCP := jsonHasNestedKey(filepath.Join(home, ".gemini", "settings.json"), "mcpServers", "bbstack")
	geminiHooks := jsonHasAnyString(filepath.Join(home, ".gemini", "settings.json"), "hooks", "hook gemini")
	items = append(items, formatAgentItem("gemini", geminiMCP, geminiHooks))

	// 3. OpenCode
	opencodeMCP := jsonHasNestedKey(filepath.Join(home, ".config", "opencode", "opencode.json"), "mcp", "bbstack")
	opencodePlugin := regularFileExists(filepath.Join(home, ".config", "opencode", "plugin", "bbstack.js"))
	items = append(items, formatAgentItem("opencode", opencodeMCP, opencodePlugin))

	// 4. Antigravity
	agMCP := jsonHasNestedKey(filepath.Join(home, ".gemini", "config", "mcp_config.json"), "mcpServers", "bbstack")
	agHooks := jsonHasNestedKey(filepath.Join(home, ".gemini", "config", "hooks.json"), "bbstack", "")
	items = append(items, formatAgentItem("antigravity", agMCP, agHooks))

	return items
}

func collectDBRepoIDs(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT repo_id FROM repos`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []string
	for rows.Next() {
		var rid string
		if err := rows.Scan(&rid); err != nil {
			return nil, err
		}
		if rid != "" {
			out = append(out, rid)
		}
	}
	return out, rows.Err()
}

func formatAgentItem(agent string, hasMCP, hasHooks bool) HealthCheckItem {
	switch {
	case hasMCP && hasHooks:
		return HealthCheckItem{
			Status: "OK",
			Detail: fmt.Sprintf("Agent %s: MCP + hooks configured", agent),
		}
	case hasMCP:
		return HealthCheckItem{
			Status: "WARN",
			Detail: fmt.Sprintf("Agent %s: MCP configured, hooks/plugin missing (run 'bbstack setup %s')", agent, agent),
		}
	case hasHooks:
		return HealthCheckItem{
			Status: "WARN",
			Detail: fmt.Sprintf("Agent %s: hooks configured, MCP missing (run 'bbstack setup %s')", agent, agent),
		}
	default:
		return HealthCheckItem{
			Status: "WARN",
			Detail: fmt.Sprintf("Agent %s: not configured (run 'bbstack setup %s')", agent, agent),
		}
	}
}

func jsonHasNestedKey(path, topKey, subKey string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var root map[string]any
	if json.Unmarshal(b, &root) != nil {
		return false
	}
	val, ok := root[topKey]
	if !ok {
		return false
	}
	if subKey == "" {
		return val != nil
	}
	sub, ok := val.(map[string]any)
	if !ok {
		return false
	}
	_, exists := sub[subKey]
	return exists
}

func jsonHasAnyString(path, topKey, needle string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var root map[string]any
	if json.Unmarshal(b, &root) != nil {
		return false
	}
	val, ok := root[topKey]
	if !ok {
		return false
	}
	encoded, err := json.Marshal(val)
	if err != nil {
		return false
	}
	return strings.Contains(string(encoded), needle)
}

func regularFileExists(path string) bool {
	linfo, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return linfo.Mode()&os.ModeSymlink == 0 && linfo.Mode().IsRegular()
}

func openReadOnlyProfileDB(ctx context.Context, paths config.Paths, profileName, dbPath string) (*sql.DB, error) {
	cfg, err := config.LoadProfile(paths, profileName)
	if err != nil {
		return nil, err
	}
	encrypted := cfg.Encryption.Enabled
	var secret string
	if encrypted {
		secret, err = config.ResolveSecret(ctx, cfg.Encryption.KeyRef)
		if err != nil {
			return nil, fmt.Errorf("resolve encryption key: %w", err)
		}
		if secret == "" || strings.ContainsRune(secret, '\x00') {
			return nil, fmt.Errorf("encryption key is empty or contains NUL byte")
		}
	}

	u := &url.URL{Scheme: "file", Path: dbPath}
	q := url.Values{}
	if encrypted {
		q.Set("vfs", "xts")
	}
	u.RawQuery = q.Encode()

	return driver.Open(u.String(), func(conn *sqlite3.Conn) error {
		if encrypted {
			escaped := strings.ReplaceAll(secret, "'", "''")
			if err := conn.Exec("PRAGMA textkey='" + escaped + "'"); err != nil {
				return fmt.Errorf("apply textkey: %w", err)
			}
		}
		for _, p := range []string{
			"PRAGMA busy_timeout = 3000",
			"PRAGMA query_only = ON",
		} {
			if err := conn.Exec(p); err != nil {
				return fmt.Errorf("exec %s: %w", p, err)
			}
		}
		return nil
	})
}

func sanitizeSafeProfileName(profile string) string {
	base := filepath.Base(strings.TrimSpace(profile))
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return "quarantine"
	}
	for i := 0; i < len(base); i++ {
		c := base[i]
		isValid := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
		if !isValid {
			return "quarantine"
		}
	}
	return base
}

func percentiles(vals []float64) (p50, p95 float64) {
	if len(vals) == 0 {
		return 0, 0
	}
	sorted := slices.Clone(vals)
	slices.Sort(sorted)
	idx50 := int(math.Ceil(0.50*float64(len(sorted)))) - 1
	idx95 := int(math.Ceil(0.95*float64(len(sorted)))) - 1
	idx50 = max(0, min(len(sorted)-1, idx50))
	idx95 = max(0, min(len(sorted)-1, idx95))
	return sorted[idx50], sorted[idx95]
}

// RunProfileHealthChecks performs doctor checks strictly scoped to activeProfileName without inspecting other profiles.
// Callers that already loaded the skill catalog may pass cat and loadErrs to avoid parsing skills twice.
func RunProfileHealthChecks(ctx context.Context, paths config.Paths, activeProfileName string, cat map[string]skills.Skill, loadErrs []error) ProfileHealthReport {
	var rep ProfileHealthReport

	global, err := config.LoadGlobal(paths)
	if err != nil {
		rep.Items = append(rep.Items, HealthCheckItem{
			Status: "FAIL",
			Detail: fmt.Sprintf("Global config: %v", err),
		})
		rep.Issues++
	} else {
		rep.Items = append(rep.Items, HealthCheckItem{
			Status: "OK",
			Detail: fmt.Sprintf("Global config (unmatched_policy=%s)", global.UnmatchedPolicy),
		})
	}

	var profileCfg *config.ProfileConfig
	if activeProfileName == "" || activeProfileName == "quarantine" {
		rep.Items = append(rep.Items, HealthCheckItem{
			Status: "WARN",
			Detail: "Profile \"quarantine\": isolated read-only mode (profile config/storage skipped)",
		})
	} else {
		if pc, err := config.LoadProfile(paths, activeProfileName); err != nil {
			rep.Items = append(rep.Items, HealthCheckItem{
				Status: "FAIL",
				Detail: fmt.Sprintf("Profile %q: %v", activeProfileName, err),
			})
			rep.Issues++
		} else {
			profileCfg = &pc
			rep.Items = append(rep.Items, HealthCheckItem{
				Status: "OK",
				Detail: fmt.Sprintf("Profile %q validated (zero literal secrets)", activeProfileName),
			})
		}

		if gitItem := CheckProfileDirNotTracked(ctx, paths, activeProfileName); gitItem != nil {
			rep.Items = append(rep.Items, *gitItem)
			if gitItem.Status == "FAIL" {
				rep.Issues++
			}
		}

		dbItem := CheckProfileDB(ctx, paths, activeProfileName)
		rep.Items = append(rep.Items, dbItem)
		if dbItem.Status == "FAIL" {
			rep.Issues++
		}

		rep.Items = append(rep.Items, CheckProfileDLPAudit(paths, activeProfileName))
		rep.Items = append(rep.Items, CheckProfileLatency(paths, activeProfileName))
	}

	if cat == nil && loadErrs == nil {
		var globalCfg *config.GlobalConfig
		if err == nil {
			globalCfg = &global
		}
		cat, _, loadErrs = skills.LoadForRuntime(paths, globalCfg, profileCfg)
	}
	for _, le := range loadErrs {
		rep.Items = append(rep.Items, HealthCheckItem{
			Status: "WARN",
			Detail: fmt.Sprintf("Skill load error: %v", le),
		})
		rep.Issues++
	}
	for _, w := range skills.ValidateCatalog(cat) {
		rep.Items = append(rep.Items, HealthCheckItem{
			Status: "WARN",
			Detail: w,
		})
	}
	rep.Items = append(rep.Items, HealthCheckItem{
		Status: "OK",
		Detail: fmt.Sprintf("Loaded %d skills (global + packs + active profile)", len(cat)),
	})

	return rep
}
