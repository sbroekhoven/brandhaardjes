//go:build unix

package runner

import (
	"errors"
	"os"
	"syscall"
)

// ErrLocked means another run holds the lock
var ErrLocked = errors.New("another run is still busy")

// Lock is an exclusive lock on a file, released when the process exits
type Lock struct {
	f *os.File
}

// TryLock takes an exclusive, non-blocking lock on path. It returns ErrLocked when another process
// holds it. The lock is tied to the open file, so it is also released if the process crashes.
func TryLock(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return &Lock{f: f}, nil
}

// Unlock releases the lock
func (l *Lock) Unlock() error {
	defer l.f.Close()
	return syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
}
