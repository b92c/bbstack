package doctor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

func TestCheckProfileDirNotTracked_SymlinkedConfigAndCredentialStrip(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// Create a dotfiles git repo with a nested bbstack config dir, then symlink BBSTACK_HOME/config -> dotfiles/bbstack
	dotfilesRepo := filepath.Join(tmp, "dotfiles")
	realCfg := filepath.Join(dotfilesRepo, "bbstack")
	workDir := filepath.Join(realCfg, "profiles", "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "profile.yaml"), []byte("name: work\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dotfilesRepo
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "t@example.com")
	runGit("config", "user.name", "Test")
	runGit("remote", "add", "origin", "https://user:secret-token@github.com/acme/dotfiles.git")
	runGit("add", "bbstack/profiles/work/profile.yaml")
	runGit("commit", "-m", "track work")

	homeDir := filepath.Join(tmp, "home")
	_ = os.MkdirAll(homeDir, 0o700)
	symlinkCfg := filepath.Join(homeDir, "config")
	if err := os.Symlink(realCfg, symlinkCfg); err != nil {
		t.Fatal(err)
	}

	paths := config.Paths{ConfigDir: symlinkCfg}
	item := CheckProfileDirNotTracked(ctx, paths, "work")
	if item == nil {
		t.Fatal("expected non-nil HealthCheckItem")
	}
	if item.Status != "FAIL" {
		t.Fatalf("expected FAIL for tracked symlinked profile dir, got %+v", item)
	}
	if strings.Contains(item.Detail, "secret-token") {
		t.Fatalf("expected remote credentials stripped from detail, got %q", item.Detail)
	}
	if !strings.Contains(item.Detail, "github.com/acme/dotfiles") {
		t.Fatalf("expected normalized remote in detail, got %q", item.Detail)
	}

	// Untracked profile under the same symlinked repo reports OK
	okItem := CheckProfileDirNotTracked(ctx, paths, "personal")
	if okItem == nil || okItem.Status != "OK" {
		t.Fatalf("expected OK for untracked profile dir, got %+v", okItem)
	}
}

func TestDoctorChecks_DBDLPLatencyOverlapAndAgents(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureLayout(); err != nil {
		t.Fatal(err)
	}

	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal", "work"}}
	_ = config.SaveGlobal(paths, g)
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match.Paths = []string{filepath.Join(tmp, "repos") + "/**"}
	wCfg := config.DefaultProfileConfig("work")
	wCfg.Match.Paths = []string{filepath.Join(tmp, "work") + "/**"}
	_ = config.SaveProfile(paths, pCfg)
	_ = config.SaveProfile(paths, wCfg)

	// 1. CheckProfileDB: missing -> OK; valid DB -> OK; symlink -> FAIL
	missingDB := CheckProfileDB(ctx, paths, "personal")
	if missingDB.Status != "OK" || !strings.Contains(missingDB.Detail, "not created yet") {
		t.Fatalf("expected OK for missing DB, got %+v", missingDB)
	}

	res, err := profile.NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}
	pHandle, _ := res.Resolve("personal", repo.Identity{RepoID: "repo-p1", DisplayName: "p1", RootPath: filepath.Join(tmp, "repos", "p1")})
	pSt, err := storage.Open(pHandle)
	if err != nil {
		t.Fatal(err)
	}
	_ = pSt.UpsertRepo(ctx, repo.Identity{RepoID: "repo-p1", DisplayName: "p1", RootPath: filepath.Join(tmp, "repos", "p1")}, repo.StackFingerprint{})
	_ = pSt.Close()

	validDB := CheckProfileDB(ctx, paths, "personal")
	if validDB.Status != "OK" || !strings.Contains(validDB.Detail, "quick_check ok") {
		t.Fatalf("expected quick_check ok, got %+v", validDB)
	}

	wHandle, _ := res.Resolve("work", repo.Identity{RepoID: "repo-w1", DisplayName: "w1", RootPath: filepath.Join(tmp, "work", "w1")})
	wSt, err := storage.Open(wHandle)
	if err != nil {
		t.Fatal(err)
	}
	_ = wSt.UpsertRepo(ctx, repo.Identity{RepoID: "repo-w1", DisplayName: "w1", RootPath: filepath.Join(tmp, "work", "w1")}, repo.StackFingerprint{})

	// 2. CheckCrossProfileRepoOverlap: 0 overlap -> OK; shared repo_id -> FAIL
	noOverlap := CheckCrossProfileRepoOverlap(ctx, paths, []string{"personal", "work"})
	if noOverlap.Status != "OK" || !strings.Contains(noOverlap.Detail, "0 shared repo_id") {
		t.Fatalf("expected 0 overlap OK, got %+v", noOverlap)
	}

	_ = wSt.UpsertRepo(ctx, repo.Identity{RepoID: "repo-p1", DisplayName: "p1-leaked", RootPath: filepath.Join(tmp, "work", "p1")}, repo.StackFingerprint{})
	_ = wSt.Close()

	withOverlap := CheckCrossProfileRepoOverlap(ctx, paths, []string{"personal", "work"})
	if withOverlap.Status != "FAIL" || !strings.Contains(withOverlap.Detail, "repo-p1") {
		t.Fatalf("expected overlap FAIL citing repo-p1, got %+v", withOverlap)
	}

	// Symlink DB check
	symEvil := filepath.Join(tmp, "evil.db")
	_ = os.WriteFile(symEvil, []byte("not-sqlite"), 0o600)
	_ = os.Remove(paths.ProfileDBPath("work"))
	_ = os.Symlink(symEvil, paths.ProfileDBPath("work"))
	symDB := CheckProfileDB(ctx, paths, "work")
	if symDB.Status != "FAIL" || !strings.Contains(symDB.Detail, "symlink") {
		t.Fatalf("expected FAIL for symlink DB, got %+v", symDB)
	}

	// 3. CheckProfileDLPAudit
	emptyAudit := CheckProfileDLPAudit(paths, "personal")
	if emptyAudit.Status != "OK" || !strings.Contains(emptyAudit.Detail, "0 events") {
		t.Fatalf("expected 0 events OK, got %+v", emptyAudit)
	}
	auditContent := "{\"event\":\"dlp_redaction\"}\n{\"event\":\"dlp_redaction\"}\n{\"event\":\"egress_blocked\"}\n"
	_ = os.WriteFile(paths.ProfileAuditLogPath("personal"), []byte(auditContent), 0o600)
	popAudit := CheckProfileDLPAudit(paths, "personal")
	if popAudit.Status != "OK" || !strings.Contains(popAudit.Detail, "redactions=2, egress_blocked=1") {
		t.Fatalf("unexpected DLP audit summary: %+v", popAudit)
	}

	// 4. CheckProfileLatency: empty -> OK; fast -> OK; slow -> WARN
	emptyLat := CheckProfileLatency(paths, "personal")
	if emptyLat.Status != "OK" {
		t.Fatalf("expected OK for empty latency, got %+v", emptyLat)
	}
	latPath := filepath.Join(paths.StateDir, "latency-personal.jsonl")
	_ = os.WriteFile(latPath, []byte("{\"kind\":\"hook\",\"op\":\"session-start\",\"duration_ms\":12.5}\n{\"kind\":\"mcp\",\"op\":\"bbstack_get_context\",\"duration_ms\":22.0}\n"), 0o600)
	fastLat := CheckProfileLatency(paths, "personal")
	if fastLat.Status != "OK" || !strings.Contains(fastLat.Detail, "hook(") || !strings.Contains(fastLat.Detail, "mcp(") {
		t.Fatalf("expected OK fast latency summary, got %+v", fastLat)
	}
	_ = os.WriteFile(latPath, []byte("{\"kind\":\"hook\",\"op\":\"session-start\",\"duration_ms\":42.0}\n"), 0o600)
	slowLat := CheckProfileLatency(paths, "personal")
	if slowLat.Status != "WARN" {
		t.Fatalf("expected WARN for slow hook p95 >= 30ms, got %+v", slowLat)
	}

	// 5. CheckTier1AgentIntegrations in isolated HOME
	unconfigured := CheckTier1AgentIntegrations()
	if len(unconfigured) != 4 {
		t.Fatalf("expected 4 Tier-1 agent items, got %d", len(unconfigured))
	}
	for _, it := range unconfigured {
		if it.Status != "WARN" {
			t.Fatalf("expected WARN in clean HOME, got %+v", it)
		}
	}

	// Populate Claude + OpenCode configs and re-check
	_ = os.WriteFile(filepath.Join(fakeHome, ".claude.json"), []byte(`{"mcpServers":{"bbstack":{"command":"/bin/bbstack"}}}`), 0o600)
	_ = os.MkdirAll(filepath.Join(fakeHome, ".claude"), 0o700)
	_ = os.WriteFile(filepath.Join(fakeHome, ".claude", "settings.json"), []byte(`{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"bbstack hook claude session-start"}]}]}}`), 0o600)
	_ = os.MkdirAll(filepath.Join(fakeHome, ".config", "opencode", "plugin"), 0o700)
	_ = os.WriteFile(filepath.Join(fakeHome, ".config", "opencode", "opencode.json"), []byte(`{"mcp":{"bbstack":{"type":"local"}}}`), 0o600)
	_ = os.WriteFile(filepath.Join(fakeHome, ".config", "opencode", "plugin", "bbstack.js"), []byte("export default { id: 'bbstack' }\n"), 0o600)

	configured := CheckTier1AgentIntegrations()
	statusByPrefix := map[string]string{}
	for _, it := range configured {
		fields := strings.Fields(it.Detail)
		if len(fields) >= 2 {
			statusByPrefix[strings.TrimSuffix(fields[1], ":")] = it.Status
		}
	}
	if statusByPrefix["claude"] != "OK" || statusByPrefix["opencode"] != "OK" {
		t.Fatalf("expected claude and opencode OK, got %+v (%+v)", statusByPrefix, configured)
	}
	if statusByPrefix["gemini"] != "WARN" || statusByPrefix["antigravity"] != "WARN" {
		t.Fatalf("expected gemini and antigravity still WARN, got %+v", statusByPrefix)
	}
}
