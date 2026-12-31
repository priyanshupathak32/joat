package stage

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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

// A project folder reached through a symlink (the user cd'd into one) must work for
// every way of naming a file: ".", a relative path, an absolute path through the link and
// an absolute path to the real folder. None may silently stage nothing or be refused as
// "outside".
func TestAddThroughASymlinkedProjectFolder(t *testing.T) {
	cases := []struct {
		name string
		// args builds the arguments from the link path and the real project path.
		args func(link, project string) []string
		want []string // the only paths that may end up staged
	}{
		{"dot", func(l, p string) []string { return []string{"."} }, []string{"a.txt", "c.txt", "d/b.txt"}},
		{"relative file", func(l, p string) []string { return []string{"a.txt"} }, []string{"a.txt"}},
		{"relative folder", func(l, p string) []string { return []string{"d"} }, []string{"d/b.txt"}},
		{"absolute via link", func(l, p string) []string { return []string{filepath.Join(l, "c.txt")} }, []string{"c.txt"}},
		{"absolute real", func(l, p string) []string { return []string{filepath.Join(p, "d", "b.txt")} }, []string{"d/b.txt"}},
		{"the project folder itself by its real path", func(l, p string) []string { return []string{p} }, []string{"a.txt", "c.txt", "d/b.txt"}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			project, repoDir := newProject(t)
			write(t, project, "a.txt", "1")
			write(t, project, "d/b.txt", "2")
			write(t, project, "c.txt", "3")
			link := filepath.Join(t.TempDir(), "proj")
			if err := os.Symlink(project, link); err != nil {
				t.Skipf("cannot create symlinks here: %v", err)
			}
			if _, err := Add(link, tt.args(link, project)); err != nil {
				t.Fatal(err)
			}
			var got []string
			for p := range staged(t, repoDir) {
				got = append(got, p)
			}
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("staged %v, want exactly %v", got, tt.want)
			}
		})
	}
	// A path outside the project is still refused, also when the project is reached through a link.
	project, _ := newProject(t)
	link := filepath.Join(t.TempDir(), "proj")
	if err := os.Symlink(project, link); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	if _, err := Add(link, []string{filepath.Join(t.TempDir(), "x.txt")}); err == nil || !strings.Contains(err.Error(), "outside the repository") {
		t.Errorf("outside path: err = %v, want 'outside the repository'", err)
	}
}

// An absolute argument may spell the project folder differently from the path joat was
// given: here through a symlink in a folder above the project (the situation of macOS
// /var -> /private/var and of Windows short names such as RUNNER~1).
func TestAddAbsolutePathThroughALinkAboveTheProject(t *testing.T) {
	parent := t.TempDir()
	project := filepath.Join(parent, "real", "proj")
	if _, err := repo.Init(project); err != nil {
		t.Fatal(err)
	}
	write(t, project, "a.txt", "1")
	if err := os.Symlink(filepath.Join(parent, "real"), filepath.Join(parent, "alias")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	res, err := Add(project, []string{filepath.Join(parent, "alias", "proj", "a.txt")})
	if err != nil || res.New != 1 {
		t.Errorf("result = %+v, err = %v, want 1 new", res, err)
	}
	// Still refused: a sibling of the project reached through the same link.
	write(t, parent, "real/other.txt", "2")
	if _, err := Add(project, []string{filepath.Join(parent, "alias", "other.txt")}); err == nil || !strings.Contains(err.Error(), "outside the repository") {
		t.Errorf("sibling: err = %v, want 'outside the repository'", err)
	}
}

func TestCanonicalName(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Real.txt", "1")
	write(t, dir, "exact.txt", "2")
	write(t, dir, "Exact.txt", "3") // only a separate file on a case-sensitive filesystem
	write(t, dir, "X.txt", "4")
	write(t, dir, "E.txt", "5")
	other := t.TempDir()
	write(t, other, "stranger.txt", "6")
	info := func(d, name string) fs.FileInfo {
		fi, err := os.Lstat(filepath.Join(d, name))
		if err != nil {
			t.Fatal(err)
		}
		return pin(fi)
	}

	// Exact match wins, even when a name that differs only in case exists too.
	if got, err := canonicalName(dirCache{}, dir, "exact.txt", info(dir, "exact.txt")); err != nil || got != "exact.txt" {
		t.Errorf("exact: got %q, %v", got, err)
	}
	// Differs only in case: the stored name is returned (what a case-insensitive
	// filesystem would hand us for "real.txt"), because it is the same file.
	if got, err := canonicalName(dirCache{}, dir, "real.txt", info(dir, "Real.txt")); err != nil || got != "Real.txt" {
		t.Errorf("case: got %q, %v", got, err)
	}
	// A case-folded name that is a DIFFERENT file than the one found must not be trusted:
	// "e.txt" folds to E.txt, but the file that was found is X.txt, so X.txt is the answer.
	if got, err := canonicalName(dirCache{}, dir, "e.txt", info(dir, "X.txt")); err != nil || got != "X.txt" {
		t.Errorf("fold to another file: got %q, %v, want X.txt", got, err)
	}
	// Not a case difference (a different spelling of the same file, as with Unicode forms
	// or 8.3 names): found by file identity.
	if got, err := canonicalName(dirCache{}, dir, "REAL~1.TXT", info(dir, "Real.txt")); err != nil || got != "Real.txt" {
		t.Errorf("same file: got %q, %v", got, err)
	}
	// Nothing in this folder is the file that was found: an error, not a guess.
	if got, err := canonicalName(dirCache{}, dir, "stranger.TXT", info(other, "stranger.txt")); err == nil || !strings.Contains(err.Error(), "cannot tell") {
		t.Errorf("no match: got %q, err %v, want a 'cannot tell' error", got, err)
	}
	// A folder that cannot be listed keeps the typed spelling.
	if got, err := canonicalName(dirCache{}, filepath.Join(dir, "missing"), "A.txt", info(dir, "Real.txt")); err != nil || got != "A.txt" {
		t.Errorf("unlistable folder: got %q, %v", got, err)
	}
}

// Two names for one file (hard links) and a typed name matching neither: ambiguous, an error.
func TestCanonicalNameAmbiguousHardLinks(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Real.txt", "1")
	if err := os.Link(filepath.Join(dir, "Real.txt"), filepath.Join(dir, "Alias.txt")); err != nil {
		t.Skipf("cannot create hard links here: %v", err)
	}
	fi, err := os.Lstat(filepath.Join(dir, "Real.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := canonicalName(dirCache{}, dir, "other-spelling", pin(fi)); err == nil {
		t.Errorf("got %q, want an ambiguity error", got)
	}
}

// A folder is listed once however many files of it are added.
func TestDirCacheListsAFolderOnce(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.txt", "1")
	c := dirCache{}
	first := c.list(dir)
	write(t, dir, "b.txt", "2") // created after the first listing
	if second := c.list(dir); second != first || second.set["b.txt"] {
		t.Error("the folder was listed again")
	}
}

// An absolute argument that reaches the project by another spelling must still be checked
// component by component below the project: a symlink inside the project is refused, not
// followed, whatever the spelling of the project path.
func TestAddAbsolutePathOtherSpellingStillRefusesLinksInsideTheProject(t *testing.T) {
	parent := t.TempDir()
	project := filepath.Join(parent, "real", "proj")
	if _, err := repo.Init(project); err != nil {
		t.Fatal(err)
	}
	write(t, project, "b/f.txt", "1")
	if err := os.Symlink(filepath.Join(parent, "real"), filepath.Join(parent, "alias")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	if err := os.Symlink("b", filepath.Join(project, "a")); err != nil { // a -> b, inside the project
		t.Skipf("cannot create symlinks here: %v", err)
	}
	for _, arg := range []string{
		filepath.Join(project, "a", "f.txt"),                 // spelling 1: the real path
		filepath.Join(parent, "alias", "proj", "a", "f.txt"), // spelling 2: through a link above the project
		filepath.Join(parent, "alias", "proj", "a"),          // the link itself
	} {
		if _, err := Add(project, []string{arg}); err == nil || !strings.Contains(err.Error(), "symbolic links") {
			t.Errorf("Add(%q): err = %v, want a refusal because a is a symlink", arg, err)
		}
	}
	// The same file through the real folder b is fine.
	if res, err := Add(project, []string{filepath.Join(parent, "alias", "proj", "b", "f.txt")}); err != nil || res.New != 1 {
		t.Errorf("through b: %+v, %v", res, err)
	}
}

// A link inside the project that points back at the project (self -> .) must be refused in
// every spelling of the project path. A walk that took the DEEPEST folder equal to the
// project would resolve it silently when the project is typed through another spelling.
func TestAddLinkBackToTheProjectIsRefusedInEverySpelling(t *testing.T) {
	parent := t.TempDir()
	project := filepath.Join(parent, "real", "proj")
	if _, err := repo.Init(project); err != nil {
		t.Fatal(err)
	}
	write(t, project, "f.txt", "1")
	if err := os.Symlink(filepath.Join(parent, "real"), filepath.Join(parent, "alias")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	if err := os.Symlink(".", filepath.Join(project, "self")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	sep := string(filepath.Separator)
	for _, arg := range []string{
		filepath.Join(project, "self", "f.txt"),
		filepath.Join(parent, "alias", "proj", "self", "f.txt"),
		filepath.Join(parent, "alias", "proj", "self"),
		filepath.Join(parent, "alias", "proj", "self") + sep, // trailing separator must not make the link be followed
	} {
		if _, err := Add(project, []string{arg}); err == nil || !strings.Contains(err.Error(), "symbolic links") {
			t.Errorf("Add(%q): err = %v, want a refusal because self is a symlink", arg, err)
		}
	}
}

// The project folder itself, named by an absolute path in another spelling, stages the
// whole project: it is the same folder.
func TestAddProjectFolderByAnotherSpelling(t *testing.T) {
	parent := t.TempDir()
	project := filepath.Join(parent, "real", "proj")
	if _, err := repo.Init(project); err != nil {
		t.Fatal(err)
	}
	write(t, project, "f.txt", "1")
	if err := os.Symlink(filepath.Join(parent, "real"), filepath.Join(parent, "alias")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	res, err := Add(project, []string{filepath.Join(parent, "alias", "proj")})
	if err != nil || res.New != 1 {
		t.Errorf("result = %+v, err = %v, want 1 new", res, err)
	}
}

// On Windows a long name has an 8.3 short name; adding by the short name must stage the long one.
// Skipped where short names do not exist (non-Windows, or generation switched off on the volume).
func TestAddByWindowsShortName(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("8.3 short names exist only on Windows")
	}
	project, repoDir := newProject(t)
	write(t, project, "LongFileName.txt", "x")
	if _, err := os.Lstat(filepath.Join(project, "LONGFI~1.TXT")); err != nil {
		t.Skip("8.3 short names are not generated on this volume")
	}
	if _, err := Add(project, []string{"LONGFI~1.TXT"}); err != nil {
		t.Fatal(err)
	}
	if got := staged(t, repoDir); len(got) != 1 || got["LongFileName.txt"] == "" {
		t.Errorf("index = %v, want only LongFileName.txt", got)
	}
}

// caseInsensitive reports whether dir's filesystem treats names that differ in case as one.
func caseInsensitive(t *testing.T, dir string) bool {
	t.Helper()
	write(t, dir, "CaseProbe.tmp", "x")
	_, err := os.Lstat(filepath.Join(dir, "caseprobe.tmp"))
	os.Remove(filepath.Join(dir, "CaseProbe.tmp"))
	return err == nil
}

// On Windows and macOS, "joat add a.txt" for a file stored as "A.txt" must stage "A.txt",
// so status and a later add of the real name agree. Runs only where the filesystem is
// case-insensitive (the Windows and macOS CI jobs); elsewhere it is skipped.
func TestAddStagesTheOnDiskSpellingNotTheTypedOne(t *testing.T) {
	project, repoDir := newProject(t)
	if !caseInsensitive(t, project) {
		t.Skip("filesystem is case-sensitive")
	}
	write(t, project, "Src/Main.go", "package main")
	if _, err := Add(project, []string{"src/main.GO"}); err != nil {
		t.Fatal(err)
	}
	if got := staged(t, repoDir); len(got) != 1 || got["Src/Main.go"] == "" {
		t.Errorf("index = %v, want only Src/Main.go", got)
	}
	res, err := Add(project, []string{"Src/Main.go"})
	if err != nil || res != (Result{Unchanged: 1}) {
		t.Errorf("second add under the real name: %+v, %v; want 1 unchanged", res, err)
	}
	// Typed in another case, the project's own .joat folder is still refused.
	if _, err := Add(project, []string{".JOAT"}); err == nil {
		t.Error("adding .JOAT was not refused")
	}
}

// macOS treats the composed and the decomposed spelling of an accented name as one file.
// Runs only where the filesystem does (the macOS CI job). The characters are built from
// code points so the source holds no invisible or look-alike characters.
func TestAddStagesTheOnDiskUnicodeForm(t *testing.T) {
	project, repoDir := newProject(t)
	composed := "cafe" + string(rune(0x301)) // e + combining acute accent
	onDisk := "caf" + string(rune(0xe9)) + ".txt"
	write(t, project, onDisk, "x")
	if _, err := os.Lstat(filepath.Join(project, composed+".txt")); err != nil {
		t.Skip("filesystem distinguishes Unicode forms")
	}
	if _, err := Add(project, []string{composed + ".txt"}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(project)
	if err != nil {
		t.Fatal(err)
	}
	var want string
	for _, e := range entries {
		if e.Name() != repo.DirName {
			want = e.Name()
		}
	}
	if got := staged(t, repoDir); len(got) != 1 || got[want] == "" {
		t.Errorf("index = %v, want the on-disk name %q", got, want)
	}
}

// Names are quoted in error messages, so a newline in a name cannot add a fake line.
func TestErrorMessagesQuoteFileNames(t *testing.T) {
	project, _ := newProject(t)
	name := "x\ny.txt"
	if err := os.WriteFile(filepath.Join(project, name), []byte("1"), 0o644); err != nil {
		t.Skipf("cannot create a file name with a newline here: %v", err)
	}
	_, err := Add(project, []string{"."})
	if err == nil {
		t.Fatal("expected an error for a name with a newline")
	}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("error message contains a raw newline: %q", err.Error())
	}
	if !strings.Contains(err.Error(), `x\ny.txt`) {
		t.Errorf("error message does not show the quoted name: %q", err.Error())
	}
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

func TestAddRefusesAJunctionInsideTheProject(t *testing.T) {
	project, repoDir := newProject(t)
	outside := t.TempDir()
	write(t, outside, "secret.txt", "outside")
	write(t, project, "ok.txt", "1")
	makeJunction(t, filepath.Join(project, "jl"), outside)
	for _, args := range [][]string{{"jl"}, {"jl/secret.txt"}, {"."}} {
		_, err := Add(project, args)
		if err == nil || !strings.Contains(err.Error(), "junctions") {
			t.Errorf("Add(%q): err = %v, want a refusal mentioning junctions", args, err)
		}
	}
	if got := staged(t, repoDir); len(got) != 0 {
		t.Errorf("index = %v, want empty", got)
	}
}

func TestAddWithAJunctionAsProjectFolderFailsClearly(t *testing.T) {
	project, _ := newProject(t)
	write(t, project, "a.txt", "1")
	link := filepath.Join(t.TempDir(), "projjunction")
	makeJunction(t, link, project)
	_, err := Add(link, []string{"a.txt"})
	if err == nil || !strings.Contains(err.Error(), "junction") {
		t.Errorf("err = %v, want a clear junction message", err)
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

// README on disk is renamed to readme: works on every file system, and staging the new name
// must not leave both in the index (ADR 0030).
func TestAddRefusesANameThatDiffersOnlyInCase(t *testing.T) {
	for _, c := range []struct{ old, new, moveFrom, moveTo string }{
		{"README", "readme", "README", "readme"},
		{"Dir/a.txt", "dir/a.txt", "Dir", "dir"},
	} {
		project, repoDir := newProject(t)
		write(t, project, c.old, "one")
		if _, err := Add(project, []string{"."}); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(project, c.moveFrom), filepath.Join(project, c.moveTo)); err != nil {
			t.Fatal(err)
		}
		write(t, project, "other.txt", "not stored if anything is refused")
		before := countFiles(t, filepath.Join(repoDir, "objects"))
		_, err := Add(project, []string{"."})
		if !errors.Is(err, ErrCaseClash) || !strings.Contains(err.Error(), c.moveFrom) || !strings.Contains(err.Error(), c.moveTo) {
			t.Errorf("%s: %v, want ErrCaseClash naming both", c.new, err)
		}
		if got := staged(t, repoDir); len(got) != 1 || got[c.old] == "" {
			t.Errorf("%s: the index changed: %v", c.new, got)
		}
		if n := countFiles(t, filepath.Join(repoDir, "objects")); n != before {
			t.Errorf("%s: %d objects, want %d", c.new, n, before)
		}

		ix, err := index.Read(repoDir) // as "joat rm" on the old name does
		if err != nil {
			t.Fatal(err)
		}
		ix.Remove(c.old)
		if err := ix.Write(repoDir); err != nil {
			t.Fatal(err)
		}
		if _, err := Add(project, []string{"."}); err != nil {
			t.Errorf("%s after dropping the old name: %v", c.new, err)
		}
	}
}

func TestAddRefusesTwoNewNamesThatDifferOnlyInCase(t *testing.T) {
	project, repoDir := newProject(t)
	if caseInsensitive(t, project) {
		t.Skip("this file system cannot hold both files")
	}
	write(t, project, "README", "one")
	write(t, project, "readme", "two")
	if _, err := Add(project, []string{"."}); !errors.Is(err, ErrCaseClash) {
		t.Errorf("%v, want ErrCaseClash", err)
	}
	if indexExists(repoDir) {
		t.Error("something was staged")
	}
}

// A repository from before this rule may hold both names; its files can still be updated.
func TestAddKeepsWorkingWhenBothNamesAreAlreadyStaged(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "readme", "one")
	if _, err := Add(project, []string{"."}); err != nil {
		t.Fatal(err)
	}
	id := staged(t, repoDir)["readme"]
	ix := index.New()
	for _, p := range []string{"README", "readme"} {
		if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := ix.Write(repoDir); err != nil {
		t.Fatal(err)
	}
	write(t, project, "readme", "two")
	if res, err := Add(project, []string{"readme"}); err != nil || res.Modified != 1 {
		t.Errorf("%+v, %v", res, err)
	}
}

func TestAddRefusesNamesThatAreDevicesOnWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("such files may not exist here; the refusal itself is tested below")
	}
	for _, name := range []string{"NUL", "src/aux.c", "com1/readme"} {
		project, repoDir := newProject(t)
		write(t, project, name, "x")
		write(t, project, "a.txt", "not stored if anything is refused")
		before := countFiles(t, filepath.Join(repoDir, "objects"))
		if _, err := Add(project, []string{"."}); !errors.Is(err, ErrReserved) || !strings.Contains(err.Error(), `"`+name+`"`) {
			t.Errorf("%s: %v, want ErrReserved naming it", name, err)
		}
		if indexExists(repoDir) || countFiles(t, filepath.Join(repoDir, "objects")) != before {
			t.Errorf("%s: something was stored", name)
		}
		if _, err := Add(project, []string{"a.txt"}); err != nil {
			t.Errorf("other files must still work: %v", err)
		}
	}
}

func TestReservedNamesAlreadyStagedCanBeUpdated(t *testing.T) {
	ix := index.New()
	if err := ix.Set(index.Entry{Path: "aux.c", Mode: index.ModeFile, ID: strings.Repeat("a", 64)}); err != nil {
		t.Fatal(err)
	}
	if err := checkReserved(ix, []string{"aux.c", "b"}); err != nil {
		t.Error(err)
	}
	if err := checkReserved(ix, []string{"aux.c", "aux.h"}); !errors.Is(err, ErrReserved) {
		t.Errorf("%v, want ErrReserved", err)
	}
	if runtime.GOOS == "windows" {
		return // aux.c may not be an ordinary file here
	}
	project, repoDir := newProject(t)
	if err := ix.Write(repoDir); err != nil {
		t.Fatal(err)
	}
	write(t, project, "aux.c", "edited")
	if res, err := Add(project, []string{"aux.c"}); err != nil || res.Modified != 1 {
		t.Errorf("Add = %+v, %v; want one modified file", res, err)
	}
}

func TestAddRefusesCharactersThatWindowsForbids(t *testing.T) {
	const staged = "old?.txt"
	ix := index.New()
	if err := ix.Set(index.Entry{Path: staged, Mode: index.ModeFile, ID: strings.Repeat("a", 64)}); err != nil {
		t.Fatal(err)
	}
	if err := checkReserved(ix, []string{staged, "b"}); err != nil { // it can still be updated
		t.Error(err)
	}
	if err := checkReserved(ix, []string{staged, "new?/x"}); !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), `"new?/x"`) {
		t.Errorf("%v, want ErrForbidden naming the path", err)
	}
	if runtime.GOOS == "windows" {
		return // such files cannot exist here
	}
	project, repoDir := newProject(t)
	write(t, project, "a.txt", "not stored if anything is refused")
	write(t, project, "new/what?.txt", "x")
	before := countFiles(t, filepath.Join(repoDir, "objects"))
	if _, err := Add(project, []string{"."}); !errors.Is(err, ErrForbidden) {
		t.Errorf("%v, want ErrForbidden", err)
	}
	if indexExists(repoDir) || countFiles(t, filepath.Join(repoDir, "objects")) != before {
		t.Error("something was stored")
	}
	if err := ix.Write(repoDir); err != nil {
		t.Fatal(err)
	}
	write(t, project, staged, "edited")
	if res, err := Add(project, []string{staged}); err != nil || res.Modified != 1 {
		t.Errorf("Add = %+v, %v; want one modified file", res, err)
	}
}

// The file has a size but no content on disk, so a test that read it would be slow, not wrong:
// what matters is that nothing is stored.
func TestAddRefusesAFileOverTheLimit(t *testing.T) {
	project, repoDir := newProject(t)
	write(t, project, "a.txt", "not stored if anything is refused")
	write(t, project, "big.bin", "")
	if err := os.Truncate(filepath.Join(project, "big.bin"), store.MaxBlobSize+1); err != nil {
		t.Skip(err) // no room for it
	}
	before := countFiles(t, filepath.Join(repoDir, "objects"))
	if _, err := Add(project, []string{"."}); !errors.Is(err, store.ErrTooLarge) || !strings.Contains(err.Error(), `"big.bin"`) {
		t.Errorf("%v, want ErrTooLarge naming the file", err)
	}
	if indexExists(repoDir) || countFiles(t, filepath.Join(repoDir, "objects")) != before {
		t.Error("something was stored")
	}
}

// The size check before reading cannot see a file that grows afterwards.
func TestReadCheckedRefusesAFileThatGrew(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("small"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	info.Size()
	if !os.SameFile(info, info) { // Windows reads the identity lazily; do it before the change
		t.Skip("no file identity here")
	}
	if err := os.Truncate(p, store.MaxBlobSize+1); err != nil {
		t.Skip(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err = readChecked(candidate{osPath: p, info: info})
	runtime.ReadMemStats(&after)
	if !errors.Is(err, store.ErrTooLarge) {
		t.Errorf("%v, want ErrTooLarge", err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
		t.Errorf("the file was read: %d bytes allocated", used)
	}
}
