package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/repo"
)

func setupTestResolver(t *testing.T, workPaths, personalPaths []string) *Resolver {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	_ = paths.EnsureLayout()

	g := config.GlobalConfig{
		Version:         1,
		UnmatchedPolicy: "quarantine",
		Profiles:        []string{"work", "personal"},
	}
	_ = config.SaveGlobal(paths, g)

	wCfg := config.DefaultProfileConfig("work")
	wCfg.Match = config.MatchConfig{
		GitRemotes: []string{"github.com/acme-corp/*"},
		Paths:      workPaths,
	}
	_ = config.SaveProfile(paths, wCfg)

	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match = config.MatchConfig{
		GitRemotes: []string{"github.com/b92c/*"},
		Paths:      personalPaths,
	}
	_ = config.SaveProfile(paths, pCfg)

	res, err := NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestResolver_RemoteAndQuarantineAndAmbiguity(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "acme")
	_ = os.MkdirAll(workDir, 0o755)
	res := setupTestResolver(t, []string{workDir + "/**"}, nil)

	// 1. Matched by git remote + path (strict profile requires path match)
	h, err := res.Resolve("", repo.Identity{
		RepoID:          "1111",
		CanonicalRemote: "github.com/acme-corp/billing",
		RootPath:        filepath.Join(workDir, "billing"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if h.IsQuarantined() || h.Name() != "work" {
		t.Fatalf("expected work profile, got %q (quarantined=%v)", h.Name(), h.IsQuarantined())
	}

	// 1b. Spoofed git remote outside strict profile paths must be quarantined
	spoofed, err := res.Resolve("", repo.Identity{
		RepoID:          "1111",
		CanonicalRemote: "github.com/acme-corp/billing",
		RootPath:        "/tmp/evil-spoofed-repo",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !spoofed.IsQuarantined() {
		t.Fatalf("expected spoofed remote outside work paths to be quarantined, got %q", spoofed.Name())
	}

	// 2. Unknown repo falls into quarantine
	q, err := res.Resolve("", repo.Identity{
		RepoID:          "2222",
		CanonicalRemote: "github.com/stranger/evil-repo",
		RootPath:        "/tmp/evil",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !q.IsQuarantined() || q.DBPath() != "" {
		t.Fatalf("expected quarantined handle with empty DBPath, got %+v", q)
	}

	// 3. Override path safety
	ov, err := h.OverrideFileForRepo(repo.Identity{
		RepoID:          "abc123",
		CanonicalRemote: "../../etc/passwd",
		DisplayName:     "../../etc/passwd",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ov, h.OverridesDir()) {
		t.Fatalf("override path escaped dir: %s", ov)
	}
}
