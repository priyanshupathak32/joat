package commit

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/store"
)

// dag builds commits by name: each call is (name, time, parents...), and returns the ID.
type dag struct {
	t  *testing.T
	r  string
	id map[string]string
}

func newDag(t *testing.T) *dag {
	return &dag{t: t, r: newRepo(t), id: map[string]string{}}
}

func (d *dag) add(name string, when int64, parents ...string) string {
	d.t.Helper()
	var ps []string
	for _, p := range parents {
		ps = append(ps, d.id[p])
	}
	d.id[name] = handMadeAt(d.t, d.r, ps, name, when)
	return d.id[name]
}

// names turns IDs back into the names given to add.
func (d *dag) names(ids []string) string {
	rev := map[string]string{}
	for n, id := range d.id {
		rev[id] = n
	}
	var out []string
	for _, id := range ids {
		out = append(out, rev[id])
	}
	return strings.Join(out, ",")
}

func (d *dag) walk(start string, limit int) string {
	d.t.Helper()
	var got []string
	err := Walk(d.r, d.id[start], limit, func(id string, c Commit) error {
		got = append(got, id)
		return nil
	})
	if err != nil {
		d.t.Fatal(err)
	}
	return d.names(got)
}

func (d *dag) base(a, b string) (string, error) {
	d.t.Helper()
	id, err := MergeBase(d.r, d.id[a], d.id[b])
	return d.names([]string{id}), err
}

func TestMergeBaseShapes(t *testing.T) {
	d := newDag(t)
	//   R - A - B          main:    R A B
	//        \
	//         C - D        feature: R A C D
	d.add("R", 1)
	d.add("A", 2, "R")
	d.add("B", 3, "A")
	d.add("C", 4, "A")
	d.add("D", 5, "C")
	cases := []struct{ a, b, want string }{
		{"B", "D", "A"}, // fork: the point where they split
		{"D", "B", "A"}, // symmetric
		{"B", "A", "A"}, // one is an ancestor of the other: the ancestor itself
		{"A", "B", "A"},
		{"D", "D", "D"}, // the same commit
		{"R", "D", "R"},
	}
	for _, c := range cases {
		if got, err := d.base(c.a, c.b); err != nil || got != c.want {
			t.Errorf("MergeBase(%s, %s) = %q, %v; want %s", c.a, c.b, got, err, c.want)
		}
	}
}

// After a merge, the merge commit is the base of its two parents' later work.
func TestMergeBaseDiamondAndAfterAMerge(t *testing.T) {
	d := newDag(t)
	d.add("R", 1)
	d.add("X", 2, "R")
	d.add("Y", 3, "R")
	d.add("M", 4, "X", "Y") // merge
	d.add("P", 5, "M")      // main goes on
	d.add("Q", 6, "Y")      // feature goes on from before the merge
	// Common ancestors of P and Q: Y and R. Y is nearer (R is Y's ancestor).
	if got, err := d.base("P", "Q"); err != nil || got != "Y" {
		t.Errorf("MergeBase(P, Q) = %q, %v; want Y", got, err)
	}
	// Both parents of M and their descendants: base of X and Y is still R.
	if got, err := d.base("X", "Y"); err != nil || got != "R" {
		t.Errorf("MergeBase(X, Y) = %q, %v; want R", got, err)
	}
}

// Nearest in the graph, not newest by date: a wrong clock must not change the answer.
func TestMergeBaseIgnoresCommitTimes(t *testing.T) {
	d := newDag(t)
	d.add("R", 100)
	d.add("A", 1, "R") // "older" than its own parent
	d.add("B", 200, "A")
	d.add("C", 3, "A")
	if got, err := d.base("B", "C"); err != nil || got != "A" {
		t.Errorf("MergeBase(B, C) = %q, %v; want A (R has the newest time but is further away)", got, err)
	}
}

func TestMergeBaseCrissCrossIsAnError(t *testing.T) {
	d := newDag(t)
	d.add("R", 1)
	d.add("A", 2, "R")
	d.add("B", 3, "R")
	d.add("M1", 4, "A", "B") // each side merged the other
	d.add("M2", 5, "B", "A")
	_, err := MergeBase(d.r, d.id["M1"], d.id["M2"])
	if !errors.Is(err, ErrAmbiguousMergeBase) {
		t.Fatalf("err = %v; want ErrAmbiguousMergeBase", err)
	}
	for _, n := range []string{"A", "B"} {
		if !strings.Contains(err.Error(), d.id[n]) {
			t.Errorf("error does not list candidate %s: %v", n, err)
		}
	}
}

func TestMergeBaseUnrelatedHistories(t *testing.T) {
	d := newDag(t)
	d.add("R1", 1)
	d.add("A", 2, "R1")
	d.add("R2", 3)
	if _, err := d.base("A", "R2"); !errors.Is(err, ErrNoMergeBase) {
		t.Errorf("err = %v; want ErrNoMergeBase", err)
	}
}

func TestMergeBaseWithDamagedHistory(t *testing.T) {
	d := newDag(t)
	d.add("R", 1)
	d.add("A", 2, "R")
	d.add("B", 3, "A")
	blob, err := store.WriteBlob(d.r, []byte("not a commit"))
	if err != nil {
		t.Fatal(err)
	}
	bad := handMadeAt(t, d.r, []string{blob}, "bad", 4)
	_, err = MergeBase(d.r, d.id["B"], bad)
	if !errors.Is(err, store.ErrWrongType) || !strings.Contains(err.Error(), bad) {
		t.Errorf("err = %v; want ErrWrongType naming the child %s", err, bad)
	}
	// A tip that is not a commit at all.
	if _, err = MergeBase(d.r, blob, d.id["B"]); !errors.Is(err, store.ErrWrongType) {
		t.Errorf("blob tip: err = %v; want ErrWrongType", err)
	}
}

// A long chain must not use the call stack (no recursion) and each commit is read once.
func TestLongChain(t *testing.T) {
	d := newDag(t)
	prev := ""
	const n = 1500
	for i := 0; i < n; i++ {
		name := "c" + strings.Repeat("x", 0) + itoa(i)
		if prev == "" {
			d.add(name, int64(i))
		} else {
			d.add(name, int64(i), prev)
		}
		prev = name
	}
	g, err := LoadGraph(d.r, d.id[prev])
	if err != nil || g.Len() != n {
		t.Fatalf("LoadGraph: %v, %d commits; want %d", err, g.Len(), n)
	}
	if !g.IsAncestor(d.id["c0"], d.id[prev]) || g.IsAncestor(d.id[prev], d.id["c0"]) {
		t.Error("IsAncestor wrong on a chain")
	}
	if got, err := d.base("c0", prev); err != nil || got != "c0" {
		t.Errorf("MergeBase(c0, tip) = %q, %v", got, err)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}

func TestLoadGraphSizeCap(t *testing.T) {
	d := newDag(t)
	d.add("A", 1)
	d.add("B", 2, "A")
	d.add("C", 3, "B")
	old := maxGraphCommits
	maxGraphCommits = 2
	defer func() { maxGraphCommits = old }()
	if _, err := LoadGraph(d.r, d.id["C"]); !errors.Is(err, ErrHistoryTooLarge) {
		t.Errorf("err = %v; want ErrHistoryTooLarge", err)
	}
	maxGraphCommits = 3 // exactly enough
	if g, err := LoadGraph(d.r, d.id["C"]); err != nil || g.Len() != 3 {
		t.Errorf("at the cap: %v", err)
	}
}

func TestIsAncestorOutsideTheGraph(t *testing.T) {
	d := newDag(t)
	d.add("A", 1)
	d.add("B", 2, "A")
	g, err := LoadGraph(d.r, d.id["A"])
	if err != nil {
		t.Fatal(err)
	}
	if g.IsAncestor(d.id["A"], d.id["B"]) { // B is not in the graph loaded from A
		t.Error("IsAncestor true for a commit outside the graph")
	}
}

// Children come before parents even when a clock makes a parent look newer.
func TestWalkOrderBeatsClockSkew(t *testing.T) {
	d := newDag(t)
	d.add("P", 100) // parent with a "future" time
	d.add("Q", 5, "P")
	d.add("S", 50)
	d.add("M", 60, "Q", "S")
	got := d.walk("M", 0)
	// After M: Q (5) and S (50) are ready; S first. P is only ready after Q.
	if got != "M,S,Q,P" {
		t.Errorf("order = %s; want M,S,Q,P", got)
	}
}

// The case a plain time-ordered queue gets wrong: a parent that is newer than its child AND
// has a second, newer child. A queue that pushes parents when the first child is popped
// lists P before A; the rule "after every child" lists A first.
func TestWalkListsAParentAfterAllItsChildren(t *testing.T) {
	d := newDag(t)
	d.add("P", 100)
	d.add("A", 10, "P")
	d.add("M", 200, "A", "P")
	if got := d.walk("M", 0); got != "M,A,P" {
		t.Errorf("order = %s; want M,A,P (P is a parent of both M and A)", got)
	}
}

func TestAmbiguousListIsShort(t *testing.T) {
	ids := make([]string, 25)
	for i := range ids {
		ids[i] = fmt.Sprintf("%064d", i) // distinct and already sorted
	}
	got := listIDs(ids)
	want := strings.Join(ids[:10], " ") + " ... and 15 more" // the FIRST ten, then the count
	if got != want {
		t.Errorf("listIDs = %q, want %q", got, want)
	}
	if got := listIDs(ids[:3]); strings.Contains(got, "more") {
		t.Errorf("short list was cut: %q", got)
	}
}

func TestWalkDiamondVisitsSharedAncestorOnceAfterBothChildren(t *testing.T) {
	d := newDag(t)
	d.add("R", 1)
	d.add("X", 2, "R")
	d.add("Y", 3, "R")
	d.add("M", 4, "X", "Y")
	if got := d.walk("M", 0); got != "M,Y,X,R" {
		t.Errorf("order = %s; want M,Y,X,R", got)
	}
	if got := d.walk("M", 3); got != "M,Y,X" {
		t.Errorf("limit 3: %s; want M,Y,X", got)
	}
}

func TestWalkEqualTimesBreakTiesByID(t *testing.T) {
	d := newDag(t)
	d.add("R", 1)
	d.add("X", 5, "R")
	d.add("Y", 5, "R")
	d.add("M", 9, "X", "Y")
	want := []string{d.id["X"], d.id["Y"]}
	if want[0] > want[1] {
		want[0], want[1] = want[1], want[0]
	}
	if got := d.walk("M", 0); got != d.names(append([]string{d.id["M"]}, want...))+",R" {
		t.Errorf("order = %s; equal times must go by smaller ID first", got)
	}
}

func TestWalkStopsOnVisitErrorInAMerge(t *testing.T) {
	d := newDag(t)
	d.add("R", 1)
	d.add("X", 2, "R")
	d.add("Y", 3, "R")
	d.add("M", 4, "X", "Y")
	stop := errors.New("stop")
	n := 0
	err := Walk(d.r, d.id["M"], 0, func(string, Commit) error {
		if n++; n == 3 {
			return stop
		}
		return nil
	})
	if err != stop || n != 3 {
		t.Errorf("err = %v after %d visits; want stop after 3", err, n)
	}
}
