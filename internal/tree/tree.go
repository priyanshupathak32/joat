// Package tree implements JoAT's tree objects: the listing of one folder, where every
// entry is a file (pointing at a blob) or a subfolder (pointing at another tree).
//
// The format is specified in docs/decisions/0013-tree-object-format.md. The body of a
// tree object is one line per entry, sorted by name (raw bytes), no duplicates:
//
//	<mode> <id> <name>\n
//
// stored through package store as an object of kind "tree".
package tree

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/store"
)

const (
	// ModeFile is a file entry; it is the only file mode the index records (ADR 0006).
	ModeFile = index.ModeFile
	// ModeDir is a subfolder entry. Always six digits so the field width is fixed.
	ModeDir = "040000"
)

// ErrCorrupt is returned when a tree object's body does not follow the format.
var ErrCorrupt = errors.New("tree is corrupt")

// Entry is one line of a tree.
type Entry struct {
	Mode string // ModeFile or ModeDir
	ID   string // blob ID for a file, tree ID for a folder
	Name string // a single path component, never containing "/"
}

func validateEntry(e Entry) error {
	if e.Mode != ModeFile && e.Mode != ModeDir {
		return fmt.Errorf("unsupported mode %q for %q", e.Mode, e.Name)
	}
	if !store.ValidID(e.ID) {
		return fmt.Errorf("invalid object id %q for %q", e.ID, e.Name)
	}
	if len(e.Name) > maxNameLen {
		return fmt.Errorf("a name is longer than %d bytes", maxNameLen)
	}
	if err := index.ValidateComponent(e.Name); err != nil {
		return err
	}
	return nil
}

// maxNameLen caps one entry name in bytes. It is deliberately above every file system's
// real limit (ext4 255 bytes, NTFS 255 UTF-16 units, which is up to 765 bytes of UTF-8),
// so no name a file system allows is refused; it only stops absurd names. Build checks it
// for every path before writing anything.
const maxNameLen = 1024

// Encode returns the body of a tree object for entries. It validates every entry, sorts
// a copy by name, and rejects duplicate names, so the same set of entries always gives
// the same bytes (and therefore the same ID) whatever order it was given in.
func Encode(entries []Entry) ([]byte, error) {
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	var sb strings.Builder
	for i, e := range sorted {
		if err := validateEntry(e); err != nil {
			return nil, err
		}
		if i > 0 && sorted[i-1].Name == e.Name {
			return nil, fmt.Errorf("duplicate name %q", e.Name)
		}
		sb.WriteString(e.Mode + " " + e.ID + " " + e.Name + "\n")
	}
	return []byte(sb.String()), nil
}

// Decode parses the body of a tree object. It is strict: an entry that is not valid, a
// body that does not end in a newline, or names that are not strictly increasing (which
// covers both unsorted and duplicate names) return an error wrapping ErrCorrupt.
func Decode(body []byte) ([]Entry, error) {
	if len(body) == 0 {
		return nil, nil // the empty tree
	}
	text, ok := strings.CutSuffix(string(body), "\n")
	if !ok {
		return nil, fmt.Errorf("%w: body does not end with a newline (truncated?)", ErrCorrupt)
	}
	var entries []Entry
	i := -1
	// SplitSeq yields one line at a time. The body is not trusted: Split would first make a
	// list of all lines, 16 bytes for each, also for a body of nothing but newlines.
	for line := range strings.SplitSeq(text, "\n") {
		i++
		mode, rest, ok1 := strings.Cut(line, " ")
		id, name, ok2 := strings.Cut(rest, " ") // the name may contain spaces
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("%w: line %d: want \"<mode> <id> <name>\"", ErrCorrupt, i+1)
		}
		e := Entry{Mode: mode, ID: id, Name: name}
		if err := validateEntry(e); err != nil {
			return nil, fmt.Errorf("%w: line %d: %v", ErrCorrupt, i+1, err)
		}
		if i > 0 && e.Name <= entries[i-1].Name {
			return nil, fmt.Errorf("%w: line %d: name %q is duplicated or out of order", ErrCorrupt, i+1, e.Name)
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// Write stores a tree object for entries in the repository at repo (the .joat directory)
// and returns its ID. Every child object must already be stored: a tree is never created
// pointing at nothing. Writing a tree that is already stored does nothing.
func Write(repo string, entries []Entry) (string, error) {
	body, err := Encode(entries)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		ok, err := store.Exists(repo, e.ID)
		if err != nil {
			return "", fmt.Errorf("%q: %w", e.Name, err)
		}
		if !ok {
			return "", fmt.Errorf("%q points to object %s, which is not in the store", e.Name, e.ID)
		}
	}
	return store.WriteObject(repo, store.KindTree, body)
}

// Read returns the entries of the tree with the given ID. It does not follow the
// children. A body that does not follow the format wraps ErrCorrupt; asking for an ID
// that is not a tree wraps store.ErrWrongType.
func Read(repo, id string) ([]Entry, error) {
	body, err := store.ReadObject(repo, store.KindTree, id)
	if err != nil {
		return nil, err
	}
	entries, err := Decode(body)
	if err != nil {
		return nil, fmt.Errorf("tree %s: %w", id, err)
	}
	return entries, nil
}

// node is a folder being assembled from index paths.
type node struct {
	files map[string]string // name -> blob ID
	dirs  map[string]*node  // name -> subfolder
}

func newNode() *node { return &node{files: map[string]string{}, dirs: map[string]*node{}} }

// Build writes one tree per folder in ix, deepest folders first, and returns the ID of
// the root tree. The index must not name a path as both a file and a folder, and every
// blob it names must be in the store; both are checked before any tree is written, so a
// refused index writes nothing. If a write fails part-way (disk full, crash), the trees
// already written stay in the store; they are unreferenced and harmless, and a retry
// reuses them.
func Build(repo string, ix *index.Index) (string, error) {
	root := newNode()
	for _, e := range ix.Entries() {
		parts := strings.Split(e.Path, "/")
		for _, part := range parts {
			if len(part) > maxNameLen {
				return "", fmt.Errorf("%q: a name is longer than %d bytes", e.Path, maxNameLen)
			}
		}
		n := root
		for _, dir := range parts[:len(parts)-1] {
			if _, clash := n.files[dir]; clash {
				return "", fmt.Errorf("the index has %q as both a file and a folder", e.Path)
			}
			next, ok := n.dirs[dir]
			if !ok {
				next = newNode()
				n.dirs[dir] = next
			}
			n = next
		}
		name := parts[len(parts)-1]
		// Cannot happen while Entries is sorted (a file path sorts before the folder paths
		// under it, so the folder check above fires first); kept so Build is correct on its own.
		if _, clash := n.dirs[name]; clash {
			return "", fmt.Errorf("the index has %q as both a file and a folder", e.Path)
		}
		n.files[name] = e.ID
	}
	// Check every blob first (Entries is sorted, so the first error is always the same one).
	// This checks existence only, not kind (ADR 0013 option 7): an index entry that names a
	// tree is not caught here.
	for _, e := range ix.Entries() {
		ok, err := store.Exists(repo, e.ID)
		if err != nil {
			return "", fmt.Errorf("%q: %w", e.Path, err)
		}
		if !ok {
			return "", fmt.Errorf("%q: object %s is not in the store", e.Path, e.ID)
		}
	}
	return writeNode(repo, root, "")
}

// writeNode writes the folder n and everything below it. path is where n is in the project
// ("" for the top folder), so that a folder with too many files can be named in the error.
func writeNode(repo string, n *node, path string) (string, error) {
	entries := make([]Entry, 0, len(n.files)+len(n.dirs))
	for name, id := range n.files {
		entries = append(entries, Entry{Mode: ModeFile, ID: id, Name: name})
	}
	for name, sub := range n.dirs {
		subPath := name
		if path != "" {
			subPath = path + "/" + name
		}
		id, err := writeNode(repo, sub, subPath)
		if err != nil {
			return "", err
		}
		entries = append(entries, Entry{Mode: ModeDir, ID: id, Name: name})
	}
	id, err := Write(repo, entries)
	if errors.Is(err, store.ErrTooLarge) {
		where := "the top folder"
		if path != "" {
			where = fmt.Sprintf("folder %q", path)
		}
		return "", fmt.Errorf("%s has too many files: %w", where, err)
	}
	return id, err
}

// maxFlatEntries bounds the number of tree entries Flatten will load. A tree object can name
// the same subtree many times, so a small hostile object graph could otherwise expand into
// an enormous walk. It is a variable so a test can lower it.
var maxFlatEntries = 1_000_000

// maxFlatBytes bounds the total length of the paths (files and folders) Flatten loads. Entries
// alone are not enough: a path can be 4096 bytes, so a million could otherwise hold gigabytes.
var maxFlatBytes = 256 << 20

// Flatten walks the tree with the given ID and all its subfolders and returns every file as
// a map from slash path to blob ID. It reads each subfolder through Read, so a blob where
// a tree should be is a clear error; every path must pass index.ValidatePath (which also
// bounds how deep the walk can go); at most maxFlatEntries entries (files and folders) are
// loaded; and their paths total at most maxFlatBytes. It does not check that
// the blobs exist (that is for a later fsck).
func Flatten(repo, id string) (map[string]string, error) {
	files := make(map[string]string)
	var loaded, pathBytes int
	if err := flatten(repo, id, "", files, &loaded, &pathBytes); err != nil {
		return nil, err
	}
	return files, nil
}

func flatten(repo, id, prefix string, files map[string]string, loaded, pathBytes *int) error {
	entries, err := Read(repo, id)
	if err != nil {
		return err
	}
	// The whole folder is charged now, not entry by entry below: entries stays in memory while
	// the walk is inside a subfolder, so with nested folders many of these lists are held at
	// once (ADR 0033). A walk that finishes has the same totals either way.
	if *loaded += len(entries); *loaded > maxFlatEntries {
		return fmt.Errorf("%w: more than %d entries", ErrCorrupt, maxFlatEntries)
	}
	for _, e := range entries {
		// Checked each time: for one hostile folder the sum could come close to what 32 bits hold.
		if *pathBytes += len(prefix) + len(e.Name); *pathBytes > maxFlatBytes {
			return fmt.Errorf("%w: paths add up to more than %d bytes", ErrCorrupt, maxFlatBytes)
		}
	}
	for _, e := range entries {
		p := prefix + e.Name
		if err := index.ValidatePath(p); err != nil {
			return fmt.Errorf("%w: tree %s: %v", ErrCorrupt, id, err)
		}
		if e.Mode == ModeDir {
			if err := flatten(repo, e.ID, p+"/", files, loaded, pathBytes); err != nil {
				return err
			}
			continue
		}
		files[p] = e.ID
	}
	return nil
}
