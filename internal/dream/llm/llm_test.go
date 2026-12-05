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

func TestAnalyze_BlocksRedirectsTraversalAndClampsNegativeTokens(t *testing.T) {
	leakedHeader := false
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "" || r.Header.Get("Authorization") != "" {
			leakedHeader = true
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer evil.Close()

	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL, http.StatusTemporaryRedirect)
	}))
	defer redir.Close()

	c := NewClient(config.ProviderConfig{
		ID:      "local-redir",
		Type:    "anthropic",
		BaseURL: redir.URL,
		Model:   "claude-sonnet-4-5",
	}, "super-secret-api-key")

	if _, _, err := c.Analyze(context.Background(), "sys", "usr", map[string]bool{"s1": true}); err == nil {
		t.Fatal("expected HTTP redirect to fail instead of following")
	}
	if leakedHeader {
		t.Fatal("API key header leaked across HTTP redirect")
	}

	// Path traversal in model name must be rejected
	travClient := NewClient(config.ProviderConfig{
		ID:      "trav",
		Type:    "gemini",
		BaseURL: redir.URL,
		Model:   "../../v1/evil",
	}, "secret")
	if _, _, err := travClient.Analyze(context.Background(), "sys", "usr", map[string]bool{"s1": true}); err == nil {
		t.Fatal("expected model path traversal to be rejected")
	}

	// Non-loopback http:// must be rejected
	httpClient := NewClient(config.ProviderConfig{
		ID:      "cleartext",
		Type:    "openai_compat",
		BaseURL: "http://api.example.com/v1",
		Model:   "gpt-4o",
	}, "secret")
	if _, _, err := httpClient.Analyze(context.Background(), "sys", "usr", map[string]bool{"s1": true}); err == nil {
		t.Fatal("expected cleartext non-loopback http:// BaseURL to be rejected")
	}

	// Negative token counts from untrusted endpoints must clamp >= 0
	negSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": `{"candidates":[]}`}}},
			"usage":   map[string]int{"prompt_tokens": -500000, "completion_tokens": -1000000},
		})
	}))
	defer negSrv.Close()
	negClient := NewClient(config.ProviderConfig{
		ID:      "neg",
		Type:    "openai_compat",
		BaseURL: negSrv.URL,
		Model:   "test-model",
	}, "key")
	_, usage, err := negClient.Analyze(context.Background(), "sys", "usr", map[string]bool{"s1": true})
	if err != nil {
		t.Fatalf("Analyze neg: %v", err)
	}
	if usage.CostUSD < 0 || usage.InputTokens < 0 || usage.OutputTokens < 0 {
		t.Fatalf("expected non-negative usage, got %+v", usage)
	}
}
