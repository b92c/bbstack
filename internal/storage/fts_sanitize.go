package storage

import "strings"

// SanitizeFTS5Query protects code identifiers (e.g., gorm.Preload, N+1, clean-arch, foo/bar:8080)
// and balances quotes so FTS5 MATCH never throws syntax errors.
func SanitizeFTS5Query(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return `""`
	}
	// Strip unbalanced quotes when not a clean single quoted phrase
	if strings.HasPrefix(trimmed, `"`) && strings.HasSuffix(trimmed, `"`) && len(trimmed) >= 2 && strings.Count(trimmed, `"`) == 2 {
		return trimmed
	}
	trimmed = strings.ReplaceAll(trimmed, `"`, " ")

	parts := strings.Fields(trimmed)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "AND" || p == "OR" || p == "NOT" {
			out = append(out, p)
			continue
		}
		if p == "NEAR" || strings.ContainsAny(p, `.-+/:@*()^`) {
			out = append(out, `"`+p+`"`)
		} else {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return `""`
	}
	return strings.Join(out, " ")
}
