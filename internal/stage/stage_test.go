package stage

import (
	"errors"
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

	res, err := Add(project, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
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

func TestAddFailuresChangeNothing(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "good.txt", "ok")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		args []string
	}{
		{"no arguments", nil},
		{"empty argument", []string{""}},
		{"missing file", []string{"nope.txt"}},
		{"good file then missing file", []string{"good.txt", "nope.txt"}},
		{"absolute path outside", []string{outside}},
		{"relative path outside", []string{"../outside.txt"}},
		{"repository directory itself", []string{".joat"}},
		{"file inside repository directory", []string{".joat/objects"}},
		{"differently cased repository directory", []string{".JOAT"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Add(project, tt.args); err == nil {
				t.Fatal("expected an error")
			}
			if indexExists(repoDir) {
				t.Error("a failed add created or changed the index")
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
