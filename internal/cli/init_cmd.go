package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/b92c/bbstack/internal/config"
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

			fmt.Printf("Initialized bbstack:\n")
			fmt.Printf("  Config: %s\n", paths.ConfigDir)
			fmt.Printf("  Data:   %s\n", paths.DataDir)
			fmt.Printf("  State:  %s\n", paths.StateDir)
			fmt.Printf("Next: run 'bbstack doctor' and 'bbstack setup all'\n")
			_ = nonInteractive
			return nil
		},
	}

	cmd.Flags().StringVar(&workPath, "work-path", "", "Optional path glob for work profile (e.g. ~/work/**)")
	cmd.Flags().StringVar(&personalPath, "personal-path", "", "Optional path glob for personal profile (e.g. ~/personal/**)")
	cmd.Flags().BoolVar(&nonInteractive, "yes", false, "Accept defaults non-interactively")
	return cmd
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
