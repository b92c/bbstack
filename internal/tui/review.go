package tui

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/b92c/bbstack/internal/dream"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/storage"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type ReviewModel struct {
	ctx       context.Context
	handle    *profile.Handle
	store     *storage.Store
	proposals []dream.PromotionProposal
	idx       int
	statusMsg string
	done      bool
}

func RunReviewTUI(ctx context.Context, h *profile.Handle, st *storage.Store, props []dream.PromotionProposal) error {
	if len(props) == 0 {
		fmt.Println("No pending promotion proposals to review.")
		return nil
	}
	p := tea.NewProgram(ReviewModel{
		ctx:       ctx,
		handle:    h,
		store:     st,
		proposals: props,
	})
	_, err := p.Run()
	return err
}

func (m ReviewModel) Init() tea.Cmd { return nil }

func (m ReviewModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			m.done = true
			return m, tea.Quit
		case "a":
			prop := m.proposals[m.idx]
			if err := dream.ApplyPromotion(m.ctx, m.handle, m.store, prop); err != nil {
				m.statusMsg = "Error: " + err.Error()
			} else {
				m.statusMsg = "Approved & patched: " + prop.TargetSkillPath
				m.advance()
			}
		case "r":
			prop := m.proposals[m.idx]
			_ = m.store.WithWriteTx(m.ctx, func(tx *sql.Tx) error {
				_, err := tx.ExecContext(m.ctx, `UPDATE promotion_proposals SET status = 'rejected', reviewed_at = ? WHERE proposal_id = ?`,
					time.Now().UTC().Format(time.RFC3339), prop.ProposalID)
				return err
			})
			m.statusMsg = "Rejected " + prop.ProposalID
			m.advance()
		case "s":
			m.statusMsg = "Skipped"
			m.advance()
		}
	}
	if m.done {
		return m, tea.Quit
	}
	return m, nil
}

func (m *ReviewModel) advance() {
	if m.idx+1 >= len(m.proposals) {
		m.done = true
	} else {
		m.idx++
	}
}

func (m ReviewModel) View() string {
	if m.done {
		return m.statusMsg + "\nReview session complete.\n"
	}
	prop := m.proposals[m.idx]
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("63"))
	var sb strings.Builder
	sb.WriteString(titleStyle.Render(fmt.Sprintf("bbstack dream review (%d/%d)", m.idx+1, len(m.proposals))))
	sb.WriteString("\n\n")
	fmt.Fprintf(&sb, "Target:    %s\n", prop.TargetSkillPath)
	fmt.Fprintf(&sb, "Rationale: %s\n\n", prop.Rationale)
	sb.WriteString(prop.ProposedDiff)
	sb.WriteString("\n\n[a] Approve & Patch   [r] Reject   [s] Skip   [q] Quit\n")
	if m.statusMsg != "" {
		sb.WriteString("\n" + m.statusMsg + "\n")
	}
	return sb.String()
}
