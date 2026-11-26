package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// LoadFromDir loads all skills in dir (supporting both <id>/SKILL.md and flat <id>.md).
func LoadFromDir(dir, layer string) ([]Skill, []error) {
	var out []Skill
	var errs []error

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []error{err}
	}

	for _, e := range entries {
		full := filepath.Join(dir, e.Name())
		if e.IsDir() {
			candidate := filepath.Join(full, "SKILL.md")
			if b, err := os.ReadFile(candidate); err == nil {
				sk, err := ParseAndValidate(candidate, b, layer)
				if err != nil {
					errs = append(errs, err)
					continue
				}
				out = append(out, sk)
			}
			continue
		}
		if strings.HasSuffix(e.Name(), ".md") {
			b, err := os.ReadFile(full)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			sk, err := ParseAndValidate(full, b, layer)
			if err != nil {
				errs = append(errs, err)
				continue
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
