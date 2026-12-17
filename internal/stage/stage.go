// Package stage implements "joat add": it stores files as blobs and records them
// in the index (see packages store and index).
package stage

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

// Result counts what Add did to the index.
type Result struct {
	New       int // paths that were not staged before
	Modified  int // paths whose content changed since they were staged
	Unchanged int // paths already staged with identical content
	Replaced  int // entries dropped because a path changed between file and folder
}

// candidate is a file found while collecting: where it is, and what it looked like
// at that moment (used to detect it being swapped before we read it).
type candidate struct {
	osPath string
	info   fs.FileInfo
}

// Add stages the given files and folders. project is the repository root (the
// folder that contains .joat); relative paths in args are relative to it.
//
// Every path is checked before anything is stored or staged, so a bad argument
// leaves the index untouched. (If reading a file fails midway, blobs already stored
// stay in the object store as unreferenced objects, which is harmless.) Symlinks,
// Windows junctions, special files and paths outside project are refused. Any folder
// named .joat is skipped when a folder is added recursively.
func Add(project string, args []string) (Result, error) {
	var res Result
	if len(args) == 0 {
		return res, errors.New("nothing to add: give at least one file or folder")
	}
	repoDir, err := repo.Check(project)
	if err != nil {
		return res, err
	}
	// rawRoot is the project path as the user reached it; root is the real folder to read.
	// They differ only when the project folder is itself a symlink (see repo.ResolveRoot).
	rawRoot, err := filepath.Abs(project)
	if err != nil {
		return res, err
	}
	root, err := repo.ResolveRoot(rawRoot)
	if err != nil {
		return res, err
	}

	// Step 1: collect and validate every file before touching the disk.
	seen := make(map[string]candidate) // slash path -> file
	for _, arg := range args {
		if err := collect(rawRoot, root, arg, seen); err != nil {
			return res, err
		}
	}

	// Step 2: store the blobs and update the index in memory, in path order so that
	// results and errors are the same on every run.
	ix, err := index.Read(repoDir)
	if err != nil {
		return res, err
	}
	// Sorted paths staged before this add. Conflicts can only be with these (files found
	// on disk cannot conflict with each other), and sorted order allows a binary search,
	// so a big first "add ." stays fast.
	var prior []string
	for _, e := range ix.Entries() {
		prior = append(prior, e.Path)
	}
	changed := false
	for _, rel := range slices.Sorted(maps.Keys(seen)) {
		content, err := readChecked(seen[rel])
		if err != nil {
			return res, fmt.Errorf("read %q: %w", rel, err)
		}
		id, err := store.WriteBlob(repoDir, content)
		if err != nil {
			return res, fmt.Errorf("store %q: %w", rel, err)
		}
		old, had := ix.Get(rel)
		if had && old.ID == id {
			res.Unchanged++
			continue
		}
		if had {
			res.Modified++
		} else {
			res.New++
			res.Replaced += dropConflicts(ix, prior, rel)
		}
		if err := ix.Set(index.Entry{Path: rel, Mode: index.ModeFile, ID: id}); err != nil {
			return res, fmt.Errorf("stage %q: %w", rel, err)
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

// dropConflicts removes index entries that cannot coexist with a file at rel: a file
// at a parent path ("a" when staging "a/b.txt") or entries below rel ("a/b.txt" when
// staging a file "a"). A path cannot be both a file and a folder in a tree. prior is the
// sorted list of paths staged before this add. It returns how many entries were removed.
func dropConflicts(ix *index.Index, prior []string, rel string) int {
	n := 0
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		if ix.Remove(strings.Join(parts[:i], "/")) {
			n++
		}
	}
	// Everything below rel sorts directly after "rel/" in byte order.
	below := rel + "/"
	start, _ := slices.BinarySearch(prior, below)
	for _, p := range prior[start:] {
		if !strings.HasPrefix(p, below) {
			break
		}
		if ix.Remove(p) {
			n++
		}
	}
	return n
}

// refuseMode returns an error for anything that is not a plain folder or a plain file.
// Symlinks and Windows junctions/reparse points (which Go reports as ModeIrregular, not
// ModeSymlink) are refused so a link can never lead outside the repository.
func refuseMode(name string, mode fs.FileMode) error {
	switch {
	case mode&(fs.ModeSymlink|fs.ModeIrregular) != 0:
		return fmt.Errorf("%q: symbolic links, junctions and other reparse points (including cloud-sync placeholders such as OneDrive files) are not supported", name)
	case mode&fs.ModeType&^fs.ModeDir != 0:
		return fmt.Errorf("%q: not a regular file or folder", name)
	}
	return nil
}

// pin forces the file's identity (device and file number) to be read now. On Windows,
// Go loads it lazily, which would be after a swap; reading it at collect time makes
// readChecked's comparison meaningful.
func pin(fi fs.FileInfo) fs.FileInfo {
	os.SameFile(fi, fi)
	return fi
}

// readChecked reads a collected file. It opens the file once and checks that what was
// opened is the same regular file that was collected, so a file swapped for a link
// between the check and the read is not followed.
func readChecked(c candidate) ([]byte, error) {
	f, err := os.Open(c.osPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || !os.SameFile(fi, c.info) {
		return nil, errors.New("file changed while adding; try again")
	}
	return io.ReadAll(f)
}

// inside returns the path of abs relative to base, and whether abs is base or below it.
func inside(base, abs string) (string, bool) {
	rel, err := filepath.Rel(base, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// underRoot returns abs rewritten to live under root, and reports whether it does. An
// absolute argument can name the project in several spellings: through a symlinked project
// folder (rawRoot), by the real path (root), or through links or short names in the folders
// above it (macOS /var is /private/var; a Windows temp folder is RUNNER~1 for runneradmin).
// The last form is found by resolving root and the folder the argument sits in, best effort:
// if resolving fails the argument is simply not recognised and is refused as outside. The
// result is always rebuilt from root plus a relative path without "..", and collect still
// checks every component below root, so this cannot lead outside the project.
func underRoot(rawRoot, root, abs string) (string, bool) {
	for _, base := range []string{rawRoot, root} {
		if rel, ok := inside(base, abs); ok {
			return filepath.Join(root, rel), true
		}
	}
	realRoot, err1 := filepath.EvalSymlinks(root)
	realDir, err2 := filepath.EvalSymlinks(filepath.Dir(abs))
	if err1 == nil && err2 == nil {
		if rel, ok := inside(realRoot, filepath.Join(realDir, filepath.Base(abs))); ok {
			return filepath.Join(root, rel), true
		}
	}
	return abs, false
}

// canonicalName returns the name under which the filesystem stores the entry that the
// user typed as typed inside dir. Case-insensitive filesystems (Windows, macOS) accept
// "a.txt" for a file stored as "A.txt", and macOS also treats different Unicode
// spellings of one name as equal; staging the typed spelling would give the same file
// two index paths. info is the Lstat result for the typed path. Order: an exact match;
// else the one name that differs only in case; else the one entry that is the same file
// (this also covers Unicode forms and Windows 8.3 short names and trailing dots).
func canonicalName(dir, typed string, info fs.FileInfo) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var folded []string
	for _, e := range entries {
		switch {
		case e.Name() == typed:
			return typed, nil
		case strings.EqualFold(e.Name(), typed):
			folded = append(folded, e.Name())
		}
	}
	if len(folded) == 1 {
		return folded[0], nil
	}
	var same []string
	for _, e := range entries {
		if ei, err := os.Lstat(filepath.Join(dir, e.Name())); err == nil && os.SameFile(ei, info) {
			same = append(same, e.Name())
		}
	}
	if len(same) == 1 {
		return same[0], nil
	}
	return "", fmt.Errorf("cannot tell which name on disk %q refers to (%d candidates)", typed, len(folded)+len(same))
}

// collect resolves one argument and adds the regular files it names to seen. rawRoot is
// the project path as typed or reached by the user, root the real folder to read.
func collect(rawRoot, root, arg string, seen map[string]candidate) error {
	if arg == "" {
		return errors.New("empty path")
	}
	abs := arg
	if filepath.IsAbs(abs) {
		abs, _ = underRoot(rawRoot, root, abs)
	} else {
		abs = filepath.Join(root, arg)
	}
	abs = filepath.Clean(abs)

	relOS, err := filepath.Rel(root, abs)
	if err != nil || relOS == ".." || strings.HasPrefix(relOS, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%q is outside the repository", arg)
	}

	// Every part of the path must be a plain folder (the last may be a plain file). While
	// walking down, each part is replaced by the name the filesystem stores (canonicalName),
	// so the staged path never depends on how the user spelled it.
	if relOS != "." {
		parts := strings.Split(relOS, string(filepath.Separator))
		cur := root
		canon := make([]string, 0, len(parts))
		for i, part := range parts {
			fi, err := os.Lstat(filepath.Join(cur, part))
			if errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("%q: no such file or folder", arg)
			}
			if err != nil {
				return fmt.Errorf("%q: %w", arg, err)
			}
			if err := refuseMode(arg, fi.Mode()); err != nil {
				return err
			}
			if i < len(parts)-1 && !fi.IsDir() {
				return fmt.Errorf("%q: %q is not a folder", arg, filepath.ToSlash(strings.Join(parts[:i+1], "/")))
			}
			name, err := canonicalName(cur, part, fi)
			if err != nil {
				return fmt.Errorf("%q: %w", arg, err)
			}
			canon = append(canon, name)
			cur = filepath.Join(cur, name)
		}
		relOS = filepath.Join(canon...)
		abs = filepath.Join(root, relOS)
		// An explicit argument must itself be a stageable path (e.g. not inside .joat).
		if err := index.ValidatePath(filepath.ToSlash(relOS)); err != nil {
			return fmt.Errorf("%q: %w", arg, err)
		}
	}

	err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		// Anything named .joat (any case, any depth) is repository internals, never content:
		// skip it, whether it is a folder, a file or a link. EqualFold because on Windows and
		// macOS ".JOAT" is the same folder.
		if rel != "." && strings.EqualFold(d.Name(), repo.DirName) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if err := refuseMode(slash, d.Type()); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if err := index.ValidatePath(slash); err != nil {
			return fmt.Errorf("cannot stage %q: %w", slash, err)
		}
		// Lstat(p), not d.Info(): on some Windows volumes (FAT, exFAT, network shares) the
		// entry from a folder listing has no file identity, which would make readChecked
		// reject every file as swapped.
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		// If the identity cannot be loaded now, Windows would retry later against whatever is at
		// the path then, and readChecked would compare that with itself. Refuse instead.
		if !os.SameFile(info, info) {
			return fmt.Errorf("cannot identify %q (it changed or is locked); try again", slash)
		}
		seen[slash] = candidate{osPath: p, info: pin(info)}
		return nil
	})
	if err != nil {
		return fmt.Errorf("add %q: %w", arg, err)
	}
	return nil
}
