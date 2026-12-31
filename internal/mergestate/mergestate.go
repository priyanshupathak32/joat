// Package mergestate reads and writes <repo>/MERGE_STATE, the record of a merge that stopped
// on conflicts (ADR 0026).
//
//	joat-merge 1
//	status started|ready
//	ours <commit id>
//	theirs <commit id>
//	branch <name of the branch being merged>
//	message <commit message, as a Go quoted string>
//	touched <path>               (one per path the merge changes)
//	conflict <blob id> <path>    (one per file left with conflict markers)
//	end                          (without it the record was cut short)
//
// It is its own package so that commit and checkout can refuse to run over a merge without
// importing package merge (which imports them).
package mergestate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/store"
)

const (
	fileName = "MERGE_STATE"
	header   = "joat-merge 1"
)

// ErrCorrupt is returned by Read when the file does not follow the format.
var ErrCorrupt = errors.New("merge state is corrupt")

// ErrInProgress is returned by commands that must not run while a merge is unfinished.
var ErrInProgress = errors.New("a merge is in progress: finish it (joat add, then joat commit) or undo it (joat merge --abort)")

// State is an unfinished merge.
type State struct {
	// Ready is false until the working folder and index hold the merge result. A merge that
	// was interrupted stays not ready: it can be aborted but never committed.
	Ready   bool
	Ours    string // the commit the current branch was at
	Theirs  string // the commit being merged
	Branch  string // the branch being merged
	Message string
	Touched []string // paths the merge changes; what --abort restores
	// Conflicts maps each path left with markers to the blob ID of the marked-up text.
	Conflicts map[string]string
}

func path(repoDir string) string { return filepath.Join(repoDir, fileName) }

// Read returns the unfinished merge of the repository at repoDir, or nil if there is none.
// Every path is validated: --abort deletes and writes them.
func Read(repoDir string) (*State, error) {
	data, err := os.ReadFile(path(repoDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read merge state: %w", err)
	}
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s (delete %s if you are sure no merge is wanted)", ErrCorrupt, fmt.Sprintf(format, args...), path(repoDir))
	}
	body, ok := strings.CutSuffix(string(data), "\n")
	lines := strings.Split(body, "\n")
	if !ok || len(lines) < 7 || lines[0] != header || lines[len(lines)-1] != "end" {
		return nil, bad("missing header or end line")
	}
	lines = lines[:len(lines)-1]
	var fields [5]string
	for i, key := range []string{"status", "ours", "theirs", "branch", "message"} {
		v, ok := strings.CutPrefix(lines[i+1], key+" ")
		if !ok {
			return nil, bad("line %d: want %q", i+2, key)
		}
		fields[i] = v
	}
	s := &State{Ready: fields[0] == "ready", Ours: fields[1], Theirs: fields[2], Branch: fields[3], Conflicts: map[string]string{}}
	if !s.Ready && fields[0] != "started" {
		return nil, bad("unknown status")
	}
	if !store.ValidID(s.Ours) || !store.ValidID(s.Theirs) {
		return nil, bad("invalid commit ID")
	}
	if index.ValidateComponent(s.Branch) != nil {
		return nil, bad("invalid branch name")
	}
	if s.Message, err = strconv.Unquote(fields[4]); err != nil {
		return nil, bad("invalid message")
	}
	for n, line := range lines[6:] {
		kind, rest, _ := strings.Cut(line, " ")
		switch kind {
		case "touched":
			if index.ValidatePath(rest) != nil {
				return nil, bad("line %d: invalid path", n+7)
			}
			s.Touched = append(s.Touched, rest)
		case "conflict":
			id, p, ok := strings.Cut(rest, " ")
			if !ok || !store.ValidID(id) || index.ValidatePath(p) != nil {
				return nil, bad("line %d: invalid conflict", n+7)
			}
			s.Conflicts[p] = id
		default:
			return nil, bad("line %d: unknown entry", n+7)
		}
	}
	if len(s.Conflicts) == 0 {
		return nil, bad("no conflicted file")
	}
	touched := make(map[string]bool, len(s.Touched))
	for _, p := range s.Touched {
		touched[p] = true
	}
	for p := range s.Conflicts {
		if !touched[p] {
			return nil, bad("a conflicted file is not among the touched ones")
		}
	}
	return s, nil
}

// Write stores s atomically: a temp file, synced, renamed into place.
func (s *State) Write(repoDir string) error {
	var sb strings.Builder
	status := "started"
	if s.Ready {
		status = "ready"
	}
	fmt.Fprintf(&sb, "%s\nstatus %s\nours %s\ntheirs %s\nbranch %s\nmessage %s\n",
		header, status, s.Ours, s.Theirs, s.Branch, strconv.Quote(s.Message))
	for _, p := range s.Touched {
		fmt.Fprintf(&sb, "touched %s\n", p)
	}
	for _, p := range s.ConflictPaths() {
		fmt.Fprintf(&sb, "conflict %s %s\n", s.Conflicts[p], p)
	}
	sb.WriteString("end\n")
	tmp, err := os.CreateTemp(repoDir, "MERGE_STATE-tmp-*")
	if err != nil {
		return fmt.Errorf("write merge state: %w", err)
	}
	name := tmp.Name()
	_, werr := tmp.WriteString(sb.String())
	merr := tmp.Chmod(0o644)
	serr := tmp.Sync()
	cerr := tmp.Close()
	err = errors.Join(werr, merr, serr, cerr)
	if err == nil {
		err = retry(func() error { return os.Rename(name, path(repoDir)) })
	}
	if err != nil {
		os.Remove(name)
		return fmt.Errorf("write merge state: %w", err)
	}
	return nil
}

// retry runs f a few times, 10 ms apart: on Windows a file that another program has open for
// a moment (a virus scanner) cannot be replaced or deleted.
func retry(f func() error) error {
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		if err = f(); err == nil || errors.Is(err, os.ErrNotExist) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return err
}

// ConflictPaths returns the conflicted paths, sorted.
func (s *State) ConflictPaths() []string {
	out := make([]string, 0, len(s.Conflicts))
	for p := range s.Conflicts {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// Remove deletes the record. No record is not an error.
func Remove(repoDir string) error {
	if err := retry(func() error { return os.Remove(path(repoDir)) }); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove merge state: %w", err)
	}
	return nil
}
