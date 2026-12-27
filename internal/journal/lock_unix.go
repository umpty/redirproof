//go:build unix

package journal

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// openLocked opens or makes the file and locks it. The lock ends with the program, also when that is killed.
func openLocked(name string) (*os.File, error) {
	file, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, ownerOnly) //nolint:gosec // the user names this file
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}

	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = errBusy
		}

		return nil, errors.Join(err, file.Close())
	}

	return file, nil
}

// removeOpen removes the file before the lock ends, so that no other run can take it in between.
func removeOpen(file *os.File, name string) error { return errors.Join(os.Remove(name), file.Close()) }
