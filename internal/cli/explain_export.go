package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/b92c/bbstack/internal/compiler"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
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
			if asJSON {
				b, _ := json.MarshalIndent(res, "", "  ")
				fmt.Println(string(b))
				return nil
			}
			fmt.Printf("Profile:     %s (quarantined=%v)\n", res.Profile, res.Quarantined)
			fmt.Printf("Repo:        %s (%s)\n", res.RepoName, res.RepoID)
			fmt.Printf("Stack:       %v\n", res.Stack.Languages)
			fmt.Printf("TokenBudget: %d / %d used\n", res.BudgetUsed, res.BudgetLimit)
			fmt.Println("\nIncluded:")
			for _, it := range res.IncludedItems {
				fmt.Printf("  - [%-8s] %-24s %4d tok (%s)\n", it.Layer, it.ID, it.Tokens, it.Reason)
			}
			if len(res.OmittedItems) > 0 {
				fmt.Println("\nOmitted:")
				for _, it := range res.OmittedItems {
					fmt.Printf("  - [%-8s] %-24s %4d tok (%s)\n", it.Layer, it.ID, it.Tokens, it.Reason)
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
			fmt.Println(res.Markdown)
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
	if repoPath == "" || repoPath == "." {
		wd, err := os.Getwd()
		if err != nil {
			return compiler.CompileResult{}, err
		}
		repoPath = wd
	}
	paths, err := config.ResolvePaths()
	if err != nil {
		return compiler.CompileResult{}, err
	}
	global, err := config.LoadGlobal(paths)
	if err != nil {
		return compiler.CompileResult{}, err
	}
	resolver, err := profile.NewResolver(paths, global)
	if err != nil {
		return compiler.CompileResult{}, err
	}
	id, err := repo.ResolveIdentity(cmd.Context(), repoPath)
	if err != nil {
		return compiler.CompileResult{}, err
	}
	h, err := resolver.Resolve(explicitProfile, id)
	if err != nil {
		return compiler.CompileResult{}, err
	}
	fp := repo.DetectStack(cmd.Context(), id, repoPath, paths.IndexCacheDir(), h.IsQuarantined())

	profileSkillsDir := ""
	if !h.IsQuarantined() {
		profileSkillsDir = paths.ProfileSkillsDir(h.Name())
	}
	var packDirs []string
	if entries, err := os.ReadDir(paths.PacksDir()); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				packDirs = append(packDirs, filepath.Join(paths.PacksDir(), e.Name(), "skills"))
			}
		}
	}
	cat, _ := skills.LoadLayered(paths.SkillsDir(), packDirs, profileSkillsDir)

	return compiler.Compile(compiler.CompileRequest{
		Handle:            h,
		Repo:              id,
		Stack:             fp,
		Catalog:           cat,
		TaskHint:          taskHint,
		TokenBudget:       budget,
		IncludeNativeDocs: includeNative,
	}), nil
}
