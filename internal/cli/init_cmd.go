package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/b92c/bbstack/internal/tui"
	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
)

func newInitCmd() *cobra.Command {
	var workPath, personalPath, skillsCSV string
	var nonInteractive, noPresets bool

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize bbstack XDG layout, default profiles, and skill presets",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			if err := paths.EnsureLayout(); err != nil {
				return err
			}

			homeDir, _ := os.UserHomeDir()
			personalSuggested := detectExistingDirGlob(homeDir, "repos", "personal")
			workSuggested := detectExistingDirGlob(homeDir, "work")

			isTTY := isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd())
			if !nonInteractive && isTTY {
				reader := bufio.NewReader(os.Stdin)
				if personalPath == "" {
					if personalSuggested != "" {
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Personal repos path glob [%s]: ", personalSuggested)
					} else {
						_, _ = fmt.Fprint(cmd.OutOrStdout(), "Personal repos path glob (e.g. ~/repos/**, Enter to skip): ")
					}
					line, _ := reader.ReadString('\n')
					line = strings.TrimSpace(line)
					if line != "" {
						personalPath = line
					} else if personalSuggested != "" {
						personalPath = personalSuggested
					}
				}
				if workPath == "" {
					if workSuggested != "" {
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Work repos path glob [%s]: ", workSuggested)
					} else {
						_, _ = fmt.Fprint(cmd.OutOrStdout(), "Work repos path glob (e.g. ~/work/**, Enter to skip): ")
					}
					line, _ := reader.ReadString('\n')
					line = strings.TrimSpace(line)
					if line != "" {
						workPath = line
					} else if workSuggested != "" {
						workPath = workSuggested
					}
				}
			} else {
				if personalPath == "" && personalSuggested != "" {
					personalPath = personalSuggested
				}
				if workPath == "" && workSuggested != "" {
					workPath = workSuggested
				}
			}

			var skillsCfg config.GlobalSkillsConfig
			if noPresets {
				f := false
				skillsCfg.CatalogDefaults = &f
			} else if skillsCSV != "" {
				f := false
				skillsCfg.CatalogDefaults = &f
				requested := strings.Split(skillsCSV, ",")
				var cleaned []string
				for _, r := range requested {
					id := strings.TrimSpace(r)
					if id == "" {
						continue
					}
					if _, ok := skills.LookupBuiltinMeta(id); !ok {
						return fmt.Errorf("unknown built-in skill %q (run 'bbstack skills catalog' to see valid IDs)", id)
					}
					cleaned = append(cleaned, id)
				}
				skillsCfg.Enabled = normalizeUnique(cleaned)
			} else if !nonInteractive && isTTY {
				_, entries, _ := skills.LoadForRuntime(paths, nil, nil)
				enabled, disabled, cancelled, err := tui.RunSkillPicker("Select Built-in Skill Presets", entries)
				if err != nil {
					return err
				}
				if !cancelled {
					skillsCfg.Enabled, skillsCfg.Disabled = computeGlobalDelta(entries, enabled, disabled)
				}
			}

			global := config.GlobalConfig{
				Version:         1,
				UnmatchedPolicy: "quarantine",
				Profiles:        []string{"personal", "work"},
				Skills:          skillsCfg,
			}
			if err := config.SaveGlobal(paths, global); err != nil {
				return err
			}

			pCfg := config.DefaultProfileConfig("personal")
			if personalPath != "" {
				pCfg.Match.Paths = []string{personalPath}
			}
			if err := config.SaveProfile(paths, pCfg); err != nil {
				return err
			}

			wCfg := config.DefaultProfileConfig("work")
			if workPath != "" {
				wCfg.Match.Paths = []string{workPath}
			}
			if err := config.SaveProfile(paths, wCfg); err != nil {
				return err
			}

			active, entries, _ := skills.LoadForRuntime(paths, &global, nil)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Initialized bbstack:\n")
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  Config: %s\n", paths.ConfigDir)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  Data:   %s\n", paths.DataDir)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  State:  %s\n", paths.StateDir)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  Skills: %d active / %d in catalog (run 'bbstack skills select' to customize)\n", len(active), len(entries))
			if personalPath == "" {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "WARN: no --personal-path specified and neither ~/repos nor ~/personal found; unmatched_policy=quarantine will quarantine repositories until match.paths is set (e.g. re-run 'bbstack init --personal-path ~/repos/**').\n")
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Next: run 'bbstack doctor' and 'bbstack setup all'\n")
			return nil
		},
	}

	cmd.Flags().StringVar(&workPath, "work-path", "", "Optional path glob for work profile (e.g. ~/work/**)")
	cmd.Flags().StringVar(&personalPath, "personal-path", "", "Optional path glob for personal profile (e.g. ~/personal/**)")
	cmd.Flags().StringVar(&skillsCSV, "skills", "", "Comma-separated built-in skill IDs to enable (e.g. frontend-react,backend-go)")
	cmd.Flags().BoolVar(&noPresets, "no-presets", false, "Disable non-locked built-in skill presets")
	cmd.Flags().BoolVar(&nonInteractive, "yes", false, "Accept defaults non-interactively")
	return cmd
}

func detectExistingDirGlob(homeDir string, candidates ...string) string {
	if homeDir == "" {
		return ""
	}
	for _, name := range candidates {
		full := filepath.Join(homeDir, name)
		if info, err := os.Stat(full); err == nil && info.IsDir() {
			return "~/" + name + "/**"
		}
	}
	return ""
}
