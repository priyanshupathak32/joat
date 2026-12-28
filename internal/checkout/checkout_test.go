package checkout

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/status"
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
