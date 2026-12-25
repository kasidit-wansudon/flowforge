//go:build unix

package store

import (
	"errors"
	"os"
	"syscall"
)

// lock makes this process the only one that uses a database. The system gives the lock
// back when the process ends, however it ends; the file stays.
func lock(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); errors.Is(err, syscall.EWOULDBLOCK) {
		_ = file.Close()
		return nil, ErrInUse
	}
	return file, nil // also on the few file systems without locks
}
