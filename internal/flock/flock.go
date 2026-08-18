// Package flock provides advisory file locking for wal-kv directories.
package flock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const lockName = "LOCK"

// ErrLocked is returned when the database is locked by another process.
var ErrLocked = errors.New("flock: locked by another process")

// Lock holds an advisory file lock.
type Lock struct {
	path string
	f    *os.File
}

// Acquire takes an exclusive lock on dir.
func Acquire(dir string) (*Lock, error) {
	path := filepath.Join(dir, lockName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, ErrLocked
	}
	content := fmt.Sprintf("pid=%d\ntime=%s\n", os.Getpid(), time.Now().Format(time.RFC3339))
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(content), 0)
	return &Lock{path: path, f: f}, nil
}

// Release releases the lock.
func (l *Lock) Release() error {
	if l.f == nil {
		return nil
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
	_ = os.Remove(l.path)
	return nil
}

// OwnerPID reads the PID from the lock file.
func OwnerPID(dir string) int {
	data, err := os.ReadFile(filepath.Join(dir, lockName))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "pid=") {
			v, _ := strconv.Atoi(strings.TrimPrefix(line, "pid="))
			return v
		}
	}
	return 0
}
