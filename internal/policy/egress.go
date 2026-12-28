package policy

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/storage"
)

var safeModelNameRe = regexp.MustCompile(`^[a-zA-Z0-9._:-]+$`)

// EgressGuard enforces profile-level LLM allowlists, quarantine blocks, and cost caps before any network call.
type EgressGuard struct {
	handle *profile.Handle
	store  *storage.Store
}

func NewEgressGuard(h *profile.Handle, st *storage.Store) *EgressGuard {
	return &EgressGuard{handle: h, store: st}
}

// AuthorizeProvider validates that the requested providerRef is permitted by profile policy and within cost caps.
func (g *EgressGuard) AuthorizeProvider(ctx context.Context, providerRef string) (config.ProviderConfig, error) {
	if g.handle == nil || g.handle.IsQuarantined() {
		g.audit("egress_blocked", map[string]any{"reason": "quarantined"})
		return config.ProviderConfig{}, fmt.Errorf("egress blocked: profile is quarantined")
	}

	cfg := g.handle.Config()
	if providerRef == "" {
		providerRef = cfg.Dream.ProviderRef
	}
	if providerRef == "" {
		g.audit("egress_blocked", map[string]any{"reason": "no_provider_ref"})
		return config.ProviderConfig{}, fmt.Errorf("egress blocked: no dream.provider_ref configured for profile %q", g.handle.Name())
	}

	var matched *config.ProviderConfig
	for i := range cfg.Egress.AllowedProviders {
		if cfg.Egress.AllowedProviders[i].ID == providerRef {
			matched = &cfg.Egress.AllowedProviders[i]
			break
		}
	}
	if matched == nil {
		g.audit("egress_blocked", map[string]any{"provider": providerRef, "reason": "not_in_allowlist"})
		return config.ProviderConfig{}, fmt.Errorf("egress blocked: provider %q is not in allowed_providers for profile %q", providerRef, g.handle.Name())
	}

	isLocal := isLocalProvider(*matched)
	if !isLocal && !cfg.Egress.AllowExternalLLMs {
		g.audit("egress_blocked", map[string]any{"provider": providerRef, "reason": "external_llms_disabled"})
		return config.ProviderConfig{}, fmt.Errorf("egress blocked: external LLMs disabled for profile %q", g.handle.Name())
	}
	if err := ValidateProviderConfig(*matched); err != nil {
		g.audit("egress_blocked", map[string]any{"provider": providerRef, "reason": err.Error()})
		return config.ProviderConfig{}, fmt.Errorf("egress blocked: %w", err)
	}

	// Enforce daily & monthly cost caps from dream_runs
	if g.store != nil {
		if err := g.checkBudgetCaps(ctx, cfg.Dream); err != nil {
			g.audit("egress_blocked", map[string]any{"provider": providerRef, "reason": err.Error()})
			return config.ProviderConfig{}, err
		}
	}

	return *matched, nil
}

func (g *EgressGuard) checkBudgetCaps(ctx context.Context, dreamCfg config.DreamConfig) error {
	now := time.Now().UTC()
	dayAgo := now.Add(-24 * time.Hour).Format(time.RFC3339)
	monthAgo := now.AddDate(0, -1, 0).Format(time.RFC3339)

	if dreamCfg.DailyCostCapUSD > 0 {
		var daily float64
		if err := g.store.Reader().QueryRowContext(ctx, `SELECT COALESCE(SUM(estimated_cost_usd), 0) FROM dream_runs WHERE started_at >= ?`, dayAgo).Scan(&daily); err != nil {
			return fmt.Errorf("check daily cost cap: %w", err)
		}
		if daily >= dreamCfg.DailyCostCapUSD {
			return fmt.Errorf("daily cost cap reached ($%.4f >= $%.4f)", daily, dreamCfg.DailyCostCapUSD)
		}
	}
	if dreamCfg.MonthlyCostCapUSD > 0 {
		var monthly float64
		if err := g.store.Reader().QueryRowContext(ctx, `SELECT COALESCE(SUM(estimated_cost_usd), 0) FROM dream_runs WHERE started_at >= ?`, monthAgo).Scan(&monthly); err != nil {
			return fmt.Errorf("check monthly cost cap: %w", err)
		}
		if monthly >= dreamCfg.MonthlyCostCapUSD {
			return fmt.Errorf("monthly cost cap reached ($%.4f >= $%.4f)", monthly, dreamCfg.MonthlyCostCapUSD)
		}
	}
	return nil
}

// ValidateProviderConfig enforces safe model names and HTTPS/loopback URL rules.
func ValidateProviderConfig(p config.ProviderConfig) error {
	if !safeModelNameRe.MatchString(p.Model) || strings.Contains(p.Model, "..") {
		return fmt.Errorf("invalid provider model %q", p.Model)
	}
	if p.BaseURL == "" {
		return nil
	}
	u, err := url.Parse(p.BaseURL)
	if err != nil {
		return fmt.Errorf("invalid base_url: %w", err)
	}
	if u.User != nil {
		return fmt.Errorf("base_url must not contain userinfo")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("base_url must not contain query or fragment")
	}
	if isLoopbackURL(p.BaseURL) {
		if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
			return fmt.Errorf("local base_url must use http or https scheme")
		}
		return nil
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("external provider base_url must use https://")
	}
	return nil
}

func isBlockedExternalIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		// Block RFC 6598 CGNAT (100.64.0.0/10)
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
	}
	return false
}

// NewProviderHTTPClient returns an http.Client with redirects disabled and IP-pinned dialing.
// Local providers allow loopback IPs only; external providers reject private/loopback/link-local/metadata IPs.
func NewProviderHTTPClient(p config.ProviderConfig, timeout time.Duration) *http.Client {
	localOnly := isLocalProvider(p)
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no IPs resolved for provider host %q", host)
			}
			for _, ip := range ips {
				if localOnly {
					if !ip.IP.IsLoopback() {
						return nil, fmt.Errorf("local provider host %q resolved to non-loopback IP %s", host, ip.IP)
					}
				} else if isBlockedExternalIP(ip.IP) {
					return nil, fmt.Errorf("external provider host %q resolved to blocked non-public IP %s", host, ip.IP)
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func isLocalProvider(p config.ProviderConfig) bool {
	if p.Type == "ollama" && (p.BaseURL == "" || isLoopbackURL(p.BaseURL)) {
		return true
	}
	return p.BaseURL != "" && isLoopbackURL(p.BaseURL)
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	h := u.Hostname()
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// ResolveSecret resolves env:VAR_NAME or keychain:SERVICE without storing secrets in config files.
func ResolveSecret(ctx context.Context, ref string) (string, error) {
	return config.ResolveSecret(ctx, ref)
}

func (g *EgressGuard) audit(event string, extra map[string]any) {
	if g.handle == nil {
		return
	}
	logPath := g.handle.Paths().ProfileAuditLogPath(g.handle.Name())
	entry := map[string]any{
		"ts":      time.Now().UTC().Format(time.RFC3339),
		"event":   event,
		"profile": g.handle.Name(),
	}
	for k, v := range extra {
		entry[k] = v
	}
	b, _ := json.Marshal(entry)
	_ = dlp.AppendLineNoFollow(logPath, b)
}
