package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/b92c/bbstack/internal/compiler"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/embeddings"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/retrieval"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/spf13/cobra"
)

func newExplainCmd() *cobra.Command {
	var repoPath, taskHint, explicitProfile string
	var budget int
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "explain",
		Short: "Show exact profile resolution, stack detection, token budget breakdown, and included/omitted items",
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := compileForCLI(cmd, repoPath, taskHint, explicitProfile, budget, false)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				b, _ := json.MarshalIndent(res, "", "  ")
				_, _ = fmt.Fprintln(out, string(b))
				return nil
			}
			clean := dlp.SanitizeTerminalLine
			langs := make([]string, len(res.Stack.Languages))
			for i, l := range res.Stack.Languages {
				langs[i] = clean(l)
			}
			_, _ = fmt.Fprintf(out, "Profile:     %s (quarantined=%v)\n", clean(res.Profile), res.Quarantined)
			_, _ = fmt.Fprintf(out, "Repo:        %s (%s)\n", clean(res.RepoName), clean(res.RepoID))
			_, _ = fmt.Fprintf(out, "Stack:       %v\n", langs)
			_, _ = fmt.Fprintf(out, "TokenBudget: %d / %d used\n", res.BudgetUsed, res.BudgetLimit)
			_, _ = fmt.Fprintln(out, "\nIncluded:")
			for _, it := range res.IncludedItems {
				_, _ = fmt.Fprintf(out, "  - [%-8s] %-24s %4d tok (%s)\n", clean(it.Layer), clean(it.ID), it.Tokens, clean(it.Reason))
			}
			if len(res.OmittedItems) > 0 {
				_, _ = fmt.Fprintln(out, "\nOmitted:")
				for _, it := range res.OmittedItems {
					_, _ = fmt.Fprintf(out, "  - [%-8s] %-24s %4d tok (%s)\n", clean(it.Layer), clean(it.ID), it.Tokens, clean(it.Reason))
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&repoPath, "repo", ".", "Repository path")
	cmd.Flags().StringVar(&taskHint, "task", "", "Task description for skill/memory routing")
	cmd.Flags().StringVar(&explicitProfile, "profile", "", "Explicit profile override")
	cmd.Flags().IntVar(&budget, "budget", 0, "Token budget override")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	return cmd
}

func newExportPromptCmd() *cobra.Command {
	var repoPath, taskHint, explicitProfile string
	var budget int

	cmd := &cobra.Command{
		Use:   "export-prompt",
		Short: "Export consolidated context markdown to stdout (universal fallback without MCP)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if budget <= 0 {
				budget = 4000
			}
			res, err := compileForCLI(cmd, repoPath, taskHint, explicitProfile, budget, true)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), res.Markdown)
			return nil
		},
	}
	cmd.Flags().StringVar(&repoPath, "repo", ".", "Repository path")
	cmd.Flags().StringVar(&taskHint, "task", "", "Task description")
	cmd.Flags().StringVar(&explicitProfile, "profile", "", "Explicit profile override")
	cmd.Flags().IntVar(&budget, "budget", 4000, "Token budget")
	return cmd
}

func compileForCLI(cmd *cobra.Command, repoPath, taskHint, explicitProfile string, budget int, includeNative bool) (compiler.CompileResult, error) {
	h, id, err := resolveHandleForCLI(cmd.Context(), repoPath, explicitProfile)
	if err != nil {
		return compiler.CompileResult{}, err
	}
	paths := h.Paths()
	if repoPath == "" || repoPath == "." {
		repoPath = id.RootPath
	}
	fp := repo.DetectStack(cmd.Context(), id, repoPath, paths.IndexCacheDir(), h.IsQuarantined())

	var globalCfg *config.GlobalConfig
	if g, err := config.LoadGlobal(paths); err == nil {
		globalCfg = &g
	}
	var profileCfg *config.ProfileConfig
	if !h.IsQuarantined() {
		pc := h.Config()
		profileCfg = &pc
	}
	cat, _, loadErrs := skills.LoadForRuntime(paths, globalCfg, profileCfg)
	for _, le := range loadErrs {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warn: %s\n", dlp.SanitizeTerminalLine(le.Error()))
	}

	var mems []compiler.MemorySnippet
	if !h.IsQuarantined() && h.DBPath() != "" {
		linfo, statErr := os.Lstat(h.DBPath())
		if statErr != nil {
			if !os.IsNotExist(statErr) {
				return compiler.CompileResult{}, statErr
			}
		} else {
			if linfo.Mode()&os.ModeSymlink != 0 {
				return compiler.CompileResult{}, fmt.Errorf("database path %q must not be a symlink", h.DBPath())
			}
			var emb embeddings.Embedder
			if h.Config().Context.Embeddings == "disabled" {
				emb = embeddings.NoopEmbedder{}
			} else {
				emb = embeddings.NewLazyLocalEmbedder(h.Config().Context.EmbeddingModel, paths.ModelsCacheDir())
			}
			eng := retrieval.NewEngine(emb)
			defer eng.Close()
			mems, err = eng.TopMemoriesForContext(cmd.Context(), h, id, taskHint, 8)
			if err != nil {
				return compiler.CompileResult{}, err
			}
		}
	}

	return compiler.Compile(compiler.CompileRequest{
		Handle:            h,
		Repo:              id,
		Stack:             fp,
		Catalog:           cat,
		Memories:          mems,
		TaskHint:          taskHint,
		TokenBudget:       budget,
		IncludeNativeDocs: includeNative,
	}), nil
}
