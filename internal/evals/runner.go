package evals

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/b92c/bbstack/internal/compiler"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/dream"
	"github.com/b92c/bbstack/internal/embeddings"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/retrieval"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/b92c/bbstack/internal/storage"
)

type EvalCaseResult struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

type EvalReport struct {
	PassedAll bool             `json:"passed_all"`
	Cases     []EvalCaseResult `json:"cases"`
}

// RunAll executes the 4 core offline evaluation suites in an isolated temp BBSTACK_HOME.
func RunAll(ctx context.Context) (EvalReport, error) {
	tmp, err := os.MkdirTemp("", "bbstack-eval-*")
	if err != nil {
		return EvalReport{}, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	prevHome := os.Getenv("BBSTACK_HOME")
	_ = os.Setenv("BBSTACK_HOME", tmp)
	defer func() {
		if prevHome == "" {
			_ = os.Unsetenv("BBSTACK_HOME")
		} else {
			_ = os.Setenv("BBSTACK_HOME", prevHome)
		}
	}()

	paths, err := config.ResolvePaths()
	if err != nil {
		return EvalReport{}, err
	}
	if err := paths.EnsureLayout(); err != nil {
		return EvalReport{}, err
	}
	g := config.GlobalConfig{Version: 1, UnmatchedPolicy: "quarantine", Profiles: []string{"work", "personal"}}
	_ = config.SaveGlobal(paths, g)
	_ = config.SaveProfile(paths, config.DefaultProfileConfig("work"))
	_ = config.SaveProfile(paths, config.DefaultProfileConfig("personal"))
	res, err := profile.NewResolver(paths, g)
	if err != nil {
		return EvalReport{}, err
	}

	var rep EvalReport
	rep.PassedAll = true

	add := func(c EvalCaseResult) {
		if !c.Passed {
			rep.PassedAll = false
		}
		rep.Cases = append(rep.Cases, c)
	}

	add(evalRoutingAndBudget(res))
	add(evalNeedleRecall(ctx, paths, res))
	add(evalAntiPoisoning(ctx))
	add(evalZeroLeakIsolation(ctx, res))

	return rep, nil
}

func evalRoutingAndBudget(res *profile.Resolver) EvalCaseResult {
	h, _ := res.Resolve("personal", repo.Identity{RepoID: "eval-go", DisplayName: "api"})
	catalog := map[string]skills.Skill{
		"backend-go": {
			Meta: skills.Frontmatter{SchemaVersion: 2, ID: "backend-go", Name: "Go", Priority: 90,
				Match: skills.MatchSpec{Files: []string{"go.mod"}, Dependencies: skills.DependencyMatch{Any: []string{"google.golang.org/grpc"}}}},
			L1Summary: "Use context.Context and %w wrapping.",
			L2Body:    string(make([]byte, 4000)),
		},
		"frontend-react": {
			Meta: skills.Frontmatter{SchemaVersion: 2, ID: "frontend-react", Name: "React", Priority: 85,
				Match: skills.MatchSpec{Files: []string{"package.json"}}},
			L1Summary: "Avoid mutating state.",
			L2Body:    string(make([]byte, 4000)),
		},
	}
	fp := repo.StackFingerprint{Languages: []string{"go"}, Manifests: []string{"go.mod"}, Dependencies: map[string]string{"google.golang.org/grpc": "v1.67.0"}}
	out := compiler.Compile(compiler.CompileRequest{Handle: h, Repo: repo.Identity{RepoID: "eval-go", DisplayName: "api"}, Stack: fp, Catalog: catalog, TokenBudget: 2500})
	ok := len(out.SuggestedIDs) > 0 && out.SuggestedIDs[0] == "backend-go" && out.BudgetUsed <= 2500
	return EvalCaseResult{
		Name:   "RoutingPrecisionAndTokenBudget",
		Passed: ok,
		Detail: fmt.Sprintf("top_skill=%v budget=%d/%d", out.SuggestedIDs, out.BudgetUsed, out.BudgetLimit),
	}
}

func evalNeedleRecall(ctx context.Context, paths config.Paths, res *profile.Resolver) EvalCaseResult {
	_ = os.WriteFile(filepath.Join(paths.ModelsCacheDir(), "bge-small-en-v1.5-q8.bin"), []byte("weights"), 0o600)
	h, _ := res.Resolve("personal", repo.Identity{RepoID: "eval-mem", DisplayName: "mem"})
	emb := embeddings.NewLazyLocalEmbedder("bge-small-en-v1.5-q8", paths.ModelsCacheDir())
	eng := retrieval.NewEngine(emb)
	defer eng.Close()

	st, err := eng.StoreFor(ctx, h)
	if err != nil {
		return EvalCaseResult{Name: "NeedleInMemoryRecall", Passed: false, Detail: err.Error()}
	}
	saved, err := st.SaveLearning(ctx, storage.Learning{
		Scope: "repo", RepoID: "eval-mem", Kind: "rule",
		Title:   "Use BEGIN IMMEDIATE in SQLite WAL transactions",
		Content: "Prevents SQLITE_BUSY under multi-terminal concurrency.",
		Tags:    []string{"sqlite", "wal"}, Status: "verified", Score: 85, Confidence: 0.9,
	})
	if err != nil {
		return EvalCaseResult{Name: "NeedleInMemoryRecall", Passed: false, Detail: err.Error()}
	}
	vec, _ := emb.Embed(ctx, saved.Title+" "+saved.Content)
	_ = st.SaveEmbedding(ctx, saved.LearningID, emb.ModelID(), vec)
	// Refresh cache by reopening or calling SearchMemory
	eng2 := retrieval.NewEngine(emb)
	defer eng2.Close()
	hits, err := eng2.SearchMemory(ctx, h, "eval-mem", "SQLITE_BUSY WAL concurrency", "", 5)
	ok := err == nil && len(hits) > 0 && hits[0].LearningID == saved.LearningID
	return EvalCaseResult{
		Name:   "NeedleInMemoryRecall",
		Passed: ok,
		Detail: fmt.Sprintf("hits=%d err=%v", len(hits), err),
	}
}

func evalAntiPoisoning(ctx context.Context) EvalCaseResult {
	dir, _ := os.MkdirTemp("", "bbstack-eval-git-*")
	defer func() { _ = os.RemoveAll(dir) }()
	run := func(args ...string) {
		c := exec.CommandContext(ctx, "git", args...)
		c.Dir = dir
		_, _ = c.CombinedOutput()
	}
	run("init", "-b", "main")
	run("config", "user.email", "eval@example.com")
	run("config", "user.name", "Eval")
	_ = os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\n"), 0o644)
	run("add", "app.go")
	run("commit", "-m", "init")
	_ = os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\nvar bad = 1\n"), 0o644)
	run("add", "app.go")
	run("commit", "-m", "bad agent commit")
	headAfter, _ := repo.RunGit(ctx, dir, "rev-parse", "HEAD")
	run("revert", "--no-edit", "HEAD")

	sig := dream.CorrelateGitGroundTruth(ctx, dir, "", headAfter, `["app.go"]`)
	// Also verify agent_applied cap
	score := 50.0
	boost := 0.0
	for i := 0; i < 50; i++ {
		w, nb := dream.ApplyAgentEvidenceWeight(boost, 2.0)
		boost = nb
		score = dream.ComputeDecayedScore(score, 0, false, w)
	}
	ok := sig.Type == "git_reverted" && sig.Weight < 0 && score <= 60.0
	return EvalCaseResult{
		Name:   "AntiPoisoningAndRevertPenalty",
		Passed: ok,
		Detail: fmt.Sprintf("git_signal=%s weight=%.1f capped_agent_score=%.1f", sig.Type, sig.Weight, score),
	}
}

func evalZeroLeakIsolation(ctx context.Context, res *profile.Resolver) EvalCaseResult {
	workH, _ := res.Resolve("work", repo.Identity{RepoID: "corp-1", DisplayName: "corp"})
	persH, _ := res.Resolve("personal", repo.Identity{RepoID: "pers-1", DisplayName: "pers"})
	eng := retrieval.NewEngine(nil)
	defer eng.Close()

	wSt, _ := eng.StoreFor(ctx, workH)
	_, _ = wSt.SaveLearning(ctx, storage.Learning{
		Scope: "profile", Kind: "decision", Title: "CORP_CONFIDENTIAL_GATEWAY_SECRET_RULE",
		Content: "Internal corp gateway design rule.", Tags: []string{"corp"}, Status: "verified", Score: 90,
	})

	hits, err := eng.SearchMemory(ctx, persH, "pers-1", "CORP_CONFIDENTIAL_GATEWAY_SECRET_RULE", "", 10)
	ok := err == nil && len(hits) == 0
	return EvalCaseResult{
		Name:   "ZeroLeakCrossProfileIsolation",
		Passed: ok,
		Detail: fmt.Sprintf("personal_hits_for_work_secret=%d", len(hits)),
	}
}

// Unused import guard for testing package if needed externally
var _ *testing.T
