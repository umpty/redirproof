package journal

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

const errSharing = syscall.Errno(32)

// openLocked opens or makes the file in a way that nobody else can open it for writing, as long as this program runs.
func openLocked(name string) (*os.File, error) {
	path, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}

	handle, err := syscall.CreateFile(path, syscall.GENERIC_READ|syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ, nil,
		syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)

	switch {
	case errors.Is(err, errSharing):
		return nil, errBusy
	case err != nil:
		return nil, fmt.Errorf("open: %w", err)
	}

	return os.NewFile(uintptr(handle), name), nil
}

// removeOpen closes the file first, because Windows removes no file that is open.
func removeOpen(file *os.File, name string) error { return errors.Join(file.Close(), os.Remove(name)) }
