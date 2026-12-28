// Package remove implements "joat rm" (ADR 0027): it stages the deletion of files and, unless
// asked not to, deletes them from the working folder. It refuses rather than lose content that
// exists nowhere else.
package remove

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/status"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/textsafe"
)

// ErrNotStaged is returned when an argument names nothing in the index.
var ErrNotStaged = errors.New("not staged")

// ErrIsFolder is returned when an argument names a folder and Recursive is not set.
var ErrIsFolder = errors.New("is a folder (use -r)")

// ErrWouldLose is returned when removing would destroy content that is not committed.
var ErrWouldLose = errors.New("uncommitted content would be lost")

// ErrConflicted is returned for a file a merge left in conflict that is still on disk.
var ErrConflicted = errors.New("in a merge conflict")

// maxNamed caps how many paths an error names.
const maxNamed = 5

// Options changes what Remove does.
type Options struct {
	Cached    bool // drop the index entries only; leave the working files alone
	Recursive bool // allow arguments that name folders
}

// Result counts what Remove did.
type Result struct {
	Unstaged int // index entries dropped
	Deleted  int // working files deleted
}

// Remove drops the named files from the index of the repository at project (the folder that
// contains .joat) and deletes them from the working folder. Arguments are relative to project
// or absolute, and are looked up in the index, so a file already gone from disk can be named.
//
// Everything is checked before anything changes. Files are deleted before the index is
// written: if that is interrupted, running the same command again finishes it.
func Remove(project string, args []string, opt Options) (Result, error) {
	return remove(project, args, opt, checkout.RemoveFile)
}

// remove is Remove with the function that deletes one file passed in, so that a test can make
// a deletion fail part way.
func remove(project string, args []string, opt Options, removeFile func(root, p string) error) (Result, error) {
	var res Result
	if len(args) == 0 {
		return res, errors.New("nothing to remove: give at least one file or folder")
	}
	repoDir, err := repo.Check(project)
	if err != nil {
		return res, err
	}
	rawRoot, err := filepath.Abs(project)
	if err != nil {
		return res, err
	}
	root, err := repo.ResolveRoot(rawRoot)
	if err != nil {
		return res, err
	}
	ix, err := index.Read(repoDir)
	if err != nil {
		return res, err
	}
	entries := ix.Entries()
	selected := map[string]bool{} // a set: overlapping arguments count once
	for _, arg := range args {
		if err := selectPaths(rawRoot, root, arg, ix, entries, opt.Recursive, selected); err != nil {
			return res, err
		}
	}

	st, err := status.Compute(project)
	if err != nil {
		return res, err
	}
	merging, err := commit.PendingMerge(repoDir)
	if err != nil {
		return res, err
	}
	// staged: the index holds something the last commit does not.
	staged, modified, gone := set(st.Added, st.Changed), set(st.Modified), set(st.Deleted)
	var paths, losing, conflicted []string
	for _, e := range entries {
		p := e.Path
		if !selected[p] {
			continue
		}
		paths = append(paths, p)
		if gone[p] {
			continue // already deleted by the person: nothing on disk is at risk
		}
		inConflict := false
		if merging != nil {
			_, inConflict = merging.Conflicts[p]
		}
		unsafe := staged[p] || modified[p]
		if opt.Cached {
			unsafe = staged[p] && modified[p]
		}
		switch {
		case inConflict && (opt.Cached || unsafe):
			// Dropping only the entry would count as "resolved by deleting" while the file,
			// markers and all, stays behind.
			conflicted = append(conflicted, p)
		case unsafe:
			losing = append(losing, p)
		case !opt.Cached:
			// The file equals the committed version, but that helps only if the stored copy
			// can be read back: otherwise this file is the last one.
			if _, err := store.ReadBlob(repoDir, e.ID); err != nil {
				return res, fmt.Errorf("%w (%s): the stored copy cannot be read (see joat fsck): %w", ErrWouldLose, textsafe.Quote(p), err)
			}
		}
	}
	if len(conflicted) > 0 {
		return res, fmt.Errorf("%w (%s): to resolve it by deleting, delete the file yourself and run joat rm again; to keep it, edit it and joat add", ErrConflicted, named(conflicted))
	}
	if len(losing) > 0 {
		advice := "commit first, use --cached to keep the files, or delete them yourself and run this again"
		if opt.Cached {
			advice = "the staged version differs from both the file and the last commit; joat add or commit first"
		}
		return res, fmt.Errorf("%w (%s): %s", ErrWouldLose, named(losing), advice)
	}

	for _, p := range paths {
		if !opt.Cached && !gone[p] {
			if err := removeFile(root, p); err != nil {
				return res, fmt.Errorf("%w (%d deleted so far, the index is unchanged; run the command again)", err, res.Deleted)
			}
			res.Deleted++
		}
		ix.Remove(p)
	}
	if err := ix.Write(repoDir); err != nil {
		return res, fmt.Errorf("%w (%d files deleted, the index is unchanged; run the command again)", err, res.Deleted)
	}
	res.Unstaged = len(paths)
	return res, nil
}

// selectPaths adds to selected the staged paths that arg names: one file, or everything below
// a folder.
func selectPaths(rawRoot, root, arg string, ix *index.Index, entries []index.Entry, recursive bool, selected map[string]bool) error {
	q := textsafe.Quote(arg)
	if arg == "" {
		return errors.New("empty path")
	}
	rel, ok := relative(rawRoot, root, arg)
	if !ok {
		return fmt.Errorf("%s is outside the repository", q)
	}
	if _, ok := ix.Get(rel); ok { // the common case, without a scan: rm src/*.go names many files
		selected[rel] = true
		return nil // a path cannot be both a file and a folder
	}
	var below []string
	spelled := "" // a staged path or folder that differs from rel only in case
	for _, e := range entries {
		if rel == "." || strings.HasPrefix(e.Path, rel+"/") {
			below = append(below, e.Path)
			continue
		}
		// Compare as many leading parts of the staged path as rel has.
		parts := strings.Split(e.Path, "/")
		if n := strings.Count(rel, "/") + 1; n <= len(parts) {
			if head := strings.Join(parts[:n], "/"); strings.EqualFold(head, rel) {
				spelled = head
			}
		}
	}
	switch {
	case len(below) == 0 && spelled != "":
		return fmt.Errorf("%s: %w (it is staged as %s)", q, ErrNotStaged, textsafe.Quote(spelled))
	case len(below) == 0:
		return fmt.Errorf("%s: %w", q, ErrNotStaged)
	case !recursive:
		return fmt.Errorf("%s %w", q, ErrIsFolder)
	}
	for _, p := range below {
		selected[p] = true
	}
	return nil
}

// relative returns arg as a cleaned slash path relative to the project, and whether it is
// inside it. It works on the text alone: no link is followed and nothing need exist.
func relative(rawRoot, root, arg string) (string, bool) {
	bases := []string{""}
	if filepath.IsAbs(arg) {
		bases = []string{rawRoot, root} // they differ when the project folder is a symlink
	}
	for _, base := range bases {
		rel := filepath.Clean(arg)
		if base != "" {
			var err error
			if rel, err = filepath.Rel(base, arg); err != nil {
				continue
			}
		}
		if rel = filepath.ToSlash(rel); rel != ".." && !strings.HasPrefix(rel, "../") {
			return rel, true
		}
	}
	return "", false
}

func set(groups ...[]string) map[string]bool {
	out := map[string]bool{}
	for _, p := range slices.Concat(groups...) {
		out[p] = true
	}
	return out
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
