package repo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Identity holds the canonical, worktree-safe identity of a repository or directory.
type Identity struct {
	RepoID          string   `json:"repo_id"`
	DisplayName     string   `json:"display_name"`
	CanonicalRemote string   `json:"canonical_remote,omitempty"`
	RootPath        string   `json:"root_path"`
	Subpath         string   `json:"subpath,omitempty"`
	IsGit           bool     `json:"is_git"`
	NativeFiles     []string `json:"native_files,omitempty"` // AGENTS.md, CLAUDE.md, GEMINI.md, etc.
}

var nativeInstructionFiles = []string{
	"AGENTS.md",
	"CLAUDE.md",
	"GEMINI.md",
	".cursorrules",
}

// ResolveIdentity resolves the canonical identity for cwd without modifying the working tree.
func ResolveIdentity(ctx context.Context, cwd string) (Identity, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return Identity{}, err
	}
	realCwd, err := filepath.EvalSymlinks(abs)
	if err != nil {
		realCwd = abs
	}

	id := Identity{
		RootPath:    realCwd,
		DisplayName: filepath.Base(realCwd),
	}

	topLevel, err := RunGit(ctx, realCwd, "rev-parse", "--show-toplevel")
	if err == nil && topLevel != "" {
		id.IsGit = true
		realTop, err := filepath.EvalSymlinks(topLevel)
		if err == nil {
			topLevel = realTop
		}
		id.RootPath = topLevel
		id.DisplayName = filepath.Base(topLevel)
		if rel, err := filepath.Rel(topLevel, realCwd); err == nil && rel != "." {
			id.Subpath = filepath.ToSlash(rel)
		}

		// Resolve common dir so git worktrees share the exact same canonical repo identity.
		commonDir, _ := RunGit(ctx, realCwd, "rev-parse", "--git-common-dir")
		if commonDir != "" && !filepath.IsAbs(commonDir) {
			commonDir = filepath.Clean(filepath.Join(realCwd, commonDir))
		}
		if commonDir != "" {
			if realCommon, err := filepath.EvalSymlinks(commonDir); err == nil {
				commonDir = realCommon
			}
		}

		remoteURL, _ := RunGit(ctx, realCwd, "remote", "get-url", "origin")
		if remoteURL != "" {
			norm := NormalizeRemote(remoteURL)
			id.CanonicalRemote = norm
			id.DisplayName = filepath.Base(norm)
			id.RepoID = shortHash("remote:" + norm)
		} else if rootCommit, err := RunGit(ctx, realCwd, "rev-list", "--max-parents=0", "HEAD"); err == nil && rootCommit != "" {
			firstLine := strings.Split(rootCommit, "\n")[0]
			id.RepoID = shortHash("rootcommit:" + strings.TrimSpace(firstLine))
		} else if commonDir != "" {
			id.RepoID = shortHash("gitdir:" + commonDir)
		} else {
			id.RepoID = shortHash("path:" + topLevel)
		}
	} else {
		id.RepoID = shortHash("path:" + realCwd)
	}

	for _, name := range nativeInstructionFiles {
		candidate := filepath.Join(id.RootPath, name)
		if info, err := os.Lstat(candidate); err == nil && info.Mode().IsRegular() {
			id.NativeFiles = append(id.NativeFiles, name)
		}
	}

	return id, nil
}

// NormalizeRemote normalizes SSH, SCP-like, and HTTPS git remote URLs into host/org/repo.
func NormalizeRemote(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, ".git")
	s = strings.TrimSuffix(s, "/")

	// Handle SCP-like syntax: git@github.com:org/repo
	if !strings.Contains(s, "://") {
		if at := strings.Index(s, "@"); at >= 0 {
			s = s[at+1:]
		}
		if colon := strings.Index(s, ":"); colon >= 0 {
			s = s[:colon] + "/" + s[colon+1:]
		}
		return strings.ToLower(strings.TrimPrefix(s, "/"))
	}

	u, err := url.Parse(s)
	if err != nil {
		return strings.ToLower(s)
	}
	host := strings.ToLower(u.Hostname())
	p := strings.TrimPrefix(u.Path, "/")
	return strings.ToLower(host + "/" + p)
}

func shortHash(input string) string {
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:8]) // 16 hex chars
}
