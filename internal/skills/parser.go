package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/schemas"
	"gopkg.in/yaml.v3"
)

const (
	l1MarkerStart = "<!-- L1: SUMMARY"
	l2MarkerStart = "<!-- L2: FULL"
)

// ParseAndValidate parses a SKILL.md v2 file (frontmatter + body) and validates it against the embedded schema.
func ParseAndValidate(path string, raw []byte, layer string) (Skill, error) {
	fmRaw, body, err := splitFrontmatter(string(raw))
	if err != nil {
		return Skill{}, fmt.Errorf("%s: %w", path, err)
	}

	if err := config.ValidateYAMLAgainstSchema(schemas.SkillV2Schema, []byte(fmRaw), nil); err != nil {
		return Skill{}, fmt.Errorf("%s: schema validation failed: %w", path, err)
	}
	var fm Frontmatter
	if err := yaml.Unmarshal([]byte(fmRaw), &fm); err != nil {
		return Skill{}, fmt.Errorf("%s: invalid YAML frontmatter: %w", path, err)
	}
	if fm.Priority == 0 {
		fm.Priority = 50
	}
	if fm.Budget.SummaryMaxTokens == 0 {
		fm.Budget.SummaryMaxTokens = 200
	}
	if fm.Budget.FullMaxTokens == 0 {
		fm.Budget.FullMaxTokens = 2000
	}

	l1 := extractL1Summary(body, fm.Budget.SummaryMaxTokens)
	l3 := discoverL3Refs(path)

	return Skill{
		Meta:       fm,
		SourcePath: path,
		Layer:      layer,
		L1Summary:  l1,
		L2Body:     strings.TrimSpace(body),
		L3Refs:     l3,
	}, nil
}

func splitFrontmatter(content string) (string, string, error) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", "", fmt.Errorf("missing opening YAML frontmatter '---'")
	}
	rest := normalized[4:]
	idx := strings.Index(rest, "\n---\n")
	if idx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			idx = len(rest) - 4
			return rest[:idx], "", nil
		}
		return "", "", fmt.Errorf("missing closing YAML frontmatter '---'")
	}
	return rest[:idx], rest[idx+5:], nil
}

func extractL1Summary(body string, maxTokens int) string {
	trimmed := strings.TrimSpace(body)
	if idx := strings.Index(trimmed, l1MarkerStart); idx >= 0 {
		after := trimmed[idx:]
		if endComment := strings.Index(after, "-->"); endComment >= 0 {
			section := after[endComment+3:]
			if l2Idx := strings.Index(section, l2MarkerStart); l2Idx >= 0 {
				return strings.TrimSpace(section[:l2Idx])
			}
			return truncateToTokens(strings.TrimSpace(section), maxTokens)
		}
	}
	return truncateToTokens(trimmed, maxTokens)
}

func truncateToTokens(s string, maxTokens int) string {
	maxChars := maxTokens * 4
	if len(s) <= maxChars {
		return s
	}
	cut := strings.LastIndex(s[:maxChars], "\n")
	if cut < maxChars/2 {
		cut = maxChars
	}
	return strings.TrimSpace(s[:cut]) + "\n..."
}

func discoverL3Refs(skillPath string) map[string]string {
	refs := make(map[string]string)
	if filepath.Base(skillPath) != "SKILL.md" {
		return refs
	}
	realSkillDir, err := filepath.EvalSymlinks(filepath.Dir(skillPath))
	if err != nil {
		return refs
	}
	refDir := filepath.Join(realSkillDir, "references")
	realRefDir, err := filepath.EvalSymlinks(refDir)
	if err != nil {
		return refs
	}
	if !strings.HasPrefix(realRefDir, realSkillDir+string(filepath.Separator)) {
		return refs
	}
	entries, err := os.ReadDir(realRefDir)
	if err != nil {
		return refs
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			candidate := filepath.Join(realRefDir, e.Name())
			if realCand, err := filepath.EvalSymlinks(candidate); err == nil {
				if strings.HasPrefix(realCand, realRefDir+string(filepath.Separator)) {
					if info, err := os.Stat(realCand); err == nil && info.Mode().IsRegular() {
						refs[e.Name()] = realCand
					}
				}
			}
		}
	}
	return refs
}
