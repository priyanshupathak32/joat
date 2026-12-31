package checkout

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/operation"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/store"
)

// crash is what a test panics with to end a command between two changes to the disk. Like the
// end of a process, it skips the command's own error handling.
type crash struct{}

// crashAt runs f and ends it before its n-th change to the disk, counted from 1. It reports
// whether f got that far; if not, f ran to its end and err is its result.
func crashAt(t *testing.T, n int, f func() error) (crashed bool, err error) {
	t.Helper()
	old := beforeChange
	defer func() {
		beforeChange = old
		if r := recover(); r != nil {
			if _, ok := r.(crash); !ok {
				panic(r)
			}
			crashed = true
		}
	}()
	beforeChange = func() {
		if n--; n == 0 {
			panic(crash{})
		}
	}
	return false, f()
}

// state describes everything that an undo must bring back: files with their content, folders,
// the spelling of both, the index entries, HEAD and the branches.
func state(t *testing.T, dir string) string {
	t.Helper()
	var sb strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p == rd(dir) {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(dir, p)
		fmt.Fprintf(&sb, "%s %v", filepath.ToSlash(rel), d.Type())
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			fmt.Fprintf(&sb, " %q", b)
		}
		sb.WriteString("\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ix, err := index.Read(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	head, err := refs.Head(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&sb, "index %v\nHEAD %s\n", ix.Entries(), head)
	branches, err := refs.List(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range branches {
		id, _, err := refs.Branch(rd(dir), b)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&sb, "branch %s %s\n", b, id)
	}
	return sb.String()
}

// clone copies a project, so that one that is slow to build can be used many times.
func clone(t *testing.T, dir string) string {
	t.Helper()
	to := filepath.Join(t.TempDir(), "p")
	if err := os.CopyFS(to, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	return to
}

func unfinished(dir string) bool {
	_, err := os.Lstat(operation.Path(rd(dir)))
	return err == nil
}

type content = map[string]string

// changes are pairs of snapshots that between them need every kind of change.
var changes = []struct {
	name     string
	old, new content // old nil: a branch without commits
}{
	{"changed, new and deleted files", content{"a": "a1", "gone/x/y": "y", "keep": "k", "same": "s"},
		content{"a": "a2", "new/deep/z": "z", "keep": "k", "same": "s", "keep2": "k"}},
	{"a file becomes a folder", content{"a": "file", "b": "b1"}, content{"a/b/c": "in", "a/d": "file", "b": "b2"}},
	{"a folder becomes a file", content{"a/b/c": "in", "a/d": "d", "b": "b1"}, content{"a": "file", "b": "b2"}},
	{"a renamed file", content{"x/old": "moved", "z": "z1"}, content{"y/new": "moved", "z": "z2"}},
	{"names that differ only in case", content{"README": "same", "Notes": "n1", "z": "z1"},
		content{"readme": "same", "notes": "n2", "z": "z2"}},
	{"a folder that differs only in case", content{"Docs/a": "a1", "Docs/Sub/b": "b"},
		content{"docs/a": "a1", "docs/sub/b": "b2", "docs/c": "new"}},
	{"a folder in another case with only new files", content{"Docs/a": "a1", "z": "z"}, content{"docs/c": "new", "z": "z"}},
	{"folders that differ only in Unicode form", content{"caf\u00e9/a": "a", "z": "z1"}, content{"cafe\u0301/b": "b", "z": "z2"}},
	{"a branch without commits", nil, content{"a": "a", "d/b": "b"}},
}

// changeProject builds a project on branch main with the old files, and branch dev with the
// new ones.
func changeProject(t *testing.T, old, new content) string {
	t.Helper()
	dir := project(t)
	if old == nil {
		// main has no commits: commit on dev first, then go back by hand.
		if err := refs.SetHead(rd(dir), "dev"); err != nil {
			t.Fatal(err)
		}
		for p, c := range new {
			put(t, dir, p, c)
		}
		save(t, dir, "new", ".")
		for p := range new {
			os.RemoveAll(filepath.Join(dir, strings.Split(p, "/")[0]))
		}
		if err := errors.Join(index.New().Write(rd(dir)), refs.SetHead(rd(dir), "main")); err != nil {
			t.Fatal(err)
		}
	} else {
		for p, c := range old {
			put(t, dir, p, c)
		}
		save(t, dir, "old", ".")
		saveOn(t, dir, "dev", new)
	}
	put(t, dir, "mine.txt", "untracked") // must survive everything
	return dir
}

func toDev(dir string) func() error {
	return func() error { _, err := Switch(dir, "dev"); return err }
}

func abort(dir string) func() error {
	return func() error { _, err := Abort(dir); return err }
}

// A checkout that ends before any of its changes can be undone, and then run again.
func TestAbortAfterACrashAtEveryChange(t *testing.T) {
	for _, c := range changes {
		t.Run(c.name, func(t *testing.T) {
			base := changeProject(t, c.old, c.new)
			before := state(t, base)
			done := clone(t, base)
			if err := toDev(done)(); err != nil {
				t.Fatal(err)
			}
			after := state(t, done)
			if unfinished(done) {
				t.Fatal("a complete checkout left its record")
			}
			undone, complete := 0, 0
			for n := 1; ; n++ {
				dir := clone(t, base)
				crashed, err := crashAt(t, n, toDev(dir))
				if !crashed {
					if err != nil {
						t.Fatal(err)
					}
					break
				}
				if !unfinished(dir) {
					if n != 1 || state(t, dir) != before { // only the record comes first
						t.Fatalf("change %d: no record, or something changed without one", n)
					}
					continue
				}
				if state(t, dir) == after {
					// Everything is done except deleting the record.
					if err := CheckUnfinished(rd(dir)); err != nil || unfinished(dir) || state(t, dir) != after {
						t.Errorf("change %d: complete, but CheckUnfinished = %v", n, err)
					}
					complete++
					continue
				}
				if err := CheckUnfinished(rd(dir)); !errors.Is(err, ErrUnfinished) {
					t.Errorf("change %d: CheckUnfinished = %v", n, err)
				}
				if err := abort(dir)(); err != nil {
					t.Fatalf("change %d: %v\n%s", n, err, state(t, dir))
				}
				if got := state(t, dir); got != before {
					t.Fatalf("change %d: after the undo\n%s\nwant\n%s", n, got, before)
				}
				if unfinished(dir) {
					t.Errorf("change %d: the undo left the record", n)
				}
				if err := toDev(dir)(); err != nil || state(t, dir) != after {
					t.Errorf("change %d: the checkout after the undo: %v\n%s", n, err, state(t, dir))
				}
				undone++
			}
			if undone < 5 || complete != 1 {
				t.Errorf("undone %d times, complete %d times: the test does not reach what it should", undone, complete)
			}
		})
	}
}

// The undo can end before any of its changes too. It is tried on a checkout that stopped half
// way, and on one that had only HEAD left to move, which gives the undo the most to do.
func TestAbortCanBeInterruptedAndRunAgain(t *testing.T) {
	for _, c := range changes {
		t.Run(c.name, func(t *testing.T) {
			base := changeProject(t, c.old, c.new)
			before := state(t, base)
			reruns := 0
			total := 0
			old := beforeChange
			beforeChange = func() { total++ }
			err := toDev(clone(t, base))()
			beforeChange = old
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range []int{total / 2, total - 1} { // the last two changes: HEAD, the record
				stopped := clone(t, base)
				if crashed, err := crashAt(t, n, toDev(stopped)); !crashed {
					t.Fatalf("change %d was not reached: %v", n, err)
				}
				if rec, complete, err := Unfinished(rd(stopped)); err != nil || rec == nil || complete {
					t.Fatalf("change %d: not an unfinished checkout: %v", n, err)
				}
				for m := 1; ; m++ {
					dir := clone(t, stopped)
					crashed, err := crashAt(t, m, abort(dir))
					if err != nil {
						t.Fatal(err)
					}
					if crashed {
						if err := abort(dir)(); err != nil {
							t.Fatalf("checkout change %d, undo change %d: %v\n%s", n, m, err, state(t, dir))
						}
						reruns++
					}
					if got := state(t, dir); got != before || unfinished(dir) {
						t.Fatalf("checkout change %d, undo change %d: got\n%s\nwant\n%s", n, m, got, before)
					}
					if !crashed {
						break
					}
				}
			}
			if reruns < 4 {
				t.Errorf("only %d undos were interrupted", reruns)
			}
		})
	}
}

// halfWay is a project in which a checkout has done everything except move HEAD.
func halfWay(t *testing.T, old, new content) string {
	t.Helper()
	base := changeProject(t, old, new)
	for n := 2; ; n++ {
		dir := clone(t, base)
		crashed, err := crashAt(t, n, toDev(dir))
		if !crashed {
			t.Fatalf("the checkout ended first: %v", err)
		}
		if ix, err := index.Read(rd(dir)); err != nil {
			t.Fatal(err)
		} else if len(ix.Entries()) == len(new) && slices.ContainsFunc(ix.Entries(), func(e index.Entry) bool {
			return e.Path == "marker"
		}) {
			return dir
		}
	}
}

func TestAbortNeverLosesWhatThePersonDid(t *testing.T) {
	old := content{"changed": "c1", "gone": "g", "file": "f", "dir/x": "x"}
	new := content{"changed": "c2", "new/n": "n", "file/in": "i", "dir": "now a file", "marker": "m"}
	outside := t.TempDir()
	put(t, outside, "n", "outside")
	base := halfWay(t, old, new)
	for name, tc := range map[string]struct {
		edit  func(dir string) error
		names string // what the refusal must name
	}{
		"edited, exists in both":        {func(dir string) error { put(t, dir, "changed", "edited"); return nil }, "changed"},
		"edited, only new":              {func(dir string) error { put(t, dir, "new/n", "edited"); return nil }, "new/n"},
		"written where one was deleted": {func(dir string) error { put(t, dir, "gone", "mine"); return nil }, "gone"},
		"a file in a folder that goes":  {func(dir string) error { put(t, dir, "file/mine", "mine"); return nil }, "file/mine"},
		"a folder in a folder that goes": {func(dir string) error { return os.Mkdir(filepath.Join(dir, "file", "sub"), 0o755) },
			"file/sub"},
		"a folder in the place of a changed file": {func(dir string) error {
			return errors.Join(os.Remove(filepath.Join(dir, "changed")), os.Mkdir(filepath.Join(dir, "changed"), 0o755))
		}, "changed"},
		"a folder in the place of a new file": {func(dir string) error {
			return errors.Join(os.Remove(filepath.Join(dir, "file", "in")), os.Mkdir(filepath.Join(dir, "file", "in"), 0o755))
		}, "file/in"},
		"a changed file that must become a folder": {func(dir string) error { put(t, dir, "dir", "edited"); return nil }, "dir"},
		"someone else's temp file": {func(dir string) error { put(t, dir, "file/.joat-tmp-123", "mine"); return nil },
			"file/.joat-tmp-123"},
		"a link in the place of a folder": {func(dir string) error {
			if err := os.RemoveAll(filepath.Join(dir, "new")); err != nil {
				return err
			}
			return os.Symlink(outside, filepath.Join(dir, "new"))
		}, "new"},
		"a junction in the place of a folder": {func(dir string) error {
			if err := os.RemoveAll(filepath.Join(dir, "new")); err != nil {
				return err
			}
			if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(dir, "new"), outside).CombinedOutput(); err != nil {
				return fmt.Errorf("no junctions, which only Windows has: %w: %s", err, out)
			}
			return nil
		}, "new"},
		"a link in the place of a file": {func(dir string) error {
			return errors.Join(os.Remove(filepath.Join(dir, "changed")), os.Symlink(filepath.Join(outside, "n"), filepath.Join(dir, "changed")))
		}, "changed"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := clone(t, base)
			if err := tc.edit(dir); err != nil {
				if strings.Contains(name, "link") || strings.Contains(name, "junction") && runtime.GOOS != "windows" {
					t.Skipf("no links here: %v", err)
				}
				t.Fatal(err)
			}
			before := state(t, dir)
			if err := abort(dir)(); !errors.Is(err, ErrEdited) || !strings.Contains(err.Error(), `("`+tc.names+`")`) {
				t.Fatalf("err = %v, want ErrEdited naming only %s", err, tc.names)
			}
			if state(t, dir) != before || !unfinished(dir) {
				t.Error("a refused undo changed something")
			}
			if read(t, outside, "n") != "outside" {
				t.Error("the undo wrote through a link")
			}
			// Moving it away is the way out.
			if err := os.RemoveAll(filepath.Join(dir, filepath.FromSlash(tc.names))); err != nil {
				t.Fatal(err)
			}
			if err := abort(dir)(); err != nil {
				t.Fatal(err)
			}
			for p, want := range old {
				if got := read(t, dir, p); got != want {
					t.Errorf("%s = %q, want %q", p, got, want)
				}
			}
		})
	}
}

// Files that the person deleted meanwhile come back; unrelated work stays as it is.
func TestAbortWithDeletedAndUnrelatedFiles(t *testing.T) {
	dir := halfWay(t, content{"a": "1", "b": "b", "keep": "k"}, content{"a": "2", "marker": "m", "keep": "k"})
	if err := errors.Join(os.Remove(filepath.Join(dir, "a")), os.Remove(filepath.Join(dir, "marker"))); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "keep", "edited")            // tracked, the same in both commits
	put(t, dir, ".joat-tmp-other", "a file") // not of this checkout
	if err := abort(dir)(); err != nil {
		t.Fatal(err)
	}
	for p, want := range (content{"a": "1", "b": "b", "keep": "edited", "mine.txt": "untracked", ".joat-tmp-other": "a file"}) {
		if got := read(t, dir, p); got != want {
			t.Errorf("%s = %q, want %q", p, got, want)
		}
	}
}

func TestAbortRefusesIfAnOldVersionIsUnreadable(t *testing.T) {
	dir := halfWay(t, content{"a": "1"}, content{"a": "2", "marker": "m"})
	if err := os.Remove(objectFile(dir, store.HashBlob([]byte("1")))); err != nil {
		t.Fatal(err)
	}
	before := state(t, dir)
	if err := abort(dir)(); !errors.Is(err, store.ErrNotFound) || state(t, dir) != before || !unfinished(dir) {
		t.Errorf("err = %v; or something changed", err)
	}
}

// The new version is deleted by the undo, so it must not be the last copy either.
func TestAbortKeepsTheLastReadableCopy(t *testing.T) {
	base := halfWay(t, content{"a": "1", "b": "b"}, content{"a": "2", "only-new": "n", "marker": "m"})
	for p, c := range map[string]string{"a": "2", "only-new": "n"} {
		dir := clone(t, base)
		if err := os.Remove(objectFile(dir, store.HashBlob([]byte(c)))); err != nil {
			t.Fatal(err)
		}
		before := state(t, dir)
		if err := abort(dir)(); !errors.Is(err, ErrLastCopy) || !strings.Contains(err.Error(), `("`+p+`")`) || state(t, dir) != before {
			t.Errorf("%s: err = %v; or something changed", p, err)
		}
		if err := os.Remove(filepath.Join(dir, p)); err != nil {
			t.Fatal(err)
		}
		if err := abort(dir)(); err != nil {
			t.Errorf("%s: after moving it away: %v", p, err)
		}
	}
}

func TestAbortWithADamagedTarget(t *testing.T) {
	dir := halfWay(t, content{"a": "1"}, content{"a": "2", "marker": "m"})
	if err := os.Remove(objectFile(dir, tipOf(t, dir, "dev"))); err != nil {
		t.Fatal(err)
	}
	before := state(t, dir)
	if err := abort(dir)(); err == nil || !strings.Contains(err.Error(), "nothing was undone; deleting") || state(t, dir) != before {
		t.Errorf("err = %v, want the way out; or something changed", err)
	}
}

// If a folder cannot be renamed, those already renamed are put back and the record goes; if
// that fails too, the record stays, because something has changed.
func TestRecordAfterAFailedFolderRename(t *testing.T) {
	base := changeProject(t, content{"Aa/x": "x", "Bb/y": "y"}, content{"aa/x": "x2", "bb/y": "y2"})
	if !ignoresCase(t, base) {
		t.Skip("folders are renamed only where case is ignored")
	}
	for _, stuck := range []bool{false, true} {
		dir := clone(t, base)
		before := state(t, dir)
		away := func(name string) {
			if err := os.Rename(filepath.Join(dir, name), filepath.Join(dir, "away-"+name)); err != nil {
				t.Fatal(err)
			}
		}
		back := func(name string) {
			if err := os.Rename(filepath.Join(dir, "away-"+name), filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
		n, old := 0, beforeChange
		beforeChange = func() {
			if n++; n == 3 { // 1: the record, 2: Aa, 3: Bb
				away("Bb")
				if stuck {
					away("aa")
				}
			}
		}
		err := toDev(dir)()
		beforeChange = old
		if err == nil || errors.Is(err, errLeftRenamed) != stuck || unfinished(dir) != stuck {
			t.Fatalf("stuck %v: err = %v, record: %v", stuck, err, unfinished(dir))
		}
		back("Bb")
		if stuck {
			back("aa")
			if err := abort(dir)(); err != nil {
				t.Fatal(err)
			}
		}
		if got := state(t, dir); got != before {
			t.Errorf("stuck %v: got\n%s\nwant\n%s", stuck, got, before)
		}
	}
}

func TestAbortWithNothingToUndo(t *testing.T) {
	dir := twoBranches(t)
	if err := abort(dir)(); !errors.Is(err, ErrNothingToAbort) {
		t.Errorf("no record: %v", err)
	}
	// A record whose checkout was complete.
	rec := operation.Record{Command: operation.Checkout, Branch: "dev", Target: "main",
		Commit: tipOf(t, dir, "dev"), TargetCommit: tipOf(t, dir, "main"), Token: operation.NewToken()}
	if err := rec.Write(rd(dir)); err != nil {
		t.Fatal(err)
	}
	before := state(t, dir)
	if err := abort(dir)(); !errors.Is(err, ErrNothingToAbort) || unfinished(dir) || state(t, dir) != before {
		t.Errorf("complete: %v, record left: %v", err, unfinished(dir))
	}
}

func tipOf(t *testing.T, dir, branch string) string {
	t.Helper()
	id, _, err := refs.Branch(rd(dir), branch)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// HEAD or the branch moved in a way that joat itself does not.
func TestAbortRefusesAnUnclearState(t *testing.T) {
	base := halfWay(t, content{"a": "1"}, content{"a": "2", "marker": "m"})
	found := map[string]string{"HEAD names a third branch": `HEAD names "third"`, "the branch moved": `"main" is at ` + tipOf(t, base, "dev")}
	for name, change := range map[string]func(dir string) error{
		"HEAD names a third branch": func(dir string) error { return refs.SetHead(rd(dir), "third") },
		"the branch moved": func(dir string) error {
			return os.WriteFile(filepath.Join(rd(dir), "refs", "heads", "main"), []byte(tipOf(t, dir, "dev")+"\n"), 0o644)
		},
	} {
		dir := clone(t, base)
		if err := change(dir); err != nil {
			t.Fatal(err)
		}
		before := state(t, dir)
		for what, err := range map[string]error{"Abort": abort(dir)(), "CheckUnfinished": CheckUnfinished(rd(dir))} {
			if !errors.Is(err, ErrUnclear) || !strings.Contains(err.Error(), "OPERATION") || !strings.Contains(err.Error(), found[name]) {
				t.Errorf("%s: %s = %v, want ErrUnclear with the way out", name, what, err)
			}
		}
		if state(t, dir) != before || !unfinished(dir) {
			t.Errorf("%s: something changed", name)
		}
	}
}

// A checkout that is refused, or cannot start, leaves no record; one that fails part way
// keeps it and says how to go back.
func TestRecordAfterAFailedCheckout(t *testing.T) {
	dir := twoBranches(t)
	put(t, dir, "new/deep/c.txt", "in the way")
	if err := toDev(dir)(); !errors.Is(err, ErrConflict) || unfinished(dir) {
		t.Errorf("refused: %v, record: %v", err, unfinished(dir))
	}
	if err := os.RemoveAll(filepath.Join(dir, "new")); err != nil {
		t.Fatal(err)
	}

	before := state(t, dir)
	n := 0
	old := beforeChange
	defer func() { beforeChange = old }()
	beforeChange = func() {
		if n++; n == 2 { // the record is there: now block the folder that the checkout needs
			put(t, dir, "new", "appeared meanwhile")
		}
	}
	err := toDev(dir)()
	if err == nil || !strings.Contains(err.Error(), "joat checkout --abort") || !unfinished(dir) {
		t.Fatalf("part way: %v, record: %v", err, unfinished(dir))
	}
	if err := os.Remove(filepath.Join(dir, "new")); err != nil {
		t.Fatal(err)
	}
	if err := abort(dir)(); err != nil || state(t, dir) != before {
		t.Errorf("undo: %v\n%s", err, state(t, dir))
	}
	if _, err := stage.Add(dir, []string{"."}); err != nil {
		t.Errorf("the project is not usable afterwards: %v", err)
	}
}

// Something appears in an emptied folder just before the undo removes it: the undo stops,
// keeps the file and the record, and can be run again.
func TestAbortReportsAFolderItCannotRemove(t *testing.T) {
	dir := halfWay(t, content{"a": "1"}, content{"a": "2", "new/n": "n", "marker": "m"})
	folder := filepath.Join(dir, "new")
	old := beforeChange
	defer func() { beforeChange = old }()
	beforeChange = func() {
		if entries, err := os.ReadDir(folder); err == nil && len(entries) == 0 {
			put(t, dir, "new/late", "mine")
		}
	}
	err := abort(dir)()
	beforeChange = old
	if err == nil || !strings.Contains(err.Error(), `folder "new"`) || !unfinished(dir) || read(t, dir, "new/late") != "mine" {
		t.Fatalf("err = %v, record: %v", err, unfinished(dir))
	}
	if err := os.Remove(filepath.Join(folder, "late")); err != nil {
		t.Fatal(err)
	}
	if err := abort(dir)(); err != nil || exists(dir, "new") || read(t, dir, "a") != "1" {
		t.Errorf("the second undo: %v", err)
	}
}
