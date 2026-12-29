package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/b92c/bbstack/internal/tui"
	"github.com/spf13/cobra"
)

func loadSkillContext(profileName string) (config.Paths, config.GlobalConfig, *config.ProfileConfig, error) {
	paths, err := config.ResolvePaths()
	if err != nil {
		return config.Paths{}, config.GlobalConfig{}, nil, err
	}
	global, err := config.LoadGlobal(paths)
	if err != nil {
		global = config.GlobalConfig{
			Version:         1,
			UnmatchedPolicy: "quarantine",
			Profiles:        []string{"personal", "work"},
		}
	}
	var pCfg *config.ProfileConfig
	if profileName != "" {
		pc, err := config.LoadProfile(paths, profileName)
		if err != nil {
			return config.Paths{}, config.GlobalConfig{}, nil, err
		}
		pCfg = &pc
	}
	return paths, global, pCfg, nil
}

func newSkillsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skills",
		Short: "Manage and validate bbstack skills and built-in presets",
	}

	var listProfile string
	list := &cobra.Command{
		Use:   "list",
		Short: "List all active skills (built-in presets and local overrides)",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, global, pCfg, err := loadSkillContext(listProfile)
			if err != nil {
				return err
			}
			cat, _, errs := skills.LoadForRuntime(paths, &global, pCfg)
			for _, e := range errs {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warn: %v\n", e)
			}
			ids := make([]string, 0, len(cat))
			for id := range cat {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			for _, id := range ids {
				sk := cat[id]
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%-26s priority=%-3d locked=%-5v source=%-7s roles=%v\n",
					id, sk.Meta.Priority, sk.Meta.Locked, sk.Layer, sk.Meta.Roles)
			}
			return nil
		},
	}
	list.Flags().StringVar(&listProfile, "profile", "", "Optional profile name")

	var catalogProfile string
	var catalogJSON bool
	catalogCmd := &cobra.Command{
		Use:   "catalog",
		Short: "List all built-in and local skills with activation status",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, global, pCfg, err := loadSkillContext(catalogProfile)
			if err != nil {
				return err
			}
			_, entries, errs := skills.LoadForRuntime(paths, &global, pCfg)
			for _, e := range errs {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warn: %v\n", e)
			}
			if catalogJSON {
				b, err := json.MarshalIndent(entries, "", "  ")
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(b))
				return nil
			}
			for _, e := range entries {
				status := "inactive"
				if e.Locked {
					status = "locked"
				} else if e.Active {
					status = "active"
				}
				defTag := ""
				if e.DefaultActive {
					defTag = " (default)"
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%-26s %-8s %-12s %-7s %s%s\n",
					e.ID, status, e.Category, e.Source, e.Name, defTag)
			}
			return nil
		},
	}
	catalogCmd.Flags().StringVar(&catalogProfile, "profile", "", "Optional profile name")
	catalogCmd.Flags().BoolVar(&catalogJSON, "json", false, "Output JSON")

	var selectProfile string
	selectCmd := &cobra.Command{
		Use:   "select",
		Short: "Interactively toggle which built-in and local skills are active",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, global, pCfg, err := loadSkillContext(selectProfile)
			if err != nil {
				return err
			}
			_, entries, errs := skills.LoadForRuntime(paths, &global, pCfg)
			for _, e := range errs {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warn: %v\n", e)
			}
			title := "Select Active Skills (global)"
			if selectProfile != "" {
				title = fmt.Sprintf("Select Active Skills (profile: %s)", selectProfile)
			}
			enabled, disabled, cancelled, err := tui.RunSkillPicker(title, entries)
			if err != nil {
				return err
			}
			if cancelled {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Cancelled.")
				return nil
			}
			if pCfg != nil {
				pCfg.Skills.Enable = normalizeUnique(enabled)
				pCfg.Skills.Disable = normalizeUnique(disabled)
				if err := config.SaveProfile(paths, *pCfg); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Updated skills for profile %q (%d enabled, %d disabled).\n",
					pCfg.Name, len(pCfg.Skills.Enable), len(pCfg.Skills.Disable))
				return nil
			}
			global.Skills.Enabled, global.Skills.Disabled = computeGlobalDelta(entries, enabled, disabled)
			if err := config.SaveGlobal(paths, global); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Updated global skills (%d active).\n", len(enabled))
			return nil
		},
	}
	selectCmd.Flags().StringVar(&selectProfile, "profile", "", "Optional profile name")

	var enableProfile string
	enableCmd := &cobra.Command{
		Use:   "enable <id...>",
		Short: "Enable one or more skills globally or for a profile",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, global, pCfg, err := loadSkillContext(enableProfile)
			if err != nil {
				return err
			}
			_, entries, _ := skills.LoadForRuntime(paths, &global, pCfg)
			known := entryMap(entries)
			for _, id := range args {
				if _, ok := known[id]; !ok {
					return fmt.Errorf("unknown skill %q (run 'bbstack skills catalog' to list available skills)", id)
				}
			}
			if pCfg != nil {
				pCfg.Skills.Enable = addUnique(pCfg.Skills.Enable, args...)
				pCfg.Skills.Disable = removeItems(pCfg.Skills.Disable, args...)
				if err := config.SaveProfile(paths, *pCfg); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Enabled %s for profile %q.\n", strings.Join(args, ", "), pCfg.Name)
				return nil
			}
			global.Skills.Enabled = addUnique(global.Skills.Enabled, args...)
			global.Skills.Disabled = removeItems(global.Skills.Disabled, args...)
			if err := config.SaveGlobal(paths, global); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Enabled %s globally.\n", strings.Join(args, ", "))
			return nil
		},
	}
	enableCmd.Flags().StringVar(&enableProfile, "profile", "", "Optional profile name")

	var disableProfile string
	disableCmd := &cobra.Command{
		Use:   "disable <id...>",
		Short: "Disable one or more non-locked skills globally or for a profile",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, global, pCfg, err := loadSkillContext(disableProfile)
			if err != nil {
				return err
			}
			_, entries, _ := skills.LoadForRuntime(paths, &global, pCfg)
			known := entryMap(entries)
			for _, id := range args {
				entry, ok := known[id]
				if !ok {
					return fmt.Errorf("unknown skill %q (run 'bbstack skills catalog' to list available skills)", id)
				}
				if entry.Locked {
					return fmt.Errorf("skill %q is locked and cannot be disabled", id)
				}
			}
			if pCfg != nil {
				pCfg.Skills.Disable = addUnique(pCfg.Skills.Disable, args...)
				pCfg.Skills.Enable = removeItems(pCfg.Skills.Enable, args...)
				if err := config.SaveProfile(paths, *pCfg); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Disabled %s for profile %q.\n", strings.Join(args, ", "), pCfg.Name)
				return nil
			}
			global.Skills.Disabled = addUnique(global.Skills.Disabled, args...)
			global.Skills.Enabled = removeItems(global.Skills.Enabled, args...)
			if err := config.SaveGlobal(paths, global); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Disabled %s globally.\n", strings.Join(args, ", "))
			return nil
		},
	}
	disableCmd.Flags().StringVar(&disableProfile, "profile", "", "Optional profile name")

	var showProfile string
	showCmd := &cobra.Command{
		Use:   "show <id>",
		Short: "Inspect a skill's metadata, match triggers, L1 summary, and L2 body",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, global, pCfg, err := loadSkillContext(showProfile)
			if err != nil {
				return err
			}
			_, entries, _ := skills.LoadForRuntime(paths, &global, pCfg)
			entry, ok := entryMap(entries)[args[0]]
			if !ok {
				return fmt.Errorf("unknown skill %q", args[0])
			}
			sk := entry.Skill
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "ID:       %s\n", entry.ID)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Name:     %s\n", entry.Name)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Category: %s\n", entry.Category)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Source:   %s\n", entry.Source)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Active:   %v (default=%v, locked=%v)\n", entry.Active, entry.DefaultActive, entry.Locked)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Priority: %d\n", sk.Meta.Priority)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Roles:    %v\n", sk.Meta.Roles)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Intents:  %v\n", sk.Meta.Match.Intents)
			if len(sk.Meta.Match.Files) > 0 {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Files:    %v\n", sk.Meta.Match.Files)
			}
			if len(sk.Meta.Match.Globs) > 0 {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Globs:    %v\n", sk.Meta.Match.Globs)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "\n--- L1 Summary ---\n%s\n", sk.L1Summary)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "\n--- Full Body ---\n%s\n", sk.L2Body)
			return nil
		},
	}
	showCmd.Flags().StringVar(&showProfile, "profile", "", "Optional profile name")

	var custProfile string
	var custForce bool
	customizeCmd := &cobra.Command{
		Use:   "customize <id>",
		Short: "Eject a built-in preset skill to disk for local editing",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			raw, ok := skills.RawBuiltin(id)
			if !ok {
				return fmt.Errorf("skill %q is not a built-in preset", id)
			}
			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			baseDir := paths.SkillsDir()
			if custProfile != "" {
				if _, err := config.LoadProfile(paths, custProfile); err != nil {
					return err
				}
				baseDir = paths.ProfileSkillsDir(custProfile)
			}
			targetDir := filepath.Join(baseDir, id)
			targetFile := filepath.Join(targetDir, "SKILL.md")
			if _, err := os.Stat(targetFile); err == nil && !custForce {
				return fmt.Errorf("%s already exists (pass --force to overwrite)", targetFile)
			}
			if err := os.MkdirAll(targetDir, 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(targetFile, raw, 0o600); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Customized %s -> %s\n", id, targetFile)
			return nil
		},
	}
	customizeCmd.Flags().StringVar(&custProfile, "profile", "", "Optional profile name")
	customizeCmd.Flags().BoolVar(&custForce, "force", false, "Overwrite existing local SKILL.md")

	lint := &cobra.Command{
		Use:   "lint",
		Short: "Validate SKILL.md schemas, dependency DAG, and token budgets",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, global, _, err := loadSkillContext("")
			if err != nil {
				return err
			}
			cat, entries, errs := skills.LoadForRuntime(paths, &global, nil)
			if len(errs) > 0 {
				for _, e := range errs {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "error: %v\n", e)
				}
				return fmt.Errorf("%d skill(s) failed validation", len(errs))
			}
			allMap := make(map[string]skills.Skill, len(entries))
			for _, e := range entries {
				allMap[e.ID] = e.Skill
			}
			warnings := skills.ValidateCatalog(allMap)
			for _, w := range warnings {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "warn: %s\n", w)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Validated %d active / %d catalog skill(s) with %d warning(s).\n",
				len(cat), len(allMap), len(warnings))
			return nil
		},
	}

	cmd.AddCommand(list, catalogCmd, selectCmd, enableCmd, disableCmd, showCmd, customizeCmd, lint)
	return cmd
}

func entryMap(entries []skills.CatalogEntry) map[string]skills.CatalogEntry {
	m := make(map[string]skills.CatalogEntry, len(entries))
	for _, e := range entries {
		m[e.ID] = e
	}
	return m
}

func computeGlobalDelta(entries []skills.CatalogEntry, enabled, disabled []string) (outEnabled, outDisabled []string) {
	enSet := make(map[string]bool, len(enabled))
	for _, id := range enabled {
		enSet[id] = true
	}
	disSet := make(map[string]bool, len(disabled))
	for _, id := range disabled {
		disSet[id] = true
	}
	for _, e := range entries {
		if e.Locked {
			continue
		}
		if e.Source == "builtin" {
			if e.DefaultActive && disSet[e.ID] {
				outDisabled = append(outDisabled, e.ID)
			} else if !e.DefaultActive && enSet[e.ID] {
				outEnabled = append(outEnabled, e.ID)
			}
		} else if disSet[e.ID] {
			outDisabled = append(outDisabled, e.ID)
		}
	}
	return normalizeUnique(outEnabled), normalizeUnique(outDisabled)
}

func addUnique(list []string, items ...string) []string {
	out := slices.Clone(list)
	for _, it := range items {
		if !slices.Contains(out, it) {
			out = append(out, it)
		}
	}
	return normalizeUnique(out)
}

func removeItems(list []string, items ...string) []string {
	rm := make(map[string]bool, len(items))
	for _, it := range items {
		rm[it] = true
	}
	var out []string
	for _, it := range list {
		if !rm[it] {
			out = append(out, it)
		}
	}
	return out
}

func normalizeUnique(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(list))
	var out []string
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	slices.Sort(out)
	return out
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
