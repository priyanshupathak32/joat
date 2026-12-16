// Package index is JoAT's staging area: a sorted map from path to blob ID that
// records what the next commit will contain.
//
// The file format is specified in docs/decisions/0006-index-format.md:
//
//	joat-index 1
//	<mode> <id> <path>      (one line per entry, sorted by path)
//
// stored at <repo>/index.
package index

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
)

const (
	fileName = "index"
	header   = "joat-index 1"

	// ModeFile is the only mode JoAT records for now (ADR 0006).
	ModeFile = "100644"
)

// ErrCorrupt is returned by Read when the index file does not follow the format.
var ErrCorrupt = errors.New("index is corrupt")

// Entry is one staged file.
type Entry struct {
	Path string // relative to the repository root, forward slashes
	Mode string // always ModeFile for now
	ID   string // blob ID in the object store
}

// Index is a set of entries keyed by path. The zero value is not usable; use New or Read.
type Index struct {
	entries map[string]Entry
}

// New returns an empty index.
func New() *Index {
	return &Index{entries: make(map[string]Entry)}
}

// ValidatePath reports whether p is an acceptable staged path: relative, forward
// slashes, no empty, "." or ".." parts, not inside the repository directory, and
// no control characters that would break the line-based file format.
func ValidatePath(p string) error {
	if p == "" {
		return errors.New("empty path")
	}
	if strings.ContainsAny(p, "\x00\r\n\\") {
		return fmt.Errorf("path %q contains a NUL, newline, carriage return or backslash", p)
	}
	if strings.HasPrefix(p, "/") || filepath.VolumeName(p) != "" {
		return fmt.Errorf("path %q is not relative", p)
	}
	parts := strings.Split(p, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("path %q has an empty, \".\" or \"..\" part", p)
		}
	}
	// EqualFold: on Windows and macOS ".JOAT" is the same folder as ".joat".
	if strings.EqualFold(parts[0], repo.DirName) {
		return fmt.Errorf("path %q is inside %s", p, repo.DirName)
	}
	return nil
}

func validateEntry(e Entry) error {
	if err := ValidatePath(e.Path); err != nil {
		return err
	}
	if e.Mode != ModeFile {
		return fmt.Errorf("unsupported mode %q for %s", e.Mode, e.Path)
	}
	if !store.ValidID(e.ID) {
		return fmt.Errorf("invalid object id %q for %s", e.ID, e.Path)
	}
	return nil
}

// Set adds e, or replaces the entry with the same path.
func (ix *Index) Set(e Entry) error {
	if err := validateEntry(e); err != nil {
		return err
	}
	ix.entries[e.Path] = e
	return nil
}

// Remove deletes the entry for path. It reports whether there was one.
func (ix *Index) Remove(path string) bool {
	_, ok := ix.entries[path]
	delete(ix.entries, path)
	return ok
}

// Get returns the entry for path.
func (ix *Index) Get(path string) (Entry, bool) {
	e, ok := ix.entries[path]
	return e, ok
}

// Entries returns all entries sorted by path (byte order).
func (ix *Index) Entries() []Entry {
	out := make([]Entry, 0, len(ix.entries))
	for _, e := range ix.entries {
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// Write stores the index at <repoDir>/index. It writes a temp file, syncs it and
// renames it into place, so a crash never leaves a half-written index.
func (ix *Index) Write(repoDir string) error {
	var sb strings.Builder
	sb.WriteString(header + "\n")
	for _, e := range ix.Entries() {
		sb.WriteString(e.Mode + " " + e.ID + " " + e.Path + "\n")
	}

	tmp, err := os.CreateTemp(repoDir, "index-tmp-*")
	if err != nil {
		return fmt.Errorf("write index: %w", err)
	}
	tmpName := tmp.Name()
	_, werr := tmp.WriteString(sb.String())
	serr := tmp.Sync()
	cerr := tmp.Close()
	if werr != nil || serr != nil || cerr != nil {
		os.Remove(tmpName)
		return fmt.Errorf("write index: %w", errors.Join(werr, serr, cerr))
	}
	if err := os.Rename(tmpName, filepath.Join(repoDir, fileName)); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("write index: %w", err)
	}
	return nil
}

// Read loads the index from <repoDir>/index. A missing file is an empty index.
// A file that does not follow the format returns an error wrapping ErrCorrupt.
func Read(repoDir string) (*Index, error) {
	ix := New()
	f, err := os.Open(filepath.Join(repoDir, fileName))
	if errors.Is(err, os.ErrNotExist) {
		return ix, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read index: %w", err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024) // allow lines up to 1 MiB (default is 64 KiB)
	corrupt := func(line int, format string, args ...any) error {
		return fmt.Errorf("%w: line %d: %s", ErrCorrupt, line, fmt.Sprintf(format, args...))
	}

	if !sc.Scan() || sc.Text() != header {
		if err := sc.Err(); err != nil {
			return nil, fmt.Errorf("read index: %w", err)
		}
		return nil, corrupt(1, "missing or unknown version line (want %q)", header)
	}
	prev := ""
	for n := 2; sc.Scan(); n++ {
		// SplitN with 3 keeps spaces inside the path intact.
		fields := strings.SplitN(sc.Text(), " ", 3)
		if len(fields) != 3 {
			return nil, corrupt(n, "want \"<mode> <id> <path>\"")
		}
		e := Entry{Mode: fields[0], ID: fields[1], Path: fields[2]}
		if err := validateEntry(e); err != nil {
			return nil, corrupt(n, "%v", err)
		}
		if n > 2 && e.Path <= prev {
			return nil, corrupt(n, "path %q is duplicated or out of order", e.Path)
		}
		prev = e.Path
		ix.entries[e.Path] = e
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read index: %w", err)
	}
	return ix, nil
}
