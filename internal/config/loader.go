package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// LoadGlobal loads ~/.config/bbstack/config.yaml.
func LoadGlobal(p Paths) (GlobalConfig, error) {
	b, err := os.ReadFile(p.ConfigFile())
	if err != nil {
		return GlobalConfig{}, fmt.Errorf("read global config (%s): %w", p.ConfigFile(), err)
	}
	return LoadAndValidateGlobal(p.ConfigFile(), b)
}

// SaveGlobal writes config.yaml atomically after validation.
func SaveGlobal(p Paths, cfg GlobalConfig) error {
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	if _, err := LoadAndValidateGlobal(p.ConfigFile(), b); err != nil {
		return err
	}
	return writeFileAtomic(p.ConfigFile(), b, 0o600)
}

// LoadProfile loads profiles/<name>/profile.yaml.
func LoadProfile(p Paths, name string) (ProfileConfig, error) {
	fpath := p.ProfileConfigFile(name)
	b, err := os.ReadFile(fpath)
	if err != nil {
		return ProfileConfig{}, fmt.Errorf("read profile %q (%s): %w", name, fpath, err)
	}
	return LoadAndValidateProfile(fpath, b)
}

// SaveProfile writes profiles/<name>/profile.yaml atomically after validation.
func SaveProfile(p Paths, cfg ProfileConfig) error {
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	fpath := p.ProfileConfigFile(cfg.Name)
	if _, err := LoadAndValidateProfile(fpath, b); err != nil {
		return err
	}
	for _, dir := range []string{
		filepath.Dir(fpath),
		p.ProfileOverridesDir(cfg.Name),
		p.ProfileSkillsDir(cfg.Name),
		p.ProfileDataDir(cfg.Name),
		p.ProfileBackupsDir(cfg.Name),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return writeFileAtomic(fpath, b, 0o600)
}

func writeFileAtomic(target string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, target)
}
