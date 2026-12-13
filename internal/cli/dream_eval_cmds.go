package cli

import (
	"encoding/json"
	"fmt"

	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/dream"
	"github.com/b92c/bbstack/internal/embeddings"
	"github.com/b92c/bbstack/internal/evals"
	"github.com/b92c/bbstack/internal/retrieval"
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
	var dryRun, nowFlag bool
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

			summary, err := dream.RunConsolidation(cmd.Context(), h, eng, nil, dryRun)
			if err != nil {
				return err
			}
			b, _ := json.MarshalIndent(summary, "", "  ")
			fmt.Println(string(b))
			_ = nowFlag
			return nil
		},
	}
	runCmd.Flags().StringVar(&profileName, "profile", "", "Profile name")
	runCmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview without mutating DB")
	runCmd.Flags().BoolVar(&nowFlag, "now", true, "Run immediately")

	reviewCmd := &cobra.Command{
		Use:   "review",
		Short: "Interactively review and approve staged skill promotion diffs",
		RunE: func(cmd *cobra.Command, args []string) error {
			h, id, st, err := resolveStoreForCLI(cmd.Context(), ".", profileName)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			props, err := dream.LoadPendingProposals(cmd.Context(), st, id.RepoID)
			if err != nil {
				return err
			}
			return tui.RunReviewTUI(cmd.Context(), h, st, props)
		},
	}
	reviewCmd.Flags().StringVar(&profileName, "profile", "", "Profile name")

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
				fmt.Printf("%s | %s | %-9s | %-12s | sess=%d +%d ~%d | $%.4f\n",
					clean(r.RunID), clean(r.StartedAt), clean(r.Status), clean(r.ProviderUsed),
					r.SessionsIngested, r.LearningsCreated, r.LearningsMerged, r.EstimatedCostUSD)
			}
			return nil
		},
	}
	reportCmd.Flags().StringVar(&profileName, "profile", "", "Profile name")

	cmd.AddCommand(runCmd, reviewCmd, reportCmd)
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
