// Package checkout implements "joat checkout <branch>" (ADR 0017): it moves HEAD, the index
// and the working files from the current branch's commit to another branch's commit, and
// refuses rather than overwrite anything.
package checkout

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/mergestate"
	"github.com/priyanshupathak32/joat/internal/operation"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/status"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/textsafe"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// ErrDirty is returned when staged or changed work would be lost by switching.
var ErrDirty = errors.New("you have changes that checkout would lose")

// ErrConflict is returned when something of the person's is in the way of a file that must be
// written: untracked for a switch, possibly staged for "merge --abort".
var ErrConflict = errors.New("files are in the way")

// ErrLastCopy is returned when the stored copy of a tracked file is needed, to delete or
// replace the file safely or as part of the result, but cannot be read, so that the file in
// the working folder may be the only copy left.
var ErrLastCopy = errors.New("the working folder may hold the only copy of a file")

// ErrNoSuchBranch is returned when the branch does not exist.
var ErrNoSuchBranch = errors.New("no such branch")

// Result says what Switch did.
type Result struct {
	Branch  string
	Already bool // the branch was already current; nothing changed
	Written int  // files created or changed
	Removed int  // files deleted
}

// maxNamed caps how many paths an error names.
const maxNamed = 5

// Switch moves the repository at project (the folder that contains .joat) to the branch.
func Switch(project, branch string) (Result, error) {
	res := Result{Branch: branch}
	if err := refs.ValidBranch(branch); err != nil {
		return res, err
	}
	repoDir, err := repo.Check(project)
	if err != nil {
		return res, err
	}
	cur, err := refs.Head(repoDir)
	if err != nil {
		return res, err
	}
	if err := CheckCurrent(repoDir, cur, branch); err != nil {
		return res, err
	}
	if cur == branch { // also true on a fresh repository, where main has no file yet
		res.Already = true
		return res, nil
	}
	targetID, err := FindBranch(repoDir, branch)
	if err != nil {
		return res, err
	}

	// A merge that stopped on conflicts must be finished or aborted on its own branch.
	if st, err := commit.PendingMerge(repoDir); err != nil {
		return res, err
	} else if st != nil {
		return res, mergestate.ErrInProgress
	}

	// 1. The tree must be clean, so index = current commit = working files.
	if err := RequireClean(project); err != nil {
		return res, err
	}

	// 2. Both trees, flattened.
	tip, err := commit.ReadTip(repoDir)
	if err != nil {
		return res, err
	}
	var from map[string]string
	if tip.Commit != "" {
		if from, err = tree.Flatten(repoDir, tip.Tree); err != nil {
			return res, fmt.Errorf("branch %s: %w", cur, err)
		}
	}
	tc, err := commit.Read(repoDir, targetID)
	if err != nil {
		return res, fmt.Errorf("branch %s: %w", branch, err)
	}
	to, err := tree.Flatten(repoDir, tc.Tree)
	if err != nil {
		return res, fmt.Errorf("branch %s: %w", branch, err)
	}

	// 3-5. Verify, check conflicts, change the working folder and the index.
	// 6. HEAD last: it makes the switch official.
	rec := operation.Record{Command: operation.Checkout, Branch: cur, Commit: tip.Commit, Target: branch, TargetCommit: targetID}
	written, removed, err := Change(project, rec, from, to, "branch "+branch, func() error {
		return refs.SetHead(repoDir, branch)
	})
	if err != nil {
		return res, err
	}
	res.Written, res.Removed = written, removed
	return res, nil
}

// putBack undoes at once what command, which failed with err, had already changed (ADR 0036),
// and adds to err what became of the project. If that fails too, the record stays for --abort.
func putBack(project, repoDir, command string, err error) error {
	rec, complete, rerr := Unfinished(repoDir)
	switch {
	case errors.Is(rerr, ErrUnclear): // something that ignores the lock moved HEAD or the branch
		return fmt.Errorf("the %s stopped part way, and nothing was put back: %w; %w", command, err, rerr)
	case rerr != nil:
		return fmt.Errorf("the %s stopped: %w; whether something must be put back could not be checked: %w; when the cause is gone, run joat %s --abort",
			command, err, rerr, command)
	case rec == nil: // it had not begun to change anything
		return err
	case complete: // only possible if something that ignores the lock moved HEAD or the branch
		return fmt.Errorf("the %s stopped part way, but HEAD or the branch is already where it was going, so nothing was put back; joat status shows what is missing: %w", command, err)
	}
	if _, uerr := Abort(project, command); uerr != nil {
		return fmt.Errorf("the %s stopped part way: %w; putting everything back failed too: %w; when the cause is gone, run %s",
			command, err, uerr, rec.AbortCommand())
	}
	return fmt.Errorf("the %s failed; files, index and branch are as before: %w", command, err)
}

// CreateAndSwitch creates a branch at the current commit and makes it current (ADR 0028). Both
// branches name the same commit, so the working folder and the index are not touched and
// uncommitted changes carry over. It refuses while a merge is unfinished.
func CreateAndSwitch(project, branch string) error {
	return createAndSwitch(project, branch, refs.SetHead)
}

// createAndSwitch is CreateAndSwitch with the last step passed in, so that a test can fail it.
func createAndSwitch(project, branch string, setHead func(repoDir, name string) error) error {
	repoDir, err := repo.Check(project)
	if err != nil {
		return err
	}
	if st, err := commit.PendingMerge(repoDir); err != nil {
		return err
	} else if st != nil {
		return mergestate.ErrInProgress
	}
	if _, err := refs.Create(repoDir, branch); err != nil {
		return err
	}
	if err := setHead(repoDir, branch); err != nil {
		return fmt.Errorf("branch %s was created, but switching to it failed: %w", textsafe.Quote(branch), err)
	}
	return nil
}

// RequireClean returns ErrDirty (naming up to five paths) unless the index equals the current
// commit's tree and the working files equal the index, for every tracked path. Untracked
// files are not looked at here. Callers that change the working folder from one commit to
// another (checkout, fast-forward merge) rely on this: with a clean tree only the
// difference between the two commits needs to be touched.
func RequireClean(project string) error {
	st, err := status.Compute(project)
	if err != nil {
		return err
	}
	var dirty []string
	for _, group := range [][]string{st.Added, st.Changed, st.Removed, st.Modified, st.Deleted} {
		dirty = append(dirty, group...)
	}
	if len(dirty) > 0 {
		slices.Sort(dirty)
		return fmt.Errorf("%w: commit them first (%s)", ErrDirty, named(slices.Compact(dirty)))
	}
	return nil
}

// Change carries out a checkout, or a merge without conflicts, so that it can be undone if it
// is interrupted (ADR 0036): it records rec (its Token is filled in here), changes the working
// folder and the index from the files of one commit (from: path to blob ID; nil for a branch
// with no commits) to those of another (to), calls finish, and deletes the record. from and to
// must be the files of rec.Commit and rec.TargetCommit. finish moves HEAD or the branch: that
// comes last, because it makes the change official (ADR 0017, ADR 0023). label names the
// source of "to" in error messages ("branch x").
//
// The tree must already be clean (RequireClean). Change refuses, before changing anything,
// when a blob to be written is missing or corrupt, when that is so for the old version of a
// file it would delete or replace (ErrLastCopy), or when an untracked item is in the way. If it
// fails later, it puts everything back at once. It returns how many files were written and
// removed.
func Change(project string, rec operation.Record, from, to map[string]string, label string, finish func() error) (written, removed int, err error) {
	repoDir, err := repo.Check(project)
	if err != nil {
		return 0, 0, err
	}
	rec.Token = operation.NewToken()
	written, removed, err = move(project, from, to, label, moveOptions{record: &rec})
	if err != nil {
		return 0, 0, putBack(project, repoDir, rec.Command, err)
	}
	BeforeChange()
	if err := finish(); err != nil {
		return 0, 0, putBack(project, repoDir, rec.Command, err)
	}
	// If the record cannot be deleted now, the next command sees that HEAD or the branch has
	// moved, and deletes it (CheckUnfinished).
	BeforeChange()
	operation.Remove(repoDir)
	return written, removed, nil
}

// MoveToAfter changes the working folder and the index like Change, with the same checks, but
// for a merge that stops on conflicts, which keeps its own record: before (if not nil) runs
// after every check has passed and before the first change to a file; folders may have been
// renamed in case by then, and are put back if before fails. So a record never exists for a
// change that was refused.
func MoveToAfter(project string, from, to map[string]string, label string, before func() error) (written, removed int, err error) {
	return move(project, from, to, label, moveOptions{before: before})
}

// moveOptions is what differs between the commands that use move.
type moveOptions struct {
	// record, if not nil, is written after every check and before the first change of any kind.
	// It is deleted again if the change cannot start; otherwise the caller deletes it.
	record *operation.Record
	before func() error // see MoveToAfter
}

// move does the work of Change and MoveToAfter. Order: verify blobs (old, then new), check
// conflicts, delete, write, then the index.
func move(project string, from, to map[string]string, label string, opt moveOptions) (written, removed int, err error) {
	repoDir, err := repo.Check(project)
	if err != nil {
		return 0, 0, err
	}
	var remove, write []string
	for p := range from {
		if _, ok := to[p]; !ok {
			remove = append(remove, p)
		}
	}
	for p, id := range to {
		if from[p] != id { // new, or different: a different file is simply rewritten
			write = append(write, p)
		}
	}
	slices.Sort(remove)
	slices.Sort(write)
	if err := checkReserved(write, label); err != nil {
		return 0, 0, err
	}

	// The old version of every file that is deleted or replaced must be readable: if the store
	// cannot give it back, the file in the working folder may be the last copy (ADR 0036).
	intact := map[string]bool{} // blob IDs already read, so that each is read once here
	var lost []lostCopy
	for _, paths := range [][]string{remove, write} {
		for _, p := range paths {
			id, tracked := from[p]
			if !tracked || intact[id] {
				continue
			}
			if _, err := store.ReadBlob(repoDir, id); err != nil {
				lost = append(lost, lostCopy{p, id, err})
				continue
			}
			intact[id] = true
		}
	}
	if len(lost) > 0 {
		return 0, 0, lastCopyError(lost)
	}
	// So must every blob to be written, before anything changes.
	for _, p := range write {
		if intact[to[p]] {
			continue
		}
		if _, err := store.ReadBlob(repoDir, to[p]); err != nil {
			err = ExplainUnreadable(from, to[p], err)
			return 0, 0, fmt.Errorf("%s: file %s: %w", label, textsafe.Quote(p), err)
		}
		intact[to[p]] = true
	}

	// Nothing untracked may be in the way.
	// root must be absolute: pruneEmptyParents compares paths, and "." would never match.
	root, err := filepath.Abs(project)
	if err != nil {
		return 0, 0, err
	}
	ignoresCase, err := caseInsensitive(root)
	if err != nil {
		return 0, 0, err
	}
	var renamed map[string]string
	if ignoresCase {
		if err := checkCase(to, label); err != nil {
			return 0, 0, err
		}
		renamed = make(map[string]string, len(remove))
		for _, p := range remove {
			renamed[index.Fold(p)] = p
		}
	}
	if err := checkConflicts(root, write, from, to, renamed); err != nil {
		return 0, 0, err
	}

	token := ""
	if opt.record != nil {
		token = opt.record.Token
		BeforeChange()
		if err := opt.record.Write(repoDir); err != nil {
			return 0, 0, err
		}
	}
	if err := prepare(root, write, ignoresCase, opt.before); err != nil {
		if opt.record != nil && !errors.Is(err, errLeftRenamed) { // nothing has changed
			err = errors.Join(err, operation.Remove(repoDir))
		}
		return 0, 0, err
	}

	// Change the working folder, then the index.
	for _, p := range remove {
		path := filepath.Join(root, filepath.FromSlash(p))
		BeforeChange()
		if err := retry(func() error { return os.Remove(path) }); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, 0, fmt.Errorf("remove %s: %w", textsafe.Quote(p), err)
		}
		pruneEmptyParents(root, path)
	}
	for _, p := range write {
		_, replaces := from[p]
		if err := writeFile(repoDir, root, p, to[p], replaces, token); err != nil {
			return 0, 0, err
		}
	}
	ix := index.New()
	for _, p := range slices.Sorted(maps.Keys(to)) {
		if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: to[p]}); err != nil {
			return 0, 0, err
		}
	}
	BeforeChange()
	if err := ix.Write(repoDir); err != nil {
		return 0, 0, err
	}
	return len(write), len(remove), nil
}

// lostCopy is a tracked file whose stored copy, blob id, cannot be read because of err.
type lostCopy struct {
	path, id string
	err      error
}

// lastCopyError names the files (never none) and says how to store them again. It is for a
// clean tree, where the file in the working folder still has exactly the lost content.
// "joat add" writes an object that is missing or only damaged in a pack, but takes a loose file
// that is there for good, so a damaged one has to be deleted first.
func lastCopyError(lost []lostCopy) error {
	var missing, damaged, tooLarge, paths, objects []string
	for _, l := range lost {
		paths = append(paths, l.path)
		switch {
		case errors.Is(l.err, store.ErrNotFound), errors.Is(l.err, store.ErrCorrupt) && !store.LooseDamaged(l.err):
			missing = append(missing, l.path)
		case errors.Is(l.err, store.ErrCorrupt):
			damaged = append(damaged, l.path)
			objects = append(objects, repo.DirName+"/objects/"+l.id[:2]+"/"+l.id[2:])
		case errors.Is(l.err, store.ErrTooLarge): // stored before there was a limit, or damaged
			tooLarge = append(tooLarge, l.path)
		}
	}
	var advice []string
	if len(missing) > 0 {
		advice = append(advice, "run joat add on "+named(missing)+" to store it again")
	}
	if len(damaged) > 0 {
		advice = append(advice, "delete the damaged "+named(objects)+", then run joat add on "+named(damaged))
	}
	if len(tooLarge) > 0 {
		advice = append(advice, "stop tracking "+named(tooLarge)+" with joat rm --cached and commit; the file stays")
	}
	if len(advice) == 0 {
		advice = append(advice, "see joat fsck")
	}
	return fmt.Errorf("%w (%s): the stored copy cannot be read; %s: %w", ErrLastCopy, named(paths), strings.Join(advice, "; "), lost[0].err)
}

// ExplainUnreadable improves err, the failure to read blob id, if a file of the current
// commit (from: path to blob ID) has that content: then the working folder, which must be
// clean, can supply it, and the error says how. Otherwise it returns err as it is.
func ExplainUnreadable(from map[string]string, id string, err error) error {
	for _, p := range slices.Sorted(maps.Keys(from)) {
		if from[p] == id {
			return lastCopyError([]lostCopy{{p, id, err}})
		}
	}
	return err
}

func named(paths []string) string {
	var q []string
	for i, p := range paths {
		if i == maxNamed {
			q = append(q, fmt.Sprintf("and %d more", len(paths)-maxNamed))
			break
		}
		q = append(q, textsafe.Quote(p))
	}
	return strings.Join(q, ", ")
}

// checkConflicts refuses when a path the switch must create is already occupied by
// something the switch would not remove. A path in "write" that is also in "from" is a
// tracked file (the tree is clean, so it holds the old content) and is replaced in place.
// renamed is nil unless the file system ignores case; then it maps the Fold of each tracked
// file that goes away to its path.
func checkConflicts(root string, write []string, from, to, renamed map[string]string) error {
	var bad []string
	for _, p := range write {
		if _, tracked := from[p]; tracked {
			continue
		}
		c, err := conflict(root, p, from, to)
		if err != nil {
			return fmt.Errorf("check %s: %w", textsafe.Quote(p), err)
		}
		// README becoming readme: what is "in the way" is the old file itself, which is deleted
		// before the new one is written.
		if old, ok := renamed[index.Fold(p)]; c && ok && sameFile(root, old, p) {
			c = false
		}
		if c {
			bad = append(bad, p)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("%w: move or delete these untracked files first (%s)", ErrConflict, named(bad))
	}
	return nil
}

// conflict reports whether creating file p would collide with an untracked item. An error
// from the file system other than "does not exist" is returned as it is, not called a conflict.
func conflict(root, p string, from, to map[string]string) (bool, error) {
	parts := strings.Split(p, "/")
	// Every ancestor must be absent, a real folder, or a tracked file that goes away.
	for i := 1; i < len(parts); i++ {
		anc := strings.Join(parts[:i], "/")
		fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(anc)))
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil // nothing deeper can exist either
		}
		if err != nil {
			return false, err
		}
		if fi.IsDir() {
			continue
		}
		if _, tracked := from[anc]; tracked {
			if _, keeps := to[anc]; !keeps {
				return false, nil // the old file is removed first, then the folder is made; nothing is below it
			}
		}
		return true, nil
	}
	fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p)))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !fi.IsDir() {
		return true, nil // an untracked file, a link, a special file
	}
	// A folder where a file must go is fine only if it holds nothing but tracked files that
	// the switch deletes (the folder is then empty and is removed first).
	return !onlyRemoved(root, p, from, to), nil
}

// onlyRemoved reports whether folder rel is non-empty at every level and holds only tracked
// files that the switch deletes. An empty folder is not "about to be removed": nothing
// deletes it, so the new file could not be written.
func onlyRemoved(root, rel string, from, to map[string]string) bool {
	ok := true
	filepath.WalkDir(filepath.Join(root, filepath.FromSlash(rel)), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			ok = false
			return filepath.SkipAll
		}
		if d.IsDir() {
			if entries, rerr := os.ReadDir(path); rerr != nil || len(entries) == 0 {
				ok = false
				return filepath.SkipAll
			}
			return nil
		}
		r, _ := filepath.Rel(root, path)
		r = filepath.ToSlash(r)
		if _, tracked := from[r]; !tracked || d.Type() != 0 {
			ok = false
			return filepath.SkipAll
		}
		if _, keeps := to[r]; keeps {
			ok = false
			return filepath.SkipAll
		}
		return nil
	})
	return ok
}

// RemoveFile deletes the working file at slash path p under root (an absolute path) and then
// the folders this leaves empty. It refuses if p is not a plain file or if a folder above it
// is a link, so nothing outside root is ever deleted. The caller must already know that the
// content may go. "joat rm" uses it (ADR 0027).
func RemoveFile(root, p string) error {
	parts := strings.Split(p, "/")
	path := root
	for i, part := range parts {
		path = filepath.Join(path, part)
		fi, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("remove %s: %w", textsafe.Quote(p), err)
		}
		if last := i == len(parts)-1; last && !fi.Mode().IsRegular() || !last && fi.Mode().Type() != fs.ModeDir {
			return fmt.Errorf("remove %s: it changed while removing; try again", textsafe.Quote(p))
		}
	}
	if err := retry(func() error { return os.Remove(path) }); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", textsafe.Quote(p), err)
	}
	pruneEmptyParents(root, path)
	return nil
}

// pruneEmptyParents removes the now-empty folders above path, stopping at root. os.Remove
// refuses a folder that still holds anything, so untracked files are never lost.
func pruneEmptyParents(root, path string) {
	for dir := filepath.Dir(path); dir != root && strings.HasPrefix(dir, root); dir = filepath.Dir(dir) {
		BeforeChange()
		if os.Remove(dir) != nil {
			return
		}
	}
}

// writeFile writes blob id to the working file for slash path p: into a temp file in the
// same folder, synced, then renamed over the target. Unless replace is set, it refuses if
// there is something at p by then. The checks made earlier rule that out, except when the file
// system takes two names of one commit for the same file and checkCase does not (ADR 0030).
// token, if not empty, becomes part of the temp file's name, so that the undo of an
// interrupted command knows its own (ADR 0036).
func writeFile(repoDir, root, p, id string, replace bool, token string) error {
	content, err := store.ReadBlob(repoDir, id)
	if err != nil {
		return fmt.Errorf("file %s: %w", textsafe.Quote(p), err)
	}
	path := filepath.Join(root, filepath.FromSlash(p))
	BeforeChange()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("write %s: %w", textsafe.Quote(p), err)
	}
	BeforeChange()
	tmp, err := os.CreateTemp(filepath.Dir(path), tempPrefix(token)+"*")
	if err != nil {
		return fmt.Errorf("write %s: %w", textsafe.Quote(p), err)
	}
	name := tmp.Name()
	_, werr := tmp.Write(content)
	merr := tmp.Chmod(0o644)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, merr, serr, cerr); err != nil {
		os.Remove(name)
		return fmt.Errorf("write %s: %w", textsafe.Quote(p), err)
	}
	if !replace {
		if _, err := os.Lstat(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			os.Remove(name)
			return fmt.Errorf("write %s: %w", textsafe.Quote(p), err)
		} else if err == nil {
			os.Remove(name)
			return fmt.Errorf("write %s: something is already there; this file system may take two names of the commit for one", textsafe.Quote(p))
		}
	}
	BeforeChange()
	if err := retry(func() error { return os.Rename(name, path) }); err != nil {
		os.Remove(name)
		return fmt.Errorf("write %s: %w", textsafe.Quote(p), err)
	}
	return nil
}

// retry runs f up to 10 times, 10 ms apart, until it succeeds or reports that the file does
// not exist. On Windows, deleting or replacing a file that another program (an editor, a
// virus scanner) has open fails for a moment; elsewhere the first attempt succeeds.
func retry(f func() error) error {
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		if err = f(); err == nil || errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return err
}
