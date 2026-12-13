package storage

import "strings"

// SanitizeFTS5Query protects code identifiers (e.g., gorm.Preload, N+1, clean-arch, foo/bar:8080)
// and quotes all non-operator tokens so FTS5 MATCH never throws syntax errors.
func SanitizeFTS5Query(raw string) string {
	cleaned := strings.ReplaceAll(raw, "\x00", " ")
	trimmed := strings.TrimSpace(cleaned)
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

// HasMultipleFTS5Tokens reports whether raw contains more than one non-operator search token.
func HasMultipleFTS5Tokens(raw string) bool {
	return len(extractFTS5SearchTokens(raw)) > 1
}

// SanitizeFTS5QueryOR joins sanitized non-operator tokens with OR for relaxed natural-language matching.
func SanitizeFTS5QueryOR(raw string) string {
	tokens := extractFTS5SearchTokens(raw)
	if len(tokens) == 0 {
		return SanitizeFTS5Query(raw)
	}
	return strings.Join(tokens, " OR ")
}

func extractFTS5SearchTokens(raw string) []string {
	cleaned := strings.ReplaceAll(raw, "\x00", " ")
	parts := strings.Fields(strings.TrimSpace(cleaned))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "AND" || p == "OR" || p == "NOT" {
			continue
		}
		escaped := strings.ReplaceAll(p, `"`, `""`)
		out = append(out, `"`+escaped+`"`)
	}
	return out
}
