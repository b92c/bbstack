package repo

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

const gitTimeout = 2 * time.Second

// RunGit executes a read-only, non-blocking git command in dir.
// It strips GIT_DIR, GIT_WORK_TREE, and GIT_INDEX_FILE from the environment
// and sets GIT_TERMINAL_PROMPT=0 and GIT_OPTIONAL_LOCKS=0.
func RunGit(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()

	fullArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Env = sanitizedGitEnv()

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

func sanitizedGitEnv() []string {
	raw := os.Environ()
	out := make([]string, 0, len(raw)+2)
	for _, kv := range raw {
		if strings.HasPrefix(kv, "GIT_DIR=") ||
			strings.HasPrefix(kv, "GIT_WORK_TREE=") ||
			strings.HasPrefix(kv, "GIT_INDEX_FILE=") ||
			strings.HasPrefix(kv, "GIT_TERMINAL_PROMPT=") ||
			strings.HasPrefix(kv, "GIT_OPTIONAL_LOCKS=") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	return out
}
