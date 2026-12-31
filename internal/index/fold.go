package index

import (
	"strings"
	"unicode"
)

// Fold returns a key that is equal for two paths exactly when strings.EqualFold says that they
// differ at most in letter case. Use it as a map key; it is not meant to be shown.
func Fold(p string) string {
	return strings.Map(func(r rune) rune {
		// SimpleFold steps through all the case variants of r in a circle. The smallest one
		// stands for all of them.
		least := r
		for v := unicode.SimpleFold(r); v != r; v = unicode.SimpleFold(v) {
			least = min(least, v)
		}
		return least
	}, p)
}

// Spellings remembers how paths and the folders above them are spelled, to find names that
// differ only in letter case. Such names are two files on Linux but one on Windows and
// usually on macOS (ADR 0030). Create one with make or a literal.
type Spellings map[string]spelling // by Fold of a path or folder

// spelling holds the ways one name was spelled. Nearly always there is just one.
type spelling struct {
	first string
	more  map[string]bool
}

func (s spelling) has(p string) bool { return s.first == p || s.more[p] }

// Add records p. If p, or a folder above it, differs only in case from something recorded
// earlier, it returns that other spelling as clash and p's own as part, and records nothing.
// A spelling that was recorded before is never a clash, even if there is another one: that
// is how a repository that already holds both keeps working.
func (s Spellings) Add(p string) (part, clash string) {
	part, clash = s.Clash(p)
	if clash == "" {
		s.AddExisting(p)
	}
	return part, clash
}

// Clash is Add without the recording.
func (s Spellings) Clash(p string) (part, clash string) {
	for i := 0; i <= len(p); i++ {
		if i < len(p) && p[i] != '/' {
			continue
		}
		prefix := p[:i]
		if known, ok := s[Fold(prefix)]; ok && !known.has(prefix) {
			return prefix, known.first
		}
	}
	return "", ""
}

// AddExisting records p and the folders above it without looking for clashes.
func (s Spellings) AddExisting(p string) {
	for i := 0; i <= len(p); i++ {
		if i < len(p) && p[i] != '/' {
			continue
		}
		key := Fold(p[:i])
		known, ok := s[key]
		switch {
		case !ok:
			s[key] = spelling{first: p[:i]}
		case !known.has(p[:i]):
			if known.more == nil {
				known.more = map[string]bool{}
				s[key] = known
			}
			known.more[p[:i]] = true
		}
	}
}
