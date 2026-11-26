package policy

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

func TestEgressGuard_BlocksUnlistedAndEnforcesBudgetCap(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"work"}}
	_ = config.SaveGlobal(paths, g)

	wCfg := config.DefaultProfileConfig("work")
	wCfg.Egress = config.EgressConfig{
		AllowExternalLLMs: true,
		BlockUnlisted:     true,
		AllowedProviders: []config.ProviderConfig{
			{ID: "corp-vertex", Type: "vertex_ai", Model: "gemini-2.5-flash"},
		},
	}
	wCfg.Dream.DailyCostCapUSD = 0.50
	wCfg.Dream.ProviderRef = "corp-vertex"
	_ = config.SaveProfile(paths, wCfg)

	res, _ := profile.NewResolver(paths, g)
	h, _ := res.Resolve("work", repo.Identity{RepoID: "w1", RootPath: tmp})
	st, err := storage.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	guard := NewEgressGuard(h, st)

	// 1. Unlisted provider must be blocked
	if _, err := guard.AuthorizeProvider(ctx, "free-openrouter"); err == nil {
		t.Fatal("expected unlisted provider to be blocked")
	}

	// 2. Listed provider succeeds while under budget
	p, err := guard.AuthorizeProvider(ctx, "corp-vertex")
	if err != nil || p.ID != "corp-vertex" {
		t.Fatalf("expected corp-vertex allowed, got err=%v", err)
	}

	// 3. Exceed daily cost cap
	_ = st.WithWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO dream_runs(run_id, started_at, status, provider_used, model_used, estimated_cost_usd) VALUES('run1', ?, 'completed', 'corp-vertex', 'gemini-2.5-flash', 0.55)`,
			time.Now().UTC().Format(time.RFC3339))
		return err
	})
	if _, err := guard.AuthorizeProvider(ctx, "corp-vertex"); err == nil {
		t.Fatal("expected daily cost cap to block provider")
	}
}
