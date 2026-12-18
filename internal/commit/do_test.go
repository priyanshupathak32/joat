package commit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// 1700000000 seconds after 1970, shown in a +0530 zone.
var clock = time.Date(2023, 11, 14, 22, 13, 20, 0, time.UTC).In(time.FixedZone("IST", 5*3600+30*60))

func stage(t *testing.T, r string, files map[string]string) {
	t.Helper()
	ix, err := index.Read(r)
	if err != nil {
		t.Fatal(err)
	}
	for p, content := range files {
		id, err := store.WriteBlob(r, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := ix.Write(r); err != nil {
		t.Fatal(err)
	}
}

func input(msg string) Input { return Input{Author: tester, Message: msg, Now: clock} }

func branchID(t *testing.T, r, name string) string {
	t.Helper()
	id, _, err := refs.Branch(r, name)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestFirstThenSecondCommit(t *testing.T) {
	r := newRepo(t)
	stage(t, r, map[string]string{"a.txt": "one", "dir/b.txt": "two"})
	res1, err := Do(r, input("first\n"))
	if err != nil {
		t.Fatal(err)
	}
	if res1.Branch != "main" || res1.Parent != "" || !store.ValidID(res1.ID) {
		t.Fatalf("result = %+v", res1)
	}
	if got := branchID(t, r, "main"); got != res1.ID {
		t.Errorf("branch = %s, want %s", got, res1.ID)
	}
	c1, err := Read(r, res1.ID)
	if err != nil {
		t.Fatal(err)
	}
	ix, _ := index.Read(r)
	wantTree, err := tree.Build(r, ix)
	if err != nil || c1.Tree != wantTree || len(c1.Parents) != 0 {
		t.Errorf("commit 1 = %+v; want tree %s and no parents (%v)", c1, wantTree, err)
	}
	if c1.Author != tester || c1.Time != 1700000000 || c1.Zone != "+0530" || c1.Message != "first\n" {
		t.Errorf("commit 1 fields = %+v", c1)
	}

	stage(t, r, map[string]string{"a.txt": "one, edited"})
	res2, err := Do(r, input("second"))
	if err != nil {
		t.Fatal(err)
	}
	if res2.Parent != res1.ID || res2.ID == res1.ID {
		t.Errorf("second result = %+v, want parent %s", res2, res1.ID)
	}
	c2, _ := Read(r, res2.ID)
	if len(c2.Parents) != 1 || c2.Parents[0] != res1.ID || c2.Tree == c1.Tree {
		t.Errorf("commit 2 = %+v", c2)
	}
	if got := branchID(t, r, "main"); got != res2.ID {
		t.Errorf("branch = %s, want %s", got, res2.ID)
	}
}

func TestNothingToCommitWritesNothing(t *testing.T) {
	r := newRepo(t)
	// First commit with an empty index: refused, and not even the empty tree is stored.
	if _, err := Do(r, input("m")); !errors.Is(err, ErrNothingToCommit) {
		t.Fatalf("empty index: err = %v, want ErrNothingToCommit", err)
	}
	if n := countObjects(t, r); n != 0 {
		t.Errorf("%d objects stored by a refused first commit", n)
	}
	stage(t, r, map[string]string{"a.txt": "one"})
	res, err := Do(r, input("first"))
	if err != nil {
		t.Fatal(err)
	}
	n := countObjects(t, r)
	if _, err := Do(r, input("again")); !errors.Is(err, ErrNothingToCommit) {
		t.Errorf("unchanged index: err = %v, want ErrNothingToCommit", err)
	}
	if countObjects(t, r) != n || branchID(t, r, "main") != res.ID {
		t.Error("a refused second commit changed the store or the branch")
	}
}

func TestInvalidInputWritesNothing(t *testing.T) {
	r := newRepo(t)
	stage(t, r, map[string]string{"a.txt": "one"})
	n := countObjects(t, r) // the blob
	old := time.Date(1960, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, in := range map[string]Input{
		"empty message": {Author: tester, Message: "  \n", Now: clock},
		"bad author":    {Author: Identity{Name: "x\ny", Email: "a@b"}, Message: "m", Now: clock},
		"no email":      {Author: Identity{Name: "x"}, Message: "m", Now: clock},
		"before 1970":   {Author: tester, Message: "m", Now: old},
	} {
		if _, err := Do(r, in); err == nil {
			t.Errorf("%s: Do succeeded", name)
		}
	}
	if got := countObjects(t, r); got != n {
		t.Errorf("objects %d -> %d: a refused commit stored something", n, got)
	}
	if _, found, _ := refs.Branch(r, "main"); found {
		t.Error("a refused commit created the branch")
	}
}

func TestHeadVariants(t *testing.T) {
	t.Run("missing HEAD means main", func(t *testing.T) {
		r := newRepo(t)
		os.Remove(filepath.Join(r, "HEAD"))
		stage(t, r, map[string]string{"a": "1"})
		res, err := Do(r, input("m"))
		if err != nil || res.Branch != "main" {
			t.Errorf("%+v, %v", res, err)
		}
	})
	t.Run("another branch name", func(t *testing.T) {
		r := newRepo(t)
		os.WriteFile(filepath.Join(r, "HEAD"), []byte("ref: refs/heads/dev\n"), 0o644)
		stage(t, r, map[string]string{"a": "1"})
		res, err := Do(r, input("m"))
		if err != nil || res.Branch != "dev" || branchID(t, r, "dev") != res.ID {
			t.Errorf("%+v, %v", res, err)
		}
		if _, found, _ := refs.Branch(r, "main"); found {
			t.Error("main was created")
		}
	})
	t.Run("detached HEAD is refused before anything is written", func(t *testing.T) {
		r := newRepo(t)
		os.WriteFile(filepath.Join(r, "HEAD"), []byte(strings.Repeat("a", 64)+"\n"), 0o644)
		stage(t, r, map[string]string{"a": "1"})
		n := countObjects(t, r)
		if _, err := Do(r, input("m")); err == nil || !strings.Contains(err.Error(), "detached") {
			t.Errorf("err = %v", err)
		}
		if countObjects(t, r) != n {
			t.Error("objects were written")
		}
	})
	t.Run("a branch that points at a blob is refused", func(t *testing.T) {
		r := newRepo(t)
		blob, _ := store.WriteBlob(r, []byte("x"))
		if err := refs.Update(r, "main", "", blob); err != nil {
			t.Fatal(err)
		}
		stage(t, r, map[string]string{"a": "1"})
		if _, err := Do(r, input("m")); !errors.Is(err, store.ErrWrongType) {
			t.Errorf("err = %v, want ErrWrongType", err)
		}
		if branchID(t, r, "main") != blob {
			t.Error("the branch was moved")
		}
	})
}

// Crash points. A commit object written before the branch moves is unreferenced and
// harmless: the branch is untouched and a retry works.
func TestStaleLockLeavesAnUnreferencedCommitAndATellingError(t *testing.T) {
	r := newRepo(t)
	stage(t, r, map[string]string{"a": "1"})
	first, err := Do(r, input("first"))
	if err != nil {
		t.Fatal(err)
	}
	stage(t, r, map[string]string{"a": "2"})
	lock := filepath.Join(r, "refs", "heads", "main.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil { // a crash left this behind
		t.Fatal(err)
	}
	n := countObjects(t, r)
	_, err = Do(r, input("second"))
	if !errors.Is(err, refs.ErrLocked) || !strings.Contains(err.Error(), lock) {
		t.Fatalf("err = %v, want ErrLocked naming %s", err, lock)
	}
	if branchID(t, r, "main") != first.ID {
		t.Error("the branch moved despite the lock")
	}
	if countObjects(t, r) <= n {
		t.Error("expected the unreferenced commit (and its trees) to be in the store")
	}
	// Following the advice (delete the lock) makes the retry succeed.
	os.Remove(lock)
	res, err := Do(r, input("second"))
	if err != nil || res.Parent != first.ID {
		t.Errorf("retry = %+v, %v", res, err)
	}
}

// N commits built on the same parent at once: exactly one moves the branch, the rest are
// refused (moved, locked, or, if they started after the winner finished, "nothing to
// commit" because the index now equals the new commit), and the history is a straight line.
func TestConcurrentCommitsExactlyOneWins(t *testing.T) {
	r := newRepo(t)
	stage(t, r, map[string]string{"a": "1"})
	first, err := Do(r, input("first"))
	if err != nil {
		t.Fatal(err)
	}
	stage(t, r, map[string]string{"a": "2"})
	const workers = 8
	results := make([]Result, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = Do(r, input("commit "+string(rune('A'+i))))
		}()
	}
	wg.Wait()
	winner := -1
	for i, err := range errs {
		switch {
		case err == nil:
			if winner >= 0 {
				t.Fatalf("two commits both succeeded: %d and %d", winner, i)
			}
			winner = i
		case !errors.Is(err, refs.ErrMoved) && !errors.Is(err, refs.ErrLocked) && !errors.Is(err, ErrNothingToCommit):
			t.Errorf("worker %d: unexpected error %v", i, err)
		}
	}
	if winner < 0 {
		t.Fatal("no commit succeeded")
	}
	head := branchID(t, r, "main")
	if head != results[winner].ID {
		t.Errorf("branch = %s, want the winner's %s", head, results[winner].ID)
	}
	c, err := Read(r, head)
	if err != nil || len(c.Parents) != 1 || c.Parents[0] != first.ID {
		t.Errorf("winner = %+v, %v; want parent %s (no commit lost, none stacked wrongly)", c, err, first.ID)
	}
}

// The size limit is on the stored form, so the whole commit path agrees with
// NormalizeMessage at the boundary (no half-way refusal after trees were written).
func TestMessageSizeBoundaryThroughDo(t *testing.T) {
	r := newRepo(t)
	stage(t, r, map[string]string{"a": "1"})
	n := countObjects(t, r)
	if _, err := Do(r, input(strings.Repeat("x", 64*1024))); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Fatalf("err = %v, want the length refusal", err)
	}
	if countObjects(t, r) != n {
		t.Error("an over-long message was refused only after trees were written")
	}
	if _, err := Do(r, input(strings.Repeat("x", 64*1024-1))); err != nil {
		t.Errorf("a message that stores at exactly 64 KiB was refused: %v", err)
	}
}

func TestWindowsLineBreaksAreStoredAsLF(t *testing.T) {
	r := newRepo(t)
	stage(t, r, map[string]string{"a": "1"})
	res, err := Do(r, input("subject\r\n\r\nbody line\r\r\nlast\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Read(r, res.ID)
	if err != nil || c.Message != "subject\n\nbody line\nlast\n" || res.Message != c.Message {
		t.Errorf("stored %q, result %q, %v", c.Message, res.Message, err)
	}
}
