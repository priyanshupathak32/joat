package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/priyanshupathak32/joat/internal/repo"
)

// A project from someone else whose .joat leads into another project (ADR 0039).
func TestRepackDeletesNothingThroughLinks(t *testing.T) {
	for _, name := range []string{"packs", "objects"} {
		t.Run(name, func(t *testing.T) {
			victim := t.TempDir()
			t.Chdir(victim)
			t.Setenv("JOAT_AUTHOR_NAME", "A")
			t.Setenv("JOAT_AUTHOR_EMAIL", "a@example.com")
			runOK(t, "init")
			if err := os.WriteFile("f", []byte("precious"), 0o644); err != nil {
				t.Fatal(err)
			}
			runOK(t, "add", "f")
			target := filepath.Join(victim, repo.DirName, name)
			if name == "packs" {
				if err := errors.Join(os.Mkdir(target, 0o755), os.WriteFile(filepath.Join(target, "tmp-mine"), []byte("mine"), 0o644)); err != nil {
					t.Fatal(err)
				}
			}
			before := filesBelow(t, target)

			hostile := t.TempDir()
			t.Chdir(hostile)
			runOK(t, "init")
			at := filepath.Join(hostile, repo.DirName, name)
			os.Remove(at)
			if runtime.GOOS == "windows" {
				if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, target).CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
			} else if err := os.Symlink(target, at); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"repack"}, {"fsck"}, {"status"}, {"add", "."}} {
				if err := run(args, &bytes.Buffer{}); !errors.Is(err, repo.ErrUnsafe) {
					t.Errorf("%v: %v, want ErrUnsafe", args, err)
				}
			}
			if after := filesBelow(t, target); after != before {
				t.Errorf("the other project changed:\n%s\nwas\n%s", after, before)
			}
		})
	}
}

// filesBelow lists the files below dir.
func filesBelow(t *testing.T, dir string) string {
	t.Helper()
	out := ""
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		out += p + "\n"
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
