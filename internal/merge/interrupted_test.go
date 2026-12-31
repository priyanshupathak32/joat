package merge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/crashtest"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/operation"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
)

func mergeFeature(dir string) func() error {
	return func() error { _, err := Merge(dir, "feature", opts("")); return err }
}

func abortMerge(dir string) func() error {
	return func() error { _, err := Abort(dir, ignore); return err }
}

func recorded(dir string) bool { return exists(dir, ".joat/OPERATION") }

// withoutCommits is a project whose current branch has no commits yet; feature has one.
func withoutCommits(t *testing.T) string {
	t.Helper()
	dir := project(t)
	put(t, dir, "a", "a")
	put(t, dir, "d/b", "b")
	if err := refs.SetHead(rd(dir), "feature"); err != nil {
		t.Fatal(err)
	}
	save(t, dir, "one", ".")
	if err := errors.Join(os.Remove(filepath.Join(dir, "a")), os.RemoveAll(filepath.Join(dir, "d")),
		index.New().Write(rd(dir)), refs.SetHead(rd(dir), "main")); err != nil {
		t.Fatal(err)
	}
	return dir
}

// forkedByHand is like fork, but theirs is the whole snapshot of feature, so that it can also
// delete files and spell names differently.
func forkedByHand(t *testing.T, base, ours, theirs files) string {
	t.Helper()
	dir := fork(t, base, ours, files{"placeholder": "fork needs a change; theirs drops it again"})
	ix := index.New()
	for p, content := range theirs {
		id, err := store.WriteBlob(rd(dir), []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	old, err := index.Read(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(refs.SetHead(rd(dir), "feature"), ix.Write(rd(dir))); err != nil {
		t.Fatal(err)
	}
	if _, err := commitMerge(dir, "theirs"); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(refs.SetHead(rd(dir), "main"), old.Write(rd(dir))); err != nil {
		t.Fatal(err)
	}
	return dir
}

var interrupted = map[string]func(t *testing.T) string{
	"fast-forward":                        ahead,
	"fast-forward, nothing committed yet": withoutCommits,
	"merge commit": func(t *testing.T) string {
		return forkedByHand(t,
			files{"f": lines, "gone": "g", "x": "file", "keep": "k"},
			files{"f": "ONE\n2\n3\n4\n5\n", "ours": "o"},
			files{"f": "1\n2\n3\n4\nFIVE\n", "x/in": "now a folder", "keep": "k", "new/n": "n"})
	},
	"merge commit, names in another case": func(t *testing.T) string {
		return forkedByHand(t,
			files{"Docs/a": "a", "README": "r", "f": "1"},
			files{"ours": "o"},
			files{"docs/a": "a", "docs/new": "n", "readme": "r2", "f": "2"})
	},
}

// A merge without conflicts that ends before any of its changes can be undone, and then made
// again; so can the undo itself (ADR 0036).
func TestAbortAfterACrashAtEveryChangeOfAMerge(t *testing.T) {
	for name, build := range interrupted {
		t.Run(name, func(t *testing.T) {
			base := build(t)
			put(t, base, "mine.txt", "untracked")
			before := crashtest.State(t, base)
			done := crashtest.Clone(t, base)
			if err := mergeFeature(done)(); err != nil {
				t.Fatal(err)
			}
			after := crashtest.State(t, done)
			if recorded(done) || after == before {
				t.Fatalf("a complete merge left its record, or did nothing:\n%s", after)
			}
			undone, complete := 0, 0
			for n := 1; ; n++ {
				dir := crashtest.Clone(t, base)
				crashed, err := crashtest.At(&checkout.BeforeChange, n, mergeFeature(dir))
				if !crashed {
					if err != nil {
						t.Fatal(err)
					}
					break
				}
				now := crashtest.State(t, dir)
				if exists(dir, ".joat/MERGE_STATE") {
					t.Errorf("change %d: a merge without conflicts wrote MERGE_STATE", n)
				}
				if !recorded(dir) {
					if n != 1 || now != before {
						t.Fatalf("change %d: no record, or something changed without one", n)
					}
					continue
				}
				if now == after { // only the record is left
					if err := abortMerge(dir)(); !errors.Is(err, ErrNoMerge) || recorded(dir) || crashtest.State(t, dir) != after {
						t.Errorf("change %d: the merge was complete, but Abort = %v", n, err)
					}
					complete++
					continue
				}
				if err := checkout.CheckUnfinished(rd(dir)); !errors.Is(err, checkout.ErrUnfinished) || !strings.Contains(err.Error(), "joat merge --abort") {
					t.Errorf("change %d: CheckUnfinished = %v", n, err)
				}
				if _, err := checkout.Abort(dir, operation.Checkout); !errors.Is(err, checkout.ErrUnfinished) || crashtest.State(t, dir) != now {
					t.Errorf("change %d: checkout --abort on a merge: %v", n, err)
				}
				// End the undo at a different change each time, then run it again.
				if _, err := crashtest.At(&checkout.BeforeChange, 1+n%4, abortMerge(dir)); err != nil {
					t.Fatalf("change %d: %v\n%s", n, err, now)
				}
				if recorded(dir) {
					res, err := Abort(dir, ignore)
					if err != nil {
						t.Fatalf("change %d, second undo: %v", n, err)
					}
					if res.Branch != "feature" || res.Current != "main" {
						t.Errorf("result = %+v", res)
					}
				}
				if got := crashtest.State(t, dir); got != before || recorded(dir) {
					t.Fatalf("change %d: after the undo\n%s\nwant\n%s", n, got, before)
				}
				if err := mergeFeature(dir)(); err != nil || crashtest.State(t, dir) != after {
					t.Errorf("change %d: the merge after the undo: %v\n%s", n, err, crashtest.State(t, dir))
				}
				undone++
			}
			if undone < 5 || complete != 1 {
				t.Errorf("undone %d times, complete %d times: the test does not reach what it should", undone, complete)
			}
		})
	}
}

// Unlike after conflicts, an edit is not expected here and must not be discarded.
func TestAbortOfAnInterruptedMergeKeepsEdits(t *testing.T) {
	dir := ahead(t)
	if crashed, err := crashtest.At(&checkout.BeforeChange, 3, mergeFeature(dir)); !crashed {
		t.Fatal(err)
	}
	put(t, dir, "a.txt", "edited")
	before := crashtest.State(t, dir)
	if err := abortMerge(dir)(); !errors.Is(err, checkout.ErrEdited) || !strings.Contains(err.Error(), "joat merge --abort") {
		t.Errorf("err = %v, want ErrEdited", err)
	}
	if crashtest.State(t, dir) != before || !recorded(dir) {
		t.Error("a refused undo changed something")
	}
}

// The branch cannot move at the very end: the merge puts everything back at once.
func TestMergeWhoseBranchCannotMoveIsPutBack(t *testing.T) {
	for _, name := range []string{"fast-forward", "merge commit"} {
		dir := interrupted[name](t)
		before := crashtest.State(t, dir)
		lock := filepath.Join(rd(dir), "refs", "heads", "main.lock")
		old := checkout.BeforeChange
		checkout.BeforeChange = func() { // after the check for a stale lock
			if err := os.WriteFile(lock, nil, 0o644); err != nil {
				t.Error(err)
			}
		}
		err := mergeFeature(dir)()
		checkout.BeforeChange = old
		if !errors.Is(err, refs.ErrLocked) || !strings.Contains(err.Error(), "the merge failed; files, index and branch are as before") || recorded(dir) {
			t.Fatalf("%s: err = %v, record: %v", name, err, recorded(dir))
		}
		if err := os.Remove(lock); err != nil {
			t.Fatal(err)
		}
		if got := crashtest.State(t, dir); got != before {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, before)
		}
	}
}

// The automatic undo of a merge fails in the middle of its work: the record stays, both
// reasons are given, and joat merge --abort finishes the undo.
func TestMergeWhoseUndoFailsPartWay(t *testing.T) {
	dir := ahead(t)
	before := crashtest.State(t, dir)
	lock := filepath.Join(rd(dir), "refs", "heads", "main.lock")
	folder := filepath.Join(dir, "new", "deep")
	old := checkout.BeforeChange
	checkout.BeforeChange = func() {
		if err := os.WriteFile(lock, nil, 0o644); err != nil { // the branch cannot move
			t.Error(err)
		}
		ix, err := index.Read(rd(dir))
		if err != nil {
			t.Error(err)
			return
		}
		// Once the merge has written the index, an empty folder means that the undo is about to
		// remove it.
		_, written := ix.Get("new/deep/c.txt")
		if entries, err := os.ReadDir(folder); written && err == nil && len(entries) == 0 {
			put(t, dir, "new/deep/late", "mine")
		}
	}
	err := mergeFeature(dir)()
	checkout.BeforeChange = old
	if !errors.Is(err, refs.ErrLocked) || !strings.Contains(err.Error(), "putting everything back failed too") || !strings.Contains(err.Error(), "run joat merge --abort") || !recorded(dir) {
		t.Fatalf("err = %v, record: %v", err, recorded(dir))
	}
	if got := read(t, dir, "new/deep/late"); got != "mine" {
		t.Errorf("late = %q", got)
	}
	if err := errors.Join(os.Remove(filepath.Join(folder, "late")), os.Remove(lock), abortMerge(dir)()); err != nil {
		t.Fatal(err)
	}
	if got := crashtest.State(t, dir); got != before {
		t.Errorf("got\n%s\nwant\n%s", got, before)
	}
}

// After conflicts the merge has only its own record, and Abort still follows its own rules.
func TestAMergeWithConflictsHasOneRecord(t *testing.T) {
	dir := stopped(t)
	if recorded(dir) || !exists(dir, repo.DirName+"/MERGE_STATE") {
		t.Fatal("a merge with conflicts must have MERGE_STATE only")
	}
	if _, err := checkout.Abort(dir, operation.Checkout); !errors.Is(err, checkout.ErrNothingToAbort) || !strings.Contains(err.Error(), "joat merge --abort") {
		t.Errorf("checkout --abort: %v, want the right command", err)
	}
	put(t, dir, "f", "an edit, which is discarded")
	if err := abortMerge(dir)(); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "f"); got != "1\n2\nours\n4\n5\n" {
		t.Errorf("f = %q", got)
	}
}

// Something that ignores the operation lock moves the branch at the last moment: the merge
// cannot know what to go back to, and says how to go on.
func TestMergeWhoseBranchWasMovedMeanwhile(t *testing.T) {
	dir := interrupted["merge commit"](t)
	other := tip(t, dir, "feature")
	old := checkout.BeforeChange
	checkout.BeforeChange = func() {
		if err := os.WriteFile(filepath.Join(rd(dir), "refs", "heads", "main"), []byte(other+"\n"), 0o644); err != nil {
			t.Error(err)
		}
	}
	err := mergeFeature(dir)()
	checkout.BeforeChange = old
	for _, want := range []error{refs.ErrMoved, checkout.ErrUnclear} {
		if !errors.Is(err, want) || !strings.Contains(err.Error(), "OPERATION") {
			t.Errorf("err = %v, want %v and the way out", err, want)
		}
	}
	if err == nil || strings.Contains(err.Error(), "again") || !strings.Contains(err.Error(), "hold the merged files") {
		t.Errorf("err = %v; running the merge again would be refused", err)
	}
}
