package repo

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// StackFingerprint describes detected languages, manifest files, and dependencies.
type StackFingerprint struct {
	Languages    []string          `json:"languages"`
	Manifests    []string          `json:"manifests"`
	Dependencies map[string]string `json:"dependencies"`
	ChangedFiles []string          `json:"changed_files,omitempty"`
}

var manifestFiles = []string{
	"go.mod",
	"go.work",
	"package.json",
	"pyproject.toml",
	"requirements.txt",
	"Cargo.toml",
	"composer.json",
	"Dockerfile",
	"docker-compose.yml",
	"docker-compose.yaml",
}

// DetectStack inspects cwd up to id.RootPath (supporting monorepos) and caches the result if cacheDir != "".
func DetectStack(ctx context.Context, id Identity, cwd string, cacheDir string) StackFingerprint {
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		absCwd = cwd
	}
	if real, err := filepath.EvalSymlinks(absCwd); err == nil {
		absCwd = real
	}

	dirs := walkUpToRoot(absCwd, id.RootPath)
	fp := StackFingerprint{
		Dependencies: make(map[string]string),
	}

	// Collect changed files via non-blocking git status if inside a git repo.
	if id.IsGit {
		if out, err := RunGit(ctx, id.RootPath, "status", "--porcelain"); err == nil && out != "" {
			for _, line := range strings.Split(out, "\n") {
				if len(line) > 3 {
					fp.ChangedFiles = append(fp.ChangedFiles, strings.TrimSpace(line[3:]))
				}
			}
		}
	}

	// Check cache key based on manifest mtimes + sizes.
	cacheKey := computeStackCacheKey(id.RepoID, absCwd, dirs)
	if cacheDir != "" && cacheKey != "" {
		cacheFile := filepath.Join(cacheDir, cacheKey+".json")
		if b, err := os.ReadFile(cacheFile); err == nil {
			var cached StackFingerprint
			if json.Unmarshal(b, &cached) == nil {
				cached.ChangedFiles = fp.ChangedFiles
				if cached.Dependencies == nil {
					cached.Dependencies = make(map[string]string)
				}
				return cached
			}
		}
	}

	langSet := make(map[string]struct{})
	manifestSet := make(map[string]struct{})

	// Walk from closest directory (cwd) up to root so closer monorepo manifests win.
	for _, dir := range dirs {
		for _, mf := range manifestFiles {
			full := filepath.Join(dir, mf)
			info, err := os.Stat(full)
			if err != nil || info.IsDir() {
				continue
			}
			rel, _ := filepath.Rel(id.RootPath, full)
			manifestSet[filepath.ToSlash(rel)] = struct{}{}
			parseManifest(mf, full, langSet, fp.Dependencies)
		}
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".tf") {
					langSet["terraform"] = struct{}{}
					manifestSet["*.tf"] = struct{}{}
					break
				}
			}
		}
	}

	for l := range langSet {
		fp.Languages = append(fp.Languages, l)
	}
	for m := range manifestSet {
		fp.Manifests = append(fp.Manifests, m)
	}
	slices.Sort(fp.Languages)
	slices.Sort(fp.Manifests)

	if cacheDir != "" && cacheKey != "" {
		_ = os.MkdirAll(cacheDir, 0o700)
		if b, err := json.Marshal(fp); err == nil {
			_ = os.WriteFile(filepath.Join(cacheDir, cacheKey+".json"), b, 0o600)
		}
	}
	return fp
}

func walkUpToRoot(cwd, root string) []string {
	var dirs []string
	cur := filepath.Clean(cwd)
	rootClean := filepath.Clean(root)
	for {
		dirs = append(dirs, cur)
		if cur == rootClean {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur || !strings.HasPrefix(cur, rootClean) {
			break
		}
		cur = parent
	}
	return dirs
}

func computeStackCacheKey(repoID, cwd string, dirs []string) string {
	h := sha256.New()
	h.Write([]byte(repoID + "|" + cwd + "|"))
	for _, d := range dirs {
		for _, mf := range manifestFiles {
			if info, err := os.Stat(filepath.Join(d, mf)); err == nil {
				h.Write([]byte(mf + ":" + info.ModTime().UTC().String() + "|"))
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func parseManifest(name, path string, langs map[string]struct{}, deps map[string]string) {
	switch name {
	case "go.mod", "go.work":
		langs["go"] = struct{}{}
		parseGoMod(path, deps)
	case "package.json":
		langs["typescript"] = struct{}{}
		parsePackageJSON(path, langs, deps)
	case "pyproject.toml", "requirements.txt":
		langs["python"] = struct{}{}
		parsePythonDeps(path, deps)
	case "Cargo.toml":
		langs["rust"] = struct{}{}
	case "composer.json":
		langs["php"] = struct{}{}
	case "Dockerfile", "docker-compose.yml", "docker-compose.yaml":
		langs["docker"] = struct{}{}
	}
}

func parseGoMod(path string, deps map[string]string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	inRequire := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "//") || line == "" {
			continue
		}
		if strings.HasPrefix(line, "require (") {
			inRequire = true
			continue
		}
		if inRequire && line == ")" {
			inRequire = false
			continue
		}
		line = strings.TrimPrefix(line, "require ")
		fields := strings.Fields(line)
		if len(fields) >= 2 && (inRequire || strings.Contains(fields[0], "/")) {
			mod := fields[0]
			ver := fields[1]
			if _, exists := deps[mod]; !exists {
				deps[mod] = ver
			}
		}
	}
}

func parsePackageJSON(path string, langs map[string]struct{}, deps map[string]string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if json.Unmarshal(b, &pkg) != nil {
		return
	}
	for k, v := range pkg.Dependencies {
		if _, exists := deps[k]; !exists {
			deps[k] = v
		}
		if k == "react" || k == "next" {
			langs["react"] = struct{}{}
		}
	}
	for k, v := range pkg.DevDependencies {
		if _, exists := deps[k]; !exists {
			deps[k] = v
		}
	}
}

func parsePythonDeps(path string, deps map[string]string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(string(b), "\n")
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		for _, sep := range []string{"==", ">=", "~=", "^"} {
			if idx := strings.Index(l, sep); idx > 0 {
				name := strings.Trim(strings.TrimSpace(l[:idx]), `"'`)
				ver := strings.Trim(strings.TrimSpace(l[idx+len(sep):]), `"' ,`)
				if name != "" {
					if _, exists := deps[name]; !exists {
						deps[name] = ver
					}
				}
				break
			}
		}
	}
}
