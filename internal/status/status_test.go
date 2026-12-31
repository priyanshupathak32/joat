package status

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/tree"
)

func newProject(t *testing.T) (project, repoDir string) {
	t.Helper()
	project = t.TempDir()
	repoDir, err := repo.Init(project)
	if err != nil {
		t.Fatal(err)
	}
	return project, repoDir
}

func write(t *testing.T, project, rel, content string) {
	t.Helper()
	p := filepath.Join(project, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func remove(t *testing.T, project, rel string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(project, filepath.FromSlash(rel))); err != nil {
		t.Fatal(err)
	}
}

func add(t *testing.T, project string, args ...string) {
	t.Helper()
	if _, err := stage.Add(project, args); err != nil {
		t.Fatal(err)
	}
}

func compute(t *testing.T, project string) Result {
	t.Helper()
	res, err := Compute(project)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func check(t *testing.T, got, want Result) {
	t.Helper()
	// nil and empty slices are the same thing here.
	norm := func(s []string) []string {
		if len(s) == 0 {
			return nil
		}
		return s
	}
	for name, pair := range map[string][2][]string{
		"Added":     {got.Added, want.Added},
		"Changed":   {got.Changed, want.Changed},
		"Removed":   {got.Removed, want.Removed},
		"Modified":  {got.Modified, want.Modified},
		"Deleted":   {got.Deleted, want.Deleted},
		"Untracked": {got.Untracked, want.Untracked},
	} {
		if !reflect.DeepEqual(norm(pair[0]), norm(pair[1])) {
			t.Errorf("%s = %q, want %q", name, pair[0], pair[1])
		}
	}
	if got.Skipped != want.Skipped {
		t.Errorf("Skipped = %d, want %d", got.Skipped, want.Skipped)
	}
}

func TestEmptyRepository(t *testing.T) {
	project, _ := newProject(t)
	check(t, compute(t, project), Result{})
}

func TestUntrackedFilesAreListedSortedAndRepoDirIsIgnored(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "b.txt", "1")
	write(t, project, "a.txt", "2")
	write(t, project, "src/deep/c.txt", "3")
	write(t, project, "sub/.joat/inner", "internals of a nested repository")
	write(t, project, "sub/.JOAT/inner", "same, other case")
	check(t, compute(t, project), Result{Untracked: []string{"a.txt", "b.txt", "src/deep/c.txt"}})
}

func TestStagedAndUnchangedIsCleanApartFromAdded(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "1")
	write(t, project, "dir/b.txt", "2")
	add(t, project, ".")
	check(t, compute(t, project), Result{Added: []string{"a.txt", "dir/b.txt"}})
}

func TestModifiedIsDetectedByContentNotTimestamp(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "one")
	write(t, project, "b.txt", "same")
	add(t, project, ".")

	// Same content rewritten with a newer timestamp: not modified.
	write(t, project, "b.txt", "same")
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(project, "b.txt"), future, future); err != nil {
		t.Fatal(err)
	}
	// Different content, same length: modified.
	write(t, project, "a.txt", "two")

	check(t, compute(t, project), Result{Added: []string{"a.txt", "b.txt"}, Modified: []string{"a.txt"}})
}

func TestDeletedFile(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "1")
	write(t, project, "b.txt", "2")
	add(t, project, ".")
	remove(t, project, "a.txt")
	check(t, compute(t, project), Result{Added: []string{"a.txt", "b.txt"}, Deleted: []string{"a.txt"}})
}

func TestAllFourStatesTogether(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "keep.txt", "k")
	write(t, project, "edit.txt", "old")
	write(t, project, "gone.txt", "g")
	add(t, project, ".")
	write(t, project, "edit.txt", "new")
	remove(t, project, "gone.txt")
	write(t, project, "new.txt", "n")
	check(t, compute(t, project), Result{
		Added:     []string{"edit.txt", "gone.txt", "keep.txt"},
		Modified:  []string{"edit.txt"},
		Deleted:   []string{"gone.txt"},
		Untracked: []string{"new.txt"},
	})
}

func TestFolderReplacedByFileAndFileByFolder(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a/x.txt", "1") // staged as a folder
	write(t, project, "b", "2")       // staged as a file
	add(t, project, ".")
	remove(t, project, "a")
	write(t, project, "a", "now a file")
	remove(t, project, "b")
	write(t, project, "b/y.txt", "now a folder")
	check(t, compute(t, project), Result{
		Added:     []string{"a/x.txt", "b"},
		Deleted:   []string{"a/x.txt", "b"},
		Untracked: []string{"a", "b/y.txt"},
	})
}

func TestStatusDoesNotChangeAnything(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "1")
	add(t, project, ".")
	write(t, project, "a.txt", "2")
	write(t, project, "u.txt", "3")
	// Move every timestamp (working files, folders, index, objects) into the past: a status
	// that rewrote anything, even with identical bytes, would bring its mtime back to now.
	past := time.Now().Add(-time.Hour)
	err := filepath.WalkDir(project, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, past, past)
	})
	if err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, project)
	compute(t, project)
	compute(t, project)
	if after := snapshot(t, project); !reflect.DeepEqual(before, after) {
		t.Errorf("status changed the folder:\nbefore %v\nafter  %v", before, after)
	}
}

func TestLinksAreNeverFollowedOrListedAsUntracked(t *testing.T) {
	project, _ := newProject(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, project, "tracked.txt", "t")
	add(t, project, ".")

	if err := os.Symlink(outside, filepath.Join(project, "linkdir")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(project, "linkfile")); err != nil {
		t.Fatal(err)
	}
	// A staged file replaced by a link to another file is modified, and never read through.
	remove(t, project, "tracked.txt")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(project, "tracked.txt")); err != nil {
		t.Fatal(err)
	}
	check(t, compute(t, project), Result{
		Added:    []string{"tracked.txt"},
		Modified: []string{"tracked.txt"},
		Skipped:  2, // linkdir, linkfile
	})
}

func TestStagedFileInsideReplacedFolderIsDeletedNotReadThroughLink(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "d/x.txt", "x")
	add(t, project, ".")
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "x.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	remove(t, project, "d")
	if err := os.Symlink(outside, filepath.Join(project, "d")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	// d/x.txt would hash the same through the link, but status must not look through it.
	check(t, compute(t, project), Result{
		Added:   []string{"d/x.txt"},
		Deleted: []string{"d/x.txt"},
		Skipped: 1,
	})
}

func TestNamesThatCannotBeStagedAreSkippedAndCounted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows drops the trailing dot and JOAT~1 can be the short name of .joat, so these files cannot be created as named")
	}
	project, _ := newProject(t)
	write(t, project, "ok.txt", "1")
	write(t, project, "trailing.", "2") // Windows would silently drop the dot
	write(t, project, "JOAT~1", "3")    // looks like an 8.3 short name of .joat
	check(t, compute(t, project), Result{Untracked: []string{"ok.txt"}, Skipped: 2})
}

// The same table as stage's TestRefuseMode: status and add must treat the same entries as links.
// Linux cannot create a junction, so ModeIrregular is tested here as a plain mode value.
func TestIsLinkOrSpecial(t *testing.T) {
	tests := []struct {
		name string
		mode fs.FileMode
		want bool
	}{
		{"regular file", 0o644, false},
		{"folder", fs.ModeDir | 0o755, false},
		{"symlink", fs.ModeSymlink, true},
		{"windows junction or reparse point", fs.ModeIrregular, true},
		{"folder that is also irregular", fs.ModeDir | fs.ModeIrregular, true},
		{"named pipe", fs.ModeNamedPipe, true},
		{"device", fs.ModeDevice, true},
		{"socket", fs.ModeSocket, true},
	}
	for _, tt := range tests {
		if got := isLinkOrSpecial(tt.mode); got != tt.want {
			t.Errorf("%s: isLinkOrSpecial = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// hashFile must refuse a file that is not the one the scan saw: here a.txt is replaced
// by another file, and then by a link to one, after being scanned.
func TestHashFileDetectsSwap(t *testing.T) {
	project := t.TempDir()
	write(t, project, "a.txt", "original")
	write(t, project, "b.txt", "replacement")
	aPath := filepath.Join(project, "a.txt")
	// Made while a.txt still exists: Linux gives the number of a deleted file to a new one, and
	// then the two could not be told apart.
	other := filepath.Join(t.TempDir(), "x.txt")
	if err := os.WriteFile(other, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(aPath)
	if err != nil {
		t.Fatal(err)
	}
	c := candidate{osPath: aPath, info: pin(info)}

	if id, err := hashFile(c); err != nil || id != store.HashBlob([]byte("original")) {
		t.Errorf("unswapped hash = %q, %v", id, err)
	}
	if err := os.Rename(filepath.Join(project, "b.txt"), aPath); err != nil {
		t.Fatal(err)
	}
	if _, err := hashFile(c); !errors.Is(err, errSwapped) {
		t.Errorf("after swapping in another file: err = %v, want errSwapped", err)
	}
	// Replace by a link to the original content's twin: opening follows the link, but the
	// identity differs, so it is still refused.
	os.Remove(aPath)
	if err := os.Symlink(other, aPath); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	if _, err := hashFile(c); !errors.Is(err, errSwapped) {
		t.Errorf("after swapping in a link: err = %v, want errSwapped", err)
	}
}

// If the project folder is itself a symlink, status must still see the files in it.
func TestProjectFolderThatIsASymlink(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "1")
	write(t, project, "b.txt", "2")
	add(t, project, "a.txt")
	linkParent := t.TempDir()
	link := filepath.Join(linkParent, "proj")
	if err := os.Symlink(project, link); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	check(t, compute(t, link), Result{Added: []string{"a.txt"}, Untracked: []string{"b.txt"}})
}

// Real Windows junctions: only the Windows CI job can create and test them.
func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("junctions exist only on Windows")
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("cannot create a junction here: %v: %s", err, out)
	}
}

func TestJunctionInsideTheProjectIsNeverEnteredOrListed(t *testing.T) {
	project, _ := newProject(t)
	outside := t.TempDir()
	write(t, outside, "secret.txt", "outside")
	write(t, project, "tracked.txt", "t")
	add(t, project, ".")
	makeJunction(t, filepath.Join(project, "jl"), outside)
	check(t, compute(t, project), Result{Added: []string{"tracked.txt"}, Skipped: 1})
}

func TestJunctionAsProjectFolderIsRefusedClearly(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "1")
	add(t, project, ".")
	link := filepath.Join(t.TempDir(), "projjunction")
	makeJunction(t, link, project)
	if _, err := Compute(link); err == nil || !strings.Contains(err.Error(), "junction") {
		t.Errorf("err = %v, want a clear junction message", err)
	}
}

func TestUnreadableStagedFileIsAnError(t *testing.T) {
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("root can read everything, and chmod 0 does not block reads on Windows")
	}
	project, _ := newProject(t)
	write(t, project, "a.txt", "1")
	add(t, project, ".")
	p := filepath.Join(project, "a.txt")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(p, 0o644)
	if _, err := Compute(project); err == nil {
		t.Error("expected an error for an unreadable staged file")
	}
}

func TestNotARepositoryAndCorruptIndex(t *testing.T) {
	if _, err := Compute(t.TempDir()); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("err = %v, want ErrNotRepo", err)
	}
	project, repoDir := newProject(t)
	if err := os.WriteFile(filepath.Join(repoDir, "index"), []byte("garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Compute(project); !errors.Is(err, index.ErrCorrupt) {
		t.Errorf("err = %v, want ErrCorrupt", err)
	}
}

// snapshot records every path under dir with its size, mode and content, to prove a
// command changed nothing.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			// No modification time for folders: NTFS updates it lazily after a delete, so it can
			// differ between two snapshots with nothing written in between. A created or removed
			// file still shows, because its path is a key in this map.
			out[rel] = "dir"
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[rel] = fi.Mode().String() + " " + fi.ModTime().String() + ":" + string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// --- comparison with the last commit (ADR 0011 amendment, M001-D3) ---

var tester = commit.Identity{Name: "Test User", Email: "test@example.com"}

// commitAll commits whatever is staged and fails the test if that is refused.
func commitAll(t *testing.T, project, msg string) commit.Result {
	t.Helper()
	repoDir, err := repo.Check(project)
	if err != nil {
		t.Fatal(err)
	}
	res, err := commit.Do(repoDir, commit.Input{Author: tester, Message: msg, Now: time.Unix(1_700_000_000, 0).UTC()})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestBranchAndHasCommits(t *testing.T) {
	project, _ := newProject(t)
	res := compute(t, project)
	if res.Branch != "main" || res.HasCommits {
		t.Errorf("fresh repository: Branch = %q, HasCommits = %v, want main, false", res.Branch, res.HasCommits)
	}
	write(t, project, "a.txt", "1")
	add(t, project, ".")
	commitAll(t, project, "first")
	if res = compute(t, project); res.Branch != "main" || !res.HasCommits {
		t.Errorf("after a commit: Branch = %q, HasCommits = %v, want main, true", res.Branch, res.HasCommits)
	}
}

func TestCleanAfterCommit(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "1")
	write(t, project, "d/e/b.txt", "2")
	add(t, project, ".")
	commitAll(t, project, "first")
	check(t, compute(t, project), Result{})
}

func TestStagedChangeIsChangedNotAdded(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "old")
	write(t, project, "keep.txt", "k")
	add(t, project, ".")
	commitAll(t, project, "first")
	write(t, project, "a.txt", "new")
	write(t, project, "fresh.txt", "f")
	add(t, project, "a.txt", "fresh.txt")
	check(t, compute(t, project), Result{Added: []string{"fresh.txt"}, Changed: []string{"a.txt"}})
}

func TestEditAfterStagingShowsInBothGroups(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "v1")
	add(t, project, ".")
	commitAll(t, project, "first")
	write(t, project, "a.txt", "v2")
	add(t, project, "a.txt")
	write(t, project, "a.txt", "v3") // changed again after staging
	check(t, compute(t, project), Result{Changed: []string{"a.txt"}, Modified: []string{"a.txt"}})
}

func TestUnstagedEditOfACommittedFileIsOnlyModified(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "v1")
	add(t, project, ".")
	commitAll(t, project, "first")
	write(t, project, "a.txt", "v2")
	check(t, compute(t, project), Result{Modified: []string{"a.txt"}})
}

func TestDeepChangeIsFoundByPathAndSiblingsAreQuiet(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a/b/c/deep.txt", "1")
	write(t, project, "a/b/other.txt", "2")
	write(t, project, "z/same.txt", "3")
	add(t, project, ".")
	commitAll(t, project, "first")
	write(t, project, "a/b/c/deep.txt", "changed")
	add(t, project, ".")
	check(t, compute(t, project), Result{Changed: []string{"a/b/c/deep.txt"}})
}

func TestFileRemovedFromTheIndexIsRemoved(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "a.txt", "1")
	write(t, project, "b.txt", "2")
	add(t, project, ".")
	commitAll(t, project, "first")
	// There is no "joat rm" yet, so drop the entry by rewriting the index directly.
	ix, err := index.Read(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	ix.Remove("a.txt")
	if err := ix.Write(repoDir); err != nil {
		t.Fatal(err)
	}
	check(t, compute(t, project), Result{Removed: []string{"a.txt"}, Untracked: []string{"a.txt"}})
}

// Corrupt history is an error, never "no commits": every file would look new.
func TestBrokenHistoryIsAnError(t *testing.T) {
	setup := func(t *testing.T) (project, repoDir, commitID string) {
		project, repoDir = newProject(t)
		write(t, project, "a.txt", "1")
		add(t, project, ".")
		return project, repoDir, commitAll(t, project, "first").ID
	}
	branchFile := func(repoDir string) string { return filepath.Join(repoDir, "refs", "heads", "main") }
	missing := strings.Repeat("ab", 32)

	type damageCase struct {
		damage func(t *testing.T, project, repoDir, commitID string)
		want   error // the kind of failure the message must wrap
	}
	cases := map[string]damageCase{
		"branch names a missing object": {want: store.ErrNotFound, damage: func(t *testing.T, _, repoDir, _ string) {
			os.WriteFile(branchFile(repoDir), []byte(missing+"\n"), 0o644)
		}},
		"branch names a blob": {want: store.ErrWrongType, damage: func(t *testing.T, _, repoDir, _ string) {
			id, err := store.WriteBlob(repoDir, []byte("x"))
			if err != nil {
				t.Fatal(err)
			}
			os.WriteFile(branchFile(repoDir), []byte(id+"\n"), 0o644)
		}},
		"commit's tree is missing": {want: store.ErrNotFound, damage: func(t *testing.T, _, repoDir, commitID string) {
			c, err := commit.Read(repoDir, commitID)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(objectPath(repoDir, c.Tree)); err != nil {
				t.Fatal(err)
			}
		}},
		"folder slot holds a blob": {want: store.ErrWrongType, damage: func(t *testing.T, _, repoDir, _ string) {
			blob, err := store.WriteBlob(repoDir, []byte("x"))
			if err != nil {
				t.Fatal(err)
			}
			bad, err := store.WriteObject(repoDir, store.KindTree, []byte(tree.ModeDir+" "+blob+" d\n"))
			if err != nil {
				t.Fatal(err)
			}
			c := commit.Commit{Tree: bad, Author: tester, Time: 1, Zone: "+0000", Message: "bad\n"}
			id, err := commit.Write(repoDir, c)
			if err != nil {
				t.Fatal(err)
			}
			os.WriteFile(branchFile(repoDir), []byte(id+"\n"), 0o644)
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			project, repoDir, commitID := setup(t)
			c.damage(t, project, repoDir, commitID)
			before := snapshot(t, repoDir)
			if _, err := Compute(project); !errors.Is(err, c.want) {
				t.Fatalf("Compute on damaged history: err = %v, want it to wrap %v", err, c.want)
			}
			if !reflect.DeepEqual(before, snapshot(t, repoDir)) {
				t.Error("a refused status changed the repository")
			}
		})
	}
}

func objectPath(repoDir, id string) string {
	return filepath.Join(repoDir, "objects", id[:2], id[2:])
}

// The success path after a commit (ReadTip, Flatten, the comparisons) must write nothing.
func TestStatusAfterACommitChangesNothing(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "a/b.txt", "1")
	write(t, project, "c.txt", "2")
	add(t, project, ".")
	commitAll(t, project, "first")
	write(t, project, "c.txt", "changed")
	write(t, project, "new.txt", "n")
	before := snapshot(t, project)
	for i := 0; i < 2; i++ {
		compute(t, project)
	}
	if !reflect.DeepEqual(before, snapshot(t, project)) {
		t.Errorf("status changed the project or the repository (repository at %s)", repoDir)
	}
}
