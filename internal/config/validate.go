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

var literalSecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`sk-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{20,}`),
	regexp.MustCompile(`ghp_[0-9A-Za-z]{20,}`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`xox[baprs]-[0-9A-Za-z-]{16,}`),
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
	if !strings.HasPrefix(ref, "env:") && !strings.HasPrefix(ref, "keychain:") {
		return fmt.Errorf("%s (%q) must start with 'env:' or 'keychain:'", field, ref)
	}
	return nil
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
	var cfg GlobalConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return GlobalConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.UnmatchedPolicy == "" {
		cfg.UnmatchedPolicy = "quarantine"
	}
	if err := ValidateAgainstSchema(schemas.ConfigSchema, cfg); err != nil {
		return GlobalConfig{}, fmt.Errorf("validate %s: %w", path, err)
	}
	if cfg.UnmatchedPolicy == "default_profile" && cfg.DefaultProfile == "" {
		return GlobalConfig{}, fmt.Errorf("validate %s: default_profile is required when unmatched_policy is 'default_profile'", path)
	}
	return cfg, nil
}

// LoadAndValidateProfile reads and validates profile.yaml, including secret-ref enforcement.
func LoadAndValidateProfile(path string, data []byte) (ProfileConfig, error) {
	var cfg ProfileConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return ProfileConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.Isolation == "" {
		cfg.Isolation = "strict"
	}
	if err := ValidateAgainstSchema(schemas.ProfileSchema, cfg); err != nil {
		return ProfileConfig{}, fmt.Errorf("validate %s: %w", path, err)
	}
	if err := ValidateCredentialRef("encryption.key_ref", cfg.Encryption.KeyRef); err != nil {
		return ProfileConfig{}, fmt.Errorf("validate %s: %w", path, err)
	}
	for i, p := range cfg.Egress.AllowedProviders {
		if err := ValidateCredentialRef(fmt.Sprintf("egress.allowed_providers[%d].api_key_ref", i), p.APIKeyRef); err != nil {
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
