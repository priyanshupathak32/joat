// Package oplock makes sure that only one command changes a repository at a time (ADR 0029).
//
// The lock belongs to an open file, <repo>/lock, and is held by the operating system, not by
// the file's existence: when the process ends, even by a crash, the lock is gone. So the file
// stays where it is and never has to be deleted by hand.
package oplock

import (
	"errors"
	"fmt"
	"path/filepath"
)

const fileName = "lock"

// ErrBusy is returned by Acquire while another command holds the lock.
var ErrBusy = errors.New("another joat command is in progress in this repository; try again when it has finished")

// Acquire takes the lock of the repository at repoDir (the .joat directory) and returns the
// function that releases it. It does not wait: if the lock is taken it returns ErrBusy.
// Taking it twice in one process also returns ErrBusy.
//
// Keep release and call it (defer is enough). If it is dropped, the garbage collector may
// close the file, and the lock is silently gone.
func Acquire(repoDir string) (release func() error, err error) {
	f, err := open(filepath.Join(repoDir, fileName)) // one version per operating system
	if errors.Is(err, ErrBusy) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("lock the repository: %w", err)
	}
	return f.Close, nil
}
