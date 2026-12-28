package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/policy"
	"github.com/b92c/bbstack/schemas"
)

const maxLLMResponseBytes = 4 << 20 // 4 MiB

type Citation struct {
	SourceType string `json:"source_type"` // session | event
	SourceID   string `json:"source_id"`
	Excerpt    string `json:"excerpt"`
}

type Candidate struct {
	Action           string            `json:"action"` // CREATE_NEW | MERGE_INTO | REINFORCE | CONTRADICT | DISCARD_NOISE
	TargetLearningID string            `json:"target_learning_id,omitempty"`
	Scope            string            `json:"scope,omitempty"` // repo | profile | stack
	Kind             string            `json:"kind,omitempty"`  // rule | decision | anti_pattern | pitfall | preference
	Title            string            `json:"title,omitempty"`
	Content          string            `json:"content,omitempty"`
	Tags             []string          `json:"tags,omitempty"`
	DepConstraints   map[string]string `json:"dep_constraints,omitempty"`
	Citations        []Citation        `json:"citations,omitempty"`
}

type DreamOutput struct {
	Candidates []Candidate `json:"candidates"`
}

type Usage struct {
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

type CriticClient interface {
	Analyze(ctx context.Context, systemPrompt, userPrompt string, validSourceIDs map[string]bool) (DreamOutput, Usage, error)
}

type HTTPClient struct {
	Provider config.ProviderConfig
	APIKey   string
	HTTP     *http.Client
}

func NewClient(p config.ProviderConfig, apiKey string) *HTTPClient {
	timeout := 60 * time.Second
	if p.Type == "ollama" {
		timeout = 180 * time.Second
	}
	return &HTTPClient{
		Provider: p,
		APIKey:   apiKey,
		HTTP:     policy.NewProviderHTTPClient(p, timeout),
	}
}

func (c *HTTPClient) Analyze(ctx context.Context, systemPrompt, userPrompt string, validSourceIDs map[string]bool) (DreamOutput, Usage, error) {
	if err := policy.ValidateProviderConfig(c.Provider); err != nil {
		return DreamOutput{}, Usage{}, err
	}
	var rawJSON string
	var usage Usage
	var err error

	switch c.Provider.Type {
	case "anthropic":
		rawJSON, usage, err = c.callAnthropic(ctx, systemPrompt, userPrompt)
	case "gemini", "vertex_ai":
		rawJSON, usage, err = c.callGemini(ctx, systemPrompt, userPrompt)
	case "openai_compat", "ollama":
		rawJSON, usage, err = c.callOpenAICompat(ctx, systemPrompt, userPrompt)
	default:
		return DreamOutput{}, Usage{}, fmt.Errorf("unsupported provider type %q", c.Provider.Type)
	}
	if err != nil {
		return DreamOutput{}, usage, err
	}

	rawJSON = extractJSONObject(rawJSON)
	var rawDoc any
	if err := json.Unmarshal([]byte(rawJSON), &rawDoc); err != nil {
		return DreamOutput{}, usage, fmt.Errorf("invalid dream JSON output: %w", err)
	}
	if err := config.ValidateAgainstSchema(schemas.DreamOutputSchema, rawDoc); err != nil {
		return DreamOutput{}, usage, fmt.Errorf("dream output schema validation failed: %w", err)
	}
	var out DreamOutput
	if err := json.Unmarshal([]byte(rawJSON), &out); err != nil {
		return DreamOutput{}, usage, fmt.Errorf("invalid dream JSON output: %w", err)
	}

	// Filter out any non-DISCARD_NOISE candidate with fabricated citations (anti-hallucination check).
	verified := make([]Candidate, 0, len(out.Candidates))
	for _, cand := range out.Candidates {
		if cand.Action == "DISCARD_NOISE" {
			verified = append(verified, cand)
			continue
		}
		ok := false
		for _, cit := range cand.Citations {
			if validSourceIDs[cit.SourceID] {
				ok = true
				break
			}
		}
		if ok {
			verified = append(verified, cand)
		}
	}
	out.Candidates = verified
	return out, usage, nil
}

func (c *HTTPClient) callAnthropic(ctx context.Context, sys, usr string) (string, Usage, error) {
	base := c.Provider.BaseURL
	if base == "" {
		base = "https://api.anthropic.com"
	}
	jsonSys := strings.TrimSpace(sys) + "\n\nRespond with a single valid JSON object matching the schema only. Do not include markdown fences, commentary, or any text outside the JSON object."
	payload, _ := json.Marshal(map[string]any{
		"model":       c.Provider.Model,
		"max_tokens":  4096,
		"temperature": 0,
		"system":      jsonSys,
		"messages":    []map[string]string{{"role": "user", "content": usr}},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/v1/messages", bytes.NewReader(payload))
	if err != nil {
		return "", Usage{}, err
	}
	req.Header.Set("x-api-key", c.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", Usage{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return "", Usage{}, fmt.Errorf("anthropic HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxLLMResponseBytes)).Decode(&parsed); err != nil {
		return "", Usage{}, err
	}
	text := ""
	if len(parsed.Content) > 0 {
		text = parsed.Content[0].Text
	}
	inTok := max(0, parsed.Usage.InputTokens)
	outTok := max(0, parsed.Usage.OutputTokens)
	u := Usage{
		InputTokens:  inTok,
		OutputTokens: outTok,
		CostUSD:      estimateCost(inTok, outTok),
	}
	return text, u, nil
}

func (c *HTTPClient) callGemini(ctx context.Context, sys, usr string) (string, Usage, error) {
	base := c.Provider.BaseURL
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", strings.TrimRight(base, "/"), url.PathEscape(c.Provider.Model))
	payload, _ := json.Marshal(map[string]any{
		"systemInstruction": map[string]any{"parts": []map[string]string{{"text": sys}}},
		"contents":          []map[string]any{{"role": "user", "parts": []map[string]string{{"text": usr}}}},
		"generationConfig":  map[string]any{"responseMimeType": "application/json", "maxOutputTokens": 4096},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", Usage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("x-goog-api-key", c.APIKey)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", Usage{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return "", Usage{}, fmt.Errorf("gemini HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxLLMResponseBytes)).Decode(&parsed); err != nil {
		return "", Usage{}, err
	}
	text := ""
	if len(parsed.Candidates) > 0 && len(parsed.Candidates[0].Content.Parts) > 0 {
		text = parsed.Candidates[0].Content.Parts[0].Text
	}
	inTok := max(0, parsed.UsageMetadata.PromptTokenCount)
	outTok := max(0, parsed.UsageMetadata.CandidatesTokenCount)
	u := Usage{
		InputTokens:  inTok,
		OutputTokens: outTok,
		CostUSD:      estimateCost(inTok, outTok),
	}
	return text, u, nil
}

var ollamaDreamJSONSchema = map[string]any{
	"type":     "object",
	"required": []string{"candidates"},
	"properties": map[string]any{
		"candidates": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type":     "object",
				"required": []string{"action", "target_learning_id", "scope", "kind", "title", "content", "tags", "citations"},
				"properties": map[string]any{
					"action":             map[string]any{"type": "string", "enum": []string{"CREATE_NEW", "MERGE_INTO", "REINFORCE", "CONTRADICT", "DISCARD_NOISE"}},
					"target_learning_id": map[string]any{"type": "string"},
					"scope":              map[string]any{"type": "string", "enum": []string{"repo", "profile", "stack"}},
					"kind":               map[string]any{"type": "string", "enum": []string{"rule", "decision", "anti_pattern", "pitfall", "preference"}},
					"title":              map[string]any{"type": "string"},
					"content":            map[string]any{"type": "string"},
					"tags":               map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"citations": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type":     "object",
							"required": []string{"source_type", "source_id", "excerpt"},
							"properties": map[string]any{
								"source_type": map[string]any{"type": "string", "enum": []string{"session", "event"}},
								"source_id":   map[string]any{"type": "string"},
								"excerpt":     map[string]any{"type": "string"},
							},
						},
					},
				},
			},
		},
	},
}

func (c *HTTPClient) callOpenAICompat(ctx context.Context, sys, usr string) (string, Usage, error) {
	base := c.Provider.BaseURL
	if base == "" {
		if c.Provider.Type == "ollama" {
			base = "http://127.0.0.1:11434/v1"
		} else {
			base = "https://api.openai.com/v1"
		}
	}
	responseFormat := map[string]any{"type": "json_object"}
	if c.Provider.Type == "ollama" {
		responseFormat = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "dream_output",
				"schema": ollamaDreamJSONSchema,
			},
		}
	}
	payload, _ := json.Marshal(map[string]any{
		"model":           c.Provider.Model,
		"max_tokens":      4096,
		"temperature":     0,
		"response_format": responseFormat,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": usr},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", Usage{}, err
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", Usage{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return "", Usage{}, fmt.Errorf("openai_compat HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxLLMResponseBytes)).Decode(&parsed); err != nil {
		return "", Usage{}, err
	}
	text := ""
	if len(parsed.Choices) > 0 {
		text = parsed.Choices[0].Message.Content
	}
	inTok := max(0, parsed.Usage.PromptTokens)
	outTok := max(0, parsed.Usage.CompletionTokens)
	u := Usage{
		InputTokens:  inTok,
		OutputTokens: outTok,
		CostUSD:      estimateCost(inTok, outTok),
	}
	if c.Provider.Type == "ollama" {
		u.CostUSD = 0
	}
	return text, u, nil
}

func estimateCost(inTok, outTok int) float64 {
	if inTok < 0 {
		inTok = 0
	}
	if outTok < 0 {
		outTok = 0
	}
	// Conservative default estimate ($0.50/1M in, $2.00/1M out)
	return (float64(inTok)*0.50 + float64(outTok)*2.00) / 1_000_000.0
}

func extractJSONObject(s string) string {
	s = stripMarkdownFence(s)
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		return s
	}
	start := -1
	depth := 0
	inString := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		if ch == '"' {
			inString = true
			continue
		}
		if ch == '{' {
			if depth == 0 {
				start = i
			}
			depth++
		} else if ch == '}' && depth > 0 {
			depth--
			if depth == 0 && start >= 0 {
				return strings.TrimSpace(s[start : i+1])
			}
		}
	}
	return s
}

func stripMarkdownFence(s string) string {
	s = strings.TrimSpace(s)
	for _, marker := range []string{"```json", "```JSON", "```"} {
		if idx := strings.Index(s, marker); idx >= 0 {
			after := s[idx+len(marker):]
			if end := strings.Index(after, "```"); end >= 0 {
				return strings.TrimSpace(after[:end])
			}
		}
	}
	return s
}
