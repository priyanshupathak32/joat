//go:build !windows

package oplock

import (
	"errors"
	"os"
	"syscall"
)

// open opens the lock file and takes an exclusive flock on it. The lock goes with the open
// file, so closing it, or the end of the process, releases it. Go opens files close-on-exec,
// so a child process does not inherit it.
//
// Read access is enough for flock, and is all that is asked for: the file may have been
// created by another user (one "sudo joat add"), who then owns it.
func open(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) // NB: do not wait
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err == nil {
		return f, nil
	}
	f.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, ErrBusy
	}
	return nil, &os.PathError{Op: "flock", Path: path, Err: err}
}
