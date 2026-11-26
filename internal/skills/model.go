package skills

// Frontmatter represents the YAML v2 header of a SKILL.md file.
type Frontmatter struct {
	SchemaVersion int             `yaml:"schema_version" json:"schema_version"`
	ID            string          `yaml:"id" json:"id"`
	Name          string          `yaml:"name" json:"name"`
	Version       string          `yaml:"version,omitempty" json:"version,omitempty"`
	Description   string          `yaml:"description,omitempty" json:"description,omitempty"`
	Roles         []string        `yaml:"roles,omitempty" json:"roles,omitempty"`
	Priority      int             `yaml:"priority,omitempty" json:"priority,omitempty"` // 0-100
	Scope         string          `yaml:"scope,omitempty" json:"scope,omitempty"`       // global | profile | pack
	Locked        bool            `yaml:"locked,omitempty" json:"locked,omitempty"`
	Match         MatchSpec       `yaml:"match,omitempty" json:"match,omitempty"`
	Composition   CompositionSpec `yaml:"composition,omitempty" json:"composition,omitempty"`
	Budget        BudgetSpec      `yaml:"budget,omitempty" json:"budget,omitempty"`
}

type MatchSpec struct {
	Files        []string        `yaml:"files,omitempty" json:"files,omitempty"`
	Globs        []string        `yaml:"globs,omitempty" json:"globs,omitempty"`
	Dependencies DependencyMatch `yaml:"dependencies,omitempty" json:"dependencies,omitempty"`
	Intents      []string        `yaml:"intents,omitempty" json:"intents,omitempty"`
}

type DependencyMatch struct {
	Any []string `yaml:"any,omitempty" json:"any,omitempty"`
	All []string `yaml:"all,omitempty" json:"all,omitempty"`
}

type CompositionSpec struct {
	Requires      []string `yaml:"requires,omitempty" json:"requires,omitempty"`
	ConflictsWith []string `yaml:"conflicts_with,omitempty" json:"conflicts_with,omitempty"`
}

type BudgetSpec struct {
	SummaryMaxTokens int `yaml:"summary_max_tokens,omitempty" json:"summary_max_tokens,omitempty"`
	FullMaxTokens    int `yaml:"full_max_tokens,omitempty" json:"full_max_tokens,omitempty"`
}

// Skill is a parsed skill with progressive disclosure layers.
type Skill struct {
	Meta       Frontmatter
	SourcePath string
	Layer      string            // global | pack | profile
	L1Summary  string            // Compact summary for bootstrap
	L2Body     string            // Full skill markdown body
	L3Refs     map[string]string // filename -> path for deep references
}

// MatchResult describes why a skill was selected and its computed score.
type MatchResult struct {
	Skill   Skill    `json:"skill"`
	Score   float64  `json:"score"`
	Reasons []string `json:"reasons"`
}

// EstimateTokens provides a fast, deterministic token count (~4 chars/token, zero external deps).
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	n := (len(text) + 3) / 4
	if n < 1 {
		return 1
	}
	return n
}
