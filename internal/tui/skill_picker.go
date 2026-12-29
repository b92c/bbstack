package tui

import (
	"fmt"
	"strings"

	"github.com/b92c/bbstack/internal/skills"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type skillPickerItem struct {
	entry    skills.CatalogEntry
	selected bool
}

type skillPickerModel struct {
	title     string
	items     []skillPickerItem
	cursor    int
	confirmed bool
	cancelled bool
	notice    string
}

var (
	pickerTitleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8"))
	pickerActiveStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#34D399")).Bold(true)
	pickerMutedStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#94A3B8"))
	pickerWarnStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#F59E0B"))
	pickerCursorStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#38BDF8")).Bold(true)
)

func newSkillPickerModel(title string, entries []skills.CatalogEntry) skillPickerModel {
	items := make([]skillPickerItem, 0, len(entries))
	for _, e := range entries {
		items = append(items, skillPickerItem{
			entry:    e,
			selected: e.Active || e.Locked,
		})
	}
	return skillPickerModel{title: title, items: items}
}

func (m skillPickerModel) Init() tea.Cmd { return nil }

func (m skillPickerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "esc", "q":
			m.cancelled = true
			return m, tea.Quit
		case "enter":
			m.confirmed = true
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
				m.notice = ""
			}
		case "down", "j":
			if m.cursor < len(m.items)-1 {
				m.cursor++
				m.notice = ""
			}
		case " ":
			if len(m.items) == 0 {
				return m, nil
			}
			it := &m.items[m.cursor]
			if it.entry.Locked {
				m.notice = fmt.Sprintf("%s is locked and cannot be disabled", it.entry.ID)
				return m, nil
			}
			it.selected = !it.selected
			m.notice = ""
		}
	}
	return m, nil
}

func (m skillPickerModel) View() string {
	var b strings.Builder
	b.WriteString(pickerTitleStyle.Render(m.title))
	b.WriteString("\n")
	b.WriteString(pickerMutedStyle.Render("j/k or arrows: move · Space: toggle · Enter: save · Esc/q: cancel"))
	b.WriteString("\n\n")

	for i, it := range m.items {
		cursor := "  "
		if i == m.cursor {
			cursor = pickerCursorStyle.Render("> ")
		}
		box := "[ ]"
		if it.selected {
			box = pickerActiveStyle.Render("[x]")
		}
		suffix := ""
		if it.entry.Locked {
			suffix = pickerWarnStyle.Render(" [LOCKED]")
		} else if it.entry.DefaultActive {
			suffix = pickerMutedStyle.Render(" (default)")
		}
		cat := pickerMutedStyle.Render(fmt.Sprintf("[%s]", it.entry.Category))
		line := fmt.Sprintf("%s%s %-26s %s %s%s\n", cursor, box, it.entry.ID, cat, it.entry.Name, suffix)
		b.WriteString(line)
	}

	if m.notice != "" {
		b.WriteString("\n")
		b.WriteString(pickerWarnStyle.Render("Note: " + m.notice))
		b.WriteString("\n")
	}
	return b.String()
}

// RunSkillPicker opens an interactive Bubble Tea multi-select checklist for skills.
// Returns the selected IDs to enable and unselected IDs to disable.
func RunSkillPicker(title string, entries []skills.CatalogEntry) (enabled []string, disabled []string, cancelled bool, err error) {
	m := newSkillPickerModel(title, entries)
	p := tea.NewProgram(m)
	finalModel, err := p.Run()
	if err != nil {
		return nil, nil, false, err
	}
	fm, ok := finalModel.(skillPickerModel)
	if !ok || fm.cancelled || !fm.confirmed {
		return nil, nil, true, nil
	}
	for _, it := range fm.items {
		if it.entry.Locked || it.selected {
			enabled = append(enabled, it.entry.ID)
		} else {
			disabled = append(disabled, it.entry.ID)
		}
	}
	return enabled, disabled, false, nil
}
