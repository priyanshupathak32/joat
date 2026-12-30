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
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/status"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/textsafe"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// ErrDirty is returned when staged or changed work would be lost by switching.
var ErrDirty = errors.New("you have changes that checkout would lose")

// ErrConflict is returned when an untracked item is in the way of a file the switch must write.
var ErrConflict = errors.New("untracked files are in the way")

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
	if strings.EqualFold(cur, branch) && cur != branch {
		// A case-insensitive file system would find the branch file under either spelling.
		return res, fmt.Errorf("%w: %s (the current branch is spelled %s)", ErrNoSuchBranch, textsafe.Quote(branch), textsafe.Quote(cur))
	}
	if cur == branch { // also true on a fresh repository, where main has no file yet
		res.Already = true
		return res, nil
	}
	targetID, found, err := refs.Branch(repoDir, branch)
	if err != nil {
		return res, err
	}
	if !found {
		return res, fmt.Errorf("%w: %s (see: joat branch)", ErrNoSuchBranch, textsafe.Quote(branch))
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
	written, removed, err := MoveTo(project, from, to, "branch "+branch)
	if err != nil {
		return res, err
	}
	// 6. HEAD last: it makes the switch official.
	if err := refs.SetHead(repoDir, branch); err != nil {
		return res, err
	}
	res.Written, res.Removed = written, removed
	return res, nil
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

// MoveTo changes the working folder and the index of the repository at project from the
// files of one commit (from: path to blob ID; nil for a branch with no commits) to the files
// of another (to). The tree must already be clean (RequireClean). It refuses, before
// changing anything, when a blob to be written is missing or corrupt, or when an untracked
// item is in the way. label names the source of "to" in error messages ("branch x").
// Order of work: verify blobs, check conflicts, delete, write, then the index. It does not
// touch HEAD or any branch: the caller does that last, because moving the pointer is what
// makes the change official (ADR 0017, ADR 0023). It returns how many files were written
// and removed.
func MoveTo(project string, from, to map[string]string, label string) (written, removed int, err error) {
	return MoveToAfter(project, from, to, label, nil)
}

// MoveToAfter is MoveTo with a hook: before (if not nil) runs after every check has passed
// and before the first change. A merge records itself there, so that a record never exists
// for a change that was refused.
func MoveToAfter(project string, from, to map[string]string, label string, before func() error) (written, removed int, err error) {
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

	// Every blob to be written must be intact before anything changes.
	for _, p := range write {
		if _, err := store.ReadBlob(repoDir, to[p]); err != nil {
			return 0, 0, fmt.Errorf("%s: file %s: %w", label, textsafe.Quote(p), err)
		}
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

	if before != nil {
		if err := before(); err != nil {
			return 0, 0, err
		}
	}

	// Change the working folder, then the index.
	for _, p := range remove {
		path := filepath.Join(root, filepath.FromSlash(p))
		if err := retry(func() error { return os.Remove(path) }); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, 0, fmt.Errorf("remove %s: %w", textsafe.Quote(p), err)
		}
		pruneEmptyParents(root, path)
	}
	for _, p := range write {
		if err := writeFile(repoDir, root, p, to[p]); err != nil {
			return 0, 0, err
		}
	}
	ix := index.New()
	for _, p := range slices.Sorted(maps.Keys(to)) {
		if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: to[p]}); err != nil {
			return 0, 0, err
		}
	}
	if err := ix.Write(repoDir); err != nil {
		return 0, 0, err
	}
	return len(write), len(remove), nil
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
		return fmt.Errorf("%w: move or delete them first (%s)", ErrConflict, named(bad))
	}
	return nil
}

// ErrCaseClash is returned when a commit holds names that differ only in letter case and the
// file system cannot store both (ADR 0030).
var ErrCaseClash = errors.New("this file system cannot store names that differ only in letter case")

// checkCase refuses a snapshot in which two paths would be one file here: the second would
// silently overwrite the first.
func checkCase(to map[string]string, label string) error {
	names := index.Spellings{}
	for _, p := range slices.Sorted(maps.Keys(to)) {
		if part, clash := names.Add(p); clash != "" {
			return fmt.Errorf("%w: %s has both %s and %s; remove or rename one of them on a system that can (Linux)",
				ErrCaseClash, label, textsafe.Quote(clash), textsafe.Quote(part))
		}
	}
	return nil
}

// caseInsensitive reports whether the project folder ignores letter case, by looking for its
// .joat folder under another spelling. The answer is for that folder: a file system can be
// mounted, or on Windows set, differently further down.
func caseInsensitive(root string) (bool, error) {
	a, err := os.Stat(filepath.Join(root, repo.DirName))
	if err != nil {
		return false, err
	}
	b, err := os.Stat(filepath.Join(root, strings.ToUpper(repo.DirName)))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(a, b), nil
}

func sameFile(root, p, q string) bool {
	a, aerr := os.Lstat(filepath.Join(root, filepath.FromSlash(p)))
	b, berr := os.Lstat(filepath.Join(root, filepath.FromSlash(q)))
	return aerr == nil && berr == nil && a.Mode().IsRegular() && os.SameFile(a, b)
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
		if os.Remove(dir) != nil {
			return
		}
	}
}

// writeFile writes blob id to the working file for slash path p: into a temp file in the
// same folder, synced, then renamed over the target.
func writeFile(repoDir, root, p, id string) error {
	content, err := store.ReadBlob(repoDir, id)
	if err != nil {
		return fmt.Errorf("file %s: %w", textsafe.Quote(p), err)
	}
	path := filepath.Join(root, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("write %s: %w", textsafe.Quote(p), err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".joat-tmp-*")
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
