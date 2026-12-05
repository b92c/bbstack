package tui

import (
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/dream"
)

func TestReviewModel_ViewStripsANSIAndControlSequences(t *testing.T) {
	m := ReviewModel{
		proposals: []dream.PromotionProposal{
			{
				ProposalID:      "prop-1",
				TargetSkillPath: "/tmp/skills/code-review/SKILL.md\x1b[2J",
				Rationale:       "score=90\x1b]52;c;ZXZpbA==\x07",
				ProposedDiff:    "+good line\r\x1b[1A\x1b[2K+evil hidden line",
			},
		},
	}
	view := m.View()
	if strings.Contains(view, "\x1b") || strings.Contains(view, "\r") || strings.Contains(view, "\x07") {
		t.Fatalf("expected ANSI/OSC/CR control sequences stripped from View, got %q", view)
	}
	if !strings.Contains(view, "+good line+evil hidden line") {
		t.Fatalf("expected visible diff text preserved cleanly, got %q", view)
	}
}
