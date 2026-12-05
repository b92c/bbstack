package capture

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

func TestHandleHook_PreTruncationDLPAndSessionUpsert(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()

	repoDir := filepath.Join(tmp, "work-repo")
	_ = os.MkdirAll(repoDir, 0o755)
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"work"}}
	_ = config.SaveGlobal(paths, g)
	wCfg := config.DefaultProfileConfig("work")
	wCfg.Match.Paths = []string{repoDir + "/**"}
	wCfg.DLP.Mode = "redact_and_log"
	_ = config.SaveProfile(paths, wCfg)

	// 1. session-start on a brand new repo must succeed (upserting repos before sessions FK)
	startPayload, _ := json.Marshal(map[string]any{
		"cwd":        repoDir,
		"session_id": "sess-hook-1",
	})
	if err := HandleHook(ctx, "claude", "session-start", startPayload); err != nil {
		t.Fatalf("session-start failed: %v", err)
	}

	// 2. post-tool with >240-byte payload ending in PEM private key footer must be redacted BEFORE truncation
	pem := "-----BEGIN RSA PRIVATE KEY-----\n" + strings.Repeat("AAAA", 80) + "\n-----END RSA PRIVATE KEY-----"
	toolPayload, _ := json.Marshal(map[string]any{
		"cwd":        repoDir,
		"session_id": "sess-hook-1",
		"tool_name":  "Bash",
		"tool_input": map[string]any{
			"cmd": strings.Repeat("x", 220) + " " + pem,
		},
	})
	if err := HandleHook(ctx, "claude", "post-tool", toolPayload); err != nil {
		t.Fatalf("post-tool failed: %v", err)
	}

	res, _ := profile.NewResolver(paths, g)
	id, _ := repo.ResolveIdentity(ctx, repoDir)
	h, _ := res.ResolveAuto(id)
	st, err := storage.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var storedSummary string
	if err := st.Reader().QueryRowContext(ctx, `SELECT summary FROM events WHERE session_id = 'sess-hook-1' LIMIT 1`).Scan(&storedSummary); err != nil {
		t.Fatalf("query event: %v", err)
	}
	if strings.Contains(storedSummary, "BEGIN RSA PRIVATE KEY") || strings.Contains(storedSummary, "AAAA") {
		t.Fatalf("PEM private key leaked past 240-byte truncation in post-tool: %q", storedSummary)
	}
}
