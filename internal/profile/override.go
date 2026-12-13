package profile

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/repo"
)

const overridePreviewMaxBytes = 64 << 10 // 64 KiB

// PrepareOverrideFile resolves the repo's external override path, enforces absolute non-symlink
// invariants, and atomically creates a template file with O_WRONLY|O_CREATE|O_EXCL if missing.
func PrepareOverrideFile(h *Handle, id repo.Identity) (string, error) {
	if h == nil {
		return "", fmt.Errorf("nil profile handle")
	}
	ovFile, err := h.OverrideFileForRepo(id)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(ovFile) {
		return "", fmt.Errorf("override path %q must be absolute", ovFile)
	}
	if err := os.MkdirAll(filepath.Dir(ovFile), 0o700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(ovFile); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("override path %q must not be a symlink", ovFile)
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("override path %q must be a regular file", ovFile)
		}
		return ovFile, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}

	f, cErr := os.OpenFile(ovFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if cErr != nil {
		if os.IsExist(cErr) {
			info, lErr := os.Lstat(ovFile)
			if lErr != nil {
				return "", lErr
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("override path %q must not be a symlink", ovFile)
			}
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("override path %q must be a regular file", ovFile)
			}
			return ovFile, nil
		}
		return "", cErr
	}

	header := fmt.Sprintf("# Override: %s (%s)\n\n- Add repo-specific rules here without dirtying git status.\n", id.DisplayName, id.RepoID)
	_, wErr := f.WriteString(header)
	clErr := f.Close()
	if wErr != nil {
		return "", wErr
	}
	if clErr != nil {
		return "", clErr
	}
	return ovFile, nil
}

// ReadOverridePreview safely reads up to 64 KiB from an override file without following symlinks or blocking.
func ReadOverridePreview(ovFile string) (string, error) {
	if !filepath.IsAbs(ovFile) {
		return "", fmt.Errorf("override path %q must be absolute", ovFile)
	}
	f, _, err := dlp.OpenRegularNoFollow(ovFile)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, overridePreviewMaxBytes))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// BuildEditorCommand tokenizes editor (without invoking a shell), validates the executable and
// override file paths, and constructs an exec.Cmd with "--" argument termination.
func BuildEditorCommand(ctx context.Context, editor, ovFile string) (*exec.Cmd, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	args, err := splitCommandArgs(editor)
	if err != nil {
		return nil, err
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("EDITOR is not set")
	}
	bin := args[0]
	if !filepath.IsAbs(bin) && strings.ContainsAny(bin, `/\`) {
		return nil, fmt.Errorf("refusing relative EDITOR path %q containing path separator", bin)
	}
	if !filepath.IsAbs(ovFile) {
		return nil, fmt.Errorf("override path %q must be absolute", ovFile)
	}
	cmdArgs := make([]string, 0, len(args)+1)
	cmdArgs = append(cmdArgs, args[1:]...)
	cmdArgs = append(cmdArgs, "--", ovFile)
	return exec.CommandContext(ctx, bin, cmdArgs...), nil
}

// splitCommandArgs splits a command string into argv tokens respecting single/double quotes and backslash escapes.
func splitCommandArgs(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inToken := false
	inSingle := false
	inDouble := false
	escaped := false

	for _, r := range s {
		if escaped {
			if !inDouble && r != ' ' && r != '\t' && r != '\'' && r != '"' && r != '\\' {
				cur.WriteByte('\\')
			}
			cur.WriteRune(r)
			escaped = false
			inToken = true
			continue
		}
		if inSingle {
			if r == '\'' {
				inSingle = false
			} else {
				cur.WriteRune(r)
			}
			inToken = true
			continue
		}
		if inDouble {
			switch r {
			case '"':
				inDouble = false
			case '\\':
				escaped = true
			default:
				cur.WriteRune(r)
			}
			inToken = true
			continue
		}

		switch {
		case r == '\'':
			inSingle = true
			inToken = true
		case r == '"':
			inDouble = true
			inToken = true
		case r == '\\':
			escaped = true
			inToken = true
		case unicode.IsSpace(r):
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}

	if escaped || inSingle || inDouble {
		return nil, fmt.Errorf("invalid EDITOR command %q: unterminated quote or escape", s)
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args, nil
}
