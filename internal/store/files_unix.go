//go:build unix

package store

import (
	"errors"
	"os"
	"syscall"
)

// dirExposed and fileExposed are the mode bits that let other users write
// into the data folder or open a database file.
const (
	dirExposed  os.FileMode = 0o022
	fileExposed os.FileMode = 0o077
)

// noFollow keeps the submission lock from following a planted symlink.
const noFollow = syscall.O_NOFOLLOW

func ownedByUser(info os.FileInfo) bool {
	return info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}

// lockFile takes a non-blocking flock on file, shared or exclusive.
func lockFile(file *os.File, exclusive bool) error {
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	err := syscall.Flock(int(file.Fd()), mode|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrSubmissionInProgress
	}
	return err
}
