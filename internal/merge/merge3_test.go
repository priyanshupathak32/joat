package merge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/fsck"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/store"
)

var mergeTime = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// opts returns merge options with a valid author; msg "" asks for the default message.
func opts(msg string) Options {
	return Options{Author: commit.Identity{Name: "M", Email: "m@example.com"}, Message: msg, Now: mergeTime}
}

func remove(t *testing.T, dir string, rel string) {
	t.Helper()
	if err := os.Remove(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
		t.Fatal(err)
	}
	dropFromIndex(t, dir, rel)
}

// split builds one commit "one" (a.txt, b.txt, c.txt, sub/d.txt), then
//
//	feature: a.txt changed, c.txt deleted, f.txt added
//	main:    b.txt changed, m.txt added
//
// and leaves the repository on main.
func split(t *testing.T) string {
	t.Helper()
	dir := project(t)
	put(t, dir, "a.txt", "base a")
	put(t, dir, "b.txt", "base b")
	put(t, dir, "c.txt", "base c")
	put(t, dir, "sub/d.txt", "base d")
	save(t, dir, "one", "a.txt", "b.txt", "c.txt", "sub")
	if _, err := refs.Create(rd(dir), "feature"); err != nil {
		t.Fatal(err)
	}
	switchTo(t, dir, "feature")
	put(t, dir, "a.txt", "feature a")
	put(t, dir, "f.txt", "feature f")
	remove(t, dir, "c.txt")
	save(t, dir, "feature work", "a.txt", "f.txt")
	switchTo(t, dir, "main")
	put(t, dir, "b.txt", "main b")
	put(t, dir, "m.txt", "main m")
	save(t, dir, "main work", "b.txt", "m.txt")
	return dir
}

func TestThreeWayMergeCombinesBothSides(t *testing.T) {
	dir := split(t)
	mainTip, featureTip := tip(t, dir, "main"), tip(t, dir, "feature")
	res, err := Merge(dir, "feature", opts(""))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Merged || res.FastForward || res.UpToDate || res.From != mainTip || res.To == mainTip || res.To == featureTip {
		t.Errorf("result = %+v", res)
	}
	// a from feature, b and m from main, c deleted by feature, f added by feature, sub untouched.
	for rel, want := range map[string]string{"a.txt": "feature a", "b.txt": "main b", "m.txt": "main m", "f.txt": "feature f", "sub/d.txt": "base d"} {
		if got := read(t, dir, rel); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	if exists(dir, "c.txt") {
		t.Error("c.txt (deleted on feature, untouched on main) is still there")
	}
	clean(t, dir) // index equals the new commit's tree, working files equal the index

	// The merge commit: two parents, ours first, the default message, our author, our time.
	mc, err := commit.Read(rd(dir), tip(t, dir, "main"))
	if err != nil {
		t.Fatal(err)
	}
	if tip(t, dir, "main") != res.To || len(mc.Parents) != 2 || mc.Parents[0] != mainTip || mc.Parents[1] != featureTip {
		t.Errorf("merge commit parents = %v, want [%s %s]", mc.Parents, mainTip, featureTip)
	}
	if mc.Message != "Merge branch 'feature'\n" || mc.Author.Name != "M" || mc.Time != mergeTime.Unix() {
		t.Errorf("merge commit = %+v", mc)
	}
	// The base is the commit "one".
	if base, _ := commit.MergeBase(rd(dir), mainTip, featureTip); res.Base != base || res.Base == "" {
		t.Errorf("res.Base = %s, want %s", res.Base, base)
	}
	// feature is untouched, HEAD still names main, and the whole history is reachable.
	if tip(t, dir, "feature") != featureTip {
		t.Error("the merged-in branch moved")
	}
	if head, _ := refs.Head(rd(dir)); head != "main" {
		t.Errorf("HEAD = %q", head)
	}
	var n int
	if err := commit.Walk(rd(dir), res.To, 0, func(string, commit.Commit) error { n++; return nil }); err != nil || n != 4 {
		t.Errorf("walk of main: %d commits, %v; want 4 (merge, main work, feature work, one)", n, err)
	}
	if rep, err := fsck.Check(rd(dir)); err != nil || len(rep.Problems) != 0 {
		t.Errorf("fsck after the merge: %+v, %v", rep, err)
	}
	// Merging the same branch again has nothing to do; so does merging main into feature
	// after fast-forwarding feature (feature is now behind main).
	if res, err := Merge(dir, "feature", opts("")); err != nil || !res.UpToDate {
		t.Errorf("second merge = %+v, %v; want up to date", res, err)
	}
	switchTo(t, dir, "feature")
	if res, err := Merge(dir, "main", opts("")); err != nil || !res.FastForward {
		t.Errorf("merging the merge commit into feature = %+v, %v; want a fast-forward", res, err)
	}
}

func TestThreeWayMergeUsesTheGivenMessage(t *testing.T) {
	dir := split(t)
	res, err := Merge(dir, "feature", opts("combine the work\n\nlong text  \n\n"))
	if err != nil {
		t.Fatal(err)
	}
	mc, _ := commit.Read(rd(dir), res.To)
	if mc.Message != "combine the work\n\nlong text\n" { // trailing blanks dropped, one final newline
		t.Errorf("message = %q", mc.Message)
	}
}

func TestThreeWayMergeOfTheSameChangeOnBothSides(t *testing.T) {
	dir := split(t)
	// main makes exactly feature's change to a.txt too: no conflict.
	put(t, dir, "a.txt", "feature a")
	save(t, dir, "same change", "a.txt")
	if _, err := Merge(dir, "feature", opts("")); err != nil {
		t.Fatal(err)
	}
	if read(t, dir, "a.txt") != "feature a" {
		t.Error("a.txt")
	}
	clean(t, dir)
}

func TestConflictsRefuseAndChangeNothing(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, dir string) // on main, after split()
		path  string
	}{
		{"modified differently", func(t *testing.T, dir string) { put(t, dir, "a.txt", "main a"); save(t, dir, "x", "a.txt") }, "a.txt"},
		{"modified here, deleted there", func(t *testing.T, dir string) { put(t, dir, "c.txt", "main c"); save(t, dir, "x", "c.txt") }, "c.txt"},
		{"added differently", func(t *testing.T, dir string) { put(t, dir, "f.txt", "main f"); save(t, dir, "x", "f.txt") }, "f.txt"},
		{"file here, folder there", func(t *testing.T, dir string) {
			// feature will add a folder "g/h.txt"; main adds a FILE "g".
			put(t, dir, "g", "a file")
			save(t, dir, "x", "g")
		}, "g"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := split(t)
			if c.name == "file here, folder there" {
				switchTo(t, dir, "feature")
				put(t, dir, "g/h.txt", "in a folder")
				save(t, dir, "folder", "g")
				switchTo(t, dir, "main")
			}
			c.setup(t, dir)
			before := snapshot(t, dir)
			mainTip, featureTip := tip(t, dir, "main"), tip(t, dir, "feature")
			_, err := Merge(dir, "feature", opts(""))
			if !errors.Is(err, ErrConflicts) || !strings.Contains(err.Error(), `"`+c.path+`"`) && !strings.Contains(err.Error(), c.path) {
				t.Fatalf("err = %v, want ErrConflicts naming %s", err, c.path)
			}
			if snapshot(t, dir) != before || tip(t, dir, "main") != mainTip || tip(t, dir, "feature") != featureTip {
				t.Error("a conflicting merge changed files, index or a branch")
			}
			clean(t, dir)
		})
	}
}

func TestConflictErrorNamesFiveAndCountsTheRest(t *testing.T) {
	var cs []Conflict
	for _, p := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		cs = append(cs, Conflict{Path: p, Reason: reasonBothChanged})
	}
	err := conflictError(cs)
	if !errors.Is(err, ErrConflicts) || !strings.Contains(err.Error(), "7 path(s)") ||
		!strings.Contains(err.Error(), `"e"`) || strings.Contains(err.Error(), `"f"`) || !strings.Contains(err.Error(), "and 2 more") {
		t.Errorf("err = %v", err)
	}
}

func TestThreeWayMergeRefusals(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		opt   Options
		want  error
	}{
		{"modified tracked file", func(t *testing.T, dir string) { put(t, dir, "b.txt", "edited") }, opts(""), checkout.ErrDirty},
		{"untracked file in the way", func(t *testing.T, dir string) { put(t, dir, "f.txt", "mine") }, opts(""), checkout.ErrConflict},
		{"stale branch lock", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(rd(dir), "refs", "heads", "main.lock"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}, opts(""), refs.ErrLocked},
		{"no author", func(t *testing.T, dir string) {}, Options{Now: mergeTime}, nil},
		{"message that is only blanks", func(t *testing.T, dir string) {}, opts(" \n"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := split(t)
			c.setup(t, dir)
			before := snapshot(t, dir)
			mainTip := tip(t, dir, "main")
			_, err := Merge(dir, "feature", c.opt)
			if err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if snapshot(t, dir) != before || tip(t, dir, "main") != mainTip {
				t.Error("a refused merge changed files, index or the branch")
			}
		})
	}
}

// A conflict-free merge where an untracked file that is NOT in the way survives.
func TestThreeWayMergeKeepsUnrelatedUntrackedFiles(t *testing.T) {
	dir := split(t)
	put(t, dir, "notes.txt", "mine")
	if _, err := Merge(dir, "feature", opts("")); err != nil {
		t.Fatal(err)
	}
	if read(t, dir, "notes.txt") != "mine" {
		t.Error("an untracked file was lost")
	}
}

// Each side merged the other: two equally good bases. Refused, nothing changes.
func TestCrissCrossIsRefused(t *testing.T) {
	dir := split(t)
	// main merges feature, feature merges the old main: both branches now have a merge commit
	// whose parents are the same two commits.
	oldMain := tip(t, dir, "main")
	if _, err := Merge(dir, "feature", opts("m1")); err != nil {
		t.Fatal(err)
	}
	mainMerge := tip(t, dir, "main")
	// Make feature a merge of (feature, oldMain) by hand: the reverse order of the same pair.
	fc, _ := commit.Read(rd(dir), mainMerge)
	rev := fc
	rev.Parents = []string{tip(t, dir, "feature"), oldMain}
	rev.Message = "m2\n"
	revID, err := commit.Write(rd(dir), rev)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rd(dir), "refs", "heads", "feature"), []byte(revID+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Work on top of both so they diverge again.
	put(t, dir, "z1.txt", "1")
	save(t, dir, "main z", "z1.txt")
	// feature's working files do not matter for the refusal, which happens before any check of them.
	before := snapshot(t, dir)
	_, err = Merge(dir, "feature", opts(""))
	if !errors.Is(err, commit.ErrAmbiguousMergeBase) {
		t.Fatalf("err = %v, want ErrAmbiguousMergeBase", err)
	}
	if snapshot(t, dir) != before {
		t.Error("a refused merge changed the repository")
	}
}

// A merged result with no files at all is still a valid commit (the empty tree).
func TestThreeWayMergeThatDeletesEverything(t *testing.T) {
	dir := project(t)
	put(t, dir, "x.txt", "x")
	save(t, dir, "one", "x.txt")
	if _, err := refs.Create(rd(dir), "gone"); err != nil {
		t.Fatal(err)
	}
	switchTo(t, dir, "gone")
	remove(t, dir, "x.txt")
	// an empty index cannot be committed with Do, so write the commit by hand
	emptyTree, err := store.WriteObject(rd(dir), store.KindTree, nil)
	if err != nil {
		t.Fatal(err)
	}
	parent := tip(t, dir, "gone")
	id, err := commit.Write(rd(dir), commit.Commit{Tree: emptyTree, Parents: []string{parent},
		Author: commit.Identity{Name: "T", Email: "t@example.com"}, Time: 1700000000, Zone: "+0000", Message: "delete all\n"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rd(dir), "refs", "heads", "gone"), []byte(id+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	switchTo(t, dir, "main")
	put(t, dir, "y.txt", "y")
	save(t, dir, "main adds y", "y.txt")
	if _, err := Merge(dir, "gone", opts("")); err != nil {
		t.Fatal(err)
	}
	if exists(dir, "x.txt") || read(t, dir, "y.txt") != "y" {
		t.Error("files after the merge are wrong")
	}
	clean(t, dir)
}
