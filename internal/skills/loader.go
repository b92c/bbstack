package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/b92c/bbstack/internal/config"
)

// LoadFromDir loads all skills in dir (supporting both <id>/SKILL.md and flat <id>.md).
func LoadFromDir(dir, layer string) ([]Skill, []error) {
	var out []Skill
	var errs []error

	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []error{err}
	}

	entries, err := os.ReadDir(realDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []error{err}
	}

	for _, e := range entries {
		full := filepath.Join(realDir, e.Name())
		if e.IsDir() {
			candidate := filepath.Join(full, "SKILL.md")
			realCand, err := filepath.EvalSymlinks(candidate)
			if err != nil {
				if !os.IsNotExist(err) {
					errs = append(errs, err)
				}
				continue
			}
			if !strings.HasPrefix(realCand, realDir+string(filepath.Separator)) {
				errs = append(errs, fmt.Errorf("%s: symlink escapes skill directory %q", candidate, realDir))
				continue
			}
			b, err := os.ReadFile(realCand)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			sk, err := ParseAndValidate(realCand, b, layer)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if sk.Meta.ID != e.Name() {
				errs = append(errs, fmt.Errorf("%s: skill id %q does not match directory name %q", candidate, sk.Meta.ID, e.Name()))
				continue
			}
			if layer != "global" {
				sk.Meta.Locked = false
			}
			out = append(out, sk)
			continue
		}
		if strings.HasSuffix(e.Name(), ".md") {
			realFile, err := filepath.EvalSymlinks(full)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if !strings.HasPrefix(realFile, realDir+string(filepath.Separator)) {
				errs = append(errs, fmt.Errorf("%s: symlink escapes skill directory %q", full, realDir))
				continue
			}
			b, err := os.ReadFile(realFile)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			sk, err := ParseAndValidate(realFile, b, layer)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			baseID := strings.TrimSuffix(e.Name(), ".md")
			if sk.Meta.ID != baseID {
				errs = append(errs, fmt.Errorf("%s: skill id %q does not match filename %q", full, sk.Meta.ID, baseID))
				continue
			}
			if layer != "global" {
				sk.Meta.Locked = false
			}
			out = append(out, sk)
		}
	}
	return out, errs
}

// LoadLayered loads skills in precedence order: global -> packs -> profile,
// preventing lower layers from overriding locked skills.
func LoadLayered(globalDir string, packDirs []string, profileDir string) (map[string]Skill, []error) {
	catalog := make(map[string]Skill)
	var errs []error

	apply := func(list []Skill) {
		for _, sk := range list {
			if existing, ok := catalog[sk.Meta.ID]; ok && existing.Meta.Locked {
				continue // Locked skills in higher-precedence/compliance layers cannot be overridden
			}
			catalog[sk.Meta.ID] = sk
		}
	}

	gSkills, gErrs := LoadFromDir(globalDir, "global")
	errs = append(errs, gErrs...)
	apply(gSkills)

	for _, pDir := range packDirs {
		pSkills, pErrs := LoadFromDir(pDir, "pack")
		errs = append(errs, pErrs...)
		apply(pSkills)
	}

	if profileDir != "" {
		prSkills, prErrs := LoadFromDir(profileDir, "profile")
		errs = append(errs, prErrs...)
		apply(prSkills)
	}

	return catalog, errs
}

// CatalogEntry represents a resolved skill (built-in or local) with activation status.
type CatalogEntry struct {
	Skill         Skill  `json:"-"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	Category      string `json:"category"`
	Source        string `json:"source"` // builtin | global | pack | profile
	DefaultActive bool   `json:"default_active"`
	Active        bool   `json:"active"`
	Locked        bool   `json:"locked,omitempty"`
	Priority      int    `json:"priority"`
}

// LoadOptions configures layered skill loading with built-in presets and activation filters.
type LoadOptions struct {
	GlobalDir       string
	PackDirs        []string
	ProfileDir      string
	IncludeBuiltin  bool
	CatalogDefaults bool
	GlobalEnabled   []string
	GlobalDisabled  []string
	ProfileEnable   []string
	ProfileDisable  []string
}

// LoadEffective resolves skills across builtin -> global -> packs -> profile,
// applies global and profile activation filters, and guarantees locked skills remain active.
func LoadEffective(opts LoadOptions) (map[string]Skill, []CatalogEntry, []error) {
	resolved := make(map[string]Skill)
	var errs []error

	apply := func(list []Skill) {
		for _, sk := range list {
			if existing, ok := resolved[sk.Meta.ID]; ok && existing.Meta.Locked {
				continue
			}
			resolved[sk.Meta.ID] = sk
		}
	}

	if opts.IncludeBuiltin {
		bSkills, bErrs := LoadBuiltin()
		errs = append(errs, bErrs...)
		apply(bSkills)
	}

	gSkills, gErrs := LoadFromDir(opts.GlobalDir, "global")
	errs = append(errs, gErrs...)
	apply(gSkills)

	for _, pDir := range opts.PackDirs {
		pSkills, pErrs := LoadFromDir(pDir, "pack")
		errs = append(errs, pErrs...)
		apply(pSkills)
	}

	if opts.ProfileDir != "" {
		prSkills, prErrs := LoadFromDir(opts.ProfileDir, "profile")
		errs = append(errs, prErrs...)
		apply(prSkills)
	}

	gEn := toSet(opts.GlobalEnabled)
	gDis := toSet(opts.GlobalDisabled)
	pEn := toSet(opts.ProfileEnable)
	pDis := toSet(opts.ProfileDisable)

	isActive := func(sk Skill, defaultActive bool) bool {
		if sk.Meta.Locked {
			return true
		}
		id := sk.Meta.ID
		var active bool
		if sk.Layer == "builtin" {
			active = (opts.CatalogDefaults && defaultActive) || gEn[id]
		} else {
			active = true
		}
		if gDis[id] {
			active = false
		}
		if pEn[id] {
			active = true
		}
		if pDis[id] {
			active = false
		}
		return active
	}

	activeMap := make(map[string]Skill, len(resolved))
	entries := make([]CatalogEntry, 0, len(resolved))
	seen := make(map[string]bool, len(resolved))

	appendEntry := func(id string, sk Skill, meta BuiltinMeta) {
		seen[id] = true
		act := isActive(sk, meta.DefaultActive)
		if act {
			activeMap[id] = sk
		}
		cat := meta.Category
		if cat == "" {
			cat = "custom"
		}
		entries = append(entries, CatalogEntry{
			Skill:         sk,
			ID:            id,
			Name:          sk.Meta.Name,
			Category:      cat,
			Source:        sk.Layer,
			DefaultActive: meta.DefaultActive,
			Active:        act,
			Locked:        sk.Meta.Locked,
			Priority:      sk.Meta.Priority,
		})
	}

	// Preserve curated display order for built-in skills first.
	for _, meta := range builtinRegistry {
		if sk, ok := resolved[meta.ID]; ok {
			appendEntry(meta.ID, sk, meta)
		}
	}

	// Append custom/local skills sorted alphabetically.
	var customIDs []string
	for id := range resolved {
		if !seen[id] {
			customIDs = append(customIDs, id)
		}
	}
	slices.Sort(customIDs)
	for _, id := range customIDs {
		appendEntry(id, resolved[id], BuiltinMeta{})
	}

	return activeMap, entries, errs
}

// LoadForRuntime loads the effective skill catalog using bbstack paths, global config,
// and an optional active profile config.
func LoadForRuntime(paths config.Paths, globalCfg *config.GlobalConfig, profileCfg *config.ProfileConfig) (map[string]Skill, []CatalogEntry, []error) {
	opts := LoadOptions{
		GlobalDir:       paths.SkillsDir(),
		PackDirs:        LoadPackSkillDirs(paths.PacksDir()),
		IncludeBuiltin:  true,
		CatalogDefaults: true,
	}
	if globalCfg != nil {
		opts.CatalogDefaults = globalCfg.Skills.UseCatalogDefaults()
		opts.GlobalEnabled = globalCfg.Skills.Enabled
		opts.GlobalDisabled = globalCfg.Skills.Disabled
	}
	if profileCfg != nil {
		opts.ProfileDir = paths.ProfileSkillsDir(profileCfg.Name)
		opts.ProfileEnable = profileCfg.Skills.Enable
		opts.ProfileDisable = profileCfg.Skills.Disable
	}
	return LoadEffective(opts)
}

func toSet(items []string) map[string]bool {
	if len(items) == 0 {
		return nil
	}
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

// ValidateCatalog checks DAG cycles in requires, missing dependencies, and token budget warnings.
func ValidateCatalog(catalog map[string]Skill) []string {
	var warnings []string

	ids := make([]string, 0, len(catalog))
	for id := range catalog {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	// 0 = unvisited, 1 = visiting, 2 = visited
	state := make(map[string]int, len(catalog))
	var dfs func(id string) bool
	dfs = func(id string) bool {
		if state[id] == 1 {
			return true
		}
		if state[id] == 2 {
			return false
		}
		state[id] = 1
		sk := catalog[id]
		for _, req := range sk.Meta.Composition.Requires {
			if _, ok := catalog[req]; !ok {
				warnings = append(warnings, fmt.Sprintf("skill %q requires missing skill %q", id, req))
				continue
			}
			if dfs(req) {
				warnings = append(warnings, fmt.Sprintf("dependency cycle detected involving skill %q -> %q", id, req))
				return true
			}
		}
		state[id] = 2
		return false
	}

	for _, id := range ids {
		dfs(id)
		sk := catalog[id]
		if tok := EstimateTokens(sk.L2Body); tok > sk.Meta.Budget.FullMaxTokens {
			warnings = append(warnings, fmt.Sprintf("skill %q L2 body (~%d tokens) exceeds full_max_tokens (%d)", id, tok, sk.Meta.Budget.FullMaxTokens))
		}
	}

	return warnings
}
