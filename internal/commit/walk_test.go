package commit

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/store"
)

// threeCommits makes commits "one", "two", "three" (each changes a file) and returns their IDs
// oldest first.
func threeCommits(t *testing.T) (r string, ids []string) {
	t.Helper()
	r = newRepo(t)
	for i, msg := range []string{"one", "two", "three"} {
		stage(t, r, map[string]string{"f.txt": msg})
		res, err := Do(r, Input{Author: tester, Message: msg, Now: clock.Add(time.Duration(i) * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.ID)
	}
	return r, ids
}

func collect(t *testing.T, r, start string, limit int) (msgs []string, err error) {
	t.Helper()
	err = Walk(r, start, limit, func(id string, c Commit) error {
		msgs = append(msgs, strings.TrimSpace(c.Message))
		return nil
	})
	return msgs, err
}

func TestWalkVisitsNewestFirstIncludingTheStart(t *testing.T) {
	r, ids := threeCommits(t)
	got, err := collect(t, r, ids[2], 0)
	if err != nil || strings.Join(got, ",") != "three,two,one" {
		t.Errorf("Walk = %v, %v; want three,two,one", got, err)
	}
	// Starting in the middle starts there.
	if got, err = collect(t, r, ids[1], 0); err != nil || strings.Join(got, ",") != "two,one" {
		t.Errorf("Walk from the second = %v, %v", got, err)
	}
}

func TestWalkLimit(t *testing.T) {
	r, ids := threeCommits(t)
	for limit, want := range map[int]string{1: "three", 2: "three,two", 3: "three,two,one", 99: "three,two,one"} {
		if got, err := collect(t, r, ids[2], limit); err != nil || strings.Join(got, ",") != want {
			t.Errorf("limit %d: %v, %v; want %s", limit, got, err, want)
		}
	}
}

func TestWalkStopsWhenVisitFailsAndReturnsThatError(t *testing.T) {
	r, ids := threeCommits(t)
	stop := errors.New("stop here")
	calls := 0
	err := Walk(r, ids[2], 0, func(string, Commit) error {
		calls++
		if calls == 2 {
			return stop
		}
		return nil
	})
	if err != stop || calls != 2 {
		t.Errorf("err = %v after %d calls; want the visit error after 2", err, calls)
	}
}

// A missing parent: nothing is visited (the order needs the whole history), and the error
// names the child.
func TestWalkWithAMissingParent(t *testing.T) {
	r, ids := threeCommits(t)
	if err := os.Remove(objectFile(r, ids[0])); err != nil {
		t.Fatal(err)
	}
	got, err := collect(t, r, ids[2], 0)
	if len(got) != 0 {
		t.Errorf("visited %v before the failure, want nothing", got)
	}
	if !errors.Is(err, store.ErrNotFound) || !strings.Contains(err.Error(), ids[1]) {
		t.Errorf("err = %v; want not-found naming the child %s", err, ids[1])
	}
}

func TestWalkWithABlobAsParentOrStart(t *testing.T) {
	r, _ := threeCommits(t)
	blob, err := store.WriteBlob(r, []byte("not a commit"))
	if err != nil {
		t.Fatal(err)
	}
	// Hand-made commit whose parent is a blob (Write would refuse it; the store does not look).
	tip := handMade(t, r, []string{blob}, "child")
	got, err := collect(t, r, tip, 0)
	if !errors.Is(err, store.ErrWrongType) || len(got) != 0 || !strings.Contains(err.Error(), tip) {
		t.Errorf("parent is a blob: visited %v, err = %v; want nothing and ErrWrongType naming the child", got, err)
	}
	if got, err = collect(t, r, blob, 0); !errors.Is(err, store.ErrWrongType) || len(got) != 0 {
		t.Errorf("start is a blob: visited %v, err = %v; want nothing and ErrWrongType", got, err)
	}
	// An error on the start commit is not described as a damaged parent.
	if strings.Contains(err.Error(), "history is damaged") {
		t.Errorf("start-commit error wrongly blames a parent: %v", err)
	}
	missing := strings.Repeat("ab", 32)
	if _, err = collect(t, r, missing, 0); !errors.Is(err, store.ErrNotFound) || strings.Contains(err.Error(), "history is damaged") {
		t.Errorf("missing start commit: err = %v, want a plain not-found", err)
	}
}

// Every parent is followed, each commit is visited once, and children come before parents.
func TestWalkFollowsEveryParentOnce(t *testing.T) {
	r, ids := threeCommits(t)
	side := handMadeAt(t, r, nil, "side root", 1699999999) // older than every commit of threeCommits
	merge := handMade(t, r, []string{ids[2], side}, "merge")
	var parents [][]string
	var msgs []string
	err := Walk(r, merge, 0, func(id string, c Commit) error {
		parents = append(parents, c.Parents)
		msgs = append(msgs, strings.TrimSpace(c.Message))
		return nil
	})
	if err != nil || strings.Join(msgs, ",") != "merge,three,two,one,side root" {
		t.Fatalf("Walk = %v, %v; want merge,three,two,one,side root", msgs, err)
	}
	if len(parents[0]) != 2 || parents[0][1] != side {
		t.Errorf("merge commit parents = %v, want the side commit second", parents[0])
	}
}

func TestWhenUsesTheStoredZone(t *testing.T) {
	for _, tc := range []struct{ zone, want string }{
		{"+0530", "2023-11-15 03:43:20 +0530"},
		{"-0700", "2023-11-14 15:13:20 -0700"},
		{"+0000", "2023-11-14 22:13:20 +0000"},
		{"bogus", "2023-11-14 22:13:20 +0000"}, // never stored by Decode; falls back to UTC
		{"+9999", "2023-11-14 22:13:20 +0000"}, // out of range: UTC, not a +99:99 offset
		{"+-1-3", "2023-11-14 22:13:20 +0000"},
	} {
		c := Commit{Time: 1700000000, Zone: tc.zone}
		if got := c.When().Format("2006-01-02 15:04:05 -0700"); got != tc.want {
			t.Errorf("zone %q: When = %s, want %s", tc.zone, got, tc.want)
		}
	}
}

func handMade(t *testing.T, r string, parents []string, msg string) string {
	t.Helper()
	return handMadeAt(t, r, parents, msg, 1700000000)
}

// handMadeAt writes a commit with the given parents and commit time straight into the store.
func handMadeAt(t *testing.T, r string, parents []string, msg string, when int64) string {
	t.Helper()
	if _, err := store.WriteObject(r, store.KindTree, nil); err != nil {
		t.Fatal(err)
	}
	c := Commit{Tree: emptyTreeID, Parents: parents, Author: tester, Time: when, Zone: "+0000", Message: msg + "\n"}
	body, err := Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.WriteObject(r, store.KindCommit, body)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func objectFile(r, id string) string { return r + "/objects/" + id[:2] + "/" + id[2:] }
