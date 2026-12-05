package dlp

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
)

func TestRedactor_DetectsAll50SyntheticSecretsAndPreservesNormalCode(t *testing.T) {
	audit := filepath.Join(t.TempDir(), "audit.log")
	r := NewRedactor("work", config.DLPConfig{
		Enabled: true,
		Mode:    "redact_and_log",
		CustomPatterns: []config.CustomPattern{
			{Name: "ACME_INTERNAL", Regex: `acme_live_[a-zA-Z0-9]{24,}`},
		},
	}, audit)

	secrets := []string{
		"REDACTED-TEST-FIXTURE",
		"REDACTED-TEST-FIXTURE",
		"REDACTED-TEST-FIXTURE",
		"REDACTED-TEST-FIXTURE",
		"REDACTED-TEST-FIXTURE",
		"REDACTED-TEST-FIXTURE",
		"REDACTED-TEST-FIXTURE",
		"REDACTED-TEST-FIXTURE",
		"REDACTED-TEST-FIXTURE",
		"REDACTED-TEST-FIXTURE",
		"REDACTED-TEST-FIXTURE",
		"Bearer REDACTED-TEST-FIXTURE",
		"password=REDACTED-TEST-FIXTURE",
		"api_key=\"REDACTED-TEST-FIXTURE\"",
		"REDACTED-TEST-FIXTURE",
		"-----BEGIN RSA PRIVATE KEY-----\nREDACTED-TEST-FIXTURE\n-----END RSA PRIVATE KEY-----",
	}
	// Expand to 50+ cases via realistic contexts
	for i := 0; i < 40; i++ {
		secrets = append(secrets, fmt.Sprintf("Authorization: Bearer tok_%02d_XyZ9876543210abcdefGHIJ", i))
	}

	for i, s := range secrets {
		res := r.Sanitize("log line: " + s)
		if len(res.RedactedRules) == 0 || strings.Contains(res.Text, s) {
			t.Fatalf("case %d failed to redact secret %q -> %q", i, s, res.Text)
		}
	}

	// Normal code, UUIDs, and git SHAs must NOT be corrupted
	safeSnippets := []string{
		"commit 4b825dc642cb6eb9a060e54bf8d69288fbee4904 fixed gorm.Preload",
		"request_id=550e8400-e29b-41d4-a716-446655440000",
		"func Handle(ctx context.Context) error { return fmt.Errorf(\"op: %w\", err) }",
	}
	for _, safe := range safeSnippets {
		res := r.Sanitize(safe)
		if len(res.RedactedRules) > 0 || res.Text != safe {
			t.Fatalf("false positive on safe snippet %q -> %q (rules=%v)", safe, res.Text, res.RedactedRules)
		}
	}
}

func TestRedactor_JSONSecretsAndAuthAndURISchemes(t *testing.T) {
	audit := filepath.Join(t.TempDir(), "audit.log")
	r := NewRedactor("work", config.DLPConfig{Enabled: true, Mode: "block_on_match"}, audit)

	cases := []string{
		`{"api_key":"REDACTED-TEST-FIXTURE"}`,
		`{"password": "REDACTED-TEST-FIXTURE"}`,
		`{\"aws_secret_access_key\": \"REDACTED-TEST-FIXTURE\"}`,
		`Authorization: Basic REDACTED-TEST-FIXTURE`,
		`REDACTED-TEST-FIXTURE`,
		`REDACTED-TEST-FIXTURE`,
		`REDACTED-TEST-FIXTURE`,
		`REDACTED-TEST-FIXTURE`,
	}
	for _, tc := range cases {
		res := r.Sanitize(tc)
		if !res.Blocked || len(res.RedactedRules) == 0 {
			t.Fatalf("expected DLP block_on_match for %q, got %+v", tc, res)
		}
	}
}
