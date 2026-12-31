package refs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/priyanshupathak32/joat/internal/repo"
)

var (
	idA = strings.Repeat("a", 64)
	idB = strings.Repeat("b", 64)
	idC = strings.Repeat("c", 64)
)

func newRepo(t *testing.T) string {
	t.Helper()
	root, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHead(t *testing.T) {
	r := newRepo(t)
	if got, err := Head(r); err != nil || got != "main" {
		t.Errorf("fresh repository: Head = %q, %v; want main", got, err)
	}
	// A repository made before commits existed has no HEAD file and means main.
	os.Remove(filepath.Join(r, "HEAD"))
	if got, err := Head(r); err != nil || got != "main" {
		t.Errorf("no HEAD file: Head = %q, %v; want main", got, err)
	}
	write(t, filepath.Join(r, "HEAD"), "ref: refs/heads/dev\n")
	if got, err := Head(r); err != nil || got != "dev" {
		t.Errorf("Head = %q, %v; want dev", got, err)
	}
}

func TestHeadRefusesDetachedAndCorrupt(t *testing.T) {
	r := newRepo(t)
	head := filepath.Join(r, "HEAD")
	write(t, head, idA+"\n")
	if _, err := Head(r); err == nil || !strings.Contains(err.Error(), "detached") {
		t.Errorf("detached HEAD: err = %v", err)
	}
	for name, content := range map[string]string{
		"garbage":            "hello\n",
		"empty":              "",
		"no newline":         "ref: refs/heads/main",
		"two lines":          "ref: refs/heads/main\nextra\n",
		"nested branch":      "ref: refs/heads/a/b\n",
		"dotdot":             "ref: refs/heads/..\n",
		"lock suffix":        "ref: refs/heads/main.lock\n",
		"leading dash":       "ref: refs/heads/-x\n",
		"empty name":         "ref: refs/heads/\n",
		"wrong prefix":       "ref: refs/tags/v1\n",
		"CRLF":               "ref: refs/heads/main\r\n",
		"repository folder":  "ref: refs/heads/.joat\n",
		"uppercase id style": strings.ToUpper(idA) + "\n",
	} {
		write(t, head, content)
		if _, err := Head(r); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: Head err = %v, want ErrCorrupt", name, err)
		}
	}
}

func TestValidBranch(t *testing.T) {
	for _, ok := range []string{"main", "dev", "feature-1", "v1.0", "ünï", "a b"} {
		if err := ValidBranch(ok); err != nil {
			t.Errorf("ValidBranch(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", ".", "..", "a/b", "x.lock", "-x", "a\nb", "a:b", `a\b`, ".joat", "JOAT~1", "a."} {
		if err := ValidBranch(bad); err == nil {
			t.Errorf("ValidBranch(%q) accepted it", bad)
		}
	}
}

func TestBranchReadsAndRefusesCorruptFiles(t *testing.T) {
	r := newRepo(t)
	if id, found, err := Branch(r, "main"); err != nil || found || id != "" {
		t.Errorf("no commits yet: %q, %v, %v; want not found", id, found, err)
	}
	path := filepath.Join(r, "refs", "heads", "main")
	write(t, path, idA+"\n")
	if id, found, err := Branch(r, "main"); err != nil || !found || id != idA {
		t.Errorf("Branch = %q, %v, %v", id, found, err)
	}
	for name, content := range map[string]string{
		"no newline": idA,
		"two lines":  idA + "\n" + idB + "\n",
		"uppercase":  strings.ToUpper(idA) + "\n",
		"short":      "abc\n",
		"empty":      "",
		"CRLF":       idA + "\r\n",
	} {
		write(t, path, content)
		if _, _, err := Branch(r, "main"); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: err = %v, want ErrCorrupt", name, err)
		}
	}
	if _, _, err := Branch(r, "../x"); err == nil {
		t.Error("Branch accepted a path-like name")
	}
}

func TestUpdateCreatesThenMoves(t *testing.T) {
	r := newRepo(t)
	path := filepath.Join(r, "refs", "heads", "main")
	if err := Update(r, "main", "", idA); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != idA+"\n" {
		t.Errorf("branch file = %q, want exactly the ID and a newline", data)
	}
	if err := Update(r, "main", idA, idB); err != nil {
		t.Fatal(err)
	}
	if id, _, _ := Branch(r, "main"); id != idB {
		t.Errorf("branch = %s, want %s", id, idB)
	}
	if _, err := os.Stat(path + ".lock"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("lock file left behind after success (stat err %v)", err)
	}
}

func TestUpdateRefusesWhenTheBranchMoved(t *testing.T) {
	r := newRepo(t)
	if err := Update(r, "main", "", idA); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(r, "refs", "heads", "main")
	for name, old := range map[string]string{
		"wrong old value":                  idB,
		"expects no branch but one exists": "",
	} {
		err := Update(r, "main", old, idC)
		if !errors.Is(err, ErrMoved) {
			t.Errorf("%s: err = %v, want ErrMoved", name, err)
		}
		if data, _ := os.ReadFile(path); string(data) != idA+"\n" {
			t.Errorf("%s: branch changed to %q", name, data)
		}
		if _, serr := os.Stat(path + ".lock"); !errors.Is(serr, os.ErrNotExist) {
			t.Errorf("%s: lock left behind", name)
		}
	}
	// Expecting a commit on a branch that does not exist.
	err := Update(r, "other", idA, idB)
	if !errors.Is(err, ErrMoved) {
		t.Errorf("missing branch with an old value: err = %v, want ErrMoved", err)
	}
	if _, serr := os.Stat(filepath.Join(r, "refs", "heads", "other")); !errors.Is(serr, os.ErrNotExist) {
		t.Error("a refused update created the branch")
	}
}

func TestUpdateRefusesWhileLockedAndKeepsSomeoneElsesLock(t *testing.T) {
	r := newRepo(t)
	if err := Update(r, "main", "", idA); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(r, "refs", "heads", "main.lock")
	write(t, lock, "held by someone\n")
	err := Update(r, "main", idA, idB)
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("err = %v, want ErrLocked", err)
	}
	if !strings.Contains(err.Error(), lock) || !strings.Contains(err.Error(), "delete") {
		t.Errorf("error %q should name the lock file and say it can be deleted", err)
	}
	if id, _, _ := Branch(r, "main"); id != idA {
		t.Errorf("branch moved to %s despite the lock", id)
	}
	if data, rerr := os.ReadFile(lock); rerr != nil || string(data) != "held by someone\n" {
		t.Errorf("the other holder's lock file was disturbed: %q, %v", data, rerr)
	}
}

// CheckUpdate answers the same questions as Update would, but writes nothing.
func TestCheckUpdateMatchesUpdateWithoutWriting(t *testing.T) {
	r := newRepo(t)
	if err := CheckUpdate(r, "main", ""); err != nil { // no branch, none expected
		t.Errorf("fresh branch: %v", err)
	}
	if err := Update(r, "main", "", idA); err != nil {
		t.Fatal(err)
	}
	if err := CheckUpdate(r, "main", idA); err != nil {
		t.Errorf("branch at the expected value: %v", err)
	}
	for name, old := range map[string]string{"wrong value": idB, "expects none but exists": ""} {
		if err := CheckUpdate(r, "main", old); !errors.Is(err, ErrMoved) {
			t.Errorf("%s: err = %v, want ErrMoved", name, err)
		}
	}
	if err := CheckUpdate(r, "other", idA); !errors.Is(err, ErrMoved) {
		t.Errorf("missing branch with an old value: %v, want ErrMoved", err)
	}
	if err := CheckUpdate(r, "bad name/..", ""); err == nil {
		t.Error("invalid name accepted")
	}
	lock := filepath.Join(r, "refs", "heads", "main.lock")
	write(t, lock, "held\n")
	err := CheckUpdate(r, "main", idA)
	if !errors.Is(err, ErrLocked) || !strings.Contains(err.Error(), lock) {
		t.Errorf("locked: err = %v, want ErrLocked naming the lock", err)
	}
	if data, rerr := os.ReadFile(lock); rerr != nil || string(data) != "held\n" {
		t.Errorf("CheckUpdate disturbed the lock file: %q, %v", data, rerr)
	}
	if id, _, _ := Branch(r, "main"); id != idA {
		t.Errorf("CheckUpdate changed the branch to %s", id)
	}
}

func TestUpdateRejectsBadArguments(t *testing.T) {
	r := newRepo(t)
	for _, tt := range []struct{ branch, old, id string }{
		{"../x", "", idA}, {"main", "", "short"}, {"main", "short", idA}, {"main", "", strings.ToUpper(idA)}, {"x.lock", "", idA},
	} {
		if err := Update(r, tt.branch, tt.old, tt.id); err == nil {
			t.Errorf("Update(%q, %q, %q) succeeded", tt.branch, tt.old, tt.id)
		}
	}
}

// Many processes' worth of updaters, all expecting the branch at idA: exactly one wins and
// the branch ends at the winner's value (run under -race by the eval gate).
func TestConcurrentUpdatesExactlyOneWins(t *testing.T) {
	r := newRepo(t)
	if err := Update(r, "main", "", idA); err != nil {
		t.Fatal(err)
	}
	const workers = 12
	ids := make([]string, workers)
	for i := range ids {
		ids[i] = strings.Repeat("d", 62) + string(rune('0'+i/10)) + string(rune('0'+i%10)) // 64 hex characters, distinct
	}
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = Update(r, "main", idA, ids[i])
		}()
	}
	wg.Wait()
	winner := -1
	for i, err := range errs {
		switch {
		case err == nil:
			if winner >= 0 {
				t.Fatalf("two updaters won: %d and %d", winner, i)
			}
			winner = i
		case !errors.Is(err, ErrMoved) && !errors.Is(err, ErrLocked):
			t.Errorf("updater %d: unexpected error %v", i, err)
		}
	}
	if winner < 0 {
		t.Fatal("no updater won")
	}
	if id, _, _ := Branch(r, "main"); id != ids[winner] {
		t.Errorf("branch = %s, want the winner's %s", id, ids[winner])
	}
}

func TestListAndCreate(t *testing.T) {
	r := newRepo(t)
	if names, err := List(r); err != nil || len(names) != 0 {
		t.Fatalf("fresh repository: List = %v, %v; want none", names, err)
	}
	if _, err := Create(r, "dev"); !errors.Is(err, ErrNoCommits) {
		t.Fatalf("Create with no commits: err = %v, want ErrNoCommits", err)
	}
	write(t, filepath.Join(r, "refs", "heads", "main"), idA+"\n")
	id, err := Create(r, "dev")
	if err != nil || id != idA {
		t.Fatalf("Create = %q, %v; want %s", id, err, idA)
	}
	if data, _ := os.ReadFile(filepath.Join(r, "refs", "heads", "dev")); string(data) != idA+"\n" {
		t.Errorf("branch file = %q", data)
	}
	if head, _ := Head(r); head != "main" {
		t.Errorf("Create moved HEAD to %q", head)
	}
	if _, err := Create(r, "dev"); !errors.Is(err, ErrExists) {
		t.Errorf("second Create: err = %v, want ErrExists", err)
	}
	if _, err := Create(r, "main"); !errors.Is(err, ErrExists) {
		t.Errorf("Create of the current branch: err = %v, want ErrExists", err)
	}
	for _, bad := range []string{"", "-x", "a/b", "x.lock", ".", ".."} {
		if _, err := Create(r, bad); err == nil {
			t.Errorf("Create(%q) succeeded", bad)
		}
	}
	// Strays are skipped: lock file, folder, invalid name.
	write(t, filepath.Join(r, "refs", "heads", "zed.lock"), idB+"\n")
	if err := os.MkdirAll(filepath.Join(r, "refs", "heads", "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(r, "refs", "heads", "-flag"), idB+"\n")
	write(t, filepath.Join(r, "refs", "heads", "alpha"), idB+"\n")
	names, err := List(r)
	if err != nil || strings.Join(names, ",") != "alpha,dev,main" {
		t.Errorf("List = %v, %v; want alpha,dev,main", names, err)
	}
}

func TestListFailsOnACorruptBranch(t *testing.T) {
	r := newRepo(t)
	write(t, filepath.Join(r, "refs", "heads", "main"), idA+"\n")
	write(t, filepath.Join(r, "refs", "heads", "broken"), "not an id\n")
	if _, err := List(r); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "broken") {
		t.Errorf("List: err = %v, want ErrCorrupt naming broken", err)
	}
}

func TestCreateOnADetachedHeadIsRefused(t *testing.T) {
	r := newRepo(t)
	write(t, filepath.Join(r, "HEAD"), idA+"\n")
	if _, err := Create(r, "dev"); err == nil || !strings.Contains(err.Error(), "detached") {
		t.Errorf("err = %v", err)
	}
}

func TestConcurrentCreateOfOneName(t *testing.T) {
	r := newRepo(t)
	write(t, filepath.Join(r, "refs", "heads", "main"), idA+"\n")
	const n = 8
	var wg sync.WaitGroup
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := Create(r, "race")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrExists), errors.Is(err, ErrLocked):
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 {
		t.Errorf("%d creators won, want exactly 1", wins)
	}
	if got, found, err := Branch(r, "race"); err != nil || !found || got != idA {
		t.Errorf("Branch = %q, %v, %v", got, found, err)
	}
}

func TestSetHead(t *testing.T) {
	r := newRepo(t)
	if err := SetHead(r, "dev"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(r, "HEAD")); string(data) != "ref: refs/heads/dev\n" {
		t.Errorf("HEAD = %q", data)
	}
	if got, err := Head(r); err != nil || got != "dev" {
		t.Errorf("Head = %q, %v", got, err)
	}
	for _, bad := range []string{"", "-x", "a/b", "x.lock"} {
		if err := SetHead(r, bad); err == nil {
			t.Errorf("SetHead(%q) succeeded", bad)
		}
	}
	if entries, _ := os.ReadDir(r); len(entries) > 0 {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "HEAD-tmp-") {
				t.Errorf("temp file left behind: %s", e.Name())
			}
		}
	}
}

func TestDelete(t *testing.T) {
	rd := newRepo(t)
	id1, id2 := strings.Repeat("a", 64), strings.Repeat("b", 64)
	if err := Update(rd, "dev", "", id1); err != nil {
		t.Fatal(err)
	}
	lock := branchPath(rd, "dev") + ".lock"
	present := func() bool { _, found, err := Branch(rd, "dev"); return err == nil && found }

	if err := Delete(rd, "dev", id2); !errors.Is(err, ErrMoved) || !present() {
		t.Errorf("branch at another commit: %v, present %v", err, present())
	}
	if _, err := os.Lstat(lock); err == nil {
		t.Error("a refused delete left its lock")
	}
	write(t, lock, "")
	if err := Delete(rd, "dev", id1); !errors.Is(err, ErrLocked) || !present() {
		t.Errorf("locked: %v, present %v", err, present())
	}
	if _, err := os.Lstat(lock); err != nil {
		t.Error("deleted someone else's lock")
	}
	os.Remove(lock)
	if err := Delete(rd, "dev", id1); err != nil || present() {
		t.Errorf("delete: %v, present %v", err, present())
	}
	if _, err := os.Lstat(lock); err == nil {
		t.Error("the lock was left behind")
	}
	if err := Delete(rd, "dev", id1); !errors.Is(err, ErrMoved) {
		t.Errorf("already gone: %v", err)
	}
	if Delete(rd, "../HEAD", id1) == nil || Delete(rd, "dev", "") == nil {
		t.Error("bad arguments accepted")
	}
}

func TestDeleteRefusesTheCurrentBranchUnderAnyName(t *testing.T) {
	rd := newRepo(t)
	id := strings.Repeat("a", 64)
	if err := Update(rd, "main", "", id); err != nil {
		t.Fatal(err)
	}
	names := []string{"main", "MAIN"}
	// A hard link stands in for a Windows short name: two names, one file.
	if err := os.Link(branchPath(rd, "main"), branchPath(rd, "alias")); err == nil {
		names = append(names, "alias")
	}
	for _, name := range names {
		if err := Delete(rd, name, id); !errors.Is(err, ErrCurrent) {
			t.Errorf("%s: %v, want ErrCurrent", name, err)
		}
	}
	if _, found, err := Branch(rd, "main"); err != nil || !found {
		t.Errorf("main: found %v, %v", found, err)
	}
}

// Whatever Delete's caller checked earlier, the branch may move or become current before the
// lock is taken. Both are checked again under the lock; otherwise a new commit would be lost.
func TestDeleteChecksAgainUnderTheLock(t *testing.T) {
	id1, id2 := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for name, tc := range map[string]struct {
		change func(rd string) error
		want   error
	}{
		"moved": {func(rd string) error {
			return os.WriteFile(branchPath(rd, "dev"), []byte(id2+"\n"), 0o644)
		}, ErrMoved},
		"became current": {func(rd string) error { return SetHead(rd, "dev") }, ErrCurrent},
	} {
		rd := newRepo(t)
		if err := Update(rd, "dev", "", id1); err != nil {
			t.Fatal(err)
		}
		err := deleteBranch(rd, "dev", id1, func() {
			if err := Update(rd, "dev", id1, id2); !errors.Is(err, ErrLocked) {
				t.Errorf("%s: a commit during the deletion: %v, want ErrLocked", name, err)
			}
			if err := tc.change(rd); err != nil {
				t.Fatal(err)
			}
		})
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
		if _, found, _ := Branch(rd, "dev"); !found {
			t.Errorf("%s: the branch is gone", name)
		}
	}
}

func TestDeleteAndItsLockFile(t *testing.T) {
	id1, id2 := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, tc := range []struct {
		name         string
		stuck, moved bool
	}{{name: "already gone"}, {name: "stuck", stuck: true}, {name: "stuck after a refusal", stuck: true, moved: true}} {
		rd := newRepo(t)
		if err := Update(rd, "dev", "", id1); err != nil {
			t.Fatal(err)
		}
		lock := branchPath(rd, "dev") + ".lock"
		err := deleteBranch(rd, "dev", id1, func() {
			os.Remove(lock)
			if tc.stuck { // a folder that is not empty cannot be removed
				write(t, filepath.Join(lock, "x"), "")
			}
			if tc.moved {
				write(t, branchPath(rd, "dev"), id2+"\n")
			}
		})
		if says := err != nil && strings.Contains(err.Error(), "lock file is still there"); says != tc.stuck {
			t.Errorf("%s: err = %v", tc.name, err)
		}
		if !tc.stuck && err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if errors.Is(err, ErrMoved) != tc.moved {
			t.Errorf("%s: err = %v, ErrMoved wanted: %v", tc.name, err, tc.moved)
		}
		if _, found, _ := Branch(rd, "dev"); found != tc.moved {
			t.Errorf("%s: branch present: %v", tc.name, found)
		}
	}
}

// On Windows and macOS both names are one file; the rule is the same everywhere (ADR 0030).
func TestCreateRefusesANameThatDiffersOnlyInCase(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "refs", "heads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Update(dir, "main", "", strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(dir, "Dev"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dev", "DEV", "Main"} {
		if _, err := Create(dir, name); !errors.Is(err, ErrExists) {
			t.Errorf("%s: %v, want ErrExists", name, err)
		}
	}
	if names, err := List(dir); err != nil || strings.Join(names, " ") != "Dev main" {
		t.Errorf("branches %v, %v", names, err)
	}
}

// Where case is ignored, dev.LOCK would be the lock file of dev.
func TestCreateRefusesLockInAnyCase(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "refs", "heads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Update(dir, "main", "", strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dev.lock", "dev.LOCK", "dev.Lock"} {
		if _, err := Create(dir, name); err == nil {
			t.Errorf("%s was created", name)
		}
	}
}

func TestCreateRefusesNamesThatAreDevicesOnWindows(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "refs", "heads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Update(dir, "main", "", strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"nul", "CON", "aux.fix", "com1"} {
		if _, err := Create(dir, name); err == nil || !strings.Contains(err.Error(), "device") {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
	if _, err := Create(dir, "console"); err != nil {
		t.Error(err)
	}
}

// A link could lead to a file without an end (ADR 0039).
func TestBranchThatIsALinkIsRefused(t *testing.T) {
	repoDir := t.TempDir()
	target := filepath.Join(t.TempDir(), "id")
	if err := errors.Join(os.MkdirAll(filepath.Join(repoDir, "refs", "heads"), 0o755), os.WriteFile(target, []byte(strings.Repeat("a", 64)+"\n"), 0o644)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(repoDir, "refs", "heads", "dev")); err != nil {
		t.Skip("cannot make a symlink here:", err)
	}
	if _, _, err := Branch(repoDir, "dev"); !errors.Is(err, ErrCorrupt) {
		t.Errorf("err = %v, want ErrCorrupt", err)
	}
}
