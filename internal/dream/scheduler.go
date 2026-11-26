package dream

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ProfileLock acquires an exclusive non-blocking flock for a profile's Dream Worker.
type ProfileLock struct {
	file *os.File
	path string
}

func AcquireProfileLock(lockPath string) (*ProfileLock, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("dream worker already running for lock %s", lockPath)
	}
	return &ProfileLock{file: f, path: lockPath}, nil
}

func (l *ProfileLock) Release() {
	if l == nil || l.file == nil {
		return
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
}
