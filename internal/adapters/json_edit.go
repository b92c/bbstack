package adapters

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// EditJSONFile safely reads an existing JSON config as map[string]any, creates a .bbstack.bak backup,
// applies mutate(root), and writes atomically via temp file + rename on the symlink-resolved target.
func EditJSONFile(path string, mutate func(root map[string]any) error) error {
	targetPath := filepath.Clean(path)
	if realTarget, err := filepath.EvalSymlinks(targetPath); err == nil {
		targetPath = realTarget
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o700); err != nil {
		return err
	}
	if realDir, err := filepath.EvalSymlinks(filepath.Dir(targetPath)); err == nil {
		targetPath = filepath.Join(realDir, filepath.Base(targetPath))
	}

	root := make(map[string]any)
	raw, err := os.ReadFile(targetPath)
	if err == nil && len(bytes.TrimSpace(raw)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&root); err != nil {
			return fmt.Errorf("parse existing JSON %s: %w", path, err)
		}
		if root == nil {
			root = make(map[string]any)
		}
		bakPath := targetPath + ".bbstack.bak"
		if f, bErr := os.OpenFile(bakPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); bErr == nil {
			_, wErr := f.Write(raw)
			cErr := f.Close()
			if wErr != nil {
				return fmt.Errorf("write backup %s: %w", bakPath, wErr)
			}
			if cErr != nil {
				return fmt.Errorf("close backup %s: %w", bakPath, cErr)
			}
		} else if !os.IsExist(bErr) {
			return fmt.Errorf("create backup %s: %w", bakPath, bErr)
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

	tmp, err := os.CreateTemp(filepath.Dir(targetPath), ".tmp-bbstack-*")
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
	return os.Rename(tmpName, targetPath)
}

func EnsureMap(parent map[string]any, key string) (map[string]any, error) {
	raw, exists := parent[key]
	if !exists || raw == nil {
		m := make(map[string]any)
		parent[key] = m
		return m, nil
	}
	existing, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected JSON object for %q, got %T", key, raw)
	}
	return existing, nil
}
