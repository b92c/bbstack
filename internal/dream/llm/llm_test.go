package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/b92c/bbstack/internal/config"
)

func TestAnalyze_RejectsFabricatedCitations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := DreamOutput{
			Candidates: []Candidate{
				{
					Action:  "CREATE_NEW",
					Scope:   "repo",
					Kind:    "rule",
					Title:   "Valid grounded rule",
					Content: "Always wrap errors with %w in domain packages.",
					Tags:    []string{"go"},
					Citations: []Citation{
						{SourceType: "session", SourceID: "sess-real-1", Excerpt: "wrapped err"},
					},
				},
				{
					Action:  "CREATE_NEW",
					Scope:   "repo",
					Kind:    "rule",
					Title:   "Hallucinated rule",
					Content: "Invented rule with fake session id.",
					Tags:    []string{"go"},
					Citations: []Citation{
						{SourceType: "session", SourceID: "sess-fake-999", Excerpt: "nothing"},
					},
				},
			},
		}
		b, _ := json.Marshal(out)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": string(b)}},
			},
			"usage": map[string]int{"prompt_tokens": 100, "completion_tokens": 50},
		})
	}))
	defer srv.Close()

	c := NewClient(config.ProviderConfig{
		ID:      "local-test",
		Type:    "openai_compat",
		BaseURL: srv.URL,
		Model:   "test-model",
	}, "key")

	res, usage, err := c.Analyze(context.Background(), "sys", "usr", map[string]bool{"sess-real-1": true})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(res.Candidates) != 1 || res.Candidates[0].Title != "Valid grounded rule" {
		t.Fatalf("expected only 1 verified candidate, got %+v", res.Candidates)
	}
	if usage.InputTokens != 100 {
		t.Fatalf("expected 100 input tokens, got %d", usage.InputTokens)
	}
}
