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

func (r *Resolver) resolveInternal(explicitProfile string, id repo.Identity) (*Handle, error) {
	if explicitProfile != "" {
		cfg, ok := r.configs[explicitProfile]
		if !ok {
			return nil, fmt.Errorf("unknown profile %q", explicitProfile)
		}
		return &Handle{name: explicitProfile, cfg: cfg, paths: r.paths, reason: "explicit"}, nil
	}

	// 2. Match by git remote
	if id.CanonicalRemote != "" {
		var matched []string
		for _, name := range r.global.Profiles {
			cfg := r.configs[name]
			for _, pat := range cfg.Match.GitRemotes {
				if matchPattern(strings.ToLower(pat), strings.ToLower(id.CanonicalRemote)) {
					matched = append(matched, name)
					break
				}
			}
		}
		if len(matched) == 1 {
			name := matched[0]
			return &Handle{name: name, cfg: r.configs[name], paths: r.paths, reason: "git_remote"}, nil
		}
		if len(matched) > 1 {
			return r.quarantineHandle(fmt.Sprintf("ambiguous git_remote match across profiles %v", matched)), nil
		}
	}

	// 3. Match by symlink-resolved path
	realRoot := resolveRealPath(id.RootPath)
	var pathMatched []string
	for _, name := range r.global.Profiles {
		cfg := r.configs[name]
		for _, pat := range cfg.Match.Paths {
			expanded := resolveRealPath(expandHome(pat))
			if matchPathPattern(expanded, realRoot) {
				pathMatched = append(pathMatched, name)
				break
			}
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
	if real, err := filepath.EvalSymlinks(clean); err == nil {
		clean = real
	}
	return filepath.ToSlash(clean) + suffix
}

func matchPattern(pattern, value string) bool {
	if strings.HasSuffix(pattern, "/*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(value, prefix)
	}
	ok, _ := filepath.Match(pattern, value)
	return ok || pattern == value
}

func matchPathPattern(pattern, target string) bool {
	if strings.HasSuffix(pattern, "/**") {
		prefix := strings.TrimSuffix(pattern, "/**")
		return target == prefix || strings.HasPrefix(target, prefix+"/")
	}
	if strings.HasSuffix(pattern, "/*") {
		prefix := strings.TrimSuffix(pattern, "/*")
		return filepath.Dir(target) == prefix
	}
	ok, _ := filepath.Match(pattern, target)
	return ok || pattern == target
}
