// Package status compares the working folder with the index ("joat status").
//
// It answers two questions (ADR 0011, amended for M001-D3): what will go into the next
// commit (the index compared with the last commit's tree) and what has changed since
// staging (the working folder compared with the index).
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

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/textsafe"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// Result lists paths (forward slashes, sorted in byte order) by state. A path can be in
// Added or Changed and also in Modified or Deleted: it was staged, then changed again.
type Result struct {
	Branch     string   // the current branch
	HasCommits bool     // false on a branch with no commits yet
	Added      []string // in the index, not in the last commit
	Changed    []string // in both, with different content
	Removed    []string // in the last commit, no longer in the index
	Modified   []string // staged, but the working file differs, or a link or special file is there now
	Deleted    []string // staged, but no longer in the working folder
	Untracked  []string // plain files in the working folder that are not staged
	Skipped    int      // items that "joat add" would refuse: links, special files, unstageable names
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
	tip, err := commit.ReadTip(repoDir)
	if err != nil {
		return res, err
	}
	res.Branch, res.HasCommits = tip.Branch, tip.Commit != ""
	var committed map[string]string // path -> blob ID in the last commit; empty with no commits
	if res.HasCommits {
		if committed, err = tree.Flatten(repoDir, tip.Tree); err != nil {
			return res, fmt.Errorf("branch %s: last commit: %w", tip.Branch, err)
		}
	}
	ix, err := index.Read(repoDir)
	if err != nil {
		return res, err
	}
	if root, err = repo.ResolveRoot(root); err != nil {
		return res, err
	}
	files, others, skipped, err := scan(root)
	if err != nil {
		return res, fmt.Errorf("scan working folder: %w", err)
	}
	res.Skipped = skipped

	staged := make(map[string]bool, len(ix.Entries()))
	for _, e := range ix.Entries() {
		staged[e.Path] = true
		switch old, ok := committed[e.Path]; {
		case !ok:
			res.Added = append(res.Added, e.Path)
		case old != e.ID:
			res.Changed = append(res.Changed, e.Path)
		}
		c, isFile := files[e.Path]
		switch {
		case isFile:
			id, err := hashFile(c)
			if errors.Is(err, fs.ErrNotExist) { // removed since the scan
				res.Deleted = append(res.Deleted, e.Path)
				continue
			}
			if err != nil && !errors.Is(err, errSwapped) {
				return res, fmt.Errorf("read %s: %w", textsafe.Quote(e.Path), err)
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

	for _, p := range slices.Sorted(maps.Keys(committed)) {
		if !staged[p] {
			res.Removed = append(res.Removed, p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if !staged[p] {
			res.Untracked = append(res.Untracked, p)
		}
	}
	// A link or special file that is not staged is not "untracked" (it cannot be added).
	for p := range others {
		if !staged[p] {
			res.Skipped++
		}
	}
	return res, nil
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
