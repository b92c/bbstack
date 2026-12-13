package doctor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/config"
)

func TestCheckProfileDirNotTracked_SymlinkedConfigAndCredentialStrip(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// Create a dotfiles git repo with a nested bbstack config dir, then symlink BBSTACK_HOME/config -> dotfiles/bbstack
	dotfilesRepo := filepath.Join(tmp, "dotfiles")
	realCfg := filepath.Join(dotfilesRepo, "bbstack")
	workDir := filepath.Join(realCfg, "profiles", "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "profile.yaml"), []byte("name: work\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dotfilesRepo
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "t@example.com")
	runGit("config", "user.name", "Test")
	runGit("remote", "add", "origin", "https://user:secret-token@github.com/acme/dotfiles.git")
	runGit("add", "bbstack/profiles/work/profile.yaml")
	runGit("commit", "-m", "track work")

	homeDir := filepath.Join(tmp, "home")
	_ = os.MkdirAll(homeDir, 0o700)
	symlinkCfg := filepath.Join(homeDir, "config")
	if err := os.Symlink(realCfg, symlinkCfg); err != nil {
		t.Fatal(err)
	}

	paths := config.Paths{ConfigDir: symlinkCfg}
	item := CheckProfileDirNotTracked(ctx, paths, "work")
	if item == nil {
		t.Fatal("expected non-nil HealthCheckItem")
	}
	if item.Status != "FAIL" {
		t.Fatalf("expected FAIL for tracked symlinked profile dir, got %+v", item)
	}
	if strings.Contains(item.Detail, "secret-token") {
		t.Fatalf("expected remote credentials stripped from detail, got %q", item.Detail)
	}
	if !strings.Contains(item.Detail, "github.com/acme/dotfiles") {
		t.Fatalf("expected normalized remote in detail, got %q", item.Detail)
	}

	// Untracked profile under the same symlinked repo reports OK
	okItem := CheckProfileDirNotTracked(ctx, paths, "personal")
	if okItem == nil || okItem.Status != "OK" {
		t.Fatalf("expected OK for untracked profile dir, got %+v", okItem)
	}
}
