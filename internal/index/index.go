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
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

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

// maxPathLen caps path length (bytes), well inside every OS limit and the file format.
const maxPathLen = 4096

// ValidatePath reports whether p is an acceptable staged path: relative, forward
// slashes, no empty, "." or ".." parts, not inside a repository directory (at any depth), and
// no characters that break the line-based format or that Windows treats specially
// (a colon names a drive or an NTFS data stream; Windows silently drops trailing
// dots and spaces, so ".joat." would resolve to ".joat").
func ValidatePath(p string) error {
	if p == "" {
		return errors.New("empty path")
	}
	if len(p) > maxPathLen {
		return fmt.Errorf("path is longer than %d bytes", maxPathLen)
	}
	if strings.ContainsAny(p, "\x00\r\n\\:") {
		return fmt.Errorf("path %q contains a NUL, newline, carriage return, backslash or colon", p)
	}
	if strings.HasPrefix(p, "/") {
		return fmt.Errorf("path %q is not relative", p)
	}
	for _, part := range strings.Split(p, "/") {
		if err := ValidateComponent(part); err != nil {
			return fmt.Errorf("path %q: %w", p, err)
		}
	}
	return nil
}

// ValidateComponent reports whether name is acceptable as one part of a path: a file or
// folder name, with no slash. ValidatePath applies it to every part of a staged path and
// the tree format (ADR 0013) applies it to every entry name, so the two can never drift.
func ValidateComponent(name string) error {
	if name == "" || name == "." || name == ".." {
		return errors.New("empty, \".\" or \"..\" part")
	}
	if strings.ContainsAny(name, "/\x00\r\n\\:") {
		return fmt.Errorf("name %q contains a slash, NUL, newline, carriage return, backslash or colon", name)
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return fmt.Errorf("name %q ends in a dot or space", name)
	}
	// EqualFold: on Windows and macOS ".JOAT" is the same folder as ".joat". Any depth is
	// refused, so a nested repository's internals can never be staged either.
	if strings.EqualFold(name, repo.DirName) {
		return fmt.Errorf("inside %s: name %q is the repository folder", repo.DirName, name)
	}
	// "JOAT~1" is how NTFS can abbreviate ".joat" (8.3 short name). Only "joat~<digits>"
	// is blocked, so names like "joat~notes.txt" stay legal. Git's fix for this class
	// (CVE-2019-1353) also covers hashed short names, which this does not.
	if isShortNameOfRepoDir(name) {
		return fmt.Errorf("name %q looks like the short (8.3) name of %s", name, repo.DirName)
	}
	return nil
}

// isShortNameOfRepoDir reports whether name is "joat~" followed by one or more digits, any case.
func isShortNameOfRepoDir(name string) bool {
	rest, ok := strings.CutPrefix(strings.ToLower(name), "joat~")
	if !ok || rest == "" {
		return false
	}
	for _, c := range rest {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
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
	merr := tmp.Chmod(0o644) // CreateTemp makes 0600; the index is not secret (Git uses 0644)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if werr != nil || merr != nil || serr != nil || cerr != nil {
		os.Remove(tmpName)
		return fmt.Errorf("write index: %w", errors.Join(werr, merr, serr, cerr))
	}
	if err := renameOver(tmpName, filepath.Join(repoDir, fileName)); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("write index: %w", err)
	}
	return nil
}

// renameOver renames src onto dst. On Windows this fails while another process has dst open,
// for example a "joat status" that is reading the index (it takes no lock, ADR 0029), so it is
// tried a few times; elsewhere the first attempt succeeds.
func renameOver(src, dst string) error {
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		if err = os.Rename(src, dst); err == nil {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return err
}

// Read loads the index from <repoDir>/index. A missing file is an empty index.
// A file that does not follow the format returns an error wrapping ErrCorrupt.
func Read(repoDir string) (*Index, error) {
	ix := New()
	data, err := os.ReadFile(filepath.Join(repoDir, fileName))
	if errors.Is(err, os.ErrNotExist) {
		return ix, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read index: %w", err)
	}
	corrupt := func(line int, format string, args ...any) error {
		return fmt.Errorf("%w: line %d: %s", ErrCorrupt, line, fmt.Sprintf(format, args...))
	}

	text := string(data)
	// Write always ends the file with a newline, so a file without one was cut short.
	// Splitting on "\n" only (not "\r\n") means a CRLF-converted file fails path validation.
	body, ok := strings.CutSuffix(text, "\n")
	if !ok {
		return nil, corrupt(strings.Count(text, "\n")+1, "file does not end with a newline (truncated?)")
	}
	lines := strings.Split(body, "\n")
	if lines[0] != header {
		return nil, corrupt(1, "missing or unknown version line (want %q)", header)
	}
	prev := ""
	for i, line := range lines[1:] {
		n := i + 2
		// SplitN with 3 keeps spaces inside the path intact.
		fields := strings.SplitN(line, " ", 3)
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
	return ix, nil
}
