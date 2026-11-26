package adapters

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// EditJSONFile safely reads an existing JSON config as map[string]any, creates a .bbstack.bak backup,
// applies mutate(root), and writes atomically via temp file + rename.
func EditJSONFile(path string, mutate func(root map[string]any) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	root := make(map[string]any)
	raw, err := os.ReadFile(path)
	if err == nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, &root); err != nil {
			return fmt.Errorf("parse existing JSON %s: %w", path, err)
		}
		bakPath := path + ".bbstack.bak"
		if _, statErr := os.Stat(bakPath); os.IsNotExist(statErr) {
			if err := os.WriteFile(bakPath, raw, 0o600); err != nil {
				return fmt.Errorf("write backup %s: %w", bakPath, err)
			}
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}

	if err := mutate(root); err != nil {
		return err
	}

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')

	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-bbstack-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func EnsureMap(parent map[string]any, key string) map[string]any {
	if existing, ok := parent[key].(map[string]any); ok && existing != nil {
		return existing
	}
	m := make(map[string]any)
	parent[key] = m
	return m
}
