package ipc

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// tryLockWindow takes the lock of the window if nobody has it. It belongs
// to the open file, as the one of lockFile does, but covers a byte of it.
func tryLockWindow(f *os.File) (bool, error) {
	for {
		err := unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK, Start: 1, Len: 1})
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, unix.EAGAIN), errors.Is(err, unix.EACCES):
			return false, nil
		case !errors.Is(err, unix.EINTR):
			return false, err
		}
	}
}

func allowForeground(int) {}
