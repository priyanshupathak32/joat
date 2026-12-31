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
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/status"
	"github.com/priyanshupathak32/joat/internal/store"
)

func rd(dir string) string { return filepath.Join(dir, repo.DirName) }

func project(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := repo.Init(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func put(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(dir, rel string) bool {
	_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil
}

var clock = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

func save(t *testing.T, dir, msg string, paths ...string) {
	t.Helper()
	if _, err := stage.Add(dir, paths); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Minute)
	if _, err := commit.Do(rd(dir), commit.Input{
		Author: commit.Identity{Name: "T", Email: "t@example.com"}, Message: msg, Now: clock}); err != nil {
		t.Fatal(err)
	}
}

func switchTo(t *testing.T, dir, branch string) {
	t.Helper()
	if _, err := checkout.Switch(dir, branch); err != nil {
		t.Fatal(err)
	}
}

func dropFromIndex(t *testing.T, dir string, paths ...string) {
	t.Helper()
	ix, err := index.Read(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		ix.Remove(p)
	}
	if err := ix.Write(rd(dir)); err != nil {
		t.Fatal(err)
	}
}

func tip(t *testing.T, dir, branch string) string {
	t.Helper()
	id, found, err := refs.Branch(rd(dir), branch)
	if err != nil || !found {
		t.Fatalf("branch %s: %v, found %v", branch, err, found)
	}
	return id
}

// ahead builds main (a.txt, sub/b.txt, gone.txt) with one commit and feature, two commits
// ahead of it (a.txt changed, sub/b.txt and gone.txt removed, new/deep/c.txt added); it
// is left on main.
func ahead(t *testing.T) string {
	t.Helper()
	dir := project(t)
	put(t, dir, "a.txt", "main a")
	put(t, dir, "sub/b.txt", "main b")
	put(t, dir, "gone.txt", "g")
	save(t, dir, "one", "a.txt", "sub", "gone.txt")
	if _, err := refs.Create(rd(dir), "feature"); err != nil {
		t.Fatal(err)
	}
	switchTo(t, dir, "feature")
	put(t, dir, "a.txt", "feature a")
	put(t, dir, "new/deep/c.txt", "feature c")
	save(t, dir, "two", "a.txt", "new")
	os.Remove(filepath.Join(dir, "sub", "b.txt"))
	os.Remove(filepath.Join(dir, "gone.txt"))
	dropFromIndex(t, dir, "sub/b.txt", "gone.txt") // "joat add" cannot stage a removal yet
	put(t, dir, "d.txt", "feature d")
	save(t, dir, "three", "d.txt")
	switchTo(t, dir, "main")
	return dir
}

func clean(t *testing.T, dir string) {
	t.Helper()
	st, err := status.Compute(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Added)+len(st.Changed)+len(st.Removed)+len(st.Modified)+len(st.Deleted)+len(st.Untracked) != 0 {
		t.Errorf("status not clean: %+v", st)
	}
}

// snapshot lists every file outside objects with its content, plus the branch files.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	var sb strings.Builder
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		rel, _ := filepath.Rel(dir, p)
		if strings.Contains(rel, "objects") || strings.Contains(rel, ".lock") {
			return nil
		}
		sb.WriteString(rel + "\n")
		if d != nil && d.Type().IsRegular() {
			b, _ := os.ReadFile(p)
			sb.Write(b)
			sb.WriteString("\n")
		}
		return nil
	})
	return sb.String()
}

func TestFastForwardMovesFilesIndexAndBranch(t *testing.T) {
	dir := ahead(t)
	featureTip, mainTip := tip(t, dir, "feature"), tip(t, dir, "main")
	res, err := Merge(dir, "feature", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.FastForward || res.UpToDate || res.From != mainTip || res.To != featureTip || res.Written != 3 || res.Removed != 2 || res.Current != "main" {
		t.Errorf("result = %+v, want a fast-forward main %s -> %s, 3 written, 2 removed", res, mainTip, featureTip)
	}
	if got := tip(t, dir, "main"); got != featureTip {
		t.Errorf("main = %s, want the feature tip %s", got, featureTip)
	}
	if got := tip(t, dir, "feature"); got != featureTip {
		t.Errorf("feature moved to %s", got)
	}
	if head, _ := refs.Head(rd(dir)); head != "main" {
		t.Errorf("HEAD = %q, want main (a merge does not switch branches)", head)
	}
	if read(t, dir, "a.txt") != "feature a" || read(t, dir, "new/deep/c.txt") != "feature c" || read(t, dir, "d.txt") != "feature d" ||
		exists(dir, "sub") || exists(dir, "gone.txt") {
		t.Error("working files do not match the feature branch")
	}
	clean(t, dir) // the index matches too
	// The history of main is now the history of feature.
	var n int
	if err := commit.Walk(rd(dir), tip(t, dir, "main"), 0, func(string, commit.Commit) error { n++; return nil }); err != nil || n != 3 {
		t.Errorf("walk of main: %d commits, %v; want 3", n, err)
	}
}

func TestAlreadyUpToDate(t *testing.T) {
	dir := ahead(t)
	// main is behind feature: merging main INTO feature has nothing to do.
	switchTo(t, dir, "feature")
	before := snapshot(t, dir)
	for _, branch := range []string{"main", "feature"} { // an ancestor, and itself
		res, err := Merge(dir, branch, Options{})
		if err != nil || !res.UpToDate || res.FastForward {
			t.Errorf("Merge(%s) = %+v, %v; want up to date", branch, res, err)
		}
	}
	if snapshot(t, dir) != before {
		t.Error("an up-to-date merge changed the repository")
	}
	// Two branches at the same commit.
	if _, err := refs.Create(rd(dir), "twin"); err != nil {
		t.Fatal(err)
	}
	if res, err := Merge(dir, "twin", Options{}); err != nil || !res.UpToDate {
		t.Errorf("Merge(twin) = %+v, %v; want up to date", res, err)
	}
	// Up to date even with local changes: it writes nothing, so nothing can be lost.
	put(t, dir, "a.txt", "edited")
	dirty := snapshot(t, dir)
	if res, err := Merge(dir, "main", Options{}); err != nil || !res.UpToDate {
		t.Errorf("dirty tree, ancestor: %+v, %v; want up to date", res, err)
	}
	if snapshot(t, dir) != dirty {
		t.Error("an up-to-date merge with a dirty tree changed the repository")
	}
}

func TestFastForwardRefusals(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		want  error
	}{
		{"modified file", func(t *testing.T, dir string) { put(t, dir, "a.txt", "edited") }, checkout.ErrDirty},
		{"staged file", func(t *testing.T, dir string) {
			put(t, dir, "staged.txt", "x")
			if _, err := stage.Add(dir, []string{"staged.txt"}); err != nil {
				t.Fatal(err)
			}
		}, checkout.ErrDirty},
		{"deleted file", func(t *testing.T, dir string) { os.Remove(filepath.Join(dir, "a.txt")) }, checkout.ErrDirty},
		{"untracked file in the way", func(t *testing.T, dir string) { put(t, dir, "d.txt", "mine") }, checkout.ErrConflict},
		{"untracked file where a folder is needed", func(t *testing.T, dir string) { put(t, dir, "new", "a file") }, checkout.ErrConflict},
		{"missing blob", func(t *testing.T, dir string) {
			// d.txt exists only on feature; delete its blob.
			id := store.HashBlob([]byte("feature d"))
			if err := os.Remove(filepath.Join(rd(dir), "objects", id[:2], id[2:])); err != nil {
				t.Fatal(err)
			}
		}, store.ErrNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := ahead(t)
			c.setup(t, dir)
			before := snapshot(t, dir)
			mainTip := tip(t, dir, "main")
			_, err := Merge(dir, "feature", Options{})
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if snapshot(t, dir) != before || tip(t, dir, "main") != mainTip {
				t.Error("a refused merge changed files, index, HEAD or the branch")
			}
		})
	}
}

func TestUntrackedFilesNotInTheWaySurvive(t *testing.T) {
	dir := ahead(t)
	put(t, dir, "notes.txt", "mine")
	if _, err := Merge(dir, "feature", Options{}); err != nil {
		t.Fatal(err)
	}
	if read(t, dir, "notes.txt") != "mine" {
		t.Error("an untracked file was lost")
	}
}

func TestBranchNameErrors(t *testing.T) {
	dir := ahead(t)
	before := snapshot(t, dir)
	// A different spelling of the current branch is refused for that reason, on every file
	// system (not by luck of the file system being case-sensitive).
	if _, err := Merge(dir, "Main", Options{}); !errors.Is(err, checkout.ErrNoSuchBranch) || !strings.Contains(err.Error(), "is spelled") {
		t.Errorf("Merge(Main) = %v, want the 'is spelled' refusal", err)
	}
	for _, name := range []string{"nosuch", "Main", "bad name/..", "-x", ""} {
		if _, err := Merge(dir, name, Options{}); err == nil {
			t.Errorf("Merge(%q) succeeded", name)
		}
	}
	if _, err := Merge(dir, "nosuch", Options{}); !errors.Is(err, checkout.ErrNoSuchBranch) {
		t.Errorf("unknown branch: %v, want ErrNoSuchBranch", err)
	}
	if snapshot(t, dir) != before {
		t.Error("a refused merge changed the repository")
	}
	// Outside a repository.
	if _, err := Merge(t.TempDir(), "main", Options{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("outside a repository: %v, want ErrNotRepo", err)
	}
}

// From a branch with no commits (HEAD names a branch whose file does not exist) to a branch
// with commits: an empty tree moves forward to the branch.
func TestFastForwardFromABranchWithNoCommits(t *testing.T) {
	dir := ahead(t)
	if err := refs.SetHead(rd(dir), "empty"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a.txt", "sub", "gone.txt"} {
		os.RemoveAll(filepath.Join(dir, f))
	}
	if err := index.New().Write(rd(dir)); err != nil {
		t.Fatal(err)
	}
	clean(t, dir)
	res, err := Merge(dir, "feature", Options{})
	if err != nil || !res.FastForward || res.From != "" {
		t.Fatalf("Merge = %+v, %v; want a fast-forward from no commits", res, err)
	}
	if tip(t, dir, "empty") != tip(t, dir, "feature") || read(t, dir, "a.txt") != "feature a" {
		t.Error("the empty branch did not move to feature's files and commit")
	}
	clean(t, dir)
}

// A stale lock file (a crash left it) must be found BEFORE any file changes: the merge fails
// with ErrLocked and files, index and branches are exactly as they were, so deleting the lock
// and running the merge again just works.
func TestStaleBranchLockIsFoundBeforeAnyFileChanges(t *testing.T) {
	dir := ahead(t)
	lock := filepath.Join(rd(dir), "refs", "heads", "main.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	mainTip := tip(t, dir, "main")
	if _, err := Merge(dir, "feature", Options{}); !errors.Is(err, refs.ErrLocked) {
		t.Fatalf("err = %v, want ErrLocked", err)
	}
	if snapshot(t, dir) != before || tip(t, dir, "main") != mainTip {
		t.Error("a merge refused for a stale lock changed files, index or the branch")
	}
	clean(t, dir)
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if res, err := Merge(dir, "feature", Options{}); err != nil || !res.FastForward {
		t.Errorf("after deleting the lock: %+v, %v; want a fast-forward", res, err)
	}
}

func TestUnrelatedHistoriesAreDiverged(t *testing.T) {
	dir := ahead(t)
	// A branch whose only commit has no parent in common with main.
	id := rootCommit(t, dir)
	if err := os.WriteFile(filepath.Join(rd(dir), "refs", "heads", "island"), []byte(id+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	if _, err := Merge(dir, "island", opts("")); !errors.Is(err, ErrDiverged) {
		t.Errorf("err = %v, want ErrDiverged", err)
	}
	if snapshot(t, dir) != before {
		t.Error("a refused merge changed the repository")
	}
}

// rootCommit writes a commit with no parents and an empty tree straight into the store.
func rootCommit(t *testing.T, dir string) string {
	t.Helper()
	treeID, err := store.WriteObject(rd(dir), store.KindTree, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := commit.Encode(commit.Commit{Tree: treeID, Author: commit.Identity{Name: "T", Email: "t@example.com"},
		Time: 1700000000, Zone: "+0000", Message: "island\n"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.WriteObject(rd(dir), store.KindCommit, body)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// A file whose stored copy is lost is not deleted or replaced by any kind of merge; a refused
// merge leaves no record, and the advice in the message works (M001-H1c1).
func TestMergeKeepsTheLastReadableCopy(t *testing.T) {
	// clean.txt is replaced, f is changed on both sides, copy.txt is a new copy of keep.txt.
	forked := func(ours, theirs string) func(t *testing.T) string {
		return func(t *testing.T) string {
			return fork(t, files{"f": lines, "clean.txt": "base", "keep.txt": "keep"},
				files{"f": ours}, files{"f": theirs, "clean.txt": "theirs", "copy.txt": "keep"})
		}
	}
	const oursApart, oursClash = "ONE\n2\n3\n4\n5\n", "1\n2\nours\n4\n5\n"
	apart := forked(oursApart, "1\n2\n3\n4\nFIVE\n")
	clash := forked(oursClash, "1\n2\ntheirs\n4\n5\n")
	for name, tc := range map[string]struct {
		make    func(t *testing.T) string
		path    string // the file whose stored copy is lost
		content string
		stops   bool // the merge ends in conflicts once the copy is back
	}{
		"fast-forward, deleted":           {ahead, "sub/b.txt", "main b", false},
		"fast-forward, replaced":          {ahead, "a.txt", "main a", false},
		"merge commit, replaced":          {apart, "clean.txt", "base", false},
		"merge commit, changed on both":   {apart, "f", oursApart, false},
		"merge commit, kept and copied":   {apart, "keep.txt", "keep", false},
		"conflicts, replaced":             {clash, "clean.txt", "base", true},
		"conflicts, changed on both":      {clash, "f", oursClash, true},
		"conflicts, copied to a new file": {clash, "keep.txt", "keep", true},
	} {
		for _, damage := range []string{"missing", "corrupt"} {
			t.Run(name+", "+damage, func(t *testing.T) {
				dir := tc.make(t)
				id := store.HashBlob([]byte(tc.content))
				object := filepath.Join(rd(dir), "objects", id[:2], id[2:])
				if err := os.Remove(object); err != nil {
					t.Fatal(err)
				}
				if damage == "corrupt" {
					if err := os.WriteFile(object, []byte("junk"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				before, tipBefore := snapshot(t, dir), tip(t, dir, "main")
				_, err := Merge(dir, "feature", opts(""))
				if !errors.Is(err, checkout.ErrLastCopy) || !strings.Contains(err.Error(), "joat add on \""+tc.path+"\"") {
					t.Fatalf("err = %v, want ErrLastCopy with advice for %s", err, tc.path)
				}
				if snapshot(t, dir) != before || tip(t, dir, "main") != tipBefore || exists(dir, ".joat/MERGE_STATE") {
					t.Error("a refused merge changed something")
				}

				if damage == "corrupt" {
					if err := os.Remove(object); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := stage.Add(dir, []string{tc.path}); err != nil {
					t.Fatal(err)
				}
				_, err = Merge(dir, "feature", opts(""))
				if tc.stops != errors.Is(err, ErrConflicts) || (!tc.stops && err != nil) {
					t.Fatalf("after storing the file again: %v", err)
				}
			})
		}
	}
}

// A merge commit cannot name a missing blob, so a file the merge leaves alone matters too.
func TestMergeCommitNeedsTheFilesItKeeps(t *testing.T) {
	dir := fork(t, files{"f": lines, "keep.txt": "keep"}, files{"ours.txt": "o"}, files{"theirs.txt": "t"})
	id := store.HashBlob([]byte("keep"))
	if err := os.Remove(filepath.Join(rd(dir), "objects", id[:2], id[2:])); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	if _, err := Merge(dir, "feature", opts("")); !errors.Is(err, checkout.ErrLastCopy) || !strings.Contains(err.Error(), "keep.txt") {
		t.Fatalf("err = %v, want ErrLastCopy naming keep.txt", err)
	}
	if snapshot(t, dir) != before {
		t.Error("a refused merge changed something")
	}
	if _, err := stage.Add(dir, []string{"keep.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(dir, "feature", opts("")); err != nil {
		t.Fatal(err)
	}
}
