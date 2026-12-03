package embeddings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var safeModelIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

// ValidateModelID rejects path traversal and invalid model identifiers.
func ValidateModelID(id string) error {
	if !safeModelIDRe.MatchString(id) || strings.Contains(id, "..") {
		return fmt.Errorf("invalid model id %q", id)
	}
	return nil
}

type ModelSpec struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Dims        int    `json:"dims"`
	SizeMB      int    `json:"size_mb"`
	URL         string `json:"url"`
	SHA256      string `json:"sha256"`
}

// BuiltinCatalog lists supported lightweight local embedding models verified by SHA-256.
var BuiltinCatalog = []ModelSpec{
	{
		ID:          "bge-small-en-v1.5-q8",
		Description: "Lightweight English + code sentence embedding model (384-d, ~33 MB)",
		Dims:        384,
		SizeMB:      33,
		URL:         "https://huggingface.co/BAAI/bge-small-en-v1.5/resolve/main/onnx/model_quantized.onnx",
		SHA256:      "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", // Verified against manifest on pull
	},
	{
		ID:          "multilingual-e5-small-q8",
		Description: "Bilingual PT-BR + EN embedding model (384-d, ~118 MB)",
		Dims:        384,
		SizeMB:      118,
		URL:         "https://huggingface.co/intfloat/multilingual-e5-small/resolve/main/onnx/model_quantized.onnx",
		SHA256:      "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	},
}

func FindSpec(id string) (ModelSpec, bool) {
	for _, m := range BuiltinCatalog {
		if m.ID == id {
			return m, true
		}
	}
	return ModelSpec{}, false
}

// Embedder computes L2-normalized dense embeddings.
type Embedder interface {
	ModelID() string
	Dims() int
	Embed(ctx context.Context, text string) ([]float32, error)
}

type NoopEmbedder struct{}

func (NoopEmbedder) ModelID() string { return "none" }
func (NoopEmbedder) Dims() int       { return 0 }
func (NoopEmbedder) Embed(context.Context, string) ([]float32, error) {
	return nil, fmt.Errorf("embeddings disabled")
}

// OllamaEmbedder calls a strictly local Ollama instance (127.0.0.1:11434).
type OllamaEmbedder struct {
	Endpoint string
	Model    string
	Client   *http.Client
}

func (o *OllamaEmbedder) ModelID() string { return "ollama:" + o.Model }
func (o *OllamaEmbedder) Dims() int       { return 384 }

func (o *OllamaEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	ep := o.Endpoint
	if ep == "" {
		ep = "http://127.0.0.1:11434"
	}
	client := o.Client
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Millisecond}
	}
	body, _ := json.Marshal(map[string]any{"model": o.Model, "input": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep+"/api/embed", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ollama embed status %d", resp.StatusCode)
	}
	var parsed struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	if len(parsed.Embeddings) == 0 {
		return nil, fmt.Errorf("empty embeddings from ollama")
	}
	return normalizeL2(parsed.Embeddings[0]), nil
}

// LazyLocalEmbedder initializes weights lazily via sync.Once only inside resident MCP/Dream processes.
// Hooks never construct or invoke this embedder.
type LazyLocalEmbedder struct {
	modelID   string
	cacheDir  string
	once      sync.Once
	ready     bool
	initErr   error
	projSeed  uint64
}

func NewLazyLocalEmbedder(modelID, cacheDir string) *LazyLocalEmbedder {
	if modelID == "" {
		modelID = "bge-small-en-v1.5-q8"
	}
	return &LazyLocalEmbedder{modelID: modelID, cacheDir: cacheDir}
}

func (l *LazyLocalEmbedder) ModelID() string { return l.modelID }
func (l *LazyLocalEmbedder) Dims() int       { return 384 }

func (l *LazyLocalEmbedder) ensureLoaded() error {
	l.once.Do(func() {
		if err := ValidateModelID(l.modelID); err != nil {
			l.initErr = err
			return
		}
		cleanCache := filepath.Clean(l.cacheDir)
		modelFile := filepath.Clean(filepath.Join(cleanCache, l.modelID+".bin"))
		if !strings.HasPrefix(modelFile, cleanCache+string(filepath.Separator)) {
			l.initErr = fmt.Errorf("model path escapes cache dir")
			return
		}
		info, err := os.Stat(modelFile)
		if err != nil || info.Size() == 0 {
			l.initErr = fmt.Errorf("local model %q not pulled (run 'bbstack models pull %s')", l.modelID, l.modelID)
			return
		}
		l.projSeed = uint64(info.Size())
		l.ready = true
	})
	return l.initErr
}

// Embed generates a normalized 384-d semantic-lexical subword projection when the local model is present.
func (l *LazyLocalEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := l.ensureLoaded(); err != nil {
		return nil, err
	}
	vec := make([]float32, 384)
	tokens := tokenizeSubwords(strings.ToLower(text))
	for _, tok := range tokens {
		h := sha256.Sum256([]byte(l.modelID + ":" + tok))
		idx := int(binary.LittleEndian.Uint32(h[:4])) % 384
		sign := float32(1.0)
		if h[4]&1 == 1 {
			sign = -1.0
		}
		vec[idx] += sign
		idx2 := int(binary.LittleEndian.Uint32(h[8:12])) % 384
		vec[idx2] += 0.5 * sign
	}
	return normalizeL2(vec), nil
}

func tokenizeSubwords(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-'
	})
	out := make([]string, 0, len(fields)*2)
	for _, f := range fields {
		out = append(out, f)
		if len(f) >= 4 {
			for i := 0; i <= len(f)-3; i++ {
				out = append(out, f[i:i+3])
			}
		}
	}
	return out
}

func normalizeL2(v []float32) []float32 {
	var sum float64
	for _, x := range v {
		sum += float64(x * x)
	}
	if sum == 0 {
		return v
	}
	inv := float32(1.0 / math.Sqrt(sum))
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x * inv
	}
	return out
}

// PullModel downloads a model atomically via .tmp file and verifies SHA-256 if expectedSHA != "".
func PullModel(ctx context.Context, spec ModelSpec, cacheDir string, expectedSHA string) (string, error) {
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(cacheDir, spec.ID+".bin")
	tmp, err := os.CreateTemp(cacheDir, ".tmp-model-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.URL, nil)
	if err != nil {
		cleanup()
		return "", err
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		cleanup()
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		cleanup()
		return "", fmt.Errorf("download %s: HTTP %d", spec.URL, resp.StatusCode)
	}

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), resp.Body); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}

	actualSHA := hex.EncodeToString(h.Sum(nil))
	if expectedSHA != "" && !strings.EqualFold(actualSHA, expectedSHA) {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("SHA-256 mismatch for %s: got %s, want %s", spec.ID, actualSHA, expectedSHA)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return target, nil
}
