package remove

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/status"
	"github.com/priyanshupathak32/joat/internal/store"
)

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

func add(t *testing.T, dir string, paths ...string) {
	t.Helper()
	if _, err := stage.Add(dir, paths); err != nil {
		t.Fatal(err)
	}
}

func save(t *testing.T, dir string) {
	t.Helper()
	_, err := commit.Do(filepath.Join(dir, repo.DirName), commit.Input{
		Author:  commit.Identity{Name: "T", Email: "t@example.com"},
		Message: "m", Now: time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
}

// committed is a repository whose only commit holds a.txt, d/b.txt, d/e/c.txt and dx.txt.
func committed(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := repo.Init(dir); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"a.txt", "d/b.txt", "d/e/c.txt", "dx.txt"} {
		put(t, dir, p, "content of "+p)
	}
	add(t, dir, ".")
	save(t, dir)
	return dir
}

func stagedPaths(t *testing.T, dir string) []string {
	t.Helper()
	ix, err := index.Read(filepath.Join(dir, repo.DirName))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ix.Entries() {
		out = append(out, e.Path)
	}
	return out
}

func exists(dir, rel string) bool {
	_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil
}

// check compares the index with want.
func check(t *testing.T, dir string, want ...string) {
	t.Helper()
	if got := stagedPaths(t, dir); !slices.Equal(got, want) {
		t.Errorf("index = %q, want %q", got, want)
	}
}

func TestRemoveStagesTheDeletionAndCommits(t *testing.T) {
	dir := committed(t)
	res, err := Remove(dir, []string{"a.txt", "./a.txt"}, Options{})
	if err != nil || res != (Result{Unstaged: 1, Deleted: 1}) {
		t.Fatalf("Remove = %+v, %v", res, err)
	}
	if exists(dir, "a.txt") {
		t.Error("the working file is still there")
	}
	check(t, dir, "d/b.txt", "d/e/c.txt", "dx.txt")
	st, err := status.Compute(dir)
	if err != nil || !slices.Equal(st.Removed, []string{"a.txt"}) || len(st.Deleted)+len(st.Untracked) != 0 {
		t.Errorf("status = %+v, %v", st, err)
	}
	save(t, dir)
	if st, err := status.Compute(dir); err != nil || len(st.Removed) != 0 {
		t.Errorf("status after the commit = %+v, %v", st, err)
	}
}

func TestRemoveCachedKeepsTheFile(t *testing.T) {
	dir := committed(t)
	put(t, dir, "a.txt", "edited") // the staged version is committed, so nothing is lost
	res, err := Remove(dir, []string{"a.txt"}, Options{Cached: true})
	if err != nil || res != (Result{Unstaged: 1}) {
		t.Fatalf("Remove = %+v, %v", res, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(got) != "edited" {
		t.Errorf("file = %q", got)
	}
	check(t, dir, "d/b.txt", "d/e/c.txt", "dx.txt")
}

func TestRemoveFolder(t *testing.T) {
	dir := committed(t)
	put(t, dir, "d/untracked.txt", "mine")
	if _, err := Remove(dir, []string{"d"}, Options{}); !errors.Is(err, ErrIsFolder) {
		t.Fatalf("without -r: %v", err)
	}
	res, err := Remove(dir, []string{"d/"}, Options{Recursive: true})
	if err != nil || res != (Result{Unstaged: 2, Deleted: 2}) {
		t.Fatalf("Remove = %+v, %v", res, err)
	}
	check(t, dir, "a.txt", "dx.txt") // dx.txt is not inside d
	if exists(dir, "d/e") || !exists(dir, "d/untracked.txt") {
		t.Error("want the emptied folder gone and the untracked file kept")
	}
}

func TestRemoveEverything(t *testing.T) {
	dir := committed(t)
	if _, err := Remove(dir, []string{"."}, Options{}); !errors.Is(err, ErrIsFolder) {
		t.Fatalf("without -r: %v", err)
	}
	if _, err := Remove(dir, []string{"."}, Options{Recursive: true}); err != nil {
		t.Fatal(err)
	}
	check(t, dir)
	if exists(dir, "a.txt") || exists(dir, "d") || !exists(dir, repo.DirName) {
		t.Error("want the files gone and .joat kept")
	}
	save(t, dir) // an empty tree on top of a commit is a real change
}

// Which combinations of committed, staged and working content are safe to remove.
func TestRemoveRefusesToLoseContent(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		stage, work          string // "" means unchanged
		plainOK, cachedOK    bool
		deleteWork, newEntry bool
	}{
		{name: "clean", plainOK: true, cachedOK: true},
		{name: "edited, not staged", work: "w", cachedOK: true},
		{name: "staged edit", stage: "s", cachedOK: true},
		{name: "staged, then edited again", stage: "s", work: "w"},
		{name: "staged edit, file deleted", stage: "s", deleteWork: true, plainOK: true, cachedOK: true},
		{name: "new file", newEntry: true, cachedOK: true},
		{name: "new file, then edited", newEntry: true, work: "w"},
	} {
		for _, cached := range []bool{false, true} {
			dir := committed(t)
			p := "a.txt"
			if tc.newEntry {
				p = "new.txt"
				put(t, dir, p, "new")
				add(t, dir, p)
			}
			if tc.stage != "" {
				put(t, dir, p, tc.stage)
				add(t, dir, p)
			}
			if tc.work != "" {
				put(t, dir, p, tc.work)
			}
			if tc.deleteWork {
				os.Remove(filepath.Join(dir, p))
			}
			before := stagedPaths(t, dir)
			// dx.txt is safe to remove, and must stay when the other argument is refused.
			_, err := Remove(dir, []string{"dx.txt", p}, Options{Cached: cached})
			ok := tc.plainOK
			if cached {
				ok = tc.cachedOK
			}
			if ok {
				if err != nil || slices.Contains(stagedPaths(t, dir), p) {
					t.Errorf("%s, cached %v: err %v, index %q", tc.name, cached, err, stagedPaths(t, dir))
				}
				continue
			}
			if !errors.Is(err, ErrWouldLose) {
				t.Errorf("%s, cached %v: err = %v, want ErrWouldLose", tc.name, cached, err)
			}
			if !slices.Equal(stagedPaths(t, dir), before) || !exists(dir, p) || !exists(dir, "dx.txt") {
				t.Errorf("%s, cached %v: a refused rm changed something", tc.name, cached)
			}
		}
	}
}

func TestRemoveBadArgumentsChangeNothing(t *testing.T) {
	dir := committed(t)
	put(t, dir, "untracked.txt", "x")
	for _, bad := range []string{"", "missing", "untracked.txt", "A.TXT", "D", "d/B.txt", "a.txt/x", ".joat/HEAD"} {
		if _, err := Remove(dir, []string{"a.txt", bad}, Options{Recursive: true}); err == nil || (bad != "" && !errors.Is(err, ErrNotStaged)) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, bad := range []string{"..", "../x", "d/../../x", filepath.Dir(dir)} {
		if _, err := Remove(dir, []string{"a.txt", bad}, Options{Recursive: true}); err == nil || errors.Is(err, ErrNotStaged) {
			t.Errorf("%q: %v, want outside the repository", bad, err)
		}
	}
	if _, err := Remove(dir, nil, Options{}); err == nil {
		t.Error("no arguments: no error")
	}
	check(t, dir, "a.txt", "d/b.txt", "d/e/c.txt", "dx.txt")
	if !exists(dir, "a.txt") || !exists(dir, "untracked.txt") {
		t.Error("a refused rm deleted a file")
	}
	if _, err := Remove(dir, []string{filepath.Join(dir, "d", "b.txt")}, Options{}); err != nil {
		t.Errorf("absolute path inside the project: %v", err)
	}
	if _, err := Remove(t.TempDir(), []string{"a"}, Options{}); err == nil {
		t.Error("outside a repository: no error")
	}
}

// A crash after the files went and before the index was written: the same command finishes.
func TestRemoveCanBeRunAgain(t *testing.T) {
	dir := committed(t)
	os.Remove(filepath.Join(dir, "d", "b.txt"))
	res, err := Remove(dir, []string{"d"}, Options{Recursive: true})
	if err != nil || res != (Result{Unstaged: 2, Deleted: 1}) {
		t.Fatalf("Remove = %+v, %v", res, err)
	}
	check(t, dir, "a.txt", "dx.txt")
}

func TestRemoveLeavesAFolderInTheFilesPlace(t *testing.T) {
	dir := committed(t)
	os.Remove(filepath.Join(dir, "a.txt"))
	put(t, dir, "a.txt/inner", "mine")
	if res, err := Remove(dir, []string{"a.txt"}, Options{}); err != nil || res.Deleted != 0 {
		t.Fatalf("Remove = %+v, %v", res, err)
	}
	if !exists(dir, "a.txt/inner") {
		t.Error("the folder's content was deleted")
	}
}

func TestRemoveNeverGoesThroughALink(t *testing.T) {
	dir := committed(t)
	outside := t.TempDir()
	put(t, outside, "b.txt", "content of d/b.txt") // the same content as the staged file
	if err := os.RemoveAll(filepath.Join(dir, "d")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "d")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if res, err := Remove(dir, []string{"d"}, Options{Recursive: true}); err != nil || res != (Result{Unstaged: 2}) {
		t.Fatalf("Remove = %+v, %v", res, err)
	}
	if !exists(outside, "b.txt") || !exists(dir, "d") {
		t.Error("rm deleted through a link, or the link itself")
	}

	// A link in the place of the file itself counts as an edit.
	os.Remove(filepath.Join(dir, "a.txt"))
	if err := os.Symlink(filepath.Join(outside, "b.txt"), filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := Remove(dir, []string{"a.txt"}, Options{}); !errors.Is(err, ErrWouldLose) {
		t.Errorf("link in the file's place: %v", err)
	}
	if !exists(dir, "a.txt") {
		t.Error("the link was deleted")
	}
}

// blobFile is where the content of dx.txt in committed is stored.
func blobFile(dir string) string {
	id := store.HashBlob([]byte("content of dx.txt"))
	return filepath.Join(dir, repo.DirName, "objects", id[:2], id[2:])
}

// A clean file whose stored copy is missing or damaged is the only copy left.
func TestRemoveKeepsTheLastReadableCopy(t *testing.T) {
	for name, damage := range map[string]func(string) error{
		"missing": os.Remove,
		"corrupt": func(p string) error {
			if err := os.Remove(p); err != nil { // objects may be read-only
				return err
			}
			return os.WriteFile(p, []byte("junk"), 0o644)
		},
	} {
		dir := committed(t)
		// dx.txt sorts last, so a check made while deleting would find it too late for a.txt.
		if err := damage(blobFile(dir)); err != nil {
			t.Fatal(err)
		}
		if _, err := Remove(dir, []string{"dx.txt", "a.txt"}, Options{}); !errors.Is(err, ErrWouldLose) {
			t.Errorf("%s: %v, want ErrWouldLose", name, err)
		}
		if !exists(dir, "a.txt") || !exists(dir, "dx.txt") {
			t.Errorf("%s: a refused rm deleted a file", name)
		}
	}
}

func TestRemoveFailingPartWayCanBeRunAgain(t *testing.T) {
	dir := committed(t)
	args, opt := []string{"a.txt", "d/b.txt"}, Options{}
	boom := errors.New("file is locked")
	res, err := remove(dir, args, opt, func(root, p string) error {
		if p == "d/b.txt" {
			return boom
		}
		return checkout.RemoveFile(root, p)
	})
	if !errors.Is(err, boom) || res != (Result{Deleted: 1}) {
		t.Fatalf("remove = %+v, %v", res, err)
	}
	check(t, dir, "a.txt", "d/b.txt", "d/e/c.txt", "dx.txt")
	if res, err := Remove(dir, args, opt); err != nil || res != (Result{Unstaged: 2, Deleted: 1}) {
		t.Fatalf("second run = %+v, %v", res, err)
	}
	check(t, dir, "d/e/c.txt", "dx.txt")
}

func TestRemoveReportsAFailedIndexWrite(t *testing.T) {
	dir := committed(t)
	ixPath := filepath.Join(dir, repo.DirName, "index")
	res, err := remove(dir, []string{"a.txt"}, Options{}, func(root, p string) error {
		// A folder in the place of the index makes the final rename fail.
		if err := errors.Join(os.Rename(ixPath, ixPath+".saved"), os.Mkdir(ixPath, 0o755)); err != nil {
			t.Fatal(err)
		}
		return checkout.RemoveFile(root, p)
	})
	if err == nil || res != (Result{Deleted: 1}) {
		t.Fatalf("remove = %+v, %v; want an error", res, err)
	}
	if err := errors.Join(os.Remove(ixPath), os.Rename(ixPath+".saved", ixPath)); err != nil {
		t.Fatal(err)
	}
	if res, err := Remove(dir, []string{"a.txt"}, Options{}); err != nil || res != (Result{Unstaged: 1}) {
		t.Fatalf("second run = %+v, %v", res, err)
	}
}
