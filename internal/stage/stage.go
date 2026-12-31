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
	"github.com/priyanshupathak32/joat/internal/textsafe"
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
// A new path that differs only in letter case from another one is refused (ErrCaseClash).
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
	cache := make(dirCache)
	for _, arg := range args {
		if err := collect(rawRoot, root, arg, seen, cache); err != nil {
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
	if err := checkCase(prior, seen); err != nil {
		return res, err
	}
	if err := checkReserved(ix, slices.Sorted(maps.Keys(seen))); err != nil {
		return res, err
	}
	for _, rel := range slices.Sorted(maps.Keys(seen)) { // before anything is read or stored
		if err := checkSize(seen[rel].info.Size()); err != nil {
			return res, fmt.Errorf("%s: %w", q(rel), err)
		}
	}
	changed := false
	for _, rel := range slices.Sorted(maps.Keys(seen)) {
		content, err := readChecked(seen[rel])
		if err != nil {
			return res, fmt.Errorf("read %s: %w", q(rel), err)
		}
		id, err := store.WriteBlob(repoDir, content)
		if err != nil {
			return res, fmt.Errorf("store %s: %w", q(rel), err)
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
			return res, fmt.Errorf("stage %s: %w", q(rel), err)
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

// ErrCaseClash is returned when two paths differ only in letter case (ADR 0030).
var ErrCaseClash = errors.New("names differ only in letter case, which Windows and macOS cannot store side by side")

// checkCase refuses a new path if it, or a folder above it, differs only in case from a staged
// one or from another new one. A path that is already staged is never refused.
func checkCase(prior []string, seen map[string]candidate) error {
	names := index.Spellings{}
	for _, p := range prior {
		names.AddExisting(p)
	}
	for _, rel := range slices.Sorted(maps.Keys(seen)) {
		if part, clash := names.Add(rel); clash != "" {
			return fmt.Errorf("%w: %s and %s; rename one, or if %s was renamed, run joat rm on the old name first",
				ErrCaseClash, q(part), q(clash), q(clash))
		}
	}
	return nil
}

// ErrReserved is returned for a new path with a part that Windows takes for a device (ADR 0031).
var ErrReserved = errors.New("name is reserved for a device on Windows")

// ErrForbidden is returned for a new path with a character that Windows does not allow (ADR 0034).
var ErrForbidden = errors.New("name has a character that Windows does not allow")

// checkReserved refuses a new path that Windows could not store. Like checkCase it lets a
// path pass that is already staged.
func checkReserved(ix *index.Index, paths []string) error {
	for _, rel := range paths {
		if _, had := ix.Get(rel); had {
			continue
		}
		if part := index.ReservedOnWindows(rel); part != "" {
			return fmt.Errorf("%w: %s in %s; rename it", ErrReserved, q(part), q(rel))
		}
		if part := index.ForbiddenOnWindows(rel); part != "" {
			return fmt.Errorf("%w: %s in %s; rename it", ErrForbidden, q(part), q(rel))
		}
	}
	return nil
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
		return fmt.Errorf("%s: symbolic links, junctions and other reparse points (including cloud-sync placeholders such as OneDrive files) are not supported", q(name))
	case mode&fs.ModeType&^fs.ModeDir != 0:
		return fmt.Errorf("%s: not a regular file or folder", q(name))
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

func checkSize(size int64) error {
	if size > store.MaxBlobSize {
		return fmt.Errorf("%w: a file of %d bytes, the limit is %d", store.ErrTooLarge, size, store.MaxBlobSize)
	}
	return nil
}

// readChecked reads a collected file. It opens the file once and checks that what was
// opened is the same regular file that was collected, so a file swapped for a link
// between the check and the read is not followed. It reads at most one byte more than a blob
// may have.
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
	if err := checkSize(fi.Size()); err != nil { // it grew since it was collected
		return nil, err
	}
	content, err := io.ReadAll(io.LimitReader(f, store.MaxBlobSize+1))
	if err != nil {
		return nil, err
	}
	return content, checkSize(int64(len(content))) // or while it was read
}

// inside returns the path of abs relative to base, and whether abs is base or below it.
func inside(base, abs string) (string, bool) {
	rel, err := filepath.Rel(base, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// underRoot returns abs (which must already be cleaned) rewritten to live under root, and
// reports whether it does. An absolute argument can name the project in several spellings:
// through a symlinked project folder (rawRoot), by the real path (root), or through links,
// junctions, short names or other letter case in the folders above it (macOS /var is
// /private/var; a Windows temp folder is RUNNER~1 for runneradmin). The last form is
// recognised by identity: look at the argument's own path, as typed and without resolving
// any link, from the top down, and take the SHALLOWEST folder that is the same folder as
// root; the rest of the path is kept as typed. Shallowest matters: a link inside the project
// that points back at the project (self -> .) lies below that first match, so it stays in the
// remainder, where collect refuses it, instead of being silently resolved. The argument itself
// is checked without following a link. Limit: if the typed path goes first through a link
// OUTSIDE the project that points into it, a link inside the project that comes after can be
// resolved by the Stat of that earlier part, so "refused in every spelling" holds for spellings of
// the project path itself, not for such mixed paths; nothing outside root is read. The result is always root plus a relative path without
// "..", and collect checks every component below root with Lstat. Limit: on a volume whose
// server reports no usable file identity (some network shares), os.SameFile can be wrong and
// an outside argument could map onto root; nothing outside root is ever read.
func underRoot(rawRoot, root, abs string) (string, bool) {
	for _, base := range []string{rawRoot, root} {
		if rel, ok := inside(base, abs); ok {
			return filepath.Join(root, rel), true
		}
	}
	// Different volume or drive name: treated as outside, without asking the filesystem (it
	// could be a network share). Windows can name one folder through two drive spellings (subst
	// or mapped drives, \\?\C:\, \\localhost\c$\); those are refused as outside, which is safe.
	if !strings.EqualFold(filepath.VolumeName(abs), filepath.VolumeName(root)) {
		return abs, false
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		return abs, false
	}
	// Prefixes of abs from the top down: "/", "/a", "/a/b", ..., abs.
	var prefixes []string
	for dir := abs; ; {
		prefixes = append(prefixes, dir)
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	for i := len(prefixes) - 1; i >= 0; i-- {
		dir := prefixes[i]
		var fi fs.FileInfo
		if dir == abs {
			fi, err = os.Lstat(dir) // the argument itself: never follow a link here
		} else {
			fi, err = os.Stat(dir) // folders above it may be links; that is the point
		}
		if err != nil || !os.SameFile(fi, rootInfo) {
			continue
		}
		if rel, err := filepath.Rel(dir, abs); err == nil {
			return filepath.Join(root, rel), true
		}
		break
	}
	return abs, false
}

// listing is the names in one folder, read once.
type listing struct {
	names []string
	set   map[string]bool
	err   error
}

// dirCache holds each folder's listing for the duration of one Add, so adding many files
// from one folder (joat add src/*.go) lists that folder once, not once per file.
type dirCache map[string]*listing

func (c dirCache) list(dir string) *listing {
	if l, ok := c[dir]; ok {
		return l
	}
	l := &listing{set: make(map[string]bool)}
	f, err := os.Open(dir)
	if err == nil {
		l.names, err = f.Readdirnames(-1) // unsorted: cheaper than ReadDir
		f.Close()
	}
	l.err = err
	for _, n := range l.names {
		l.set[n] = true
	}
	c[dir] = l
	return l
}

// sameEntry reports whether the entry called name in dir is the file described by info.
func sameEntry(dir, name string, info fs.FileInfo) bool {
	ei, err := os.Lstat(filepath.Join(dir, name))
	return err == nil && os.SameFile(ei, info)
}

// canonicalName returns the name under which the filesystem stores the entry that the
// user typed as typed inside dir. Case-insensitive filesystems (Windows, macOS) accept
// "a.txt" for a file stored as "A.txt", and macOS also treats different Unicode
// spellings of one name as equal; staging the typed spelling would give the same file
// two index paths. info is the Lstat result for the typed path. Order: an exact match;
// else the one name that differs only in case, if it really is the same file; else the one
// entry that is the same file (this also covers Unicode forms and Windows 8.3 short names
// and trailing dots). If the folder cannot be listed (it may be traversable but not
// readable), the typed spelling is kept, as before this check existed.
func canonicalName(cache dirCache, dir, typed string, info fs.FileInfo) (string, error) {
	l := cache.list(dir)
	if l.err != nil || l.set[typed] {
		return typed, nil
	}
	var folded []string
	for _, n := range l.names {
		if strings.EqualFold(n, typed) {
			folded = append(folded, n)
		}
	}
	// The case-folded name is only a guess: the filesystem's own idea of "equal" can differ
	// from Go's, so it counts only if it is the very file that was found.
	if len(folded) == 1 && sameEntry(dir, folded[0], info) {
		return folded[0], nil
	}
	var same []string
	for _, n := range l.names {
		if sameEntry(dir, n, info) {
			same = append(same, n)
		}
	}
	if len(same) == 1 {
		return same[0], nil
	}
	return "", fmt.Errorf("cannot tell which name on disk %s refers to (%d candidates)", q(typed), len(same))
}

// q quotes a file name for an error message (see package textsafe).
func q(name string) string { return textsafe.Quote(name) }

// collect resolves one argument and adds the regular files it names to seen. rawRoot is
// the project path as typed or reached by the user, root the real folder to read.
func collect(rawRoot, root, arg string, seen map[string]candidate, cache dirCache) error {
	if arg == "" {
		return errors.New("empty path")
	}
	abs := arg
	if filepath.IsAbs(abs) {
		abs, _ = underRoot(rawRoot, root, filepath.Clean(abs))
	} else {
		abs = filepath.Join(root, arg)
	}
	abs = filepath.Clean(abs)

	relOS, err := filepath.Rel(root, abs)
	if err != nil || relOS == ".." || strings.HasPrefix(relOS, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s is outside the repository", q(arg))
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
				return fmt.Errorf("%s: no such file or folder", q(arg))
			}
			if err != nil {
				return fmt.Errorf("%s: %w", q(arg), err)
			}
			if err := refuseMode(arg, fi.Mode()); err != nil {
				return err
			}
			if i < len(parts)-1 && !fi.IsDir() {
				return fmt.Errorf("%s: %s is not a folder", q(arg), q(filepath.ToSlash(strings.Join(parts[:i+1], "/"))))
			}
			name, err := canonicalName(cache, cur, part, fi)
			if err != nil {
				return fmt.Errorf("%s: %w", q(arg), err)
			}
			canon = append(canon, name)
			cur = filepath.Join(cur, name)
		}
		relOS = filepath.Join(canon...)
		abs = filepath.Join(root, relOS)
		// An explicit argument must itself be a stageable path (e.g. not inside .joat).
		if err := index.ValidatePath(filepath.ToSlash(relOS)); err != nil {
			return fmt.Errorf("%s: %w", q(arg), err)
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
			return fmt.Errorf("cannot stage %s: %w", q(slash), err)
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
			return fmt.Errorf("cannot identify %s (it changed or is locked); try again", q(slash))
		}
		seen[slash] = candidate{osPath: p, info: pin(info)}
		return nil
	})
	if err != nil {
		return fmt.Errorf("add %s: %w", q(arg), err)
	}
	return nil
}
