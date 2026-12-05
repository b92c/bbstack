package config

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// ResolveSecret resolves env:VAR_NAME or keychain:SERVICE without storing secrets in config files.
func ResolveSecret(ctx context.Context, ref string) (string, error) {
	if ref == "" {
		return "", fmt.Errorf("empty secret reference")
	}
	if envName, ok := strings.CutPrefix(ref, "env:"); ok {
		if envName == "" || !envRefRe.MatchString(ref) {
			return "", fmt.Errorf("invalid env secret reference")
		}
		val := os.Getenv(envName)
		if val == "" {
			return "", fmt.Errorf("environment variable %s is empty or unset", envName)
		}
		return val, nil
	}
	if svc, ok := strings.CutPrefix(ref, "keychain:"); ok {
		if svc == "" || !keychainRefRe.MatchString(ref) {
			return "", fmt.Errorf("invalid keychain secret reference")
		}
		if runtime.GOOS == "darwin" {
			cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			out, err := exec.CommandContext(cctx, "security", "find-generic-password", "-a", "bbstack", "-s", svc, "-w").Output()
			if err != nil {
				return "", fmt.Errorf("macOS keychain lookup %q: %w", svc, err)
			}
			val := strings.TrimSpace(string(out))
			if val == "" {
				return "", fmt.Errorf("macOS keychain item %q is empty", svc)
			}
			return val, nil
		}
		return "", fmt.Errorf("keychain lookup %q not supported on %s (use env:)", svc, runtime.GOOS)
	}
	return "", fmt.Errorf("invalid secret reference (must start with env: or keychain:)")
}
