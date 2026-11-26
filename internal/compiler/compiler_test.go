package compiler

import (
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
