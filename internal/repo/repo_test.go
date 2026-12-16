package repo

import (
	"errors"
	"os"
	"path/filepath"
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
	for _, sub := range []string{"objects", "refs"} {
		if !isDir(filepath.Join(root, sub)) {
			t.Errorf("%s/ was not created", sub)
		}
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
