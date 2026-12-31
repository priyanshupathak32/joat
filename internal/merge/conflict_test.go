package merge

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/diff"
	"github.com/priyanshupathak32/joat/internal/fsck"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/mergestate"
	"github.com/priyanshupathak32/joat/internal/refs"
	rm "github.com/priyanshupathak32/joat/internal/remove"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/store"
)

// fork commits base on main, then feature's changes on feature and main's on main.
func fork(t *testing.T, base, ours, theirs map[string]string) string {
	t.Helper()
	dir := project(t)
	commitFiles := func(files map[string]string, msg string) {
		var paths []string
		for p, content := range files {
			put(t, dir, p, content)
			paths = append(paths, p)
		}
		save(t, dir, msg, paths...)
	}
	commitFiles(base, "base")
	if _, err := refs.Create(rd(dir), "feature"); err != nil {
		t.Fatal(err)
	}
	switchTo(t, dir, "feature")
	commitFiles(theirs, "theirs")
	switchTo(t, dir, "main")
	commitFiles(ours, "ours")
	return dir
}

type files = map[string]string

const lines = "1\n2\n3\n4\n5\n"

// stopped is a repository in the middle of a merge: f conflicts, clean.txt and new.txt
// come from feature.
func stopped(t *testing.T) string {
	t.Helper()
	dir := fork(t,
		files{"f": lines, "clean.txt": "base", "keep.txt": "keep"},
		files{"f": "1\n2\nours\n4\n5\n"},
		files{"f": "1\n2\ntheirs\n4\n5\n", "clean.txt": "theirs", "new.txt": "new"})
	res, err := Merge(dir, "feature", opts(""))
	if !errors.Is(err, ErrConflicts) || !slices.Equal(res.Conflicts, []string{"f"}) {
		t.Fatalf("Merge = %+v, %v; want a conflict on f", res, err)
	}
	return dir
}

func commitMerge(dir, msg string) (commit.Result, error) {
	return commit.Do(rd(dir), commit.Input{Author: opts("").Author, Message: msg, Now: mergeTime})
}

func add(t *testing.T, dir string, paths ...string) {
	t.Helper()
	if _, err := stage.Add(dir, paths); err != nil {
		t.Fatal(err)
	}
}

func pending(t *testing.T, dir string) *mergestate.State {
	t.Helper()
	st, err := commit.PendingMerge(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestSeparateLinesMergeCleanly(t *testing.T) {
	dir := fork(t, files{"f": lines}, files{"f": "ONE\n2\n3\n4\n5\n"}, files{"f": "1\n2\n3\n4\nFIVE\n"})
	res, err := Merge(dir, "feature", opts(""))
	if err != nil || !res.Merged || len(res.Conflicts) != 0 {
		t.Fatalf("Merge = %+v, %v", res, err)
	}
	if got := read(t, dir, "f"); got != "ONE\n2\n3\n4\nFIVE\n" {
		t.Errorf("f = %q", got)
	}
	clean(t, dir)
}

func TestConflictIsMarkedThenResolvedAndCommitted(t *testing.T) {
	dir := stopped(t)
	mainTip, featureTip := tip(t, dir, "main"), tip(t, dir, "feature")
	const marked = "1\n2\n<<<<<<< main\nours\n=======\ntheirs\n>>>>>>> feature\n4\n5\n"
	if got := read(t, dir, "f"); got != marked {
		t.Errorf("f = %q", got)
	}
	if read(t, dir, "clean.txt") != "theirs" || read(t, dir, "new.txt") != "new" {
		t.Error("the files without conflicts were not merged")
	}
	if st := pending(t, dir); st == nil || !st.Ready || !slices.Equal(st.Touched, []string{"clean.txt", "f", "new.txt"}) {
		t.Fatalf("state = %+v", st)
	}
	refused := func(why string) {
		t.Helper()
		if _, err := commitMerge(dir, ""); !errors.Is(err, commit.ErrUnresolved) {
			t.Errorf("%s: commit = %v, want ErrUnresolved", why, err)
		}
	}
	refused("untouched")
	put(t, dir, "f", "resolved\n")
	refused("edited but not added")
	put(t, dir, "f", marked+"more\n")
	add(t, dir, "f")
	refused("added with markers")
	put(t, dir, "f", "  <<<<<<< main  \nx\n")
	add(t, dir, "f")
	refused("an indented marker")
	put(t, dir, "f", "1\r\n>>>>>>> feature\r\n")
	add(t, dir, "f")
	refused("one marker left, CRLF")

	// Nothing else may run over the merge.
	if _, err := Merge(dir, "feature", opts("")); !errors.Is(err, mergestate.ErrInProgress) {
		t.Errorf("second merge: %v", err)
	}
	if _, err := refs.Create(rd(dir), "other"); err != nil {
		t.Fatal(err)
	}
	if _, err := checkout.Switch(dir, "feature"); !errors.Is(err, mergestate.ErrInProgress) {
		t.Errorf("checkout: %v", err)
	}

	put(t, dir, "f", "1\n2\nboth\n4\n5\n")
	add(t, dir, "f")
	res, err := commitMerge(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	mc, err := commit.Read(rd(dir), res.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(mc.Parents, []string{mainTip, featureTip}) || mc.Message != "Merge branch 'feature'\n" {
		t.Errorf("merge commit = %+v", mc)
	}
	if pending(t, dir) != nil {
		t.Error("the merge record is still there")
	}
	clean(t, dir)
	if rep, err := fsck.Check(rd(dir)); err != nil || len(rep.Problems) != 0 {
		t.Errorf("fsck: %+v, %v", rep, err)
	}
}

func TestResolvingToOursStillMakesAMergeCommit(t *testing.T) {
	dir := fork(t, files{"f": "base\n"}, files{"f": "ours\n"}, files{"f": "theirs\n"})
	if _, err := Merge(dir, "feature", opts("my message")); !errors.Is(err, ErrConflicts) {
		t.Fatal(err)
	}
	put(t, dir, "f", "ours\n")
	add(t, dir, "f")
	res, err := commitMerge(dir, "")
	if err != nil || res.Message != "my message\n" {
		t.Fatalf("commit = %+v, %v", res, err)
	}
}

func TestAddedOnBothSidesIsMarked(t *testing.T) {
	dir := fork(t, files{"k": "k"}, files{"n": "ours\n"}, files{"n": "theirs\n"})
	if _, err := Merge(dir, "feature", opts("")); !errors.Is(err, ErrConflicts) {
		t.Fatal(err)
	}
	if got := read(t, dir, "n"); got != "<<<<<<< main\nours\n=======\ntheirs\n>>>>>>> feature\n" {
		t.Errorf("n = %q", got)
	}
}

func TestAbortRestoresWhatTheMergeChanged(t *testing.T) {
	dir := stopped(t)
	// Edits to merged files are discarded; everything else is kept.
	put(t, dir, "f", "half resolved")
	put(t, dir, "new.txt", "edited")
	put(t, dir, "keep.txt", "my edit")
	put(t, dir, "untracked.txt", "mine")
	put(t, dir, "staged.txt", "mine too")
	add(t, dir, "staged.txt")
	res, err := Abort(dir, ignore)
	if err != nil || res.Written != 2 || res.Removed != 1 {
		t.Fatalf("Abort = %+v, %v", res, err)
	}
	if read(t, dir, "f") != "1\n2\nours\n4\n5\n" || read(t, dir, "clean.txt") != "base" || exists(dir, "new.txt") {
		t.Error("merged files were not restored")
	}
	if read(t, dir, "keep.txt") != "my edit" || read(t, dir, "untracked.txt") != "mine" || read(t, dir, "staged.txt") != "mine too" {
		t.Error("abort lost work the merge did not touch")
	}
	if pending(t, dir) != nil {
		t.Error("record left")
	}
	remove(t, dir, "staged.txt")
	os.Remove(filepath.Join(dir, "untracked.txt"))
	put(t, dir, "keep.txt", "keep")
	clean(t, dir)
	if _, err := Abort(dir, ignore); !errors.Is(err, ErrNoMerge) {
		t.Errorf("second abort: %v", err)
	}
}

func TestAbortRefusesWhenSomethingIsInTheWay(t *testing.T) {
	dir := stopped(t)
	os.Remove(filepath.Join(dir, "clean.txt"))
	put(t, dir, "clean.txt/mine", "precious")
	before := snapshot(t, dir)
	if _, err := Abort(dir, ignore); !errors.Is(err, checkout.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if snapshot(t, dir) != before {
		t.Error("a refused abort changed something")
	}
}

func TestAbortNeverWritesThroughALink(t *testing.T) {
	dir := fork(t, files{"d/f": "base\n"}, files{"d/f": "ours\n"}, files{"d/f": "theirs\n"})
	if _, err := Merge(dir, "feature", opts("")); !errors.Is(err, ErrConflicts) {
		t.Fatal(err)
	}
	outside := t.TempDir()
	put(t, outside, "f", "outside")
	os.RemoveAll(filepath.Join(dir, "d"))
	if err := os.Symlink(outside, filepath.Join(dir, "d")); err != nil {
		t.Skip("cannot make a symlink here:", err)
	}
	if _, err := Abort(dir, ignore); err == nil {
		t.Error("abort went through a link")
	}
	if read(t, outside, "f") != "outside" {
		t.Error("a file outside the repository was changed")
	}
}

func TestAbortUndoesAFileBecomingAFolder(t *testing.T) {
	dir := fork(t, files{"x": "file", "f": "base\n"}, files{"f": "ours\n"}, files{"f": "theirs\n"})
	switchTo(t, dir, "feature")
	os.Remove(filepath.Join(dir, "x"))
	dropFromIndex(t, dir, "x")
	put(t, dir, "x/y", "inside")
	save(t, dir, "folder", "x")
	switchTo(t, dir, "main")
	if _, err := Merge(dir, "feature", opts("")); !errors.Is(err, ErrConflicts) {
		t.Fatal(err)
	}
	if read(t, dir, "x/y") != "inside" {
		t.Fatal("x/y")
	}
	if _, err := Abort(dir, ignore); err != nil {
		t.Fatal(err)
	}
	if read(t, dir, "x") != "file" {
		t.Error("x was not restored")
	}
	clean(t, dir)
}

func TestInterruptedMergeCanOnlyBeAborted(t *testing.T) {
	dir := stopped(t)
	st := pending(t, dir)
	st.Ready = false
	if err := st.Write(rd(dir)); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "f", "resolved\n")
	add(t, dir, "f")
	if _, err := commitMerge(dir, "m"); err == nil || !strings.Contains(err.Error(), "--abort") {
		t.Errorf("commit of an interrupted merge: %v", err)
	}
	if _, err := Abort(dir, ignore); err != nil {
		t.Fatal(err)
	}
	clean(t, dir)
}

func TestRecordLeftAfterTheMergeCommitIsDropped(t *testing.T) {
	dir := stopped(t)
	st := pending(t, dir)
	put(t, dir, "f", "resolved\n")
	add(t, dir, "f")
	if _, err := commitMerge(dir, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.Write(rd(dir)); err != nil { // as if the process died before removing it
		t.Fatal(err)
	}
	if pending(t, dir) != nil {
		t.Error("a finished merge is still reported")
	}
}

func TestRefusedConflictingMergeLeavesNoRecord(t *testing.T) {
	for name, setup := range map[string]func(string){
		"untracked in the way": func(dir string) { put(t, dir, "new.txt", "mine") },
		"stale lock":           func(dir string) { put(t, dir, ".joat/refs/heads/main.lock", "") },
	} {
		t.Run(name, func(t *testing.T) {
			dir := fork(t, files{"f": "base\n"}, files{"f": "ours\n"}, files{"f": "theirs\n", "new.txt": "new"})
			setup(dir)
			before := snapshot(t, dir)
			if _, err := Merge(dir, "feature", opts("")); err == nil {
				t.Fatal("merged")
			}
			if snapshot(t, dir) != before || exists(dir, ".joat/MERGE_STATE") {
				t.Error("a refused merge changed something")
			}
		})
	}
}

func TestDamagedRecordIsAnError(t *testing.T) {
	dir := stopped(t)
	good := read(t, dir, ".joat/MERGE_STATE")
	for name, bad := range map[string]string{
		"path leaves the repository": strings.Replace(good, "end\n", "touched ../x\nend\n", 1),
		"path inside .joat":          strings.Replace(good, "end\n", "touched .joat/HEAD\nend\n", 1),
		"truncated":                  good[:len(good)-1],
		"unknown entry":              strings.Replace(good, "end\n", "what x\nend\n", 1),
		"empty":                      "",
		"cut at a line boundary":     good[:strings.Index(good, "conflict ")],
		"no conflict":                good[:strings.Index(good, "conflict ")] + "end\n",
	} {
		t.Run(name, func(t *testing.T) {
			put(t, dir, ".joat/MERGE_STATE", bad)
			if _, err := Abort(dir, ignore); !errors.Is(err, mergestate.ErrCorrupt) {
				t.Errorf("err = %v, want ErrCorrupt", err)
			}
		})
	}
}

// An abort that dies after restoring must not leave something that can be committed, and
// running it again must finish the job. Both file/folder directions are covered.
func TestInterruptedAbortCannotBeCommittedAndCanBeRerun(t *testing.T) {
	for name, shape := range map[string][2]string{
		"file became a folder": {"x", "x/y"},
		"folder became a file": {"x/y", "x"},
	} {
		t.Run(name, func(t *testing.T) {
			before, after := shape[0], shape[1]
			dir := fork(t, files{before: "old", "f": "base\n"}, files{"f": "ours\n"}, files{"f": "theirs\n"})
			switchTo(t, dir, "feature")
			os.RemoveAll(filepath.Join(dir, "x"))
			dropFromIndex(t, dir, before)
			put(t, dir, after, "new")
			save(t, dir, "reshape", "x")
			switchTo(t, dir, "main")
			if _, err := Merge(dir, "feature", opts("")); !errors.Is(err, ErrConflicts) {
				t.Fatal(err)
			}
			died := errors.New("died")
			if _, err := abort(dir, ignore, func() error { return died }); !errors.Is(err, died) {
				t.Fatal(err)
			}
			if _, err := commitMerge(dir, "m"); err == nil {
				t.Fatal("a half-aborted merge was committed")
			}
			if _, err := Abort(dir, ignore); err != nil {
				t.Fatal("second abort:", err)
			}
			if read(t, dir, before) != "old" {
				t.Error("not restored")
			}
			clean(t, dir)
		})
	}
}

// Something staged during the merge can clash with what abort restores. The advice it
// gives (move or delete it) has to work.
func TestAbortAfterStagingAClash(t *testing.T) {
	dir := stopped(t)
	os.Remove(filepath.Join(dir, "f"))
	put(t, dir, "f/g", "mine")
	add(t, dir, "f")
	if _, err := Abort(dir, ignore); !errors.Is(err, checkout.ErrConflict) || !strings.Contains(err.Error(), `"f/g"`) {
		t.Fatalf("err = %v, want a conflict naming f/g", err)
	}
	if read(t, dir, "f/g") != "mine" || !pending(t, dir).Ready {
		t.Error("a refused abort changed something")
	}
	os.RemoveAll(filepath.Join(dir, "f"))
	res, err := Abort(dir, ignore)
	if err != nil || !slices.Equal(res.Unstaged, []string{"f/g"}) {
		t.Fatalf("Abort = %+v, %v; want f/g reported as unstaged", res, err)
	}
	clean(t, dir)
}

// ValidBranch allows a name ending in white space; its markers must still be found.
func TestMarkersOfABranchNameEndingInSpace(t *testing.T) {
	dir := fork(t, files{"f": "base\n"}, files{"f": "ours\n"}, files{"f": "theirs\n"})
	const name = "dev\u00a0"
	if err := os.Rename(filepath.Join(rd(dir), "refs", "heads", "feature"), filepath.Join(rd(dir), "refs", "heads", name)); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(dir, name, opts("")); !errors.Is(err, ErrConflicts) {
		t.Fatal(err)
	}
	put(t, dir, "f", "x\n>>>>>>> "+name+"\n")
	add(t, dir, "f")
	if _, err := commitMerge(dir, ""); !errors.Is(err, commit.ErrUnresolved) {
		t.Errorf("commit = %v, want ErrUnresolved", err)
	}
}

// A conflict can be resolved by deleting the file (ADR 0027).
func TestResolvingByDeletingTheFile(t *testing.T) {
	dir := stopped(t)
	// With the file still there, --cached would otherwise pass for a resolution and leave the
	// markers behind in an untracked file.
	for _, cached := range []bool{false, true} {
		if _, err := rm.Remove(dir, []string{"f"}, rm.Options{Cached: cached}); !errors.Is(err, rm.ErrConflicted) {
			t.Fatalf("rm of a conflicted file that is still there, cached %v: %v", cached, err)
		}
	}
	if _, err := commitMerge(dir, ""); !errors.Is(err, commit.ErrUnresolved) {
		t.Fatalf("commit after the refused rm: %v", err)
	}
	drop := func() {
		t.Helper()
		if err := os.Remove(filepath.Join(dir, "f")); err != nil {
			t.Fatal(err)
		}
		if _, err := rm.Remove(dir, []string{"f"}, rm.Options{}); err != nil {
			t.Fatal(err)
		}
	}
	drop()
	if _, err := Abort(dir, ignore); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "f")); err != nil || string(got) != "1\n2\nours\n4\n5\n" {
		t.Errorf("f after the abort = %q, %v", got, err)
	}

	if _, err := Merge(dir, "feature", opts("")); !errors.Is(err, ErrConflicts) {
		t.Fatal(err)
	}
	drop()
	res, err := commitMerge(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	c, err := commit.Read(rd(dir), res.ID)
	if err != nil || len(c.Parents) != 2 {
		t.Fatalf("commit = %+v, %v; want two parents", c, err)
	}
	if err := checkout.RequireClean(dir); err != nil {
		t.Error(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "f")); err == nil {
		t.Error("f is back")
	}
}

// A conflicted file already resolved to the current commit's version is safe to rm, but not
// with --cached, which would leave it behind.
func TestRmOfAConflictResolvedToOurs(t *testing.T) {
	dir := stopped(t)
	put(t, dir, "f", "1\n2\nours\n4\n5\n")
	add(t, dir, "f")
	if _, err := rm.Remove(dir, []string{"f"}, rm.Options{Cached: true}); !errors.Is(err, rm.ErrConflicted) {
		t.Errorf("--cached: %v", err)
	}
	if res, err := rm.Remove(dir, []string{"f"}, rm.Options{}); err != nil || res.Deleted != 1 {
		t.Errorf("rm = %+v, %v", res, err)
	}
}

func TestCreateAndSwitchIsRefusedDuringAMerge(t *testing.T) {
	dir := stopped(t)
	if err := checkout.CreateAndSwitch(dir, "dev"); !errors.Is(err, mergestate.ErrInProgress) {
		t.Errorf("err = %v", err)
	}
	if _, found, _ := refs.Branch(rd(dir), "dev"); found {
		t.Error("the branch was created")
	}
	if cur, err := refs.Head(rd(dir)); err != nil || cur != "main" {
		t.Errorf("HEAD = %q, %v", cur, err)
	}
}

// Checking a resolved file for markers must not cost many times its size (ADR 0032).
func TestCheckingALargeResolutionIsCheap(t *testing.T) {
	dir := stopped(t)
	const size = 8 << 20
	put(t, dir, "f", strings.Repeat("\n", size))
	add(t, dir, "f")
	ix, err := index.Read(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	open, err := commit.Unresolved(rd(dir), pending(t, dir), ix, "main")
	runtime.ReadMemStats(&after)
	if err != nil || len(open) != 0 {
		t.Errorf("unresolved %v, %v", open, err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 8*size { // reading alone takes a few times the size
		t.Errorf("checking %d bytes allocated %d", size, used)
	}
}

func TestLargeFilesChangedOnBothSidesConflict(t *testing.T) {
	big := strings.Repeat("x\n", diff.MaxMergeBytes/2)
	dir := fork(t, files{"f": "base"}, files{"f": big + "ours"}, files{"f": big + "theirs"})
	before := snapshot(t, dir)
	if _, err := Merge(dir, "feature", opts("")); !errors.Is(err, ErrConflicts) || !strings.Contains(err.Error(), "too large to diff") {
		t.Errorf("%v, want ErrConflicts with the reason", err)
	}
	if snapshot(t, dir) != before || pending(t, dir) != nil {
		t.Error("a refused merge changed something")
	}
}

// A stored file over the limit is refused after its header. Its body is cut short here, so
// reading all of it would give another error (damaged) instead of a conflict.
func TestLargeFilesAreRefusedWithoutReadingThem(t *testing.T) {
	big := strings.Repeat("x\n", diff.MaxMergeBytes/2) + "theirs"
	dir := fork(t, files{"f": "base"}, files{"f": "ours"}, files{"f": big})
	id := store.HashBlob([]byte(big))
	path := filepath.Join(rd(dir), "objects", id[:2], id[2:])
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	fmt.Fprintf(zw, "blob %d\x00short", len(big))
	// Objects are read-only files, so the old one is removed first.
	if err := errors.Join(zw.Close(), os.Remove(path), os.WriteFile(path, buf.Bytes(), 0o644)); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(dir, "feature", opts("")); !errors.Is(err, ErrConflicts) || !strings.Contains(err.Error(), "too large to diff") {
		t.Errorf("%v, want ErrConflicts with the reason", err)
	}
}

func ignore(checkout.Copy) {}

// What abort discards can be read from the repository afterwards (ADR 0039).
func TestAbortKeepsACopyOfWhatItDiscards(t *testing.T) {
	dir := stopped(t)
	put(t, dir, "f", "half resolved")
	put(t, dir, "new.txt", "edited")
	want := map[string]string{"f": "half resolved", "new.txt": "edited"}
	told := 0
	_, err := Abort(dir, func(c checkout.Copy) {
		told++
		if read(t, dir, c.Path) != want[c.Path] {
			t.Errorf("%s was changed before the person is told", c.Path)
		}
		if b, err := store.ReadBlob(rd(dir), c.ID); err != nil || string(b) != want[c.Path] {
			t.Errorf("%s: %q, %v", c.Path, b, err)
		}
	})
	if err != nil || told != 2 {
		t.Fatalf("%d copies, %v; want two", told, err)
	}
	// What the merge itself wrote is stored already and not worth a word.
	dir = stopped(t)
	if _, err := Abort(dir, func(c checkout.Copy) { t.Errorf("without edits: %v", c) }); err != nil {
		t.Error(err)
	}
}

// A record made by someone else can name a file that the merge never touched.
func TestAbortOfAForgedRecordLosesNothing(t *testing.T) {
	dir := stopped(t)
	st := pending(t, dir)
	st.Touched = append(st.Touched, "notes.txt")
	if err := st.Write(rd(dir)); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "notes.txt", "my notes")
	var kept []checkout.Copy
	if _, err := Abort(dir, func(c checkout.Copy) { kept = append(kept, c) }); err != nil || len(kept) != 1 || kept[0].Path != "notes.txt" {
		t.Fatalf("%v, %v; want a copy of notes.txt", kept, err)
	}
	if b, err := store.ReadBlob(rd(dir), kept[0].ID); err != nil || string(b) != "my notes" {
		t.Errorf("%q, %v", b, err)
	}
}

// Without a copy nothing changes, and moving the file away is the way out.
func TestAbortThatCannotKeepACopyChangesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(dir string) error
		want  error
	}{
		"the stored copy is damaged": {func(dir string) error {
			id := store.HashBlob([]byte("new"))
			p := filepath.Join(rd(dir), "objects", id[:2], id[2:])
			return errors.Join(os.Chmod(p, 0o644), os.WriteFile(p, []byte("damaged"), 0o644))
		}, store.ErrCorrupt},
		"too large to store": {func(dir string) error {
			return os.Truncate(filepath.Join(dir, "new.txt"), store.MaxBlobSize+1)
		}, store.ErrTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			dir := stopped(t)
			if err := c.spoil(dir); err != nil {
				t.Fatal(err)
			}
			// The copy of f is stored before new.txt fails. A later run cannot name it any more.
			put(t, dir, "f", "half resolved")
			var kept []checkout.Copy
			if _, err := Abort(dir, func(c checkout.Copy) { kept = append(kept, c) }); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if len(kept) != 1 || kept[0].Path != "f" {
				t.Errorf("told about %v, want f", kept)
			}
			if !exists(dir, "new.txt") || read(t, dir, "f") != "half resolved" || pending(t, dir) == nil {
				t.Error("something changed")
			}
			if err := os.Rename(filepath.Join(dir, "new.txt"), filepath.Join(dir, "moved.txt")); err != nil {
				t.Fatal(err)
			}
			if _, err := Abort(dir, ignore); err != nil || !exists(dir, "moved.txt") {
				t.Error(err)
			}
		})
	}
}
