package profile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/repo"
)

var slugUnsafeRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// Handle is an opaque, resolver-issued boundary object representing a validated profile.
// Storage, retrieval, capture, and dream packages MUST accept *Handle rather than raw profile strings.
type Handle struct {
	name        string
	quarantined bool
	reason      string
	cfg         config.ProfileConfig
	paths       config.Paths
}

func (h *Handle) Name() string               { return h.name }
func (h *Handle) IsQuarantined() bool        { return h.quarantined }
func (h *Handle) Reason() string             { return h.reason }
func (h *Handle) Config() config.ProfileConfig { return h.cfg }
func (h *Handle) Paths() config.Paths        { return h.paths }

func (h *Handle) DBPath() string {
	if h.quarantined {
		return ""
	}
	return h.paths.ProfileDBPath(h.name)
}

func (h *Handle) OverridesDir() string {
	dir, err := h.verifiedOverridesDir()
	if err != nil {
		return ""
	}
	return dir
}

func (h *Handle) verifiedOverridesDir() (string, error) {
	if h.quarantined {
		return "", fmt.Errorf("profile is quarantined (%s): overrides disabled", h.reason)
	}
	profDir := filepath.Clean(filepath.Join(h.paths.ProfilesConfigDir(), h.name))
	if info, err := os.Lstat(profDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("profile config dir %q must not be a symlink", profDir)
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("stat profile config dir %q: %w", profDir, err)
	}
	realProfDir := evalExistingPrefix(profDir)

	ovDir := filepath.Clean(h.paths.ProfileOverridesDir(h.name))
	if info, err := os.Lstat(ovDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("overrides dir %q must not be a symlink", ovDir)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("overrides dir %q must be a directory", ovDir)
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("stat overrides dir %q: %w", ovDir, err)
	}
	realOvDir := evalExistingPrefix(ovDir)
	if !strings.HasPrefix(realOvDir, realProfDir+string(osPathSeparator)) {
		return "", fmt.Errorf("overrides dir %q resolves outside profile dir %q", realOvDir, realProfDir)
	}
	return realOvDir, nil
}

// OverrideFileForRepo returns a path-traversal-safe override markdown path for the given repo identity.
func (h *Handle) OverrideFileForRepo(id repo.Identity) (string, error) {
	dir, err := h.verifiedOverridesDir()
	if err != nil {
		return "", err
	}
	slugSource := id.CanonicalRemote
	if slugSource == "" {
		slugSource = id.DisplayName
	}
	slug := slugUnsafeRe.ReplaceAllString(slugSource, "_")
	slug = strings.Trim(slug, "._-")
	if slug == "" {
		slug = "repo"
	}
	if len(slug) > 64 {
		slug = slug[:64]
	}
	sum := sha256.Sum256([]byte(id.RepoID))
	suffix := hex.EncodeToString(sum[:4]) // 8 hex chars
	target := filepath.Clean(filepath.Join(dir, slug+"-"+suffix+".md"))

	if !strings.HasPrefix(target, dir+string(osPathSeparator)) {
		return "", fmt.Errorf("override path %q escapes overrides dir %q", target, dir)
	}
	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("override path %q must not be a symlink", target)
		}
		if realTarget, err := filepath.EvalSymlinks(target); err != nil || !strings.HasPrefix(realTarget, dir+string(osPathSeparator)) {
			return "", fmt.Errorf("override path %q resolves outside overrides dir %q", target, dir)
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("stat override path %q: %w", target, err)
	}
	return target, nil
}

const osPathSeparator = filepath.Separator
