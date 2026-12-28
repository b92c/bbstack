package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/repo"
)

// Resolver resolves a repository identity and cwd into an isolated *Handle.
type Resolver struct {
	paths   config.Paths
	global  config.GlobalConfig
	configs map[string]config.ProfileConfig
}

func NewResolver(paths config.Paths, global config.GlobalConfig) (*Resolver, error) {
	cfgs := make(map[string]config.ProfileConfig, len(global.Profiles))
	for _, name := range global.Profiles {
		cfg, err := config.LoadProfile(paths, name)
		if err != nil {
			return nil, fmt.Errorf("load profile %q: %w", name, err)
		}
		cfgs[name] = cfg
	}
	return &Resolver{
		paths:   paths,
		global:  global,
		configs: cfgs,
	}, nil
}

// ResolveAuto determines the active profile strictly from repo identity (ignoring BBSTACK_PROFILE).
// Used by passive hooks and MCP session pinning to prevent untrusted .env/direnv overrides.
func (r *Resolver) ResolveAuto(id repo.Identity) (*Handle, error) {
	return r.resolveInternal("", id)
}

// ResolveLockedProfile returns a non-quarantined *Handle for an explicitly configured
// profile name without requiring a repo path match (used for async MCP store pre-warming
// when the server process cwd may sit outside match.paths).
// Per-request tool calls still enforce strict repo isolation via ResolveAuto.
func (r *Resolver) ResolveLockedProfile(profileName string) (*Handle, error) {
	cfg, ok := r.configs[profileName]
	if !ok {
		return nil, fmt.Errorf("unknown profile %q", profileName)
	}
	return &Handle{name: profileName, cfg: cfg, paths: r.paths, reason: "locked_profile"}, nil
}

// Resolve determines the active profile deterministically:
// 1. explicitProfile (flag or BBSTACK_PROFILE)
// 2. git_remotes match
// 3. symlink-resolved paths match
// 4. unmatched_policy (quarantine or default_profile)
func (r *Resolver) Resolve(explicitProfile string, id repo.Identity) (*Handle, error) {
	if explicitProfile == "" {
		explicitProfile = os.Getenv("BBSTACK_PROFILE")
	}
	return r.resolveInternal(explicitProfile, id)
}

func (r *Resolver) matchingStrictProfiles(realRoot string) []string {
	var out []string
	for _, name := range r.global.Profiles {
		cfg := r.configs[name]
		if cfg.Isolation == "strict" && len(cfg.Match.Paths) > 0 && matchesAnyPath(cfg.Match.Paths, realRoot) {
			out = append(out, name)
		}
	}
	return out
}

func (r *Resolver) resolveInternal(explicitProfile string, id repo.Identity) (*Handle, error) {
	realRoot := resolveRealPath(id.RootPath)
	strictOwners := r.matchingStrictProfiles(realRoot)

	if explicitProfile != "" {
		cfg, ok := r.configs[explicitProfile]
		if !ok {
			return nil, fmt.Errorf("unknown profile %q", explicitProfile)
		}
		if len(strictOwners) > 1 {
			return r.quarantineHandle(fmt.Sprintf("explicit profile %q rejected: ambiguous strict path match %v", explicitProfile, strictOwners)), nil
		}
		if len(strictOwners) == 1 && strictOwners[0] != explicitProfile {
			return r.quarantineHandle(fmt.Sprintf("explicit profile %q rejected: repo %q resides inside strict profile %q", explicitProfile, id.DisplayName, strictOwners[0])), nil
		}
		if cfg.Isolation == "strict" && (len(cfg.Match.Paths) > 0 || len(cfg.Match.GitRemotes) > 0) {
			if !matchesStrictProfile(cfg, id) {
				return r.quarantineHandle(fmt.Sprintf("explicit profile %q rejected: repo %q outside strict isolation boundary", explicitProfile, id.DisplayName)), nil
			}
		}
		return &Handle{name: explicitProfile, cfg: cfg, paths: r.paths, reason: "explicit"}, nil
	}

	// 2. Match by git remote
	if id.CanonicalRemote != "" {
		var matched []string
		for _, name := range r.global.Profiles {
			cfg := r.configs[name]
			remoteMatched := false
			for _, pat := range cfg.Match.GitRemotes {
				if matchPattern(strings.ToLower(pat), strings.ToLower(id.CanonicalRemote)) {
					remoteMatched = true
					break
				}
			}
			if !remoteMatched {
				continue
			}
			// Enforce strict isolation (and any profile that configures paths):
			// require realRoot to match match.paths to prevent unauthenticated .git/config spoofing.
			if cfg.Isolation == "strict" || len(cfg.Match.Paths) > 0 {
				if !matchesAnyPath(cfg.Match.Paths, realRoot) {
					continue
				}
			}
			matched = append(matched, name)
		}
		if len(matched) == 1 {
			name := matched[0]
			if len(strictOwners) > 1 {
				return r.quarantineHandle(fmt.Sprintf("git_remote match %q conflicts with ambiguous strict paths %v", name, strictOwners)), nil
			}
			if len(strictOwners) == 1 && strictOwners[0] != name {
				return r.quarantineHandle(fmt.Sprintf("git_remote match %q conflicts with strict profile path %q", name, strictOwners[0])), nil
			}
			return &Handle{name: name, cfg: r.configs[name], paths: r.paths, reason: "git_remote"}, nil
		}
		if len(matched) > 1 {
			return r.quarantineHandle(fmt.Sprintf("ambiguous git_remote match across profiles %v", matched)), nil
		}
	}

	// 3. Match by symlink-resolved path
	var pathMatched []string
	for _, name := range r.global.Profiles {
		cfg := r.configs[name]
		if matchesAnyPath(cfg.Match.Paths, realRoot) {
			pathMatched = append(pathMatched, name)
		}
	}
	if len(pathMatched) == 1 {
		name := pathMatched[0]
		return &Handle{name: name, cfg: r.configs[name], paths: r.paths, reason: "path"}, nil
	}
	if len(pathMatched) > 1 {
		return r.quarantineHandle(fmt.Sprintf("ambiguous path match across profiles %v", pathMatched)), nil
	}

	// 4. Fallback
	if r.global.UnmatchedPolicy == "default_profile" && r.global.DefaultProfile != "" {
		if cfg, ok := r.configs[r.global.DefaultProfile]; ok {
			return &Handle{name: cfg.Name, cfg: cfg, paths: r.paths, reason: "default_profile"}, nil
		}
	}

	return r.quarantineHandle("unmatched repository (quarantine policy)"), nil
}

func (r *Resolver) quarantineHandle(reason string) *Handle {
	return &Handle{
		name:        "quarantine",
		quarantined: true,
		reason:      reason,
		cfg:         config.DefaultProfileConfig("quarantine"),
		paths:       r.paths,
	}
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func resolveRealPath(p string) string {
	clean := filepath.Clean(p)
	// Handle trailing /** glob before EvalSymlinks
	suffix := ""
	if strings.HasSuffix(clean, "/**") {
		clean = strings.TrimSuffix(clean, "/**")
		suffix = "/**"
	} else if strings.HasSuffix(clean, "/*") {
		clean = strings.TrimSuffix(clean, "/*")
		suffix = "/*"
	}
	clean = evalExistingPrefix(clean)
	return filepath.ToSlash(clean) + suffix
}

func evalExistingPrefix(p string) string {
	clean := filepath.Clean(p)
	if real, err := filepath.EvalSymlinks(clean); err == nil {
		return real
	}
	var tail []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, 1+len(tail))
			parts = append(parts, real)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Join(parts...)
		}
	}
}

func matchesStrictProfile(cfg config.ProfileConfig, id repo.Identity) bool {
	realRoot := resolveRealPath(id.RootPath)
	if len(cfg.Match.Paths) > 0 {
		return matchesAnyPath(cfg.Match.Paths, realRoot)
	}
	if len(cfg.Match.GitRemotes) > 0 && id.CanonicalRemote != "" {
		for _, pat := range cfg.Match.GitRemotes {
			if matchPattern(strings.ToLower(pat), strings.ToLower(id.CanonicalRemote)) {
				return true
			}
		}
	}
	return false
}

func matchPattern(pattern, value string) bool {
	if strings.HasSuffix(pattern, "/*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(value, prefix)
	}
	ok, _ := filepath.Match(pattern, value)
	return ok || pattern == value
}

func matchesAnyPath(patterns []string, realRoot string) bool {
	for _, pat := range patterns {
		expanded := resolveRealPath(expandHome(pat))
		if matchPathPattern(expanded, realRoot) {
			return true
		}
	}
	return false
}

func matchPathPattern(pattern, target string) bool {
	if strings.HasSuffix(pattern, "/**") {
		prefix := strings.TrimSuffix(pattern, "/**")
		return target == prefix || strings.HasPrefix(target, prefix+"/")
	}
	if strings.HasSuffix(pattern, "/*") {
		prefix := strings.TrimSuffix(pattern, "/*")
		return filepath.ToSlash(filepath.Dir(target)) == prefix
	}
	if !strings.ContainsAny(pattern, "*?[") {
		trimmed := strings.TrimSuffix(pattern, "/")
		if trimmed == "" {
			return target == "/" || strings.HasPrefix(target, "/")
		}
		return target == trimmed || strings.HasPrefix(target, trimmed+"/")
	}
	ok, _ := filepath.Match(pattern, target)
	return ok || pattern == target
}
