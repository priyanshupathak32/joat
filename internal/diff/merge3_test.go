package diff

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func TestMerge3(t *testing.T) {
	const base = "a\nb\nc\nd\ne\n"
	conflict := func(o, th string) string {
		return "<<<<<<< main\n" + o + "=======\n" + th + ">>>>>>> dev\n"
	}
	tests := []struct {
		name, base, ours, theirs, want string
		conflicts                      int
	}{
		{"nothing changed", base, base, base, base, 0},
		{"ours only", base, "a\nB\nc\nd\ne\n", base, "a\nB\nc\nd\ne\n", 0},
		{"theirs only", base, base, "a\nb\nc\nd\nE\n", "a\nb\nc\nd\nE\n", 0},
		{"separate lines", base, "A\nb\nc\nd\ne\n", "a\nb\nc\nd\nE\n", "A\nb\nc\nd\nE\n", 0},
		{"one line between", base, "a\nB\nc\nd\ne\n", "a\nb\nc\nD\ne\n", "a\nB\nc\nD\ne\n", 0},
		{"same change once", base, "a\nX\nc\nd\ne\n", "a\nX\nc\nd\ne\n", "a\nX\nc\nd\ne\n", 0},
		{"delete and edit apart", base, "b\nc\nd\ne\n", "a\nb\nc\nd\ne\nf\n", "b\nc\nd\ne\nf\n", 0},
		{"same line", base, "a\nb\nO\nd\ne\n", "a\nb\nT\nd\ne\n", "a\nb\n" + conflict("O\n", "T\n") + "d\ne\n", 1},
		{"adjacent lines", base, "a\nB\nc\nd\ne\n", "a\nb\nC\nd\ne\n", "a\n" + conflict("B\nc\n", "b\nC\n") + "d\ne\n", 1},
		{"delete against edit", base, "a\nb\nd\ne\n", "a\nb\nC\nd\ne\n", "a\nb\n" + conflict("", "C\n") + "d\ne\n", 1},
		{"insert at one place", "a\nb\n", "a\nO\nb\n", "a\nT\nb\n", "a\n" + conflict("O\n", "T\n") + "b\n", 1},
		{"two conflicts", base, "O\nb\nc\nd\nO\n", "T\nb\nc\nd\nT\n", conflict("O\n", "T\n") + "b\nc\nd\n" + conflict("O\n", "T\n"), 2},
		{"empty base, different", "", "x\n", "y\n", conflict("x\n", "y\n"), 1},
		{"empty base, same", "", "x\n", "x\n", "x\n", 0},
		{"no final newline", "a", "b", "c", conflict("b\n", "c\n"), 1},
		{"newline kept absent", "a\nb\nc", "A\nb\nc", "a\nb\nc", "A\nb\nc", 0},
		// Repeated lines: both sides must place the same edit at the same spot.
		{"same insert in a run", "h\na\na\n", "h\na\na\na\n", "H\na\na\na\n", "", -1},
		{"same delete in a run", "h\na\na\na\n", "h\na\na\n", "H\na\na\n", "", -1},
		{"same delete, replaced line above", "h\na\na\na\nm\nz\n", "h\na\na\nm\nz\n", "H\na\na\nm\nZ\n", "", -1},
		{"same insert, replaced line above", "h\na\na\nm\nz\n", "h\na\na\na\nm\nz\n", "H\na\na\na\nm\nZ\n", "", -1},
		{"insert at start, delete at end", base, "0\na\nb\nc\nd\ne\n", "a\nb\nc\nd\n", "0\na\nb\nc\nd\n", 0},
		{"crlf clean", "a\r\nb\r\nc\r\n", "A\r\nb\r\nc\r\n", "a\r\nb\r\nC\r\n", "A\r\nb\r\nC\r\n", 0},
		{"crlf markers", "a\r\n", "b\r\n", "c\r\n", "<<<<<<< main\r\nb\r\n=======\r\nc\r\n>>>>>>> dev\r\n", 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, n, err := Merge3(tc.base, tc.ours, tc.theirs, "main", "dev")
			if err != nil {
				t.Fatal(err)
			}
			if tc.conflicts < 0 { // either a conflict or exactly theirs: never a line too many or few
				if n == 0 && got != tc.theirs {
					t.Errorf("clean but wrong: %q, want %q or a conflict", got, tc.theirs)
				}
				return
			}
			if got != tc.want || n != tc.conflicts {
				t.Errorf("got %d conflicts %q, want %d %q", n, got, tc.conflicts, tc.want)
			}
		})
	}
}

// Both sides make the same one or two small edits, and theirs also changes a line above
// and below them. A shared edit must never be applied twice: the only clean result allowed
// is theirs.
func TestMerge3SharedEditRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	letter := func() string { return string(rune('a'+r.IntN(3))) + "\n" }
	for range 100000 {
		var b []string
		for range r.IntN(8) {
			b = append(b, letter())
		}
		o := slices.Clone(b)
		for range 1 + r.IntN(2) {
			if at := r.IntN(len(o) + 1); at < len(o) && r.IntN(2) == 0 {
				o = slices.Delete(o, at, at+1)
			} else {
				o = slices.Insert(o, at, letter())
			}
		}
		base := "h\n" + strings.Join(b, "") + "m\nz\n"
		ours := "h\n" + strings.Join(o, "") + "m\nz\n"
		theirs := "H\n" + strings.Join(o, "") + "m\nZ\n"
		got, n, err := Merge3(base, ours, theirs, "o", "t")
		if err != nil || (n == 0 && got != theirs) {
			t.Fatalf("shared edit: base %q, ours %q, theirs %q: %q, %d, %v", base, ours, theirs, got, n, err)
		}
	}
}

func TestMerge3Refuses(t *testing.T) {
	if _, _, err := Merge3("a\n", "a\x00\n", "b\n", "o", "t"); !errors.Is(err, ErrBinary) {
		t.Errorf("binary: %v", err)
	}
	big := strings.Repeat("x", MaxMergeBytes+1)
	if _, _, err := Merge3("a\n", "b\n", big, "o", "t"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
	for _, in := range [][3]string{{"a\x00", "b", "c"}, {"a", "b", "\xff"}} {
		if _, _, err := Merge3(in[0], in[1], in[2], "o", "t"); !errors.Is(err, ErrBinary) {
			t.Errorf("binary %q: %v", in, err)
		}
	}
	many := strings.Repeat("y\n", 5000)
	if _, _, err := Merge3(strings.Repeat("x\n", 5000), many, "z\n", "o", "t"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too many lines: %v", err)
	}
}

// sides splits a marked-up result back into "what it says if every conflict goes to ours"
// and "if every conflict goes to theirs".
func sides(s string) (ours, theirs string) {
	var o, t strings.Builder
	state := 0
	for _, l := range SplitLines(s) {
		switch {
		case strings.HasPrefix(l, markOurs):
			state = 1
		case state == 1 && strings.HasPrefix(l, markMiddle):
			state = 2
		case state == 2 && strings.HasPrefix(l, markTheirs):
			state = 0
		default:
			if state != 2 {
				o.WriteString(l)
			}
			if state != 1 {
				t.WriteString(l)
			}
		}
	}
	return o.String(), t.String()
}

func TestMerge3Random(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	text := func() string {
		var sb strings.Builder
		for range r.IntN(8) {
			fmt.Fprintf(&sb, "%c\n", 'a'+r.IntN(4)) // few letters: many repeated lines
		}
		return sb.String()
	}
	for range 5000 {
		b, o, th := text(), text(), text()
		check := func(o, th, want string) {
			t.Helper()
			got, n, err := Merge3(b, o, th, "o", "t")
			if err != nil || n != 0 || got != want {
				t.Fatalf("Merge3(%q, %q, %q) = %q, %d, %v; want %q", b, o, th, got, n, err, want)
			}
		}
		check(o, b, o)
		check(b, th, th)
		check(o, o, o)

		// Both make the same edit, and theirs also changes a line above it. A clean result
		// can only be theirs: the shared edit must not be applied twice.
		shared, n, err := Merge3("h\n"+b, "h\n"+o, "H\n"+o, "o", "t")
		if err != nil || (n == 0 && shared != "H\n"+o) {
			t.Fatalf("shared edit: base %q, ours %q: %q, %d, %v", b, o, shared, n, err)
		}

		got, n, err := Merge3(b, o, th, "o", "t")
		if err != nil {
			t.Fatal(err)
		}
		rev, rn, err := Merge3(b, th, o, "t", "o")
		if err != nil || rn != n {
			t.Fatalf("not symmetric: %q %q %q: %d and %d conflicts", b, o, th, n, rn)
		}
		if n == 0 && rev != got {
			t.Fatalf("clean merge depends on order: %q %q %q", b, o, th)
		}
		gotOurs, gotTheirs := sides(got)
		revOurs, revTheirs := sides(rev)
		if gotOurs != revTheirs || gotTheirs != revOurs {
			t.Fatalf("conflict sides not mirrored: %q %q %q", b, o, th)
		}
	}
}
