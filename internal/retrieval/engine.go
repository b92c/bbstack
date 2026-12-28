package retrieval

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/b92c/bbstack/internal/compiler"
	"github.com/b92c/bbstack/internal/embeddings"
	"github.com/b92c/bbstack/internal/mcpserver"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

// Engine performs hybrid retrieval (FTS5 BM25 + pure-Go cosine scan + RRF) isolated per *profile.Handle.
type Engine struct {
	mu       sync.RWMutex
	wg       sync.WaitGroup
	closed   bool
	stores   map[string]*storage.Store
	vecCache map[string]map[string]storage.EmbeddingEntry // profile -> learning_id -> entry
	embedder embeddings.Embedder
}

func NewEngine(embedder embeddings.Embedder) *Engine {
	if embedder == nil {
		embedder = embeddings.NoopEmbedder{}
	}
	return &Engine{
		stores:   make(map[string]*storage.Store),
		vecCache: make(map[string]map[string]storage.EmbeddingEntry),
		embedder: embedder,
	}
}

func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		e.wg.Wait()
		return
	}
	e.closed = true
	e.mu.Unlock()

	e.wg.Wait()

	e.mu.Lock()
	defer e.mu.Unlock()
	for _, st := range e.stores {
		_ = st.Close()
	}
	e.stores = make(map[string]*storage.Store)
}

// StartWarmProfile asynchronously pre-opens the SQLite store and vector cache for h,
// checking closed and incrementing WaitGroup atomically under e.mu before spawning.
func (e *Engine) StartWarmProfile(h *profile.Handle, timeout time.Duration) {
	if h == nil || h.IsQuarantined() {
		return
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.wg.Add(1)
	e.mu.Unlock()

	go func() {
		defer e.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_, _ = e.StoreFor(ctx, h)
	}()
}

func (e *Engine) StoreFor(ctx context.Context, h *profile.Handle) (*storage.Store, error) {
	if h == nil || h.IsQuarantined() {
		return nil, fmt.Errorf("profile is quarantined or nil")
	}
	e.mu.RLock()
	if e.closed {
		e.mu.RUnlock()
		return nil, fmt.Errorf("retrieval engine closed")
	}
	st, ok := e.stores[h.Name()]
	e.mu.RUnlock()
	if ok {
		return st, nil
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, fmt.Errorf("retrieval engine closed")
	}
	if st, ok := e.stores[h.Name()]; ok {
		return st, nil
	}
	st, err := storage.Open(h)
	if err != nil {
		return nil, err
	}
	e.stores[h.Name()] = st
	if vecs, err := st.LoadAllEmbeddings(ctx); err == nil {
		e.vecCache[h.Name()] = vecs
	} else {
		e.vecCache[h.Name()] = make(map[string]storage.EmbeddingEntry)
	}
	return st, nil
}

// InvalidateLearning evicts a forgotten/deleted learning from the in-memory vector cache.
func (e *Engine) InvalidateLearning(profileName, learningID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if m := e.vecCache[profileName]; m != nil {
		delete(m, learningID)
	}
}

func (e *Engine) TopMemoriesForContext(ctx context.Context, h *profile.Handle, id repo.Identity, taskHint string, limit int) ([]compiler.MemorySnippet, error) {
	if limit <= 0 {
		limit = 8
	}
	if limit > 100 {
		limit = 100
	}
	st, err := e.StoreFor(ctx, h)
	if err != nil {
		return nil, err
	}
	top, err := st.TopLearningsForContext(ctx, id.RepoID, limit)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(taskHint) == "" {
		return top, nil
	}

	hits, searchErr := e.SearchMemory(ctx, h, id.RepoID, taskHint, "", limit)
	if searchErr != nil || len(hits) == 0 {
		return top, nil
	}

	out := make([]compiler.MemorySnippet, 0, limit)
	seen := make(map[string]struct{}, limit*2)
	pinnedByID := make(map[string]bool, len(top))
	for _, m := range top {
		if m.Pinned {
			pinnedByID[m.LearningID] = true
		}
	}

	// Reserve slots for task-matched hits before backfilling general pinned items,
	// so taskHint remains effective even when >= limit memories are pinned.
	taskReserve := min(len(hits), max(1, limit/2))
	pinnedBudget := limit - taskReserve

	for _, m := range top {
		if !m.Pinned || len(out) >= pinnedBudget {
			continue
		}
		if _, ok := seen[m.LearningID]; !ok {
			seen[m.LearningID] = struct{}{}
			out = append(out, m)
		}
	}
	for _, r := range hits {
		if _, ok := seen[r.LearningID]; ok {
			continue
		}
		seen[r.LearningID] = struct{}{}
		out = append(out, compiler.MemorySnippet{
			LearningID: r.LearningID,
			Scope:      r.Scope,
			Kind:       r.Kind,
			Title:      r.Title,
			Content:    r.Content,
			Score:      r.Score,
			Pinned:     r.Pinned || pinnedByID[r.LearningID],
		})
		if len(out) == limit {
			return out, nil
		}
	}
	for _, m := range top {
		if _, ok := seen[m.LearningID]; ok {
			continue
		}
		seen[m.LearningID] = struct{}{}
		out = append(out, m)
		if len(out) == limit {
			return out, nil
		}
	}
	return out, nil
}

// SearchMemory executes hybrid FTS5 + Cosine RRF retrieval within the profile (and repoID for repo-scoped learnings),
// falling back silently to FTS5 or vector search if the other fails or is unavailable.
func (e *Engine) SearchMemory(ctx context.Context, h *profile.Handle, repoID string, query string, kind string, limit int) ([]mcpserver.MemoryRecord, error) {
	st, err := e.StoreFor(ctx, h)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}

	lexHits, lexErr := st.SearchFTS5(ctx, query, kind, repoID, limit*3)
	if lexErr == nil && len(lexHits) == 0 && storage.HasMultipleFTS5Tokens(query) {
		if orHits, orErr := st.SearchFTS5Any(ctx, query, kind, repoID, limit*3); orErr == nil {
			lexHits = orHits
		}
	}

	// Attempt semantic query embedding with strict 30ms timeout guardrail unless embeddings are disabled
	var vecHits []scoredID
	var embErr error
	if h.Config().Context.Embeddings != "disabled" {
		embCtx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
		qVec, err := e.embedder.Embed(embCtx, query)
		cancel()
		embErr = err
		if embErr == nil && len(qVec) > 0 {
			e.mu.RLock()
			cache := e.vecCache[h.Name()]
			vecHits = topKCosine(cache, qVec, repoID, limit*3)
			e.mu.RUnlock()
		}
	}
	if lexErr != nil && len(vecHits) == 0 {
		return nil, lexErr
	}

	// Reciprocal Rank Fusion (k=60) + engineering multipliers
	const rrfK = 60.0
	fused := make(map[string]float64)
	byID := make(map[string]storage.Learning, len(lexHits))

	for rank, l := range lexHits {
		byID[l.LearningID] = l
		fused[l.LearningID] += 1.0 / (rrfK + float64(rank+1))
	}
	var staleIDs []string
	for rank, vh := range vecHits {
		if _, ok := byID[vh.id]; !ok {
			if l, err := st.GetLearning(ctx, vh.id); err == nil {
				if !isSearchableStatus(l.Status) {
					staleIDs = append(staleIDs, vh.id)
					continue
				}
				if l.Scope == "repo" && l.RepoID != repoID {
					continue
				}
				if kind == "" || l.Kind == kind {
					byID[vh.id] = l
				}
			}
		}
		if _, ok := byID[vh.id]; ok {
			fused[vh.id] += 1.0 / (rrfK + float64(rank+1))
		}
	}
	if len(staleIDs) > 0 {
		e.mu.Lock()
		if m := e.vecCache[h.Name()]; m != nil {
			for _, id := range staleIDs {
				delete(m, id)
			}
		}
		e.mu.Unlock()
	}

	type ranked struct {
		rec   mcpserver.MemoryRecord
		score float64
	}
	items := make([]ranked, 0, len(byID))
	for id, l := range byID {
		s := fused[id]
		switch l.Scope {
		case "repo":
			s *= 1.35
		case "stack":
			s *= 1.10
		}
		if l.Kind == "anti_pattern" || l.Kind == "pitfall" {
			s *= 1.20
		}
		s *= (0.5 + (l.Score/100.0)*0.5) * (0.5 + l.Confidence*0.5)
		items = append(items, ranked{
			rec: mcpserver.MemoryRecord{
				LearningID: l.LearningID,
				Scope:      l.Scope,
				Kind:       l.Kind,
				Title:      l.Title,
				Content:    l.Content,
				Score:      l.Score,
				Confidence: l.Confidence,
				Status:     l.Status,
				Pinned:     l.Pinned,
			},
			score: s,
		})
	}

	slices.SortFunc(items, func(a, b ranked) int {
		if a.score > b.score {
			return -1
		}
		if a.score < b.score {
			return 1
		}
		return 0
	})

	if len(items) > limit {
		items = items[:limit]
	}
	out := make([]mcpserver.MemoryRecord, len(items))
	for i, it := range items {
		out[i] = it.rec
	}
	return out, nil
}

func (e *Engine) RecordEvent(ctx context.Context, h *profile.Handle, id repo.Identity, evType, summary string, files []string, outcome string) (mcpserver.RecordEventResult, error) {
	st, err := e.StoreFor(ctx, h)
	if err != nil {
		return mcpserver.RecordEventResult{}, err
	}
	evID, rules, err := st.RecordEvent(ctx, "", id, "mcp_agent", evType, summary, files)
	if err != nil {
		return mcpserver.RecordEventResult{RedactedRules: rules}, err
	}

	kind := "decision"
	if evType == "anti_pattern" || evType == "bugfix" || evType == "preference" {
		kind = evType
	}
	title := summary
	if runes := []rune(title); len(runes) > 100 {
		title = string(runes[:97]) + "..."
	}
	saved, err := st.SaveLearning(ctx, storage.Learning{
		Scope:      "repo", // Guardrail: agent events are strictly repo-scoped candidates
		RepoID:     id.RepoID,
		Kind:       kind,
		Title:      title,
		Content:    summary,
		Tags:       []string{evType},
		Status:     "candidate",
		Score:      55.0,
		Confidence: 0.45,
	})
	if err != nil {
		return mcpserver.RecordEventResult{EventID: evID, RedactedRules: rules}, err
	}

	// Index embedding asynchronously without blocking caller (tracked by WaitGroup for clean Close)
	if h.Config().Context.Embeddings != "disabled" {
		e.mu.Lock()
		if !e.closed {
			e.wg.Add(1)
			e.mu.Unlock()
			go func(profileName, lrnID, repoID, text string) {
				defer e.wg.Done()
				bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				if vec, err := e.embedder.Embed(bgCtx, text); err == nil && len(vec) > 0 {
					_ = st.SaveEmbedding(bgCtx, lrnID, e.embedder.ModelID(), vec)
					e.mu.Lock()
					if !e.closed {
						if e.vecCache[profileName] == nil {
							e.vecCache[profileName] = make(map[string]storage.EmbeddingEntry)
						}
						e.vecCache[profileName][lrnID] = storage.EmbeddingEntry{Scope: "repo", RepoID: repoID, Vec: vec}
					}
					e.mu.Unlock()
				}
			}(h.Name(), saved.LearningID, id.RepoID, saved.Title+" "+saved.Content)
		} else {
			e.mu.Unlock()
		}
	}

	return mcpserver.RecordEventResult{
		EventID:       evID,
		LearningID:    saved.LearningID,
		RedactedRules: rules,
	}, nil
}

func (e *Engine) FeedbackMemory(ctx context.Context, h *profile.Handle, repoID, learningID, verdict, reason string) error {
	st, err := e.StoreFor(ctx, h)
	if err != nil {
		return err
	}
	l, err := st.GetLearning(ctx, learningID)
	if err != nil {
		return err
	}
	if l.Scope == "repo" && repoID != "" && l.RepoID != repoID {
		return fmt.Errorf("permission denied: learning %q belongs to a different repository", learningID)
	}
	switch verdict {
	case "helpful":
		return st.AddEvidence(ctx, learningID, "", "", "agent_applied", 2.0, reason)
	case "outdated":
		return st.AddEvidence(ctx, learningID, "", "", "agent_contradicted", -15.0, reason)
	case "wrong":
		return st.AddEvidence(ctx, learningID, "", "", "agent_contradicted", -25.0, reason)
	default:
		return fmt.Errorf("invalid verdict %q", verdict)
	}
}

func (e *Engine) GetMemoryDetails(ctx context.Context, h *profile.Handle, repoID, learningID string) (string, error) {
	st, err := e.StoreFor(ctx, h)
	if err != nil {
		return "", err
	}
	l, err := st.GetLearning(ctx, learningID)
	if err != nil {
		return "", err
	}
	if l.Scope == "repo" && repoID != "" && l.RepoID != repoID {
		return "", fmt.Errorf("permission denied: learning %q belongs to a different repository", learningID)
	}
	b, _ := json.MarshalIndent(l, "", "  ")
	return string(b), nil
}

func isSearchableStatus(status string) bool {
	return status == "active" || status == "verified" || status == "promotion_pending"
}

type scoredID struct {
	id    string
	score float32
}

func topKCosine(vecs map[string]storage.EmbeddingEntry, q []float32, repoID string, k int) []scoredID {
	if len(vecs) == 0 || len(q) == 0 || k <= 0 {
		return nil
	}
	top := make([]scoredID, 0, k+1)
	n := len(q)
	for id, entry := range vecs {
		if entry.Scope == "repo" && entry.RepoID != repoID {
			continue
		}
		v := entry.Vec
		if len(v) != n {
			continue
		}
		var dot float32
		i := 0
		for ; i <= n-4; i += 4 {
			dot += v[i]*q[i] + v[i+1]*q[i+1] + v[i+2]*q[i+2] + v[i+3]*q[i+3]
		}
		for ; i < n; i++ {
			dot += v[i] * q[i]
		}
		if len(top) < k || dot > top[len(top)-1].score {
			top = append(top, scoredID{id: id, score: dot})
			for j := len(top) - 1; j > 0 && top[j].score > top[j-1].score; j-- {
				top[j], top[j-1] = top[j-1], top[j]
			}
			if len(top) > k {
				top = top[:k]
			}
		}
	}
	return top
}
