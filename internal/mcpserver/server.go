package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/b92c/bbstack/internal/compiler"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MemoryBackend is an optional Phase 2 interface injected into the MCP server.
type MemoryBackend interface {
	TopMemoriesForContext(ctx context.Context, h *profile.Handle, id repo.Identity, taskHint string, limit int) ([]compiler.MemorySnippet, error)
	SearchMemory(ctx context.Context, h *profile.Handle, repoID string, query string, kind string, limit int) ([]MemoryRecord, error)
	RecordEvent(ctx context.Context, h *profile.Handle, id repo.Identity, evType, summary string, files []string, outcome string) (RecordEventResult, error)
	FeedbackMemory(ctx context.Context, h *profile.Handle, repoID, learningID, verdict, reason string) error
	GetMemoryDetails(ctx context.Context, h *profile.Handle, repoID, learningID string) (string, error)
}

// MemoryWarmer is an optional interface implemented by memory backends that support async store warmup.
type MemoryWarmer interface {
	StartWarmProfile(h *profile.Handle, timeout time.Duration)
}

type MemoryRecord struct {
	LearningID string  `json:"learning_id"`
	Scope      string  `json:"scope"`
	Kind       string  `json:"kind"`
	Title      string  `json:"title"`
	Content    string  `json:"content"`
	Score      float64 `json:"score"`
	Confidence float64 `json:"confidence"`
	Status     string  `json:"status"`
	Pinned     bool    `json:"pinned,omitempty"`
}

type RecordEventResult struct {
	EventID       string   `json:"event_id"`
	LearningID    string   `json:"learning_id,omitempty"`
	RedactedRules []string `json:"redacted_rules,omitempty"`
}

// Options configures the MCP server.
type Options struct {
	Paths         config.Paths
	Resolver      *profile.Resolver
	LockedProfile string // Optional --profile flag pinning this MCP server session
	Memory        MemoryBackend
	Version       string
}

type Server struct {
	opts             Options
	lockedQuarantine bool
	mcp              *mcp.Server
	latencyMu        sync.Mutex
}

func New(opts Options) *Server {
	ver := opts.Version
	if ver == "" {
		ver = "0.1.0"
	}
	// Pin session profile at startup if not explicitly locked via --profile (prevents cross-profile repo_path pivot).
	// Default to lockedQuarantine on startup error or when ResolveAuto returns quarantined.
	lockedQuarantine := false
	var warmHandle *profile.Handle
	if opts.LockedProfile == "" && opts.Resolver != nil {
		lockedQuarantine = true
		if wd, err := os.Getwd(); err == nil {
			if id, err := repo.ResolveIdentity(context.Background(), wd); err == nil {
				if h, err := opts.Resolver.ResolveAuto(id); err == nil && !h.IsQuarantined() {
					opts.LockedProfile = h.Name()
					lockedQuarantine = false
					warmHandle = h
				}
			}
		}
	}
	s := &Server{
		opts:             opts,
		lockedQuarantine: lockedQuarantine,
		mcp: mcp.NewServer(&mcp.Implementation{
			Name:    "bbstack",
			Version: ver,
		}, nil),
	}
	s.registerContextTools()
	s.registerMemoryTools()
	s.registerResources()
	s.registerPrompts()

	if warmer, ok := opts.Memory.(MemoryWarmer); ok && !lockedQuarantine && opts.LockedProfile != "" && opts.Resolver != nil {
		if warmHandle == nil {
			if h, err := opts.Resolver.ResolveLockedProfile(opts.LockedProfile); err == nil && !h.IsQuarantined() {
				warmHandle = h
			}
		}
		if warmHandle != nil {
			warmer.StartWarmProfile(warmHandle, 5*time.Second)
		}
	}
	return s
}

func (s *Server) MCPServer() *mcp.Server {
	return s.mcp
}

func (s *Server) RunStdio(ctx context.Context) error {
	return s.mcp.Run(ctx, &mcp.StdioTransport{})
}

func (s *Server) resolveRepoAndHandle(ctx context.Context, repoPath string) (repo.Identity, *profile.Handle, error) {
	if repoPath == "" {
		wd, err := os.Getwd()
		if err != nil {
			return repo.Identity{}, nil, err
		}
		repoPath = wd
	}
	id, err := repo.ResolveIdentity(ctx, repoPath)
	if err != nil {
		return repo.Identity{}, nil, err
	}
	if s.lockedQuarantine {
		h, err := s.opts.Resolver.ResolveAuto(id)
		if err != nil {
			return repo.Identity{}, nil, err
		}
		if !h.IsQuarantined() {
			return repo.Identity{}, nil, fmt.Errorf("policy violation: repo %q (profile %q) is not permitted in quarantined MCP session", id.DisplayName, h.Name())
		}
		return id, h, nil
	}
	if s.opts.LockedProfile != "" {
		h, err := s.opts.Resolver.Resolve(s.opts.LockedProfile, id)
		if err != nil {
			return repo.Identity{}, nil, err
		}
		// Reject both cross-profile pivots AND quarantined/unmatched repos when session is locked.
		natural, nErr := s.opts.Resolver.ResolveAuto(id)
		naturalName := ""
		naturalQuarantined := true
		if natural != nil {
			naturalName = natural.Name()
			naturalQuarantined = natural.IsQuarantined()
		}
		if nErr != nil || naturalQuarantined || naturalName != s.opts.LockedProfile {
			return repo.Identity{}, nil, fmt.Errorf("policy violation: repo %q (resolved=%q, quarantined=%v) is not permitted in locked profile %q", id.DisplayName, naturalName, naturalQuarantined, s.opts.LockedProfile)
		}
		return id, h, nil
	}
	h, err := s.opts.Resolver.ResolveAuto(id)
	if err != nil {
		return repo.Identity{}, nil, err
	}
	return id, h, nil
}

func (s *Server) loadCatalogForHandle(h *profile.Handle) map[string]skills.Skill {
	var globalCfg *config.GlobalConfig
	if g, err := config.LoadGlobal(s.opts.Paths); err == nil {
		globalCfg = &g
	}
	var profileCfg *config.ProfileConfig
	if !h.IsQuarantined() {
		pc := h.Config()
		profileCfg = &pc
	}
	cat, _, _ := skills.LoadForRuntime(s.opts.Paths, globalCfg, profileCfg)
	return cat
}

type GetContextInput struct {
	RepoPath    string `json:"repo_path" jsonschema:"Absolute or relative path to the repository or working directory"`
	TaskHint    string `json:"task_hint,omitempty" jsonschema:"Optional description of the current task to improve skill and memory routing"`
	TokenBudget int    `json:"token_budget,omitempty" jsonschema:"Optional token budget cap for compiled context"`
}

type LoadSkillInput struct {
	SkillIDs []string `json:"skill_ids" jsonschema:"List of skill IDs to load"`
	Level    string   `json:"level,omitempty" jsonschema:"Progressive disclosure level: L1, L2 (default), or L3"`
	RepoPath string   `json:"repo_path,omitempty" jsonschema:"Optional repository path for profile resolution"`
}

type LoadSkillOutput struct {
	Skills   map[string]string `json:"skills"`
	Missing  []string          `json:"missing,omitempty"`
	Warnings []string          `json:"warnings,omitempty"`
}

type ListSkillsInput struct {
	RepoPath string `json:"repo_path,omitempty" jsonschema:"Optional repository path for stack matching"`
	Role     string `json:"role,omitempty" jsonschema:"Optional role filter (e.g. backend, code-review, security)"`
}

type ListSkillsOutput struct {
	Profile string               `json:"profile"`
	Items   []skills.MatchResult `json:"items"`
}

func (s *Server) registerContextTools() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "bbstack_get_context",
		Description: "Resolve profile, detect stack, and compile token-budgeted L0/L1 context (override, memories, and suggested skills) for a repository.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in GetContextInput) (*mcp.CallToolResult, compiler.CompileResult, error) {
		start := time.Now()
		prof := s.initialTelemetryProfile()
		defer func() { s.recordMCPLatency("bbstack_get_context", prof, time.Since(start)) }()

		id, h, err := s.resolveRepoAndHandle(ctx, in.RepoPath)
		if err != nil {
			return nil, compiler.CompileResult{}, err
		}
		prof = h.Name()

		var (
			fp   repo.StackFingerprint
			cat  map[string]skills.Skill
			mems []compiler.MemorySnippet
			wg   sync.WaitGroup
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			cat = s.loadCatalogForHandle(h)
		}()
		go func() {
			defer wg.Done()
			if s.opts.Memory != nil && !h.IsQuarantined() {
				mems, _ = s.opts.Memory.TopMemoriesForContext(ctx, h, id, in.TaskHint, 8)
			}
		}()
		fp = repo.DetectStack(ctx, id, in.RepoPath, s.opts.Paths.IndexCacheDir(), h.IsQuarantined())
		wg.Wait()

		res := compiler.Compile(compiler.CompileRequest{
			Handle:            h,
			Repo:              id,
			Stack:             fp,
			Catalog:           cat,
			Memories:          mems,
			TaskHint:          in.TaskHint,
			TokenBudget:       in.TokenBudget,
			IncludeNativeDocs: false,
		})
		return nil, res, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "bbstack_load_skill",
		Description: "Load full L2 skill instructions (or L1/L3 references) for requested skill IDs, resolving dependencies and checking conflicts.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in LoadSkillInput) (*mcp.CallToolResult, LoadSkillOutput, error) {
		start := time.Now()
		prof := s.initialTelemetryProfile()
		defer func() { s.recordMCPLatency("bbstack_load_skill", prof, time.Since(start)) }()

		_, h, err := s.resolveRepoAndHandle(ctx, in.RepoPath)
		if err != nil {
			return nil, LoadSkillOutput{}, err
		}
		prof = h.Name()
		cat := s.loadCatalogForHandle(h)
		ordered, missing, warnings := skills.Compose(cat, in.SkillIDs)
		level := strings.ToUpper(in.Level)
		if level == "" {
			level = "L2"
		}

		out := LoadSkillOutput{
			Skills:   make(map[string]string, len(ordered)),
			Missing:  missing,
			Warnings: warnings,
		}
		for _, sk := range ordered {
			switch level {
			case "L1":
				out.Skills[sk.Meta.ID] = sk.L1Summary
			case "L3":
				var sb strings.Builder
				sb.WriteString(sk.L2Body)
				for refName, refPath := range sk.L3Refs {
					if info, err := os.Lstat(refPath); err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() {
						if f, err := os.Open(refPath); err == nil {
							b, rErr := io.ReadAll(io.LimitReader(f, 64<<10))
							_ = f.Close()
							if rErr == nil {
								fmt.Fprintf(&sb, "\n\n---\n### Reference: %s\n%s", refName, string(b))
							}
						}
					}
				}
				out.Skills[sk.Meta.ID] = sb.String()
			default:
				out.Skills[sk.Meta.ID] = sk.L2Body
			}
		}
		return nil, out, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "bbstack_list_skills",
		Description: "List available L0 skills and their match scores for the active repository/profile.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListSkillsInput) (*mcp.CallToolResult, ListSkillsOutput, error) {
		start := time.Now()
		prof := s.initialTelemetryProfile()
		defer func() { s.recordMCPLatency("bbstack_list_skills", prof, time.Since(start)) }()

		id, h, err := s.resolveRepoAndHandle(ctx, in.RepoPath)
		if err != nil {
			return nil, ListSkillsOutput{}, err
		}
		prof = h.Name()
		fp := repo.DetectStack(ctx, id, in.RepoPath, s.opts.Paths.IndexCacheDir(), h.IsQuarantined())
		cat := s.loadCatalogForHandle(h)
		matches := skills.Route(cat, fp, "", in.Role)
		return nil, ListSkillsOutput{Profile: h.Name(), Items: matches}, nil
	})
}

type SearchMemoryInput struct {
	Query    string `json:"query" jsonschema:"Search query for decisions, pitfalls, rules, or past fixes"`
	RepoPath string `json:"repo_path,omitempty" jsonschema:"Repository path used to lock profile isolation"`
	Kind     string `json:"kind,omitempty" jsonschema:"Optional filter: rule | decision | anti_pattern | pitfall | preference"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum results (default 10)"`
}

type SearchMemoryOutput struct {
	Profile string         `json:"profile"`
	Results []MemoryRecord `json:"results"`
}

type RecordEventInput struct {
	RepoPath string   `json:"repo_path" jsonschema:"Repository path"`
	Type     string   `json:"type" jsonschema:"Event type: decision | bugfix | correction | anti_pattern | preference"`
	Summary  string   `json:"summary" jsonschema:"Concise engineering summary"`
	Files    []string `json:"files,omitempty" jsonschema:"Optional list of affected file paths"`
	Outcome  string   `json:"outcome,omitempty" jsonschema:"Optional outcome: verified_pass | test_failed | unknown"`
}

type FeedbackMemoryInput struct {
	LearningID string `json:"learning_id" jsonschema:"ID of the learning to reinforce or invalidate"`
	Verdict    string `json:"verdict" jsonschema:"helpful | outdated | wrong"`
	RepoPath   string `json:"repo_path,omitempty" jsonschema:"Repository path used to lock profile isolation"`
	Reason     string `json:"reason,omitempty" jsonschema:"Optional explanation"`
}

func (s *Server) registerMemoryTools() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "bbstack_search_memory",
		Description: "Search persistent engineering memories (FTS5 + local semantic embeddings) strictly isolated to the resolved profile.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in SearchMemoryInput) (*mcp.CallToolResult, SearchMemoryOutput, error) {
		start := time.Now()
		prof := s.initialTelemetryProfile()
		defer func() { s.recordMCPLatency("bbstack_search_memory", prof, time.Since(start)) }()

		id, h, err := s.resolveRepoAndHandle(ctx, in.RepoPath)
		if err != nil {
			return nil, SearchMemoryOutput{}, err
		}
		prof = h.Name()
		if h.IsQuarantined() {
			return nil, SearchMemoryOutput{}, fmt.Errorf("memory search blocked: repository is quarantined (%s)", h.Reason())
		}
		if s.opts.Memory == nil {
			return nil, SearchMemoryOutput{Profile: h.Name(), Results: nil}, nil
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 10
		}
		if limit > 100 {
			limit = 100
		}
		recs, err := s.opts.Memory.SearchMemory(ctx, h, id.RepoID, in.Query, in.Kind, limit)
		if err != nil {
			return nil, SearchMemoryOutput{}, err
		}
		return nil, SearchMemoryOutput{Profile: h.Name(), Results: recs}, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "bbstack_record_event",
		Description: "Record an engineering decision, bugfix, or anti-pattern (DLP-sanitized, repo-scoped candidate).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in RecordEventInput) (*mcp.CallToolResult, RecordEventResult, error) {
		start := time.Now()
		prof := s.initialTelemetryProfile()
		defer func() { s.recordMCPLatency("bbstack_record_event", prof, time.Since(start)) }()

		id, h, err := s.resolveRepoAndHandle(ctx, in.RepoPath)
		if err != nil {
			return nil, RecordEventResult{}, err
		}
		prof = h.Name()
		if h.IsQuarantined() {
			return nil, RecordEventResult{}, fmt.Errorf("record_event blocked: repository is quarantined (%s)", h.Reason())
		}
		if s.opts.Memory == nil {
			return nil, RecordEventResult{}, fmt.Errorf("memory backend not initialized")
		}
		res, err := s.opts.Memory.RecordEvent(ctx, h, id, in.Type, in.Summary, in.Files, in.Outcome)
		return nil, res, err
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "bbstack_feedback_memory",
		Description: "Provide immediate feedback (helpful, outdated, wrong) on a retrieved memory.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in FeedbackMemoryInput) (*mcp.CallToolResult, map[string]string, error) {
		start := time.Now()
		prof := s.initialTelemetryProfile()
		defer func() { s.recordMCPLatency("bbstack_feedback_memory", prof, time.Since(start)) }()

		id, h, err := s.resolveRepoAndHandle(ctx, in.RepoPath)
		if err != nil {
			return nil, nil, err
		}
		prof = h.Name()
		if h.IsQuarantined() {
			return nil, nil, fmt.Errorf("feedback_memory blocked: repository is quarantined (%s)", h.Reason())
		}
		if s.opts.Memory == nil {
			return nil, nil, fmt.Errorf("memory backend not initialized")
		}
		if err := s.opts.Memory.FeedbackMemory(ctx, h, id.RepoID, in.LearningID, in.Verdict, in.Reason); err != nil {
			return nil, nil, err
		}
		return nil, map[string]string{"status": "recorded", "learning_id": in.LearningID, "verdict": in.Verdict}, nil
	})
}

func (s *Server) registerResources() {
	s.mcp.AddResource(&mcp.Resource{
		URI:         "bbstack://context/current",
		Name:        "Current Workspace Context",
		Description: "Compiled L0/L1 context for the server's current working directory",
		MIMEType:    "text/markdown",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		id, h, err := s.resolveRepoAndHandle(ctx, "")
		if err != nil {
			return nil, err
		}
		fp := repo.DetectStack(ctx, id, id.RootPath, s.opts.Paths.IndexCacheDir(), h.IsQuarantined())
		cat := s.loadCatalogForHandle(h)
		res := compiler.Compile(compiler.CompileRequest{Handle: h, Repo: id, Stack: fp, Catalog: cat})
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     res.Markdown,
			}},
		}, nil
	})

	s.mcp.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "bbstack://skills/{skill_id}",
		Name:        "Skill Content",
		Description: "Full L2 markdown content of a specific bbstack skill",
		MIMEType:    "text/markdown",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		skillID := strings.TrimPrefix(req.Params.URI, "bbstack://skills/")
		_, h, err := s.resolveRepoAndHandle(ctx, "")
		if err != nil {
			return nil, err
		}
		cat := s.loadCatalogForHandle(h)
		sk, ok := cat[skillID]
		if !ok {
			return nil, fmt.Errorf("skill %q not found", skillID)
		}
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     sk.L2Body,
			}},
		}, nil
	})

	s.mcp.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "bbstack://memory/{learning_id}",
		Name:        "Memory Evidence Details",
		Description: "Detailed learning record and provenance chain",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		learningID := strings.TrimPrefix(req.Params.URI, "bbstack://memory/")
		id, h, err := s.resolveRepoAndHandle(ctx, "")
		if err != nil {
			return nil, err
		}
		if h.IsQuarantined() || s.opts.Memory == nil {
			return nil, fmt.Errorf("memory unavailable in current state")
		}
		details, err := s.opts.Memory.GetMemoryDetails(ctx, h, id.RepoID, learningID)
		if err != nil {
			return nil, err
		}
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "application/json",
				Text:     details,
			}},
		}, nil
	})
}

func (s *Server) registerPrompts() {
	s.mcp.AddPrompt(&mcp.Prompt{
		Name:        "bbstack:review",
		Description: "Compose code-review + security + stack skills and known anti-patterns for a thorough PR/code review.",
	}, func(ctx context.Context, _ *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		id, h, err := s.resolveRepoAndHandle(ctx, "")
		if err != nil {
			return nil, err
		}
		b, _ := json.Marshal(map[string]string{"profile": h.Name(), "repo": id.DisplayName})
		return &mcp.GetPromptResult{
			Description: "Structured bbstack review workflow",
			Messages: []*mcp.PromptMessage{{
				Role: "user",
				Content: &mcp.TextContent{
					Text: "Run a thorough code review for " + string(b) + ". First call bbstack_get_context with task_hint='code review security' and bbstack_load_skill for ['code-review', 'security-baseline'] plus any stack-specific skills suggested.",
				},
			}},
		}, nil
	})

	s.mcp.AddPrompt(&mcp.Prompt{
		Name:        "bbstack:architect",
		Description: "Load architecture decisions and patterns before designing a change.",
	}, func(ctx context.Context, _ *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{
			Description: "Architecture context workflow",
			Messages: []*mcp.PromptMessage{{
				Role: "user",
				Content: &mcp.TextContent{
					Text: "Call bbstack_get_context and bbstack_search_memory with query='architecture decision' before proposing the design.",
				},
			}},
		}, nil
	})

	s.mcp.AddPrompt(&mcp.Prompt{
		Name:        "bbstack:retro",
		Description: "Review the current session and record validated decisions or pitfalls before wrapping up.",
	}, func(ctx context.Context, _ *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{
			Description: "Session retrospective",
			Messages: []*mcp.PromptMessage{{
				Role: "user",
				Content: &mcp.TextContent{
					Text: "Summarize any non-obvious bugfixes, architectural decisions, or anti-patterns discovered in this session and call bbstack_record_event.",
				},
			}},
		}, nil
	})
}

const maxMCPLatencyLogBytes = 2 * 1024 * 1024

type mcpLatencyEntry struct {
	TS         string  `json:"ts"`
	Kind       string  `json:"kind"`
	Op         string  `json:"op"`
	Agent      string  `json:"agent"`
	Profile    string  `json:"profile"`
	DurationMS float64 `json:"duration_ms"`
}

func (s *Server) initialTelemetryProfile() string {
	if s.lockedQuarantine || s.opts.LockedProfile == "" {
		return "quarantine"
	}
	return s.opts.LockedProfile
}

func sanitizeMCPProfile(profileName string) string {
	base := filepath.Base(strings.TrimSpace(profileName))
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return "quarantine"
	}
	for i := 0; i < len(base); i++ {
		c := base[i]
		isValid := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
		if !isValid {
			return "quarantine"
		}
	}
	return base
}

func (s *Server) recordMCPLatency(op, profileName string, dur time.Duration) {
	stateDir := s.opts.Paths.StateDir
	if stateDir == "" {
		return
	}
	safeProfile := sanitizeMCPProfile(profileName)

	s.latencyMu.Lock()
	defer s.latencyMu.Unlock()

	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return
	}
	logPath := filepath.Join(stateDir, "latency-"+safeProfile+".jsonl")

	if linfo, err := os.Lstat(logPath); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
			return
		}
		if linfo.Size() >= maxMCPLatencyLogBytes {
			bakPath := logPath + ".1"
			if binfo, bErr := os.Lstat(bakPath); bErr == nil && binfo.Mode()&os.ModeSymlink != 0 {
				return
			}
			_ = os.Rename(logPath, bakPath)
		}
	}

	fd, err := syscall.Open(logPath, syscall.O_CREAT|syscall.O_WRONLY|syscall.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return
	}
	f := os.NewFile(uintptr(fd), logPath)
	if f == nil {
		_ = syscall.Close(fd)
		return
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() {
		return
	}

	ms := math.Round(float64(dur.Microseconds())/10.0) / 100.0
	b, err := json.Marshal(mcpLatencyEntry{
		TS:         time.Now().UTC().Format(time.RFC3339Nano),
		Kind:       "mcp",
		Op:         op,
		Agent:      "",
		Profile:    safeProfile,
		DurationMS: ms,
	})
	if err != nil {
		return
	}
	_, _ = f.Write(append(b, '\n'))
}
