// Package bench measures the commands a person waits for (ADR 0035). It holds only test files,
// so nothing of it is in the program. Run it with scripts/bench.ps1; results and method are in
// docs/benchmarks/README.md. It uses only functions that older versions have too, so that the
// script can copy this file into an older commit and compare.
package bench

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/diff"
	"github.com/priyanshupathak32/joat/internal/fsck"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/status"
)

const (
	perFolder = 100 // files in one folder
	changed   = 10  // files that differ between the branches main and other
)

var sizes = []int{1_000, 10_000}

// text returns lines of source-like text, different for each seed. It is not random, so every
// run and every version measures the same bytes.
func text(seed, lines int) string {
	var b strings.Builder
	for i := range lines {
		fmt.Fprintf(&b, "\tvalue%d := compute(%d, %d) // line %d of file %d\n", i, seed*31+i, i*i%977, i, seed)
	}
	return b.String()
}

func path(i int) string { return fmt.Sprintf("dir%03d/file%05d.go", i/perFolder, i) }

// project makes a repository with files committed files of about 2 KB in folders of 100, and a
// second branch, other, on which the first files of ten folders have another content.
func project(tb testing.TB, files int) (dir, repoDir string) {
	tb.Helper()
	dir = tb.TempDir()
	repoDir, err := repo.Init(dir)
	if err != nil {
		tb.Fatal(err)
	}
	put := func(i, seed int) {
		p := filepath.Join(dir, filepath.FromSlash(path(i)))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text(seed, 35)), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	clock := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	save := func(msg string) {
		if _, err := stage.Add(dir, []string{"."}); err != nil {
			tb.Fatal(err)
		}
		clock = clock.Add(time.Minute)
		in := commit.Input{Author: commit.Identity{Name: "Bench", Email: "bench@example.com"}, Message: msg, Now: clock}
		if _, err := commit.Do(repoDir, in); err != nil {
			tb.Fatal(err)
		}
	}
	for i := range files {
		put(i, i)
	}
	save("base")
	if _, err := refs.Create(repoDir, "other"); err != nil {
		tb.Fatal(err)
	}
	switchTo(tb, dir, "other")
	for k := range changed {
		put(k*files/changed, files+k)
	}
	save("ten files changed")
	switchTo(tb, dir, "main")
	return dir, repoDir
}

func switchTo(tb testing.TB, dir, branch string) {
	if _, err := checkout.Switch(dir, branch); err != nil {
		tb.Fatal(err)
	}
}

// op is one command that is measured. run does it once on a clean project and returns an error if
// it did not do the expected work. The benchmark and the test below both call it, so what is
// tested is what is measured.
type op struct {
	name string
	run  func(dir, repoDir string, files int) error
}

func ops() []op {
	branches := [2]string{"other", "main"}
	switches := 0 // the function below keeps this variable from call to call
	return []op{
		{"Status", func(dir, _ string, _ int) error { // nothing has changed, the most common case
			st, err := status.Compute(dir)
			if err == nil && (!st.HasCommits || len(st.Added)+len(st.Changed)+len(st.Removed)+len(st.Modified)+len(st.Deleted)+len(st.Untracked) != 0) {
				err = errors.New("the project is not clean")
			}
			return err
		}},
		{"Fsck", func(_, repoDir string, files int) error { // every object of both commits
			r, err := fsck.Check(repoDir)
			if err == nil && (len(r.Problems) != 0 || r.Blobs != files+changed || r.Commits != 2 || r.Unreachable != 0) {
				err = fmt.Errorf("unexpected report: %+v", r)
			}
			return err
		}},
		{"AddUnchanged", func(dir, _ string, files int) error { // "joat add ." with everything staged
			res, err := stage.Add(dir, []string{"."})
			if err == nil && (res != stage.Result{Unchanged: files}) {
				err = fmt.Errorf("unexpected result: %+v", res)
			}
			return err
		}},
		// "joat add ." with nothing staged. The contents are in the store already, so this is
		// about the names and the index, not about writing objects.
		{"AddNewNames", func(dir, repoDir string, files int) error {
			if err := os.Remove(filepath.Join(repoDir, "index")); err != nil {
				return err
			}
			res, err := stage.Add(dir, []string{"."})
			if err == nil && (res != stage.Result{New: files}) {
				err = fmt.Errorf("unexpected result: %+v", res)
			}
			return err
		}},
		{"Checkout", func(dir, _ string, _ int) error { // one switch; ten files differ
			res, err := checkout.Switch(dir, branches[switches%2])
			switches++
			if err == nil && (res.Already || res.Written != changed || res.Removed != 0) {
				err = fmt.Errorf("unexpected result: %+v", res)
			}
			return err
		}},
		{"Control", readAndHash},
	}
}

// readAndHash finds, reads and hashes every file of the project without any JoAT code. It is
// therefore the same in every version: a difference between two versions here is noise.
func readAndHash(dir, repoDir string, files int) error {
	n := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p == repoDir {
				return fs.SkipDir
			}
			return nil
		}
		content, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sha256.Sum256(content)
		n++
		return nil
	})
	if err == nil && n != files {
		err = fmt.Errorf("%d files, want %d", n, files)
	}
	return err
}

// BenchmarkCommand makes one project for each size and measures every command on it. b.Loop,
// unlike b.N, runs what stands before it only once.
func BenchmarkCommand(b *testing.B) {
	for _, n := range sizes {
		b.Run(fmt.Sprintf("files=%d", n), func(b *testing.B) {
			dir, repoDir := project(b, n)
			for _, o := range ops() {
				b.Run(o.name, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						if err := o.run(dir, repoDir, n); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}

type diffCase struct {
	name     string
	old, new string
	changes  int // deleted plus inserted lines, so an edited line counts twice
}

func diffCases() []diffCase {
	lines := strings.SplitAfter(strings.TrimSuffix(text(1, 10_000), "\n"), "\n")
	edit := func(every int) string {
		out := append([]string(nil), lines...)
		for i := every / 2; i < len(out); i += every {
			out[i] = fmt.Sprintf("edited %d\n", i)
		}
		return strings.Join(out, "")
	}
	old := strings.Join(lines, "")
	return []diffCase{
		{"one-line-of-10000", old, edit(10_000), 2},
		// Between the first and the last change lie 1,801 lines: 3.2 of the 4 million cells allowed.
		{"spread-over-1801-lines", old, strings.Join(lines[:4000], "") + spread(lines[4000:5801]) + strings.Join(lines[5801:], ""), 20},
		{"all-1900-lines", text(1, 1_900), text(2, 1_900), 3_800},
	}
}

// spread changes ten lines, the first and the last among them.
func spread(lines []string) string {
	out := append([]string(nil), lines...)
	for k := range 10 {
		i := k * (len(out) - 1) / 9
		out[i] = fmt.Sprintf("edited %d\n", i)
	}
	return strings.Join(out, "")
}

// BenchmarkDiffLines compares two texts in memory. The command "joat diff" does more: it first
// does the work of status, and reads the files.
func BenchmarkDiffLines(b *testing.B) {
	for _, c := range diffCases() {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if out, err := diff.Unified("a", "b", c.old, c.new); err != nil || out == "" {
					b.Fatal(err)
				}
			}
		})
	}
}

// The benchmarks are worth nothing if they measure something else than they say. The eval gate
// runs this test, not the benchmarks.
func TestTheBenchmarksDoTheirWork(t *testing.T) {
	const files = 200
	dir, repoDir := project(t, files)
	for _, o := range ops() {
		for range 3 { // as in the benchmark, one run must leave the project ready for the next
			if err := o.run(dir, repoDir, files); err != nil {
				t.Errorf("%s: %v", o.name, err)
			}
		}
	}
	for _, c := range diffCases() {
		ops, err := diff.Compute(diff.SplitLines(c.old), diff.SplitLines(c.new))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		n := 0
		for _, op := range ops {
			if op.Kind != diff.Equal {
				n++
			}
		}
		if n != c.changes {
			t.Errorf("%s: %d changed lines, want %d", c.name, n, c.changes)
		}
	}
}
