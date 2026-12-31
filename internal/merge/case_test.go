package merge

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
)

// Names that differ only in letter case (ADR 0030). What must happen depends on the file
// system, so these tests ask it; CI runs them on both kinds.

func ignoresCase(t *testing.T, dir string) bool {
	t.Helper()
	put(t, dir, "CaseProbe.tmp", "")
	defer os.Remove(filepath.Join(dir, "CaseProbe.tmp"))
	return exists(dir, "caseprobe.tmp")
}

// names lists the project folder as the file system spells it.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		if e.Name() != repo.DirName {
			got = append(got, e.Name())
		}
	}
	return got
}

func rename(t *testing.T, dir, from, to string) {
	t.Helper()
	if err := os.Rename(filepath.Join(dir, from), filepath.Join(dir, to)); err != nil {
		t.Fatal(err)
	}
}

func TestFastForwardToNamesThatDifferOnlyInCase(t *testing.T) {
	dir := project(t)
	put(t, dir, "a.txt", "a")
	save(t, dir, "base", "a.txt")
	folds := ignoresCase(t, dir)
	base := tip(t, dir, "main")
	old, err := index.Read(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	// The commit is made from an index, because this file system may not hold both files.
	ix, err := index.Read(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	for p, content := range (files{"README": "one", "readme": "two"}) {
		id, err := store.WriteBlob(rd(dir), []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	_, cerr := refs.Create(rd(dir), "both")
	if err := errors.Join(cerr, refs.SetHead(rd(dir), "both"), ix.Write(rd(dir))); err != nil {
		t.Fatal(err)
	}
	commitIndex(t, dir, "both")
	if err := errors.Join(refs.SetHead(rd(dir), "main"), old.Write(rd(dir))); err != nil {
		t.Fatal(err)
	}

	_, err = Merge(dir, "both", opts(""))
	if folds {
		if !errors.Is(err, checkout.ErrCaseClash) {
			t.Fatalf("%v, want ErrCaseClash", err)
		}
		if tip(t, dir, "main") != base || !slices.Equal(names(t, dir), []string{"a.txt"}) {
			t.Error("a refused merge changed something")
		}
		clean(t, dir)
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if read(t, dir, "README") != "one" || read(t, dir, "readme") != "two" {
		t.Error("wrong content")
	}
	clean(t, dir)
}

func TestMergeThatWouldCreateACaseClashIsAConflict(t *testing.T) {
	dir := fork(t, files{"a.txt": "a"}, files{"README": "ours"}, files{"readme": "theirs"})
	before, main := snapshot(t, dir), tip(t, dir, "main")
	_, err := Merge(dir, "feature", opts(""))
	if !errors.Is(err, ErrConflicts) || !strings.Contains(err.Error(), `"readme" (`) || !strings.Contains(err.Error(), `"README"`) {
		t.Fatalf("%v, want ErrConflicts naming both", err)
	}
	if snapshot(t, dir) != before || tip(t, dir, "main") != main || pending(t, dir) != nil {
		t.Error("a refused merge changed something")
	}
}

// The person deleted a file the merge brought and made their own under another spelling.
func TestAbortKeepsAnOwnFileInAnotherCase(t *testing.T) {
	for merged, own := range map[string]string{"new.txt": "NEW.txt", "clean.txt": "CLEAN.txt"} {
		dir := stopped(t)
		folds := ignoresCase(t, dir)
		if err := os.Remove(filepath.Join(dir, merged)); err != nil {
			t.Fatal(err)
		}
		put(t, dir, own, "mine")
		before := snapshot(t, dir)
		_, err := Abort(dir, ignore)
		if folds {
			if !errors.Is(err, checkout.ErrConflict) || !strings.Contains(err.Error(), own) {
				t.Errorf("%s: %v, want ErrConflict naming it", own, err)
			}
			if snapshot(t, dir) != before {
				t.Errorf("%s: a refused abort changed something", own)
			}
		} else if err != nil {
			t.Errorf("%s: %v", own, err)
		}
		if got := read(t, dir, own); got != "mine" {
			t.Errorf("%s = %q", own, got)
		}
	}
}

func TestAbortNeverStagesTwoSpellings(t *testing.T) {
	dir := stopped(t)
	rename(t, dir, "f", "F")
	dropFromIndex(t, dir, "f")
	add(t, dir, "F")
	before := snapshot(t, dir)
	if _, err := Abort(dir, ignore); !errors.Is(err, checkout.ErrConflict) || !strings.Contains(err.Error(), `"F"`) {
		t.Fatalf("%v, want ErrConflict naming F", err)
	}
	if snapshot(t, dir) != before {
		t.Error("a refused abort changed something")
	}
	if err := os.Remove(filepath.Join(dir, "F")); err != nil {
		t.Fatal(err)
	}
	res, err := Abort(dir, ignore)
	if err != nil || !slices.Equal(res.Unstaged, []string{"F"}) {
		t.Fatalf("Abort = %+v, %v; want F reported as unstaged", res, err)
	}
	clean(t, dir)
}

func TestAbortUndoesACaseOnlyRename(t *testing.T) {
	dir := project(t)
	put(t, dir, "README", "text")
	put(t, dir, "Dir/x", "x")
	put(t, dir, "f", lines)
	save(t, dir, "base", ".")
	if _, err := refs.Create(rd(dir), "feature"); err != nil {
		t.Fatal(err)
	}
	switchTo(t, dir, "feature")
	rename(t, dir, "README", "readme")
	rename(t, dir, "Dir", "dir")
	dropFromIndex(t, dir, "README", "Dir/x")
	put(t, dir, "f", "theirs")
	save(t, dir, "theirs", ".")
	switchTo(t, dir, "main")
	put(t, dir, "f", "ours")
	save(t, dir, "ours", "f")

	if _, err := Merge(dir, "feature", opts("")); !errors.Is(err, ErrConflicts) {
		t.Fatalf("%v, want ErrConflicts", err)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"dir", "f", "readme"}) {
		t.Errorf("after the merge the folder holds %v", got)
	}
	if _, err := Abort(dir, ignore); err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"Dir", "README", "f"}) {
		t.Errorf("after the abort the folder holds %v", got)
	}
	clean(t, dir)
}

func TestMergeNeedsTheStoredSpellingOfABranch(t *testing.T) {
	dir := ahead(t)
	before := snapshot(t, dir)
	if _, err := Merge(dir, "FEATURE", opts("")); !errors.Is(err, checkout.ErrNoSuchBranch) {
		t.Errorf("%v, want ErrNoSuchBranch", err)
	}
	if snapshot(t, dir) != before {
		t.Error("a refused merge changed something")
	}
}

// Neither commit spells the folder DOCS, so what is in it is the person's.
func TestAbortKeepsAnOwnFileInAFolderInAnotherCase(t *testing.T) {
	dir := fork(t, files{"f": lines}, files{"f": "ours"}, files{"f": "theirs", "docs/new": "merged"})
	if _, err := Merge(dir, "feature", opts("")); !errors.Is(err, ErrConflicts) {
		t.Fatalf("%v, want ErrConflicts", err)
	}
	folds := ignoresCase(t, dir)
	if err := os.RemoveAll(filepath.Join(dir, "docs")); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "DOCS/new", "mine")
	put(t, dir, "DOCS/other", "mine")
	before := snapshot(t, dir)
	_, err := Abort(dir, ignore)
	if folds {
		if !errors.Is(err, checkout.ErrConflict) || !strings.Contains(err.Error(), `"DOCS/new"`) {
			t.Errorf("%v, want ErrConflict naming DOCS/new", err)
		}
		if snapshot(t, dir) != before {
			t.Error("a refused abort changed something")
		}
	} else if err != nil {
		t.Error(err)
	}
	if read(t, dir, "DOCS/new") != "mine" || read(t, dir, "DOCS/other") != "mine" {
		t.Error("the own files changed")
	}
}

func TestMergeABranchThatDiffersFromTheCurrentOneOnlyInCase(t *testing.T) {
	dir := ahead(t)
	if ignoresCase(t, dir) {
		t.Skip("this file system cannot hold both branches")
	}
	want := tip(t, dir, "feature")
	if err := refs.Update(rd(dir), "Main", "", want); err != nil { // main is current
		t.Fatal(err)
	}
	if _, err := Merge(dir, "Main", opts("")); err != nil {
		t.Fatal(err)
	}
	if got := tip(t, dir, "main"); got != want {
		t.Errorf("main is at %s, want %s", got, want)
	}
}

// AC3 of M001-H1e and H1g with the real rule of the system the test runs on: NUL is a device on
// every Windows version, "?" is not allowed there, and both are ordinary elsewhere (ADR 0031, 0034).
func TestFastForwardToADeviceName(t *testing.T) {
	fastForwardTo(t, "NUL", checkout.ErrReserved)
}

// The folder new does not exist yet: Windows would find out only after a.txt was replaced.
func TestFastForwardToAForbiddenCharacter(t *testing.T) {
	fastForwardTo(t, "new/what?.txt", checkout.ErrForbidden)
}

func fastForwardTo(t *testing.T, name string, onWindows error) {
	t.Helper()
	dir := project(t)
	put(t, dir, "a.txt", "a")
	save(t, dir, "base", "a.txt")
	base := tip(t, dir, "main")
	old, err := index.Read(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	ix, err := index.Read(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.WriteBlob(rd(dir), []byte("code"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"a.txt", name} { // a.txt changes too, and is written first
		if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	_, cerr := refs.Create(rd(dir), "old")
	if err := errors.Join(cerr, refs.SetHead(rd(dir), "old"), ix.Write(rd(dir))); err != nil {
		t.Fatal(err)
	}
	commitIndex(t, dir, "old")
	if err := errors.Join(refs.SetHead(rd(dir), "main"), old.Write(rd(dir))); err != nil {
		t.Fatal(err)
	}
	_, err = Merge(dir, "old", opts(""))
	if runtime.GOOS == "windows" {
		if !errors.Is(err, onWindows) || tip(t, dir, "main") != base || read(t, dir, "a.txt") != "a" {
			t.Errorf("%v, want %v and nothing changed", err, onWindows)
		}
	} else if err != nil || read(t, dir, name) != "code" {
		t.Errorf("%v", err)
	}
	clean(t, dir)
}

// The same refusal in every kind of merge, on every system: dev.c stands in for the device.
func TestMergeOfANameThatCannotBeStored(t *testing.T) {
	was := checkout.CanStore
	defer func() { checkout.CanStore = was }()
	for _, c := range []struct {
		name               string
		base, ours, theirs files
		want               error // nil: the file is not written, so the merge works
	}{
		{"three-way, new", files{"a": "1"}, files{"b": "2"}, files{"dev.c": "x"}, checkout.ErrReserved},
		{"three-way, edited", files{"a": "1", "dev.c": "x"}, files{"b": "2"}, files{"dev.c": "y"}, checkout.ErrReserved},
		{"with a conflict", files{"f": lines}, files{"f": "ours"}, files{"f": "theirs", "dev.c": "x"}, checkout.ErrReserved},
		{"unchanged", files{"a": "1", "dev.c": "x"}, files{"b": "2"}, files{"a": "3"}, nil},
	} {
		checkout.CanStore = was
		dir := fork(t, c.base, c.ours, c.theirs)
		before, main := snapshot(t, dir), tip(t, dir, "main")
		checkout.CanStore = func(p string) bool { return p != "dev.c" }
		_, err := Merge(dir, "feature", opts(""))
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if c.want != nil && (snapshot(t, dir) != before || tip(t, dir, "main") != main || pending(t, dir) != nil) {
			t.Errorf("%s: a refused merge changed something", c.name)
		}
	}
}
