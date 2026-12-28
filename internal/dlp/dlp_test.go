package dlp

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
)

func fixtureHex(label string, n int) string {
	sum := sha256.Sum256([]byte("bbstack-test-" + label))
	h := hex.EncodeToString(sum[:])
	for len(h) < n {
		h += h
	}
	return h[:n]
}

func fixtureB64(label string, n int) string {
	sum := sha256.Sum256([]byte("bbstack-test-" + label))
	b := base64.StdEncoding.EncodeToString(sum[:])
	for len(b) < n {
		b += b
	}
	return b[:n]
}

func TestRedactor_DetectsAll50SyntheticSecretsAndPreservesNormalCode(t *testing.T) {
	audit := filepath.Join(t.TempDir(), "audit.log")
	r := NewRedactor("work", config.DLPConfig{
		Enabled: true,
		Mode:    "redact_and_log",
		CustomPatterns: []config.CustomPattern{
			{Name: "ACME_INTERNAL", Regex: `acme_live_[a-zA-Z0-9]{24,}`},
		},
	}, audit)

	jwtFixture := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"fixture"}`)) + "." +
		strings.Repeat("s", 16)
	bearerJWTFixture := "Bearer " + base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + ".abcdef1234567890.sig"

	apiKeyFixture := fixtureHex("api-key", 24)
	passFixture := fixtureHex("pass", 16) + "!"
	pemFixture := "-----BEGIN " + "RSA PRIVATE KEY-----\n" + strings.Repeat("A", 64) + "\n-----END " + "RSA PRIVATE KEY-----"

	secrets := []string{
		"AKIA" + strings.ToUpper(fixtureHex("aws1", 16)),
		"ASIA" + strings.ToUpper(fixtureHex("aws2", 16)),
		"ghp_" + fixtureHex("ghp", 36),
		"github_pat_" + fixtureHex("ghpat", 36),
		"sk-proj-" + fixtureHex("openai", 32),
		"sk-ant-api03-" + fixtureHex("anthropic", 32),
		"AIza" + fixtureHex("gcp", 35),
		"xoxb-" + "123456789012-1234567890123-" + fixtureHex("slack", 16),
		"sk_live_" + fixtureHex("stripe", 24),
		jwtFixture,
		"postgres://" + "fixture-user" + ":" + passFixture + "@db.example.invalid:5432/payments",
		bearerJWTFixture,
		"password=" + passFixture,
		"api_key=\"" + apiKeyFixture + "\"",
		"acme_live_" + fixtureHex("acme", 24),
		pemFixture,
	}
	// Expand to 50+ cases via realistic contexts
	for i := 0; i < 40; i++ {
		secrets = append(secrets, fmt.Sprintf("Authorization: Bearer tok_%02d_%s", i, fixtureHex(fmt.Sprintf("tok-%d", i), 20)))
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

	apiKeyFixture := fixtureHex("api-key-json", 24)
	passFixture := fixtureHex("pass-json", 16) + "!"
	awsSecretFixture := fixtureB64("aws-secret-json", 40)
	basicFixture := base64.StdEncoding.EncodeToString([]byte("fixture-user:" + strings.Repeat("x", 8)))

	cases := []string{
		fmt.Sprintf(`{"api_key":%q}`, apiKeyFixture),
		fmt.Sprintf(`{"password": %q}`, passFixture),
		fmt.Sprintf(`{\"aws_secret_access_key\": %q}`, awsSecretFixture),
		"Authorization: Basic " + basicFixture,
		"https://" + "fixture-user" + ":" + passFixture + "@registry.example.invalid/repo",
		"mongodb+srv://" + "fixture-user" + ":" + strings.Repeat("x", 12) + "@cluster0.example.invalid/db",
		"rediss://" + "default" + ":" + strings.Repeat("x", 12) + "@cache.example.invalid:6379",
		"amqps://" + "svc" + ":" + strings.Repeat("x", 12) + "@mq.example.invalid:5671",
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

func TestRedactor_HardenedPatternsAndSymlinkAuditGuard(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(victim, []byte("clean"), 0o600); err != nil {
		t.Fatal(err)
	}
	auditLink := filepath.Join(dir, "audit.log")
	if err := os.Symlink(victim, auditLink); err != nil {
		t.Fatal(err)
	}

	r := NewRedactor("work", config.DLPConfig{Enabled: true, Mode: "redact_and_log"}, auditLink)

	cases := []struct {
		name string
		raw  string
	}{
		{"redis_no_user", "redis://:" + fixtureHex("redis", 16) + "@localhost:6379/0"},
		{"pgp_private_block", "-----BEGIN " + "PGP PRIVATE KEY BLOCK-----\n" + fixtureB64("pgp", 40) + "\n-----END " + "PGP PRIVATE KEY BLOCK-----"},
		{"truncated_pem", "-----BEGIN " + "RSA PRIVATE KEY-----\n" + fixtureB64("trunc", 40)},
		{"short_special_pw", `password="aB!1@cD#2$eF%3"`},
	}
	for _, tc := range cases {
		res := r.Sanitize(tc.raw)
		if len(res.RedactedRules) == 0 || strings.Contains(res.Text, tc.raw) {
			t.Fatalf("%s was not redacted: rules=%v text=%q", tc.name, res.RedactedRules, res.Text)
		}
	}

	// Verify symlinked audit.log was NOT appended to
	gotVictim, _ := os.ReadFile(victim)
	if string(gotVictim) != "clean" {
		t.Fatalf("redactor wrote through symlinked audit.log: %q", gotVictim)
	}
}
