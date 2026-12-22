// Package commit implements JoAT's commit objects: a snapshot (a root tree), the commit
// before it, who made it, when, and why.
//
// The format is specified in docs/decisions/0014-commit-object-refs-and-head.md. The body
// of a commit object is:
//
//	tree <id>
//	parent <id>                                 zero or more lines
//	author <name> <<email>> <unix seconds> <+hhmm>
//	                                            (one blank line)
//	<message, ending in exactly one newline>
//
// stored through package store as an object of kind "commit".
package commit

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/priyanshupathak32/joat/internal/store"
)

const (
	maxParents    = 16
	maxIdentLen   = 256
	maxMessageLen = 64 * 1024
)

// ErrCorrupt is returned when a commit object's body does not follow the format.
var ErrCorrupt = errors.New("commit is corrupt")

// Identity is who made a commit.
type Identity struct {
	Name  string
	Email string
}

// Validate checks the rules of ADR 0014: name and email are 1 to 256 bytes of valid UTF-8
// without <, >, NUL, CR or LF; the name has no leading or trailing space; the email has no
// whitespace at all. These are the characters that would break the author line.
func (id Identity) Validate() error {
	for _, f := range []struct{ what, val string }{{"name", id.Name}, {"email", id.Email}} {
		if f.val == "" || len(f.val) > maxIdentLen {
			return fmt.Errorf("author %s must be 1 to %d bytes", f.what, maxIdentLen)
		}
		if !utf8.ValidString(f.val) || strings.ContainsAny(f.val, "<>\x00\r\n") {
			return fmt.Errorf("author %s must be valid UTF-8 without <, >, NUL or line breaks", f.what)
		}
	}
	if id.Name != strings.TrimSpace(id.Name) {
		return errors.New("author name must not start or end with a space")
	}
	if strings.IndexFunc(id.Email, unicode.IsSpace) >= 0 {
		return errors.New("author email must not contain whitespace")
	}
	return nil
}

// Commit is a decoded commit object.
type Commit struct {
	Tree    string   // root tree ID
	Parents []string // zero for a first commit, one normally, more for merges (`joat merge`, ADR 0024)
	Author  Identity
	Time    int64  // unix seconds, not negative
	Zone    string // "+hhmm" or "-hhmm": the writer's offset from UTC, kept for display
	Message string // as NormalizeMessage returns it: ends in exactly one newline
}

// NormalizeMessage applies the message rules: valid UTF-8, no NUL, every run of CR
// characters directly before an LF dropped (so Windows line breaks become LF, and text
// that was converted twice, "\r\r\n", does too), not empty after trimming trailing
// whitespace of any kind, and at most 64 KiB in the stored form. It returns the trimmed
// text plus exactly one final newline, which is the form stored in a commit. A CR that is
// not followed by LF is kept. Normalising an already normalised message changes nothing.
func NormalizeMessage(raw string) (string, error) {
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return "", errors.New("message must be valid UTF-8 without NUL")
	}
	trimmed := strings.TrimRightFunc(dropCRBeforeLF(raw), unicode.IsSpace)
	if trimmed == "" {
		return "", errors.New("message is empty")
	}
	if len(trimmed)+1 > maxMessageLen {
		return "", fmt.Errorf("message is longer than %d bytes", maxMessageLen)
	}
	return trimmed + "\n", nil
}

// dropCRBeforeLF removes every run of CR characters that is directly followed by an LF, in
// one pass over the text (linear time, so hostile input cannot make it slow). CR and LF are
// single ASCII bytes and never part of a longer UTF-8 sequence, so working byte by byte is safe.
func dropCRBeforeLF(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	pending := 0 // CRs seen since the last other character, not written yet
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\r':
			pending++
		case '\n':
			pending = 0 // the run of CRs before this LF is dropped
			sb.WriteByte('\n')
		default:
			for ; pending > 0; pending-- {
				sb.WriteByte('\r')
			}
			sb.WriteByte(c)
		}
	}
	for ; pending > 0; pending-- { // CRs at the very end: kept here, trimmed by the caller
		sb.WriteByte('\r')
	}
	return sb.String()
}

// Stamp converts a time to the stored form: unix seconds and the zone offset "+hhmm".
func Stamp(t time.Time) (int64, string, error) {
	_, off := t.Zone() // seconds east of UTC
	sign := '+'
	if off < 0 {
		sign, off = '-', -off
	}
	zone := fmt.Sprintf("%c%02d%02d", sign, off/3600, off%3600/60)
	if !validZone(zone) {
		return 0, "", fmt.Errorf("time zone offset %s is out of range", zone)
	}
	if t.Unix() < 0 {
		return 0, "", errors.New("commit time is before 1970")
	}
	return t.Unix(), zone, nil
}

// validZone accepts "+hhmm" or "-hhmm" with hours 00 to 23 and minutes 00 to 59.
func validZone(z string) bool {
	if len(z) != 5 || (z[0] != '+' && z[0] != '-') {
		return false
	}
	for _, c := range z[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return z[1:3] <= "23" && z[3:5] <= "59"
}

func (c Commit) validate() error {
	if !store.ValidID(c.Tree) {
		return fmt.Errorf("invalid tree id %q", c.Tree)
	}
	if len(c.Parents) > maxParents {
		return fmt.Errorf("more than %d parents", maxParents)
	}
	seen := map[string]bool{}
	for _, p := range c.Parents {
		if !store.ValidID(p) {
			return fmt.Errorf("invalid parent id %q", p)
		}
		if seen[p] {
			return fmt.Errorf("duplicate parent %s", p)
		}
		seen[p] = true
	}
	if err := c.Author.Validate(); err != nil {
		return err
	}
	// A stored message is at most maxMessageLen bytes, so refuse bigger ones before doing any
	// work on them (Decode calls this on untrusted object content).
	if len(c.Message) > maxMessageLen {
		return fmt.Errorf("message is longer than %d bytes", maxMessageLen)
	}
	if c.Time < 0 || !validZone(c.Zone) {
		return fmt.Errorf("invalid time %d %q", c.Time, c.Zone)
	}
	if norm, err := NormalizeMessage(c.Message); err != nil || norm != c.Message {
		return errors.New("message is not in stored form (non-empty, no trailing whitespace, one final newline)")
	}
	return nil
}

// Encode returns the body of a commit object. It validates every field.
func Encode(c Commit) ([]byte, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	var sb strings.Builder
	sb.WriteString("tree " + c.Tree + "\n")
	for _, p := range c.Parents {
		sb.WriteString("parent " + p + "\n")
	}
	sb.WriteString("author " + c.Author.Name + " <" + c.Author.Email + "> " + strconv.FormatInt(c.Time, 10) + " " + c.Zone + "\n")
	sb.WriteString("\n" + c.Message)
	return []byte(sb.String()), nil
}

// Decode parses the body of a commit object, strictly: any deviation from the format
// returns an error wrapping ErrCorrupt. It does not look at the tree or the parents.
func Decode(body []byte) (Commit, error) {
	corrupt := func(format string, args ...any) (Commit, error) {
		return Commit{}, fmt.Errorf("%w: %s", ErrCorrupt, fmt.Sprintf(format, args...))
	}
	header, message, ok := strings.Cut(string(body), "\n\n")
	if !ok {
		return corrupt("no blank line between the header and the message")
	}
	lines := strings.Split(header, "\n")
	var c Commit
	treeID, ok := strings.CutPrefix(lines[0], "tree ")
	if !ok {
		return corrupt("first line is not \"tree <id>\"")
	}
	c.Tree = treeID
	i := 1
	for ; i < len(lines); i++ {
		p, ok := strings.CutPrefix(lines[i], "parent ")
		if !ok {
			break
		}
		c.Parents = append(c.Parents, p)
	}
	if i != len(lines)-1 {
		return corrupt("want exactly one author line after the tree and parent lines")
	}
	rest, ok := strings.CutPrefix(lines[i], "author ")
	if !ok {
		return corrupt("line %d is not \"author ...\"", i+1)
	}
	// Parse from the right, so a name may contain spaces: "<name> <<email>> <ts> <zone>".
	zi := strings.LastIndex(rest, " ")
	if zi < 0 {
		return corrupt("author line is too short")
	}
	c.Zone, rest = rest[zi+1:], rest[:zi]
	ti := strings.LastIndex(rest, " ")
	if ti < 0 {
		return corrupt("author line is too short")
	}
	tsText, rest := rest[ti+1:], rest[:ti]
	ts, err := strconv.ParseInt(tsText, 10, 64)
	if err != nil || ts < 0 || strconv.FormatInt(ts, 10) != tsText {
		return corrupt("bad timestamp %q", tsText)
	}
	c.Time = ts
	ei := strings.LastIndex(rest, " <")
	if ei < 0 || !strings.HasSuffix(rest, ">") {
		return corrupt("author is not \"<name> <<email>>\"")
	}
	c.Author = Identity{Name: rest[:ei], Email: rest[ei+2 : len(rest)-1]}
	c.Message = message
	if err := c.validate(); err != nil {
		return corrupt("%v", err)
	}
	return c, nil
}

// kindOrError checks that the stored object id has the wanted kind.
func kindOrError(repo, id, want, what string) error {
	kind, err := store.KindOf(repo, id)
	if err != nil {
		return fmt.Errorf("%s %s: %w", what, id, err)
	}
	if kind != want {
		return fmt.Errorf("%s %s: %w: it is a %s, not a %s", what, id, store.ErrWrongType, kind, want)
	}
	return nil
}

// Write stores c in the repository at repo (the .joat directory) and returns its ID. The
// tree must exist and be a tree, and every parent must exist and be a commit; otherwise
// nothing is written. Writing a commit that is already stored does nothing.
func Write(repo string, c Commit) (string, error) {
	body, err := Encode(c)
	if err != nil {
		return "", err
	}
	if err := kindOrError(repo, c.Tree, store.KindTree, "tree"); err != nil {
		return "", err
	}
	for _, p := range c.Parents {
		if err := kindOrError(repo, p, store.KindCommit, "parent"); err != nil {
			return "", err
		}
	}
	return store.WriteObject(repo, store.KindCommit, body)
}

// Read returns the commit with the given ID. A body that does not follow the format wraps
// ErrCorrupt; an ID that is not a commit wraps store.ErrWrongType.
func Read(repo, id string) (Commit, error) {
	body, err := store.ReadObject(repo, store.KindCommit, id)
	if err != nil {
		return Commit{}, err
	}
	c, err := Decode(body)
	if err != nil {
		return Commit{}, fmt.Errorf("commit %s: %w", id, err)
	}
	return c, nil
}
