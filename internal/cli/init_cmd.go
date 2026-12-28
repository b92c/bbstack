package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/b92c/bbstack/internal/config"
	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
)

func newInitCmd() *cobra.Command {
	var workPath, personalPath string
	var nonInteractive bool

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize bbstack XDG layout, default profiles, and starter skills",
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

			global := config.GlobalConfig{
				Version:         1,
				UnmatchedPolicy: "quarantine",
				Profiles:        []string{"personal", "work"},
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

			if err := seedStarterSkills(paths.SkillsDir()); err != nil {
				return err
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Initialized bbstack:\n")
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  Config: %s\n", paths.ConfigDir)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  Data:   %s\n", paths.DataDir)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  State:  %s\n", paths.StateDir)
			if personalPath == "" {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "WARN: no --personal-path specified and neither ~/repos nor ~/personal found; unmatched_policy=quarantine will quarantine repositories until match.paths is set (e.g. re-run 'bbstack init --personal-path ~/repos/**').\n")
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Next: run 'bbstack doctor' and 'bbstack setup all'\n")
			return nil
		},
	}

	cmd.Flags().StringVar(&workPath, "work-path", "", "Optional path glob for work profile (e.g. ~/work/**)")
	cmd.Flags().StringVar(&personalPath, "personal-path", "", "Optional path glob for personal profile (e.g. ~/personal/**)")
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

func seedStarterSkills(skillsDir string) error {
	starters := map[string]string{
		"code-review": `---
schema_version: 2
id: code-review
name: Engineering Code Review
priority: 85
roles: [code-review]
match:
  intents: ["review", "pr", "diff", "refactor"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Prioritize correctness, edge-case guards, concurrency safety, and clear error propagation.
- Flag duplicated logic, silent error swallowing, and missing tests for failure paths.

<!-- L2: FULL -->
## Code Review Checklist
1. Correctness and invariants first; style second.
2. Check boundary conditions, nil/empty inputs, timeouts, and resource cleanup.
3. Verify security: injection, path traversal, secret exposure, and authz checks.
`,
		"security-baseline": `---
schema_version: 2
id: security-baseline
name: Security Baseline
priority: 95
locked: true
roles: [security, code-review]
match:
  intents: ["auth", "security", "token", "secret", "sql"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Never log or persist raw secrets, tokens, or credentials; use parameterized queries and canonical path checks.

<!-- L2: FULL -->
## Security Baseline (Locked)
1. Validate and sanitize all untrusted inputs at boundaries.
2. Never hardcode credentials; reference environment variables or OS keychain.
3. Enforce strict path prefix checks after filepath.Clean / EvalSymlinks.
`,
	}

	for id, content := range starters {
		dir := filepath.Join(skillsDir, id)
		target := filepath.Join(dir, "SKILL.md")
		if _, err := os.Stat(target); err == nil {
			continue
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}
