package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/dream"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/storage"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type ReviewModel struct {
	ctx           context.Context
	handle        *profile.Handle
	store         *storage.Store
	proposals     []dream.PromotionProposal
	idx           int
	statusMsg     string
	confirmAction string // "" | "approve" | "reject"
	done          bool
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
		key := msg.String()
		if key == "ctrl+c" {
			m.done = true
			return m, tea.Quit
		}
		if m.confirmAction != "" {
			switch key {
			case "y", "Y":
				prop := m.proposals[m.idx]
				action := m.confirmAction
				m.confirmAction = ""
				switch action {
				case "approve":
					if err := dream.ApplyPromotion(m.ctx, m.handle, m.store, prop); err != nil {
						m.statusMsg = "Error: " + err.Error()
					} else {
						m.statusMsg = "Approved & patched: " + prop.TargetSkillPath
						m.advance()
					}
				case "reject":
					if err := dream.RejectProposal(m.ctx, m.store, prop.ProposalID); err != nil {
						m.statusMsg = "Error: " + err.Error()
					} else {
						m.statusMsg = "Rejected " + prop.ProposalID
						m.advance()
					}
				}
			case "n", "N", "esc", "enter":
				m.confirmAction = ""
				m.statusMsg = "Cancelled."
			}
			if m.done {
				return m, tea.Quit
			}
			return m, nil
		}

		switch key {
		case "q":
			m.done = true
			return m, tea.Quit
		case "a":
			m.confirmAction = "approve"
		case "r":
			m.confirmAction = "reject"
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
	cleanLine := dlp.SanitizeTerminalLine
	cleanText := dlp.SanitizeTerminalText

	if m.done {
		return cleanLine(m.statusMsg) + "\nReview session complete.\n"
	}
	prop := m.proposals[m.idx]
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("63"))
	var sb strings.Builder
	sb.WriteString(titleStyle.Render(fmt.Sprintf("bbstack dream review (%d/%d)", m.idx+1, len(m.proposals))))
	sb.WriteString("\n\n")
	fmt.Fprintf(&sb, "Target:    %s\n", cleanLine(prop.TargetSkillPath))
	fmt.Fprintf(&sb, "Rationale: %s\n\n", cleanLine(prop.Rationale))
	sb.WriteString(cleanText(prop.ProposedDiff))

	switch m.confirmAction {
	case "approve":
		fmt.Fprintf(&sb, "\n\nApprove & patch %s (%s)? [y/N]\n", cleanLine(prop.TargetSkillPath), cleanLine(prop.ProposalID))
	case "reject":
		fmt.Fprintf(&sb, "\n\nReject promotion proposal %s? [y/N]\n", cleanLine(prop.ProposalID))
	default:
		sb.WriteString("\n\n[a] Approve & Patch   [r] Reject   [s] Skip   [q] Quit\n")
	}
	if m.statusMsg != "" {
		sb.WriteString("\n" + cleanLine(m.statusMsg) + "\n")
	}
	return sb.String()
}
