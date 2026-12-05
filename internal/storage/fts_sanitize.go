package storage

import "strings"

// SanitizeFTS5Query protects code identifiers (e.g., gorm.Preload, N+1, clean-arch, foo/bar:8080)
// and quotes all non-operator tokens so FTS5 MATCH never throws syntax errors.
func SanitizeFTS5Query(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return `""`
	}

	parts := strings.Fields(trimmed)
	out := make([]string, 0, len(parts))
	for i, p := range parts {
		if p == "AND" || p == "OR" || p == "NOT" {
			// Quote boolean operators if they appear at start, end, or adjacent to another operator
			isStartOrEnd := i == 0 || i == len(parts)-1
			prevOp := i > 0 && (parts[i-1] == "AND" || parts[i-1] == "OR" || parts[i-1] == "NOT")
			if isStartOrEnd || prevOp {
				out = append(out, `"`+p+`"`)
			} else {
				out = append(out, p)
			}
			continue
		}
		escaped := strings.ReplaceAll(p, `"`, `""`)
		out = append(out, `"`+escaped+`"`)
	}
	if len(out) == 0 {
		return `""`
	}
	return strings.Join(out, " ")
}
