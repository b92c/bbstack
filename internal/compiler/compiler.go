package compiler

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/skills"
)

// MemorySnippet represents a ranked memory injected by Phase 2's storage/retrieval engine.
type MemorySnippet struct {
	LearningID string  `json:"learning_id"`
	Scope      string  `json:"scope"`
	Kind       string  `json:"kind"`
	Title      string  `json:"title"`
	Content    string  `json:"content"`
	Score      float64 `json:"score"`
	Pinned     bool    `json:"pinned"`
}

// TraceItem records a single unit included or omitted during compilation.
type TraceItem struct {
	Layer  string `json:"layer"`
	ID     string `json:"id"`
	Tokens int    `json:"tokens"`
	Reason string `json:"reason"`
}

// CompileRequest configures context compilation for a repository.
type CompileRequest struct {
	Handle            *profile.Handle
	Repo              repo.Identity
	Stack             repo.StackFingerprint
	Catalog           map[string]skills.Skill
	Memories          []MemorySnippet
	TaskHint          string
	TokenBudget       int
	IncludeNativeDocs bool // false for MCP (avoids duplicating AGENTS.md), true for export-prompt
}

// CompileResult holds the compiled markdown and full explainability metadata.
type CompileResult struct {
	Profile       string               `json:"profile"`
	Quarantined   bool                 `json:"quarantined"`
	RepoID        string               `json:"repo_id"`
	RepoName      string               `json:"repo_name"`
	Stack         repo.StackFingerprint `json:"stack"`
	NativeFiles   []string             `json:"native_files,omitempty"`
	BudgetLimit   int                  `json:"budget_limit"`
	BudgetUsed    int                  `json:"budget_used"`
	Markdown      string               `json:"markdown"`
	IncludedItems []TraceItem          `json:"included_items"`
	OmittedItems  []TraceItem          `json:"omitted_items,omitempty"`
	SuggestedIDs  []string             `json:"suggested_skill_ids,omitempty"`
}

// Compile builds a progressive-disclosure L0/L1 context within the strict token budget.
func Compile(req CompileRequest) CompileResult {
	budget := req.TokenBudget
	if budget <= 0 {
		budget = req.Handle.Config().Context.BootstrapTokenBudget
		if budget <= 0 {
			budget = 2500
		}
	}

	res := CompileResult{
		Profile:     req.Handle.Name(),
		Quarantined: req.Handle.IsQuarantined(),
		RepoID:      req.Repo.RepoID,
		RepoName:    req.Repo.DisplayName,
		Stack:       req.Stack,
		NativeFiles: req.Repo.NativeFiles,
		BudgetLimit: budget,
	}

	var sb strings.Builder
	used := 0

	appendSection := func(layer, id, text, reason string) bool {
		t := skills.EstimateTokens(text)
		if used+t > budget {
			res.OmittedItems = append(res.OmittedItems, TraceItem{
				Layer:  layer,
				ID:     id,
				Tokens: t,
				Reason: "budget_exceeded",
			})
			return false
		}
		sb.WriteString(text)
		sb.WriteString("\n\n")
		used += t
		res.IncludedItems = append(res.IncludedItems, TraceItem{
			Layer:  layer,
			ID:     id,
			Tokens: t,
			Reason: reason,
		})
		return true
	}

	// 1. L0 Header & Manifest
	matches := skills.Route(req.Catalog, req.Stack, req.TaskHint, "")
	for _, m := range matches {
		res.SuggestedIDs = append(res.SuggestedIDs, m.Skill.Meta.ID)
	}

	l0 := buildL0Header(res.Profile, res.Quarantined, req.Handle.Reason(), req.Repo, req.Stack, matches)
	l0Tokens := skills.EstimateTokens(l0)
	sb.WriteString(l0)
	sb.WriteString("\n\n")
	used += l0Tokens
	res.IncludedItems = append(res.IncludedItems, TraceItem{
		Layer:  "L0",
		ID:     "manifest",
		Tokens: l0Tokens,
		Reason: "bootstrap_always",
	})

	// 2. Locked compliance/security skills (only from global layer, capped within TokenBudget)
	for _, m := range matches {
		if m.Skill.Meta.Locked && (m.Skill.Layer == "global" || m.Skill.Layer == "") {
			block := fmt.Sprintf("### [LOCKED] Skill: %s\n%s", m.Skill.Meta.ID, m.Skill.L1Summary)
			appendSection("locked", m.Skill.Meta.ID, block, "locked_compliance")
		}
	}

	// 3. External Repo Override (capped at 30% of budget)
	if !req.Handle.IsQuarantined() {
		if ovPath, err := req.Handle.OverrideFileForRepo(req.Repo); err == nil {
			if info, err := os.Lstat(ovPath); err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() {
				if raw, err := readBoundedFile(ovPath, 64<<10); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
					maxOvTokens := (budget * 30) / 100
					ovText := strings.TrimSpace(string(raw))
					if skills.EstimateTokens(ovText) > maxOvTokens {
						ovText = truncateChars(ovText, maxOvTokens*4) + "\n...[truncated override]"
					}
					appendSection("override", filepath.Base(ovPath), "## Repo Override\n"+ovText, "external_override")
				}
			}
		}
	}

	// 4. Native repo instructions (only when IncludeNativeDocs == true and NOT quarantined)
	if req.IncludeNativeDocs && !req.Handle.IsQuarantined() && len(req.Repo.NativeFiles) > 0 {
		realRoot := filepath.Clean(req.Repo.RootPath)
		if r, err := filepath.EvalSymlinks(realRoot); err == nil {
			realRoot = r
		}
		redactor := dlp.NewRedactor(req.Handle.Name(), req.Handle.Config().DLP, req.Handle.Paths().ProfileAuditLogPath(req.Handle.Name()))
		for _, nf := range req.Repo.NativeFiles {
			if filepath.Base(nf) != nf {
				continue
			}
			cand := filepath.Join(realRoot, nf)
			info, err := os.Lstat(cand)
			if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
				continue
			}
			if realCand, err := filepath.EvalSymlinks(cand); err != nil || !strings.HasPrefix(realCand, realRoot+string(filepath.Separator)) {
				continue
			}
			if raw, err := readBoundedFile(cand, 64<<10); err == nil {
				content := strings.TrimSpace(string(raw))
				if content != "" {
					san := redactor.Sanitize(content)
					if san.Blocked {
						continue
					}
					appendSection("native", nf, fmt.Sprintf("## Native %s\n%s", nf, truncateChars(san.Text, 1600)), "export_prompt_native")
				}
			}
		}
	}

	// 5. Dynamic Verified Memories (capped at 40% of remaining budget)
	if len(req.Memories) > 0 && used < budget {
		memCap := used + ((budget-used)*40)/100
		var memLines []string
		memLines = append(memLines, "## Relevant Engineering Memories")
		for _, mem := range req.Memories {
			entry := fmt.Sprintf("- **[%s | %s | score:%.0f]** (%s) %s: %s",
				mem.Kind, mem.Scope, mem.Score, mem.LearningID, mem.Title, mem.Content)
			candidate := strings.Join(append(memLines, entry), "\n")
			if used+skills.EstimateTokens(candidate) > memCap {
				res.OmittedItems = append(res.OmittedItems, TraceItem{
					Layer:  "memory",
					ID:     mem.LearningID,
					Tokens: skills.EstimateTokens(entry),
					Reason: "memory_budget_cap",
				})
				continue
			}
			memLines = append(memLines, entry)
			res.IncludedItems = append(res.IncludedItems, TraceItem{
				Layer:  "memory",
				ID:     mem.LearningID,
				Tokens: skills.EstimateTokens(entry),
				Reason: "ranked_memory",
			})
		}
		if len(memLines) > 1 {
			block := strings.Join(memLines, "\n")
			used += skills.EstimateTokens(block)
			sb.WriteString(block)
			sb.WriteString("\n\n")
		}
	}

	// 6. L1 Skill Summaries within remaining budget
	for _, m := range matches {
		if m.Skill.Meta.Locked && (m.Skill.Layer == "global" || m.Skill.Layer == "") {
			continue
		}
		block := fmt.Sprintf("### Skill: %s (%s)\n%s", m.Skill.Meta.ID, strings.Join(m.Reasons, ", "), m.Skill.L1Summary)
		appendSection("L1", m.Skill.Meta.ID, block, strings.Join(m.Reasons, ","))
	}

	res.BudgetUsed = used
	res.Markdown = strings.TrimSpace(sb.String())
	return res
}

func readBoundedFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, maxBytes))
}

// BuildL0Only builds a minimal (< 400 tokens) SessionStart hook payload.
func BuildL0Only(handle *profile.Handle, id repo.Identity, fp repo.StackFingerprint, matches []skills.MatchResult) string {
	return buildL0Header(handle.Name(), handle.IsQuarantined(), handle.Reason(), id, fp, matches)
}

func buildL0Header(profileName string, quarantined bool, reason string, id repo.Identity, fp repo.StackFingerprint, matches []skills.MatchResult) string {
	var sb strings.Builder
	status := profileName
	if quarantined {
		status = fmt.Sprintf("QUARANTINED (%s)", reason)
	}
	fmt.Fprintf(&sb, "# bbstack Context | Profile: %s | Repo: %s (`%s`)\n", status, id.DisplayName, id.RepoID)
	if len(fp.Languages) > 0 {
		fmt.Fprintf(&sb, "- **Stack:** %s\n", strings.Join(fp.Languages, ", "))
	}
	if len(id.NativeFiles) > 0 {
		fmt.Fprintf(&sb, "- **Native Repo Docs:** %s (present locally)\n", strings.Join(id.NativeFiles, ", "))
	}
	if len(matches) > 0 {
		var ids []string
		for i, m := range matches {
			if i >= 6 {
				break
			}
			ids = append(ids, fmt.Sprintf("`%s`", m.Skill.Meta.ID))
		}
		fmt.Fprintf(&sb, "- **Suggested Skills (call `bbstack_load_skill` for full L2):** %s", strings.Join(ids, ", "))
	}
	return sb.String()
}

func truncateChars(s string, maxChars int) string {
	if len(s) <= maxChars {
		return s
	}
	return s[:maxChars]
}
