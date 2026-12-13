package cli

import (
	"fmt"
	"os"
	"slices"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/spf13/cobra"
)

func newSkillsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skills",
		Short: "Manage and validate bbstack skills",
	}

	list := &cobra.Command{
		Use:   "list",
		Short: "List all loaded global skills",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			cat, errs := skills.LoadLayered(paths.SkillsDir(), nil, "")
			for _, e := range errs {
				fmt.Fprintf(os.Stderr, "warn: %v\n", e)
			}
			ids := make([]string, 0, len(cat))
			for id := range cat {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			for _, id := range ids {
				sk := cat[id]
				fmt.Printf("%-24s priority=%-3d locked=%-5v roles=%v\n", id, sk.Meta.Priority, sk.Meta.Locked, sk.Meta.Roles)
			}
			return nil
		},
	}

	lint := &cobra.Command{
		Use:   "lint",
		Short: "Validate SKILL.md schemas, dependency DAG, and token budgets",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			cat, errs := skills.LoadLayered(paths.SkillsDir(), nil, "")
			if len(errs) > 0 {
				for _, e := range errs {
					fmt.Fprintf(os.Stderr, "error: %v\n", e)
				}
				return fmt.Errorf("%d skill(s) failed validation", len(errs))
			}
			warnings := skills.ValidateCatalog(cat)
			for _, w := range warnings {
				fmt.Printf("warn: %s\n", w)
			}
			fmt.Printf("Validated %d skill(s) with %d warning(s).\n", len(cat), len(warnings))
			return nil
		},
	}

	cmd.AddCommand(list, lint)
	return cmd
}

func newOverrideCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "override",
		Short: "Manage external repository overrides",
	}
	var repoPath, explicitProfile string
	edit := &cobra.Command{
		Use:   "edit",
		Short: "Open the external override markdown file for a repository in $EDITOR",
		RunE: func(cmd *cobra.Command, args []string) error {
			var h *profile.Handle
			var id repo.Identity
			var err error
			if explicitProfile != "" {
				h, id, err = resolveHandleForCLI(cmd.Context(), repoPath, explicitProfile)
			} else {
				h, id, err = resolveAutoHandleForCLI(cmd.Context(), repoPath)
			}
			if err != nil {
				return err
			}

			ovFile, err := h.OverrideFileForRepo(id)
			if err != nil {
				return err
			}
			editor := os.Getenv("EDITOR")
			if editor == "" {
				if _, err := profile.PrepareOverrideFile(h, id); err != nil {
					return err
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), ovFile)
				return nil
			}
			c, err := profile.BuildEditorCommand(cmd.Context(), editor, ovFile)
			if err != nil {
				return err
			}
			if _, err := profile.PrepareOverrideFile(h, id); err != nil {
				return err
			}
			c.Stdin = os.Stdin
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			return c.Run()
		},
	}
	edit.Flags().StringVar(&repoPath, "repo", ".", "Repository path")
	edit.Flags().StringVar(&explicitProfile, "profile", "", "Explicit profile override")
	cmd.AddCommand(edit)
	return cmd
}
