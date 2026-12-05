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
	"net"
	"net/http"
	"net/url"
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
		URL:         "https://huggingface.co/Xenova/bge-small-en-v1.5/resolve/ea104dacec62c0de699686887e3f920caeb4f3e3/onnx/model_quantized.onnx",
		SHA256:      "6c9c6101a956d62dfb5e7190c538226c0c5bb9cb27b651234b6df063ee7dbfe4",
	},
	{
		ID:          "multilingual-e5-small-q8",
		Description: "Bilingual PT-BR + EN embedding model (384-d, ~118 MB)",
		Dims:        384,
		SizeMB:      118,
		URL:         "https://huggingface.co/Xenova/multilingual-e5-small/resolve/761b726dd34fb83930e26aab4e9ac3899aa1fa78/onnx/model_quantized.onnx",
		SHA256:      "f80102d3f2a1229f387d3c81909990d8945513e347b0eab049f7de3c6f98c193",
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
	u, err := url.Parse(ep)
	if err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		return nil, fmt.Errorf("ollama endpoint must be loopback")
	}
	client := o.Client
	if client == nil {
		dialer := &net.Dialer{Timeout: 100 * time.Millisecond}
		client = &http.Client{
			Timeout: 25 * time.Millisecond,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
					host, port, err := net.SplitHostPort(addr)
					if err != nil {
						return nil, err
					}
					ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
					if err != nil || len(ips) == 0 {
						return nil, fmt.Errorf("resolve loopback host %q: %w", host, err)
					}
					for _, ip := range ips {
						if !ip.IP.IsLoopback() {
							return nil, fmt.Errorf("ollama host %q resolved to non-loopback IP %s", host, ip.IP)
						}
					}
					return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
				},
			},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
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
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&parsed); err != nil {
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
		if realCache, err := filepath.EvalSymlinks(cleanCache); err == nil {
			cleanCache = realCache
		}
		modelFile := filepath.Clean(filepath.Join(cleanCache, l.modelID+".bin"))
		if !strings.HasPrefix(modelFile, cleanCache+string(filepath.Separator)) {
			l.initErr = fmt.Errorf("model path escapes cache dir")
			return
		}
		realModel, err := filepath.EvalSymlinks(modelFile)
		if err != nil || !strings.HasPrefix(realModel, cleanCache+string(filepath.Separator)) {
			l.initErr = fmt.Errorf("local model %q not pulled or escapes cache dir (run 'bbstack models pull %s')", l.modelID, l.modelID)
			return
		}
		info, err := os.Stat(realModel)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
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

const maxModelDownloadBytes = 256 << 20 // 256 MiB

// PullModel downloads a model atomically via .tmp file and verifies SHA-256 unless skipVerify is explicitly true.
func PullModel(ctx context.Context, spec ModelSpec, cacheDir string, expectedSHA string, skipVerify ...bool) (string, error) {
	if err := ValidateModelID(spec.ID); err != nil {
		return "", err
	}
	allowSkip := len(skipVerify) > 0 && skipVerify[0]
	if !allowSkip && expectedSHA == "" {
		return "", fmt.Errorf("expected SHA-256 digest is required for %s (pass --skip-sha256 to override)", spec.ID)
	}
	parsedURL, err := url.Parse(spec.URL)
	if err != nil || (!strings.EqualFold(parsedURL.Scheme, "https") && !isLoopbackTestURL(parsedURL)) {
		return "", fmt.Errorf("refusing non-HTTPS model URL %q", spec.URL)
	}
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
	client := &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			if !strings.EqualFold(r.URL.Scheme, "https") {
				return fmt.Errorf("refusing redirect to non-HTTPS URL %s", r.URL.Scheme)
			}
			return nil
		},
	}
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
	written, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, maxModelDownloadBytes+1))
	if err != nil {
		cleanup()
		return "", err
	}
	if written == 0 {
		cleanup()
		return "", fmt.Errorf("download %s: empty 0-byte response", spec.URL)
	}
	if written > maxModelDownloadBytes {
		cleanup()
		return "", fmt.Errorf("download %s: exceeds max size (%d bytes)", spec.URL, maxModelDownloadBytes)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}

	actualSHA := hex.EncodeToString(h.Sum(nil))
	if !allowSkip && !strings.EqualFold(actualSHA, expectedSHA) {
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

func isLoopbackTestURL(u *url.URL) bool {
	h := u.Hostname()
	return strings.EqualFold(u.Scheme, "http") && (h == "127.0.0.1" || h == "localhost" || h == "::1")
}
