package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/crashtest"
	"github.com/priyanshupathak32/joat/internal/oplock"
	"github.com/priyanshupathak32/joat/internal/packtest"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
)

func putFile(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Every command gives the same answer whether the objects are loose, in one pack, or spread
// over loose files and packs, and leaves the project in the same state.
func TestCommandsWithPackedObjects(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	putFile(t, "a.txt", strings.Repeat("line\n", 50))
	putFile(t, "sub/b.txt", "b\n")
	runOK(t, "add", ".")
	runOK(t, "commit", "-m", "first")
	runOK(t, "branch", "ahead")
	runOK(t, "checkout", "-b", "dev")
	putFile(t, "sub/b.txt", "b on dev\n")
	putFile(t, "sub/deep/c.txt", "c\n")
	runOK(t, "add", ".")
	runOK(t, "commit", "-m", "on dev")
	runOK(t, "checkout", "main")
	putFile(t, "a.txt", strings.Repeat("line\n", 50)+"end\n")
	runOK(t, "add", "a.txt")
	runOK(t, "commit", "-m", "on main")
	putFile(t, "a.txt", "changed\n"+strings.Repeat("line\n", 50)+"end\n")
	putFile(t, "staged.txt", "staged\n")
	runOK(t, "add", "staged.txt")
	base, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tip, _, err := refs.Branch(repo.DirName, "main")
	if err != nil {
		t.Fatal(err)
	}
	commit := runOK(t, "cat-file", tip)
	treeID := strings.Fields(commit)[1]
	blobID := strings.Fields(runOK(t, "ls-files", "-s"))[1]

	commands := [][]string{
		{"status"}, {"log"}, {"log", "--oneline"}, {"branch"}, {"diff"}, {"diff", "--staged"}, {"ls-files", "-s"},
		{"fsck"}, {"viz", "--objects"}, {"merge-base", "main", "dev"},
		{"cat-file", tip}, {"cat-file", treeID}, {"cat-file", blobID},
		{"hash-object", "-w", "sub/b.txt"}, {"write-tree"},
		{"checkout", "dev"}, // refused: uncommitted changes
		{"add", "a.txt"}, {"status"}, {"rm", "--cached", "staged.txt"},
		{"merge", "dev"}, // refused
		{"fsck"},
	}
	// Then on a clean tree: these change files.
	clean := [][]string{
		{"checkout", "dev"}, {"status"}, {"checkout", "ahead"}, {"merge", "dev"}, {"log"},
		{"checkout", "dev"}, {"branch", "-d", "ahead"}, {"checkout", "main"}, {"rm", "sub/b.txt"}, {"status"}, {"fsck"},
	}
	record := func(dir string, commands [][]string) string {
		t.Chdir(dir)
		var sb strings.Builder
		for _, args := range commands {
			var out bytes.Buffer
			err := run(args, &out)
			sb.WriteString("$ " + strings.Join(args, " ") + "\n" + out.String())
			if err != nil {
				sb.WriteString("error: " + err.Error() + "\n")
			}
		}
		return sb.String() + crashtest.State(t, dir)
	}
	cleanCopy := func(dir string) string {
		dir = crashtest.Clone(t, dir)
		t.Chdir(dir)
		runOK(t, "rm", "--cached", "staged.txt")
		os.Remove("staged.txt")
		putFile(t, "a.txt", strings.Repeat("line\n", 50)+"end\n")
		return dir
	}

	packed := crashtest.Clone(t, base)
	packtest.All(t, filepath.Join(packed, repo.DirName))
	mixed := crashtest.Clone(t, base)
	packtest.Some(t, filepath.Join(mixed, repo.DirName), []string{tip, blobID})
	packtest.Some(t, filepath.Join(mixed, repo.DirName), []string{treeID})

	forMerge := cleanCopy(packed)

	want := record(crashtest.Clone(t, base), commands)
	wantClean := record(cleanCopy(base), clean)
	for _, part := range []string{"$ fsck\nchecked", "no problems found", "$ checkout dev\nerror: "} {
		if !strings.Contains(want, part) {
			t.Fatalf("the reference run does not show %q:\n%s", part, want)
		}
	}
	if strings.Contains(wantClean, "error: ") {
		t.Fatalf("the reference run on a clean tree failed:\n%s", wantClean)
	}
	for name, dir := range map[string]string{"packed": packed, "mixed": mixed} {
		dirClean := cleanCopy(dir)
		if got := record(dir, commands); got != want {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, want)
		}
		if got := record(dirClean, clean); got != wantClean {
			t.Errorf("%s, clean tree: got\n%s\nwant\n%s", name, got, wantClean)
		}
	}

	// A merge commit contains the time, so only its result is compared.
	t.Chdir(forMerge)
	runOK(t, "merge", "dev")
	if b, err := os.ReadFile("sub/deep/c.txt"); err != nil || string(b) != "c\n" {
		t.Errorf("after the merge: %q, %v", b, err)
	}
	if got := runOK(t, "fsck"); !strings.Contains(got, "no problems found") {
		t.Errorf("fsck after the merge: %s", got)
	}
}

// The commands that need more than one step, with everything packed again before each step.
func TestMergeAndAbortWithPackedObjects(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	step := func(args ...string) string {
		t.Helper()
		packtest.All(t, repo.DirName)
		return runOK(t, args...)
	}
	runOK(t, "init")
	putFile(t, "a.txt", "one\ntwo\nthree\n")
	runOK(t, "add", ".")
	runOK(t, "commit", "-m", "base")
	step("checkout", "-b", "dev")
	putFile(t, "a.txt", "one\nDEV\nthree\n")
	step("add", ".")
	step("commit", "-m", "dev")
	step("checkout", "main")
	step("branch", "spare")
	putFile(t, "a.txt", "one\nMAIN\nthree\n")
	step("add", ".")
	step("commit", "-m", "main")
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	before := crashtest.State(t, dir)

	conflict := func() {
		t.Helper()
		packtest.All(t, repo.DirName)
		if err := run([]string{"merge", "dev"}, &bytes.Buffer{}); err == nil {
			t.Fatal("no conflict")
		}
		if b, _ := os.ReadFile("a.txt"); !strings.Contains(string(b), "MAIN\n") || !strings.Contains(string(b), "DEV\n") || !strings.Contains(string(b), "<<<<<<<") {
			t.Fatalf("a.txt = %q", b)
		}
	}
	conflict()
	step("merge", "--abort")
	if got := crashtest.State(t, dir); got != before {
		t.Errorf("after merge --abort: got\n%s\nwant\n%s", got, before)
	}
	conflict()
	packtest.All(t, repo.DirName)
	if err := run([]string{"commit", "-m", "too early"}, &bytes.Buffer{}); err == nil {
		t.Error("a file with conflict markers was committed")
	}
	putFile(t, "a.txt", "one\nBOTH\nthree\n")
	step("add", "a.txt")
	step("commit")
	before = crashtest.State(t, dir)

	crashed, err := crashtest.At(&checkout.BeforeChange, 3, func() error { return run([]string{"checkout", "dev"}, &bytes.Buffer{}) })
	if !crashed {
		t.Fatalf("the checkout was not interrupted: %v", err)
	}
	step("checkout", "--abort")
	if got := crashtest.State(t, dir); got != before {
		t.Errorf("after checkout --abort: got\n%s\nwant\n%s", got, before)
	}
	if got := step("fsck"); !strings.Contains(got, "no problems found") {
		t.Errorf("fsck: %s", got)
	}
}

func TestRepackCommand(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	if err := run([]string{"repack"}, &bytes.Buffer{}); !errors.Is(err, repo.ErrNotRepo) {
		t.Errorf("outside a repository: %v", err)
	}
	runOK(t, "init")
	if got := runOK(t, "repack"); got != "nothing to pack\n" {
		t.Errorf("empty repository: %q", got)
	}
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	if got := runOK(t, "repack"); !strings.HasPrefix(got, "packed 3 objects into packs/pack-") || !strings.Contains(got, "\ndeleted 3 loose files and 0 old packs (") {
		t.Errorf("repack: %q", got)
	}
	if got := runOK(t, "repack"); got != "nothing to pack\n" {
		t.Errorf("a second time: %q", got)
	}
	putFile(t, "two.txt", "2")
	runOK(t, "add", "two.txt")
	if got := runOK(t, "repack"); !strings.HasPrefix(got, "packed 4 objects") || !strings.Contains(got, "\ndeleted 1 loose files and 1 old packs (") {
		t.Errorf("one more file: %q", got)
	}
	if err := run([]string{"repack", "x"}, &bytes.Buffer{}); err == nil {
		t.Error("extra argument accepted")
	}

	// While another command holds the lock, or a checkout is unfinished, it refuses.
	putFile(t, "three.txt", "3")
	runOK(t, "add", "three.txt")
	release, err := oplock.Acquire(repo.DirName)
	if err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"repack"}, &bytes.Buffer{}); !errors.Is(err, oplock.ErrBusy) {
		t.Errorf("with the lock taken: %v", err)
	}
	release()
	runOK(t, "commit", "-m", "second")
	runOK(t, "checkout", "-b", "dev")
	putFile(t, "three.txt", "3 on dev")
	runOK(t, "add", "three.txt")
	runOK(t, "commit", "-m", "third")
	if crashed, err := crashtest.At(&checkout.BeforeChange, 3, func() error { return run([]string{"checkout", "main"}, &bytes.Buffer{}) }); !crashed {
		t.Fatalf("the checkout was not interrupted: %v", err)
	}
	if err := run([]string{"repack"}, &bytes.Buffer{}); !errors.Is(err, checkout.ErrUnfinished) {
		t.Errorf("with an unfinished checkout: %v", err)
	}
	runOK(t, "checkout", "--abort")

	// Something damaged: the rest is packed, the person is told, and the command fails.
	id := strings.Fields(strings.Split(runOK(t, "ls-files", "-s"), "three.txt")[0])
	bad := id[len(id)-1]
	path := filepath.Join(repo.DirName, "objects", bad[:2], bad[2:])
	if err := errors.Join(os.Chmod(path, 0o644), os.WriteFile(path, []byte("junk"), 0o644)); err != nil {
		t.Fatal(err)
	}
	putFile(t, "four.txt", "4")
	runOK(t, "add", "four.txt")
	var out bytes.Buffer
	err = run([]string{"repack"}, &out)
	if !errors.Is(err, errNotAllPacked) || !strings.Contains(out.String(), "\ndeleted ") || !strings.Contains(out.String(), "not packed, could not be read: ") || !strings.Contains(out.String(), bad) {
		t.Errorf("with a damaged object: %v\n%s", err, out.String())
	}
}

// A real process is killed before each of its changes. Nothing is lost, and the next run
// finishes the job.
func TestRepackAfterAKilledProcess(t *testing.T) {
	inTempDir(t)
	setAuthor(t)
	runOK(t, "init")
	runOK(t, "add", "hello.txt")
	runOK(t, "commit", "-m", "first")
	runOK(t, "repack")
	putFile(t, "two.txt", "2")
	runOK(t, "add", "two.txt")
	runOK(t, "commit", "-m", "second")
	base, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want := runOK(t, "fsck") + runOK(t, "viz", "--objects")
	if !strings.Contains(want, "no problems found") {
		t.Fatal(want)
	}
	killed := 0
	for n := 1; ; n++ {
		dir := crashtest.Clone(t, base)
		cmd := exec.Command(os.Args[0], "repack")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "JOAT_TEST_AS_CLI=1", fmt.Sprintf("JOAT_TEST_STOP_AT=%d", n))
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
		t.Chdir(dir)
		if got := runOK(t, "fsck") + runOK(t, "viz", "--objects"); got != want {
			t.Errorf("killed before change %d: got\n%s\nwant\n%s", n, got, want)
		}
		runOK(t, "repack")
		if got := runOK(t, "fsck") + runOK(t, "viz", "--objects"); got != want {
			t.Errorf("killed before change %d, next run: got\n%s\nwant\n%s", n, got, want)
		}
		if got := runOK(t, "repack"); got != "nothing to pack\n" {
			t.Errorf("killed before change %d: the next run did not finish: %s", n, got)
		}
	}
	// The folder, the temp file, its name, three loose objects and the old pack.
	if killed != 7 {
		t.Errorf("killed %d times, want 7", killed)
	}
}
