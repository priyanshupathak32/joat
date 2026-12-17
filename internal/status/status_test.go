package status

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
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
		"Staged":    {got.Staged, want.Staged},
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

func TestStagedAndUnchangedIsCleanApartFromStaged(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "1")
	write(t, project, "dir/b.txt", "2")
	add(t, project, ".")
	check(t, compute(t, project), Result{Staged: []string{"a.txt", "dir/b.txt"}})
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

	check(t, compute(t, project), Result{Staged: []string{"a.txt", "b.txt"}, Modified: []string{"a.txt"}})
}

func TestDeletedFile(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "1")
	write(t, project, "b.txt", "2")
	add(t, project, ".")
	remove(t, project, "a.txt")
	check(t, compute(t, project), Result{Staged: []string{"a.txt", "b.txt"}, Deleted: []string{"a.txt"}})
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
		Staged:    []string{"edit.txt", "gone.txt", "keep.txt"},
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
		Staged:    []string{"a/x.txt", "b"},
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
		Staged:   []string{"tracked.txt"},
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
		Staged:  []string{"d/x.txt"},
		Deleted: []string{"d/x.txt"},
		Skipped: 1,
	})
}

func TestNamesThatCannotBeStagedAreSkippedAndCounted(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "ok.txt", "1")
	write(t, project, "trailing.", "2") // Windows would silently drop the dot
	write(t, project, "JOAT~1", "3")    // looks like an 8.3 short name of .joat
	check(t, compute(t, project), Result{Untracked: []string{"ok.txt"}, Skipped: 2})
}

func TestUnreadableStagedFileIsAnError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read everything")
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
		if d.IsDir() {
			out[rel] = "dir"
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fi, _ := d.Info()
		out[rel] = fi.Mode().String() + ":" + string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
