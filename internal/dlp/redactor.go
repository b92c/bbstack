package dlp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/b92c/bbstack/internal/config"
)

type Rule struct {
	Name    string
	Pattern *regexp.Regexp
}

var builtinRules = []Rule{
	{Name: "AWS_ACCESS_KEY", Pattern: regexp.MustCompile(`\b(?:AKIA|ASIA|AROA|AIDA)[0-9A-Z]{16}\b`)},
	{Name: "AWS_SECRET_KEY", Pattern: regexp.MustCompile(`(?i)\baws[_-]?secret[_-]?access[_-]?key(?:\\?['"])?\s*[:=]\s*(?:\\?['"])?[A-Za-z0-9/+=]{40}(?:\\?['"])?`)},
	{Name: "GITHUB_TOKEN", Pattern: regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{30,}\b|github_pat_[A-Za-z0-9_]{22,}\b`)},
	{Name: "OPENAI_KEY", Pattern: regexp.MustCompile(`\bsk-(?:proj-|svcacct-)?[A-Za-z0-9_-]{20,}\b`)},
	{Name: "ANTHROPIC_KEY", Pattern: regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}\b`)},
	{Name: "GCP_API_KEY", Pattern: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}\b`)},
	{Name: "SLACK_TOKEN", Pattern: regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{16,}\b`)},
	{Name: "STRIPE_KEY", Pattern: regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[0-9A-Za-z]{20,}\b`)},
	{Name: "JWT_TOKEN", Pattern: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)},
	{Name: "PEM_PRIVATE_KEY", Pattern: regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)},
	{Name: "DB_CONN_PASSWORD", Pattern: regexp.MustCompile(`\b(?:postgres|postgresql|mysql|mongodb(?:\+srv)?|rediss?|amqps?|https?)://[^:\s/@]+:[^/@\s"']+@[^\s"']+`)},
	{Name: "BEARER_TOKEN", Pattern: regexp.MustCompile(`(?i)\b(?:Bearer\s+[A-Za-z0-9._~+/=-]{20,}|Basic\s+[A-Za-z0-9+/=]{8,})`)},
	{Name: "GENERIC_SECRET_ASSIGN", Pattern: regexp.MustCompile(`(?i)\b(?:password|passwd|secret|api[_-]?key|access[_-]?token|auth[_-]?token)(?:\\?['"])?\s*[:=]\s*(?:\\?['"])?([A-Za-z0-9._~+/=-]{12,})(?:\\?['"])?`)},
}

var (
	uuidRe     = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	bareHexRe  = regexp.MustCompile(`(?i)^[0-9a-f]{40,64}$`)
	funcCallRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*\([^)]*\)$`)
	assignRe   = regexp.MustCompile(`(?i)\b(?:token|secret|password|api_key|bearer|key)(?:\\?['"])?\s*[:=]\s*(?:\\?['"])?([^\s'"\\]{16,})(?:\\?['"])?`)
)

type RedactResult struct {
	Text          string
	RedactedRules []string
	Blocked       bool
}

// Redactor performs linear-time RE2 secret/PII redaction plus high-entropy assignment detection.
type Redactor struct {
	customRules []Rule
	mode        string // redact_and_log | block_on_match
	enabled     bool
	auditLog    string
	profileName string
}

func NewRedactor(profileName string, cfg config.DLPConfig, auditLogPath string) *Redactor {
	r := &Redactor{
		enabled:     cfg.Enabled || cfg.Mode != "",
		mode:        cfg.Mode,
		auditLog:    auditLogPath,
		profileName: profileName,
	}
	if !cfg.Enabled && cfg.Mode == "" {
		r.enabled = true // Default on
	}
	if r.mode == "" {
		r.mode = "redact_and_log"
	}
	for _, cp := range cfg.CustomPatterns {
		if re, err := regexp.Compile(cp.Regex); err == nil {
			r.customRules = append(r.customRules, Rule{Name: cp.Name, Pattern: re})
		}
	}
	return r
}

func (r *Redactor) Sanitize(input string) RedactResult {
	if !r.enabled || input == "" {
		return RedactResult{Text: input}
	}

	out := input
	var matched []string
	seen := make(map[string]bool)
	record := func(name string) {
		if !seen[name] {
			seen[name] = true
			matched = append(matched, name)
		}
	}

	applyRules := func(rules []Rule) {
		for _, rule := range rules {
			if rule.Name == "GENERIC_SECRET_ASSIGN" {
				out = rule.Pattern.ReplaceAllStringFunc(out, func(m string) string {
					sub := rule.Pattern.FindStringSubmatch(m)
					if len(sub) >= 2 && isBenignCodeReference(sub[1]) {
						return m
					}
					record(rule.Name)
					return "[REDACTED:" + rule.Name + "]"
				})
				continue
			}
			if rule.Pattern.MatchString(out) {
				record(rule.Name)
				out = rule.Pattern.ReplaceAllString(out, "[REDACTED:"+rule.Name+"]")
			}
		}
	}

	applyRules(r.customRules)
	applyRules(builtinRules)

	// Shannon entropy check ONLY on explicit secret-assignment contexts, never on bare UUIDs, git SHAs, or code references.
	out = assignRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := assignRe.FindStringSubmatch(m)
		if len(sub) < 2 {
			return m
		}
		val := sub[1]
		if strings.HasPrefix(val, "[REDACTED:") || uuidRe.MatchString(val) || bareHexRe.MatchString(val) || isBenignCodeReference(val) || funcCallRe.MatchString(val) {
			return m
		}
		if shannonEntropy(val) >= 3.8 {
			record("HIGH_ENTROPY_SECRET")
			return strings.Replace(m, val, "[REDACTED:HIGH_ENTROPY_SECRET]", 1)
		}
		return m
	})

	if len(matched) > 0 && r.auditLog != "" {
		r.writeAudit(matched, input)
	}

	return RedactResult{
		Text:          out,
		RedactedRules: matched,
		Blocked:       r.mode == "block_on_match" && len(matched) > 0,
	}
}

func (r *Redactor) writeAudit(rules []string, raw string) {
	if err := os.MkdirAll(filepath.Dir(r.auditLog), 0o700); err != nil {
		return
	}
	sum := sha256.Sum256([]byte(raw))
	entry := map[string]any{
		"ts":           time.Now().UTC().Format(time.RFC3339),
		"event":        "dlp_redaction",
		"profile":      r.profileName,
		"rules":        rules,
		"payload_hash": hex.EncodeToString(sum[:8]),
	}
	b, _ := json.Marshal(entry)
	f, err := os.OpenFile(r.auditLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.Write(append(b, '\n'))
}

func isBenignCodeReference(val string) bool {
	lower := strings.ToLower(val)
	for _, prefix := range []string{
		"[redacted:",
		"process.env.",
		"import.meta.env.",
		"os.getenv",
		"env:",
		"keychain:",
		"http://",
		"https://",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func shannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	freq := make(map[rune]float64)
	for _, ch := range s {
		freq[ch]++
	}
	n := float64(len(s))
	var ent float64
	for _, c := range freq {
		p := c / n
		ent -= p * math.Log2(p)
	}
	return ent
}
