package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/b92c/bbstack/schemas"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

var (
	literalSecretPatterns = []*regexp.Regexp{
		regexp.MustCompile(`sk-[A-Za-z0-9_-]{16,}`),
		regexp.MustCompile(`AIza[0-9A-Za-z_-]{20,}`),
		regexp.MustCompile(`ghp_[0-9A-Za-z]{20,}`),
		regexp.MustCompile(`github_pat_[0-9A-Za-z_]{20,}`),
		regexp.MustCompile(`hf_[0-9A-Za-z]{20,}`),
		regexp.MustCompile(`glpat-[0-9A-Za-z_-]{20,}`),
		regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
		regexp.MustCompile(`xox[baprs]-[0-9A-Za-z-]{16,}`),
	}
	envRefRe      = regexp.MustCompile(`^env:[A-Za-z_][A-Za-z0-9_]*$`)
	keychainRefRe = regexp.MustCompile(`^keychain:[A-Za-z0-9._:/-]+$`)
)

func rejectLiteralSecret(field, val string) error {
	if val == "" {
		return nil
	}
	for _, pat := range literalSecretPatterns {
		if pat.MatchString(val) {
			return fmt.Errorf("%s appears to contain a literal secret", field)
		}
	}
	return nil
}

// ValidateCredentialRef ensures credential references use env: or keychain: and never literal secrets.
func ValidateCredentialRef(field, ref string) error {
	if ref == "" {
		return nil
	}
	for _, pat := range literalSecretPatterns {
		if pat.MatchString(ref) {
			return fmt.Errorf("%s appears to contain a literal secret; use env:VAR_NAME or keychain:SERVICE instead", field)
		}
	}
	if strings.HasPrefix(ref, "env:") {
		if !envRefRe.MatchString(ref) {
			return fmt.Errorf("%s has invalid env reference; must match env:VAR_NAME", field)
		}
		return nil
	}
	if strings.HasPrefix(ref, "keychain:") {
		if !keychainRefRe.MatchString(ref) {
			return fmt.Errorf("%s has invalid keychain reference; must match keychain:SERVICE", field)
		}
		return nil
	}
	return fmt.Errorf("%s must start with 'env:' or 'keychain:' (redacted)", field)
}

// ValidateYAMLAgainstSchema validates raw YAML bytes as an untyped map against an embedded JSON schema
// so unknown/misspelled fields are caught by additionalProperties: false before struct unmarshaling.
func ValidateYAMLAgainstSchema(schemaBytes []byte, yamlData []byte, defaults map[string]any) error {
	var rawMap map[string]any
	if err := yaml.Unmarshal(yamlData, &rawMap); err != nil {
		return fmt.Errorf("parse yaml: %w", err)
	}
	if rawMap == nil {
		rawMap = map[string]any{}
	}
	for k, v := range defaults {
		if _, exists := rawMap[k]; !exists {
			rawMap[k] = v
		}
	}
	return ValidateAgainstSchema(schemaBytes, rawMap)
}

// ValidateAgainstSchema converts a Go struct (via JSON) and validates it against an embedded JSON schema.
func ValidateAgainstSchema(schemaBytes []byte, v any) error {
	c := jsonschema.NewCompiler()
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaBytes))
	if err != nil {
		return fmt.Errorf("unmarshal embedded schema: %w", err)
	}
	if err := c.AddResource("schema.json", schemaDoc); err != nil {
		return fmt.Errorf("add schema resource: %w", err)
	}
	sch, err := c.Compile("schema.json")
	if err != nil {
		return fmt.Errorf("compile schema: %w", err)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal value for validation: %w", err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("unmarshal value for validation: %w", err)
	}
	return sch.Validate(doc)
}

// LoadAndValidateGlobal reads and validates config.yaml.
func LoadAndValidateGlobal(path string, data []byte) (GlobalConfig, error) {
	if err := ValidateYAMLAgainstSchema(schemas.ConfigSchema, data, map[string]any{"unmatched_policy": "quarantine"}); err != nil {
		return GlobalConfig{}, fmt.Errorf("validate %s: %w", path, err)
	}
	var cfg GlobalConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return GlobalConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.UnmatchedPolicy == "" {
		cfg.UnmatchedPolicy = "quarantine"
	}
	if cfg.UnmatchedPolicy == "default_profile" && cfg.DefaultProfile == "" {
		return GlobalConfig{}, fmt.Errorf("validate %s: default_profile is required when unmatched_policy is 'default_profile'", path)
	}
	return cfg, nil
}

// LoadAndValidateProfile reads and validates profile.yaml, including secret-ref enforcement.
func LoadAndValidateProfile(path string, data []byte) (ProfileConfig, error) {
	if err := ValidateYAMLAgainstSchema(schemas.ProfileSchema, data, map[string]any{"isolation": "strict"}); err != nil {
		return ProfileConfig{}, fmt.Errorf("validate %s: %w", path, err)
	}
	var cfg ProfileConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return ProfileConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.Isolation == "" {
		cfg.Isolation = "strict"
	}
	if err := ValidateCredentialRef("encryption.key_ref", cfg.Encryption.KeyRef); err != nil {
		return ProfileConfig{}, fmt.Errorf("validate %s: %w", path, err)
	}
	if err := rejectLiteralSecret("dream.provider_ref", cfg.Dream.ProviderRef); err != nil {
		return ProfileConfig{}, fmt.Errorf("validate %s: %w", path, err)
	}
	for i, rem := range cfg.Match.GitRemotes {
		if err := rejectLiteralSecret(fmt.Sprintf("match.git_remotes[%d]", i), rem); err != nil {
			return ProfileConfig{}, fmt.Errorf("validate %s: %w", path, err)
		}
	}
	for i, p := range cfg.Egress.AllowedProviders {
		if err := ValidateCredentialRef(fmt.Sprintf("egress.allowed_providers[%d].api_key_ref", i), p.APIKeyRef); err != nil {
			return ProfileConfig{}, fmt.Errorf("validate %s: %w", path, err)
		}
		if err := rejectLiteralSecret(fmt.Sprintf("egress.allowed_providers[%d].base_url", i), p.BaseURL); err != nil {
			return ProfileConfig{}, fmt.Errorf("validate %s: %w", path, err)
		}
		if err := rejectLiteralSecret(fmt.Sprintf("egress.allowed_providers[%d].project_env", i), p.ProjectEnv); err != nil {
			return ProfileConfig{}, fmt.Errorf("validate %s: %w", path, err)
		}
	}
	for i, pat := range cfg.DLP.CustomPatterns {
		if _, err := regexp.Compile(pat.Regex); err != nil {
			return ProfileConfig{}, fmt.Errorf("validate %s: dlp.custom_patterns[%d] invalid regex: %w", path, i, err)
		}
	}
	return cfg, nil
}
