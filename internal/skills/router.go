package skills

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/b92c/bbstack/internal/repo"
)

// Route ranks all skills in catalog against repo stack, changed files, and taskHint.
func Route(catalog map[string]Skill, fp repo.StackFingerprint, taskHint string, roleFilter string) []MatchResult {
	hintLower := strings.ToLower(taskHint)
	var results []MatchResult

	for _, sk := range catalog {
		if roleFilter != "" && !slices.Contains(sk.Meta.Roles, roleFilter) {
			continue
		}

		var baseScore float64
		var reasons []string

		// 1. Manifest files match (+40)
		for _, f := range sk.Meta.Match.Files {
			for _, mf := range fp.Manifests {
				if filepath.Base(mf) == f || mf == f {
					baseScore += 40
					reasons = append(reasons, "file:"+f)
					break
				}
			}
		}

		// 2. Dependencies match (+35)
		if len(sk.Meta.Match.Dependencies.Any) > 0 {
			for _, dep := range sk.Meta.Match.Dependencies.Any {
				if _, ok := fp.Dependencies[dep]; ok {
					baseScore += 35
					reasons = append(reasons, "dep:"+dep)
					break
				}
			}
		}
		if len(sk.Meta.Match.Dependencies.All) > 0 {
			allOk := true
			for _, dep := range sk.Meta.Match.Dependencies.All {
				if _, ok := fp.Dependencies[dep]; !ok {
					allOk = false
					break
				}
			}
			if allOk {
				baseScore += 40
				reasons = append(reasons, "deps:all")
			}
		}

		// 3. Globs against changed files (+25)
		for _, g := range sk.Meta.Match.Globs {
			matched := false
			for _, cf := range fp.ChangedFiles {
				if matchGlob(g, cf) {
					matched = true
					break
				}
			}
			if matched {
				baseScore += 25
				reasons = append(reasons, "glob:"+g)
				break
			}
		}

		// 4. Intents against taskHint (+30)
		if hintLower != "" {
			for _, intent := range sk.Meta.Match.Intents {
				if strings.Contains(hintLower, strings.ToLower(intent)) {
					baseScore += 30
					reasons = append(reasons, "intent:"+intent)
					break
				}
			}
		}

		// 5. Locked skills always qualify
		if sk.Meta.Locked {
			baseScore += 50
			reasons = append(reasons, "locked")
		}

		if baseScore == 0 {
			continue
		}

		priorityFactor := 0.5 + (float64(sk.Meta.Priority) / 100.0)
		results = append(results, MatchResult{
			Skill:   sk,
			Score:   baseScore * priorityFactor,
			Reasons: reasons,
		})
	}

	slices.SortFunc(results, func(a, b MatchResult) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		return strings.Compare(a.Skill.Meta.ID, b.Skill.Meta.ID)
	})
	return results
}

// Compose resolves transitive requires and detects conflicts_with for explicit skill IDs.
func Compose(catalog map[string]Skill, requestedIDs []string) ([]Skill, []string, []string) {
	seen := make(map[string]bool)
	var ordered []Skill
	var missing []string
	var warnings []string

	var add func(id string)
	add = func(id string) {
		if seen[id] {
			return
		}
		sk, ok := catalog[id]
		if !ok {
			missing = append(missing, id)
			return
		}
		seen[id] = true
		for _, req := range sk.Meta.Composition.Requires {
			add(req)
		}
		ordered = append(ordered, sk)
	}

	for _, id := range requestedIDs {
		add(id)
	}

	// Check conflicts
	for i := 0; i < len(ordered); i++ {
		for _, conf := range ordered[i].Meta.Composition.ConflictsWith {
			if seen[conf] {
				warnings = append(warnings, "conflict between "+ordered[i].Meta.ID+" and "+conf)
			}
		}
	}

	return ordered, missing, warnings
}

func matchGlob(pattern, path string) bool {
	if strings.HasPrefix(pattern, "**/") {
		suffix := strings.TrimPrefix(pattern, "**/")
		ok, _ := filepath.Match(suffix, filepath.Base(path))
		return ok
	}
	ok, _ := filepath.Match(pattern, path)
	return ok
}
