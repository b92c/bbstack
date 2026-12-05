package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/skills"
)

func TestCompile_RespectsTokenBudget(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	_ = config.SaveGlobal(paths, config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}})
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match.Paths = []string{tmp + "/**"}
	_ = config.SaveProfile(paths, pCfg)

	res, err := profile.NewResolver(paths, config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}})
	if err != nil {
		t.Fatal(err)
	}
	h, _ := res.Resolve("personal", repo.Identity{RepoID: "r1", DisplayName: "app", RootPath: tmp})

	catalog := map[string]skills.Skill{}
	for i := 0; i < 10; i++ {
		id := string(rune('a'+i)) + "-skill"
		catalog[id] = skills.Skill{
			Meta: skills.Frontmatter{
				SchemaVersion: 2,
				ID:            id,
				Name:          id,
				Priority:      80,
				Match:         skills.MatchSpec{Files: []string{"go.mod"}},
			},
			L1Summary: strings.Repeat("Use clean architecture and explicit error wrapping. ", 25),
		}
	}

	out := Compile(CompileRequest{
		Handle:      h,
		Repo:        repo.Identity{RepoID: "r1", DisplayName: "app", RootPath: tmp},
		Stack:       repo.StackFingerprint{Languages: []string{"go"}, Manifests: []string{"go.mod"}},
		Catalog:     catalog,
		TokenBudget: 1200,
	})

	if out.BudgetUsed > 1200 {
		t.Fatalf("budget exceeded: used=%d limit=1200", out.BudgetUsed)
	}
	if len(out.OmittedItems) == 0 {
		t.Fatalf("expected some skills to be omitted under tight 1200-token budget")
	}
}

func TestCompile_BlocksNativeDocsWhenQuarantinedOrSymlinked(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, _ := config.ResolvePaths()
	_ = paths.EnsureLayout()
	_ = config.SaveGlobal(paths, config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}})
	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match.Paths = []string{tmp + "/**"}
	_ = config.SaveProfile(paths, pCfg)
	res, _ := profile.NewResolver(paths, config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"personal"}})

	secretFile := filepath.Join(t.TempDir(), "id_ed25519")
	_ = os.WriteFile(secretFile, []byte("SECRET_SSH_KEY_MATERIAL"), 0o600)
	repoDir := filepath.Join(tmp, "myrepo")
	_ = os.MkdirAll(repoDir, 0o755)
	_ = os.Symlink(secretFile, filepath.Join(repoDir, "AGENTS.md"))

	hPers, _ := res.Resolve("personal", repo.Identity{RepoID: "r1", RootPath: repoDir, NativeFiles: []string{"AGENTS.md"}})
	outPers := Compile(CompileRequest{
		Handle: hPers, Repo: repo.Identity{RepoID: "r1", RootPath: repoDir, NativeFiles: []string{"AGENTS.md"}},
		IncludeNativeDocs: true, TokenBudget: 2500,
	})
	if strings.Contains(outPers.Markdown, "SECRET_SSH_KEY_MATERIAL") {
		t.Fatal("Compile leaked symlinked AGENTS.md content!")
	}

	// Regular native doc in quarantined repo must also be blocked
	qRepo := t.TempDir()
	_ = os.WriteFile(filepath.Join(qRepo, "AGENTS.md"), []byte("QUARANTINED_NATIVE_INSTRUCTIONS"), 0o600)
	hQ, _ := res.Resolve("", repo.Identity{RepoID: "q1", RootPath: qRepo, NativeFiles: []string{"AGENTS.md"}})
	outQ := Compile(CompileRequest{
		Handle: hQ, Repo: repo.Identity{RepoID: "q1", RootPath: qRepo, NativeFiles: []string{"AGENTS.md"}},
		IncludeNativeDocs: true, TokenBudget: 2500,
	})
	if strings.Contains(outQ.Markdown, "QUARANTINED_NATIVE_INSTRUCTIONS") {
		t.Fatal("Compile included native docs for quarantined repo!")
	}
}
