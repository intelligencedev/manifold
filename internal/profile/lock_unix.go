//go:build unix

package profile

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// lockFile uses flock rather than fcntl locks: an flock belongs to the open
// file, so closing some other descriptor of the same file cannot drop it.
func lockFile(file *os.File, mode lockMode) error {
	how := unix.LOCK_EX
	switch mode {
	case tryExclusive:
		how |= unix.LOCK_NB
	case tryShared:
		how = unix.LOCK_SH | unix.LOCK_NB
	}
	for {
		err := unix.Flock(int(file.Fd()), how)
		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case errors.Is(err, unix.EWOULDBLOCK):
			return errHeld
		default:
			return err
		}
	}
}

func unlockFile(file *os.File) error {
	for {
		if err := unix.Flock(int(file.Fd()), unix.LOCK_UN); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
