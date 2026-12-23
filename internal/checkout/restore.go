package checkout

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/textsafe"
)

// Restore sets each of paths, in the working folder and the index, to its version in want
// (path to blob ID), or deletes it if want has none. Unlike MoveTo it overwrites whatever
// plain file is at those paths: that is how "merge --abort" discards the merge (ADR 0026).
// Everything else is left alone, except staged entries that clash with a restored path and
// whose file is gone: those are dropped from the index and returned in dropped. It checks first and changes
// nothing if a path cannot be restored without losing something else or writing through a
// link. before (if not nil) runs after every check and before the first change. Restore can
// be run again after an interruption.
func Restore(project string, paths []string, want map[string]string, before func() error) (written, removed int, dropped []string, err error) {
	repoDir, err := repo.Check(project)
	if err != nil {
		return 0, 0, nil, err
	}
	root, err := filepath.Abs(project)
	if err != nil {
		return 0, 0, nil, err
	}
	ix, err := index.Read(repoDir)
	if err != nil {
		return 0, 0, nil, err
	}
	// from: the paths that will be deleted, in the shape the conflict helpers expect.
	from := map[string]string{}
	var write, remove []string
	for _, p := range paths {
		if id, ok := want[p]; ok {
			if _, err := store.ReadBlob(repoDir, id); err != nil {
				return 0, 0, nil, fmt.Errorf("file %s: %w", textsafe.Quote(p), err)
			}
			if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: id}); err != nil {
				return 0, 0, nil, err
			}
			write = append(write, p)
		} else {
			ix.Remove(p)
			from[p] = ""
			remove = append(remove, p)
		}
	}

	// The index must not end up with a file and a folder of the same name. That can only
	// happen with something staged during the merge. If its file is gone, the entry is
	// dropped; if it is still there, the person has to move it.
	bad, dropped, err := dropClashes(root, ix, write)
	if err != nil {
		return 0, 0, nil, err
	}
	// What is on disk at each path and above it.
	for _, p := range paths {
		ok, err := restorable(root, p, from, want)
		if err != nil {
			return 0, 0, nil, fmt.Errorf("check %s: %w", textsafe.Quote(p), err)
		}
		if !ok {
			bad = append(bad, p)
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return 0, 0, nil, fmt.Errorf("%w: move or delete what is there first (%s)", ErrConflict, named(slices.Compact(bad)))
	}
	if before != nil {
		if err := before(); err != nil {
			return 0, 0, nil, err
		}
	}

	for _, p := range remove {
		path := filepath.Join(root, filepath.FromSlash(p))
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() {
			continue // already gone, or a folder that holds the files being restored
		}
		if err := retry(func() error { return os.Remove(path) }); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, 0, nil, fmt.Errorf("remove %s: %w", textsafe.Quote(p), err)
		}
		removed++
		pruneEmptyParents(root, path)
	}
	for _, p := range write {
		if err := writeFile(repoDir, root, p, want[p]); err != nil {
			return 0, 0, nil, err
		}
		written++
	}
	if err := ix.Write(repoDir); err != nil {
		return 0, 0, nil, err
	}
	return written, removed, dropped, nil
}

// dropClashes looks for staged entries that are a folder above, or lie inside, one of the
// restored paths. Those whose file no longer exists are removed from ix; the others are
// returned.
func dropClashes(root string, ix *index.Index, restored []string) (blocking, dropped []string, err error) {
	inside := func(p, dir string) bool { return strings.HasPrefix(p, dir+"/") }
	isRestored := map[string]bool{}
	for _, p := range restored {
		isRestored[p] = true
	}
	for _, e := range ix.Entries() {
		if isRestored[e.Path] || !slices.ContainsFunc(restored, func(p string) bool { return inside(p, e.Path) || inside(e.Path, p) }) {
			continue
		}
		fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(e.Path)))
		switch {
		// ENOTDIR: a folder above the path is a file now.
		case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || (err == nil && fi.IsDir()):
			ix.Remove(e.Path)
			dropped = append(dropped, e.Path)
		case err != nil:
			return nil, nil, fmt.Errorf("check %s: %w", textsafe.Quote(e.Path), err)
		default:
			blocking = append(blocking, e.Path)
		}
	}
	return blocking, dropped, nil
}

// restorable reports whether path p can be written or deleted safely: every folder above it
// is a real folder (or absent, or a plain file that is being deleted), and p itself is
// absent, a plain file, or, when it is to be written, a folder holding only files that are
// being deleted.
func restorable(root, p string, deleting, want map[string]string) (bool, error) {
	parts := strings.Split(p, "/")
	for i := 1; i < len(parts); i++ {
		anc := strings.Join(parts[:i], "/")
		fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(anc)))
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if fi.Mode().IsRegular() {
			if _, writing := want[p]; !writing {
				return true, nil // nothing can be below a file, so there is nothing to delete
			}
			_, goes := deleting[anc]
			return goes, nil
		}
		if fi.Mode().Type() != fs.ModeDir { // a link, a junction, a special file
			return false, nil
		}
	}
	fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p)))
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	switch {
	case fi.Mode().IsRegular():
		return true, nil
	case fi.Mode().Type() == fs.ModeDir:
		if _, writing := want[p]; !writing {
			return true, nil // nothing to delete here; the folder stays
		}
		return onlyRemoved(root, p, deleting, want), nil
	}
	return false, nil
}
