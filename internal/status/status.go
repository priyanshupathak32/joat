// Package status compares the working folder with the index ("joat status").
//
// There are no commits yet (story M001-D), so "staged" simply means "in the index".
// Files are compared by content hash, never by timestamp (a timestamp can lie in both
// directions; a hash cannot).
package status

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
)

// Result lists paths (forward slashes, sorted in byte order) by state. A path can be in
// Staged and in Modified or Deleted at the same time: it was staged, then changed.
type Result struct {
	Staged    []string // every path in the index
	Modified  []string // staged, but the working file differs, or a link or special file is there now
	Deleted   []string // staged, but no longer in the working folder
	Untracked []string // plain files in the working folder that are not staged
	Skipped   int      // items that "joat add" would refuse: links, special files, unstageable names
}

// Compute reads the index and scans the working folder under project (the folder that
// contains .joat). It changes nothing on disk.
func Compute(project string) (Result, error) {
	var res Result
	repoDir, err := repo.Check(project)
	if err != nil {
		return res, err
	}
	root, err := filepath.Abs(project)
	if err != nil {
		return res, err
	}
	ix, err := index.Read(repoDir)
	if err != nil {
		return res, err
	}
	if root, err = resolveRoot(root); err != nil {
		return res, err
	}
	files, others, skipped, err := scan(root)
	if err != nil {
		return res, fmt.Errorf("scan working folder: %w", err)
	}
	res.Skipped = skipped

	for _, e := range ix.Entries() {
		res.Staged = append(res.Staged, e.Path)
		c, isFile := files[e.Path]
		switch {
		case isFile:
			id, err := hashFile(c)
			if errors.Is(err, fs.ErrNotExist) { // removed since the scan
				res.Deleted = append(res.Deleted, e.Path)
				continue
			}
			if err != nil && !errors.Is(err, errSwapped) {
				return res, fmt.Errorf("read %q: %w", e.Path, err)
			}
			if err != nil || id != e.ID { // swapped for another file or link since the scan, or changed
				res.Modified = append(res.Modified, e.Path)
			}
		case others[e.Path]:
			// Now a link or special file: it cannot hold the staged content.
			res.Modified = append(res.Modified, e.Path)
		default:
			res.Deleted = append(res.Deleted, e.Path)
		}
	}

	tracked := make(map[string]bool, len(ix.Entries()))
	for _, p := range res.Staged {
		tracked[p] = true
	}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if !tracked[p] {
			res.Untracked = append(res.Untracked, p)
		}
	}
	// A link or special file that is not staged is not "untracked" (it cannot be added).
	for p := range others {
		if !tracked[p] {
			res.Skipped++
		}
	}
	return res, nil
}

// resolveRoot makes sure the scan starts in a real folder. WalkDir does not enter a
// link, so a project folder that is itself a symlink (the user cd'd into one) would scan
// as empty and every staged file would look deleted. A symlink is resolved once, since
// the user chose that folder; below it nothing is ever followed. A Windows junction (Go
// reports it as ModeIrregular, and EvalSymlinks does not resolve it) is refused with a
// clear message instead of giving a wrong answer. Links in the folders above the project
// are left to the operating system, as they always were.
func resolveRoot(root string) (string, error) {
	fi, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil {
			return "", fmt.Errorf("resolve project folder %q: %w", root, err)
		}
		return resolved, nil
	case isLinkOrSpecial(fi.Mode()):
		return "", fmt.Errorf("project folder %q is a junction or other reparse point (for example a OneDrive or mounted folder), which joat does not support yet; if it is a junction, run joat from its real path", root)
	}
	return root, nil
}

// scan walks the working folder without following links. It returns the plain files
// (slash path -> file and its identity), the paths of links and special files, and a
// count of plain files whose names "joat add" would refuse.
func scan(root string) (files map[string]candidate, others map[string]bool, skipped int, err error) {
	files = make(map[string]candidate)
	others = make(map[string]bool)
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		// Same rule as add: anything named .joat (any case, any depth) is internals.
		if strings.EqualFold(d.Name(), repo.DirName) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		slash := filepath.ToSlash(rel)
		// The link check comes before the folder check, as in add: on Windows an entry can be
		// a folder and a reparse point at once (ModeDir|ModeIrregular), and it must not be entered.
		if isLinkOrSpecial(d.Type()) {
			others[slash] = true
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if index.ValidatePath(slash) != nil {
			skipped++
			return nil
		}
		// Lstat(p), not d.Info(): on some Windows volumes (FAT, exFAT, network shares) the
		// entry from a folder listing has no file identity, which would make every file
		// look swapped. A file that vanished since it was listed is simply not there.
		info, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() { // replaced by something else since it was listed
			others[slash] = true
			return nil
		}
		// If the identity cannot be loaded now (the file vanished or is locked), Windows would
		// retry later against whatever is at the path then, and the swap check would compare
		// that with itself. Treat such a file as absent.
		if !os.SameFile(info, info) {
			return nil
		}
		files[slash] = candidate{osPath: p, info: pin(info)}
		return nil
	})
	return files, others, skipped, err
}

// candidate is a plain file found by the scan, and what it looked like at that moment.
type candidate struct {
	osPath string
	info   fs.FileInfo
}

// isLinkOrSpecial reports whether mode is a symlink, a Windows junction or other reparse
// point (Go reports these as ModeIrregular), or a special file (pipe, socket, device).
// It is the same rule as stage.refuseMode.
func isLinkOrSpecial(mode fs.FileMode) bool {
	return mode&(fs.ModeSymlink|fs.ModeIrregular) != 0 || mode&fs.ModeType&^fs.ModeDir != 0
}

// pin forces the file's identity (device and file number) to be read now. On Windows, Go
// loads it lazily, which would be after a swap.
func pin(fi fs.FileInfo) fs.FileInfo {
	os.SameFile(fi, fi)
	return fi
}

// errSwapped means the file opened is not the plain file the scan saw.
var errSwapped = errors.New("file changed during the scan")

// hashFile returns the object ID the file's current content would have. It opens the
// file once and checks that what was opened is the same plain file the scan saw (same
// device and file number), so a file or folder swapped for a link after the scan is not
// read through (ADR 0008 rule 3). Opening a pipe swapped in at that moment can still
// block; that is a known gap shared with add.
func hashFile(c candidate) (string, error) {
	f, err := os.Open(c.osPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || !os.SameFile(fi, c.info) {
		return "", errSwapped
	}
	content, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	return store.HashBlob(content), nil
}
