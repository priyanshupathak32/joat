// Package stage implements "joat add": it stores files as blobs and records them
// in the index (see packages store and index).
package stage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
)

// Result counts what Add did to the index.
type Result struct {
	New       int // paths that were not staged before
	Modified  int // paths whose content changed since they were staged
	Unchanged int // paths already staged with identical content
}

// Add stages the given files and folders. project is the repository root (the
// folder that contains .joat); relative paths in args are relative to it.
//
// It is all-or-nothing: every path is checked before anything is stored, so a bad
// argument changes nothing. Symlinks, special files and paths outside project are
// refused. The .joat folder is skipped when a folder is added recursively.
func Add(project string, args []string) (Result, error) {
	var res Result
	if len(args) == 0 {
		return res, errors.New("nothing to add: give at least one file or folder")
	}
	repoDir, err := repo.Check(project)
	if err != nil {
		return res, err
	}
	root, err := filepath.Abs(project)
	if err != nil {
		return res, err
	}

	// Step 1: collect and validate every file before touching the disk.
	seen := make(map[string]string) // slash path -> OS path
	for _, arg := range args {
		if err := collect(root, arg, seen); err != nil {
			return res, err
		}
	}

	// Step 2: store the blobs and update the index in memory.
	ix, err := index.Read(repoDir)
	if err != nil {
		return res, err
	}
	changed := false
	for rel, osPath := range seen {
		content, err := os.ReadFile(osPath)
		if err != nil {
			return res, fmt.Errorf("read %s: %w", rel, err)
		}
		id, err := store.WriteBlob(repoDir, content)
		if err != nil {
			return res, fmt.Errorf("store %s: %w", rel, err)
		}
		old, had := ix.Get(rel)
		switch {
		case had && old.ID == id:
			res.Unchanged++
			continue
		case had:
			res.Modified++
		default:
			res.New++
		}
		if err := ix.Set(index.Entry{Path: rel, Mode: index.ModeFile, ID: id}); err != nil {
			return res, fmt.Errorf("stage %s: %w", rel, err)
		}
		changed = true
	}

	// Step 3: write the index once, and only if something changed.
	if changed {
		if err := ix.Write(repoDir); err != nil {
			return res, err
		}
	}
	return res, nil
}

// collect resolves one argument and adds the regular files it names to seen.
func collect(root, arg string, seen map[string]string) error {
	if arg == "" {
		return errors.New("empty path")
	}
	abs := arg
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, arg)
	}
	abs = filepath.Clean(abs)

	relOS, err := filepath.Rel(root, abs)
	if err != nil || relOS == ".." || strings.HasPrefix(relOS, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s is outside the repository", arg)
	}

	// No part of the path may be a symlink, so a link cannot lead outside the repository.
	if relOS != "." {
		cur := root
		for _, part := range strings.Split(relOS, string(filepath.Separator)) {
			cur = filepath.Join(cur, part)
			fi, err := os.Lstat(cur)
			if errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("%s: no such file or folder", arg)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", arg, err)
			}
			if fi.Mode()&fs.ModeSymlink != 0 {
				return fmt.Errorf("%s: symbolic links are not supported", arg)
			}
		}
		// An explicit argument must itself be a stageable path (e.g. not inside .joat).
		if err := index.ValidatePath(filepath.ToSlash(relOS)); err != nil {
			return fmt.Errorf("%s: %w", arg, err)
		}
	}

	return filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		if d.IsDir() {
			// EqualFold: on Windows and macOS ".JOAT" is the same folder.
			if rel != "." && !strings.Contains(slash, "/") && strings.EqualFold(slash, repo.DirName) {
				return filepath.SkipDir
			}
			return nil
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s: symbolic links are not supported", slash)
		case !d.Type().IsRegular():
			return fmt.Errorf("%s: not a regular file", slash)
		}
		if err := index.ValidatePath(slash); err != nil {
			return fmt.Errorf("cannot stage %s: %w", slash, err)
		}
		seen[slash] = p
		return nil
	})
}
