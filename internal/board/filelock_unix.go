//go:build !windows

package board

import (
	"os"
	"syscall"
)

// On Unix an advisory flock is released automatically when the file closes,
// so openLock returning the file is enough to hold the lock.
func openLock(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if err == syscall.EWOULDBLOCK || err == syscall.EAGAIN {
			return nil, errLockBusy
		}
		return nil, err
	}
	return file, nil
}
