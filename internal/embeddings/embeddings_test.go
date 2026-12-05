package embeddings

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestValidateModelID_RejectsTraversal(t *testing.T) {
	bad := []string{"", "../evil", "foo/bar", "a\\b", "model..bin", ".hidden"}
	for _, id := range bad {
		if err := ValidateModelID(id); err == nil {
			t.Errorf("expected ValidateModelID(%q) to fail", id)
		}
	}
	good := []string{"bge-small-en-v1.5-q8", "multilingual-e5-small-q8"}
	for _, id := range good {
		if err := ValidateModelID(id); err != nil {
			t.Errorf("expected ValidateModelID(%q) to pass, got %v", id, err)
		}
	}
}

func TestPullModel_HardeningChecks(t *testing.T) {
	ctx := context.Background()
	cacheDir := t.TempDir()

	// 1. Traversal spec.ID rejected inside PullModel
	if _, err := PullModel(ctx, ModelSpec{ID: "../evil", URL: "https://example.com/m.bin"}, cacheDir, "abc"); err == nil {
		t.Fatal("expected PullModel to reject traversal ID")
	}

	// 2. Empty expectedSHA rejected unless skipVerify=true
	if _, err := PullModel(ctx, ModelSpec{ID: "m1", URL: "https://example.com/m.bin"}, cacheDir, ""); err == nil {
		t.Fatal("expected PullModel to require non-empty SHA-256")
	}

	// 3. 0-byte response rejected even with empty-string SHA-256 or skipVerify
	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer emptySrv.Close()
	if _, err := PullModel(ctx, ModelSpec{ID: "m1", URL: emptySrv.URL}, cacheDir, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"); err == nil {
		t.Fatal("expected PullModel to reject 0-byte download")
	}
}
