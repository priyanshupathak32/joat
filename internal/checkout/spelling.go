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
	"syscall"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/textsafe"
)

// This file deals with names that a file system takes for the same one (ADR 0030).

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

// respellFolders renames each existing folder above the paths in write whose name differs
// from the wanted one only in letter case. Files written into Dir while the index says dir
// would look deleted and untracked. It must be the first change: a folder that is in use
// cannot be renamed on Windows, and then the folders already renamed are put back and
// nothing has changed. Call it only where the file system ignores case.
func respellFolders(root string, write []string) error {
	type move struct{ from, to string }
	var done []move
	undo := func(err error) error {
		for _, m := range slices.Backward(done) {
			if uerr := retry(func() error { return os.Rename(m.to, m.from) }); uerr != nil {
				err = fmt.Errorf("%w; also, a folder was left renamed: %w", err, uerr)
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
					return undo(err)
				}
				if !found {
					break // nothing deeper exists either
				}
				if stored != part && strings.EqualFold(stored, part) {
					old := filepath.Join(dir, stored)
					if fi, err := os.Lstat(old); err != nil || !fi.IsDir() {
						break // a file that is about to go
					}
					if err := retry(func() error { return os.Rename(old, path) }); err != nil {
						return undo(fmt.Errorf("rename folder %s to %s (is it open in another program?): %w", textsafe.Quote(stored), textsafe.Quote(part), err))
					}
					done = append(done, move{old, path})
					delete(cache, dir)
				}
			}
			dir = path
		}
	}
	return nil
}
