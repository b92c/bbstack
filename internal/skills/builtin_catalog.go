package skills

import (
	"embed"
	"path"
	"slices"
	"strings"
)

//go:embed builtin/*/SKILL.md
var builtinFS embed.FS

// BuiltinMeta describes a curated skill shipped inside the bbstack binary.
type BuiltinMeta struct {
	ID            string `json:"id"`
	Category      string `json:"category"`
	DefaultActive bool   `json:"default_active"`
	Locked        bool   `json:"locked,omitempty"`
}

var builtinRegistry = []BuiltinMeta{
	// Group A — Core & default stack presets (active by default)
	{ID: "security-baseline", Category: "core", DefaultActive: true, Locked: true},
	{ID: "code-review", Category: "core", DefaultActive: true},
	{ID: "frontend-react", Category: "stack", DefaultActive: true},
	{ID: "backend-go", Category: "stack", DefaultActive: true},
	{ID: "backend-python", Category: "stack", DefaultActive: true},

	// Group B — Engineering role playbooks (inspired by legacy .context/agents/)
	{ID: "bug-fixer", Category: "role", DefaultActive: false},
	{ID: "feature-developer", Category: "role", DefaultActive: false},
	{ID: "test-writer", Category: "role", DefaultActive: false},
	{ID: "refactoring-specialist", Category: "role", DefaultActive: false},
	{ID: "performance-optimizer", Category: "role", DefaultActive: false},
	{ID: "documentation-writer", Category: "role", DefaultActive: false},
	{ID: "phase-planner", Category: "role", DefaultActive: false},
	{ID: "security-auditor", Category: "role", DefaultActive: false},
	{ID: "agent-architect", Category: "role", DefaultActive: false},
	{ID: "prompt-engineer", Category: "role", DefaultActive: false},

	// Group C — Complementary stack, infra & workflow presets
	{ID: "typescript-strict", Category: "stack", DefaultActive: false},
	{ID: "sql-postgres", Category: "data", DefaultActive: false},
	{ID: "docker-devops", Category: "infra", DefaultActive: false},
	{ID: "api-design", Category: "architecture", DefaultActive: false},
	{ID: "git-pr-hygiene", Category: "workflow", DefaultActive: false},
	{ID: "multi-agent-quality-gate", Category: "workflow", DefaultActive: false},
}

// BuiltinCatalogMeta returns metadata for all curated built-in skills in display order.
func BuiltinCatalogMeta() []BuiltinMeta {
	return slices.Clone(builtinRegistry)
}

// LookupBuiltinMeta returns metadata for a built-in skill ID.
func LookupBuiltinMeta(id string) (BuiltinMeta, bool) {
	for _, m := range builtinRegistry {
		if m.ID == id {
			return m, true
		}
	}
	return BuiltinMeta{}, false
}

// DefaultActiveIDs returns the IDs of all built-in skills enabled by default.
func DefaultActiveIDs() []string {
	var out []string
	for _, m := range builtinRegistry {
		if m.DefaultActive {
			out = append(out, m.ID)
		}
	}
	return out
}

// RawBuiltin returns the raw SKILL.md bytes for a built-in skill ID.
func RawBuiltin(id string) ([]byte, bool) {
	if _, ok := LookupBuiltinMeta(id); !ok {
		return nil, false
	}
	b, err := builtinFS.ReadFile(path.Join("builtin", id, "SKILL.md"))
	if err != nil {
		return nil, false
	}
	return b, true
}

// LoadBuiltin parses and validates every built-in skill from the embedded catalog.
func LoadBuiltin() ([]Skill, []error) {
	out := make([]Skill, 0, len(builtinRegistry))
	var errs []error
	for _, m := range builtinRegistry {
		p := path.Join("builtin", m.ID, "SKILL.md")
		b, err := builtinFS.ReadFile(p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		sk, err := ParseAndValidate("builtin://"+strings.TrimPrefix(p, "builtin/"), b, "builtin")
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if m.Locked {
			sk.Meta.Locked = true
		}
		out = append(out, sk)
	}
	return out, errs
}
