package config

import (
	"os"
	"path/filepath"
)

// Paths holds all resolved XDG directories for bbstack.
type Paths struct {
	ConfigDir string // ~/.config/bbstack
	DataDir   string // ~/.local/share/bbstack
	StateDir  string // ~/.local/state/bbstack
}

// ResolvePaths resolves XDG-compliant directories.
// If BBSTACK_HOME is set, all three directories are isolated under it (ideal for tests and sandboxing).
func ResolvePaths() (Paths, error) {
	if homeOverride := os.Getenv("BBSTACK_HOME"); homeOverride != "" {
		abs, err := filepath.Abs(homeOverride)
		if err != nil {
			return Paths{}, err
		}
		return Paths{
			ConfigDir: filepath.Join(abs, "config"),
			DataDir:   filepath.Join(abs, "data"),
			StateDir:  filepath.Join(abs, "state"),
		}, nil
	}

	userHome, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}

	cfgHome := os.Getenv("XDG_CONFIG_HOME")
	if cfgHome == "" || !filepath.IsAbs(cfgHome) {
		cfgHome = filepath.Join(userHome, ".config")
	}

	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" || !filepath.IsAbs(dataHome) {
		dataHome = filepath.Join(userHome, ".local", "share")
	}

	stateHome := os.Getenv("XDG_STATE_HOME")
	if stateHome == "" || !filepath.IsAbs(stateHome) {
		stateHome = filepath.Join(userHome, ".local", "state")
	}

	return Paths{
		ConfigDir: filepath.Join(cfgHome, "bbstack"),
		DataDir:   filepath.Join(dataHome, "bbstack"),
		StateDir:  filepath.Join(stateHome, "bbstack"),
	}, nil
}

func (p Paths) ConfigFile() string {
	return filepath.Join(p.ConfigDir, "config.yaml")
}

func (p Paths) SkillsDir() string {
	return filepath.Join(p.ConfigDir, "skills")
}

func (p Paths) DocsDir() string {
	return filepath.Join(p.ConfigDir, "docs")
}

func (p Paths) PacksDir() string {
	return filepath.Join(p.ConfigDir, "packs")
}

func (p Paths) ProfilesConfigDir() string {
	return filepath.Join(p.ConfigDir, "profiles")
}

func (p Paths) ProfileConfigFile(name string) string {
	return filepath.Join(p.ProfilesConfigDir(), name, "profile.yaml")
}

func (p Paths) ProfileOverridesDir(name string) string {
	return filepath.Join(p.ProfilesConfigDir(), name, "overrides")
}

func (p Paths) ProfileSkillsDir(name string) string {
	return filepath.Join(p.ProfilesConfigDir(), name, "skills")
}

func (p Paths) ProfileDataDir(name string) string {
	return filepath.Join(p.DataDir, "profiles", name)
}

func (p Paths) ProfileDBPath(name string) string {
	return filepath.Join(p.ProfileDataDir(name), "memory.db")
}

func (p Paths) ProfileBackupsDir(name string) string {
	return filepath.Join(p.ProfileDataDir(name), "backups")
}

func (p Paths) ModelsCacheDir() string {
	return filepath.Join(p.DataDir, "cache", "models")
}

func (p Paths) IndexCacheDir() string {
	return filepath.Join(p.DataDir, "cache", "index")
}

func (p Paths) AuditLogPath() string {
	return filepath.Join(p.StateDir, "audit.log")
}

// ProfileAuditLogPath returns a profile-isolated audit log path under StateDir.
func (p Paths) ProfileAuditLogPath(profileName string) string {
	base := filepath.Base(profileName)
	if base == "" || base == "." || base == ".." {
		base = "quarantine"
	}
	return filepath.Join(p.StateDir, "audit-"+base+".log")
}

func (p Paths) DreamLogPath() string {
	return filepath.Join(p.StateDir, "dream.log")
}

func (p Paths) DreamLockPath(profileName string) string {
	return filepath.Join(p.StateDir, "dream-"+profileName+".lock")
}

// EnsureLayout creates the base XDG directory tree and a defensive .gitignore in ConfigDir.
func (p Paths) EnsureLayout() error {
	dirs := []string{
		p.ConfigDir,
		p.SkillsDir(),
		p.DocsDir(),
		p.PacksDir(),
		p.ProfilesConfigDir(),
		p.ModelsCacheDir(),
		p.IndexCacheDir(),
		p.StateDir,
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	gitignorePath := filepath.Join(p.ConfigDir, ".gitignore")
	if _, err := os.Stat(gitignorePath); os.IsNotExist(err) {
		content := "# Defensive bbstack .gitignore\nprofiles/work/\n*.db\n*.db-wal\n*.db-shm\n*.key\n*.log\n*.bak\n"
		if err := os.WriteFile(gitignorePath, []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}
