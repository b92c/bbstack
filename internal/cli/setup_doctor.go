package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/b92c/bbstack/internal/adapters"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/spf13/cobra"
)

func newSetupCmd() *cobra.Command {
	var binPath string
	cmd := &cobra.Command{
		Use:   "setup [claude|gemini|opencode|all]",
		Short: "Configure MCP server and lifecycle hooks for Tier-1 AI agents",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if binPath == "" {
				if exe, err := os.Executable(); err == nil {
					binPath = exe
				} else {
					return fmt.Errorf("cannot determine executable path; pass --bin /abs/path/to/bbstack")
				}
			}
			absBin, err := filepath.Abs(binPath)
			if err != nil {
				return fmt.Errorf("resolve --bin %q: %w", binPath, err)
			}
			realBin, err := filepath.EvalSymlinks(absBin)
			if err != nil {
				return fmt.Errorf("bbstack binary %q not accessible: %w", absBin, err)
			}
			info, err := os.Stat(realBin)
			if err != nil {
				return fmt.Errorf("bbstack binary %q not found: %w", realBin, err)
			}
			if info.IsDir() || !info.Mode().IsRegular() {
				return fmt.Errorf("bbstack binary %q must be a regular file", realBin)
			}
			binPath = realBin
			var targets []adapters.AgentName
			switch strings.ToLower(args[0]) {
			case "all":
				targets = []adapters.AgentName{adapters.AgentClaude, adapters.AgentGemini, adapters.AgentOpenCode}
			case "claude":
				targets = []adapters.AgentName{adapters.AgentClaude}
			case "gemini":
				targets = []adapters.AgentName{adapters.AgentGemini}
			case "opencode":
				targets = []adapters.AgentName{adapters.AgentOpenCode}
			default:
				return fmt.Errorf("unknown agent %q (expected claude, gemini, opencode, or all)", args[0])
			}
			for _, ag := range targets {
				files, err := adapters.SetupAgent(ag, binPath)
				if err != nil {
					return fmt.Errorf("setup %s: %w", ag, err)
				}
				fmt.Printf("Configured %s: %s\n", ag, strings.Join(files, ", "))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&binPath, "bin", "", "Path to bbstack binary (defaults to current executable)")
	return cmd
}

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Verify bbstack configuration, profile isolation, skills, and security invariants",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			issues := 0
			global, err := config.LoadGlobal(paths)
			if err != nil {
				fmt.Printf("[FAIL] Global config: %v\n", err)
				issues++
			} else {
				fmt.Printf("[OK]   Global config (%d profiles, unmatched_policy=%s)\n", len(global.Profiles), global.UnmatchedPolicy)
			}

			for _, name := range global.Profiles {
				if _, err := config.LoadProfile(paths, name); err != nil {
					fmt.Printf("[FAIL] Profile %q: %v\n", name, err)
					issues++
				} else {
					fmt.Printf("[OK]   Profile %q validated (zero literal secrets)\n", name)
				}
			}

			// Check if profiles/work is tracked in a non-private/personal git repo
			workDir := filepath.Join(paths.ProfilesConfigDir(), "work")
			if remote, err := repo.RunGit(cmd.Context(), paths.ConfigDir, "remote", "get-url", "origin"); err == nil && remote != "" {
				if out, err := repo.RunGit(cmd.Context(), paths.ConfigDir, "ls-files", "--", workDir); err == nil && out != "" {
					fmt.Printf("[FAIL] profiles/work is tracked in git repo (%s)!\n", remote)
					issues++
				} else {
					fmt.Printf("[OK]   profiles/work is not tracked in config git repo\n")
				}
			}

			cat, loadErrs := skills.LoadLayered(paths.SkillsDir(), nil, "")
			for _, le := range loadErrs {
				fmt.Printf("[WARN] Skill load error: %v\n", le)
				issues++
			}
			for _, w := range skills.ValidateCatalog(cat) {
				fmt.Printf("[WARN] %s\n", w)
			}
			fmt.Printf("[OK]   Loaded %d global skills\n", len(cat))

			if issues > 0 {
				return fmt.Errorf("doctor found %d issue(s)", issues)
			}
			return nil
		},
	}
}
