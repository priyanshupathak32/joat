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

// Restored is what Restore did.
type Restored struct {
	Written, Removed int      // files
	Dropped          []string // staged entries that clashed with a restored path and whose file was gone
}

// Copy says where in the repository the content of a file can be found.
type Copy struct{ Path, ID string }

// Restore sets each of paths, in the working folder and the index, to its version in want
// (path to blob ID), or deletes it if want has none. Unlike Change it overwrites whatever
// plain file is at those paths: that is how "merge --abort" discards the merge (ADR 0026).
// Everything else is left alone, except staged entries that clash with a restored path and
// whose file is gone: those are dropped from the index and returned in Dropped. It checks
// first and changes nothing if a path cannot be restored without losing something else or
// writing through a link. A file whose name or folder is spelled on disk as in none of
// paths, only in case for example, belongs to the person and is refused too (ADR 0030). before
// runs after every check and before the first change to a file; only folders may have been
// renamed in case by then. Restore can be run again after an interruption. A path that cannot
// exist on this system (a repository copied to Windows) is restored in the index only, and
// then shows as deleted: refusing would leave no way to undo the merge there (ADR 0034).
//
// Nothing is lost for good: before the first change, the content of every file that goes is
// stored in the repository, if it is not there already (ADR 0039). before gets the files for which
// that was new. It has to tell the person, because a second run after an error or a crash finds
// the copies stored and cannot name them again.
func Restore(project string, paths []string, want map[string]string, before func(kept []Copy) error) (res Restored, err error) {
	repoDir, err := repo.Check(project)
	if err != nil {
		return Restored{}, err
	}
	root, err := filepath.Abs(project)
	if err != nil {
		return Restored{}, err
	}
	ix, err := index.Read(repoDir)
	if err != nil {
		return Restored{}, err
	}
	// from: the paths that will be deleted, in the shape the conflict helpers expect.
	from := map[string]string{}
	var write, remove []string
	for _, p := range paths {
		if id, ok := want[p]; ok {
			if _, err := store.ReadBlob(repoDir, id); err != nil {
				return Restored{}, fmt.Errorf("file %s: %w", textsafe.Quote(p), err)
			}
			if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: id}); err != nil {
				return Restored{}, err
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
	disk := folders{}
	bad, dropped, err := dropClashes(root, disk, ix, write, want)
	if err != nil {
		return Restored{}, err
	}
	// What is on disk at each path and above it.
	// A folder may be spelled differently: an interrupted merge or abort may have renamed it.
	touched := spellingsOf(paths)
	write = slices.DeleteFunc(write, CannotExist)
	remove = slices.DeleteFunc(remove, CannotExist)
	for _, p := range paths {
		if CannotExist(p) {
			continue
		}
		stored, found, err := disk.storedPath(root, p)
		if err != nil {
			return Restored{}, fmt.Errorf("check %s: %w", textsafe.Quote(p), err)
		}
		if found && !touched.has(stored) {
			bad = append(bad, stored)
			continue
		}
		ok, err := restorable(root, p, from, want)
		if err != nil {
			return Restored{}, fmt.Errorf("check %s: %w", textsafe.Quote(p), err)
		}
		if !ok {
			bad = append(bad, p)
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return Restored{}, fmt.Errorf("%w: move or delete what is there first (%s)", ErrConflict, named(slices.Compact(bad)))
	}
	res.Dropped = dropped
	kept, err := keepCopies(repoDir, root, slices.Concat(write, remove), want)
	if err != nil {
		return Restored{}, err
	}
	ignoresCase, err := caseInsensitive(root)
	if err != nil {
		return Restored{}, err
	}
	if err := prepare(root, write, ignoresCase, func() error { return before(kept) }); err != nil {
		return Restored{}, err
	}

	for _, p := range remove {
		path := filepath.Join(root, filepath.FromSlash(p))
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() {
			continue // already gone, or a folder that holds the files being restored
		}
		if err := retry(func() error { return os.Remove(path) }); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Restored{}, fmt.Errorf("remove %s: %w", textsafe.Quote(p), err)
		}
		res.Removed++
		pruneEmptyParents(root, path)
	}
	for _, p := range write {
		if err := writeFile(repoDir, root, p, want[p], true, ""); err != nil {
			return Restored{}, err
		}
		res.Written++
	}
	if err := ix.Write(repoDir); err != nil {
		return Restored{}, err
	}
	return res, nil
}

// keepCopies makes sure that the content of every file that Restore is about to replace or delete
// can still be read from the repository afterwards, and returns the files that it had to store.
// Those hold something that no merge wrote: an edit, or a file of the person's that a forged
// merge record names (ADR 0039).
func keepCopies(repoDir, root string, paths []string, want map[string]string) (kept []Copy, err error) {
	for _, p := range paths {
		path := filepath.Join(root, filepath.FromSlash(p))
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() {
			continue // nothing there that Restore would touch
		}
		fail := func(err error) error {
			return fmt.Errorf("keep a copy of %s before undoing the merge: %w; move the file away and try again", textsafe.Quote(p), err)
		}
		if fi.Size() > store.MaxBlobSize {
			return nil, fail(store.ErrTooLarge)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, fail(err)
		}
		id := store.HashBlob(content)
		if id == want[p] { // readable, Restore checked that
			continue
		}
		_, unread := store.ReadBlob(repoDir, id)
		if _, err := store.WriteBlob(repoDir, content); err != nil { // even if it can be read: perhaps through a link
			return nil, fail(err)
		}
		if unread == nil {
			continue
		}
		// Writing does not replace a damaged loose copy.
		if _, err := store.ReadBlob(repoDir, id); err != nil {
			return nil, fail(err)
		}
		kept = append(kept, Copy{Path: p, ID: id})
	}
	return kept, nil
}

// dropClashes looks for staged entries that are a folder above, or lie inside, one of the
// restored paths, or differ from one only in letter case (unless the restored commit, want,
// holds both). Those whose file no longer exists are removed from ix; the others are
// returned.
func dropClashes(root string, disk folders, ix *index.Index, restored []string, want map[string]string) (blocking, dropped []string, err error) {
	inside := func(p, dir string) bool { return strings.HasPrefix(p, dir+"/") }
	isRestored := map[string]bool{}
	names := index.Spellings{}
	for _, p := range restored {
		isRestored[p] = true
		names.AddExisting(p)
	}
	for _, e := range ix.Entries() {
		if isRestored[e.Path] {
			continue
		}
		_, inWant := want[e.Path]
		_, clash := names.Clash(e.Path)
		if (inWant || clash == "") && !slices.ContainsFunc(restored, func(p string) bool { return inside(p, e.Path) || inside(e.Path, p) }) {
			continue
		}
		stored, found, err := disk.storedPath(root, e.Path)
		if err != nil {
			return nil, nil, fmt.Errorf("check %s: %w", textsafe.Quote(e.Path), err)
		}
		if !found || stored != e.Path { // gone, or what is there has another name
			ix.Remove(e.Path)
			dropped = append(dropped, e.Path)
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
