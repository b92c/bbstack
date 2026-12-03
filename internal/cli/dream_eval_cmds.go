package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/dream"
	"github.com/b92c/bbstack/internal/embeddings"
	"github.com/b92c/bbstack/internal/evals"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/retrieval"
	"github.com/b92c/bbstack/internal/storage"
	"github.com/b92c/bbstack/internal/tui"
	"github.com/spf13/cobra"
)

func RegisterAllCommands(root *cobra.Command) {
	RegisterPhase2Commands(root)
	root.AddCommand(newDreamCmd(), newEvalCmd())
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
			wd, _ := os.Getwd()
			id, err := repo.ResolveIdentity(cmd.Context(), wd)
			if err != nil {
				return err
			}
			h, err := res.Resolve(profileName, id)
			if err != nil {
				return err
			}
			if h.IsQuarantined() {
				return fmt.Errorf("cannot run dream on quarantined profile")
			}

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
			h, _, st, err := resolveStoreForCLI(cmd.Context(), ".", profileName)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			props, err := loadPendingProposals(cmd.Context(), st)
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
			rows, err := st.Reader().QueryContext(cmd.Context(), `
				SELECT run_id, started_at, status, provider_used, sessions_ingested, learnings_created, learnings_merged, estimated_cost_usd
				FROM dream_runs ORDER BY started_at DESC LIMIT 10
			`)
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var id, ts, status, prov string
				var sess, cr, mg int
				var cost float64
				if err := rows.Scan(&id, &ts, &status, &prov, &sess, &cr, &mg, &cost); err == nil {
					fmt.Printf("%s | %s | %-9s | %-12s | sess=%d +%d ~%d | $%.4f\n", id, ts, status, prov, sess, cr, mg, cost)
				}
			}
			return rows.Err()
		},
	}
	reportCmd.Flags().StringVar(&profileName, "profile", "", "Profile name")

	cmd.AddCommand(runCmd, reviewCmd, reportCmd)
	return cmd
}

func loadPendingProposals(ctx context.Context, st *storage.Store) ([]dream.PromotionProposal, error) {
	rows, err := st.Reader().QueryContext(ctx, `
		SELECT proposal_id, learning_id, target_skill_path, proposed_diff, rationale, status
		FROM promotion_proposals WHERE status = 'pending' ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []dream.PromotionProposal
	for rows.Next() {
		var p dream.PromotionProposal
		if err := rows.Scan(&p.ProposalID, &p.LearningID, &p.TargetSkillPath, &p.ProposedDiff, &p.Rationale, &p.Status); err == nil {
			out = append(out, p)
		}
	}
	return out, rows.Err()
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
