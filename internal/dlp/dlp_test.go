package dlp

import (
	"fmt"
	"os"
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
		"AKIAIOSFODNN7EXAMPLE",
		"ASIAIOSFODNN7EXAMPLE",
		"ghp_1234567890abcdefghijklmnopqrstuvwxyzABCD",
		"github_pat_11ABCDEFG0123456789_abcdefghijklmnop",
		"sk-proj-abcdefghijklmnopqrstuvwxyz1234567890",
		"sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456",
		"AIzaSyDaGmWKa4JsXZ-HjGw7ISLn_3namBGt1234",
		"xoxb-123456789012-1234567890123-abcdefghijklmnop",
		"sk_live_51H8abcdefGHIJKLMN1234567890",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
		"postgres://admin:SuperSecretPass99@db.prod.internal:5432/payments",
		"Bearer eyJhbGciOiJSUzI1NiJ9.abcdef1234567890.sig",
		"password=MySuperSecretPassword123!",
		"api_key=\"k9X2mP8qR4vW7zN1cB5tY3jL6\"",
		"acme_live_1234567890abcdefghijklmnop",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAtest\n-----END RSA PRIVATE KEY-----",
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
		`{"api_key":"k9X2mP8qR4vW7zN1cB5tY3jL6"}`,
		`{"password": "MySuperSecretPassword123!"}`,
		`{\"aws_secret_access_key\": \"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY\"}`,
		`Authorization: Basic dXNlcjpwYXNzMTIz`,
		`https://deploy:S3cr3tPass!@registry.internal/repo`,
		`mongodb+srv://admin:SuperPass99@cluster.mongodb.net/prod`,
		`rediss://default:RedisSecret12@cache.internal:6379`,
		`amqps://svc:AmqpSecret99@mq.internal:5671`,
	}
	for _, tc := range cases {
		res := r.Sanitize(tc)
		if !res.Blocked || len(res.RedactedRules) == 0 {
			t.Fatalf("expected DLP block_on_match for %q, got %+v", tc, res)
		}
	}
}

func TestSanitizeTerminalTextAndLine_StripsANSIBiDiAndNewlines(t *testing.T) {
	raw := "Title\x1b[2J\x1b]52;c;ZXZpbA==\x07\u202Eevil\u2066\r\nsecond\tline"
	text := SanitizeTerminalText(raw)
	if strings.ContainsAny(text, "\x1b\x07\r\u202E\u2066") {
		t.Fatalf("SanitizeTerminalText retained unsafe chars: %q", text)
	}
	if !strings.Contains(text, "\n") || !strings.Contains(text, "\t") {
		t.Fatalf("SanitizeTerminalText should preserve \\n and \\t, got %q", text)
	}

	line := SanitizeTerminalLine(raw)
	if strings.ContainsAny(line, "\x1b\x07\r\n\t\u202E\u2066") {
		t.Fatalf("SanitizeTerminalLine retained unsafe or multi-line chars: %q", line)
	}
	if line != "Titleevil second line" {
		t.Fatalf("unexpected SanitizeTerminalLine output: %q", line)
	}
}

func TestReadBoundedTailLines_DiscardsTornFirstLineAndRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "audit.log")
	content := "first-very-long-line-to-truncate\nsecond-complete-line\nthird-complete-line\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// maxBytes=45 lands inside "first-very-long-line-to-truncate", so torn prefix must be discarded
	lines, err := ReadBoundedTailLines(logPath, 10, 45)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || lines[0] != "second-complete-line" || lines[1] != "third-complete-line" {
		t.Fatalf("expected torn first line discarded, got %v", lines)
	}

	linkPath := filepath.Join(dir, "link.log")
	if err := os.Symlink(logPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBoundedTailLines(linkPath, 10, 1024); err == nil {
		t.Fatal("expected ReadBoundedTailLines to reject symlink")
	}
}
