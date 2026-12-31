// Package operation reads and writes <repo>/OPERATION, the record of a command that is
// changing the working folder (ADR 0036). It exists from just before the first change until
// just after the last, so finding it later means that the command was interrupted.
//
//	joat-operation 1
//	command checkout|merge
//	branch <current branch>
//	commit <commit ID of that branch, or none>
//	target <branch being switched to or merged>
//	target-commit <ID of the commit whose files are written>
//	token <32 hex digits>        (part of the name of the command's temp files)
//	end                          (without it the record was cut short)
//
// The paths are not listed: comparing the two commits gives them.
package operation

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/store"
)

const (
	fileName = "OPERATION"
	header   = "joat-operation 1"
	noCommit = "none"
)

// The commands that are recorded. A merge that stops on conflicts is not: it has a record of
// its own (package mergestate).
const (
	Checkout = "checkout"
	Merge    = "merge"
)

// ErrCorrupt is returned by Read when the file does not follow the format.
var ErrCorrupt = errors.New("the record of an interrupted command is damaged")

// Record is a command that has started to change the working folder.
type Record struct {
	Command      string
	Branch       string // the current branch when it started
	Commit       string // the commit of that branch, "" if it had none
	Target       string // the branch being switched to or merged
	TargetCommit string // the commit whose files are being written; for a merge commit, the new one
	Token        string
}

// AbortCommand is what a person types to undo r.
func (r *Record) AbortCommand() string { return "joat " + r.Command + " --abort" }

// Path is where the record of the repository at repoDir is.
func Path(repoDir string) string { return filepath.Join(repoDir, fileName) }

// NewToken returns 32 random hex digits.
func NewToken() string {
	var b [16]byte
	rand.Read(b[:]) // never fails since Go 1.24: it ends the program instead
	return hex.EncodeToString(b[:])
}

// Read returns the record of the repository at repoDir, or nil if there is none.
func Read(repoDir string) (*Record, error) {
	var data []byte
	err := Retry(func() (err error) { // status reads without the lock, perhaps during a rename
		data, err = os.ReadFile(Path(repoDir))
		return err
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the record of an interrupted command: %w", err)
	}
	bad := func(what string) error {
		return fmt.Errorf("%w: %s (deleting %s accepts the files as they are now)", ErrCorrupt, what, Path(repoDir))
	}
	lines := strings.Split(string(data), "\n")
	keys := []string{"command", "branch", "commit", "target", "target-commit", "token"}
	if len(lines) != len(keys)+3 || lines[0] != header || lines[len(keys)+1] != "end" || lines[len(keys)+2] != "" {
		return nil, bad("missing header or end line")
	}
	values := map[string]string{}
	for i, key := range keys {
		v, ok := strings.CutPrefix(lines[i+1], key+" ")
		if !ok {
			return nil, bad(fmt.Sprintf("line %d is not %q", i+2, key))
		}
		values[key] = v
	}
	r := &Record{Command: values["command"], Branch: values["branch"], Commit: values["commit"],
		Target: values["target"], TargetCommit: values["target-commit"], Token: values["token"]}
	validCommit := r.Commit == noCommit || store.ValidID(r.Commit)
	if r.Commit == noCommit {
		r.Commit = ""
	}
	token, err := hex.DecodeString(r.Token)
	switch {
	case r.Command != Checkout && r.Command != Merge:
		return nil, bad("unknown command")
	case refs.ValidBranch(r.Branch) != nil || refs.ValidBranch(r.Target) != nil || r.Branch == r.Target:
		return nil, bad("invalid branch name")
	case !validCommit || !store.ValidID(r.TargetCommit):
		return nil, bad("invalid commit ID")
	case err != nil || len(token) != 16: // it selects the temp files to delete
		return nil, bad("invalid token")
	}
	return r, nil
}

// Write stores r atomically: a temp file, synced, renamed into place. If it fails, there is
// no record.
func (r *Record) Write(repoDir string) error {
	commit := r.Commit
	if commit == "" {
		commit = noCommit
	}
	text := fmt.Sprintf("%s\ncommand %s\nbranch %s\ncommit %s\ntarget %s\ntarget-commit %s\ntoken %s\nend\n",
		header, r.Command, r.Branch, commit, r.Target, r.TargetCommit, r.Token)
	tmp, err := os.CreateTemp(repoDir, fileName+"-tmp-*")
	if err != nil {
		return fmt.Errorf("record the command: %w", err)
	}
	name := tmp.Name()
	_, werr := tmp.WriteString(text)
	merr := tmp.Chmod(0o644)
	serr := tmp.Sync()
	cerr := tmp.Close()
	err = errors.Join(werr, merr, serr, cerr)
	if err == nil {
		err = Retry(func() error { return os.Rename(name, Path(repoDir)) })
	}
	if err != nil {
		os.Remove(name)
		return fmt.Errorf("record the command: %w", err)
	}
	if err := SyncFolder(repoDir); err != nil {
		return fmt.Errorf("record the command: %w", errors.Join(err, Remove(repoDir)))
	}
	return nil
}

// SyncFolder makes a new name in dir survive a power failure. Go has no portable way
// to do that on Windows (a known gap in ADR 0036).
func SyncFolder(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = f.Sync()
	if errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EINVAL) {
		err = nil // some network file systems cannot do this for a folder
	}
	return errors.Join(err, f.Close())
}

// Remove deletes the record. No record is not an error.
func Remove(repoDir string) error {
	if err := Retry(func() error { return os.Remove(Path(repoDir)) }); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete the record of a command: %w", err)
	}
	return nil
}

// Retry runs f a few times, 10 ms apart: on Windows a file that another program has open for
// a moment (a virus scanner) cannot be opened, replaced or deleted.
func Retry(f func() error) error {
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		if err = f(); err == nil || errors.Is(err, os.ErrNotExist) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return err
}
