package oplock

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// errSharingViolation is the Windows error for "someone else has this file open".
const errSharingViolation = syscall.Errno(32)

// open opens the lock file with share mode 0: until this handle is closed, or the process
// ends, Windows refuses every other open of the file.
//
// A virus scanner or backup program that has the file open for a moment looks the same as
// another joat, so a refused open is tried a few times before the answer is ErrBusy.
func open(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var h syscall.Handle
	for attempt := 0; attempt < 10; attempt++ {
		h, err = syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil,
			syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if err == nil {
			return os.NewFile(uintptr(h), path), nil
		}
		if !errors.Is(err, errSharingViolation) {
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil, ErrBusy
}
