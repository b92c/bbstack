package dlp

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode"
)

var ansiEscapeRe = regexp.MustCompile(`\x1b(?:\][^\x07\x1b]*(?:\x07|\x1b\\)|\[[0-9;?]*[ -/]*[@-~]|[@-Z\\-_])`)

func isUnsafeBidiRune(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) ||
		(r >= 0x2066 && r <= 0x2069) ||
		r == 0x200E ||
		r == 0x200F ||
		r == 0x061C
}

// SanitizeTerminalText strips ANSI/OSC escape sequences, unsafe C0/C1 control characters,
// and Unicode BiDi formatting runes while preserving newlines (\n) and tabs (\t).
func SanitizeTerminalText(s string) string {
	stripped := ansiEscapeRe.ReplaceAllString(s, "")
	var sb strings.Builder
	sb.Grow(len(stripped))
	for _, r := range stripped {
		if r == '\n' || r == '\t' {
			sb.WriteRune(r)
			continue
		}
		if r == '\r' || unicode.IsControl(r) || isUnsafeBidiRune(r) {
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// SanitizeTerminalLine strips ANSI/OSC escape sequences, C0/C1 control characters,
// and Unicode BiDi formatting runes, and collapses \r, \n, and \t runs into single spaces.
func SanitizeTerminalLine(s string) string {
	stripped := ansiEscapeRe.ReplaceAllString(s, "")
	var sb strings.Builder
	sb.Grow(len(stripped))
	inBreak := false
	for _, r := range stripped {
		if r == '\r' || r == '\n' || r == '\t' {
			if !inBreak {
				sb.WriteByte(' ')
				inBreak = true
			}
			continue
		}
		inBreak = false
		if unicode.IsControl(r) || isUnsafeBidiRune(r) {
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// OpenRegularNoFollow opens path read-only without following symlinks or blocking on FIFOs,
// and verifies via f.Stat() that the opened descriptor is a regular file matching Lstat.
func OpenRegularNoFollow(path string) (*os.File, os.FileInfo, error) {
	linfo, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return nil, nil, fmt.Errorf("path %q must not be a symlink", path)
	}
	if !linfo.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("path %q must be a regular file", path)
	}

	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		_ = syscall.Close(fd)
		return nil, nil, fmt.Errorf("failed to wrap file descriptor for %q", path)
	}

	finfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !finfo.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("path %q must be a regular file", path)
	}
	if !os.SameFile(linfo, finfo) {
		_ = f.Close()
		return nil, nil, fmt.Errorf("path %q changed concurrently during open", path)
	}
	return f, finfo, nil
}

// AppendLineNoFollow safely appends a single JSONL/log line to path without following symlinks.
func AppendLineNoFollow(path string, line []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return fmt.Errorf("audit directory %q must be a real non-symlink directory", dir)
	}
	if linfo, err := os.Lstat(path); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
			return fmt.Errorf("audit log %q must be a regular non-symlink file", path)
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	fd, err := syscall.Open(path, syscall.O_CREAT|syscall.O_WRONLY|syscall.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		_ = syscall.Close(fd)
		return fmt.Errorf("failed to wrap file descriptor for %q", path)
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil {
		return err
	}
	if !finfo.Mode().IsRegular() {
		return fmt.Errorf("audit log %q must be a regular file", path)
	}
	buf := make([]byte, len(line)+1)
	copy(buf, line)
	buf[len(line)] = '\n'
	_, err = f.Write(buf)
	return err
}

// ReadBoundedTailLines safely opens path without following symlinks, reads at most the trailing
// maxBytes, discards any torn first line after a mid-file seek, and returns up to maxLines.
func ReadBoundedTailLines(path string, maxLines int, maxBytes int64) ([]string, error) {
	f, finfo, err := OpenRegularNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	seeked := false
	if maxBytes > 0 && finfo.Size() > maxBytes {
		if _, err := f.Seek(finfo.Size()-maxBytes, io.SeekStart); err != nil {
			return nil, err
		}
		seeked = true
	}

	var reader io.Reader = f
	if maxBytes > 0 {
		reader = io.LimitReader(f, maxBytes)
	}
	b, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}

	if seeked {
		if idx := bytes.IndexByte(b, '\n'); idx >= 0 {
			b = b[idx+1:]
		} else {
			return nil, nil
		}
	}

	trimmed := strings.TrimSpace(string(b))
	if trimmed == "" {
		return nil, nil
	}
	lines := strings.Split(trimmed, "\n")
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines, nil
}
