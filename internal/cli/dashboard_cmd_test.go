package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/b92c/bbstack/internal/storage"
	"github.com/spf13/cobra"
)

func TestDashboardCommandRegisteredAndFlags(t *testing.T) {
	root := &cobra.Command{Use: "bbstack"}
	RegisterAllCommands(root)

	cmd, _, err := root.Find([]string{"dashboard"})
	if err != nil || cmd == nil || cmd.Use != "dashboard" {
		t.Fatalf("expected dashboard command registered, got cmd=%v err=%v", cmd, err)
	}
	if !slices.Contains(cmd.Aliases, "tui") {
		t.Fatalf("expected tui alias on dashboard command, got %v", cmd.Aliases)
	}
	if cmd.Flags().Lookup("repo") == nil || cmd.Flags().Lookup("profile") == nil {
		t.Fatalf("expected --repo and --profile flags on dashboard command")
	}

	tuiCmd, _, err := root.Find([]string{"tui"})
	if err != nil || tuiCmd != cmd {
		t.Fatalf("expected 'tui' alias to resolve to dashboard command, got %v err=%v", tuiCmd, err)
	}
}

func TestDashboardCommand_ExistingEncryptedDBMissingKeyReturnsError(t *testing.T) {
	repoDir := filepath.Join(t.TempDir(), "enc-dash")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, res, id := setupCLITestHome(t, "work", repoDir, true)

	t.Setenv("BBSTACK_TEST_CLI_KEY", "test-secret-key-123")
	h, err := res.Resolve("", id)
	if err != nil {
		t.Fatal(err)
	}
	st, err := storage.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	// Unset encryption key: existing encrypted DB must fail closed before opening TUI
	t.Setenv("BBSTACK_TEST_CLI_KEY", "")
	cmd := newDashboardCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--repo", repoDir})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected dashboard to fail when existing encrypted DB cannot be opened")
	}
}
