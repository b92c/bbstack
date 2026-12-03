package embeddings

import "testing"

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
