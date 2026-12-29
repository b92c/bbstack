package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/b92c/bbstack/internal/compiler"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/skills"
)

const (
	hookPipeThreshold   = 8192
	maxLatencyLogBytes  = 2 * 1024 * 1024
	maxHookPayloadBytes = 1 << 20
)

// HookHandler is an optional Phase 2 handler for post-tool, stop, and session-end capture.
type HookHandler func(ctx context.Context, agent, event string, payload []byte) error

// RunHookFastPath executes agent lifecycle hooks without initializing Cobra or TUI packages.
// When called directly (e.g., from unit tests), captureHandler runs synchronously.
func RunHookFastPath(args []string, captureHandler HookHandler) error {
	return runHookFastPath(args, captureHandler, false)
}

// RunHookFastPathCLI is the production CLI entrypoint for `bbstack hook`.
// For `session-start`, it emits L0 context immediately and spawns a detached `--capture-only`
// child for SQLite capture so terminal startup stays < 30ms.
func RunHookFastPathCLI(args []string, captureHandler HookHandler) error {
	return runHookFastPath(args, captureHandler, true)
}

func runHookFastPath(args []string, captureHandler HookHandler, allowDetached bool) error {
	agent, event, captureOnly, syncCapture, payloadFile, err := parseHookArgs(args)
	if err != nil {
		return err
	}

	start := time.Now()
	payload := readHookPayload(payloadFile, captureOnly)

	if captureOnly {
		if captureHandler != nil {
			capCtx, capCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = captureHandler(capCtx, agent, event, payload)
			capCancel()
		}
		return nil
	}

	if event == "session-start" {
		stateDir := ""
		profileName := "quarantine"
		defer func() {
			if stateDir != "" {
				recordHookLatency(stateDir, "session-start", agent, profileName, time.Since(start))
			}
		}()

		cwd := extractCwdFromPayload(payload)
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		paths, err := config.ResolvePaths()
		if err != nil {
			if agent == "antigravity" {
				emitAntigravityFallback(event)
			}
			return nil // Hooks must fail open silently so terminal never breaks
		}
		stateDir = paths.StateDir
		global, err := config.LoadGlobal(paths)
		if err != nil {
			if agent == "antigravity" {
				emitAntigravityFallback(event)
			}
			return nil
		}
		res, err := profile.NewResolver(paths, global)
		if err != nil {
			if agent == "antigravity" {
				emitAntigravityFallback(event)
			}
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		id, err := repo.ResolveIdentity(ctx, cwd)
		if err != nil {
			if agent == "antigravity" {
				emitAntigravityFallback(event)
			}
			return nil
		}
		h, err := res.ResolveAuto(id)
		if err != nil {
			if agent == "antigravity" {
				emitAntigravityFallback(event)
			}
			return nil
		}
		profileName = h.Name()
		fp := repo.DetectStackWithOptions(ctx, id, cwd, paths.IndexCacheDir(), repo.DetectStackOptions{SkipGitStatus: true})
		var profileCfg *config.ProfileConfig
		if !h.IsQuarantined() {
			pc := h.Config()
			profileCfg = &pc
		}
		cat, _, _ := skills.LoadForRuntime(paths, &global, profileCfg)
		matches := skills.Route(cat, fp, "", "")
		l0 := compiler.BuildL0Only(h, id, fp, matches)

		// Emit L0 context to stdout BEFORE invoking captureHandler so terminal startup never waits on SQLite capture
		switch agent {
		case "claude", "gemini":
			out, _ := json.Marshal(map[string]any{
				"hookSpecificOutput": map[string]any{
					"hookEventName":     "SessionStart",
					"additionalContext": l0,
				},
			})
			fmt.Println(string(out))
		case "antigravity":
			out, _ := json.Marshal(map[string]any{
				"injectSteps": []map[string]any{
					{
						"systemMessage": map[string]any{
							"systemMessage": l0,
						},
					},
				},
			})
			fmt.Println(string(out))
		default:
			fmt.Println(l0)
		}

		if captureHandler != nil {
			if allowDetached && !syncCapture && !isTestBinary() {
				if !h.IsQuarantined() {
					_ = spawnDetachedCapture(agent, event, payload)
				}
			} else {
				capCtx, capCancel := context.WithTimeout(context.Background(), 1*time.Second)
				_ = captureHandler(capCtx, agent, event, payload)
				capCancel()
			}
		}
		return nil
	}

	if agent == "antigravity" {
		emitAntigravityFallback(event)
	}

	if captureHandler != nil {
		capCtx, capCancel := context.WithTimeout(context.Background(), 1*time.Second)
		_ = captureHandler(capCtx, agent, event, payload)
		capCancel()
	}
	return nil
}

func parseHookArgs(args []string) (agent, event string, captureOnly, syncCapture bool, payloadFile string, err error) {
	pos := make([]string, 0, 2)
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--capture-only":
			captureOnly = true
		case a == "--sync-capture":
			syncCapture = true
		case a == "--payload-file":
			if i+1 >= len(args) {
				return "", "", false, false, "", fmt.Errorf("--payload-file requires a path")
			}
			i++
			payloadFile = args[i]
		case strings.HasPrefix(a, "--payload-file="):
			payloadFile = strings.TrimPrefix(a, "--payload-file=")
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) < 2 {
		return "", "", false, false, "", fmt.Errorf("usage: bbstack hook <claude|gemini|opencode|antigravity> <session-start|post-tool|stop|session-end>")
	}
	return pos[0], pos[1], captureOnly, syncCapture, payloadFile, nil
}

func readHookPayload(payloadFile string, removeAfter bool) []byte {
	if payloadFile == "" {
		b, _ := io.ReadAll(io.LimitReader(os.Stdin, maxHookPayloadBytes))
		return b
	}
	cleanPath := filepath.Clean(payloadFile)
	if !isWithinTempDir(cleanPath) {
		return nil
	}
	linfo, err := os.Lstat(cleanPath)
	if err != nil || linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return nil
	}
	fd, err := syscall.Open(cleanPath, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	f := os.NewFile(uintptr(fd), cleanPath)
	if f == nil {
		_ = syscall.Close(fd)
		return nil
	}
	defer func() { _ = f.Close() }()
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return nil
	}
	if removeAfter {
		defer func() { _ = os.Remove(cleanPath) }()
	}
	b, _ := io.ReadAll(io.LimitReader(f, maxHookPayloadBytes))
	return b
}

func isWithinTempDir(cleanPath string) bool {
	realTmp, err := filepath.EvalSymlinks(filepath.Clean(os.TempDir()))
	if err != nil {
		return false
	}
	realDir, err := filepath.EvalSymlinks(filepath.Dir(cleanPath))
	if err != nil {
		return false
	}
	return realDir == realTmp || strings.HasPrefix(realDir, realTmp+string(filepath.Separator))
}

func isTestBinary() bool {
	if flag.Lookup("test.v") != nil {
		return true
	}
	exe, err := os.Executable()
	if err != nil {
		return true
	}
	return isTestExePath(exe)
}

func isTestExePath(exe string) bool {
	return strings.HasSuffix(exe, ".test") || strings.HasSuffix(exe, ".test.exe")
}

func spawnDetachedCapture(agent, event string, payload []byte) error {
	exe, err := os.Executable()
	if err != nil || isTestExePath(exe) {
		return fmt.Errorf("detached capture unavailable for executable %q", exe)
	}
	childArgs := []string{"hook", agent, event, "--capture-only"}

	if len(payload) <= hookPipeThreshold {
		pr, pw, err := os.Pipe()
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(context.Background(), exe, childArgs...)
		cmd.Stdin = pr
		cmd.Stdout = nil
		cmd.Stderr = nil
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

		startErr := cmd.Start()
		_ = pr.Close()
		if startErr != nil {
			_ = pw.Close()
			return startErr
		}
		if len(payload) > 0 {
			for written := 0; written < len(payload); {
				n, wErr := pw.Write(payload[written:])
				written += n
				if wErr != nil {
					break
				}
			}
		}
		_ = pw.Close()
		return nil
	}

	tf, err := os.CreateTemp("", "bbstack-hook-*.json")
	if err != nil {
		return err
	}
	tmpPath := tf.Name()
	if _, err := tf.Write(payload); err != nil {
		_ = tf.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tf.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	childArgs = append(childArgs, "--payload-file", tmpPath)
	cmd := exec.CommandContext(context.Background(), exe, childArgs...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

type hookLatencyEntry struct {
	TS         string  `json:"ts"`
	Kind       string  `json:"kind"`
	Op         string  `json:"op"`
	Agent      string  `json:"agent"`
	Profile    string  `json:"profile"`
	DurationMS float64 `json:"duration_ms"`
}

func sanitizeLatencyProfile(profile string) string {
	base := filepath.Base(strings.TrimSpace(profile))
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return "quarantine"
	}
	for i := 0; i < len(base); i++ {
		c := base[i]
		isValid := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
		if !isValid {
			return "quarantine"
		}
	}
	return base
}

func recordHookLatency(stateDir, op, agent, profileName string, dur time.Duration) {
	if stateDir == "" {
		return
	}
	safeProfile := sanitizeLatencyProfile(profileName)
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return
	}
	logPath := filepath.Join(stateDir, "latency-"+safeProfile+".jsonl")

	if linfo, err := os.Lstat(logPath); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
			return
		}
		if linfo.Size() >= maxLatencyLogBytes {
			bakPath := logPath + ".1"
			if binfo, bErr := os.Lstat(bakPath); bErr == nil && binfo.Mode()&os.ModeSymlink != 0 {
				return
			}
			_ = os.Rename(logPath, bakPath)
		}
	}

	fd, err := syscall.Open(logPath, syscall.O_CREAT|syscall.O_WRONLY|syscall.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return
	}
	f := os.NewFile(uintptr(fd), logPath)
	if f == nil {
		_ = syscall.Close(fd)
		return
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() {
		return
	}

	ms := math.Round(float64(dur.Microseconds())/10.0) / 100.0
	b, err := json.Marshal(hookLatencyEntry{
		TS:         time.Now().UTC().Format(time.RFC3339Nano),
		Kind:       "hook",
		Op:         op,
		Agent:      agent,
		Profile:    safeProfile,
		DurationMS: ms,
	})
	if err != nil {
		return
	}
	_, _ = f.Write(append(b, '\n'))
}

func emitAntigravityFallback(event string) {
	if event == "stop" {
		fmt.Println(`{"decision":"allow"}`)
		return
	}
	fmt.Println(`{}`)
}

func extractCwdFromPayload(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(payload, &m) != nil {
		return ""
	}
	if cwd, ok := m["cwd"].(string); ok && cwd != "" {
		return cwd
	}
	if dir, ok := m["directory"].(string); ok && dir != "" {
		return dir
	}
	if ws, ok := m["workspacePaths"].([]any); ok {
		for _, item := range ws {
			if p, ok := item.(string); ok && p != "" {
				return p
			}
		}
	}
	return ""
}
