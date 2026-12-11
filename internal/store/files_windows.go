package store

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// Windows has no Unix owner or mode bits. The access list on the user's
// profile folder, which holds Yorkie's data, keeps the files private, so the
// owner and mode checks have nothing to enforce here.
const (
	dirExposed  os.FileMode = 0
	fileExposed os.FileMode = 0
	noFollow                = 0
)

func ownedByUser(os.FileInfo) bool { return true }

// lockFile takes a non-blocking LockFileEx lock on the file's first byte,
// shared or exclusive. Closing the file releases it.
func lockFile(file *os.File, exclusive bool) error {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, new(windows.Overlapped))
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrSubmissionInProgress
	}
	return err
}
