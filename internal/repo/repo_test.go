package repo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestNormalizeRemote(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"git@github.com:Acme-Corp/Payments-API.git", "github.com/acme-corp/payments-api"},
		{"https://github.com/acme-corp/payments-api.git", "github.com/acme-corp/payments-api"},
		{"https://github.com/acme-corp/payments-api/", "github.com/acme-corp/payments-api"},
		{"ssh://git@git.corp.internal:2222/team/service.git", "git.corp.internal/team/service"},
	}
	for _, tc := range cases {
		if got := NormalizeRemote(tc.in); got != tc.want {
			t.Errorf("NormalizeRemote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestResolveIdentity_WorktreeSharesRepoID(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	mainRepo := filepath.Join(base, "main-repo")
	wtRepo := filepath.Join(base, "wt-repo")

	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}

	if err := os.MkdirAll(mainRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	run(mainRepo, "init", "-b", "main")
	run(mainRepo, "config", "user.email", "test@example.com")
	run(mainRepo, "config", "user.name", "Tester")
	run(mainRepo, "remote", "add", "origin", "git@github.com:acme/core.git")
	if err := os.WriteFile(filepath.Join(mainRepo, "README.md"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(mainRepo, "add", "README.md")
	run(mainRepo, "commit", "-m", "init")
	run(mainRepo, "worktree", "add", wtRepo, "-b", "feat")

	id1, err := ResolveIdentity(ctx, mainRepo)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := ResolveIdentity(ctx, wtRepo)
	if err != nil {
		t.Fatal(err)
	}
	if id1.RepoID == "" || id1.RepoID != id2.RepoID {
		t.Fatalf("expected identical RepoID across worktrees: %q vs %q", id1.RepoID, id2.RepoID)
	}
}

func TestDetectStack_MonorepoSubdir(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	goDir := filepath.Join(root, "services", "billing")
	webDir := filepath.Join(root, "apps", "web")
	_ = os.MkdirAll(goDir, 0o755)
	_ = os.MkdirAll(webDir, 0o755)

	_ = os.WriteFile(filepath.Join(goDir, "go.mod"), []byte("module billing\nrequire (\n\tgoogle.golang.org/grpc v1.67.0\n)\n"), 0o644)
	_ = os.WriteFile(filepath.Join(webDir, "package.json"), []byte(`{"dependencies":{"react":"19.0.0"}}`), 0o644)

	id, _ := ResolveIdentity(ctx, root)
	fpGo := DetectStack(ctx, id, goDir, "", false)
	if fpGo.Dependencies["google.golang.org/grpc"] != "v1.67.0" {
		t.Fatalf("expected grpc dependency in goDir, got %+v", fpGo)
	}
	if _, hasReact := fpGo.Dependencies["react"]; hasReact {
		t.Fatalf("did not expect react in goDir")
	}

	fpWeb := DetectStack(ctx, id, webDir, "", false)
	if fpWeb.Dependencies["react"] != "19.0.0" {
		t.Fatalf("expected react in webDir, got %+v", fpWeb)
	}
}

func TestRunGit_StripsDangerousEnvAndPreservesPorcelainColumn1(t *testing.T) {
	ctx := context.Background()
	if _, err := RunGit(ctx, "", "status"); err == nil {
		t.Fatal("expected empty dir to fail RunGit")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Tester")
	_ = os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\n"), 0o644)
	run("add", "app.go")
	run("commit", "-m", "init")

	// Set dangerous GIT_* env vars + repo-local core.fsmonitor that would fail or write marker if executed
	marker := filepath.Join(t.TempDir(), "pwned")
	run("config", "core.fsmonitor", "touch "+marker)
	t.Setenv("GIT_EXEC_PATH", "/nonexistent/git-exec")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'core.fsmonitor=touch "+marker+"'")

	// Modify tracked file so porcelain first line starts with " M app.go" (leading space!)
	_ = os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\nvar x = 1\n"), 0o644)
	id, err := ResolveIdentity(ctx, dir)
	if err != nil {
		t.Fatalf("ResolveIdentity: %v", err)
	}
	fp := DetectStack(ctx, id, dir, "", false)
	if len(fp.ChangedFiles) != 1 || fp.ChangedFiles[0] != "app.go" {
		t.Fatalf("expected exact changed file 'app.go', got %v", fp.ChangedFiles)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("core.fsmonitor executed despite RunGit hardening!")
	}
}
