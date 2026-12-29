package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/b92c/bbstack/internal/compiler"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/doctor"
	"github.com/b92c/bbstack/internal/dream"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/b92c/bbstack/internal/storage"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// DashboardTab identifies one of the 6 bbstack dashboard views.
type DashboardTab int

const (
	TabOverview DashboardTab = iota
	TabMemories
	TabSkills
	TabOverride
	TabDream
	TabAudit
)

var tabTitles = []string{
	"1 Overview",
	"2 Memories",
	"3 Skills",
	"4 Override",
	"5 Dream",
	"6 Audit / Health",
}

// DashboardSkillItem pairs a loaded skill with its routing score and activation state for the current repo.
type DashboardSkillItem struct {
	Skill    skills.Skill
	Score    float64
	Reasons  []string
	Matched  bool
	Active   bool
	Category string
}

type confirmModal struct {
	Kind   string // "forget" | "approve" | "reject"
	Target string
	Prompt string
}

type editorFinishedMsg struct {
	err error
}

// DashboardModel is the Bubble Tea model for `bbstack dashboard`.
type DashboardModel struct {
	ctx       context.Context
	handle    *profile.Handle
	repo      repo.Identity
	repoPath  string
	store     *storage.Store
	openStore func() (*storage.Store, error)

	width        int
	height       int
	detailScroll int

	activeTab DashboardTab
	statusMsg string
	errMsg    string
	done      bool

	// Overview
	stack      repo.StackFingerprint
	compileRes compiler.CompileResult

	// Memories
	memories         []storage.Learning
	filteredMemories []storage.Learning
	memCursor        int
	memInspect       bool
	filterActive     bool
	filterQuery      string

	// Skills
	catalog           map[string]skills.Skill
	skillItems        []DashboardSkillItem
	skillLoadErrs     []error
	skillLintWarnings []string
	skillCursor       int
	skillPreviewL2    bool

	// Override
	overridePath    string
	overrideExists  bool
	overridePreview string
	overrideErr     string

	// Dream
	proposals  []dream.PromotionProposal
	propCursor int
	dreamRuns  []dream.DreamRunSummary

	// Audit / Health
	auditLogPath string
	auditLines   []string
	auditErr     string
	healthReport doctor.ProfileHealthReport

	// Destructive action confirmation modal
	confirm *confirmModal
}

// NewDashboardModel builds and populates a DashboardModel locked to a single *profile.Handle.
func NewDashboardModel(ctx context.Context, h *profile.Handle, id repo.Identity, repoPath string, st *storage.Store) DashboardModel {
	if ctx == nil {
		ctx = context.Background()
	}
	if h != nil && h.IsQuarantined() {
		st = nil
	}
	m := DashboardModel{
		ctx:       ctx,
		handle:    h,
		repo:      id,
		repoPath:  repoPath,
		store:     st,
		width:     100,
		height:    32,
		activeTab: TabOverview,
	}
	m.Refresh()
	return m
}

// RunDashboardTUI launches the interactive dashboard for the resolved profile handle and repository.
func RunDashboardTUI(ctx context.Context, h *profile.Handle, id repo.Identity, repoPath string) error {
	if h == nil {
		return fmt.Errorf("nil profile handle")
	}
	var st *storage.Store
	if !h.IsQuarantined() && h.DBPath() != "" {
		linfo, err := os.Lstat(h.DBPath())
		if err != nil {
			if !os.IsNotExist(err) {
				return err
			}
		} else {
			if linfo.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("database path %q must not be a symlink", h.DBPath())
			}
			st, err = storage.Open(h)
			if err != nil {
				return err
			}
		}
	}
	var lazyStore *storage.Store
	defer func() {
		if st != nil {
			_ = st.Close()
		}
		if lazyStore != nil && lazyStore != st {
			_ = lazyStore.Close()
		}
	}()

	m := NewDashboardModel(ctx, h, id, repoPath, st)
	if !h.IsQuarantined() && st == nil {
		m.openStore = func() (*storage.Store, error) {
			if lazyStore != nil {
				return lazyStore, nil
			}
			opened, err := storage.Open(h)
			if err != nil {
				return nil, err
			}
			lazyStore = opened
			return opened, nil
		}
	}

	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	return err
}

func (m DashboardModel) Init() tea.Cmd { return nil }

// ActiveTab returns the currently selected tab.
func (m DashboardModel) ActiveTab() DashboardTab { return m.activeTab }

func (m *DashboardModel) appendErr(err error) {
	if err == nil {
		return
	}
	if m.errMsg == "" {
		m.errMsg = err.Error()
		return
	}
	m.errMsg += "; " + err.Error()
}

// Refresh reloads all state strictly within m.handle's isolation boundary.
func (m *DashboardModel) Refresh() {
	if m.handle == nil {
		return
	}
	m.errMsg = ""
	quarantined := m.handle.IsQuarantined()
	if quarantined {
		m.store = nil
		m.activeTab = TabOverview
		m.confirm = nil
		m.filterActive = false
	}

	paths := m.handle.Paths()
	m.stack = repo.DetectStack(m.ctx, m.repo, m.repoPath, paths.IndexCacheDir(), quarantined)

	var globalCfg *config.GlobalConfig
	if g, err := config.LoadGlobal(paths); err == nil {
		globalCfg = &g
	}
	var profileCfg *config.ProfileConfig
	if !quarantined {
		pc, err := config.LoadProfile(paths, m.handle.Name())
		if err != nil {
			pc = m.handle.Config()
		}
		profileCfg = &pc
	}
	cat, entries, loadErrs := skills.LoadForRuntime(paths, globalCfg, profileCfg)
	m.catalog = cat
	m.skillLoadErrs = loadErrs
	m.skillLintWarnings = skills.ValidateCatalog(cat)
	m.buildSkillItems(cat, entries)

	if quarantined {
		m.memories = nil
		m.filteredMemories = nil
		m.overridePath = ""
		m.overrideExists = false
		m.overridePreview = ""
		m.overrideErr = ""
		m.proposals = nil
		m.dreamRuns = nil
		m.auditLogPath = ""
		m.auditLines = nil
		m.auditErr = ""
		m.healthReport = doctor.ProfileHealthReport{}
		m.compileRes = compiler.Compile(compiler.CompileRequest{
			Handle:            m.handle,
			Repo:              m.repo,
			Stack:             m.stack,
			Catalog:           cat,
			IncludeNativeDocs: false,
		})
		return
	}

	m.refreshDBAndCompile()
	m.loadOverrideState()
	m.loadAuditAndHealthState()
}

// refreshDBAndCompile reloads SQLite state and recompiles context using cached stack and skill catalog,
// avoiding redundant git subprocesses and skill parsing during lightweight DB mutations (p/f/r).
func (m *DashboardModel) refreshDBAndCompile() {
	if m.handle == nil || m.handle.IsQuarantined() {
		return
	}
	m.errMsg = ""

	if m.store == nil && m.openStore != nil && m.handle.DBPath() != "" {
		linfo, err := os.Lstat(m.handle.DBPath())
		if err != nil {
			if !os.IsNotExist(err) {
				m.appendErr(err)
			}
		} else if linfo.Mode()&os.ModeSymlink != 0 {
			m.appendErr(fmt.Errorf("database path %q must not be a symlink", m.handle.DBPath()))
		} else {
			if st, err := m.openStore(); err == nil {
				m.store = st
			} else {
				m.appendErr(err)
			}
		}
	}

	var topMems []compiler.MemorySnippet
	if m.store != nil {
		mems, err := m.store.ListLearnings(m.ctx, storage.ListFilter{
			RepoID: m.repo.RepoID,
			Limit:  200,
		})
		if err != nil {
			m.memories = nil
			m.filteredMemories = nil
			m.memCursor = 0
			m.appendErr(err)
		} else {
			m.memories = mems
			m.applyMemoryFilter()
		}

		tm, err := m.store.TopLearningsForContext(m.ctx, m.repo.RepoID, 8)
		if err != nil {
			m.appendErr(err)
		} else {
			topMems = tm
		}

		props, err := dream.LoadPendingProposals(m.ctx, m.store, m.repo.RepoID)
		if err != nil {
			m.proposals = nil
			m.propCursor = 0
			m.appendErr(err)
		} else {
			m.proposals = props
			if m.propCursor >= len(m.proposals) && len(m.proposals) > 0 {
				m.propCursor = len(m.proposals) - 1
			} else if len(m.proposals) == 0 {
				m.propCursor = 0
			}
		}

		runs, err := dream.LoadRecentDreamRuns(m.ctx, m.store)
		if err != nil {
			m.dreamRuns = nil
			m.appendErr(err)
		} else {
			m.dreamRuns = runs
		}
	} else {
		m.memories = nil
		m.filteredMemories = nil
		m.memCursor = 0
		m.proposals = nil
		m.propCursor = 0
		m.dreamRuns = nil
	}

	m.compileRes = compiler.Compile(compiler.CompileRequest{
		Handle:            m.handle,
		Repo:              m.repo,
		Stack:             m.stack,
		Catalog:           m.catalog,
		Memories:          topMems,
		IncludeNativeDocs: false,
	})
}

func (m *DashboardModel) buildSkillItems(cat map[string]skills.Skill, entries []skills.CatalogEntry) {
	catMeta := make(map[string]skills.CatalogEntry, len(entries))
	for _, e := range entries {
		catMeta[e.ID] = e
	}

	matches := skills.Route(cat, m.stack, "", "")
	items := make([]DashboardSkillItem, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, mt := range matches {
		id := mt.Skill.Meta.ID
		seen[id] = true
		items = append(items, DashboardSkillItem{
			Skill:    mt.Skill,
			Score:    mt.Score,
			Reasons:  mt.Reasons,
			Matched:  true,
			Active:   true,
			Category: catMeta[id].Category,
		})
	}
	var rest []string
	for id := range cat {
		if !seen[id] {
			rest = append(rest, id)
		}
	}
	slices.Sort(rest)
	for _, id := range rest {
		seen[id] = true
		items = append(items, DashboardSkillItem{
			Skill:    cat[id],
			Score:    0,
			Matched:  false,
			Active:   true,
			Category: catMeta[id].Category,
		})
	}
	for _, e := range entries {
		if seen[e.ID] {
			continue
		}
		items = append(items, DashboardSkillItem{
			Skill:    e.Skill,
			Score:    0,
			Matched:  false,
			Active:   false,
			Category: e.Category,
		})
	}
	m.skillItems = items
	if m.skillCursor >= len(m.skillItems) && len(m.skillItems) > 0 {
		m.skillCursor = len(m.skillItems) - 1
	} else if len(m.skillItems) == 0 {
		m.skillCursor = 0
	}
}

func (m *DashboardModel) loadOverrideState() {
	m.overrideExists = false
	m.overridePreview = ""
	m.overrideErr = ""
	ovPath, err := m.handle.OverrideFileForRepo(m.repo)
	if err != nil {
		m.overridePath = ""
		m.overrideErr = err.Error()
		return
	}
	m.overridePath = ovPath
	content, err := profile.ReadOverridePreview(ovPath)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		m.overrideErr = err.Error()
		return
	}
	m.overrideExists = true
	m.overridePreview = content
}

func (m *DashboardModel) loadAuditAndHealthState() {
	paths := m.handle.Paths()
	m.auditLogPath = paths.ProfileAuditLogPath(m.handle.Name())
	m.auditErr = ""
	lines, err := dlp.ReadBoundedTailLines(m.auditLogPath, 50, 1<<20)
	if err != nil {
		m.auditLines = nil
		if !os.IsNotExist(err) {
			m.auditErr = err.Error()
		}
	} else {
		m.auditLines = lines
	}
	m.healthReport = doctor.RunProfileHealthChecks(m.ctx, paths, m.handle.Name(), m.catalog, m.skillLoadErrs)
}

func (m *DashboardModel) applyMemoryFilter() {
	q := strings.ToLower(strings.TrimSpace(m.filterQuery))
	if q == "" {
		m.filteredMemories = slices.Clone(m.memories)
	} else {
		out := make([]storage.Learning, 0, len(m.memories))
		for _, l := range m.memories {
			if matchesMemoryFilter(l, q) {
				out = append(out, l)
			}
		}
		m.filteredMemories = out
	}
	if m.memCursor >= len(m.filteredMemories) && len(m.filteredMemories) > 0 {
		m.memCursor = len(m.filteredMemories) - 1
	} else if len(m.filteredMemories) == 0 {
		m.memCursor = 0
	}
}

func matchesMemoryFilter(l storage.Learning, q string) bool {
	if strings.Contains(strings.ToLower(l.LearningID), q) ||
		strings.Contains(strings.ToLower(l.Title), q) ||
		strings.Contains(strings.ToLower(l.Content), q) ||
		strings.Contains(strings.ToLower(l.Kind), q) ||
		strings.Contains(strings.ToLower(l.Scope), q) {
		return true
	}
	for _, tag := range l.Tags {
		if strings.Contains(strings.ToLower(tag), q) {
			return true
		}
	}
	return false
}

func (m DashboardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case editorFinishedMsg:
		if msg.err != nil {
			m.statusMsg = "Editor error: " + msg.err.Error()
		} else {
			m.statusMsg = "Reloaded override after editor exit."
		}
		m.Refresh()
		return m, nil

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			m.done = true
			return m, tea.Quit
		}

		// Quarantine lock: strictly read-only Overview; block tabs and all mutations.
		if m.handle != nil && m.handle.IsQuarantined() {
			m.activeTab = TabOverview
			switch msg.String() {
			case "q":
				m.done = true
				return m, tea.Quit
			case "R":
				m.Refresh()
				m.statusMsg = "Refreshed quarantined overview."
			default:
				m.statusMsg = "Quarantined: locked to read-only Overview."
			}
			return m, nil
		}

		// Modal confirmation takes exclusive control until y or N/esc/enter.
		if m.confirm != nil {
			return m.handleConfirmKey(msg)
		}

		// Interactive text filter input in Memories tab.
		if m.activeTab == TabMemories && m.filterActive {
			return m.handleFilterKey(msg)
		}

		switch msg.String() {
		case "q":
			m.done = true
			return m, tea.Quit
		case "R":
			m.Refresh()
			m.statusMsg = "Refreshed."
			return m, nil
		case "1":
			m.activeTab = TabOverview
			m.detailScroll = 0
			return m, nil
		case "2":
			m.activeTab = TabMemories
			m.detailScroll = 0
			return m, nil
		case "3":
			m.activeTab = TabSkills
			m.detailScroll = 0
			return m, nil
		case "4":
			m.activeTab = TabOverride
			m.detailScroll = 0
			return m, nil
		case "5":
			m.activeTab = TabDream
			m.detailScroll = 0
			return m, nil
		case "6":
			m.activeTab = TabAudit
			m.detailScroll = 0
			return m, nil
		case "tab":
			m.activeTab = (m.activeTab + 1) % 6
			m.detailScroll = 0
			return m, nil
		case "shift+tab":
			m.activeTab = (m.activeTab + 5) % 6
			m.detailScroll = 0
			return m, nil
		case "J", "pgdown", "ctrl+d":
			m.detailScroll += 3
			return m, nil
		case "K", "pgup", "ctrl+u":
			m.detailScroll = max(0, m.detailScroll-3)
			return m, nil
		}

		return m.handleTabKey(msg)
	}
	return m, nil
}

func (m DashboardModel) handleConfirmKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y":
		c := m.confirm
		m.confirm = nil
		switch c.Kind {
		case "forget":
			if m.store == nil {
				m.statusMsg = "Error: database not available."
				return m, nil
			}
			if err := m.store.DeleteLearningForRepo(m.ctx, c.Target, m.repo.RepoID); err != nil {
				m.statusMsg = "Error: " + err.Error()
			} else {
				m.statusMsg = "Forgotten " + c.Target
				m.memInspect = false
				m.detailScroll = 0
				m.refreshDBAndCompile()
			}
		case "approve":
			if m.store == nil {
				m.statusMsg = "Error: database not available."
				return m, nil
			}
			var found *dream.PromotionProposal
			for i := range m.proposals {
				if m.proposals[i].ProposalID == c.Target {
					found = &m.proposals[i]
					break
				}
			}
			if found == nil {
				m.statusMsg = "Error: proposal no longer pending."
				return m, nil
			}
			if err := dream.ApplyPromotion(m.ctx, m.handle, m.store, *found); err != nil {
				m.statusMsg = "Error: " + err.Error()
			} else {
				m.statusMsg = "Approved & patched: " + found.TargetSkillPath
				m.detailScroll = 0
				m.Refresh()
			}
		case "reject":
			if m.store == nil {
				m.statusMsg = "Error: database not available."
				return m, nil
			}
			if err := dream.RejectProposal(m.ctx, m.store, c.Target); err != nil {
				m.statusMsg = "Error: " + err.Error()
			} else {
				m.statusMsg = "Rejected " + c.Target
				m.detailScroll = 0
				m.refreshDBAndCompile()
			}
		}
		return m, nil

	case "n", "N", "esc", "enter":
		m.confirm = nil
		m.statusMsg = "Cancelled."
		return m, nil
	default:
		return m, nil
	}
}

func (m DashboardModel) handleFilterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		m.filterActive = false
		return m, nil
	case tea.KeyEsc:
		m.filterActive = false
		m.filterQuery = ""
		m.detailScroll = 0
		m.applyMemoryFilter()
		return m, nil
	case tea.KeyBackspace:
		if len(m.filterQuery) > 0 {
			_, size := utf8.DecodeLastRuneInString(m.filterQuery)
			m.filterQuery = m.filterQuery[:len(m.filterQuery)-size]
			m.detailScroll = 0
			m.applyMemoryFilter()
		}
		return m, nil
	case tea.KeySpace:
		m.filterQuery += " "
		m.detailScroll = 0
		m.applyMemoryFilter()
		return m, nil
	case tea.KeyRunes:
		sanitized := dlp.SanitizeTerminalLine(string(msg.Runes))
		if sanitized != "" {
			m.filterQuery += sanitized
			m.detailScroll = 0
			m.applyMemoryFilter()
		}
		return m, nil
	}
	return m, nil
}

func (m DashboardModel) handleTabKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch m.activeTab {
	case TabMemories:
		switch key {
		case "j", "down":
			if m.memCursor+1 < len(m.filteredMemories) {
				m.memCursor++
				m.detailScroll = 0
			}
		case "k", "up":
			if m.memCursor > 0 {
				m.memCursor--
				m.detailScroll = 0
			}
		case "/":
			m.filterActive = true
		case "esc":
			if m.memInspect {
				m.memInspect = false
				m.detailScroll = 0
			} else if m.filterQuery != "" {
				m.filterQuery = ""
				m.detailScroll = 0
				m.applyMemoryFilter()
			}
		case "enter":
			if len(m.filteredMemories) > 0 {
				m.memInspect = !m.memInspect
				m.detailScroll = 0
			}
		case "p":
			if len(m.filteredMemories) == 0 || m.store == nil {
				return m, nil
			}
			sel := m.filteredMemories[m.memCursor]
			selID := sel.LearningID
			nextPin := !sel.Pinned
			if err := m.store.SetPinned(m.ctx, selID, m.repo.RepoID, nextPin); err != nil {
				m.statusMsg = "Error: " + err.Error()
			} else {
				if nextPin {
					m.statusMsg = "Pinned " + selID
				} else {
					m.statusMsg = "Unpinned " + selID
				}
				m.refreshDBAndCompile()
				for i, item := range m.filteredMemories {
					if item.LearningID == selID {
						m.memCursor = i
						break
					}
				}
			}
		case "f":
			if len(m.filteredMemories) == 0 || m.store == nil {
				return m, nil
			}
			sel := m.filteredMemories[m.memCursor]
			m.confirm = &confirmModal{
				Kind:   "forget",
				Target: sel.LearningID,
				Prompt: fmt.Sprintf("Forget learning [%s] %q? [y/N]", dlp.SanitizeTerminalLine(sel.LearningID), dlp.SanitizeTerminalLine(sel.Title)),
			}
		}

	case TabSkills:
		switch key {
		case "j", "down":
			if m.skillCursor+1 < len(m.skillItems) {
				m.skillCursor++
				m.detailScroll = 0
			}
		case "k", "up":
			if m.skillCursor > 0 {
				m.skillCursor--
				m.detailScroll = 0
			}
		case "v":
			m.skillPreviewL2 = !m.skillPreviewL2
			m.detailScroll = 0
		case " ":
			if len(m.skillItems) == 0 {
				return m, nil
			}
			it := m.skillItems[m.skillCursor]
			id := it.Skill.Meta.ID
			if it.Skill.Meta.Locked {
				m.statusMsg = fmt.Sprintf("Skill %q is locked and cannot be disabled", id)
				return m, nil
			}
			paths := m.handle.Paths()
			pc, err := config.LoadProfile(paths, m.handle.Name())
			if err != nil {
				pc = m.handle.Config()
			}
			var msg string
			if it.Active {
				pc.Skills.Disable = addUniqueString(pc.Skills.Disable, id)
				pc.Skills.Enable = removeStringItem(pc.Skills.Enable, id)
				msg = fmt.Sprintf("Disabled skill %q for profile %q", id, pc.Name)
			} else {
				pc.Skills.Enable = addUniqueString(pc.Skills.Enable, id)
				pc.Skills.Disable = removeStringItem(pc.Skills.Disable, id)
				msg = fmt.Sprintf("Enabled skill %q for profile %q", id, pc.Name)
			}
			if err := config.SaveProfile(paths, pc); err != nil {
				m.statusMsg = "Error saving skill toggle: " + err.Error()
				return m, nil
			}
			m.Refresh()
			for idx, si := range m.skillItems {
				if si.Skill.Meta.ID == id {
					m.skillCursor = idx
					break
				}
			}
			m.statusMsg = msg
		}

	case TabOverride:
		if key == "e" {
			ovFile, err := m.handle.OverrideFileForRepo(m.repo)
			if err != nil {
				m.statusMsg = "Error: " + err.Error()
				return m, nil
			}
			cmd, err := profile.BuildEditorCommand(m.ctx, os.Getenv("EDITOR"), ovFile)
			if err != nil {
				m.statusMsg = "Error: " + err.Error()
				return m, nil
			}
			if _, err := profile.PrepareOverrideFile(m.handle, m.repo); err != nil {
				m.statusMsg = "Error: " + err.Error()
				return m, nil
			}
			return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
				return editorFinishedMsg{err: err}
			})
		}

	case TabDream:
		switch key {
		case "j", "down":
			if m.propCursor+1 < len(m.proposals) {
				m.propCursor++
				m.detailScroll = 0
			}
		case "k", "up":
			if m.propCursor > 0 {
				m.propCursor--
				m.detailScroll = 0
			}
		case "a":
			if len(m.proposals) == 0 || m.store == nil {
				return m, nil
			}
			prop := m.proposals[m.propCursor]
			m.confirm = &confirmModal{
				Kind:   "approve",
				Target: prop.ProposalID,
				Prompt: fmt.Sprintf("Approve & patch %s (%s)? [y/N]", dlp.SanitizeTerminalLine(prop.TargetSkillPath), dlp.SanitizeTerminalLine(prop.ProposalID)),
			}
		case "r":
			if len(m.proposals) == 0 || m.store == nil {
				return m, nil
			}
			prop := m.proposals[m.propCursor]
			m.confirm = &confirmModal{
				Kind:   "reject",
				Target: prop.ProposalID,
				Prompt: fmt.Sprintf("Reject promotion proposal %s? [y/N]", dlp.SanitizeTerminalLine(prop.ProposalID)),
			}
		case "s":
			if len(m.proposals) == 0 {
				return m, nil
			}
			prop := m.proposals[m.propCursor]
			if m.propCursor+1 < len(m.proposals) {
				m.propCursor++
			} else {
				m.propCursor = 0
			}
			m.detailScroll = 0
			m.statusMsg = "Skipped " + prop.ProposalID
		}
	}
	return m, nil
}

func (m DashboardModel) effectiveSize() (int, int) {
	w := m.width
	if w <= 0 {
		w = 100
	}
	h := m.height
	if h <= 0 {
		h = 32
	}
	return w, h
}

func truncateRunes(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxWidth {
		return s
	}
	if maxWidth <= 3 {
		return string(runes[:maxWidth])
	}
	return string(runes[:maxWidth-3]) + "..."
}

func windowRange(cursor, total, maxShow int) (int, int) {
	if total <= 0 || maxShow <= 0 {
		return 0, 0
	}
	if total <= maxShow {
		return 0, total
	}
	start := 0
	if cursor >= maxShow {
		start = cursor - maxShow + 1
	}
	if start+maxShow > total {
		start = total - maxShow
	}
	return start, start + maxShow
}

func clipLinesWindow(text string, maxLines, scroll, maxWidth int) ([]string, int, int, int) {
	rawLines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(rawLines) == 1 && rawLines[0] == "" {
		rawLines = nil
	}
	wrapped := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if maxWidth > 0 && utf8.RuneCountInString(line) > maxWidth {
			wrapped = append(wrapped, truncateRunes(line, maxWidth))
		} else {
			wrapped = append(wrapped, line)
		}
	}
	total := len(wrapped)
	if total == 0 || maxLines <= 0 {
		return nil, 0, 0, total
	}
	start := scroll
	if start < 0 {
		start = 0
	}
	if start > max(0, total-maxLines) {
		start = max(0, total-maxLines)
	}
	end := min(total, start+maxLines)
	return wrapped[start:end], start, end, total
}

func (m DashboardModel) View() string {
	cleanLine := dlp.SanitizeTerminalLine
	cleanText := dlp.SanitizeTerminalText
	w, h := m.effectiveSize()
	quarantined := m.handle != nil && m.handle.IsQuarantined()

	headerStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("63")).MaxWidth(w)
	activeTabStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("230")).Background(lipgloss.Color("63")).Padding(0, 1)
	inactiveTabStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("245")).Padding(0, 1)
	lockedTabStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("239")).Padding(0, 1)
	warnStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("196")).MaxWidth(w)
	okStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("42"))
	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).MaxWidth(w)
	boxWidth := max(20, w-2)
	boxStyle := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("240")).Padding(0, 1).MaxWidth(boxWidth)

	var topLines []string
	profileLabel := "unknown"
	if m.handle != nil {
		profileLabel = cleanLine(m.handle.Name())
	}
	topLines = append(topLines, headerStyle.Render(truncateRunes(
		fmt.Sprintf("bbstack dashboard  |  profile=%s  |  repo=%s (%s)", profileLabel, cleanLine(m.repo.DisplayName), cleanLine(m.repo.RepoID)),
		w,
	)))

	// Tab bar
	var tabs []string
	for i, title := range tabTitles {
		tab := DashboardTab(i)
		if quarantined && tab != TabOverview {
			tabs = append(tabs, lockedTabStyle.Render(title+" [locked]"))
			continue
		}
		if tab == m.activeTab {
			tabs = append(tabs, activeTabStyle.Render(title))
		} else {
			tabs = append(tabs, inactiveTabStyle.Render(title))
		}
	}
	tabBar := lipgloss.NewStyle().MaxWidth(w).Render(strings.Join(tabs, " "))
	topLines = append(topLines, strings.Split(tabBar, "\n")...)

	if quarantined {
		topLines = append(topLines, warnStyle.Render(truncateRunes(
			fmt.Sprintf("QUARANTINE LOCK: Read-only Overview (%s) — DB, overrides, audit logs, git status & tabs disabled.", cleanLine(m.handle.Reason())),
			w,
		)))
	}
	topLines = append(topLines, "")

	if m.confirm != nil {
		modalWidth := max(24, w-2)
		modalStyle := lipgloss.NewStyle().Bold(true).Border(lipgloss.DoubleBorder()).BorderForeground(lipgloss.Color("196")).Padding(1, 2).Width(modalWidth)
		var modalSB strings.Builder
		modalSB.WriteString(strings.Join(topLines, "\n"))
		modalSB.WriteString("\n")
		modalSB.WriteString(modalStyle.Render(cleanLine(m.confirm.Prompt)))
		modalSB.WriteString("\n\n")
		modalSB.WriteString(dimStyle.Render("[y] Confirm   [N / Esc / Enter] Cancel   [Ctrl+C] Quit"))
		return modalSB.String()
	}

	var bottomLines []string
	if m.errMsg != "" {
		bottomLines = append(bottomLines, warnStyle.Render(truncateRunes("Error: "+cleanLine(m.errMsg), w)))
	}
	if m.statusMsg != "" {
		bottomLines = append(bottomLines, dimStyle.Render(truncateRunes("Status: "+cleanLine(m.statusMsg), w)))
	}
	bottomLines = append(bottomLines, "", dimStyle.Render(truncateRunes(m.helpBar(quarantined), w)))

	bodyBudget := max(6, h-len(topLines)-len(bottomLines))

	var body string
	switch m.activeTab {
	case TabOverview:
		body = m.renderOverview(cleanLine, okStyle, warnStyle, dimStyle, w, bodyBudget)
	case TabMemories:
		body = m.renderMemories(cleanLine, cleanText, dimStyle, boxStyle, w, bodyBudget)
	case TabSkills:
		body = m.renderSkills(cleanLine, cleanText, okStyle, warnStyle, dimStyle, w, bodyBudget)
	case TabOverride:
		body = m.renderOverride(cleanLine, cleanText, warnStyle, dimStyle, boxStyle, w, bodyBudget)
	case TabDream:
		body = m.renderDream(cleanLine, cleanText, okStyle, dimStyle, boxStyle, w, bodyBudget)
	case TabAudit:
		body = m.renderAudit(cleanLine, okStyle, warnStyle, dimStyle, w, bodyBudget)
	}

	bodyLines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	if len(bodyLines) > bodyBudget {
		bodyLines = append(bodyLines[:max(1, bodyBudget-1)], dimStyle.Render(fmt.Sprintf("... (%d more lines; resize terminal or scroll J/K)", len(bodyLines)-(bodyBudget-1))))
	}

	var out strings.Builder
	out.WriteString(strings.Join(topLines, "\n"))
	out.WriteString("\n")
	out.WriteString(strings.Join(bodyLines, "\n"))
	out.WriteString("\n")
	out.WriteString(strings.Join(bottomLines, "\n"))
	return out.String()
}

func (m DashboardModel) renderOverview(cleanLine func(string) string, okStyle, warnStyle, dimStyle lipgloss.Style, w, budget int) string {
	var lines []string
	if m.handle != nil {
		status := okStyle.Render("ACTIVE")
		if m.handle.IsQuarantined() {
			status = warnStyle.Render("QUARANTINED")
		}
		lines = append(lines, truncateRunes(fmt.Sprintf("Profile:     %s (isolation=%s, status=%s, reason=%s)",
			cleanLine(m.handle.Name()), cleanLine(m.handle.Config().Isolation), status, cleanLine(m.handle.Reason())), w+20))
	}
	lines = append(lines, truncateRunes(fmt.Sprintf("Repository:  %s (%s)", cleanLine(m.repo.DisplayName), cleanLine(m.repo.RepoID)), w))
	if m.repo.CanonicalRemote != "" {
		lines = append(lines, truncateRunes(fmt.Sprintf("Remote:      %s", cleanLine(m.repo.CanonicalRemote)), w))
	}
	lines = append(lines, truncateRunes(fmt.Sprintf("Root Path:   %s", cleanLine(m.repo.RootPath)), w))

	langs := "none"
	if len(m.stack.Languages) > 0 {
		langs = cleanLine(strings.Join(m.stack.Languages, ", "))
	}
	manifests := "none"
	if len(m.stack.Manifests) > 0 {
		manifests = cleanLine(strings.Join(m.stack.Manifests, ", "))
	}
	lines = append(lines, truncateRunes(fmt.Sprintf("Stack:       languages=[%s]  manifests=[%s]  deps=%d",
		langs, manifests, len(m.stack.Dependencies)), w))

	if len(m.repo.NativeFiles) > 0 {
		lines = append(lines, truncateRunes(fmt.Sprintf("Native Docs: %s", cleanLine(strings.Join(m.repo.NativeFiles, ", "))), w))
	}

	lines = append(lines, "", "Token Budget Breakdown (compiler.Compile):")
	pct := 0
	if m.compileRes.BudgetLimit > 0 {
		pct = (m.compileRes.BudgetUsed * 100) / m.compileRes.BudgetLimit
	}
	lines = append(lines, truncateRunes(fmt.Sprintf("  Used: %d / %d tokens (%d%%)", m.compileRes.BudgetUsed, m.compileRes.BudgetLimit, pct), w))

	remaining := max(2, budget-len(lines)-2)
	if len(m.compileRes.IncludedItems) > 0 {
		lines = append(lines, "  Included:")
		shown := 0
		for _, it := range m.compileRes.IncludedItems {
			if shown >= remaining {
				lines = append(lines, dimStyle.Render(fmt.Sprintf("    ... (%d more included items)", len(m.compileRes.IncludedItems)-shown)))
				break
			}
			lines = append(lines, truncateRunes(fmt.Sprintf("    - [%-8s] %-24s %4d tok (%s)",
				cleanLine(it.Layer), cleanLine(it.ID), it.Tokens, cleanLine(it.Reason)), w))
			shown++
		}
	}
	if len(m.compileRes.OmittedItems) > 0 && len(lines) < budget-2 {
		lines = append(lines, "  Omitted:")
		for i, it := range m.compileRes.OmittedItems {
			if len(lines) >= budget-2 {
				lines = append(lines, dimStyle.Render(fmt.Sprintf("    ... (%d more omitted items)", len(m.compileRes.OmittedItems)-i)))
				break
			}
			lines = append(lines, truncateRunes(fmt.Sprintf("    - [%-8s] %-24s %4d tok (%s)",
				cleanLine(it.Layer), cleanLine(it.ID), it.Tokens, cleanLine(it.Reason)), w))
		}
	}
	if m.handle != nil && !m.handle.IsQuarantined() && m.store == nil {
		lines = append(lines, "", dimStyle.Render("Note: memory.db has not been created for this profile yet."))
	}
	return strings.Join(lines, "\n")
}

func (m DashboardModel) renderMemories(cleanLine, cleanText func(string) string, dimStyle, boxStyle lipgloss.Style, w, budget int) string {
	var sb strings.Builder
	filterLabel := cleanLine(m.filterQuery)
	if m.filterActive {
		sb.WriteString(truncateRunes(fmt.Sprintf("Filter: /%s_", filterLabel), w) + "\n\n")
	} else if m.filterQuery != "" {
		sb.WriteString(truncateRunes(fmt.Sprintf("Filter: /%s (press [/] to edit, [esc] to clear)", filterLabel), w) + "\n\n")
	} else {
		sb.WriteString(dimStyle.Render("Press [/] to filter memories") + "\n\n")
	}

	if m.store == nil {
		sb.WriteString("No memories yet (memory.db does not exist for this profile).\n")
		return sb.String()
	}
	if len(m.filteredMemories) == 0 {
		sb.WriteString("No matching memories for this repository/profile.\n")
		return sb.String()
	}

	listBudget := max(3, budget-4)
	inspectBudget := 0
	if m.memInspect {
		inspectBudget = max(6, budget/2)
		listBudget = max(3, budget-inspectBudget-4)
	}
	start, end := windowRange(m.memCursor, len(m.filteredMemories), listBudget)

	for i := start; i < end; i++ {
		l := m.filteredMemories[i]
		cursor := "  "
		if i == m.memCursor {
			cursor = "> "
		}
		pinMark := " "
		if l.Pinned {
			pinMark = "*"
		}
		row := fmt.Sprintf("%s[%s] %s (%3.0f | %-12s | %-7s) %s",
			cursor, cleanLine(l.LearningID), pinMark, l.Score, cleanLine(l.Kind), cleanLine(l.Scope), cleanLine(l.Title))
		sb.WriteString(truncateRunes(row, w) + "\n")
	}
	capHint := ""
	if len(m.memories) == 200 {
		capHint = " (capped at 200; use / to filter or bbstack memory list --limit 500)"
	}
	sb.WriteString("\n" + truncateRunes(fmt.Sprintf("Showing %d-%d of %d memories%s", start+1, end, len(m.filteredMemories), capHint), w) + "\n")

	if m.memInspect && m.memCursor < len(m.filteredMemories) {
		sel := m.filteredMemories[m.memCursor]
		var det strings.Builder
		fmt.Fprintf(&det, "ID: %s  Status: %s  Pinned: %v  Score: %.1f  Conf: %.2f\n",
			cleanLine(sel.LearningID), cleanLine(sel.Status), sel.Pinned, sel.Score, sel.Confidence)
		fmt.Fprintf(&det, "Scope: %s  RepoID: %s  Evidence: +%d / -%d\n",
			cleanLine(sel.Scope), cleanLine(sel.RepoID), sel.PositiveEvidence, sel.NegativeEvidence)
		if len(sel.Tags) > 0 {
			tags := make([]string, len(sel.Tags))
			for i, t := range sel.Tags {
				tags[i] = cleanLine(t)
			}
			fmt.Fprintf(&det, "Tags: %s\n", strings.Join(tags, ", "))
		}
		fmt.Fprintf(&det, "\n%s", cleanText(sel.Content))

		innerMaxWidth := max(20, w-6)
		clipped, sIdx, eIdx, total := clipLinesWindow(det.String(), max(2, inspectBudget-3), m.detailScroll, innerMaxWidth)
		content := strings.Join(clipped, "\n")
		if total > len(clipped) {
			content += fmt.Sprintf("\n[lines %d-%d/%d, J/K to scroll]", sIdx+1, eIdx, total)
		}
		sb.WriteString("\n" + boxStyle.Render(content))
	}
	return sb.String()
}

func (m DashboardModel) renderSkills(cleanLine, cleanText func(string) string, okStyle, warnStyle, dimStyle lipgloss.Style, w, budget int) string {
	var sb strings.Builder
	activeCount := 0
	for _, it := range m.skillItems {
		if it.Active {
			activeCount++
		}
	}
	lintStatus := okStyle.Render(fmt.Sprintf("Lint OK (%d active / %d catalog skills, 0 warnings)", activeCount, len(m.skillItems)))
	if len(m.skillLoadErrs) > 0 || len(m.skillLintWarnings) > 0 {
		lintStatus = warnStyle.Render(fmt.Sprintf("Lint: %d load error(s), %d warning(s)", len(m.skillLoadErrs), len(m.skillLintWarnings)))
	}
	sb.WriteString(truncateRunes(lintStatus, w+20) + "\n")
	lintUsed := 2
	for i, le := range m.skillLoadErrs {
		if i >= 2 {
			sb.WriteString(dimStyle.Render(fmt.Sprintf("  ... (%d more load errors)", len(m.skillLoadErrs)-i)) + "\n")
			lintUsed++
			break
		}
		sb.WriteString(truncateRunes("  [ERR]  "+cleanLine(le.Error()), w) + "\n")
		lintUsed++
	}
	for i, warn := range m.skillLintWarnings {
		if i >= 2 {
			sb.WriteString(dimStyle.Render(fmt.Sprintf("  ... (%d more warnings)", len(m.skillLintWarnings)-i)) + "\n")
			lintUsed++
			break
		}
		sb.WriteString(truncateRunes("  [WARN] "+cleanLine(warn), w) + "\n")
		lintUsed++
	}
	sb.WriteString("\n")

	if len(m.skillItems) == 0 {
		sb.WriteString("No skills loaded.\n")
		return sb.String()
	}

	avail := max(6, budget-lintUsed)
	listMax := min(len(m.skillItems), max(3, avail/2))
	previewMax := max(3, avail-listMax-3)

	start, end := windowRange(m.skillCursor, len(m.skillItems), listMax)
	for i := start; i < end; i++ {
		it := m.skillItems[i]
		cursor := "  "
		if i == m.skillCursor {
			cursor = "> "
		}
		box := "[ ]"
		if it.Active {
			box = "[x]"
		}
		locked := ""
		if it.Skill.Meta.Locked {
			locked = " [LOCKED]"
		}
		reasons := "unmatched"
		if !it.Active {
			reasons = "inactive"
		} else if len(it.Reasons) > 0 {
			reasons = cleanLine(strings.Join(it.Reasons, ", "))
		}
		row := fmt.Sprintf("%s%s %-22s score=%5.1f  layer=%-7s prio=%3d%s  (%s)",
			cursor, box, cleanLine(it.Skill.Meta.ID), it.Score, cleanLine(it.Skill.Layer), it.Skill.Meta.Priority, locked, reasons)
		sb.WriteString(truncateRunes(row, w) + "\n")
	}
	if len(m.skillItems) > listMax {
		sb.WriteString(dimStyle.Render(fmt.Sprintf("Showing %d-%d of %d skills", start+1, end, len(m.skillItems))) + "\n")
		previewMax = max(2, previewMax-1)
	}

	if m.skillCursor < len(m.skillItems) {
		sel := m.skillItems[m.skillCursor].Skill
		mode := "L1 Summary"
		body := sel.L1Summary
		if m.skillPreviewL2 {
			mode = "L2 Full Body"
			body = sel.L2Body
		}
		sb.WriteString("\n" + dimStyle.Render(truncateRunes(fmt.Sprintf("--- %s (%s) [v toggle L1/L2, J/K scroll] ---", cleanLine(sel.Meta.ID), mode), w)) + "\n")
		if sel.SourcePath != "" {
			sb.WriteString(dimStyle.Render(truncateRunes("Source: "+cleanLine(sel.SourcePath), w)) + "\n")
			previewMax = max(2, previewMax-1)
		}
		clipped, sIdx, eIdx, total := clipLinesWindow(cleanText(strings.TrimSpace(body)), previewMax, m.detailScroll, w)
		sb.WriteString(strings.Join(clipped, "\n"))
		if total > len(clipped) {
			sb.WriteString("\n" + dimStyle.Render(fmt.Sprintf("[lines %d-%d/%d]", sIdx+1, eIdx, total)))
		}
	}
	return sb.String()
}

func (m DashboardModel) renderOverride(cleanLine, cleanText func(string) string, warnStyle, dimStyle, boxStyle lipgloss.Style, w, budget int) string {
	var sb strings.Builder
	sb.WriteString(truncateRunes(fmt.Sprintf("Override Path: %s", cleanLine(m.overridePath)), w) + "\n")
	if m.overrideErr != "" {
		sb.WriteString("\n" + warnStyle.Render(truncateRunes("Override error: "+cleanLine(m.overrideErr), w)))
		return sb.String()
	}
	if !m.overrideExists {
		sb.WriteString("\n" + dimStyle.Render("No external override file exists yet for this repo. Press [e] to create & edit in $EDITOR."))
		return sb.String()
	}
	innerMaxWidth := max(20, w-6)
	maxBoxLines := max(3, budget-5)
	clipped, sIdx, eIdx, total := clipLinesWindow(cleanText(strings.TrimSpace(m.overridePreview)), maxBoxLines, m.detailScroll, innerMaxWidth)
	content := strings.Join(clipped, "\n")
	if total > len(clipped) {
		content += fmt.Sprintf("\n[lines %d-%d/%d, J/K to scroll]", sIdx+1, eIdx, total)
	}
	sb.WriteString("\n" + boxStyle.Render(content))
	return sb.String()
}

func (m DashboardModel) renderDream(cleanLine, cleanText func(string) string, okStyle, dimStyle, boxStyle lipgloss.Style, w, budget int) string {
	var sb strings.Builder
	sb.WriteString("Pending Promotion Proposals:\n")
	used := 1
	if m.store == nil {
		sb.WriteString("  " + dimStyle.Render("No Dream data yet (memory.db does not exist for this profile).") + "\n")
		used++
	} else if len(m.proposals) == 0 {
		sb.WriteString("  " + okStyle.Render("No pending promotion proposals.") + "\n")
		used++
	} else {
		listMax := min(len(m.proposals), max(2, budget/4))
		start, end := windowRange(m.propCursor, len(m.proposals), listMax)
		for i := start; i < end; i++ {
			p := m.proposals[i]
			cursor := "  "
			if i == m.propCursor {
				cursor = "> "
			}
			row := fmt.Sprintf("%s[%s] -> %s (%s)",
				cursor, cleanLine(p.ProposalID), cleanLine(filepath.Base(filepath.Dir(p.TargetSkillPath))+"/"+filepath.Base(p.TargetSkillPath)), cleanLine(p.Rationale))
			sb.WriteString(truncateRunes(row, w) + "\n")
			used++
		}
		if m.propCursor < len(m.proposals) {
			prop := m.proposals[m.propCursor]
			var diffBox strings.Builder
			fmt.Fprintf(&diffBox, "Proposal:  %s\nTarget:    %s\nRationale: %s\n\n%s",
				cleanLine(prop.ProposalID), cleanLine(prop.TargetSkillPath), cleanLine(prop.Rationale), cleanText(prop.ProposedDiff))
			innerMaxWidth := max(20, w-6)
			diffBudget := max(4, budget-used-min(len(m.dreamRuns)+2, 5)-3)
			clipped, sIdx, eIdx, total := clipLinesWindow(diffBox.String(), diffBudget, m.detailScroll, innerMaxWidth)
			content := strings.Join(clipped, "\n")
			if total > len(clipped) {
				content += fmt.Sprintf("\n[lines %d-%d/%d, J/K to scroll]", sIdx+1, eIdx, total)
			}
			renderedBox := boxStyle.Render(content)
			sb.WriteString("\n" + renderedBox + "\n")
			used += strings.Count(renderedBox, "\n") + 2
		}
	}

	sb.WriteString("\nRecent Dream Runs:\n")
	used += 2
	if len(m.dreamRuns) == 0 {
		sb.WriteString("  " + dimStyle.Render("No Dream runs recorded.") + "\n")
	} else {
		rem := max(1, budget-used)
		for i, r := range m.dreamRuns {
			if i >= rem {
				sb.WriteString(dimStyle.Render(fmt.Sprintf("  ... (%d more runs)", len(m.dreamRuns)-i)) + "\n")
				break
			}
			row := fmt.Sprintf("  %s | %s | %-9s | %-12s | sess=%d +%d ~%d | $%.4f",
				cleanLine(r.RunID), cleanLine(r.StartedAt), cleanLine(r.Status), cleanLine(r.ProviderUsed),
				r.SessionsIngested, r.LearningsCreated, r.LearningsMerged, r.EstimatedCostUSD)
			sb.WriteString(truncateRunes(row, w) + "\n")
		}
	}
	return sb.String()
}

func (m DashboardModel) renderAudit(cleanLine func(string) string, okStyle, warnStyle, dimStyle lipgloss.Style, w, budget int) string {
	var sb strings.Builder
	sb.WriteString("Profile Health Checks (single-profile scoped):\n")
	used := 1
	for _, it := range m.healthReport.Items {
		tag := "[" + cleanLine(it.Status) + "]"
		switch it.Status {
		case "OK":
			tag = okStyle.Render(tag)
		case "WARN", "FAIL":
			tag = warnStyle.Render(tag)
		}
		line := fmt.Sprintf("  %s %s", tag, truncateRunes(cleanLine(it.Detail), max(10, w-10)))
		sb.WriteString(line + "\n")
		used++
	}

	sb.WriteString("\n" + truncateRunes(fmt.Sprintf("Audit Log (%s):", cleanLine(m.auditLogPath)), w) + "\n")
	used += 2
	if m.auditErr != "" {
		sb.WriteString("  " + warnStyle.Render(truncateRunes("Error reading audit log: "+cleanLine(m.auditErr), w)) + "\n")
	} else if len(m.auditLines) == 0 {
		sb.WriteString("  " + dimStyle.Render("No audit events recorded for this profile.") + "\n")
	} else {
		logBudget := max(2, budget-used-1)
		total := len(m.auditLines)
		start := max(0, total-logBudget-m.detailScroll)
		end := min(total, start+logBudget)
		for i := start; i < end; i++ {
			sb.WriteString("  " + truncateRunes(cleanLine(m.auditLines[i]), max(10, w-2)) + "\n")
		}
		if total > logBudget {
			sb.WriteString(dimStyle.Render(fmt.Sprintf("  [audit lines %d-%d of %d, J/K to scroll]", start+1, end, total)) + "\n")
		}
	}
	return sb.String()
}

func (m DashboardModel) helpBar(quarantined bool) string {
	if quarantined {
		return "[R] Refresh   [q] Quit   (Quarantine lock: tabs & mutations disabled)"
	}
	base := "[1-6] Tab   [Tab/Shift+Tab] Next/Prev   [R] Refresh   [q] Quit"
	switch m.activeTab {
	case TabMemories:
		return "[j/k] Move   [/] Filter   [enter] Inspect   [J/K] Scroll   [p] Pin/Unpin   [f] Forget   |  " + base
	case TabSkills:
		return "[j/k] Move   [space] Enable/Disable   [v] Toggle L1/L2   [J/K] Scroll   |  " + base
	case TabOverride:
		return "[e] Edit in $EDITOR   [J/K] Scroll   |  " + base
	case TabDream:
		return "[j/k] Move   [a] Approve   [r] Reject   [s] Skip   [J/K] Scroll   |  " + base
	case TabAudit:
		return "[J/K] Scroll   |  " + base
	default:
		return base
	}
}

func addUniqueString(list []string, item string) []string {
	if slices.Contains(list, item) {
		return list
	}
	out := append(slices.Clone(list), item)
	slices.Sort(out)
	return out
}

func removeStringItem(list []string, item string) []string {
	var out []string
	for _, s := range list {
		if s != item {
			out = append(out, s)
		}
	}
	return out
}
