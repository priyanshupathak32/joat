package main

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/crashtest"
	"github.com/priyanshupathak32/joat/internal/fsck"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/merge"
	"github.com/priyanshupathak32/joat/internal/mergestate"
	"github.com/priyanshupathak32/joat/internal/operation"
	"github.com/priyanshupathak32/joat/internal/oplock"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/remove"
	"github.com/priyanshupathak32/joat/internal/repack"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/tree"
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

func TestLsFiles(t *testing.T) {
	inTempDir(t)
	if err := run([]string{"ls-files"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("ls-files outside a repository: err = %v, want ErrNotRepo", err)
	}
	if err := run([]string{"init"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run([]string{"ls-files"}, &out); err != nil || out.Len() != 0 {
		t.Errorf("empty index: err = %v, output %q, want nothing", err, out.String())
	}

	if err := os.WriteFile("b.txt", []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"add", "hello.txt", "b.txt"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run([]string{"ls-files"}, &out); err != nil {
		t.Fatal(err)
	}
	if want := "b.txt\nhello.txt\n"; out.String() != want {
		t.Errorf("ls-files = %q, want %q", out.String(), want)
	}
	out.Reset()
	if err := run([]string{"ls-files", "-s"}, &out); err != nil {
		t.Fatal(err)
	}
	want := "100644 " + helloID + " b.txt\n100644 " + helloID + " hello.txt\n"
	if out.String() != want {
		t.Errorf("ls-files -s = %q, want %q", out.String(), want)
	}
	for _, args := range [][]string{{"ls-files", "-x"}, {"ls-files", "-s", "extra"}, {"ls-files", "a.txt"}} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("run(%q) returned no error", args)
		}
	}
}

func TestStatusCommand(t *testing.T) {
	inTempDir(t)
	if err := run([]string{"status"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("status outside a repository: err = %v, want ErrNotRepo", err)
	}
	if err := run([]string{"init"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	// hello.txt exists but is not staged.
	var out bytes.Buffer
	if err := run([]string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	if want := "On branch main, no commits yet\nNothing to commit.\nUntracked (1):\n  hello.txt\n"; out.String() != want {
		t.Errorf("status = %q, want %q", out.String(), want)
	}

	if err := run([]string{"add", "hello.txt"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("hello.txt", []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("new.txt", []byte("n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run([]string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	want := "On branch main, no commits yet\nTo be committed (1):\n  new:      hello.txt\nNot staged (1):\n  modified: hello.txt\nUntracked (1):\n  new.txt\n"
	if out.String() != want {
		t.Errorf("status = %q, want %q", out.String(), want)
	}

	os.Remove("hello.txt")
	os.Remove("new.txt")
	out.Reset()
	if err := run([]string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	want = "On branch main, no commits yet\nTo be committed (1):\n  new:      hello.txt\nNot staged (1):\n  deleted:  hello.txt\n"
	if out.String() != want {
		t.Errorf("status = %q, want %q", out.String(), want)
	}

	if err := run([]string{"status", "extra"}, &bytes.Buffer{}); err == nil {
		t.Error("status with an argument returned no error")
	}
}

func TestDisplayQuotesControlCharactersOnly(t *testing.T) {
	for in, want := range map[string]string{
		"plain.txt":          "plain.txt",
		"with space/ünï.txt": "with space/ünï.txt",
		"x\x1b[2Ky":          `"x\x1b[2Ky"`,
		"tab\there":          `"tab\there"`,
	} {
		if got := display(in); got != want {
			t.Errorf("display(%q) = %s, want %s", in, got, want)
		}
	}
}

// The tricky characters are built from code points, never typed into this file, so the
// source itself contains no invisible or direction-changing characters.
var (
	bidiOverride = string(rune(0x202e)) // right-to-left override
	zeroWidth    = string(rune(0x200b)) // zero width space
	esc          = string(rune(0x1b))
)

func TestDisplayQuotesBidiAndInvalidUTF8(t *testing.T) {
	for _, in := range []string{"evil" + bidiOverride + "txt.exe", "bad\x9bbyte", "zero" + zeroWidth + "width"} {
		got := display(in)
		if got == in || !strings.HasPrefix(got, `"`) {
			t.Errorf("display(%q) = %s, want it quoted", in, got)
		}
		if strings.ContainsAny(got, bidiOverride+"\x9b"+zeroWidth) {
			t.Errorf("display(%q) = %q still contains the raw character", in, got)
		}
	}
}

func TestSanitizeErrorMessages(t *testing.T) {
	tests := []struct{ in, want string }{
		{"read \"a.txt\": no such file", "read \"a.txt\": no such file"},
		// A newline inside a wrapped OS error (a name with a newline) must not add a line.
		{"open /p/d" + "\n" + "FAKE: done: permission denied", `open /p/d\nFAKE: done: permission denied`},
		{"tab" + "\t" + "here", `tab\there`},
		{"open x" + esc + "[2Ky: denied", `open x\u001b[2Ky: denied`},
		{"open a" + bidiOverride + "b", `open a\u202eb`},
		{"open a\x9bb", `open a\x9bb`},
		{"\u00fcn\u00ef with space", "\u00fcn\u00ef with space"},
	}
	for _, tt := range tests {
		if got := sanitize(tt.in); got != tt.want {
			t.Errorf("sanitize(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestUsageErrorsAreTypedAndKeepTheirNewlines(t *testing.T) {
	for _, args := range [][]string{nil, {"bogus"}, {"init", ""}, {"status", "x"}, {"ls-files", "-x"}} {
		err := run(args, &bytes.Buffer{})
		var ue usageError
		if !errors.As(err, &ue) || !strings.Contains(string(ue), "usage:") {
			t.Errorf("run(%q): err = %v, want a usageError containing the help text", args, err)
		}
	}
	// The argument that is echoed back is quoted, so it cannot inject lines.
	err := run([]string{"bad" + "\n" + "command"}, &bytes.Buffer{})
	var ue usageError
	if !errors.As(err, &ue) || !strings.Contains(string(ue), `"bad\ncommand"`) {
		t.Errorf("err = %v, want the command name quoted", err)
	}
}

func TestStatusOfAnEmptyRepository(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := run([]string{"init"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run([]string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	if want := "On branch main, no commits yet\nNothing to commit.\n"; out.String() != want {
		t.Errorf("status = %q, want %q", out.String(), want)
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

func TestWriteTreeAndCatFileTree(t *testing.T) {
	inTempDir(t)
	if err := os.MkdirAll("src/lib", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("src/lib/a.txt", []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"add", "hello.txt", "src"}} {
		if err := run(args, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
	}

	var out bytes.Buffer
	if err := run([]string{"write-tree"}, &out); err != nil {
		t.Fatal(err)
	}
	rootID := strings.TrimSpace(out.String())
	if len(rootID) != 64 {
		t.Fatalf("write-tree printed %q", out.String())
	}
	out.Reset()
	if err := run([]string{"write-tree"}, &out); err != nil || strings.TrimSpace(out.String()) != rootID {
		t.Errorf("second write-tree = %q, %v; want the same ID %s", out.String(), err, rootID)
	}

	out.Reset()
	if err := run([]string{"cat-file", rootID}, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("root listing = %q, want 2 lines", out.String())
	}
	if want := "100644 blob " + helloID + " hello.txt"; lines[0] != want {
		t.Errorf("line 1 = %q, want %q", lines[0], want)
	}
	srcFields := strings.Fields(lines[1])
	if len(srcFields) != 4 || srcFields[0] != "040000" || srcFields[1] != "tree" || srcFields[3] != "src" {
		t.Fatalf("line 2 = %q, want a 040000 tree entry named src", lines[1])
	}

	// The subfolder is itself a tree that can be listed, down to the blob.
	out.Reset()
	if err := run([]string{"cat-file", srcFields[2]}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(out.String()); len(got) != 4 || got[1] != "tree" || got[3] != "lib" {
		t.Errorf("src listing = %q", out.String())
	}

	// Blobs still print their bytes.
	out.Reset()
	if err := run([]string{"cat-file", helloID}, &out); err != nil || out.String() != "hello" {
		t.Errorf("cat-file of a blob = %q, %v", out.String(), err)
	}
}

func TestWriteTreeOfAnEmptyIndexIsTheEmptyTree(t *testing.T) {
	inTempDir(t)
	if err := run([]string{"init"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run([]string{"write-tree"}, &out); err != nil {
		t.Fatal(err)
	}
	const empty = "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
	if got := strings.TrimSpace(out.String()); got != empty {
		t.Errorf("printed %q, want %q", got, empty)
	}
	out.Reset()
	if err := run([]string{"cat-file", empty}, &out); err != nil || out.Len() != 0 {
		t.Errorf("cat-file of the empty tree = %q, %v; want no output", out.String(), err)
	}
}

func TestWriteTreeErrors(t *testing.T) {
	inTempDir(t)
	if err := run([]string{"write-tree"}, &bytes.Buffer{}); err == nil {
		t.Error("write-tree outside a repository succeeded")
	}
	if err := run([]string{"init"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"write-tree", "extra"}, &bytes.Buffer{}); err == nil {
		t.Error("write-tree accepted an argument")
	}

	// An index entry whose blob is not in the store: refuse, and store no tree.
	ix := index.New()
	if err := ix.Set(index.Entry{Path: "ghost.txt", Mode: index.ModeFile, ID: strings.Repeat("c", 64)}); err != nil {
		t.Fatal(err)
	}
	if err := ix.Write(repo.DirName); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := run([]string{"write-tree"}, &out)
	if err == nil || !strings.Contains(err.Error(), "not in the store") || !strings.Contains(err.Error(), "ghost.txt") {
		t.Errorf("err = %v, want a missing-object error naming ghost.txt", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(repo.DirName, "objects")); len(entries) != 0 {
		t.Errorf("objects/ has %d entries after a refused write-tree, want none", len(entries))
	}
	if out.Len() != 0 {
		t.Errorf("printed %q despite the error", out.String())
	}
}

func setAuthor(t *testing.T) {
	t.Helper()
	t.Setenv("JOAT_AUTHOR_NAME", "Test User")
	t.Setenv("JOAT_AUTHOR_EMAIL", "test@example.com")
}

func runOK(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := run(args, &out); err != nil {
		t.Fatalf("run(%q): %v", args, err)
	}
	return out.String()
}

func TestCommitFlow(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")

	out := runOK(t, "commit", "-m", "first line\n\nlonger body")
	f := strings.Fields(out)
	if len(f) < 5 || f[0] != "[main" || f[1] != "(root-commit)]" || len(f[2]) != 64 || strings.Join(f[3:], " ") != "first line" {
		t.Fatalf("commit output = %q", out)
	}
	first := f[2]

	shown := runOK(t, "cat-file", first)
	for _, want := range []string{"tree ", "author Test User <test@example.com> ", "\n\nfirst line\n\nlonger body\n"} {
		if !strings.Contains(shown, want) {
			t.Errorf("cat-file of the commit lacks %q:\n%s", want, shown)
		}
	}
	if strings.Contains(shown, "parent ") {
		t.Error("the first commit shows a parent")
	}
	// HEAD names the branch; the branch file holds the ID.
	if data, _ := os.ReadFile(repo.DirName + "/refs/heads/main"); string(data) != first+"\n" {
		t.Errorf("branch file = %q", data)
	}

	if err := os.WriteFile("hello.txt", []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "hello.txt")
	out = runOK(t, "commit", "-m", "second")
	f = strings.Fields(out)
	if f[0] != "[main]" || len(f[1]) != 64 {
		t.Fatalf("second commit output = %q", out)
	}
	if shown := runOK(t, "cat-file", f[1]); !strings.Contains(shown, "parent "+first+"\n") {
		t.Errorf("second commit does not name the first as parent:\n%s", shown)
	}
}

func TestCommitErrors(t *testing.T) {
	inTempDir(t)
	setAuthor(t) // so the repository check, not the author check, is what refuses
	if err := run([]string{"commit", "-m", "x"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("commit outside a repository: err = %v, want ErrNotRepo", err)
	}
	runOK(t, "init")
	runOK(t, "add", "hello.txt")

	// Author variables: each missing one is named.
	t.Setenv("JOAT_AUTHOR_NAME", "")
	t.Setenv("JOAT_AUTHOR_EMAIL", "a@b")
	if err := run([]string{"commit", "-m", "x"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "JOAT_AUTHOR_NAME") {
		t.Errorf("missing name: err = %v", err)
	}
	t.Setenv("JOAT_AUTHOR_NAME", "N")
	t.Setenv("JOAT_AUTHOR_EMAIL", "")
	if err := run([]string{"commit", "-m", "x"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "JOAT_AUTHOR_EMAIL") {
		t.Errorf("missing email: err = %v", err)
	}

	setAuthor(t)
	for _, args := range [][]string{
		{"commit"}, {"commit", "-m"}, {"commit", "x"}, {"commit", "-m", "a", "b"}, {"commit", "-x", "a"},
	} {
		err := run(args, &bytes.Buffer{})
		var ue usageError
		if !errors.As(err, &ue) {
			t.Errorf("run(%q) err = %v, want a usage error", args, err)
		}
	}
	if err := run([]string{"commit", "-m", "  "}, &bytes.Buffer{}); err == nil {
		t.Error("an empty message was accepted")
	}
	if _, err := os.Stat(repo.DirName + "/refs/heads/main"); err == nil {
		t.Error("a refused commit created the branch")
	}

	runOK(t, "commit", "-m", "ok")
	err := run([]string{"commit", "-m", "again"}, &bytes.Buffer{})
	if !errors.Is(err, commit.ErrNothingToCommit) {
		t.Errorf("second commit of the same files: err = %v, want ErrNothingToCommit", err)
	}
}

func TestCommitNothingStaged(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	if err := run([]string{"commit", "-m", "x"}, &bytes.Buffer{}); !errors.Is(err, commit.ErrNothingToCommit) {
		t.Errorf("err = %v, want ErrNothingToCommit", err)
	}
}

func TestCommitWorksWithoutAHeadFileAndRefusesADetachedOne(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	if err := os.Remove(repo.DirName + "/HEAD"); err != nil {
		t.Fatal(err)
	}
	if out := runOK(t, "commit", "-m", "x"); !strings.HasPrefix(out, "[main (root-commit)] ") {
		t.Errorf("output = %q", out)
	}
	if err := os.WriteFile(repo.DirName+"/HEAD", []byte(strings.Repeat("a", 64)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("hello.txt", []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "hello.txt")
	if err := run([]string{"commit", "-m", "y"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "detached") {
		t.Errorf("err = %v, want a detached HEAD refusal", err)
	}
}

// A commit is data: its message may hold escape sequences. cat-file must not pass them to
// the terminal, and neither may the one-line summary that commit prints.
func TestCatFileMakesCommitTextSafe(t *testing.T) {
	inTempDir(t)
	runOK(t, "init")
	root := repo.DirName
	treeID, err := tree.Write(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, err := commit.Write(root, commit.Commit{
		Tree:   treeID,
		Author: commit.Identity{Name: "Eve\u202eevil", Email: "e@x"},
		Time:   1, Zone: "+0000",
		Message: "clean first line\n\x1b[2Jwipe\x07\nsecond line\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	out := runOK(t, "cat-file", id)
	for _, r := range out {
		if r == 0x1b || r == 0x07 || r == '\u202e' {
			t.Fatalf("cat-file printed an unsafe character %U:\n%q", r, out)
		}
	}
	if !strings.Contains(out, "clean first line") || !strings.Contains(out, "second line") {
		t.Errorf("safe lines were lost: %q", out)
	}
}

func TestCommitSummaryLineIsTerminalSafe(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	out := runOK(t, "commit", "-m", "\x1b[2Jwipe\x07 \u202eevil\n\nbody")
	for _, r := range out {
		if r == 0x1b || r == 0x07 || r == '\u202e' {
			t.Fatalf("commit printed an unsafe character %U: %q", r, out)
		}
	}
	if !strings.Contains(out, "wipe") {
		t.Errorf("the summary lost its text: %q", out)
	}
}

// TestMain lets the test binary act as the joat program: the concurrency test below starts
// copies of it as real operating-system processes.
func TestMain(m *testing.M) {
	if os.Getenv("JOAT_TEST_AS_CLI") == "1" {
		// A start barrier: wait until the parent creates this file, so the processes begin
		// together instead of one after another.
		if ready := os.Getenv("JOAT_TEST_READY"); ready != "" {
			os.WriteFile(ready, nil, 0o644) // tell the parent this process is up
		}
		if gate := os.Getenv("JOAT_TEST_GATE"); gate != "" {
			// Wait at least as long as the parent allows for everyone to start; if the gate
			// never opens, fail loudly instead of racing alone and passing by accident.
			opened := false
			for i := 0; i < 6000 && !opened; i++ {
				if _, err := os.Stat(gate); err == nil {
					opened = true
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if !opened {
				fmt.Fprintln(os.Stderr, "joat test child: the start gate never opened")
				os.Exit(3)
			}
		}
		if stop, _ := strconv.Atoi(os.Getenv("JOAT_TEST_STOP_AT")); stop > 0 {
			// Before this change to the disk, tell the parent and wait to be killed.
			checkout.BeforeChange = func() {
				if stop--; stop == 0 {
					fmt.Println("stopped")
					time.Sleep(time.Minute)
					os.Exit(4) // nobody killed it
				}
			}
			repack.BeforeChange = checkout.BeforeChange
		}
		if err := run(os.Args[1:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "joat:", sanitize(err.Error()))
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Real processes, not goroutines: several "joat commit" runs on the same parent at once.
// Most losers stop at the operation lock (ADR 0029); the branch lock below it has its own
// tests in internal/refs and internal/commit.
// Exactly one moves the branch; the others fail with a clear message; history stays a line.
func TestConcurrentCommitProcesses(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	first := strings.Fields(runOK(t, "commit", "-m", "first"))[2]
	if err := os.WriteFile("hello.txt", []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "hello.txt")
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	syncDir := t.TempDir()
	gate := filepath.Join(syncDir, "go")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	const procs = 6
	type result struct {
		stdout, stderr string
		err            error
	}
	results := make([]result, procs)
	done := make(chan struct{}, procs) // buffered: a failing test must not strand the goroutines
	for i := range procs {
		go func() {
			cmd := exec.CommandContext(ctx, os.Args[0], "commit", "-m", fmt.Sprintf("process %d", i))
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "JOAT_TEST_AS_CLI=1", "JOAT_TEST_GATE="+gate,
				"JOAT_TEST_READY="+filepath.Join(syncDir, fmt.Sprintf("ready-%d", i)))
			var so, se bytes.Buffer
			cmd.Stdout, cmd.Stderr = &so, &se
			err := cmd.Run()
			results[i] = result{so.String(), se.String(), err}
			done <- struct{}{}
		}()
	}
	// Release the race only when every process is up and waiting at the barrier.
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		ready, _ := filepath.Glob(filepath.Join(syncDir, "ready-*"))
		if len(ready) == procs {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d processes started", len(ready), procs)
		}
	}
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for range procs {
		<-done
	}

	winner := -1
	for i, r := range results {
		if r.err == nil {
			if winner >= 0 {
				t.Fatalf("two processes both committed: %d and %d", winner, i)
			}
			winner = i
			continue
		}
		osError := runtime.GOOS == "windows" &&
			(strings.Contains(r.stderr, "used by another process") || strings.Contains(r.stderr, "Access is denied"))
		if !osError && !strings.Contains(r.stderr, "changed while committing") &&
			!strings.Contains(r.stderr, "in progress") &&
			!strings.Contains(r.stderr, "nothing to commit") {
			t.Errorf("process %d failed oddly: %v, stderr %q", i, r.err, r.stderr)
		}
	}
	if winner < 0 {
		t.Fatal("no process committed")
	}
	id := strings.Fields(results[winner].stdout)[1]
	if data, _ := os.ReadFile(repo.DirName + "/refs/heads/main"); string(data) != id+"\n" {
		t.Errorf("branch file = %q, want the winner's %s", data, id)
	}
	if shown := runOK(t, "cat-file", id); !strings.Contains(shown, "parent "+first+"\n") {
		t.Errorf("the winner's parent is not the first commit:\n%s", shown)
	}
}

func TestCommitSummaryComesFromTheStoredMessage(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	out := runOK(t, "commit", "-m", "fix bug\r\n\r\nmore text\r\n")
	if !strings.HasSuffix(strings.TrimSpace(out), " fix bug") {
		t.Errorf("summary = %q, want it to end with the plain subject", out)
	}
}

func TestCommitSummarySkipsLeadingBlankLines(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	out := runOK(t, "commit", "-m", "\n\nfix bug\nsecond line")
	if !strings.HasSuffix(strings.TrimRight(out, "\n"), " fix bug") {
		t.Errorf("summary = %q, want the first real line", out)
	}
}

// After a commit, status separates "to be committed" (index versus the last commit)
// from "not staged" (working folder versus the index), and the two agree with joat commit.
func TestStatusAfterACommit(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("JOAT_AUTHOR_NAME", "Test User")
	t.Setenv("JOAT_AUTHOR_EMAIL", "test@example.com")
	do := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := run(args, &out); err != nil {
			t.Fatalf("run(%q): %v", args, err)
		}
		return out.String()
	}
	do("init")
	os.WriteFile("a.txt", []byte("1"), 0o644)
	os.WriteFile("b.txt", []byte("2"), 0o644)
	do("add", ".")
	do("commit", "-m", "first")
	if got, want := do("status"), "On branch main\nNothing to commit.\n"; got != want {
		t.Errorf("clean status = %q, want %q", got, want)
	}

	os.WriteFile("a.txt", []byte("one"), 0o644) // staged below
	os.WriteFile("c.txt", []byte("3"), 0o644)   // staged below
	os.WriteFile("b.txt", []byte("two"), 0o644) // not staged
	os.WriteFile("d.txt", []byte("4"), 0o644)   // untracked
	do("add", "a.txt", "c.txt")
	want := "On branch main\n" +
		"To be committed (2):\n  modified: a.txt\n  new:      c.txt\n" +
		"Not staged (1):\n  modified: b.txt\n" +
		"Untracked (1):\n  d.txt\n"
	if got := do("status"); got != want {
		t.Errorf("status = %q, want %q", got, want)
	}
	// status says there is something to commit, and commit agrees.
	do("commit", "-m", "second")
	if err := run([]string{"commit", "-m", "third"}, &bytes.Buffer{}); !errors.Is(err, commit.ErrNothingToCommit) {
		t.Errorf("commit after a clean status: err = %v, want ErrNothingToCommit", err)
	}
	if got := do("status"); !strings.HasPrefix(got, "On branch main\nNothing to commit.\nNot staged (1):") {
		t.Errorf("status after the second commit = %q", got)
	}
}

func TestStatusRefusesBrokenHistory(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("JOAT_AUTHOR_NAME", "Test User")
	t.Setenv("JOAT_AUTHOR_EMAIL", "test@example.com")
	for _, args := range [][]string{{"init"}, {"add", "."}} {
		os.WriteFile("a.txt", []byte("1"), 0o644)
		if err := run(args, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := run([]string{"commit", "-m", "first"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(".joat", "refs", "heads", "main"), []byte(strings.Repeat("ab", 32)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run([]string{"status"}, &out); err == nil {
		t.Errorf("status on a branch naming a missing commit succeeded: %q", out.String())
	}
}

// A path dropped from the index after a commit is listed as deleted under "To be committed".
func TestStatusShowsADeletionInTheIndex(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("JOAT_AUTHOR_NAME", "Test User")
	t.Setenv("JOAT_AUTHOR_EMAIL", "test@example.com")
	os.WriteFile("a.txt", []byte("1"), 0o644)
	os.WriteFile("b.txt", []byte("2"), 0o644)
	for _, args := range [][]string{{"init"}, {"add", "."}, {"commit", "-m", "first"}} {
		if err := run(args, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := index.Read(".joat")
	if err != nil {
		t.Fatal(err)
	}
	ix.Remove("a.txt")
	if err := ix.Write(".joat"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run([]string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	want := "On branch main\nTo be committed (1):\n  deleted:  a.txt\nUntracked (1):\n  a.txt\n"
	if out.String() != want {
		t.Errorf("status = %q, want %q", out.String(), want)
	}
}

// Branch names and paths are made terminal-safe in the status header and lists.
func TestStatusOutputIsTerminalSafe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an escape character cannot be part of a file name on Windows, so such a branch cannot exist there")
	}
	t.Chdir(t.TempDir())
	if err := run([]string{"init"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(".joat", "HEAD"), []byte("ref: refs/heads/a\x1b[2Jb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile("plain.txt", []byte("1"), 0o644)
	var out bytes.Buffer
	if err := run([]string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(out.String(), 0x1b) {
		t.Errorf("status wrote a raw escape character: %q", out.String())
	}
	if !strings.HasPrefix(out.String(), "On branch ") {
		t.Errorf("status = %q, want the branch header first", out.String())
	}
}

// --- joat log (ADR 0015) ---

// fixedHistory makes three commits ("first", "second\n\nbody line", "third") with fixed clocks
// in three different zones and returns their IDs, oldest first.
func fixedHistory(t *testing.T) []string {
	t.Helper()
	inTempDir(t)
	runOK(t, "init")
	author := commit.Identity{Name: "Test User", Email: "test@example.com"}
	base := time.Date(2023, 11, 14, 22, 13, 20, 0, time.UTC)
	steps := []struct {
		msg  string
		when time.Time
	}{
		{"first", base.In(time.FixedZone("", 5*3600+30*60))},
		{"second\n\nbody line", base.Add(time.Hour).In(time.FixedZone("", -7*3600))},
		{"third", base.Add(2 * time.Hour).In(time.UTC)},
	}
	var ids []string
	for i, s := range steps {
		if err := os.WriteFile("hello.txt", []byte(fmt.Sprint("version ", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		runOK(t, "add", "hello.txt")
		res, err := commit.Do(".joat", commit.Input{Author: author, Message: s.msg, Now: s.when})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.ID)
	}
	return ids
}

func TestLogPrintsEveryCommitNewestFirstInTheStoredZone(t *testing.T) {
	ids := fixedHistory(t)
	want := "commit " + ids[2] + "\nAuthor: Test User <test@example.com>\nDate:   Wed Nov 15 00:13:20 2023 +0000\n\n    third\n" +
		"\ncommit " + ids[1] + "\nAuthor: Test User <test@example.com>\nDate:   Tue Nov 14 16:13:20 2023 -0700\n\n    second\n\n    body line\n" +
		"\ncommit " + ids[0] + "\nAuthor: Test User <test@example.com>\nDate:   Wed Nov 15 03:43:20 2023 +0530\n\n    first\n"
	if got := runOK(t, "log"); got != want {
		t.Errorf("log =\n%q\nwant\n%q", got, want)
	}
}

func TestLogLimitAndOneline(t *testing.T) {
	ids := fixedHistory(t)
	short := func(i int) string { return ids[i][:12] }
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"log", "--oneline"}, short(2) + " third\n" + short(1) + " second\n" + short(0) + " first\n"},
		{[]string{"log", "--oneline", "-n", "2"}, short(2) + " third\n" + short(1) + " second\n"},
		{[]string{"log", "-n", "1", "--oneline"}, short(2) + " third\n"},
		{[]string{"log", "-n", "99", "--oneline"}, short(2) + " third\n" + short(1) + " second\n" + short(0) + " first\n"},
	}
	for _, c := range cases {
		if got := runOK(t, c.args...); got != c.want {
			t.Errorf("%q = %q, want %q", c.args, got, c.want)
		}
	}
	if got := runOK(t, "log", "-n", "1"); strings.Count(got, "commit ") != 1 || !strings.Contains(got, "third") {
		t.Errorf("log -n 1 = %q", got)
	}
}

func TestLogUsageErrorsReadNothing(t *testing.T) {
	inTempDir(t) // not a repository: a usage error must win over "not a repository"
	for _, args := range [][]string{
		{"log", "-n", "0"}, {"log", "-n", "abc"}, {"log", "-n"}, {"log", "-n", "-1"},
		{"log", "-n", "2", "-n", "3"}, {"log", "--oneline", "--oneline"},
		{"log", "--bogus"}, {"log", "extra"}, {"log", "-n", "1.5"}, {"log", "-n", "+2"},
	} {
		err := run(args, &bytes.Buffer{})
		var ue usageError
		if !errors.As(err, &ue) {
			t.Errorf("run(%q) = %v, want a usage error", args, err)
		}
	}
}

func TestLogWithoutCommitsAndOutsideARepository(t *testing.T) {
	inTempDir(t)
	if err := run([]string{"log"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("log outside a repository: %v, want ErrNotRepo", err)
	}
	if _, err := os.Stat(repo.DirName); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("log outside a repository left %s behind (stat err = %v)", repo.DirName, err)
	}
	runOK(t, "init")
	if got, want := runOK(t, "log"), "No commits yet on branch main.\n"; got != want {
		t.Errorf("log = %q, want %q", got, want)
	}
}

func TestLogIsReadOnly(t *testing.T) {
	fixedHistory(t)
	snap := func() map[string]string {
		out := map[string]string{}
		err := filepath.WalkDir(".joat", func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				out[p] = "dir" // no modification time: NTFS updates it lazily; a new folder still adds a key
				return nil
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			out[p] = fi.ModTime().String() + string(data)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := snap()
	runOK(t, "log")
	runOK(t, "log", "--oneline", "-n", "2")
	if !reflect.DeepEqual(before, snap()) {
		t.Error("log changed the repository")
	}
}

func TestLogMakesTextSafeAndKeepsBlankLines(t *testing.T) {
	inTempDir(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	author := commit.Identity{Name: "Eve\x1b[2J", Email: "eve@example.com"}
	if _, err := commit.Do(".joat", commit.Input{Author: author, Message: "subject \x1b]0;pwned\x07\n\n\nbody\x1b[31m", Now: time.Unix(1700000000, 0).UTC()}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"log"}, {"log", "--oneline"}} {
		out := runOK(t, args...)
		if strings.ContainsRune(out, 0x1b) || strings.ContainsRune(out, 0x07) {
			t.Errorf("%q wrote a raw control character: %q", args, out)
		}
	}
	full := runOK(t, "log")
	// Two blank lines inside the message stay blank (and without trailing spaces, checked below),
	// and the unsafe parts are shown in quoted form.
	if !strings.Contains(full, "\n\n\n    ") || !strings.Contains(full, `\x1b`) {
		t.Errorf("log output does not show the message block as expected: %q", full)
	}
	for _, line := range strings.Split(full, "\n") {
		if line != strings.TrimRight(line, " ") {
			t.Errorf("trailing space in %q", line)
		}
	}
}

func TestLogShowsExtraParentsOnAMergeLine(t *testing.T) {
	ids := fixedHistory(t)
	side := handMadeCommit(t, nil, "side")
	merge := handMadeCommit(t, []string{ids[2], side}, "merge")
	if err := os.WriteFile(filepath.Join(".joat", "refs", "heads", "main"), []byte(merge+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := runOK(t, "log")
	if !strings.Contains(out, "commit "+merge+"\nMerge: "+side+"\nAuthor:") {
		t.Errorf("log lacks the Merge line:\n%s", out)
	}
	if strings.Count(out, "\ncommit ")+1 != 5 || !strings.Contains(out, "commit "+side+"\n") { // every parent is followed (ADR 0022)
		t.Errorf("log shows the wrong commits:\n%s", out)
	}
	if !strings.HasPrefix(out, "commit "+merge+"\n") {
		t.Errorf("the merge commit must come first:\n%s", out)
	}
	if strings.Count(out, "Merge:") != 1 {
		t.Errorf("only the merge commit has a Merge line:\n%s", out)
	}
}

// --- joat merge-base (ADR 0022) ---

func setBranch(t *testing.T, name, id string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(".joat", "refs", "heads", name), []byte(id+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMergeBaseCommand(t *testing.T) {
	ids := fixedHistory(t) // main: first, second, third
	setBranch(t, "other", handMadeCommit(t, []string{ids[1]}, "other work"))
	if got, want := runOK(t, "merge-base", "main", "other"), ids[1]+"\n"; got != want {
		t.Errorf("merge-base main other = %q, want %q", got, want)
	}
	if got, want := runOK(t, "merge-base", "other", "main"), ids[1]+"\n"; got != want {
		t.Errorf("merge-base other main = %q, want %q", got, want)
	}
	if got, want := runOK(t, "merge-base", "main", "main"), ids[2]+"\n"; got != want {
		t.Errorf("merge-base main main = %q, want %q", got, want)
	}
}

func TestMergeBaseCommandErrors(t *testing.T) {
	ids := fixedHistory(t)
	setBranch(t, "unrelated", handMadeCommit(t, nil, "a different root"))
	if err := run([]string{"merge-base", "main", "unrelated"}, &bytes.Buffer{}); !errors.Is(err, commit.ErrNoMergeBase) {
		t.Errorf("unrelated histories: %v, want ErrNoMergeBase", err)
	}
	for _, args := range [][]string{{"merge-base"}, {"merge-base", "main"}, {"merge-base", "a", "b", "c"}} {
		var ue usageError
		if err := run(args, &bytes.Buffer{}); !errors.As(err, &ue) {
			t.Errorf("run(%q) = %v, want a usage error", args, err)
		}
	}
	var out bytes.Buffer
	if err := run([]string{"merge-base", "main", "nosuch"}, &out); err == nil || out.Len() != 0 {
		t.Errorf("unknown branch: err = %v, output %q; want an error and no output", err, out.String())
	}
	// A criss-cross history is refused and the candidates are listed.
	x := handMadeCommit(t, []string{ids[0]}, "x")
	y := handMadeCommit(t, []string{ids[0]}, "y")
	setBranch(t, "m1", handMadeCommit(t, []string{x, y}, "m1"))
	setBranch(t, "m2", handMadeCommit(t, []string{y, x}, "m2"))
	err := run([]string{"merge-base", "m1", "m2"}, &bytes.Buffer{})
	if !errors.Is(err, commit.ErrAmbiguousMergeBase) || !strings.Contains(err.Error(), x) || !strings.Contains(err.Error(), y) {
		t.Errorf("criss-cross: %v, want ErrAmbiguousMergeBase listing both candidates", err)
	}
}

func TestMergeBaseOutsideARepository(t *testing.T) {
	inTempDir(t)
	// Argument count is checked before the repository is touched.
	var ue usageError
	if err := run([]string{"merge-base", "a"}, &bytes.Buffer{}); !errors.As(err, &ue) {
		t.Errorf("wrong argument count outside a repository: %v, want a usage error", err)
	}
	if err := run([]string{"merge-base", "a", "b"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("merge-base outside a repository: %v, want ErrNotRepo", err)
	}
}

func handMadeCommit(t *testing.T, parents []string, msg string) string {
	t.Helper()
	treeID, err := store.WriteObject(".joat", store.KindTree, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := commit.Encode(commit.Commit{Tree: treeID, Parents: parents,
		Author: commit.Identity{Name: "Test User", Email: "test@example.com"}, Time: 1700000000, Zone: "+0000", Message: msg + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.WriteObject(".joat", store.KindCommit, body)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestLogDamagedHistoryPrintsNothingThenFails(t *testing.T) {
	ids := fixedHistory(t)
	if err := os.Remove(filepath.Join(".joat", "objects", ids[0][:2], ids[0][2:])); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := run([]string{"log"}, &out)
	if !errors.Is(err, store.ErrNotFound) || !strings.Contains(err.Error(), ids[1]) || !strings.Contains(err.Error(), ids[0]) {
		t.Errorf("err = %v, want not-found naming the second commit and the missing first one", err)
	}
	// The order needs the whole history, so nothing is printed (ADR 0022, a change from ADR 0015).
	if out.Len() != 0 {
		t.Errorf("log printed %q before failing; want nothing", out.String())
	}

	// A branch naming a missing object fails before anything is printed.
	if err := os.WriteFile(filepath.Join(".joat", "refs", "heads", "main"), []byte(strings.Repeat("ab", 32)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run([]string{"log"}, &out); err == nil || out.Len() != 0 {
		t.Errorf("log on a branch naming a missing object: err = %v, output %q; want an error and no output", err, out.String())
	}
}

// Closing the reading end of the output (like "joat log | head") ends the command quietly.
func TestLogStopsQuietlyWhenTheReaderGoesAway(t *testing.T) {
	fixedHistory(t)
	// A real operating-system pipe (not fd 1 or 2, so no SIGPIPE): the write fails with EPIPE on
	// Linux and macOS and with ERROR_NO_DATA on Windows, which is what isBrokenPipe must accept.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	defer w.Close()
	if err := run([]string{"log"}, w); err != nil {
		t.Errorf("log into a closed OS pipe returned %v, want nil", err)
	}
	// The in-memory pipe reports io.ErrClosedPipe, also accepted.
	pr, pw := io.Pipe()
	pr.Close()
	if err := run([]string{"log"}, pw); err != nil {
		t.Errorf("log into a closed io.Pipe returned %v, want nil", err)
	}
}

// Any other write failure (a full disk, say) is still reported.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestLogReportsOtherWriteErrors(t *testing.T) {
	fixedHistory(t)
	if err := run([]string{"log"}, failingWriter{}); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("log into a failing writer: err = %v, want disk full", err)
	}
}

// Failures to write are reported on every path, including the "no commits" line.
func TestLogReportsWriteErrorsOnAnEmptyBranch(t *testing.T) {
	inTempDir(t)
	runOK(t, "init")
	if err := run([]string{"log"}, failingWriter{}); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("log on an empty branch into a failing writer: err = %v, want disk full", err)
	}
}

// A tab in a message (pasted code) is shown as spaces, not as a quoted string.
func TestLogShowsTabsAsSpaces(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "subject\n\n\tindented")
	out := runOK(t, "log")
	if !strings.Contains(out, "\n        indented\n") || strings.Contains(out, `\t`) {
		t.Errorf("log = %q, want the tab shown as four spaces after the indent", out)
	}
	runOK(t, "add", "hello.txt")
	os.WriteFile("hello.txt", []byte("v2"), 0o644)
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "fix\tthing")
	if one := runOK(t, "log", "--oneline", "-n", "1"); !strings.HasSuffix(one, " fix    thing\n") {
		t.Errorf("log --oneline = %q, want the tab shown as four spaces", one)
	}
}

func TestBranchCommand(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	if err := run([]string{"branch"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("branch outside a repository: err = %v, want ErrNotRepo", err)
	}
	runOK(t, "init")
	if out := runOK(t, "branch"); out != "" {
		t.Errorf("no commits: branch listed %q", out)
	}
	if err := run([]string{"branch", "dev"}, &bytes.Buffer{}); !errors.Is(err, refs.ErrNoCommits) {
		t.Errorf("create before the first commit: err = %v", err)
	}
	runOK(t, "add", "hello.txt")
	f := strings.Fields(runOK(t, "commit", "-m", "first"))
	id := f[2]

	out := runOK(t, "branch", "dev")
	if out != "created branch dev at "+id[:12]+"\n" {
		t.Errorf("create output = %q", out)
	}
	if got := runOK(t, "branch"); got != "  dev\n* main\n" {
		t.Errorf("list = %q", got)
	}
	if data, _ := os.ReadFile(repo.DirName + "/HEAD"); string(data) != "ref: refs/heads/main\n" {
		t.Errorf("HEAD changed: %q", data)
	}
	if err := run([]string{"branch", "dev"}, &bytes.Buffer{}); !errors.Is(err, refs.ErrExists) {
		t.Errorf("duplicate: err = %v", err)
	}
	var ue usageError
	if err := run([]string{"branch", "a", "b"}, &bytes.Buffer{}); !errors.As(err, &ue) {
		t.Errorf("two arguments: err = %v, want a usage error", err)
	}
	for _, bad := range []string{"-x", "x/y", ""} {
		if err := run([]string{"branch", bad}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "invalid branch name") {
			t.Errorf("branch %q: err = %v, want invalid branch name", bad, err)
		}
	}
	// A name with an escape character is legal on some systems; it must print quoted.
	// Where the file system refuses it (Windows) there is nothing to print.
	var escOut bytes.Buffer
	if err := run([]string{"branch", "new\x1b[2Jname"}, &escOut); err == nil {
		if strings.Contains(escOut.String(), "\x1b") || strings.Contains(runOK(t, "branch"), "\x1b") {
			t.Errorf("a raw escape was printed: %q", escOut.String())
		}
	}
}

func TestCheckoutCommand(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	if err := run([]string{"checkout", "main"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("outside a repository: err = %v", err)
	}
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	runOK(t, "branch", "dev")
	if got := runOK(t, "checkout", "main"); got != "Already on 'main'\n" {
		t.Errorf("same branch: %q", got)
	}
	if got := runOK(t, "checkout", "dev"); got != "Switched to branch 'dev'\n" {
		t.Errorf("switch: %q", got)
	}
	if got := runOK(t, "branch"); got != "* dev\n  main\n" {
		t.Errorf("branch list = %q", got)
	}
	// Commit on dev, so log can tell the branches apart.
	if err := os.WriteFile("hello.txt", []byte("on dev"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "second on dev")
	if got := runOK(t, "log", "--oneline"); !strings.Contains(got, "second on dev") {
		t.Errorf("log on dev = %q", got)
	}
	runOK(t, "checkout", "main")
	if got := runOK(t, "log", "--oneline"); strings.Contains(got, "second on dev") || !strings.Contains(got, "first") {
		t.Errorf("log on main = %q", got)
	}
	if b, _ := os.ReadFile("hello.txt"); string(b) != "hello" {
		t.Errorf("hello.txt on main = %q", b)
	}
	runOK(t, "checkout", "dev")
	if err := os.WriteFile("hello.txt", []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"checkout", "main"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "hello.txt") {
		t.Errorf("dirty checkout: err = %v, want the file named", err)
	}
	for _, args := range [][]string{{"checkout"}, {"checkout", "a", "b"}, {"checkout", "nope"}} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("run(%q) succeeded", args)
		}
	}
}

func TestDiffCommand(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	if err := run([]string{"diff"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("outside a repository: err = %v", err)
	}
	runOK(t, "init")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runOK(t, "add", "hello.txt")
	// No commits yet: --staged shows the file as new.
	want := "diff --joat a/hello.txt b/hello.txt\n--- /dev/null\n+++ b/hello.txt\n@@ -0,0 +1,1 @@\n+hello\n\\ No newline at end of file\n"
	if got := runOK(t, "diff", "--staged"); got != want {
		t.Errorf("staged, no commits:\n%s\nwant:\n%s", got, want)
	}
	if got := runOK(t, "diff"); got != "" {
		t.Errorf("clean working folder printed %q", got)
	}
	runOK(t, "commit", "-m", "first")
	if got := runOK(t, "diff", "--staged"); got != "" {
		t.Errorf("after commit, --staged printed %q", got)
	}

	// Unstaged edit and an untracked file (not shown).
	write("hello.txt", "hello\nworld\n")
	write("untracked.txt", "x\n")
	got := runOK(t, "diff")
	want = "diff --joat a/hello.txt b/hello.txt\n--- a/hello.txt\n+++ b/hello.txt\n@@ -1,1 +1,2 @@\n-hello\n\\ No newline at end of file\n+hello\n+world\n"
	if got != want {
		t.Errorf("unstaged edit:\n%s\nwant:\n%s", got, want)
	}
	if got := runOK(t, "diff", "--staged"); got != "" {
		t.Errorf("--staged shows unstaged work: %q", got)
	}

	// Stage it: the diff moves from plain to --staged.
	runOK(t, "add", "hello.txt")
	if got := runOK(t, "diff"); got != "" {
		t.Errorf("after add, diff printed %q", got)
	}
	if got := runOK(t, "diff", "--staged"); got != want {
		t.Errorf("--staged:\n%s\nwant:\n%s", got, want)
	}

	// Unstaged deletion.
	os.Remove("hello.txt")
	got = runOK(t, "diff")
	if !strings.Contains(got, "+++ /dev/null\n@@ -1,2 +0,0 @@\n-hello\n-world\n") {
		t.Errorf("deletion:\n%s", got)
	}
}

func TestDiffStagedRemovedFile(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	ix, err := index.Read(repo.DirName)
	if err != nil {
		t.Fatal(err)
	}
	ix.Remove("hello.txt")
	if err := ix.Write(repo.DirName); err != nil {
		t.Fatal(err)
	}
	got := runOK(t, "diff", "--staged")
	if !strings.Contains(got, "--- a/hello.txt\n+++ /dev/null\n@@ -1,1 +0,0 @@\n-hello\n") {
		t.Errorf("staged removal:\n%s", got)
	}
}

func TestDiffIsTerminalSafeAndHandlesBinaryAndBadArguments(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	if err := os.WriteFile("hello.txt", []byte("evil \x1b[2J line\nsecond\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := runOK(t, "diff")
	if strings.ContainsAny(got, "\x1b\r") {
		t.Errorf("raw control character in output: %q", got)
	}
	if !strings.Contains(got, `\x1b`) {
		t.Errorf("escape not shown quoted: %q", got)
	}

	if err := os.WriteFile("hello.txt", []byte("bin\x00ary"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := runOK(t, "diff"); !strings.Contains(got, "Binary files a/hello.txt and b/hello.txt differ\n") {
		t.Errorf("binary:\n%s", got)
	}

	big := bytes.Repeat([]byte("line\n"), 300_000) // over 1 MiB
	if err := os.WriteFile("hello.txt", big, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := runOK(t, "diff"); !strings.Contains(got, "cannot show changes: too large to diff") {
		t.Errorf("large file:\n%s", got)
	}

	for _, args := range [][]string{{"diff", "x"}, {"diff", "--staged", "x"}, {"diff", "--cached"}} {
		var ue usageError
		if err := run(args, &bytes.Buffer{}); !errors.As(err, &ue) {
			t.Errorf("run(%q): err = %v, want usage error", args, err)
		}
	}
}

// The stored side of a diff is refused after its header. Its body is cut short here, so
// reading all of it would report damage instead of the size.
func TestDiffDoesNotReadALargeStoredFile(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	big := bytes.Repeat([]byte("line\n"), 300_000) // over 1 MiB
	if err := os.WriteFile("hello.txt", big, 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	id := store.HashBlob(big)
	path := filepath.Join(repo.DirName, "objects", id[:2], id[2:])
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	fmt.Fprintf(zw, "blob %d\x00short", len(big))
	// Objects are read-only files, so the old one is removed first.
	if err := errors.Join(zw.Close(), os.Remove(path), os.WriteFile(path, buf.Bytes(), 0o644)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("hello.txt", []byte("small"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := runOK(t, "diff"); !strings.Contains(got, "cannot show changes: too large to diff") {
		t.Errorf("large stored file:\n%s", got)
	}
}

func TestDiffEmptyFilesAndTabsAndCRLF(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	if err := os.WriteFile("empty.txt", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "empty.txt")
	if got := runOK(t, "diff", "--staged"); got != "diff --joat a/empty.txt b/empty.txt\n--- /dev/null\n+++ b/empty.txt\n" {
		t.Errorf("added empty file:\n%q", got)
	}
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	os.Remove("empty.txt")
	if got := runOK(t, "diff"); got != "diff --joat a/empty.txt b/empty.txt\n--- a/empty.txt\n+++ /dev/null\n" {
		t.Errorf("deleted empty file:\n%q", got)
	}

	// Tabs stay tabs; a CR is shown as \r without quoting the whole line.
	if err := os.WriteFile("hello.txt", []byte("a\tb\r\nsecond\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := runOK(t, "diff")
	if !strings.Contains(got, "\n+a\tb\\r\n+second\n") {
		t.Errorf("tab/CRLF output:\n%q", got)
	}
}

func TestDiffDoesNotReadThroughLinksOrBreakOnFolders(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	if err := os.MkdirAll("sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("sub/f.txt", []byte("tracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "sub")
	runOK(t, "commit", "-m", "first")

	// A folder replaces the file: shown as a deletion, not an error.
	os.Remove("sub/f.txt")
	if err := os.Mkdir("sub/f.txt", 0o755); err != nil {
		t.Fatal(err)
	}
	if got := runOK(t, "diff"); !strings.Contains(got, "+++ /dev/null\n@@ -1,1 +0,0 @@\n-tracked\n") {
		t.Errorf("folder in place of a file:\n%s", got)
	}
	os.Remove("sub/f.txt")

	// A link replaces the parent folder; its target holds a file with the same name.
	outside := t.TempDir()
	if err := os.WriteFile(outside+"/f.txt", []byte("SECRET\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll("sub"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, "sub"); err != nil {
		t.Skip("cannot make a symlink here")
	}
	got := runOK(t, "diff")
	if strings.Contains(got, "SECRET") || !strings.Contains(got, "cannot show changes: a link or special file in the path") {
		t.Errorf("diff read a file through a link, or lost the path:\n%s", got)
	}
}

func TestDiffEscapeKeepsTheMarkerAndTabs(t *testing.T) {
	for in, want := range map[string]string{
		"+plain":            "+plain",
		"-a\tb":             "-a\tb",
		"+x\x1b[2Jy":        `+x\x1b[2Jy`,
		" end\r":            ` end\r`,
		"+rtl\u202eabc":     `+rtl\u202eabc`,
		"+bad\xffbyte":      `+bad\xffbyte`,
		"+caf\u00e9 \u4e16": "+caf\u00e9 \u4e16",
	} {
		if got := diffEscape(in); got != want {
			t.Errorf("diffEscape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDiffHostileFileName(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	name := "evil\x1b[2Jname.txt"
	if err := os.WriteFile(name, []byte("one\n"), 0o644); err != nil {
		t.Skip("this file system refuses that name")
	}
	if err := run([]string{"add", name}, &bytes.Buffer{}); err != nil {
		t.Skip("add refuses that name here")
	}
	got := runOK(t, "diff", "--staged")
	if strings.Contains(got, "\x1b") || !strings.Contains(got, `evil\x1b[2Jname.txt`) {
		t.Errorf("file name not escaped:\n%q", got)
	}
}

func TestFsckCommand(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	if err := run([]string{"fsck"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("outside a repository: err = %v", err)
	}
	runOK(t, "init")
	if got := runOK(t, "fsck"); got != "checked 0 objects (0 blobs, 0 trees, 0 commits)\nno problems found\n" {
		t.Errorf("empty repository: %q", got)
	}
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	if got := runOK(t, "fsck"); got != "checked 3 objects (1 blobs, 1 trees, 1 commits)\nno problems found\n" {
		t.Errorf("healthy: %q", got)
	}

	// Damage: remove the blob. The report is printed and the command fails.
	if err := os.Remove(repo.DirName + "/objects/" + helloID[:2] + "/" + helloID[2:]); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := run([]string{"fsck"}, &out)
	if !errors.Is(err, fsck.ErrInconsistent) {
		t.Errorf("err = %v, want ErrInconsistent", err)
	}
	if !strings.Contains(out.String(), "problem: ") || strings.Contains(out.String(), "no problems found") {
		t.Errorf("output:\n%s", out.String())
	}
	if err := run([]string{"fsck", "x"}, &bytes.Buffer{}); err == nil {
		t.Error("extra argument accepted")
	}
}

// A repository copied to Windows can have a last commit with a name that cannot exist there.
// Such a file is simply missing, and can be removed and committed, on every system.
func TestACommittedNameThatCannotExistCanBeRemoved(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	ix, err := index.Read(repo.DirName)
	if err != nil {
		t.Fatal(err)
	}
	const name = "what?.txt" // at the top, so that the name itself is looked up
	if err := errors.Join(ix.Set(index.Entry{Path: name, Mode: index.ModeFile, ID: helloID}), ix.Write(repo.DirName)); err != nil {
		t.Fatal(err)
	}
	runOK(t, "commit", "-m", "from Linux")
	if got := runOK(t, "status"); !strings.Contains(got, name) {
		t.Errorf("status does not name the missing file:\n%s", got)
	}
	if got := runOK(t, "diff"); !strings.Contains(got, "+++ /dev/null\n") {
		t.Errorf("diff does not show the file as deleted:\n%s", got)
	}
	runOK(t, "rm", name)
	runOK(t, "commit", "-m", "removed")
	if got := runOK(t, "ls-files"); strings.Contains(got, "what") {
		t.Errorf("still staged:\n%s", got)
	}
	runOK(t, "checkout", "-b", "next") // needs a readable, consistent state
	var out bytes.Buffer
	if err := run([]string{"branch", "what?"}, &out); err == nil || !strings.Contains(err.Error(), "Windows does not allow") {
		t.Errorf("branch what?: %v, want a refusal", err)
	}
}

// Problems that are only counted still make the command fail, and are in the total.
func TestFsckCountsProblemsItDoesNotShow(t *testing.T) {
	inTempDir(t)
	runOK(t, "init")
	var body strings.Builder
	for i := range 1002 { // the first 1000 are shown
		fmt.Fprintf(&body, "%s %s f%04d\n", tree.ModeFile, strings.Repeat("0", 64), i)
	}
	if _, err := store.WriteObject(repo.DirName, store.KindTree, []byte(body.String())); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := run([]string{"fsck"}, &out)
	if !errors.Is(err, fsck.ErrInconsistent) || !strings.Contains(err.Error(), "1002 found") {
		t.Errorf("err = %v, want 1002 found", err)
	}
	if n := strings.Count(out.String(), "problem: "); n != 1001 || !strings.Contains(out.String(), "problem: 2 more about folder entries or packed objects, not shown\n") {
		t.Errorf("%d problem lines, want 1000 and the rest as a number", n)
	}
}

func TestVizCommand(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	if err := run([]string{"viz"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("outside a repository: err = %v", err)
	}
	runOK(t, "init")
	if got := runOK(t, "viz"); !strings.HasPrefix(got, "flowchart TB\n") || !strings.Contains(got, "no commits yet") {
		t.Errorf("empty repository: %q", got)
	}
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	got := runOK(t, "viz")
	if !strings.Contains(got, "<br/>first\"]") || !strings.Contains(got, "HEAD --> br0") {
		t.Errorf("one commit:\n%s", got)
	}
	if obj := runOK(t, "viz", "--objects", "-n", "5"); !strings.Contains(obj, "blob ") || !strings.Contains(obj, "IDX") {
		t.Errorf("--objects:\n%s", obj)
	}
	for _, args := range [][]string{{"viz", "x"}, {"viz", "-n"}, {"viz", "-n", "0"}, {"viz", "-n", "+2"}, {"viz", "-n", "1", "-n", "2"}, {"viz", "--objects", "--objects"}} {
		var out bytes.Buffer
		if err := run(args, &out); err == nil || out.Len() != 0 {
			t.Errorf("%v: err = %v, output %q; want a usage error and no output", args, err, out.String())
		}
	}
	var big bytes.Buffer
	if err := run([]string{"viz", "-n", "201"}, &big); err == nil || big.Len() != 0 || !strings.Contains(err.Error(), "at most") {
		t.Errorf("-n above the maximum: err = %v, output %q", err, big.String())
	}
}

// --- joat merge (ADR 0023) ---

func TestMergeCommandFastForwardAndUpToDate(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	if err := run([]string{"merge", "main"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("outside a repository: err = %v", err)
	}
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	runOK(t, "branch", "dev")
	runOK(t, "checkout", "dev")
	if err := os.WriteFile("hello.txt", []byte("on dev"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "second on dev")
	devTip, _, _ := refs.Branch(".joat", "dev")
	runOK(t, "checkout", "main")

	if got := runOK(t, "merge", "main"); got != "Already up to date.\n" {
		t.Errorf("merge into itself: %q", got)
	}
	want := "Fast-forward: branch 'main' moved to " + devTip[:12] + " (merged 'dev'; 1 written, 0 removed)\n"
	if got := runOK(t, "merge", "dev"); got != want {
		t.Errorf("fast-forward: %q, want %q", got, want)
	}
	if b, _ := os.ReadFile("hello.txt"); string(b) != "on dev" {
		t.Errorf("hello.txt after the merge = %q", b)
	}
	if got := runOK(t, "status"); strings.Contains(got, "hello.txt") {
		t.Errorf("status after the merge mentions hello.txt: %q", got)
	}
	if got := runOK(t, "merge", "dev"); got != "Already up to date.\n" {
		t.Errorf("second merge: %q", got)
	}
	if got := runOK(t, "log", "--oneline"); !strings.Contains(got, "second on dev") || !strings.Contains(got, "first") {
		t.Errorf("log after the merge = %q", got)
	}
	if got := runOK(t, "fsck"); strings.Contains(got, "problem:") { // fsck also exits non-zero on a problem
		t.Errorf("fsck after the merge reports a problem: %q", got)
	}
}

func TestMergeCommandRefusals(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	runOK(t, "branch", "dev")
	runOK(t, "checkout", "dev")
	if err := os.WriteFile("dev.txt", []byte("d"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "dev.txt")
	runOK(t, "commit", "-m", "dev work")
	runOK(t, "checkout", "main")
	if err := os.WriteFile("main.txt", []byte("m"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "main.txt")
	runOK(t, "commit", "-m", "main work")
	// Both sides changed hello.txt differently: a conflict, nothing printed, the branch stays.
	if err := os.WriteFile("hello.txt", []byte("main version"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "main edits hello")
	runOK(t, "checkout", "dev")
	if err := os.WriteFile("hello.txt", []byte("dev version"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "dev edits hello")
	runOK(t, "checkout", "main")
	mainTip, _, _ := refs.Branch(".joat", "main")
	var out bytes.Buffer
	if err := run([]string{"merge", "dev"}, &out); !errors.Is(err, merge.ErrConflicts) || out.Len() != 0 || !strings.Contains(err.Error(), "hello.txt") {
		t.Errorf("conflict: err = %v, output %q; want ErrConflicts naming hello.txt and no output", err, out.String())
	}
	if got, _, _ := refs.Branch(".joat", "main"); got != mainTip {
		t.Error("a conflicting merge moved main")
	}
	for _, args := range [][]string{{"merge", "nope"}, {"merge", "-x"}} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("run(%q) succeeded", args)
		}
	}
	for _, args := range [][]string{{"merge"}, {"merge", "a", "b"}} {
		var ue usageError
		if err := run(args, &bytes.Buffer{}); !errors.As(err, &ue) {
			t.Errorf("run(%q) = %v, want a usage error", args, err)
		}
	}
}

func TestMergeCommandMakesAMergeCommit(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	runOK(t, "branch", "dev")
	runOK(t, "checkout", "dev")
	if err := os.WriteFile("dev.txt", []byte("d"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "dev.txt")
	runOK(t, "commit", "-m", "dev work")
	runOK(t, "checkout", "main")
	if err := os.WriteFile("main.txt", []byte("m"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "main.txt")
	runOK(t, "commit", "-m", "main work")

	// Without an author a merge commit cannot be made, and nothing changes.
	t.Setenv("JOAT_AUTHOR_NAME", "")
	t.Setenv("JOAT_AUTHOR_EMAIL", "")
	before, _, _ := refs.Branch(".joat", "main")
	if err := run([]string{"merge", "dev"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "author") {
		t.Errorf("no author: err = %v, want a message about the author", err)
	}
	if after, _, _ := refs.Branch(".joat", "main"); after != before {
		t.Error("a refused merge moved main")
	}
	setAuthor(t)

	got := runOK(t, "merge", "-m", "combine dev", "dev")
	newTip, _, _ := refs.Branch(".joat", "main")
	want := "Merge made: branch 'main' now at " + newTip[:12] + " (merged 'dev'; 1 written, 0 removed)\n"
	if got != want {
		t.Errorf("merge output = %q, want %q", got, want)
	}
	if _, err := os.Stat("dev.txt"); err != nil {
		t.Error("dev.txt missing after the merge")
	}
	log := runOK(t, "log", "--oneline")
	for _, s := range []string{"combine dev", "dev work", "main work", "first"} {
		if !strings.Contains(log, s) {
			t.Errorf("log lacks %q:\n%s", s, log)
		}
	}
	if full := runOK(t, "log", "-n", "1"); !strings.Contains(full, "Merge: ") {
		t.Errorf("the merge commit has no Merge line:\n%s", full)
	}
	if got := runOK(t, "status"); strings.Contains(got, "dev.txt") {
		t.Errorf("status after the merge: %q", got)
	}
	for _, args := range [][]string{{"merge", "-m", "x"}, {"merge", "-m", "", "dev"}, {"merge", "-m"}, {"merge", "a", "b", "c"}} {
		var ue usageError
		if err := run(args, &bytes.Buffer{}); !errors.As(err, &ue) {
			t.Errorf("run(%q) = %v, want a usage error", args, err)
		}
	}
}

func TestMergeCommandConflictStatusCommitAndAbort(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile("hello.txt", []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		runOK(t, "add", "hello.txt")
	}
	runOK(t, "init")
	write("base\n")
	runOK(t, "commit", "-m", "first")
	runOK(t, "branch", "dev")
	write("main\n")
	runOK(t, "commit", "-m", "main")
	runOK(t, "checkout", "dev")
	write("dev\n")
	runOK(t, "commit", "-m", "dev")
	runOK(t, "checkout", "main")

	conflict := func() {
		t.Helper()
		if err := run([]string{"merge", "dev"}, &bytes.Buffer{}); !errors.Is(err, merge.ErrConflicts) {
			t.Fatalf("merge: %v", err)
		}
	}
	conflict()
	if got := runOK(t, "status"); !strings.Contains(got, "Merging 'dev'") || !strings.Contains(got, "Unresolved (1):\n  hello.txt\n") {
		t.Errorf("status during the merge: %q", got)
	}
	if got := runOK(t, "merge", "--abort"); got != "Merge of 'dev' aborted (1 restored, 0 removed)\n" {
		t.Errorf("abort: %q", got)
	}
	conflict()
	if err := os.WriteFile("hello.txt", []byte("my edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := runOK(t, "merge", "--abort")
	line, _, _ := strings.Cut(got, "\n")
	id, ok := strings.CutPrefix(line, "kept a copy of your version of hello.txt; to see it: joat cat-file ")
	if !ok || runOK(t, "cat-file", id) != "my edit\n" {
		t.Errorf("abort after an edit: %q", got)
	}
	if got := runOK(t, "status"); strings.Contains(got, "Merging") || strings.Contains(got, "hello.txt") {
		t.Errorf("status after the abort: %q", got)
	}
	if err := run([]string{"merge", "--abort"}, &bytes.Buffer{}); !errors.Is(err, merge.ErrNoMerge) {
		t.Errorf("abort with no merge: %v", err)
	}

	conflict()
	var ue usageError
	if err := run([]string{"commit", "-m", "x"}, &bytes.Buffer{}); !errors.Is(err, commit.ErrUnresolved) {
		t.Errorf("commit while unresolved: %v", err)
	}
	write("both\n")
	if got := runOK(t, "status"); !strings.Contains(got, "Merging 'dev'") || strings.Contains(got, "Unresolved") {
		t.Errorf("status once resolved: %q", got)
	}
	if err := run([]string{"commit", "-m", ""}, &bytes.Buffer{}); err == nil || errors.As(err, &ue) {
		t.Errorf("commit -m with an empty message: %v", err)
	}
	if got := runOK(t, "commit"); !strings.Contains(got, "Merge branch 'dev'") {
		t.Errorf("commit: %q", got)
	}
	if err := run([]string{"commit"}, &bytes.Buffer{}); !errors.As(err, &ue) {
		t.Errorf("commit without -m and no merge: %v", err)
	}
}

func TestRmCommand(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	var ue usageError
	for _, args := range [][]string{{"rm"}, {"rm", "-r"}, {"rm", "-f", "hello.txt"}, {"rm", "hello.txt", "--cached"}} {
		if err := run(args, &bytes.Buffer{}); !errors.As(err, &ue) {
			t.Errorf("%q: %v, want a usage error", args, err)
		}
	}
	if got := runOK(t, "rm", "--cached", "hello.txt"); got != "removed 1 from the index, deleted 0 from the working folder\n" {
		t.Errorf("rm --cached: %q", got)
	}
	runOK(t, "add", "hello.txt")
	if got := runOK(t, "rm", "hello.txt"); got != "removed 1 from the index, deleted 1 from the working folder\n" {
		t.Errorf("rm: %q", got)
	}
	if got := runOK(t, "status"); got != "On branch main\nTo be committed (1):\n  deleted:  hello.txt\n" {
		t.Errorf("status: %q", got)
	}
	runOK(t, "commit", "-m", "second")
	if err := os.Mkdir("d", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("d/x", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "d")
	runOK(t, "commit", "-m", "third")
	if err := run([]string{"rm", "d"}, &bytes.Buffer{}); !errors.Is(err, remove.ErrIsFolder) {
		t.Errorf("rm of a folder without -r: %v", err)
	}
	runOK(t, "rm", "-r", "d")
	if got := runOK(t, "ls-files"); got != "" {
		t.Errorf("ls-files after the commit: %q", got)
	}
	runOK(t, "fsck")
}

func TestCheckoutNewBranchAndDeleteBranch(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	id := strings.Fields(runOK(t, "commit", "-m", "first"))[2]
	if got := runOK(t, "checkout", "-b", "dev"); got != "Switched to a new branch 'dev'\n" {
		t.Errorf("checkout -b: %q", got)
	}
	if err := run([]string{"branch", "-d", "dev"}, &bytes.Buffer{}); !errors.Is(err, commit.ErrCurrentBranch) {
		t.Errorf("delete the current branch: %v", err)
	}
	runOK(t, "checkout", "main")
	if got := runOK(t, "branch", "-d", "dev"); got != "deleted branch dev (was "+id[:12]+")\n" {
		t.Errorf("branch -d: %q", got)
	}
	if got := runOK(t, "branch"); got != "* main\n" {
		t.Errorf("branch: %q", got)
	}
	var ue usageError
	for _, args := range [][]string{{"checkout", "-b"}, {"branch", "-d"}, {"checkout", "-b", "x", "y"}, {"branch", "-d", "x", "y"}, {"branch", "x", "-d"}} {
		if err := run(args, &bytes.Buffer{}); !errors.As(err, &ue) {
			t.Errorf("%q: %v, want a usage error", args, err)
		}
	}
}

func TestWritingCommandsNeedTheOperationLock(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	runOK(t, "branch", "dev")
	release, err := oplock.Acquire(repo.DirName)
	if err != nil {
		t.Fatal(err)
	}
	writing := [][]string{
		{"add", "hello.txt"}, {"rm", "hello.txt"}, {"commit", "-m", "x"}, {"checkout", "dev"}, {"checkout", "-b", "new"},
		{"merge", "dev"}, {"merge", "--abort"}, {"branch", "new"}, {"branch", "-d", "dev"},
	}
	snapshot := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		err := filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || p == filepath.Join(repo.DirName, "lock") { // Windows refuses to open a held lock
				return err
			}
			data, err := os.ReadFile(p)
			out[p] = string(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := snapshot()
	for _, args := range writing {
		if err := run(args, &bytes.Buffer{}); !errors.Is(err, oplock.ErrBusy) {
			t.Errorf("%q while locked: %v, want ErrBusy", args, err)
		}
		if !reflect.DeepEqual(before, snapshot()) {
			t.Fatalf("%q changed something although the repository was locked", args)
		}
	}
	for _, args := range [][]string{
		{"status"}, {"log"}, {"diff"}, {"diff", "--staged"}, {"branch"}, {"ls-files"}, {"fsck"}, {"viz"},
		{"merge-base", "main", "dev"}, {"write-tree"}, {"hash-object", "-w", "hello.txt"},
	} {
		runOK(t, args...)
		after := snapshot()
		for p := range after { // adding an object is allowed without the lock
			if _, old := before[p]; !old && strings.HasPrefix(p, filepath.Join(repo.DirName, "objects")) {
				delete(after, p)
			}
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("%q changed more than objects without the lock", args)
		}
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	// Each command releases the lock, also when it fails.
	if err := run([]string{"merge", "--abort"}, &bytes.Buffer{}); !errors.Is(err, merge.ErrNoMerge) {
		t.Errorf("abort: %v", err)
	}
	runOK(t, "checkout", "dev")
	runOK(t, "checkout", "main")
}

// Without the lock, two adds read the same index and the later write drops the other's file.
func TestConcurrentAddsLoseNothing(t *testing.T) {
	inTempDir(t)
	runOK(t, "init")
	const n = 8
	var wg sync.WaitGroup
	for i := range n {
		name := fmt.Sprintf("f%d.txt", i)
		if err := os.WriteFile(name, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
				err := run([]string{"add", name}, &bytes.Buffer{})
				if err == nil {
					return
				}
				if !errors.Is(err, oplock.ErrBusy) {
					t.Errorf("add %s: %v", name, err)
					return
				}
			}
			t.Errorf("add %s: always busy", name)
		}()
	}
	wg.Wait()
	if got := strings.Fields(runOK(t, "ls-files")); len(got) != n {
		t.Errorf("staged %q, want all %d files", got, n)
	}
}

// status runs without the lock, so it must leave even a leftover merge record alone.
func TestStatusDoesNotDeleteALeftoverMergeRecord(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	save := func(content string) string {
		t.Helper()
		if err := os.WriteFile("hello.txt", []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		runOK(t, "add", "hello.txt")
		return strings.Fields(runOK(t, "commit", "-m", "x"))[1]
	}
	runOK(t, "init")
	save("base")
	runOK(t, "checkout", "-b", "dev")
	save("dev")
	runOK(t, "checkout", "main")
	save("main")
	if err := run([]string{"merge", "dev"}, &bytes.Buffer{}); !errors.Is(err, merge.ErrConflicts) {
		t.Fatal(err)
	}
	record := filepath.Join(repo.DirName, "MERGE_STATE")
	saved, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	save("both")
	if err := os.WriteFile(record, saved, 0o644); err != nil { // as if commit died before deleting it
		t.Fatal(err)
	}
	if got := runOK(t, "status"); strings.Contains(got, "Merging") {
		t.Errorf("status takes a finished merge for an open one: %q", got)
	}
	if st, err := mergestate.Read(repo.DirName); err != nil || st == nil {
		t.Errorf("status deleted the record (%v)", err)
	}
	runOK(t, "checkout", "dev") // holds the lock, so it cleans up
	if st, err := mergestate.Read(repo.DirName); err != nil || st != nil {
		t.Errorf("checkout left the record: %v, %v", st, err)
	}
}

// The advice in the message of ADR 0030 must work, also where README and readme are one file.
func TestRenamingOnlyTheCase(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	if err := os.WriteFile("README", []byte("text"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOK(t, "add", "README")
	runOK(t, "commit", "-m", "upper")
	if err := os.Rename("README", "readme"); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"add", "readme"}, &bytes.Buffer{}); !errors.Is(err, stage.ErrCaseClash) {
		t.Fatalf("%v, want ErrCaseClash", err)
	}
	runOK(t, "rm", "README")
	runOK(t, "add", "readme")
	runOK(t, "commit", "-m", "lower")
	if got := runOK(t, "ls-files"); got != "readme\n" {
		t.Errorf("staged %q", got)
	}
	if got, err := os.ReadFile("readme"); err != nil || string(got) != "text" {
		t.Errorf("the file is %q, %v", got, err)
	}
}

// While an interrupted checkout is recorded, only its undo may change anything (ADR 0036).
func TestCommandsAfterAnInterruptedCheckout(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	runOK(t, "checkout", "-b", "dev")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile("hello.txt", []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("on dev")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "second")
	dev, _, err := refs.Branch(".joat", "dev")
	if err != nil {
		t.Fatal(err)
	}
	runOK(t, "checkout", "main")
	main, _, err := refs.Branch(".joat", "main")
	if err != nil {
		t.Fatal(err)
	}

	rec := operation.Record{Command: operation.Checkout, Branch: "main", Commit: main, Target: "dev", TargetCommit: dev, Token: operation.NewToken()}
	if err := rec.Write(".joat"); err != nil {
		t.Fatal(err)
	}
	write("on dev") // as if the checkout had got this far
	for _, args := range [][]string{{"add", "."}, {"rm", "hello.txt"}, {"commit", "-m", "x"}, {"checkout", "dev"},
		{"checkout", "-b", "new"}, {"merge", "dev"}, {"merge", "--abort"}, {"branch", "new"}, {"branch", "-d", "dev"}} {
		if err := run(args, &bytes.Buffer{}); !errors.Is(err, checkout.ErrUnfinished) || !strings.Contains(err.Error(), "joat checkout --abort") {
			t.Errorf("run(%q) = %v, want ErrUnfinished", args, err)
		}
	}
	for _, args := range [][]string{{"log"}, {"diff"}, {"branch"}, {"ls-files"}, {"fsck"}} {
		runOK(t, args...)
	}
	if got := runOK(t, "status"); !strings.HasPrefix(got, "A checkout of 'dev' did not finish: undo it with joat checkout --abort") {
		t.Errorf("status = %q", got)
	}
	if got := runOK(t, "checkout", "--abort"); got != "Checkout of 'dev' undone, still on 'main' (1 restored, 0 removed)\n" {
		t.Errorf("abort = %q", got)
	}
	if b, err := os.ReadFile("hello.txt"); err != nil || string(b) != "hello" {
		t.Errorf("hello.txt = %q, %v", b, err)
	}
	if err := run([]string{"checkout", "--abort"}, &bytes.Buffer{}); !errors.Is(err, checkout.ErrNothingToAbort) {
		t.Errorf("a second abort: %v", err)
	}

	// The same for a merge: only its own --abort undoes it.
	rec.Command = operation.Merge
	if err := rec.Write(".joat"); err != nil {
		t.Fatal(err)
	}
	write("on dev")
	for _, args := range [][]string{{"add", "."}, {"merge", "dev"}, {"checkout", "--abort"}} {
		if err := run(args, &bytes.Buffer{}); !errors.Is(err, checkout.ErrUnfinished) || !strings.Contains(err.Error(), "joat merge --abort") {
			t.Errorf("run(%q) = %v, want ErrUnfinished", args, err)
		}
	}
	if got := runOK(t, "status"); !strings.HasPrefix(got, "A merge of 'dev' did not finish: undo it with joat merge --abort") {
		t.Errorf("status = %q", got)
	}
	if got := runOK(t, "merge", "--abort"); got != "Merge of 'dev' aborted (1 restored, 0 removed)\n" {
		t.Errorf("abort = %q", got)
	}
	if err := run([]string{"merge", "--abort"}, &bytes.Buffer{}); !errors.Is(err, merge.ErrNoMerge) {
		t.Errorf("a second abort: %v", err)
	}
	rec.Command = operation.Checkout

	// A complete checkout whose record was left: status is silent, the next command cleans up.
	rec.Branch, rec.Commit, rec.Target, rec.TargetCommit = "dev", dev, "main", main
	if err := rec.Write(".joat"); err != nil {
		t.Fatal(err)
	}
	if got := runOK(t, "status"); !strings.HasPrefix(got, "On branch main") {
		t.Errorf("status = %q", got)
	}
	if _, err := os.Stat(operation.Path(".joat")); err != nil {
		t.Error("status deleted the record without holding the lock")
	}
	runOK(t, "add", "hello.txt")
	if _, err := os.Stat(operation.Path(".joat")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the record of a complete checkout is still there: %v", err)
	}

	// A damaged record: status warns and still works, the others refuse and say what to do.
	if err := os.WriteFile(operation.Path(".joat"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := runOK(t, "status"); !strings.HasPrefix(got, "Warning: ") || !strings.Contains(got, "On branch main") {
		t.Errorf("status = %q", got)
	}
	for _, args := range [][]string{{"add", "."}, {"checkout", "--abort"}} {
		if err := run(args, &bytes.Buffer{}); !errors.Is(err, operation.ErrCorrupt) || !strings.Contains(err.Error(), "deleting") {
			t.Errorf("run(%q) = %v, want ErrCorrupt with the way out", args, err)
		}
	}
}

// A real joat process is killed before each of its changes to the disk, and another real
// process undoes what it did (ADR 0036). The other tests only simulate the end of a process.
func TestAbortAfterAKilledProcess(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	write := func(p, content string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	runOK(t, "init")
	write("gone/x", "x")
	runOK(t, "add", ".")
	runOK(t, "commit", "-m", "base")
	runOK(t, "checkout", "-b", "dev")
	write("hello.txt", "on dev")
	write("new/deep/n", "n")
	runOK(t, "rm", "gone/x")
	runOK(t, "add", ".")
	runOK(t, "commit", "-m", "on dev")
	runOK(t, "checkout", "main")
	base, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	before := crashtest.State(t, base)

	joat := func(dir string, stopAt int, args ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "JOAT_TEST_AS_CLI=1", fmt.Sprintf("JOAT_TEST_STOP_AT=%d", stopAt))
		return cmd
	}
	for _, command := range []string{"checkout", "merge"} { // the merge is a fast-forward
		t.Run(command, func(t *testing.T) {
			killed, undone := 0, 0
			for n := 1; ; n++ {
				dir := crashtest.Clone(t, base)
				cmd := joat(dir, n, command, "dev")
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				stdout, err := cmd.StdoutPipe()
				if err != nil {
					t.Fatal(err)
				}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				line, _ := bufio.NewReader(stdout).ReadString('\n')
				if line != "stopped\n" { // it had fewer changes to make, and is done
					if err := cmd.Wait(); err != nil {
						t.Fatalf("change %d: %v, %s", n, err, stderr.String())
					}
					break
				}
				if err := cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				cmd.Wait() // reports the kill
				killed++

				rec, complete, err := checkout.Unfinished(filepath.Join(dir, repo.DirName))
				if err != nil {
					t.Fatal(err)
				}
				out, err := joat(dir, 0, command, "--abort").CombinedOutput()
				if rec == nil || complete { // before its first change, or after its last but one
					if err == nil || !strings.Contains(string(out), "nothing for this command to undo") && !strings.Contains(string(out), "no merge to abort") {
						t.Errorf("change %d: there was nothing to undo, but: %v: %s", n, err, out)
					}
					if got := crashtest.State(t, dir); (got == before) != (rec == nil) {
						t.Errorf("change %d: record %v, but the project is\n%s", n, rec, got)
					}
					continue
				}
				if err != nil {
					t.Fatalf("change %d: %v: %s", n, err, out)
				}
				if got := crashtest.State(t, dir); got != before {
					t.Errorf("change %d: after the undo\n%s\nwant\n%s", n, got, before)
				}
				undone++
			}
			if undone < 5 || killed != undone+2 {
				t.Errorf("killed %d processes, undid %d", killed, undone)
			}
		})
	}
}
