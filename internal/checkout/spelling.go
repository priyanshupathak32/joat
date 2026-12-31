package checkout

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/textsafe"
)

// This file deals with names that a file system takes for the same one (ADR 0030) or cannot
// store (ADR 0031, ADR 0034).

// ErrCaseClash is returned when a commit holds names that differ only in letter case and the
// file system cannot store both.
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

// ErrReserved is returned when a file would have to be written under a name that this Windows
// version takes for a device.
var ErrReserved = errors.New("this Windows version takes a file name for a device")

// ErrForbidden is returned when a file would have to be written under a name with a character
// that Windows does not allow.
var ErrForbidden = errors.New("Windows does not allow a character in a file name")

// CannotExist reports whether no file can have slash path p on this system: on Windows, a name
// with a forbidden character. Such a file is simply absent, but Windows answers a question
// about it with "invalid name", which Go does not count as fs.ErrNotExist, so callers ask here
// first. It is a variable so that tests can replace it.
var CannotExist = func(p string) bool {
	return runtime.GOOS == "windows" && index.ForbiddenOnWindows(p) != ""
}

// CanStore reports whether this system can store slash path p. On Windows that means no
// forbidden character (ADR 0034), and no name that it takes for a device (ADR 0031). IsLocal asks Windows about names with an extension, such as aux.c, which only older
// versions take for one; it always refuses the bare names. On other systems every valid path
// passes. It is a variable so that tests can replace it.
var CanStore = func(p string) bool {
	if CannotExist(p) {
		return false // without this, Windows would refuse too, but with some files already changed
	}
	return filepath.IsLocal(filepath.FromSlash(p))
}

// checkReserved refuses to write a path that this system cannot store. A file that stays as it is needs no check: the working folder is clean, so it is stored properly.
func checkReserved(write []string, label string) error {
	for _, p := range write {
		if !CanStore(p) {
			cause := ErrReserved
			if index.ForbiddenOnWindows(p) != "" {
				cause = ErrForbidden
			}
			return fmt.Errorf("%w: %s has %s; rename it on another system (Linux, macOS)", cause, label, textsafe.Quote(p))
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

// folders caches the names in each folder, so that many paths in one folder cost one listing.
type folders map[string][]string

func (c folders) names(dir string) ([]string, error) {
	if names, ok := c[dir]; ok {
		return names, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries)) // sorted, because ReadDir sorts
	for _, e := range entries {
		names = append(names, e.Name())
	}
	c[dir] = names
	return names, nil
}

// spelling returns how the file system spells the entry of dir that it finds under name. It
// is name itself unless the file system takes two names for one (case, Unicode form, a
// Windows short name). found is false if there is no such entry.
func (c folders) spelling(dir, name string) (stored string, found bool, err error) {
	if CannotExist(name) {
		return "", false, nil
	}
	fi, err := os.Lstat(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	names, err := c.names(dir)
	if err != nil {
		return "", false, err
	}
	if _, exact := slices.BinarySearch(names, name); exact {
		return name, true, nil
	}
	// Case first, then file identity alone: a hard link has the same identity under a name
	// that has nothing to do with this one.
	for _, n := range names {
		if other, err := os.Lstat(filepath.Join(dir, n)); strings.EqualFold(n, name) && err == nil && os.SameFile(fi, other) {
			return n, true, nil
		}
	}
	for _, n := range names {
		if other, err := os.Lstat(filepath.Join(dir, n)); err == nil && os.SameFile(fi, other) {
			return n, true, nil
		}
	}
	return "", false, fmt.Errorf("%s changed while it was being read; try again", textsafe.Quote(name))
}

// storedPath is spelling for every part of slash path p under root.
func (c folders) storedPath(root, p string) (stored string, found bool, err error) {
	dir := root
	var parts []string
	for _, part := range strings.Split(p, "/") {
		name, found, err := c.spelling(dir, part)
		if err != nil || !found {
			return "", false, err
		}
		parts = append(parts, name)
		dir = filepath.Join(dir, name)
	}
	return strings.Join(parts, "/"), true, nil
}

// errLeftRenamed is part of the error if folders could not be renamed back at once. The undo
// of the whole command may still manage it.
var errLeftRenamed = errors.New("a folder could not be renamed back at once")

// respellFolders renames each existing folder above the paths in write whose name differs
// from the wanted one only in letter case. Files written into Dir while the index says dir
// would look deleted and untracked. It must be the first change: a folder that is in use
// cannot be renamed on Windows, and then the folders already renamed are put back and
// nothing has changed. Call it only where the file system ignores case. undo puts the folders
// back, for a caller that fails before its next change; it returns the error it is given,
// with any failure of its own added.
func respellFolders(root string, write []string) (undo func(error) error, err error) {
	type move struct{ from, to string }
	var done []move
	undo = func(err error) error {
		for _, m := range slices.Backward(done) {
			if uerr := retry(func() error { return os.Rename(m.to, m.from) }); uerr != nil {
				err = fmt.Errorf("%w; also, %w: %w", err, errLeftRenamed, uerr)
			}
		}
		return err
	}
	cache, seen := folders{}, map[string]bool{}
	for _, p := range write {
		dir := root
		parts := strings.Split(p, "/")
		for _, part := range parts[:len(parts)-1] {
			path := filepath.Join(dir, part)
			if !seen[path] {
				seen[path] = true
				stored, found, err := cache.spelling(dir, part)
				if err != nil {
					return nil, undo(err)
				}
				if !found {
					break // nothing deeper exists either
				}
				if stored != part && strings.EqualFold(stored, part) {
					old := filepath.Join(dir, stored)
					if fi, err := os.Lstat(old); err != nil || !fi.IsDir() {
						break // a file that is about to go
					}
					BeforeChange()
					if err := retry(func() error { return os.Rename(old, path) }); err != nil {
						return nil, undo(fmt.Errorf("rename folder %s to %s (is it open in another program?): %w", textsafe.Quote(stored), textsafe.Quote(part), err))
					}
					done = append(done, move{old, path})
					delete(cache, dir)
				}
			}
			dir = path
		}
	}
	return undo, nil
}

// prepare makes the first changes of an operation: the folder names, where the file system
// ignores case, then before (if not nil). If before fails, the folders are put back.
func prepare(root string, write []string, ignoresCase bool, before func() error) error {
	undo := func(err error) error { return err }
	if ignoresCase {
		var err error
		if undo, err = respellFolders(root, write); err != nil {
			return err
		}
	}
	if before != nil {
		if err := before(); err != nil {
			return undo(err)
		}
	}
	return nil
}

// foldFolders is the key under which two paths are equal if their last parts are the same and
// the folders above differ at most in letter case.
func foldFolders(p string) string {
	i := strings.LastIndexByte(p, '/') + 1
	return index.Fold(p[:i]) + p[i:]
}

// spellings holds, for a set of paths, how each of their folders and each path itself is
// spelled, level by level.
type spellings map[string]bool

func spellingsOf(paths []string) spellings {
	s := spellings{}
	for _, p := range paths {
		for _, prefix := range prefixes(p) {
			s[foldFolders(prefix)] = true
		}
	}
	return s
}

// has reports whether every part of p is spelled as in one of the paths, not necessarily the
// same one: with Dir/Sub/x and dir/sub/x it accepts dir/Sub/x, which an interrupted rename of
// the folders leaves behind, but not DIR/Sub/x, which only a person can have made.
func (s spellings) has(p string) bool {
	for _, prefix := range prefixes(p) {
		if !s[foldFolders(prefix)] {
			return false
		}
	}
	return true
}

// prefixes returns a, a/b and a/b/c for a/b/c.
func prefixes(p string) []string {
	var all []string
	for i := range len(p) {
		if p[i] == '/' {
			all = append(all, p[:i])
		}
	}
	return append(all, p)
}

// CheckCurrent refuses a branch name that is only another spelling of cur, the current
// branch. An old repository on a case-sensitive system may hold both as two branches.
func CheckCurrent(repoDir, cur, branch string) error {
	if cur == branch || !strings.EqualFold(cur, branch) {
		return nil
	}
	stored, err := refs.Spelling(repoDir, branch)
	if err != nil || stored == branch {
		return err
	}
	return fmt.Errorf("%w: %s (the current branch is spelled %s)", ErrNoSuchBranch, textsafe.Quote(branch), textsafe.Quote(cur))
}

// FindBranch returns the commit of an existing branch. The name must be spelled as it is
// stored: where case is ignored, the branch file would be found under any spelling.
func FindBranch(repoDir, branch string) (string, error) {
	id, found, err := refs.Branch(repoDir, branch)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("%w: %s (see: joat branch)", ErrNoSuchBranch, textsafe.Quote(branch))
	}
	stored, err := refs.Spelling(repoDir, branch)
	switch {
	case err != nil:
		return "", err
	case stored == "": // found under a Windows short name, or another Unicode form
		return "", fmt.Errorf("%w: %s (see: joat branch)", ErrNoSuchBranch, textsafe.Quote(branch))
	case stored != branch:
		return "", fmt.Errorf("%w: %s (it is spelled %s)", ErrNoSuchBranch, textsafe.Quote(branch), textsafe.Quote(stored))
	}
	return id, nil
}
