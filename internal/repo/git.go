package repo

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const gitTimeout = 2 * time.Second

// RunGit executes a read-only, non-blocking git command in dir.
// It strips all GIT_* environment variables, disables repository-local hooks/fsmonitor/diff drivers,
// and sets GIT_TERMINAL_PROMPT=0, GIT_OPTIONAL_LOCKS=0, and GIT_CONFIG_NOSYSTEM=1.
func RunGit(ctx context.Context, dir string, args ...string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("git working directory must not be empty")
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()

	safeArgs := []string{
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "diff.external=",
	}
	fullArgs := append(safeArgs, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Dir = dir
	cmd.Env = sanitizedGitEnv()

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimRight(stdout.String(), "\r\n"), nil
}

func sanitizedGitEnv() []string {
	raw := os.Environ()
	out := make([]string, 0, len(raw)+3)
	for _, kv := range raw {
		if strings.HasPrefix(strings.ToUpper(kv), "GIT_") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_CONFIG_NOSYSTEM=1")
	return out
}
