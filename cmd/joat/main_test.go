package main

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
)

const helloID = "8aec4e4876f854f688d0ebfc8f37598f38e5fd6903cccc850ca36591175aeb60"

// inTempDir runs the test in a fresh working directory containing hello.txt ("hello").
func inTempDir(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.WriteFile("hello.txt", []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHashObjectPrintsIDWithoutWriting(t *testing.T) {
	inTempDir(t)
	var out bytes.Buffer
	if err := run([]string{"hash-object", "hello.txt"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != helloID {
		t.Errorf("printed %q, want %q", got, helloID)
	}
	if _, err := os.Stat(repo.DirName); err == nil {
		t.Error("hash-object without -w created a repository directory")
	}
}

func TestHashObjectWriteThenCatFile(t *testing.T) {
	inTempDir(t)
	var out bytes.Buffer
	if err := run([]string{"init"}, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run([]string{"hash-object", "-w", "hello.txt"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != helloID {
		t.Errorf("printed %q, want %q", got, helloID)
	}
	if _, err := os.Stat(repo.DirName + "/objects/" + helloID[:2] + "/" + helloID[2:]); err != nil {
		t.Errorf("-w did not store the object: %v", err)
	}

	out.Reset()
	if err := run([]string{"cat-file", helloID}, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "hello" {
		t.Errorf("cat-file printed %q, want %q", out.String(), "hello")
	}
}

func TestRunErrors(t *testing.T) {
	inTempDir(t)
	for _, args := range [][]string{
		nil,
		{"bogus"},
		{"hash-object"},
		{"hash-object", "missing.txt"},
		{"cat-file"},
		{"cat-file", strings.Repeat("0", 64)},
	} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("run(%q) returned no error", args)
		}
	}
}

func TestInitCommand(t *testing.T) {
	inTempDir(t)
	var out bytes.Buffer
	if err := run([]string{"init"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Initialised empty joat repository") {
		t.Errorf("unexpected output %q", out.String())
	}
	if fi, err := os.Stat(repo.DirName + "/objects"); err != nil || !fi.IsDir() {
		t.Errorf("objects/ missing: %v", err)
	}
	// Second init fails and says why.
	err := run([]string{"init"}, &out)
	if !errors.Is(err, repo.ErrAlreadyInitialised) {
		t.Errorf("second init err = %v, want ErrAlreadyInitialised", err)
	}
}

func TestInitIntoNamedDir(t *testing.T) {
	inTempDir(t)
	if err := run([]string{"init", "project/sub"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("project/sub/" + repo.DirName + "/refs"); err != nil {
		t.Errorf("repository not created in named dir: %v", err)
	}
}

func TestWriteAndCatNeedARepository(t *testing.T) {
	inTempDir(t)
	if err := run([]string{"hash-object", "-w", "hello.txt"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("hash-object -w err = %v, want ErrNotRepo", err)
	}
	if _, err := os.Stat(repo.DirName); err == nil {
		t.Error("hash-object -w created a repository on its own")
	}
	if err := run([]string{"cat-file", helloID}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("cat-file err = %v, want ErrNotRepo", err)
	}
}

func TestInitRejectsBadArguments(t *testing.T) {
	inTempDir(t)
	for _, args := range [][]string{{"init", ""}, {"init", "--bare"}, {"init", "a", "b"}} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("run(%q) returned no error", args)
		}
	}
	if _, err := os.Stat(repo.DirName); err == nil {
		t.Error("a rejected init created a repository")
	}
}

func TestAddStagesFilesAndReportsCounts(t *testing.T) {
	inTempDir(t)
	if err := run([]string{"init"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run([]string{"add", "hello.txt"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "staged 1 new, 0 modified, 0 unchanged" {
		t.Errorf("output = %q", got)
	}
	ix, err := index.Read(repo.DirName)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := ix.Get("hello.txt"); !ok || e.ID != helloID {
		t.Errorf("index entry = %+v, ok=%v, want id %s", e, ok, helloID)
	}

	out.Reset()
	if err := run([]string{"add", "hello.txt"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "staged 0 new, 0 modified, 1 unchanged" {
		t.Errorf("second add output = %q", got)
	}
}

func TestAddErrors(t *testing.T) {
	inTempDir(t)
	if err := run([]string{"add", "hello.txt"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("add outside a repository: err = %v, want ErrNotRepo", err)
	}
	if err := run([]string{"init"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add"}, {"add", "missing.txt"}, {"add", ".joat"}} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("run(%q) returned no error", args)
		}
	}
}
