package diff

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func lines(s string) []string { return SplitLines(s) }

func TestSplitLines(t *testing.T) {
	for in, want := range map[string]string{
		"":         "",
		"a":        "a",
		"a\n":      "a\n",
		"a\nb":     "a\n|b",
		"a\n\nb\n": "a\n|\n|b\n",
	} {
		if got := strings.Join(lines(in), "|"); got != want {
			t.Errorf("SplitLines(%q) = %q, want %q", in, got, want)
		}
	}
}

// replay rebuilds both texts from an edit script.
func replay(ops []Op) (oldText, newText string) {
	var o, n strings.Builder
	for _, op := range ops {
		if op.Kind != Insert {
			o.WriteString(op.Line)
		}
		if op.Kind != Delete {
			n.WriteString(op.Line)
		}
	}
	return o.String(), n.String()
}

// lcsLen is a brute-force longest common subsequence length (recursive with memo).
func lcsLen(a, b []string) int {
	memo := map[[2]int]int{}
	var f func(i, j int) int
	f = func(i, j int) int {
		if i == len(a) || j == len(b) {
			return 0
		}
		k := [2]int{i, j}
		if v, ok := memo[k]; ok {
			return v
		}
		var v int
		if a[i] == b[j] {
			v = 1 + f(i+1, j+1)
		} else {
			v = max(f(i+1, j), f(i, j+1))
		}
		memo[k] = v
		return v
	}
	return f(0, 0)
}

func TestComputeReplaysAndIsShortest(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	alphabet := []string{"a\n", "b\n", "c\n", "d\n", "a", "\n"} // includes a line with no newline
	gen := func() []string {
		n := rng.Intn(12)
		out := make([]string, n)
		for i := range out {
			out[i] = alphabet[rng.Intn(len(alphabet))]
		}
		return out
	}
	for i := 0; i < 2000; i++ {
		a, b := gen(), gen()
		ops, err := Compute(a, b)
		if err != nil {
			t.Fatal(err)
		}
		o, n := replay(ops)
		if o != strings.Join(a, "") || n != strings.Join(b, "") {
			t.Fatalf("replay mismatch for %q -> %q", a, b)
		}
		edits := 0
		for _, op := range ops {
			if op.Kind != Equal {
				edits++
			}
		}
		if want := len(a) + len(b) - 2*lcsLen(a, b); edits != want {
			t.Fatalf("%q -> %q: %d edits, shortest is %d", a, b, edits, want)
		}
	}
}

func TestComputeTooLarge(t *testing.T) {
	a := make([]string, 2100)
	b := make([]string, 2100)
	for i := range a {
		a[i] = "a" + string(rune('A'+i%26)) + "\n" + strings.Repeat("x", i%7)
		b[i] = "b" + string(rune('A'+i%26)) + "\n" + strings.Repeat("y", i%5)
	}
	if _, err := Compute(a, b); !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
	// Equal text never needs the table, however large.
	big := make([]string, 5000)
	for i := range big {
		big[i] = "same\n"
	}
	if _, err := Compute(big, big); err != nil {
		t.Errorf("identical large input: %v", err)
	}
}

func TestUnified(t *testing.T) {
	ten := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
	cases := []struct {
		name, old, new, want string
	}{
		{"identical", "a\nb\n", "a\nb\n", ""},
		{"change in the middle", "a\nb\nc\n", "a\nX\nc\n",
			"--- old\n+++ new\n@@ -1,3 +1,3 @@\n a\n-b\n+X\n c\n"},
		{"add at the start", "a\nb\n", "N\na\nb\n",
			"--- old\n+++ new\n@@ -1,2 +1,3 @@\n+N\n a\n b\n"},
		{"remove at the end", "a\nb\nc\n", "a\nb\n",
			"--- old\n+++ new\n@@ -1,3 +1,2 @@\n a\n b\n-c\n"},
		{"whole file added", "", "a\nb\n",
			"--- old\n+++ new\n@@ -0,0 +1,2 @@\n+a\n+b\n"},
		{"whole file deleted", "a\nb\n", "",
			"--- old\n+++ new\n@@ -1,2 +0,0 @@\n-a\n-b\n"},
		{"two far hunks", ten + "11\n12\n13\n14\n15\n16\n17\n18\n", "X\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n13\n14\n15\n16\n17\nY\n",
			"--- old\n+++ new\n@@ -1,4 +1,4 @@\n-1\n+X\n 2\n 3\n 4\n@@ -15,4 +15,4 @@\n 15\n 16\n 17\n-18\n+Y\n"},
		{"two near changes share a hunk", "1\n2\n3\n4\n5\n6\n7\n8\n", "X\n2\n3\n4\n5\n6\n7\nY\n",
			"--- old\n+++ new\n@@ -1,8 +1,8 @@\n-1\n+X\n 2\n 3\n 4\n 5\n 6\n 7\n-8\n+Y\n"},
		{"final newline added", "a\nb", "a\nb\n",
			"--- old\n+++ new\n@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+b\n"},
		{"final newline removed", "a\nb\n", "a\nb",
			"--- old\n+++ new\n@@ -1,2 +1,2 @@\n a\n-b\n+b\n\\ No newline at end of file\n"},
		{"binary", "a\x00b", "a\x00c", "Binary files old and new differ\n"},
		{"invalid utf-8", "ok\n", "\xff\xfe\n", "Binary files old and new differ\n"},
	}
	for _, c := range cases {
		got, err := Unified("old", "new", c.old, c.new)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", c.name, got, c.want)
		}
	}
}

func TestUnifiedHunkHeadersMatchTheLines(t *testing.T) {
	// Property: for random edits, the old/new counts in every header equal the number of
	// context+delete and context+insert lines in that hunk.
	rng := rand.New(rand.NewSource(2))
	for i := 0; i < 300; i++ {
		var a, b []string
		for k := 0; k < 30; k++ {
			l := string(rune('a'+rng.Intn(4))) + "\n"
			a = append(a, l)
			if rng.Intn(5) != 0 {
				b = append(b, l)
			}
			if rng.Intn(9) == 0 {
				b = append(b, "new\n")
			}
		}
		out, err := Unified("o", "n", strings.Join(a, ""), strings.Join(b, ""))
		if err != nil {
			t.Fatal(err)
		}
		var oc, nc, wantO, wantN int
		check := func() {
			if oc != wantO || nc != wantN {
				t.Fatalf("hunk counts %d,%d do not match header %d,%d in:\n%s", oc, nc, wantO, wantN, out)
			}
		}
		inHunk := false
		for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
			switch {
			case strings.HasPrefix(l, "@@"):
				if inHunk {
					check()
				}
				inHunk, oc, nc = true, 0, 0
				var os_, ns int
				if _, err := fmtSscan(l, &os_, &wantO, &ns, &wantN); err != nil {
					t.Fatal(err)
				}
			case !inHunk:
			case l[0] == ' ':
				oc++
				nc++
			case l[0] == '-':
				oc++
			case l[0] == '+':
				nc++
			}
		}
		if inHunk {
			check()
		}
	}
}

func fmtSscan(l string, os_, oc, ns, nc *int) (int, error) {
	return fmt.Sscanf(l, "@@ -%d,%d +%d,%d @@", os_, oc, ns, nc)
}
