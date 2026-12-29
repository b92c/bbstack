package config

// GlobalConfig represents ~/.config/bbstack/config.yaml.
type GlobalConfig struct {
	Version         int                `yaml:"version" json:"version"`
	UnmatchedPolicy string             `yaml:"unmatched_policy" json:"unmatched_policy"` // quarantine | default_profile
	DefaultProfile  string             `yaml:"default_profile,omitempty" json:"default_profile,omitempty"`
	Profiles        []string           `yaml:"profiles" json:"profiles"`
	Skills          GlobalSkillsConfig `yaml:"skills,omitempty" json:"skills,omitempty"`
}

// GlobalSkillsConfig controls built-in skill catalog activation globally.
type GlobalSkillsConfig struct {
	CatalogDefaults *bool    `yaml:"catalog_defaults,omitempty" json:"catalog_defaults,omitempty"`
	Enabled         []string `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Disabled        []string `yaml:"disabled,omitempty" json:"disabled,omitempty"`
}

// UseCatalogDefaults returns true unless catalog_defaults is explicitly false.
func (c GlobalSkillsConfig) UseCatalogDefaults() bool {
	return c.CatalogDefaults == nil || *c.CatalogDefaults
}

// ProfileSkillsConfig overrides skill activation for a single profile.
type ProfileSkillsConfig struct {
	Enable  []string `yaml:"enable,omitempty" json:"enable,omitempty"`
	Disable []string `yaml:"disable,omitempty" json:"disable,omitempty"`
}

// ProfileConfig represents ~/.config/bbstack/profiles/<name>/profile.yaml.
type ProfileConfig struct {
	Name       string              `yaml:"name" json:"name"`
	Isolation  string              `yaml:"isolation" json:"isolation"` // strict | standard
	Match      MatchConfig         `yaml:"match,omitempty" json:"match,omitempty"`
	Encryption EncryptionConfig    `yaml:"encryption,omitempty" json:"encryption,omitempty"`
	Egress     EgressConfig        `yaml:"egress,omitempty" json:"egress,omitempty"`
	DLP        DLPConfig           `yaml:"dlp,omitempty" json:"dlp,omitempty"`
	Dream      DreamConfig         `yaml:"dream,omitempty" json:"dream,omitempty"`
	Context    ContextConfig       `yaml:"context,omitempty" json:"context,omitempty"`
	Skills     ProfileSkillsConfig `yaml:"skills,omitempty" json:"skills,omitempty"`
}

type MatchConfig struct {
	GitRemotes []string `yaml:"git_remotes,omitempty" json:"git_remotes,omitempty"`
	Paths      []string `yaml:"paths,omitempty" json:"paths,omitempty"`
}

type EncryptionConfig struct {
	Enabled bool   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	KeyRef  string `yaml:"key_ref,omitempty" json:"key_ref,omitempty"`
}

type EgressConfig struct {
	AllowExternalLLMs bool             `yaml:"allow_external_llms,omitempty" json:"allow_external_llms,omitempty"`
	BlockUnlisted     bool             `yaml:"block_unlisted,omitempty" json:"block_unlisted,omitempty"`
	AllowedProviders  []ProviderConfig `yaml:"allowed_providers,omitempty" json:"allowed_providers,omitempty"`
}

type ProviderConfig struct {
	ID            string `yaml:"id" json:"id"`
	Type          string `yaml:"type" json:"type"` // anthropic | gemini | vertex_ai | openai_compat | ollama
	BaseURL       string `yaml:"base_url,omitempty" json:"base_url,omitempty"`
	APIKeyRef     string `yaml:"api_key_ref,omitempty" json:"api_key_ref,omitempty"`
	ProjectEnv    string `yaml:"project_env,omitempty" json:"project_env,omitempty"`
	Model         string `yaml:"model" json:"model"`
	DataRetention string `yaml:"data_retention,omitempty" json:"data_retention,omitempty"`
}

type DLPConfig struct {
	Enabled        bool            `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Mode           string          `yaml:"mode,omitempty" json:"mode,omitempty"` // redact_and_log | block_on_match
	CustomPatterns []CustomPattern `yaml:"custom_patterns,omitempty" json:"custom_patterns,omitempty"`
}

type CustomPattern struct {
	Name  string `yaml:"name" json:"name"`
	Regex string `yaml:"regex" json:"regex"`
}

type DreamConfig struct {
	Enabled           bool    `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Trigger           string  `yaml:"trigger,omitempty" json:"trigger,omitempty"` // debounced | schedule | manual_only
	DebounceMinutes   int     `yaml:"debounce_minutes,omitempty" json:"debounce_minutes,omitempty"`
	MinSessions       int     `yaml:"min_sessions,omitempty" json:"min_sessions,omitempty"`
	RequireACPower    bool    `yaml:"require_ac_power,omitempty" json:"require_ac_power,omitempty"`
	DailyCostCapUSD   float64 `yaml:"daily_cost_cap_usd,omitempty" json:"daily_cost_cap_usd,omitempty"`
	MonthlyCostCapUSD float64 `yaml:"monthly_cost_cap_usd,omitempty" json:"monthly_cost_cap_usd,omitempty"`
	ProviderRef       string  `yaml:"provider_ref,omitempty" json:"provider_ref,omitempty"`
}

type ContextConfig struct {
	BootstrapTokenBudget int    `yaml:"bootstrap_token_budget,omitempty" json:"bootstrap_token_budget,omitempty"`
	OnDemandTokenBudget  int    `yaml:"on_demand_token_budget,omitempty" json:"on_demand_token_budget,omitempty"`
	Embeddings           string `yaml:"embeddings,omitempty" json:"embeddings,omitempty"` // disabled | local_only | ollama | provider_ref
	EmbeddingModel       string `yaml:"embedding_model,omitempty" json:"embedding_model,omitempty"`
}

// DefaultProfileConfig returns safe defaults for a newly created profile.
func DefaultProfileConfig(name string) ProfileConfig {
	isolation := "standard"
	if name == "work" {
		isolation = "strict"
	}
	return ProfileConfig{
		Name:      name,
		Isolation: isolation,
		Egress: EgressConfig{
			AllowExternalLLMs: false,
			BlockUnlisted:     true,
		},
		DLP: DLPConfig{
			Enabled: true,
			Mode:    "redact_and_log",
		},
		Dream: DreamConfig{
			Enabled:           true,
			Trigger:           "debounced",
			DebounceMinutes:   15,
			MinSessions:       3,
			DailyCostCapUSD:   0.50,
			MonthlyCostCapUSD: 5.00,
		},
		Context: ContextConfig{
			BootstrapTokenBudget: 2500,
			OnDemandTokenBudget:  6000,
			Embeddings:           "local_only",
			EmbeddingModel:       "bge-small-en-v1.5-q8",
		},
	}
}
