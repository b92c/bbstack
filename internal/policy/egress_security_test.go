package policy

import (
	"context"
	"net"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

func TestIsBlockedExternalIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.0.5",
		"192.168.1.10",
		"169.254.169.254",
		"100.64.0.1",
		"0.0.0.0",
		"::1",
		"fe80::1",
		"fc00::1",
	}
	for _, s := range blocked {
		if !isBlockedExternalIP(net.ParseIP(s)) {
			t.Fatalf("expected IP %s to be blocked for external providers", s)
		}
	}
	allowed := []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"}
	for _, s := range allowed {
		if isBlockedExternalIP(net.ParseIP(s)) {
			t.Fatalf("expected public IP %s to be allowed for external providers", s)
		}
	}
}

func TestEgressGuard_BudgetCapFailsClosedOnDBError(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	_ = paths.EnsureLayout()
	gCfg := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}}
	_ = config.SaveGlobal(paths, gCfg)
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Dream.DailyCostCapUSD = 1.0
	pCfg.Dream.MonthlyCostCapUSD = 5.0
	_ = config.SaveProfile(paths, pCfg)

	res, err := profile.NewResolver(paths, gCfg)
	if err != nil {
		t.Fatal(err)
	}
	h, err := res.Resolve("personal", repo.Identity{RepoID: "r1", DisplayName: "app", RootPath: tmp})
	if err != nil {
		t.Fatal(err)
	}
	st, err := storage.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	// Close store so budget query fails deterministically -> must fail closed!
	_ = st.Close()
	guard := NewEgressGuard(h, st)
	if err := guard.checkBudgetCaps(context.Background(), pCfg.Dream); err == nil {
		t.Fatal("expected checkBudgetCaps to fail closed when DB query fails")
	}
}
