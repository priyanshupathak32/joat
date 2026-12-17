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
	Modified  []string // staged, but the working file differs (or is no longer a plain file)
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
	files, others, skipped, err := scan(root)
	if err != nil {
		return res, err
	}
	res.Skipped = skipped

	for _, e := range ix.Entries() {
		res.Staged = append(res.Staged, e.Path)
		osPath, isFile := files[e.Path]
		switch {
		case isFile:
			id, err := hashFile(osPath)
			if errors.Is(err, fs.ErrNotExist) { // removed since the scan
				res.Deleted = append(res.Deleted, e.Path)
				continue
			}
			if err != nil && !errors.Is(err, errNotRegular) {
				return res, fmt.Errorf("read %s: %w", e.Path, err)
			}
			if err != nil || id != e.ID { // swapped for a link or special file since the scan, or changed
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

// scan walks the working folder without following links. It returns the plain files
// (slash path -> OS path), the paths of links and special files, and a count of plain
// files whose names "joat add" would refuse.
func scan(root string) (files map[string]string, others map[string]bool, skipped int, err error) {
	files = make(map[string]string)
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
		switch {
		case d.IsDir():
			return nil
		case !d.Type().IsRegular():
			// Symlinks, Windows junctions (ModeIrregular), pipes, sockets, devices.
			// WalkDir does not descend into them.
			others[slash] = true
			return nil
		}
		if index.ValidatePath(slash) != nil {
			skipped++
			return nil
		}
		files[slash] = p
		return nil
	})
	return files, others, skipped, err
}

var errNotRegular = errors.New("not a regular file")

// hashFile returns the object ID the file's current content would have. It opens the
// file once and checks that what was opened is a plain file.
func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", errNotRegular
	}
	content, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	return store.HashBlob(content), nil
}
