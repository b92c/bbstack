package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/b92c/bbstack/internal/adapters"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/doctor"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/spf13/cobra"
)

func newSetupCmd() *cobra.Command {
	var binPath string
	var profileName string
	cmd := &cobra.Command{
		Use:   "setup [claude|gemini|opencode|antigravity|all]",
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
				targets = []adapters.AgentName{adapters.AgentClaude, adapters.AgentGemini, adapters.AgentOpenCode, adapters.AgentAntigravity}
			case "claude":
				targets = []adapters.AgentName{adapters.AgentClaude}
			case "gemini":
				targets = []adapters.AgentName{adapters.AgentGemini}
			case "opencode":
				targets = []adapters.AgentName{adapters.AgentOpenCode}
			case "antigravity":
				targets = []adapters.AgentName{adapters.AgentAntigravity}
			default:
				return fmt.Errorf("unknown agent %q (expected claude, gemini, opencode, antigravity, or all)", args[0])
			}
			for _, ag := range targets {
				files, err := adapters.SetupAgentWithOptions(ag, binPath, adapters.SetupOptions{Profile: profileName})
				if err != nil {
					return fmt.Errorf("setup %s: %w", ag, err)
				}
				fmt.Printf("Configured %s: %s\n", ag, strings.Join(files, ", "))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&binPath, "bin", "", "Path to bbstack binary (defaults to current executable)")
	cmd.Flags().StringVar(&profileName, "profile", "", "Optional profile to pin in the configured MCP server args (e.g. personal)")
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
					fmt.Printf("[FAIL] Profile %q: %v\n", dlp.SanitizeTerminalLine(name), dlp.SanitizeTerminalLine(err.Error()))
					issues++
					continue
				}
				fmt.Printf("[OK]   Profile %q validated (zero literal secrets)\n", dlp.SanitizeTerminalLine(name))

				dbItem := doctor.CheckProfileDB(cmd.Context(), paths, name)
				fmt.Printf("[%-4s] %s\n", dlp.SanitizeTerminalLine(dbItem.Status), dlp.SanitizeTerminalLine(dbItem.Detail))
				if dbItem.Status == "FAIL" {
					issues++
				}

				auditItem := doctor.CheckProfileDLPAudit(paths, name)
				fmt.Printf("[%-4s] %s\n", dlp.SanitizeTerminalLine(auditItem.Status), dlp.SanitizeTerminalLine(auditItem.Detail))

				latItem := doctor.CheckProfileLatency(paths, name)
				fmt.Printf("[%-4s] %s\n", dlp.SanitizeTerminalLine(latItem.Status), dlp.SanitizeTerminalLine(latItem.Detail))
			}

			// Check cross-profile repo isolation (work vs personal share 0 repo_ids)
			if len(global.Profiles) > 1 {
				overlapItem := doctor.CheckCrossProfileRepoOverlap(cmd.Context(), paths, global.Profiles)
				fmt.Printf("[%-4s] %s\n", dlp.SanitizeTerminalLine(overlapItem.Status), dlp.SanitizeTerminalLine(overlapItem.Detail))
				if overlapItem.Status == "FAIL" {
					issues++
				}
			}

			// Check if profiles/work is tracked in a non-private/personal git repo
			if gitItem := doctor.CheckProfileDirNotTracked(cmd.Context(), paths, "work"); gitItem != nil {
				fmt.Printf("[%-4s] %s\n", dlp.SanitizeTerminalLine(gitItem.Status), dlp.SanitizeTerminalLine(gitItem.Detail))
				if gitItem.Status == "FAIL" {
					issues++
				}
			}

			// Check Tier-1 agent hook/MCP registration status
			for _, agItem := range doctor.CheckTier1AgentIntegrations() {
				fmt.Printf("[%-4s] %s\n", dlp.SanitizeTerminalLine(agItem.Status), dlp.SanitizeTerminalLine(agItem.Detail))
			}

			cat, entries, loadErrs := skills.LoadForRuntime(paths, &global, nil)
			for _, le := range loadErrs {
				fmt.Printf("[WARN] Skill load error: %s\n", dlp.SanitizeTerminalLine(le.Error()))
				issues++
			}
			for _, w := range skills.ValidateCatalog(cat) {
				fmt.Printf("[WARN] %s\n", dlp.SanitizeTerminalLine(w))
			}
			fmt.Printf("[OK]   Skills: %d active / %d in catalog\n", len(cat), len(entries))

			if issues > 0 {
				return fmt.Errorf("doctor found %d issue(s)", issues)
			}
			return nil
		},
	}
}
