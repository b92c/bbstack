package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/schemas"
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

func TestSchema_AllowsMinimalDiscardNoiseAndRejectsInvalidCreateNew(t *testing.T) {
	// DISCARD_NOISE with minimal fields (no title/content/citations) must validate cleanly
	validMixed := DreamOutput{
		Candidates: []Candidate{
			{Action: "DISCARD_NOISE"},
			{Action: "DISCARD_NOISE", Title: "ok", Content: "short", Citations: []Citation{}},
			{
				Action:  "CREATE_NEW",
				Scope:   "repo",
				Kind:    "rule",
				Title:   "Use WithWriteTx for SQLite writes",
				Content: "Always wrap multi-statement SQLite mutations in WithWriteTx.",
				Tags:    []string{"sqlite", "go"},
				Citations: []Citation{
					{SourceType: "session", SourceID: "sess-1", Excerpt: "WithWriteTx"},
				},
			},
			{
				Action:           "REINFORCE",
				TargetLearningID: "lrn-123",
				Scope:            "repo",
				Kind:             "rule",
				Title:            "Use WithWriteTx for SQLite writes",
				Content:          "Confirmed again in subsequent session.",
				Tags:             []string{"sqlite"},
				Citations: []Citation{
					{SourceType: "event", SourceID: "evt-2", Excerpt: "tx retry"},
				},
			},
		},
	}
	if err := config.ValidateAgainstSchema(schemas.DreamOutputSchema, validMixed); err != nil {
		t.Fatalf("expected DISCARD_NOISE + CREATE_NEW + REINFORCE to pass schema validation: %v", err)
	}

	// CREATE_NEW missing citations / short title must still fail validation
	invalidCreate := DreamOutput{
		Candidates: []Candidate{
			{
				Action:  "CREATE_NEW",
				Scope:   "repo",
				Kind:    "rule",
				Title:   "bad",
				Content: "too short",
				Tags:    []string{},
			},
		},
	}
	if err := config.ValidateAgainstSchema(schemas.DreamOutputSchema, invalidCreate); err == nil {
		t.Fatal("expected invalid CREATE_NEW candidate to fail schema validation")
	}
}

func TestAnalyze_AnthropicStripsFencesAndPreamble(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("x-api-key") != "ant-key" {
			t.Errorf("missing x-api-key header")
		}
		wrapped := "Sure, here is the consolidated JSON output:\n```json\n" +
			`{"candidates":[{"action":"DISCARD_NOISE"},{"action":"CREATE_NEW","scope":"repo","kind":"pitfall","title":"Guard against nil pointer in handler","content":"Always check nil request body before unmarshaling.","tags":["go"],"citations":[{"source_type":"session","source_id":"sess-ant-1","excerpt":"nil check"}]}]}` +
			"\n```\nLet me know if you need anything else."

		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]string{{"text": wrapped}},
			"usage":   map[string]int{"input_tokens": 200, "output_tokens": 80},
		})
	}))
	defer srv.Close()

	c := NewClient(config.ProviderConfig{
		ID:      "anthropic-test",
		Type:    "anthropic",
		BaseURL: srv.URL,
		Model:   "claude-sonnet-4-5",
	}, "ant-key")

	res, usage, err := c.Analyze(context.Background(), "sys", "usr", map[string]bool{"sess-ant-1": true})
	if err != nil {
		t.Fatalf("Analyze anthropic with fences+preamble: %v", err)
	}
	if len(res.Candidates) != 2 || res.Candidates[0].Action != "DISCARD_NOISE" || res.Candidates[1].Action != "CREATE_NEW" {
		t.Fatalf("unexpected candidates: %+v", res.Candidates)
	}
	if usage.InputTokens != 200 || usage.OutputTokens != 80 || usage.CostUSD <= 0 {
		t.Fatalf("unexpected usage: %+v", usage)
	}

	// Direct extractJSONObject check with nested braces in string and trailing commentary
	raw := `Preamble {"candidates":[{"action":"DISCARD_NOISE","title":"brace {inside} string"}]} trailing {ignored}`
	extracted := extractJSONObject(raw)
	if extracted != `{"candidates":[{"action":"DISCARD_NOISE","title":"brace {inside} string"}]}` {
		t.Fatalf("extractJSONObject mismatch: %q", extracted)
	}
}

func TestAnalyze_RawSchemaValidationEmptyTagsAndOpenAICompatOptions(t *testing.T) {
	var seenTempZero bool
	var seenResponseFormat map[string]any
	responseJSON := `{"candidates":[{"action":"CREATE_NEW","scope":"repo","kind":"rule","title":"Validate raw JSON before struct marshal","content":"Always validate unmarshaled raw JSON so empty tags arrays are preserved.","tags":[],"citations":[{"source_type":"session","source_id":"sess-raw-1","excerpt":"empty tags"}]}]}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody map[string]any
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err == nil {
			if temp, ok := reqBody["temperature"].(float64); ok && temp == 0 {
				seenTempZero = true
			}
			if rf, ok := reqBody["response_format"].(map[string]any); ok {
				seenResponseFormat = rf
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": responseJSON}}},
			"usage":   map[string]int{"prompt_tokens": 50, "completion_tokens": 30},
		})
	}))
	defer srv.Close()

	c := NewClient(config.ProviderConfig{
		ID:      "ollama-test",
		Type:    "ollama",
		BaseURL: srv.URL,
		Model:   "qwen2.5:3b",
	}, "")
	if c.HTTP.Timeout != 180*time.Second {
		t.Fatalf("expected 180s client timeout for local ollama loads, got %v", c.HTTP.Timeout)
	}

	res, usage, err := c.Analyze(context.Background(), "sys", "usr", map[string]bool{"sess-raw-1": true})
	if err != nil {
		t.Fatalf("expected CREATE_NEW with empty tags:[] to pass raw schema validation: %v", err)
	}
	if !seenTempZero {
		t.Fatal("expected temperature=0 in callOpenAICompat request payload")
	}
	if seenResponseFormat["type"] != "json_schema" {
		t.Fatalf("expected ollama response_format.type == json_schema, got %+v", seenResponseFormat)
	}
	js, _ := seenResponseFormat["json_schema"].(map[string]any)
	if js == nil || js["name"] != "dream_output" || js["schema"] == nil {
		t.Fatalf("expected json_schema.name=dream_output with schema, got %+v", seenResponseFormat)
	}
	if len(res.Candidates) != 1 || res.Candidates[0].Action != "CREATE_NEW" {
		t.Fatalf("unexpected candidates: %+v", res.Candidates)
	}
	if usage.CostUSD != 0 {
		t.Fatalf("expected 0 cost for ollama, got %v", usage.CostUSD)
	}

	// Generic openai_compat keeps response_format.type == "json_object" and 60s timeout
	compat := NewClient(config.ProviderConfig{
		ID:      "compat-test",
		Type:    "openai_compat",
		BaseURL: srv.URL,
		Model:   "gpt-4o-mini",
	}, "key")
	if compat.HTTP.Timeout != 60*time.Second {
		t.Fatalf("expected 60s client timeout for remote openai_compat, got %v", compat.HTTP.Timeout)
	}
	if _, _, err := compat.Analyze(context.Background(), "sys", "usr", map[string]bool{"sess-raw-1": true}); err != nil {
		t.Fatalf("openai_compat Analyze: %v", err)
	}
	if seenResponseFormat["type"] != "json_object" {
		t.Fatalf("expected openai_compat response_format.type == json_object, got %+v", seenResponseFormat)
	}

	for _, bad := range []string{`{"candidates": null}`, `{}`} {
		responseJSON = bad
		if _, _, err := c.Analyze(context.Background(), "sys", "usr", map[string]bool{"sess-raw-1": true}); err == nil {
			t.Fatalf("expected %s to fail schema validation", bad)
		}
	}
}
