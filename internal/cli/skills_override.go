package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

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
	var repoPath string
	edit := &cobra.Command{
		Use:   "edit",
		Short: "Open the external override markdown file for a repository in $EDITOR",
		RunE: func(cmd *cobra.Command, args []string) error {
			if repoPath == "" || repoPath == "." {
				wd, err := os.Getwd()
				if err != nil {
					return err
				}
				repoPath = wd
			}
			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			global, err := config.LoadGlobal(paths)
			if err != nil {
				return err
			}
			res, err := profile.NewResolver(paths, global)
			if err != nil {
				return err
			}
			id, err := repo.ResolveIdentity(cmd.Context(), repoPath)
			if err != nil {
				return err
			}
			h, err := res.Resolve("", id)
			if err != nil {
				return err
			}
			ovFile, err := h.OverrideFileForRepo(id)
			if err != nil {
				return err
			}
			if !filepath.IsAbs(ovFile) {
				return fmt.Errorf("override path %q must be absolute", ovFile)
			}
			if err := os.MkdirAll(filepath.Dir(ovFile), 0o700); err != nil {
				return err
			}
			if info, err := os.Lstat(ovFile); err == nil {
				if info.Mode()&os.ModeSymlink != 0 {
					return fmt.Errorf("override path %q must not be a symlink", ovFile)
				}
			} else if os.IsNotExist(err) {
				f, cErr := os.OpenFile(ovFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
				if cErr != nil && !os.IsExist(cErr) {
					return cErr
				}
				if cErr == nil {
					header := fmt.Sprintf("# Override: %s (%s)\n\n- Add repo-specific rules here without dirtying git status.\n", id.DisplayName, id.RepoID)
					_, wErr := f.WriteString(header)
					clErr := f.Close()
					if wErr != nil {
						return wErr
					}
					if clErr != nil {
						return clErr
					}
				}
			} else {
				return err
			}
			editor := os.Getenv("EDITOR")
			if editor == "" {
				fmt.Println(ovFile)
				return nil
			}
			if !filepath.IsAbs(editor) && strings.ContainsAny(editor, `/\`) {
				return fmt.Errorf("refusing relative EDITOR path %q containing path separator", editor)
			}
			c := exec.CommandContext(cmd.Context(), editor, "--", ovFile)
			c.Stdin = os.Stdin
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			return c.Run()
		},
	}
	edit.Flags().StringVar(&repoPath, "repo", ".", "Repository path")
	cmd.AddCommand(edit)
	return cmd
}
