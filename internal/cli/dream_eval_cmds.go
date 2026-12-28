package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/dream"
	"github.com/b92c/bbstack/internal/embeddings"
	"github.com/b92c/bbstack/internal/evals"
	"github.com/b92c/bbstack/internal/retrieval"
	"github.com/b92c/bbstack/internal/storage"
	"github.com/b92c/bbstack/internal/tui"
	"github.com/spf13/cobra"
)

func RegisterAllCommands(root *cobra.Command) {
	RegisterPhase2Commands(root)
	root.AddCommand(newDreamCmd(), newEvalCmd(), newDashboardCmd())
}

func newDreamCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dream",
		Short: "Background consolidation, Ground Truth correlation, and skill promotion review",
	}

	var profileName string
	var dryRun, nowFlag, drainAll bool
	var batchSize int
	runCmd := &cobra.Command{
		Use:   "run",
		Short: "Run Dream System consolidation for a profile",
		RunE: func(cmd *cobra.Command, args []string) error {
			h, _, err := resolveHandleForCLI(cmd.Context(), ".", profileName)
			if err != nil {
				return err
			}
			if h.IsQuarantined() {
				return fmt.Errorf("cannot run dream on quarantined profile")
			}
			paths := h.Paths()

			lock, err := dream.AcquireProfileLock(paths.DreamLockPath(h.Name()))
			if err != nil {
				return err
			}
			defer lock.Release()

			eng := retrieval.NewEngine(embeddings.NewLazyLocalEmbedder(h.Config().Context.EmbeddingModel, paths.ModelsCacheDir()))
			defer eng.Close()

			summary, runErr := dream.RunConsolidationWithOptions(cmd.Context(), h, eng, nil, dream.RunOptions{
				DryRun:    dryRun,
				BatchSize: batchSize,
				All:       drainAll,
			})
			if summary.SessionsIngested > 0 || runErr == nil {
				b, _ := json.MarshalIndent(summary, "", "  ")
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(b))
			}
			_ = nowFlag
			return runErr
		},
	}
	runCmd.Flags().StringVar(&profileName, "profile", "", "Profile name")
	runCmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview without mutating DB")
	runCmd.Flags().BoolVar(&nowFlag, "now", true, "Run immediately")
	runCmd.Flags().BoolVar(&drainAll, "all", false, "Drain all pending sessions in batches while respecting cost caps")
	runCmd.Flags().IntVar(&batchSize, "batch-size", 5, "Pending sessions per LLM consolidation batch")

	var allRepos bool
	reviewCmd := &cobra.Command{
		Use:   "review",
		Short: "Interactively review and approve staged skill promotion diffs",
		RunE: func(cmd *cobra.Command, args []string) error {
			h, id, st, err := resolveStoreForCLI(cmd.Context(), ".", profileName)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			var props []dream.PromotionProposal
			if allRepos {
				props, err = dream.LoadAllPendingProposals(cmd.Context(), st)
			} else {
				props, err = dream.LoadPendingProposals(cmd.Context(), st, id.RepoID)
			}
			if err != nil {
				return err
			}
			return tui.RunReviewTUI(cmd.Context(), h, st, props)
		},
	}
	reviewCmd.Flags().StringVar(&profileName, "profile", "", "Profile name")
	reviewCmd.Flags().BoolVar(&allRepos, "all-repos", false, "Review pending proposals across all repositories in the profile")

	reportCmd := &cobra.Command{
		Use:   "report",
		Short: "Show recent Dream System runs and cost summary",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _, st, err := resolveStoreForCLI(cmd.Context(), ".", profileName)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			runs, err := dream.LoadRecentDreamRuns(cmd.Context(), st)
			if err != nil {
				return err
			}
			clean := dlp.SanitizeTerminalLine
			for _, r := range runs {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s | %s | %-9s | %-12s | sess=%d +%d ~%d | $%.4f\n",
					clean(r.RunID), clean(r.StartedAt), clean(r.Status), clean(r.ProviderUsed),
					r.SessionsIngested, r.LearningsCreated, r.LearningsMerged, r.EstimatedCostUSD)
			}
			return nil
		},
	}
	reportCmd.Flags().StringVar(&profileName, "profile", "", "Profile name")

	var statusJSON bool
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show Dream System backlog, learning lifecycle counts, pending proposals, and provider readiness",
		RunE: func(cmd *cobra.Command, args []string) error {
			h, _, err := resolveHandleForCLI(cmd.Context(), ".", profileName)
			if err != nil {
				return err
			}
			if h.IsQuarantined() {
				return fmt.Errorf("cannot inspect dream status on quarantined profile (%s)", h.Reason())
			}

			var st *storage.Store
			if linfo, statErr := os.Lstat(h.DBPath()); statErr == nil {
				if linfo.Mode()&os.ModeSymlink != 0 {
					return fmt.Errorf("database path %q must not be a symlink", h.DBPath())
				}
				st, err = storage.Open(h)
				if err != nil {
					return err
				}
				defer func() { _ = st.Close() }()
			} else if !os.IsNotExist(statErr) {
				return statErr
			}

			status, err := dream.GetDreamStatus(cmd.Context(), h, st)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if statusJSON {
				b, _ := json.MarshalIndent(status, "", "  ")
				_, _ = fmt.Fprintln(out, string(b))
				return nil
			}
			clean := dlp.SanitizeTerminalLine
			_, _ = fmt.Fprintf(out, "Profile:   %s\n", clean(status.Profile))
			_, _ = fmt.Fprintf(out, "Provider:  ready=%v (%s)\n", status.ProviderReady, clean(status.ProviderDetail))
			_, _ = fmt.Fprintf(out, "Sessions:  pending=%d processed=%d\n", status.PendingSessions, status.ProcessedSessions)
			_, _ = fmt.Fprintf(out, "Proposals: pending=%d\n", status.PendingProposals)
			_, _ = fmt.Fprintf(out, "Budget:    daily=$%.4f/$%.2f  monthly=$%.4f/$%.2f\n",
				status.DailyCostUSD, status.DailyCapUSD, status.MonthlyCostUSD, status.MonthlyCapUSD)
			if len(status.LearningsByStatus) == 0 {
				_, _ = fmt.Fprintln(out, "Learnings: none")
			} else {
				keys := make([]string, 0, len(status.LearningsByStatus))
				for k := range status.LearningsByStatus {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				parts := make([]string, 0, len(keys))
				for _, k := range keys {
					parts = append(parts, fmt.Sprintf("%s=%d", clean(k), status.LearningsByStatus[k]))
				}
				_, _ = fmt.Fprintf(out, "Learnings: %s\n", strings.Join(parts, " "))
			}
			return nil
		},
	}
	statusCmd.Flags().StringVar(&profileName, "profile", "", "Profile name")
	statusCmd.Flags().BoolVar(&statusJSON, "json", false, "Output JSON")

	cmd.AddCommand(runCmd, reviewCmd, reportCmd, statusCmd)
	return cmd
}

func newEvalCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "eval",
		Short: "Run the offline bbstack evaluation harness (Routing, Recall, Anti-Poisoning, Zero-Leak)",
		RunE: func(cmd *cobra.Command, args []string) error {
			rep, err := evals.RunAll(cmd.Context())
			if err != nil {
				return err
			}
			for _, c := range rep.Cases {
				status := "PASS"
				if !c.Passed {
					status = "FAIL"
				}
				fmt.Printf("[%s] %-32s %s\n", status, c.Name, c.Detail)
			}
			if !rep.PassedAll {
				return fmt.Errorf("eval suite failed")
			}
			return nil
		},
	}
}
