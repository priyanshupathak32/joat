package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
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
	if _, err := os.Stat(repoDir); err == nil {
		t.Error("hash-object without -w created a repository directory")
	}
}

func TestHashObjectWriteThenCatFile(t *testing.T) {
	inTempDir(t)
	var out bytes.Buffer
	if err := run([]string{"hash-object", "-w", "hello.txt"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != helloID {
		t.Errorf("printed %q, want %q", got, helloID)
	}
	if _, err := os.Stat(repoDir + "/objects/" + helloID[:2] + "/" + helloID[2:]); err != nil {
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
