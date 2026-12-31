// Package crashtest helps tests to end a command in the middle, the way a crash would, and to
// compare a project before and after (ADR 0036). Only tests import it.
package crashtest

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
)

// crash is what At panics with. Like the end of a process, a panic skips the command's own
// error handling (but not its deferred calls).
type crash struct{}

// At runs f and ends it before its n-th change to the disk, counted from 1. hook is the
// variable that the code calls before every change (checkout.BeforeChange). At reports whether
// f got that far; if not, f ran to its end and err is its result.
func At(hook *func(), n int, f func() error) (crashed bool, err error) {
	old := *hook
	defer func() {
		*hook = old
		if r := recover(); r != nil {
			if _, ok := r.(crash); !ok {
				panic(r)
			}
			crashed = true
		}
	}()
	*hook = func() {
		if n--; n == 0 {
			panic(crash{})
		}
	}
	return false, f()
}

// State describes everything that an undo must bring back: files with their content, folders,
// the spelling of both, the index entries, HEAD and the branches.
func State(t *testing.T, dir string) string {
	t.Helper()
	repoDir := filepath.Join(dir, repo.DirName)
	var sb strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p == repoDir {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(dir, p)
		fmt.Fprintf(&sb, "%s %v", filepath.ToSlash(rel), d.Type())
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			fmt.Fprintf(&sb, " %q", b)
		}
		sb.WriteString("\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ix, err := index.Read(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	head, err := refs.Head(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&sb, "index %v\nHEAD %s\n", ix.Entries(), head)
	branches, err := refs.List(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range branches {
		id, _, err := refs.Branch(repoDir, b)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&sb, "branch %s %s\n", b, id)
	}
	return sb.String()
}

// Clone copies a project, so that one that is slow to build can be used many times.
func Clone(t *testing.T, dir string) string {
	t.Helper()
	to := filepath.Join(t.TempDir(), "p")
	if err := os.CopyFS(to, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	return to
}
