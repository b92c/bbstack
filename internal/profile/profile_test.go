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

	// 1. Matched by git remote
	h, err := res.Resolve("", repo.Identity{
		RepoID:          "1111",
		CanonicalRemote: "github.com/acme-corp/billing",
		RootPath:        "/some/random/dir",
	})
	if err != nil {
		t.Fatal(err)
	}
	if h.IsQuarantined() || h.Name() != "work" {
		t.Fatalf("expected work profile, got %q (quarantined=%v)", h.Name(), h.IsQuarantined())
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
