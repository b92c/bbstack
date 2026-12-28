package profile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/repo"
)

func setupTestResolver(t *testing.T, workPaths, personalPaths []string) *Resolver {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("BBSTACK_HOME", tmp)
	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	_ = paths.EnsureLayout()

	g := config.GlobalConfig{
		Version:         1,
		UnmatchedPolicy: "quarantine",
		Profiles:        []string{"work", "personal"},
	}
	_ = config.SaveGlobal(paths, g)

	wCfg := config.DefaultProfileConfig("work")
	wCfg.Match = config.MatchConfig{
		GitRemotes: []string{"github.com/acme-corp/*"},
		Paths:      workPaths,
	}
	_ = config.SaveProfile(paths, wCfg)

	pCfg := config.DefaultProfileConfig("personal")
	pCfg.Match = config.MatchConfig{
		GitRemotes: []string{"github.com/b92c/*"},
		Paths:      personalPaths,
	}
	_ = config.SaveProfile(paths, pCfg)

	res, err := NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestResolver_RemoteAndQuarantineAndAmbiguity(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "acme")
	_ = os.MkdirAll(workDir, 0o755)
	res := setupTestResolver(t, []string{workDir + "/**"}, nil)

	// 1. Matched by git remote + path (strict profile requires path match)
	h, err := res.Resolve("", repo.Identity{
		RepoID:          "1111",
		CanonicalRemote: "github.com/acme-corp/billing",
		RootPath:        filepath.Join(workDir, "billing"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if h.IsQuarantined() || h.Name() != "work" {
		t.Fatalf("expected work profile, got %q (quarantined=%v)", h.Name(), h.IsQuarantined())
	}

	// 1b. Spoofed git remote outside strict profile paths must be quarantined
	spoofed, err := res.Resolve("", repo.Identity{
		RepoID:          "1111",
		CanonicalRemote: "github.com/acme-corp/billing",
		RootPath:        "/tmp/evil-spoofed-repo",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !spoofed.IsQuarantined() {
		t.Fatalf("expected spoofed remote outside work paths to be quarantined, got %q", spoofed.Name())
	}

	// 1c. Explicit non-strict profile inside strict work path must be quarantined
	explicitBypass, err := res.Resolve("personal", repo.Identity{
		RepoID:          "1111",
		CanonicalRemote: "github.com/acme-corp/billing",
		RootPath:        filepath.Join(workDir, "billing"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !explicitBypass.IsQuarantined() {
		t.Fatalf("expected explicit personal inside strict work path to be quarantined, got %q", explicitBypass.Name())
	}

	// 1d. Spoofed personal git_remote (on a standard profile with empty match.paths) inside strict work path must be quarantined
	hijack, err := res.ResolveAuto(repo.Identity{
		RepoID:          "1111",
		CanonicalRemote: "github.com/b92c/spoofed",
		RootPath:        filepath.Join(workDir, "billing"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !hijack.IsQuarantined() {
		t.Fatalf("expected spoofed personal remote inside strict work path to be quarantined, got %q", hijack.Name())
	}

	// 2. Unknown repo falls into quarantine
	q, err := res.Resolve("", repo.Identity{
		RepoID:          "2222",
		CanonicalRemote: "github.com/stranger/evil-repo",
		RootPath:        "/tmp/evil",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !q.IsQuarantined() || q.DBPath() != "" {
		t.Fatalf("expected quarantined handle with empty DBPath, got %+v", q)
	}

	// 3. Override path safety
	ov, err := h.OverrideFileForRepo(repo.Identity{
		RepoID:          "abc123",
		CanonicalRemote: "../../etc/passwd",
		DisplayName:     "../../etc/passwd",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ov, h.OverridesDir()) {
		t.Fatalf("override path escaped dir: %s", ov)
	}
}

func TestResolver_StrictProfileBlocksBBSTACKProfileBypassAndSymlinkOverrides(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "acme")
	_ = os.MkdirAll(workDir, 0o755)
	res := setupTestResolver(t, []string{workDir + "/**"}, nil)

	untrustedDir := t.TempDir()
	t.Setenv("BBSTACK_PROFILE", "work")

	// Strict profile with match.paths must quarantine unmatched repos even when BBSTACK_PROFILE=work
	h, err := res.Resolve("", repo.Identity{
		RepoID:          "9999",
		CanonicalRemote: "github.com/acme-corp/spoofed",
		RootPath:        untrustedDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !h.IsQuarantined() {
		t.Fatalf("expected strict profile to quarantine unmatched repo despite BBSTACK_PROFILE=work, got %q", h.Name())
	}

	// Explicit --profile work on matching repo succeeds
	matchedH, err := res.Resolve("work", repo.Identity{
		RepoID:          "1111",
		CanonicalRemote: "github.com/acme-corp/billing",
		RootPath:        filepath.Join(workDir, "billing"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if matchedH.IsQuarantined() || matchedH.Name() != "work" {
		t.Fatalf("expected matching repo under strict work profile, got %q (quarantined=%v)", matchedH.Name(), matchedH.IsQuarantined())
	}

	// Symlinked overrides/ directory escaping profile config dir must be rejected
	outside := t.TempDir()
	ovDir := matchedH.Paths().ProfileOverridesDir("work")
	_ = os.RemoveAll(ovDir)
	if err := os.Symlink(outside, ovDir); err != nil {
		t.Fatal(err)
	}
	if _, err := matchedH.OverrideFileForRepo(repo.Identity{RepoID: "1111", DisplayName: "billing"}); err == nil {
		t.Fatal("expected symlinked overrides dir to be rejected")
	}
}

func TestBuildEditorCommand_TokenizesFlagsAndValidatesPaths(t *testing.T) {
	ovPath := filepath.Join(t.TempDir(), "override.md")
	cmd, err := BuildEditorCommand(context.Background(), "code --wait", ovPath)
	if err != nil {
		t.Fatalf("expected 'code --wait' to succeed, got %v", err)
	}
	if len(cmd.Args) != 4 || filepath.Base(cmd.Args[0]) != "code" || cmd.Args[1] != "--wait" || cmd.Args[2] != "--" || cmd.Args[3] != ovPath {
		t.Fatalf("unexpected cmd.Args for 'code --wait': %v", cmd.Args)
	}

	quoted, err := BuildEditorCommand(context.Background(), `"/Applications/VS Code.app/Contents/MacOS/Electron" --wait --new-window`, ovPath)
	if err != nil {
		t.Fatalf("expected quoted editor path with flags to succeed, got %v", err)
	}
	if len(quoted.Args) != 5 || quoted.Args[0] != "/Applications/VS Code.app/Contents/MacOS/Electron" || quoted.Args[1] != "--wait" || quoted.Args[2] != "--new-window" {
		t.Fatalf("unexpected quoted cmd.Args: %v", quoted.Args)
	}

	if _, err := BuildEditorCommand(context.Background(), `"unterminated`, ovPath); err == nil {
		t.Fatal("expected unterminated quote to fail")
	}
}
