package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolvePaths_BBSTACK_HOME(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	p, err := ResolvePaths()
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if p.ConfigDir != filepath.Join(tmp, "config") {
		t.Fatalf("unexpected ConfigDir: %s", p.ConfigDir)
	}
	if err := p.EnsureLayout(); err != nil {
		t.Fatalf("EnsureLayout: %v", err)
	}
	gi, err := os.ReadFile(filepath.Join(p.ConfigDir, ".gitignore"))
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	if !strings.Contains(string(gi), "profiles/work/") {
		t.Fatalf("expected profiles/work/ in .gitignore, got:\n%s", string(gi))
	}
}

func TestValidateProfile_RejectsLiteralAPIKey(t *testing.T) {
	badYAML := []byte(`
name: work
isolation: strict
egress:
  allow_external_llms: true
  allowed_providers:
    - id: corp-claude
      type: anthropic
      model: claude-sonnet-4-5
      api_key_ref: sk-ant-api03-secret1234567890abcdef
`)
	_, err := LoadAndValidateProfile("profile.yaml", badYAML)
	if err == nil {
		t.Fatal("expected error when api_key_ref contains literal secret, got nil")
	}
	if !strings.Contains(err.Error(), "literal secret") {
		t.Fatalf("expected literal secret error, got: %v", err)
	}
}

func TestValidateProfile_AcceptsEnvAndKeychainRefs(t *testing.T) {
	goodYAML := []byte(`
name: work
isolation: strict
match:
  git_remotes:
    - "github.com/acme-corp/*"
egress:
  allow_external_llms: true
  block_unlisted: true
  allowed_providers:
    - id: corp-claude
      type: anthropic
      model: claude-sonnet-4-5
      api_key_ref: env:ANTHROPIC_API_KEY
`)
	cfg, err := LoadAndValidateProfile("profile.yaml", goodYAML)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Name != "work" || cfg.Isolation != "strict" {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}
}

func TestResolvePaths_IgnoresRelativeXDG(t *testing.T) {
	t.Setenv("BBSTACK_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", ".relative-evil")
	t.Setenv("XDG_DATA_HOME", "relative/data")
	t.Setenv("XDG_STATE_HOME", "../escape")

	p, err := ResolvePaths()
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if !filepath.IsAbs(p.ConfigDir) || strings.Contains(p.ConfigDir, "relative-evil") {
		t.Fatalf("expected relative XDG_CONFIG_HOME to be ignored, got %s", p.ConfigDir)
	}
	if !filepath.IsAbs(p.DataDir) || strings.Contains(p.DataDir, "relative") {
		t.Fatalf("expected relative XDG_DATA_HOME to be ignored, got %s", p.DataDir)
	}
	if !filepath.IsAbs(p.StateDir) || strings.Contains(p.StateDir, "escape") {
		t.Fatalf("expected relative XDG_STATE_HOME to be ignored, got %s", p.StateDir)
	}
}

func TestValidateProfile_RejectsUnknownFieldsAndRedactsSecretErrors(t *testing.T) {
	unknownYAML := []byte(`
name: work
isolation: strict
egress:
  allow_external_llm: true
`)
	if _, err := LoadAndValidateProfile("profile.yaml", unknownYAML); err == nil {
		t.Fatal("expected unknown field allow_external_llm to fail schema validation")
	}

	rawPassYAML := []byte(`
name: work
isolation: strict
encryption:
  enabled: true
  key_ref: "MyRawPassphrase99!"
`)
	_, err := LoadAndValidateProfile("profile.yaml", rawPassYAML)
	if err == nil {
		t.Fatal("expected invalid key_ref to fail validation")
	}
	if strings.Contains(err.Error(), "MyRawPassphrase99!") {
		t.Fatalf("raw secret echoed in validation error: %v", err)
	}
}
