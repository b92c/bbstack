package dream

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/b92c/bbstack/internal/policy"
	"github.com/b92c/bbstack/internal/profile"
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

// DreamStatus summarizes Dream System readiness, session backlog, learning distribution, and budget usage.
type DreamStatus struct {
	Profile           string         `json:"profile"`
	DBExists          bool           `json:"db_exists"`
	PendingSessions   int            `json:"pending_sessions"`
	ProcessedSessions int            `json:"processed_sessions"`
	LearningsByStatus map[string]int `json:"learnings_by_status"`
	PendingProposals  int            `json:"pending_proposals"`
	ProviderRef       string         `json:"provider_ref,omitempty"`
	ProviderReady     bool           `json:"provider_ready"`
	ProviderDetail    string         `json:"provider_detail"`
	DailyCostUSD      float64        `json:"daily_cost_usd"`
	DailyCapUSD       float64        `json:"daily_cap_usd"`
	MonthlyCostUSD    float64        `json:"monthly_cost_usd"`
	MonthlyCapUSD     float64        `json:"monthly_cap_usd"`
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

// LoadAllPendingProposals loads all pending promotion proposals across the entire profile in FIFO order.
func LoadAllPendingProposals(ctx context.Context, st *storage.Store) ([]PromotionProposal, error) {
	rows, err := st.Reader().QueryContext(ctx, `
		SELECT p.proposal_id, p.learning_id, p.target_skill_path, p.proposed_diff, p.rationale, p.status
		FROM promotion_proposals p
		JOIN learnings l ON l.learning_id = p.learning_id
		WHERE p.status = 'pending'
		ORDER BY p.created_at ASC
	`)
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

// GetDreamStatus collects Dream System status and provider readiness for h (st may be nil if DB does not exist yet).
func GetDreamStatus(ctx context.Context, h *profile.Handle, st *storage.Store) (DreamStatus, error) {
	if h == nil || h.IsQuarantined() {
		return DreamStatus{}, fmt.Errorf("dream status refused: profile is quarantined")
	}
	cfg := h.Config()
	status := DreamStatus{
		Profile:           h.Name(),
		DBExists:          st != nil,
		LearningsByStatus: make(map[string]int),
		ProviderRef:       cfg.Dream.ProviderRef,
		DailyCapUSD:       cfg.Dream.DailyCostCapUSD,
		MonthlyCapUSD:     cfg.Dream.MonthlyCostCapUSD,
	}

	// Check provider readiness without mutating or persisting secrets
	guard := policy.NewEgressGuard(h, st)
	if prov, err := guard.AuthorizeProvider(ctx, ""); err != nil {
		status.ProviderReady = false
		status.ProviderDetail = err.Error()
	} else if prov.APIKeyRef != "" {
		if _, keyErr := policy.ResolveSecret(ctx, prov.APIKeyRef); keyErr != nil {
			status.ProviderReady = false
			status.ProviderDetail = fmt.Sprintf("provider %q credential unresolved (%v)", prov.ID, keyErr)
		} else {
			status.ProviderReady = true
			status.ProviderDetail = fmt.Sprintf("ready (%s / %s)", prov.ID, prov.Model)
		}
	} else {
		status.ProviderReady = true
		status.ProviderDetail = fmt.Sprintf("ready (%s / %s)", prov.ID, prov.Model)
	}

	if st == nil {
		return status, nil
	}

	_ = st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE dream_status = 'pending'`).Scan(&status.PendingSessions)
	_ = st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE dream_status = 'processed'`).Scan(&status.ProcessedSessions)
	_ = st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM promotion_proposals WHERE status = 'pending'`).Scan(&status.PendingProposals)

	rows, err := st.Reader().QueryContext(ctx, `SELECT status, COUNT(*) FROM learnings GROUP BY status`)
	if err == nil {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var stName string
			var cnt int
			if rows.Scan(&stName, &cnt) == nil {
				status.LearningsByStatus[stName] = cnt
			}
		}
		if rErr := rows.Err(); rErr != nil {
			return status, rErr
		}
	}

	now := time.Now().UTC()
	dayAgo := now.Add(-24 * time.Hour).Format(time.RFC3339)
	monthAgo := now.AddDate(0, -1, 0).Format(time.RFC3339)
	_ = st.Reader().QueryRowContext(ctx, `SELECT COALESCE(SUM(estimated_cost_usd), 0) FROM dream_runs WHERE started_at >= ?`, dayAgo).Scan(&status.DailyCostUSD)
	_ = st.Reader().QueryRowContext(ctx, `SELECT COALESCE(SUM(estimated_cost_usd), 0) FROM dream_runs WHERE started_at >= ?`, monthAgo).Scan(&status.MonthlyCostUSD)

	return status, nil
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
