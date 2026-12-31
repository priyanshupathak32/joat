package checkout

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/packtest"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/status"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// project makes a repository in a fresh folder and returns the folder.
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

var clock = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

// save stages the paths and commits.
func save(t *testing.T, dir, msg string, paths ...string) {
	t.Helper()
	if _, err := stage.Add(dir, paths); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Minute)
	if _, err := commit.Do(filepath.Join(dir, repo.DirName), commit.Input{
		Author: commit.Identity{Name: "T", Email: "t@example.com"}, Message: msg, Now: clock}); err != nil {
		t.Fatal(err)
	}
}

func rd(dir string) string { return filepath.Join(dir, repo.DirName) }

// twoBranches builds main (a.txt, sub/b.txt, gone.txt) and dev (a.txt changed, sub/b.txt
// removed, new/deep/c.txt added), left on main.
func twoBranches(t *testing.T) string {
	t.Helper()
	dir := project(t)
	put(t, dir, "a.txt", "main a")
	put(t, dir, "sub/b.txt", "main b")
	put(t, dir, "gone.txt", "g")
	save(t, dir, "one", "a.txt", "sub", "gone.txt")
	if _, err := refs.Create(rd(dir), "dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := Switch(dir, "dev"); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "a.txt", "dev a")
	put(t, dir, "new/deep/c.txt", "dev c")
	os.Remove(filepath.Join(dir, "sub", "b.txt"))
	os.Remove(filepath.Join(dir, "gone.txt"))
	// "joat add" only adds; staging a removal is not built yet, so commit the tree through a rewritten index.
	dropFromIndex(t, dir, "sub/b.txt", "gone.txt")
	save(t, dir, "two", "a.txt", "new")
	if _, err := Switch(dir, "main"); err != nil {
		t.Fatal(err)
	}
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

func TestSwitchChangesFilesIndexAndHeadAndBack(t *testing.T) {
	dir := twoBranches(t)
	clean(t, dir)
	if read(t, dir, "a.txt") != "main a" || !exists(dir, "sub/b.txt") || !exists(dir, "gone.txt") || exists(dir, "new") {
		t.Fatal("setup: main does not hold the main files")
	}

	res, err := Switch(dir, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if res.Written != 2 || res.Removed != 2 || res.Already {
		t.Errorf("result = %+v, want 2 written, 2 removed", res)
	}
	if read(t, dir, "a.txt") != "dev a" || read(t, dir, "new/deep/c.txt") != "dev c" || exists(dir, "sub") || exists(dir, "gone.txt") {
		t.Error("dev files wrong after the switch (the empty folder sub should be gone)")
	}
	if head, _ := refs.Head(rd(dir)); head != "dev" {
		t.Errorf("HEAD = %q", head)
	}
	clean(t, dir)

	if _, err := Switch(dir, "main"); err != nil {
		t.Fatal(err)
	}
	if read(t, dir, "a.txt") != "main a" || read(t, dir, "sub/b.txt") != "main b" || read(t, dir, "gone.txt") != "g" || exists(dir, "new") {
		t.Error("switching back did not restore main")
	}
	clean(t, dir)
}

func TestSameBranchIsANoOpEvenWhenDirty(t *testing.T) {
	dir := twoBranches(t)
	put(t, dir, "a.txt", "edited")
	res, err := Switch(dir, "main")
	if err != nil || !res.Already {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if read(t, dir, "a.txt") != "edited" {
		t.Error("the file was touched")
	}
}

// snapshot captures everything a refused checkout must leave alone.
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

func TestRefusalsChangeNothing(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		want  error
	}{
		{"modified file", func(t *testing.T, dir string) { put(t, dir, "a.txt", "edited") }, ErrDirty},
		{"deleted file", func(t *testing.T, dir string) { os.Remove(filepath.Join(dir, "gone.txt")) }, ErrDirty},
		{"staged file", func(t *testing.T, dir string) {
			put(t, dir, "a.txt", "staged")
			if _, err := stage.Add(dir, []string{"a.txt"}); err != nil {
				t.Fatal(err)
			}
		}, ErrDirty},
		{"untracked file where dev needs a file", func(t *testing.T, dir string) { put(t, dir, "new/deep/c.txt", "mine") }, ErrConflict},
		{"untracked file where dev needs a folder", func(t *testing.T, dir string) { put(t, dir, "new", "mine") }, ErrConflict},
		{"untracked file where a nested folder is needed", func(t *testing.T, dir string) {
			put(t, dir, "new/deep", "mine")
		}, ErrConflict},
		{"empty untracked folder where dev needs a file", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, "new", "deep", "c.txt"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, ErrConflict},
		{"untracked folder with a file where dev needs a file", func(t *testing.T, dir string) {
			put(t, dir, "new/deep/c.txt/mine.txt", "mine")
		}, ErrConflict},
		{"a link where dev needs a file", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, "new", "deep"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("elsewhere", filepath.Join(dir, "new", "deep", "c.txt")); err != nil {
				t.Skip("cannot make a symlink here")
			}
		}, ErrConflict},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := twoBranches(t)
			c.setup(t, dir)
			before, headBefore := snapshot(t, dir), ""
			if b, err := os.ReadFile(filepath.Join(rd(dir), "HEAD")); err == nil {
				headBefore = string(b)
			}
			_, err := Switch(dir, "dev")
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if after := snapshot(t, dir); after != before {
				t.Errorf("a refused checkout changed the folder:\nbefore:\n%s\nafter:\n%s", before, after)
			}
			if b, _ := os.ReadFile(filepath.Join(rd(dir), "HEAD")); string(b) != headBefore {
				t.Error("HEAD changed")
			}
		})
	}
}

func TestUntrackedFilesNotInTheWaySurvive(t *testing.T) {
	dir := twoBranches(t)
	put(t, dir, "notes.txt", "mine")
	put(t, dir, "sub/extra.txt", "mine too") // inside a folder dev empties of tracked files
	if _, err := Switch(dir, "dev"); err != nil {
		t.Fatal(err)
	}
	if read(t, dir, "notes.txt") != "mine" || read(t, dir, "sub/extra.txt") != "mine too" {
		t.Error("an untracked file was lost")
	}
	if exists(dir, "sub/b.txt") {
		t.Error("tracked file sub/b.txt should be gone")
	}
}

func TestFolderBecomesFileAndFileBecomesFolder(t *testing.T) {
	dir := project(t)
	put(t, dir, "x/inner.txt", "i")
	put(t, dir, "y", "plain")
	save(t, dir, "one", "x", "y")
	if _, err := refs.Create(rd(dir), "other"); err != nil {
		t.Fatal(err)
	}
	if _, err := Switch(dir, "other"); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(dir, "x"))
	os.Remove(filepath.Join(dir, "y"))
	put(t, dir, "x", "now a file")
	put(t, dir, "y/inner.txt", "now a folder")
	dropFromIndex(t, dir, "x/inner.txt", "y")
	save(t, dir, "two", "x", "y")

	if _, err := Switch(dir, "main"); err != nil {
		t.Fatal(err)
	}
	if read(t, dir, "x/inner.txt") != "i" || read(t, dir, "y") != "plain" {
		t.Error("main not restored")
	}
	clean(t, dir)
	if _, err := Switch(dir, "other"); err != nil {
		t.Fatal(err)
	}
	if read(t, dir, "x") != "now a file" || read(t, dir, "y/inner.txt") != "now a folder" {
		t.Error("other not restored")
	}
	clean(t, dir)
}

func TestUnknownAndInvalidBranchesAndOutsideARepository(t *testing.T) {
	dir := twoBranches(t)
	if _, err := Switch(dir, "nope"); !errors.Is(err, ErrNoSuchBranch) {
		t.Errorf("unknown branch: %v", err)
	}
	for _, bad := range []string{"", "-x", "a/b", "x.lock"} {
		if _, err := Switch(dir, bad); err == nil {
			t.Errorf("Switch(%q) succeeded", bad)
		}
	}
	if _, err := Switch(t.TempDir(), "main"); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("outside a repository: %v", err)
	}
}

// A damaged copy in a pack: nothing may tell a person to delete the pack, which holds
// everything else, or a loose file that does not exist. The advice is only "joat add", and it
// works.
func TestAdviceForADamagedPackedCopy(t *testing.T) {
	t.Run("content", func(t *testing.T) {
		adviceForADamagedPackedCopy(t, func(dir, id string) { packtest.All(t, rd(dir), id) })
	})
	t.Run("size", func(t *testing.T) {
		adviceForADamagedPackedCopy(t, func(dir, id string) { packtest.FalseSize(t, rd(dir), id) })
	})
}

func adviceForADamagedPackedCopy(t *testing.T, damage func(dir, id string)) {
	dir := twoBranches(t)
	damage(dir, blobID(t, dir, "main", "a.txt"))
	before := snapshot(t, dir)
	_, err := Switch(dir, "dev")
	if !errors.Is(err, ErrLastCopy) || !strings.Contains(err.Error(), `run joat add on "a.txt"`) || strings.Contains(err.Error(), "delete") {
		t.Fatalf("err = %v", err)
	}
	if snapshot(t, dir) != before {
		t.Error("the refused switch changed something")
	}
	if _, err := stage.Add(dir, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Switch(dir, "dev"); err != nil {
		t.Errorf("after following the advice: %v", err)
	}
}

func TestMissingTargetBlobIsFoundBeforeAnyChange(t *testing.T) {
	dir := twoBranches(t)
	id := blobID(t, dir, "dev", "new/deep/c.txt")
	path := filepath.Join(rd(dir), "objects", id[:2], id[2:])
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	if _, err := Switch(dir, "dev"); err == nil {
		t.Fatal("Switch succeeded with a missing blob")
	}
	if snapshot(t, dir) != before {
		t.Error("the folder changed although a blob was missing")
	}
}

func TestCorruptTargetBlobIsFoundBeforeAnyChange(t *testing.T) {
	dir := twoBranches(t)
	id := blobID(t, dir, "dev", "new/deep/c.txt")
	path := filepath.Join(rd(dir), "objects", id[:2], id[2:])
	if err := os.Chmod(path, 0o644); err != nil { // objects are stored read-only
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not a valid object"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	if _, err := Switch(dir, "dev"); err == nil {
		t.Fatal("Switch succeeded with a corrupt blob")
	}
	if snapshot(t, dir) != before {
		t.Error("the folder changed although a blob was corrupt")
	}
}

// blobID returns the blob ID of path in the tip of the branch.
func blobID(t *testing.T, dir, branch, path string) string {
	t.Helper()
	tip, _, err := refs.Branch(rd(dir), branch)
	if err != nil {
		t.Fatal(err)
	}
	c, err := commit.Read(rd(dir), tip)
	if err != nil {
		t.Fatal(err)
	}
	files, err := tree.Flatten(rd(dir), c.Tree)
	if err != nil {
		t.Fatal(err)
	}
	return files[path]
}

// dropFromIndex unstages paths ("joat add" cannot stage a deletion yet).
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

func TestRelativeProjectPathPrunesEmptiedFolders(t *testing.T) {
	// The command line passes "."; emptied folders must still be removed.
	dir := twoBranches(t)
	t.Chdir(dir)
	if _, err := Switch(".", "dev"); err != nil {
		t.Fatal(err)
	}
	if exists(dir, "sub") {
		t.Error("the emptied folder sub was left behind")
	}
	if _, err := Switch(".", "main"); err != nil {
		t.Fatal(err)
	}
	clean(t, dir)
}

func TestFolderBecomesFileFromARelativePath(t *testing.T) {
	dir := project(t)
	put(t, dir, "x/inner.txt", "i")
	save(t, dir, "one", "x")
	if _, err := refs.Create(rd(dir), "other"); err != nil {
		t.Fatal(err)
	}
	if _, err := Switch(dir, "other"); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(dir, "x"))
	put(t, dir, "x", "now a file")
	dropFromIndex(t, dir, "x/inner.txt")
	save(t, dir, "two", "x")
	t.Chdir(dir)
	if _, err := Switch(".", "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := Switch(".", "other"); err != nil {
		t.Fatal(err)
	}
	if read(t, dir, "x") != "now a file" {
		t.Error("x is not the file")
	}
	clean(t, dir)
}

func TestMoreRefusalsChangeNothing(t *testing.T) {
	dir := twoBranches(t)
	head := filepath.Join(rd(dir), "HEAD")
	check := func(name string, do func() error) {
		t.Helper()
		before := snapshot(t, dir)
		if err := do(); err == nil {
			t.Errorf("%s: Switch succeeded", name)
		}
		if snapshot(t, dir) != before {
			t.Errorf("%s: a refused checkout changed the folder", name)
		}
	}
	check("unknown branch", func() error { _, err := Switch(dir, "nope"); return err })
	check("invalid name", func() error { _, err := Switch(dir, "a/b"); return err })

	// A branch file naming a missing commit.
	if err := os.WriteFile(filepath.Join(rd(dir), "refs", "heads", "ghost"), []byte(strings.Repeat("a", 64)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	check("missing commit", func() error { _, err := Switch(dir, "ghost"); return err })

	// A branch file naming a blob instead of a commit.
	blob := blobID(t, dir, "dev", "a.txt")
	if err := os.WriteFile(filepath.Join(rd(dir), "refs", "heads", "wrongkind"), []byte(blob+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	check("blob instead of commit", func() error { _, err := Switch(dir, "wrongkind"); return err })

	// Detached and corrupt HEAD.
	good, _ := os.ReadFile(head)
	if err := os.WriteFile(head, []byte(blob+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	check("detached HEAD", func() error { _, err := Switch(dir, "dev"); return err })
	if err := os.WriteFile(head, []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	check("corrupt HEAD", func() error { _, err := Switch(dir, "dev"); return err })
	os.WriteFile(head, good, 0o644)
}

func TestFromABranchWithNoCommits(t *testing.T) {
	dir := twoBranches(t)
	// Point HEAD at a branch that has no file yet: an orphan branch with nothing staged.
	if err := refs.SetHead(rd(dir), "orphan"); err != nil {
		t.Fatal(err)
	}
	ix := index.New()
	if err := ix.Write(rd(dir)); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "a.txt"))
	os.RemoveAll(filepath.Join(dir, "sub"))
	os.Remove(filepath.Join(dir, "gone.txt"))
	if _, err := Switch(dir, "orphan"); err != nil {
		t.Fatalf("already on the orphan branch: %v", err)
	}
	res, err := Switch(dir, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if res.Written != 2 || read(t, dir, "a.txt") != "dev a" {
		t.Errorf("res = %+v", res)
	}
	clean(t, dir)
}

func TestFreshRepositoryIsAlreadyOnMain(t *testing.T) {
	dir := project(t)
	res, err := Switch(dir, "main")
	if err != nil || !res.Already {
		t.Errorf("res = %+v, err = %v", res, err)
	}
}

// RemoveFile is the last check before a deletion: whatever a caller believed, it deletes only
// a plain file reached through real folders.
func TestRemoveFileRefusesLinksAndFolders(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	for _, p := range []string{filepath.Join(outside, "f"), filepath.Join(root, "d", "f")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RemoveFile(root, "empty"); err == nil {
		t.Error("deleted a folder")
	}
	if err := RemoveFile(root, "d/f"); err != nil {
		t.Errorf("plain file: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "d")); err == nil {
		t.Error("the emptied folder is still there")
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "f"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"linkdir/f", "link"} {
		if err := RemoveFile(root, p); err == nil {
			t.Errorf("%s: deleted through or at a link", p)
		}
	}
	for _, p := range []string{filepath.Join(outside, "f"), filepath.Join(root, "link")} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s is gone", p)
		}
	}
}

func TestCreateAndSwitchCarriesUncommittedChanges(t *testing.T) {
	dir := project(t)
	head := func() string { return read(t, dir, repo.DirName+"/HEAD") }
	if err := CreateAndSwitch(dir, "dev"); !errors.Is(err, refs.ErrNoCommits) || head() != "ref: refs/heads/main\n" {
		t.Errorf("no commits: %v, HEAD %q", err, head())
	}
	put(t, dir, "a.txt", "1")
	put(t, dir, "b.txt", "1")
	save(t, dir, "first", "a.txt", "b.txt")
	put(t, dir, "a.txt", "staged")
	if _, err := stage.Add(dir, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "b.txt", "edited")
	before, err := status.Compute(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateAndSwitch(dir, "dev"); err != nil {
		t.Fatal(err)
	}
	after, err := status.Compute(dir)
	if err != nil || after.Branch != "dev" {
		t.Fatalf("status = %+v, %v", after, err)
	}
	after.Branch = before.Branch
	if !reflect.DeepEqual(before, after) || read(t, dir, "a.txt") != "staged" || read(t, dir, "b.txt") != "edited" {
		t.Errorf("changes did not carry over: %+v, want %+v", after, before)
	}
	m, _, _ := refs.Branch(rd(dir), "main")
	if d, _, _ := refs.Branch(rd(dir), "dev"); d != m {
		t.Errorf("dev at %s, main at %s", d, m)
	}
	if err := CreateAndSwitch(dir, "main"); !errors.Is(err, refs.ErrExists) || head() != "ref: refs/heads/dev\n" {
		t.Errorf("existing name: %v, HEAD %q", err, head())
	}
	if err := CreateAndSwitch(dir, "a/b"); err == nil || head() != "ref: refs/heads/dev\n" {
		t.Errorf("invalid name: %v, HEAD %q", err, head())
	}
}

func TestCreateAndSwitchReportsAFailedHeadWrite(t *testing.T) {
	dir := project(t)
	put(t, dir, "a.txt", "1")
	save(t, dir, "first", "a.txt")
	boom := errors.New("disk full")
	err := createAndSwitch(dir, "dev", func(string, string) error { return boom })
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "was created") {
		t.Errorf("err = %v", err)
	}
	if _, found, _ := refs.Branch(rd(dir), "dev"); !found || read(t, dir, repo.DirName+"/HEAD") != "ref: refs/heads/main\n" {
		t.Error("want dev to exist and main to stay current")
	}
}

// saveOn commits files (path to content) on a new branch without touching the working folder,
// so that a commit can hold names this file system cannot. It ends on the branch it began on.
func saveOn(t *testing.T, dir, branch string, files map[string]string) {
	t.Helper()
	was, err := refs.Head(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	old, err := index.Read(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	ix := index.New()
	for p, content := range files {
		id, err := store.WriteBlob(rd(dir), []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	_, cerr := refs.Create(rd(dir), branch)
	clock = clock.Add(time.Minute)
	if err := errors.Join(cerr, refs.SetHead(rd(dir), branch), ix.Write(rd(dir))); err != nil {
		t.Fatal(err)
	}
	_, derr := commit.Do(rd(dir), commit.Input{Author: commit.Identity{Name: "T", Email: "t@example.com"}, Message: branch, Now: clock})
	if err := errors.Join(derr, refs.SetHead(rd(dir), was), old.Write(rd(dir))); err != nil {
		t.Fatal(err)
	}
}

func ignoresCase(t *testing.T, dir string) bool {
	t.Helper()
	yes, err := caseInsensitive(dir)
	if err != nil {
		t.Fatal(err)
	}
	put(t, dir, "CaseProbe.tmp", "") // a second opinion on the function under test
	if got := exists(dir, "caseprobe.tmp"); got != yes {
		t.Fatalf("caseInsensitive = %v, but a real file says %v", yes, got)
	}
	if err := os.Remove(filepath.Join(dir, "CaseProbe.tmp")); err != nil {
		t.Fatal(err)
	}
	return yes
}

func mustBeClean(t *testing.T, dir string) {
	t.Helper()
	st, err := status.Compute(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(st.Added) + len(st.Changed) + len(st.Removed) + len(st.Modified) + len(st.Deleted) + len(st.Untracked); n != 0 {
		t.Errorf("status is not clean: %+v", st)
	}
}

// Where README and readme are one file, writing both would silently lose one (ADR 0030).
func TestSwitchToACommitWithNamesThatDifferOnlyInCase(t *testing.T) {
	for _, files := range []map[string]string{
		{"a.txt": "a", "README": "one", "readme": "two"},
		{"a.txt": "a", "Dir/x": "one", "dir/y": "two"},
	} {
		dir := project(t)
		put(t, dir, "a.txt", "a")
		save(t, dir, "base", "a.txt")
		saveOn(t, dir, "both", files)
		_, err := Switch(dir, "both")
		if !ignoresCase(t, dir) {
			if err != nil {
				t.Fatal(err)
			}
			for p, want := range files {
				if got := read(t, dir, p); got != want {
					t.Errorf("%s = %q, want %q", p, got, want)
				}
			}
			mustBeClean(t, dir)
			continue
		}
		if !errors.Is(err, ErrCaseClash) {
			t.Errorf("%v, want ErrCaseClash", err)
		}
		if head, err := refs.Head(rd(dir)); err != nil || head != "main" {
			t.Errorf("HEAD = %s, %v", head, err)
		}
		mustBeClean(t, dir)
	}
}

func TestCheckCaseNamesBothPaths(t *testing.T) { // the refusal itself, on every system
	err := checkCase(map[string]string{"src/Dir/x": "1", "src/dir/y": "2"}, "branch b")
	if !errors.Is(err, ErrCaseClash) || !strings.Contains(err.Error(), `"src/Dir"`) || !strings.Contains(err.Error(), `"src/dir"`) {
		t.Errorf("%v", err)
	}
	if err := checkCase(map[string]string{"Dir/x": "1", "Dir/y": "2", "dirt": "3"}, "branch b"); err != nil {
		t.Errorf("%v", err)
	}
}

func TestSwitchAcrossACaseOnlyRename(t *testing.T) {
	dir := project(t)
	put(t, dir, "README", "same")
	put(t, dir, "Dir/x.txt", "old")
	save(t, dir, "base", ".")
	saveOn(t, dir, "lower", map[string]string{"readme": "same", "dir/x.txt": "new"})
	spelled := func(want ...string) {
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
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the folder holds %v, want %v", got, want)
		}
	}
	if _, err := Switch(dir, "lower"); err != nil {
		t.Fatal(err)
	}
	spelled("dir", "readme")
	mustBeClean(t, dir)
	if got := read(t, dir, "dir/x.txt"); got != "new" {
		t.Errorf("dir/x.txt = %q", got)
	}
	if _, err := Switch(dir, "main"); err != nil {
		t.Fatal(err)
	}
	spelled("Dir", "README")
	mustBeClean(t, dir)
}

// An untracked file under another spelling is still in the way.
func TestSwitchKeepsAnUntrackedFileInAnotherCase(t *testing.T) {
	dir := project(t)
	put(t, dir, "a.txt", "a")
	save(t, dir, "base", "a.txt")
	saveOn(t, dir, "notes", map[string]string{"a.txt": "a", "notes.txt": "tracked"})
	put(t, dir, "NOTES.txt", "mine")
	_, err := Switch(dir, "notes")
	if ignoresCase(t, dir) != errors.Is(err, ErrConflict) {
		t.Errorf("%v", err)
	}
	if got := read(t, dir, "NOTES.txt"); got != "mine" {
		t.Errorf("NOTES.txt = %q", got)
	}
}

// A folder that also holds an untracked file cannot disappear, so it has to be renamed.
func TestSwitchRespellsAFolderWithUntrackedFiles(t *testing.T) {
	dir := project(t)
	put(t, dir, "Dir/Sub/x.txt", "old")
	save(t, dir, "base", ".")
	saveOn(t, dir, "lower", map[string]string{"dir/sub/x.txt": "new"})
	put(t, dir, "Dir/Sub/mine.txt", "mine")
	folds := ignoresCase(t, dir)
	if _, err := Switch(dir, "lower"); err != nil {
		t.Fatal(err)
	}
	mine := "Dir/Sub/mine.txt" // two folders on a case-sensitive system
	if folds {
		mine = "dir/sub/mine.txt"
	}
	st, err := status.Compute(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Deleted)+len(st.Modified)+len(st.Added)+len(st.Removed)+len(st.Changed) != 0 || len(st.Untracked) != 1 {
		t.Errorf("only the own file should be untracked: %+v", st)
	}
	if got, found, err := (folders{}).storedPath(dir, mine); err != nil || !found || got != mine {
		t.Errorf("stored as %q, %v, %v; want %q", got, found, err, mine)
	}
	if read(t, dir, mine) != "mine" || read(t, dir, "dir/sub/x.txt") != "new" {
		t.Error("wrong content")
	}
}

func TestBranchNamesInAnotherCase(t *testing.T) {
	dir := project(t)
	put(t, dir, "a.txt", "a")
	save(t, dir, "base", "a.txt")
	if _, err := refs.Create(rd(dir), "Dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := Switch(dir, "dev"); !errors.Is(err, ErrNoSuchBranch) {
		t.Errorf("Switch: %v, want ErrNoSuchBranch", err)
	}
	if _, err := FindBranch(rd(dir), "dev"); !errors.Is(err, ErrNoSuchBranch) {
		t.Errorf("FindBranch: %v, want ErrNoSuchBranch", err)
	}
	if err := CreateAndSwitch(dir, "dev"); !errors.Is(err, refs.ErrExists) {
		t.Errorf("CreateAndSwitch: %v, want ErrExists", err)
	}
	if head, err := refs.Head(rd(dir)); err != nil || head != "main" {
		t.Errorf("HEAD = %s, %v", head, err)
	}
}

func TestWriteFileKeepsWhatItDidNotExpect(t *testing.T) {
	dir := project(t)
	id, err := store.WriteBlob(rd(dir), []byte("from the commit"))
	if err != nil {
		t.Fatal(err)
	}
	put(t, dir, "a.txt", "already here")
	if err := writeFile(rd(dir), dir, "a.txt", id, false, ""); err == nil {
		t.Error("want a refusal")
	}
	if got := read(t, dir, "a.txt"); got != "already here" {
		t.Errorf("a.txt = %q", got)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 { // .joat and a.txt
		t.Errorf("a temp file was left: %v, %v", entries, err)
	}
	if err := writeFile(rd(dir), dir, "a.txt", id, true, ""); err != nil || read(t, dir, "a.txt") != "from the commit" {
		t.Errorf("replace: %v", err)
	}
}

// Two Unicode forms of one accented name are one file on macOS, and JoAT cannot tell
// beforehand (ADR 0030). One may not silently overwrite the other.
func TestTwoUnicodeFormsAreNeverLostSilently(t *testing.T) {
	dir := project(t)
	put(t, dir, "a.txt", "a")
	save(t, dir, "base", "a.txt")
	files := map[string]string{"a.txt": "a", "caf\u00e9": "one", "cafe\u0301": "two"}
	saveOn(t, dir, "forms", files)
	if _, err := Switch(dir, "forms"); err != nil {
		if !strings.Contains(err.Error(), "already there") {
			t.Errorf("unexpected error: %v", err)
		}
		return
	}
	for p, want := range files {
		if got := read(t, dir, p); got != want {
			t.Errorf("%q = %q, want %q", p, got, want)
		}
	}
}

// interruptedCaseRename has Dir/x and Dir/gone tracked; the target commit has dir/x and
// dir/new.
func interruptedCaseRename(t *testing.T) (dir string, from, to map[string]string) {
	t.Helper()
	dir = project(t)
	put(t, dir, "Dir/x", "x")
	put(t, dir, "Dir/gone", "gone")
	save(t, dir, "base", ".")
	id := func(content string) string {
		id, err := store.WriteBlob(rd(dir), []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	return dir, map[string]string{"Dir/x": id("x"), "Dir/gone": id("gone")},
		map[string]string{"dir/x": id("x"), "dir/new": id("new")}
}

func TestFoldersArePutBackIfTheChangeCannotStart(t *testing.T) {
	dir, from, to := interruptedCaseRename(t)
	errStop := errors.New("stop")
	if _, _, err := MoveToAfter(dir, from, to, "test", func() error { return errStop }); !errors.Is(err, errStop) {
		t.Fatalf("%v, want the error of the hook", err)
	}
	if stored, found, err := (folders{}).storedPath(dir, "Dir/x"); err != nil || !found || stored != "Dir/x" {
		t.Errorf("stored as %q, %v, %v", stored, found, err)
	}
	mustBeClean(t, dir)
}

// A crash can leave a folder in either spelling, with files of both commits in it. Undoing
// the change must still work: these files are not the person's.
func TestRestoreAfterAnInterruptedCaseRename(t *testing.T) {
	paths := []string{"Dir/gone", "Dir/x", "dir/new", "dir/x"}
	for _, folder := range []string{"Dir", "dir"} {
		dir, from, _ := interruptedCaseRename(t)
		folds := ignoresCase(t, dir)
		if folder != "Dir" {
			if err := os.Rename(filepath.Join(dir, "Dir"), filepath.Join(dir, folder)); err != nil {
				t.Fatal(err)
			}
		}
		put(t, dir, folder+"/new", "new")
		if _, err := Restore(dir, paths, from, func(Copy) {}, func() error { return nil }); err != nil {
			t.Errorf("%s: %v", folder, err)
			continue
		}
		if read(t, dir, "Dir/x") != "x" || read(t, dir, "Dir/gone") != "gone" {
			t.Errorf("%s: wrong content", folder)
		}
		if folds { // elsewhere Dir and dir are two folders, and no crash mixes them
			mustBeClean(t, dir)
		}
	}
}

func TestSpellingIsNotThatOfAHardLink(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "NEW.txt", "mine")
	if err := os.Link(filepath.Join(dir, "NEW.txt"), filepath.Join(dir, "AAA")); err != nil {
		t.Skip(err)
	}
	if !exists(dir, "new.txt") {
		return // case-sensitive: there is no second name to look up
	}
	if got, found, err := (folders{}).spelling(dir, "new.txt"); err != nil || !found || got != "NEW.txt" {
		t.Errorf("%q, %v, %v; want NEW.txt", got, found, err)
	}
}

func TestSpellingsHas(t *testing.T) {
	s := spellingsOf([]string{"Dir/Sub/x", "dir/sub/x", "docs/new"})
	for p, want := range map[string]bool{
		"Dir/Sub/x": true, "dir/sub/x": true, "dir/Sub/x": true, "Dir/sub/x": true, // half renamed
		"DIR/Sub/x": false, "Dir/SUB/x": false, "Dir/Sub/X": false,
		"docs/new": true, "DOCS/new": false, "docs/NEW": false, "docs/other": false,
	} {
		if got := s.has(p); got != want {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
}

// A repository from before ADR 0030, made on a case-sensitive system, may hold both.
func TestSwitchBetweenBranchesThatDifferOnlyInCase(t *testing.T) {
	dir := project(t)
	if ignoresCase(t, dir) {
		t.Skip("this file system cannot hold both branches")
	}
	put(t, dir, "a.txt", "a")
	save(t, dir, "base", "a.txt")
	id, _, err := refs.Branch(rd(dir), "main")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Zed", "zed"} {
		if err := refs.Update(rd(dir), name, "", id); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"Zed", "zed", "Zed"} {
		if _, err := Switch(dir, name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if head, err := refs.Head(rd(dir)); err != nil || head != name {
			t.Errorf("HEAD = %s, %v; want %s", head, err, name)
		}
	}
	if _, err := Switch(dir, "ZED"); !errors.Is(err, ErrNoSuchBranch) {
		t.Errorf("ZED: %v, want ErrNoSuchBranch", err)
	}
}

// cannotStore makes the system refuse one name, as Windows refuses NUL (ADR 0031). An
// ordinary name stands in for it, so that the test runs everywhere.
func cannotStore(t *testing.T, name string) {
	t.Helper()
	was := CanStore
	CanStore = func(p string) bool { return p != name }
	t.Cleanup(func() { CanStore = was })
}

func TestSwitchToACommitWithANameThatCannotBeStored(t *testing.T) {
	dir := project(t)
	put(t, dir, "a.txt", "a")
	save(t, dir, "base", "a.txt")
	saveOn(t, dir, "one", map[string]string{"a.txt": "1", "src/dev.c": "code"})
	saveOn(t, dir, "two", map[string]string{"a.txt": "2", "src/dev.c": "code"})
	saveOn(t, dir, "edited", map[string]string{"a.txt": "3", "src/dev.c": "new code"})
	refused := func(branch, head, a string) {
		t.Helper()
		if _, err := Switch(dir, branch); !errors.Is(err, ErrReserved) || !strings.Contains(err.Error(), `"src/dev.c"`) {
			t.Errorf("%s: %v, want ErrReserved naming the file", branch, err)
		}
		if got, err := refs.Head(rd(dir)); err != nil || got != head || read(t, dir, "a.txt") != a {
			t.Errorf("%s: something changed: HEAD = %s, %v", branch, got, err)
		}
		mustBeClean(t, dir)
	}
	t.Run("refused", func(t *testing.T) {
		cannotStore(t, "src/dev.c")
		refused("one", "main", "a")
	})
	if _, err := Switch(dir, "one"); err != nil {
		t.Fatal(err)
	}
	cannotStore(t, "src/dev.c")
	for _, b := range []string{"two", "one"} { // a file that stays as it is is not written
		if _, err := Switch(dir, b); err != nil {
			t.Errorf("%s: %v", b, err)
		}
	}
	refused("edited", "one", "1")
}

// storesAuxC tries it, so that the test below does not depend on the function it is about.
func storesAuxC(t *testing.T) bool {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "aux.c"), []byte("code"), 0o644); err != nil {
		return false
	}
	entries, err := os.ReadDir(dir) // a device leaves no file behind
	return err == nil && len(entries) == 1 && entries[0].Name() == "aux.c"
}

// Where aux.c is an ordinary file (every system but older Windows versions), a person must be
// able to leave a branch that holds it and come back, although "joat add" refuses new ones.
func TestSwitchAwayFromAnOldDeviceNameAndBack(t *testing.T) {
	if !storesAuxC(t) {
		t.Skip("aux.c is a device here")
	}
	dir := project(t)
	put(t, dir, "a.txt", "a")
	save(t, dir, "base", "a.txt")
	saveOn(t, dir, "old", map[string]string{"a.txt": "a", "aux.c": "code"})
	for _, b := range []string{"old", "main", "old"} {
		if _, err := Switch(dir, b); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
		mustBeClean(t, dir)
	}
	if got := read(t, dir, "aux.c"); got != "code" {
		t.Errorf("aux.c = %q", got)
	}
}

// The advice depends on why the name cannot be stored.
func TestTheRefusalOfAForbiddenCharacterSaysSo(t *testing.T) {
	cannotStore(t, "new/what?.txt")
	err := checkReserved([]string{"a.txt", "new/what?.txt"}, "branch b")
	if !errors.Is(err, ErrForbidden) || errors.Is(err, ErrReserved) || !strings.Contains(err.Error(), `"new/what?.txt"`) {
		t.Errorf("%v, want ErrForbidden naming the file", err)
	}
}

// A merge stopped on Linux and copied to Windows must not be impossible to abort. On Windows
// this runs with the real rule; elsewhere the same rule is put in its place.
func TestRestoreOfNamesThatCannotExist(t *testing.T) {
	was := CannotExist
	CannotExist = func(p string) bool { return index.ForbiddenOnWindows(p) != "" }
	t.Cleanup(func() { CannotExist = was })
	dir := project(t)
	put(t, dir, "a.txt", "a")
	put(t, dir, "new/keep.txt", "keep") // new exists, so the names below it are really looked up
	save(t, dir, "base", "a.txt", "new/keep.txt")
	id, err := store.WriteBlob(rd(dir), []byte("a"))
	if err != nil {
		t.Fatal(err)
	}
	put(t, dir, "a.txt", "half merged")
	want := map[string]string{"a.txt": id, "what?.txt": id, "new/what?.txt": id, "gone?/x": id}
	paths := []string{"a.txt", "gone?/x", "new/what?.txt", "old?.txt", "what?.txt"}
	asked := false
	done, err := Restore(dir, paths, want, func(Copy) {}, func() error { asked = true; return nil })
	if err != nil || !asked || done.Written != 1 || read(t, dir, "a.txt") != "a" {
		t.Fatalf("%+v, %v; want only a.txt", done, err)
	}
	ix, err := index.Read(rd(dir))
	if err != nil {
		t.Fatal(err)
	}
	for p := range want {
		if e, ok := ix.Get(p); !ok || e.ID != id {
			t.Errorf("%s is not restored in the index", p)
		}
	}
	if _, err := Restore(dir, paths, want, func(Copy) {}, func() error { return nil }); err != nil { // and again
		t.Error(err)
	}
}

// damages are the two ways a stored copy becomes unreadable.
var damages = map[string]func(path string) error{
	"missing": os.Remove,
	"corrupt": func(path string) error {
		if err := os.Remove(path); err != nil { // objects are read-only
			return err
		}
		return os.WriteFile(path, []byte("junk"), 0o644)
	},
}

func objectFile(dir, id string) string { return filepath.Join(rd(dir), "objects", id[:2], id[2:]) }

// A clean file whose stored copy cannot be read is the only copy left (M001-H1c1).
func TestSwitchKeepsTheLastReadableCopy(t *testing.T) {
	for damage, do := range damages {
		// sub/b.txt is deleted by the switch and sorts after gone.txt; a.txt is replaced, which
		// happens after both deletions. A check made on the way would come too late.
		for _, p := range []string{"sub/b.txt", "a.txt"} {
			t.Run(damage+" "+p, func(t *testing.T) {
				dir := twoBranches(t)
				object := objectFile(dir, blobID(t, dir, "main", p))
				if err := do(object); err != nil {
					t.Fatal(err)
				}
				before := snapshot(t, dir)
				_, err := Switch(dir, "dev")
				if !errors.Is(err, ErrLastCopy) || !strings.Contains(err.Error(), p) {
					t.Fatalf("err = %v, want ErrLastCopy naming %s", err, p)
				}
				if snapshot(t, dir) != before {
					t.Error("a refused checkout changed the folder")
				}

				// The advice in the message must work.
				if damage == "corrupt" {
					rel, _ := filepath.Rel(dir, object)
					if !strings.Contains(err.Error(), filepath.ToSlash(rel)) {
						t.Errorf("the message does not name the damaged object %s: %v", rel, err)
					}
					if err := os.Remove(object); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := stage.Add(dir, []string{p}); err != nil {
					t.Fatal(err)
				}
				want := read(t, dir, p)
				for _, branch := range []string{"dev", "main"} {
					if _, err := Switch(dir, branch); err != nil {
						t.Fatalf("after storing the file again: %v", err)
					}
				}
				if got := read(t, dir, p); got != want {
					t.Errorf("%s = %q after switching there and back, want %q", p, got, want)
				}
			})
		}
	}
}

// A file that the switch does not touch is not at risk, so its stored copy is not needed.
func TestSwitchIgnoresDamageToAFileItKeeps(t *testing.T) {
	dir := project(t)
	put(t, dir, "keep.txt", "same on both")
	save(t, dir, "one", "keep.txt")
	saveOn(t, dir, "dev", map[string]string{"keep.txt": "same on both", "new.txt": "n"})
	if err := os.Remove(objectFile(dir, store.HashBlob([]byte("same on both")))); err != nil {
		t.Fatal(err)
	}
	if _, err := Switch(dir, "dev"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "keep.txt"); got != "same on both" {
		t.Errorf("keep.txt = %q", got)
	}
}

// A renamed file has the same blob before and after; the message must name the file that is
// there, not the new name.
func TestSwitchAcrossARenameWithALostCopy(t *testing.T) {
	dir := project(t)
	put(t, dir, "old.txt", "moved")
	save(t, dir, "one", "old.txt")
	saveOn(t, dir, "dev", map[string]string{"a-new.txt": "moved"})
	if err := os.Remove(objectFile(dir, store.HashBlob([]byte("moved")))); err != nil {
		t.Fatal(err)
	}
	if _, err := Switch(dir, "dev"); !errors.Is(err, ErrLastCopy) || !strings.Contains(err.Error(), `joat add on "old.txt"`) {
		t.Fatalf("err = %v, want ErrLastCopy with advice for old.txt", err)
	}
	if _, err := stage.Add(dir, []string{"old.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Switch(dir, "dev"); err != nil {
		t.Fatal(err)
	}
}

// All lost copies are named at once, each with the advice for its kind of damage.
func TestSwitchNamesEveryLostCopy(t *testing.T) {
	dir := twoBranches(t)
	damaged := objectFile(dir, blobID(t, dir, "main", "sub/b.txt"))
	if err := errors.Join(damages["missing"](objectFile(dir, blobID(t, dir, "main", "a.txt"))),
		damages["missing"](objectFile(dir, blobID(t, dir, "main", "gone.txt"))), damages["corrupt"](damaged)); err != nil {
		t.Fatal(err)
	}
	_, err := Switch(dir, "dev")
	if err == nil {
		t.Fatal("switched")
	}
	for _, want := range []string{`joat add on "gone.txt", "a.txt" to`, `then run joat add on "sub/b.txt"`, filepath.Base(damaged)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the message lacks %q: %v", want, err)
		}
	}
}

// A stored file over the size limit (ADR 0032) cannot be added again; the way out is to stop
// tracking it. The object here only claims that size, which reads the same.
func TestSwitchAwayFromAFileOverTheLimit(t *testing.T) {
	dir := twoBranches(t)
	object := objectFile(dir, blobID(t, dir, "main", "gone.txt"))
	if err := os.Remove(object); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	fmt.Fprintf(zw, "blob %d\x00g", int64(store.MaxBlobSize)+1)
	if err := errors.Join(zw.Close(), os.WriteFile(object, buf.Bytes(), 0o644)); err != nil {
		t.Fatal(err)
	}
	if _, err := Switch(dir, "dev"); !errors.Is(err, ErrLastCopy) || !strings.Contains(err.Error(), "joat rm --cached") {
		t.Fatalf("err = %v, want ErrLastCopy with advice to stop tracking", err)
	}
	dropFromIndex(t, dir, "gone.txt") // what "joat rm --cached" does
	save(t, dir, "untrack", "a.txt")
	if _, err := Switch(dir, "dev"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "gone.txt"); got != "g" {
		t.Errorf("gone.txt = %q, it should have stayed", got)
	}
}
