package repo

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func TestInitFreshDir(t *testing.T) {
	project := t.TempDir()
	root, err := Init(project)
	if err != nil {
		t.Fatal(err)
	}
	if root != filepath.Join(project, DirName) {
		t.Errorf("root = %s", root)
	}
	for _, sub := range []string{"objects", "refs", filepath.Join("refs", "heads")} {
		if !isDir(filepath.Join(root, sub)) {
			t.Errorf("%s/ was not created", sub)
		}
	}
	head, err := os.ReadFile(filepath.Join(root, "HEAD"))
	if err != nil || string(head) != "ref: refs/heads/main\n" {
		t.Errorf("HEAD = %q, %v; want %q", head, err, "ref: refs/heads/main\n")
	}
}

func TestInitCreatesMissingParents(t *testing.T) {
	project := filepath.Join(t.TempDir(), "a", "b", "c") // none of a, b, c exist
	if _, err := Init(project); err != nil {
		t.Fatal(err)
	}
	if !isDir(filepath.Join(project, DirName, "objects")) {
		t.Error("repository not created under new parents")
	}
}

func TestInitTwiceKeepsExistingData(t *testing.T) {
	project := t.TempDir()
	root, err := Init(project)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "objects", "keep-me")
	if err := os.WriteFile(marker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err = Init(project)
	if !errors.Is(err, ErrAlreadyInitialised) {
		t.Fatalf("second Init err = %v, want ErrAlreadyInitialised", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Error("second Init damaged the existing repository")
	}
}

func TestInitFailsWhenProjectPathIsAFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(file); err == nil {
		t.Error("Init inside a regular file returned no error")
	}
}

func TestCheck(t *testing.T) {
	project := t.TempDir()
	if _, err := Check(project); !errors.Is(err, ErrNotRepo) {
		t.Errorf("before init: err = %v, want ErrNotRepo", err)
	}
	if _, err := Init(project); err != nil {
		t.Fatal(err)
	}
	if root, err := Check(project); err != nil || root != filepath.Join(project, DirName) {
		t.Errorf("after init: %s, %v", root, err)
	}
}

func TestInitWhenDotJoatIsAFile(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, DirName), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Init(project)
	if err == nil || errors.Is(err, ErrAlreadyInitialised) {
		t.Errorf("err = %v, want a 'not a directory' error", err)
	}
	if _, err := Check(project); !errors.Is(err, ErrNotRepo) {
		t.Errorf("Check err = %v, want ErrNotRepo", err)
	}
}

func TestInitErrorMessageIsClear(t *testing.T) {
	project := t.TempDir()
	if _, err := Init(project); err != nil {
		t.Fatal(err)
	}
	_, err := Init(project)
	if err == nil || !strings.Contains(err.Error(), "already a joat repository") || !strings.Contains(err.Error(), DirName) {
		t.Errorf("unclear message: %v", err)
	}
}

// Note: the cleanup branch in Init (RemoveAll after a failed sub-folder) is not tested;
// forcing mkdir to fail inside a fresh directory is platform specific. Recorded as deferred.
func TestInitLeavesExactlyThreeEntries(t *testing.T) {
	project := t.TempDir()
	root, err := Init(project)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 3 {
		t.Errorf("repository has %d entries, want 3 (HEAD, objects, refs)", len(entries))
	}
}

func TestInitConcurrentOnlyOneWins(t *testing.T) {
	project := t.TempDir()
	const n = 8
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = Init(project)
		}()
	}
	wg.Wait()
	wins := 0
	for _, err := range errs {
		if err == nil {
			wins++
		} else if !errors.Is(err, ErrAlreadyInitialised) {
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 {
		t.Errorf("%d inits succeeded, want exactly 1", wins)
	}
}
