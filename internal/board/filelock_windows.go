//go:build windows

package board

import (
	"os"
	"syscall"
)

// Windows locking uses an exclusive open (share mode 0), the same mechanism
// as the legacy PowerShell board script (FileShare.None). It keeps old and
// new entry points mutually exclusive, and the OS releases the handle when
// the process exits.
const errorSharingViolation syscall.Errno = 32

func openLock(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(
		name,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, // no sharing
		nil,
		syscall.OPEN_ALWAYS,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err == errorSharingViolation {
		return nil, errLockBusy
	}
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}
