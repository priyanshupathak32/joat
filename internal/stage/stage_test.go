package stage

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
)

// newProject returns an initialised repository in a temp dir and its .joat path.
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

func staged(t *testing.T, repoDir string) map[string]string {
	t.Helper()
	ix, err := index.Read(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range ix.Entries() {
		out[e.Path] = e.ID
	}
	return out
}

func indexExists(repoDir string) bool {
	_, err := os.Stat(filepath.Join(repoDir, "index"))
	return err == nil
}

func TestAddSingleFile(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "a.txt", "hello")

	res, err := Add(project, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if res != (Result{New: 1}) {
		t.Errorf("result = %+v", res)
	}
	id := store.HashBlob([]byte("hello"))
	if got := staged(t, repoDir); len(got) != 1 || got["a.txt"] != id {
		t.Errorf("index = %v, want a.txt -> %s", got, id)
	}
	if content, err := store.ReadBlob(repoDir, id); err != nil || string(content) != "hello" {
		t.Errorf("blob not stored: %q, %v", content, err)
	}
}

func TestAddFolderRecursivelySkippingRepoDir(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "top.txt", "1")
	write(t, project, "src/main.go", "2")
	write(t, project, "src/deep/x.txt", "3")
	write(t, project, "with space/ünï.txt", "4")

	res, err := Add(project, []string{"."})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 4 {
		t.Errorf("result = %+v, want 4 new", res)
	}
	got := staged(t, repoDir)
	for _, want := range []string{"top.txt", "src/main.go", "src/deep/x.txt", "with space/ünï.txt"} {
		if _, ok := got[want]; !ok {
			t.Errorf("%s not staged; index = %v", want, got)
		}
	}
	for p := range got {
		if strings.HasPrefix(p, ".joat") {
			t.Errorf("repository internals were staged: %s", p)
		}
	}
}

func TestAddSubfolderOnly(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "keep/a.txt", "1")
	write(t, project, "other/b.txt", "2")
	if _, err := Add(project, []string{"keep"}); err != nil {
		t.Fatal(err)
	}
	got := staged(t, repoDir)
	if len(got) != 1 || got["keep/a.txt"] == "" {
		t.Errorf("index = %v", got)
	}
}

func TestAddUnchangedFileChangesNothing(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "a.txt", "hello")
	if _, err := Add(project, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(repoDir, "index")
	before, err := os.Stat(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	id := store.HashBlob([]byte("hello"))
	blobPath := filepath.Join(repoDir, "objects", id[:2], id[2:])
	blobBefore, err := os.Stat(blobPath)
	if err != nil {
		t.Fatal(err)
	}

	res, err := Add(project, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if blobAfter, err := os.Stat(blobPath); err != nil || !os.SameFile(blobBefore, blobAfter) {
		t.Errorf("existing blob was rewritten (err %v)", err)
	}
	if res != (Result{Unchanged: 1}) {
		t.Errorf("result = %+v", res)
	}
	after, err := os.Stat(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	// Write goes through temp file + rename, which would give the index a new file identity.
	if !os.SameFile(before, after) {
		t.Error("index was rewritten although nothing changed")
	}
}

func TestAddModifiedFileReplacesEntryKeepsOldBlob(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "a.txt", "v1")
	if _, err := Add(project, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	write(t, project, "a.txt", "v2")
	res, err := Add(project, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if res != (Result{Modified: 1}) {
		t.Errorf("result = %+v", res)
	}
	if got := staged(t, repoDir); len(got) != 1 || got["a.txt"] != store.HashBlob([]byte("v2")) {
		t.Errorf("index = %v", got)
	}
	if content, err := store.ReadBlob(repoDir, store.HashBlob([]byte("v1"))); err != nil || string(content) != "v1" {
		t.Errorf("old blob lost: %q, %v", content, err)
	}
}

func TestAddSameContentTwoPathsShareOneBlob(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "a.txt", "same")
	write(t, project, "b.txt", "same")
	if _, err := Add(project, []string{"a.txt", "b.txt"}); err != nil {
		t.Fatal(err)
	}
	got := staged(t, repoDir)
	if got["a.txt"] == "" || got["a.txt"] != got["b.txt"] {
		t.Errorf("index = %v", got)
	}
}

func TestAddOverlappingArgsCountsOnce(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "d/a.txt", "x")
	res, err := Add(project, []string{"d", "d/a.txt", "."})
	if err != nil {
		t.Fatal(err)
	}
	if res != (Result{New: 1}) {
		t.Errorf("result = %+v, want exactly 1 new", res)
	}
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAddFailuresChangeNothing(t *testing.T) {
	// Layout: <base>/proj is the repository, <base>/outside.txt exists next to it.
	base := t.TempDir()
	project := filepath.Join(base, "proj")
	repoDir, err := repo.Init(project)
	if err != nil {
		t.Fatal(err)
	}
	write(t, project, "good.txt", "ok")
	outside := filepath.Join(base, "outside.txt")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		args []string
		want string // substring of the error message
	}{
		{"no arguments", nil, "nothing to add"},
		{"empty argument", []string{""}, "empty path"},
		{"missing file", []string{"nope.txt"}, "no such file"},
		{"good file then missing file", []string{"good.txt", "nope.txt"}, "no such file"},
		{"absolute path outside", []string{outside}, "outside the repository"},
		{"relative path outside", []string{"../outside.txt"}, "outside the repository"},
		{"repository directory itself", []string{".joat"}, "inside .joat"},
		{"file inside repository directory", []string{".joat/objects"}, "inside .joat"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Add(project, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.want)
			}
			if indexExists(repoDir) {
				t.Error("a failed add created or changed the index")
			}
			if n := countFiles(t, filepath.Join(repoDir, "objects")); n != 0 {
				t.Errorf("a failed add stored %d object(s)", n)
			}
		})
	}
}

func TestAddRequiresRepository(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.txt", "x")
	if _, err := Add(dir, []string{"a.txt"}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("err = %v, want ErrNotRepo", err)
	}
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
}

func TestAddRefusesSymlinks(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "real/a.txt", "x")
	write(t, project, "good.txt", "ok")
	outsideDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, filepath.Join(project, "real", "a.txt"), filepath.Join(project, "link-to-file"))
	symlinkOrSkip(t, outsideDir, filepath.Join(project, "link-to-dir"))

	for _, args := range [][]string{
		{"link-to-file"},
		{"link-to-dir"},
		{"link-to-dir/secret.txt"}, // a file reached through a symlinked folder
		{"good.txt", "."},          // a symlink found while walking a folder
	} {
		if _, err := Add(project, args); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("Add(%q) err = %v, want a symbolic link error", args, err)
		}
		if indexExists(repoDir) {
			t.Errorf("Add(%q) changed the index", args)
		}
	}
}

// After a first add the repository holds blobs and an index; adding "." again must skip
// .joat. (Right after init, .joat has only empty folders, which would hide a missing skip.)
func TestAddDotTwiceSkipsRepositoryDir(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "a.txt", "1")
	write(t, project, "b/c.txt", "2")
	if _, err := Add(project, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	res, err := Add(project, []string{"."})
	if err != nil {
		t.Fatalf("second add of . failed: %v", err)
	}
	if res != (Result{New: 1, Unchanged: 1}) {
		t.Errorf("result = %+v", res)
	}
	got := staged(t, repoDir)
	if len(got) != 2 {
		t.Errorf("index = %v, want only a.txt and b/c.txt", got)
	}
}

func TestAddSkipsNestedRepository(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "top.txt", "1")
	if _, err := repo.Init(filepath.Join(project, "sub")); err != nil {
		t.Fatal(err)
	}
	write(t, project, "sub/code.txt", "2")
	write(t, project, "sub/.joat/objects/zz", "internal")
	if _, err := Add(project, []string{"."}); err != nil {
		t.Fatal(err)
	}
	got := staged(t, repoDir)
	if _, ok := got["sub/code.txt"]; !ok || len(got) != 2 {
		t.Errorf("index = %v, want top.txt and sub/code.txt only", got)
	}
	if _, err := Add(project, []string{"sub/.joat/objects/zz"}); err == nil {
		t.Error("explicitly adding a nested repository's internals should fail")
	}
}

func TestFileBecomesFolderAndBack(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "a", "i am a file")
	if _, err := Add(project, []string{"a"}); err != nil {
		t.Fatal(err)
	}

	// file -> folder: "a" must leave the index when "a/b.txt" arrives.
	if err := os.Remove(filepath.Join(project, "a")); err != nil {
		t.Fatal(err)
	}
	write(t, project, "a/b.txt", "now a folder")
	res, err := Add(project, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 1 || res.Replaced != 1 {
		t.Errorf("result = %+v", res)
	}
	if got := staged(t, repoDir); len(got) != 1 || got["a/b.txt"] == "" {
		t.Errorf("index = %v, want only a/b.txt", got)
	}

	// folder -> file: "a/b.txt" must leave the index when "a" arrives.
	if err := os.RemoveAll(filepath.Join(project, "a")); err != nil {
		t.Fatal(err)
	}
	write(t, project, "a", "a file again")
	res, err = Add(project, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 1 || res.Replaced != 1 {
		t.Errorf("result = %+v", res)
	}
	if got := staged(t, repoDir); len(got) != 1 || got["a"] == "" {
		t.Errorf("index = %v, want only a", got)
	}
}

// Junctions and reparse points are reported by Go as ModeIrregular (not ModeSymlink), and
// the Linux eval cannot create them, so the classification is tested directly.
func TestRefuseMode(t *testing.T) {
	tests := []struct {
		name    string
		mode    fs.FileMode
		wantErr string
	}{
		{"regular file", 0o644, ""},
		{"folder", fs.ModeDir | 0o755, ""},
		{"symlink", fs.ModeSymlink, "symbolic links, junctions"},
		{"windows junction or reparse point", fs.ModeIrregular, "symbolic links, junctions"},
		{"folder that is also irregular", fs.ModeDir | fs.ModeIrregular, "symbolic links, junctions"},
		{"named pipe", fs.ModeNamedPipe, "not a regular file"},
		{"device", fs.ModeDevice, "not a regular file"},
		{"socket", fs.ModeSocket, "not a regular file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := refuseMode("x", tt.mode)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("err = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// readChecked must refuse a file that is not the one that was collected: here a.txt is
// replaced by another file between collecting and reading.
func TestReadCheckedDetectsSwap(t *testing.T) {
	project := t.TempDir()
	write(t, project, "a.txt", "original")
	write(t, project, "b.txt", "replacement")
	aPath := filepath.Join(project, "a.txt")
	aInfo, err := os.Lstat(aPath)
	if err != nil {
		t.Fatal(err)
	}
	c := candidate{osPath: aPath, info: pin(aInfo)}

	if got, err := readChecked(c); err != nil || string(got) != "original" {
		t.Errorf("unswapped read = %q, %v", got, err)
	}
	if err := os.Rename(filepath.Join(project, "b.txt"), aPath); err != nil { // swap
		t.Fatal(err)
	}
	if got, err := readChecked(c); err == nil {
		t.Errorf("readChecked read %q from a file that was swapped after collection", got)
	}
}

// If the project folder is itself a symlink, add refuses (loudly) and stages nothing:
// it must never silently stage an empty set. Supporting a linked project folder is a
// separate, deferred story.
func TestAddThroughASymlinkedProjectFolderFailsLoudly(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "a.txt", "1")
	link := filepath.Join(t.TempDir(), "proj")
	if err := os.Symlink(project, link); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	if _, err := Add(link, []string{"."}); err == nil {
		t.Error("add through a symlinked project folder returned no error")
	}
	if got := staged(t, repoDir); len(got) != 0 {
		t.Errorf("index = %v, want empty", got)
	}
}

func TestAddSkipsDotJoatThatIsNotAFolder(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "docs/.joat", "a stray file")
	write(t, project, "docs/readme.txt", "hi")
	if _, err := Add(project, []string{"."}); err != nil {
		t.Fatal(err)
	}
	if got := staged(t, repoDir); len(got) != 1 || got["docs/readme.txt"] == "" {
		t.Errorf("index = %v, want only docs/readme.txt", got)
	}
}

func TestAddManyFilesWithConflictsStaysCorrect(t *testing.T) {
	project, repoDir := newProject(t)
	for _, p := range []string{"d/1", "d/2", "d/sub/3", "dd/4", "e"} {
		write(t, project, p, p)
	}
	if _, err := Add(project, []string{"."}); err != nil {
		t.Fatal(err)
	}
	// Replace folder d by a file d: only d/* entries may disappear, not dd/4.
	if err := os.RemoveAll(filepath.Join(project, "d")); err != nil {
		t.Fatal(err)
	}
	write(t, project, "d", "now a file")
	res, err := Add(project, []string{"d"})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 1 || res.Replaced != 3 {
		t.Errorf("result = %+v, want 1 new and 3 replaced", res)
	}
	got := staged(t, repoDir)
	if len(got) != 3 || got["d"] == "" || got["dd/4"] == "" || got["e"] == "" {
		t.Errorf("index = %v, want d, dd/4, e", got)
	}
}
