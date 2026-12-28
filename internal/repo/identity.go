package repo

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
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

	topLevel, dotGitDir, isFastDir, foundDotGit := findDotGit(realCwd)
	if isFastDir {
		if remoteURL, safe := readOriginRemoteFromGitConfig(filepath.Join(dotGitDir, "config")); safe {
			id.IsGit = true
			id.RootPath = topLevel
			id.DisplayName = filepath.Base(topLevel)
			if rel, err := filepath.Rel(topLevel, realCwd); err == nil && rel != "." {
				id.Subpath = filepath.ToSlash(rel)
			}
			commonDir := dotGitDir
			if remoteURL == "" {
				remoteURL, _ = RunGit(ctx, realCwd, "remote", "get-url", "origin")
			}
			assignGitRepoID(&id, ctx, realCwd, topLevel, commonDir, remoteURL)
		} else {
			foundDotGit = true
			isFastDir = false
		}
	}

	if foundDotGit && !isFastDir {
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
			assignGitRepoID(&id, ctx, realCwd, topLevel, commonDir, remoteURL)
		} else {
			id.RepoID = shortHash("path:" + realCwd)
		}
	} else if !foundDotGit {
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

func assignGitRepoID(id *Identity, ctx context.Context, realCwd, topLevel, commonDir, remoteURL string) {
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
}

// findDotGit walks ancestors of realCwd looking for a .git entry.
// It returns isFastDir=true only when .git is a standard non-symlink directory with a valid HEAD
// and no commondir pointer (not a worktree or submodule).
func findDotGit(realCwd string) (topLevel, dotGitPath string, isFastDir, found bool) {
	cur := filepath.Clean(realCwd)
	for {
		candidate := filepath.Join(cur, ".git")
		info, err := os.Lstat(candidate)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return "", "", false, true
			}
			// If cwd is inside .git itself, fall back to RunGit (not a working tree).
			if realCwd == candidate || strings.HasPrefix(realCwd, candidate+string(filepath.Separator)) {
				return "", "", false, true
			}
			// Linked gitdir/worktree has a commondir file; fall back to RunGit.
			if _, err := os.Lstat(filepath.Join(candidate, "commondir")); err == nil {
				return "", "", false, true
			}
			if !hasValidGitHead(filepath.Join(candidate, "HEAD")) {
				return "", "", false, true
			}
			return cur, candidate, true, true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", "", false, false
		}
		cur = parent
	}
}

func hasValidGitHead(headPath string) bool {
	info, err := os.Lstat(headPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 4096 {
		return false
	}
	f, err := os.Open(headPath)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(b)) != ""
}

// readOriginRemoteFromGitConfig reads [remote "origin"] url from .git/config in Go.
// Returns safe=false if complex directives (include, includeIf, url, core.worktree, or multi-url)
// require falling back to RunGit for exact git config evaluation.
func readOriginRemoteFromGitConfig(configPath string) (originURL string, safe bool) {
	info, err := os.Lstat(configPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return "", false
	}
	f, err := os.Open(configPath)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	section := ""
	subSection := ""
	urlCount := 0

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				return "", false
			}
			header := strings.TrimSpace(line[1:end])
			section, subSection = parseGitConfigSection(header)
			if section == "include" || section == "includeif" || section == "url" {
				return "", false
			}
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		if section == "core" && key == "worktree" {
			return "", false
		}
		if section == "remote" && subSection == "origin" && key == "url" {
			val := stripGitConfigValue(line[eq+1:])
			if val == "" {
				return "", false
			}
			urlCount++
			if urlCount > 1 {
				return "", false
			}
			originURL = val
		}
	}
	if sc.Err() != nil {
		return "", false
	}
	return originURL, true
}

func parseGitConfigSection(header string) (section, sub string) {
	if q1 := strings.IndexByte(header, '"'); q1 >= 0 {
		q2 := strings.LastIndexByte(header, '"')
		if q2 > q1 {
			sec := strings.ToLower(strings.TrimSpace(header[:q1]))
			return sec, header[q1+1 : q2]
		}
	}
	if dot := strings.IndexByte(header, '.'); dot >= 0 {
		return strings.ToLower(strings.TrimSpace(header[:dot])), strings.TrimSpace(header[dot+1:])
	}
	return strings.ToLower(strings.TrimSpace(header)), ""
}

func stripGitConfigValue(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '"' {
		if end := strings.LastIndexByte(s[1:], '"'); end >= 0 {
			return s[1 : 1+end]
		}
	}
	for i := 0; i < len(s); i++ {
		if s[i] == '#' || s[i] == ';' {
			return strings.TrimSpace(s[:i])
		}
	}
	return s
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
