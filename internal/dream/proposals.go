package dream

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/b92c/bbstack/internal/storage"
)

// DreamRunSummary represents a row from dream_runs for reporting and dashboard views.
type DreamRunSummary struct {
	RunID            string
	StartedAt        string
	Status           string
	ProviderUsed     string
	ModelUsed        string
	SessionsIngested int
	LearningsCreated int
	LearningsMerged  int
	EstimatedCostUSD float64
}

// LoadPendingProposals loads pending promotion proposals in FIFO order, isolating repo-scoped
// learnings to repoID while allowing profile/stack proposals.
func LoadPendingProposals(ctx context.Context, st *storage.Store, repoID string) ([]PromotionProposal, error) {
	rows, err := st.Reader().QueryContext(ctx, `
		SELECT p.proposal_id, p.learning_id, p.target_skill_path, p.proposed_diff, p.rationale, p.status
		FROM promotion_proposals p
		JOIN learnings l ON l.learning_id = p.learning_id
		WHERE p.status = 'pending'
		  AND (l.scope != 'repo' OR l.repo_id = ?)
		ORDER BY p.created_at ASC
	`, repoID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []PromotionProposal
	for rows.Next() {
		var p PromotionProposal
		if err := rows.Scan(&p.ProposalID, &p.LearningID, &p.TargetSkillPath, &p.ProposedDiff, &p.Rationale, &p.Status); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RejectProposal marks a pending promotion proposal as rejected and restores any
// promotion_pending learning back to verified so it can participate in normal lifecycle passes.
func RejectProposal(ctx context.Context, st *storage.Store, proposalID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	return st.WithWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE promotion_proposals
			SET status = 'rejected', reviewed_at = ?
			WHERE proposal_id = ? AND status = 'pending'
		`, now, proposalID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("proposal %q not found or no longer pending", proposalID)
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE learnings
			SET status = 'verified', updated_at = ?
			WHERE learning_id = (SELECT learning_id FROM promotion_proposals WHERE proposal_id = ?)
			  AND status = 'promotion_pending'
		`, now, proposalID)
		return err
	})
}

// LoadRecentDreamRuns returns up to 10 recent dream_runs rows ordered newest-first.
func LoadRecentDreamRuns(ctx context.Context, st *storage.Store) ([]DreamRunSummary, error) {
	rows, err := st.Reader().QueryContext(ctx, `
		SELECT run_id, started_at, status, provider_used, model_used,
		       sessions_ingested, learnings_created, learnings_merged, estimated_cost_usd
		FROM dream_runs ORDER BY started_at DESC LIMIT 10
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []DreamRunSummary
	for rows.Next() {
		var r DreamRunSummary
		if err := rows.Scan(
			&r.RunID, &r.StartedAt, &r.Status, &r.ProviderUsed, &r.ModelUsed,
			&r.SessionsIngested, &r.LearningsCreated, &r.LearningsMerged, &r.EstimatedCostUSD,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
