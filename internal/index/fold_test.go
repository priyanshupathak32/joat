package index

import (
	"strings"
	"testing"
	"time"
)

func TestFoldAgreesWithEqualFold(t *testing.T) {
	words := []string{"", "readme", "README", "ReadMe", "readme.txt", "k", "K", "\u212a", // the Kelvin sign folds to k
		"s", "S", "\u017f", "\u00e9", "\u00c9", "e\u0301", "\u03c3", "\u03c2", "\u03a3", "ss", "\u00df", "a/b", "A/B", "a_b", "1"}
	for _, a := range words {
		for _, b := range words {
			if got, want := Fold(a) == Fold(b), strings.EqualFold(a, b); got != want {
				t.Errorf("%q and %q: same key %v, EqualFold %v", a, b, got, want)
			}
		}
	}
}

func TestSpellings(t *testing.T) {
	s := Spellings{}
	s.AddExisting("Dir/a")
	s.AddExisting("dir/b") // an old repository that already holds both
	for _, c := range []struct{ path, part, clash string }{
		{"Dir/c", "", ""}, {"dir/d", "", ""}, // both spellings of the folder are known
		{"dir/c", "dir/c", "Dir/c"}, // but these two would be one file
		{"DIR/e", "DIR", "Dir"},
		{"Dir/A", "Dir/A", "Dir/a"},
		{"new/x", "", ""}, {"new/x", "", ""}, {"new/X", "new/X", "new/x"}, {"NEW", "NEW", "new"},
	} {
		if part, clash := s.Add(c.path); part != c.part || clash != c.clash {
			t.Errorf("Add(%q) = %q, %q, want %q, %q", c.path, part, clash, c.part, c.clash)
		}
	}
	if _, clash := s.Add("fresh/DIR/new/x"); clash != "" { // the same name in another folder
		t.Errorf("clash with %q", clash)
	}
	s.Add("gone/one/Dir") // a refused path leaves nothing behind
	s.Add("gone/two")
	if part, _ := s.Add("GONE/three"); part != "GONE" {
		t.Errorf("part %q", part)
	}
}

func TestClashDoesNotRecord(t *testing.T) {
	s := Spellings{}
	s.Clash("README")
	if _, clash := s.Clash("readme"); clash != "" {
		t.Errorf("clash with %q, which was only asked about", clash)
	}
}

// Many spellings of one name must not cost their square: they are looked up, not searched (ADR 0039).
// Now this takes a fraction of a second; a search took about a minute.
func TestManySpellingsOfOneName(t *testing.T) {
	s := Spellings{}
	start := time.Now()
	for i := range 200_000 {
		b := []byte("abcdefghijklmnopqrstuvwxyz")
		for k := range b {
			if i>>k&1 == 1 {
				b[k] -= 'a' - 'A'
			}
		}
		s.AddExisting(string(b))
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Errorf("it took %v", d)
	}
	if part, clash := s.Clash("abcdefghijklmnopqrstuvwxyZ"); part == "" || clash != "abcdefghijklmnopqrstuvwxyz" {
		t.Errorf("%q, %q", part, clash)
	}
	if _, clash := s.Clash("ABCDEFghijklmnopqrstuvwxyz"); clash != "" {
		t.Errorf("a recorded spelling clashes with %q", clash)
	}
}
