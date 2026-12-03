package retrieval

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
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
	stores   map[string]*storage.Store
	vecCache map[string]map[string][]float32 // profile -> learning_id -> vec
	embedder embeddings.Embedder
}

func NewEngine(embedder embeddings.Embedder) *Engine {
	if embedder == nil {
		embedder = embeddings.NoopEmbedder{}
	}
	return &Engine{
		stores:   make(map[string]*storage.Store),
		vecCache: make(map[string]map[string][]float32),
		embedder: embedder,
	}
}

func (e *Engine) Close() {
	e.wg.Wait()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, st := range e.stores {
		_ = st.Close()
	}
	e.stores = make(map[string]*storage.Store)
}

func (e *Engine) StoreFor(ctx context.Context, h *profile.Handle) (*storage.Store, error) {
	if h == nil || h.IsQuarantined() {
		return nil, fmt.Errorf("profile is quarantined or nil")
	}
	e.mu.RLock()
	st, ok := e.stores[h.Name()]
	e.mu.RUnlock()
	if ok {
		return st, nil
	}

	e.mu.Lock()
	defer e.mu.Unlock()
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
		e.vecCache[h.Name()] = make(map[string][]float32)
	}
	return st, nil
}

func (e *Engine) TopMemoriesForContext(ctx context.Context, h *profile.Handle, id repo.Identity, taskHint string, limit int) ([]compiler.MemorySnippet, error) {
	st, err := e.StoreFor(ctx, h)
	if err != nil {
		return nil, err
	}
	return st.TopLearningsForContext(ctx, id.RepoID, limit)
}

// SearchMemory executes hybrid FTS5 + Cosine RRF retrieval within the profile,
// falling back silently to FTS5 if embedding inference exceeds 30ms or is unavailable.
func (e *Engine) SearchMemory(ctx context.Context, h *profile.Handle, query string, kind string, limit int) ([]mcpserver.MemoryRecord, error) {
	st, err := e.StoreFor(ctx, h)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}

	lexHits, err := st.SearchFTS5(ctx, query, kind, limit*3)
	if err != nil {
		return nil, err
	}

	// Attempt semantic query embedding with strict 30ms timeout guardrail
	var vecHits []scoredID
	embCtx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	qVec, embErr := e.embedder.Embed(embCtx, query)
	cancel()

	if embErr == nil && len(qVec) > 0 {
		e.mu.RLock()
		cache := e.vecCache[h.Name()]
		vecHits = topKCosine(cache, qVec, limit*3)
		e.mu.RUnlock()
	}

	// Reciprocal Rank Fusion (k=60) + engineering multipliers
	const rrfK = 60.0
	fused := make(map[string]float64)
	byID := make(map[string]storage.Learning, len(lexHits))

	for rank, l := range lexHits {
		byID[l.LearningID] = l
		fused[l.LearningID] += 1.0 / (rrfK + float64(rank+1))
	}
	for rank, vh := range vecHits {
		if _, ok := byID[vh.id]; !ok {
			if l, err := st.GetLearning(ctx, vh.id); err == nil {
				if kind == "" || l.Kind == kind {
					byID[vh.id] = l
				}
			}
		}
		if _, ok := byID[vh.id]; ok {
			fused[vh.id] += 1.0 / (rrfK + float64(rank+1))
		}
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
	if len(title) > 100 {
		title = title[:97] + "..."
	}
	saved, err := st.SaveLearning(ctx, storage.Learning{
		Scope:      "repo", // Guardrail: agent events are strictly repo-scoped candidates
		RepoID:     id.RepoID,
		Kind:       kind,
		Title:      title,
		Content:    summary,
		Tags:       []string{evType},
		Status:     "active",
		Score:      55.0,
		Confidence: 0.45,
	})
	if err != nil {
		return mcpserver.RecordEventResult{EventID: evID, RedactedRules: rules}, err
	}

	// Index embedding asynchronously without blocking caller (tracked by WaitGroup for clean Close)
	e.wg.Add(1)
	go func(profileName, lrnID, text string) {
		defer e.wg.Done()
		bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if vec, err := e.embedder.Embed(bgCtx, text); err == nil && len(vec) > 0 {
			_ = st.SaveEmbedding(bgCtx, lrnID, e.embedder.ModelID(), vec)
			e.mu.Lock()
			if e.vecCache[profileName] == nil {
				e.vecCache[profileName] = make(map[string][]float32)
			}
			e.vecCache[profileName][lrnID] = vec
			e.mu.Unlock()
		}
	}(h.Name(), saved.LearningID, saved.Title+" "+saved.Content)

	return mcpserver.RecordEventResult{
		EventID:       evID,
		LearningID:    saved.LearningID,
		RedactedRules: rules,
	}, nil
}

func (e *Engine) FeedbackMemory(ctx context.Context, h *profile.Handle, learningID, verdict, reason string) error {
	st, err := e.StoreFor(ctx, h)
	if err != nil {
		return err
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

func (e *Engine) GetMemoryDetails(ctx context.Context, h *profile.Handle, learningID string) (string, error) {
	st, err := e.StoreFor(ctx, h)
	if err != nil {
		return "", err
	}
	l, err := st.GetLearning(ctx, learningID)
	if err != nil {
		return "", err
	}
	b, _ := json.MarshalIndent(l, "", "  ")
	return string(b), nil
}

type scoredID struct {
	id    string
	score float32
}

func topKCosine(vecs map[string][]float32, q []float32, k int) []scoredID {
	if len(vecs) == 0 || len(q) == 0 {
		return nil
	}
	top := make([]scoredID, 0, k+1)
	n := len(q)
	for id, v := range vecs {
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
