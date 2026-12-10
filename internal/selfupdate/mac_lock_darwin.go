package selfupdate

import (
	"errors"
	"os"
	"syscall"
)

// Lock the installed bundle inode. Duplicate descriptors inherited by the helper
// keep the lock through the swap even after the parent exits.
func lockMacBundle(bundle string) (*os.File, error) {
	file, err := os.OpenFile(bundle, os.O_RDONLY|syscall.O_EXLOCK|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, ErrUpdateInProgress
	}
	return file, err
}
