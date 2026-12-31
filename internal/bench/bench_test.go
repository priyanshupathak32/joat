// Package bench measures the commands a person waits for (ADR 0035). It holds only test files,
// so nothing of it is in the program. Run it with scripts/bench.ps1; results and method are in
// docs/benchmarks/README.md. It uses only functions that older versions have too, so that the
// script can copy this file into an older commit and compare.
package bench

import (
	"fmt"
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

func switchTo(tb testing.TB, dir, branch string) checkout.Result {
	res, err := checkout.Switch(dir, branch)
	if err != nil {
		tb.Fatal(err)
	}
	return res
}

// perSize runs f for each size. b.Loop, unlike b.N, runs the setup before it only once.
func perSize(b *testing.B, f func(b *testing.B, dir, repoDir string)) {
	for _, n := range sizes {
		b.Run(fmt.Sprintf("files=%d", n), func(b *testing.B) {
			dir, repoDir := project(b, n)
			b.ReportAllocs()
			f(b, dir, repoDir)
		})
	}
}

// BenchmarkStatus: nothing has changed, the most common case.
func BenchmarkStatus(b *testing.B) {
	perSize(b, func(b *testing.B, dir, _ string) {
		for b.Loop() {
			if _, err := status.Compute(dir); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkFsck checks every object of both commits.
func BenchmarkFsck(b *testing.B) {
	perSize(b, func(b *testing.B, _, repoDir string) {
		for b.Loop() {
			if r, err := fsck.Check(repoDir); err != nil || len(r.Problems) > 0 {
				b.Fatal(r.Problems, err)
			}
		}
	})
}

// BenchmarkAddUnchanged is "joat add ." when everything is staged already.
func BenchmarkAddUnchanged(b *testing.B) {
	perSize(b, func(b *testing.B, dir, _ string) {
		for b.Loop() {
			if _, err := stage.Add(dir, []string{"."}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkCheckout is one switch to a branch on which ten files differ.
func BenchmarkCheckout(b *testing.B) {
	perSize(b, func(b *testing.B, dir, _ string) {
		branches := [2]string{"other", "main"}
		i := 0
		for b.Loop() {
			switchTo(b, dir, branches[i%2])
			i++
		}
	})
}

type diffCase struct {
	name     string
	old, new string
	changes  int // deleted and inserted lines together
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

func BenchmarkDiff(b *testing.B) {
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
	st, err := status.Compute(dir)
	if err != nil || !st.HasCommits || len(st.Added)+len(st.Changed)+len(st.Removed)+len(st.Modified)+len(st.Deleted)+len(st.Untracked) != 0 {
		t.Errorf("status = %+v, %v; want a clean tree", st, err)
	}
	r, err := fsck.Check(repoDir)
	if err != nil || len(r.Problems) != 0 || r.Blobs != files+changed || r.Commits != 2 || r.Unreachable != 0 {
		t.Errorf("fsck = %+v, %v; want %d reachable blobs in 2 commits", r, err, files+changed)
	}
	if res, err := stage.Add(dir, []string{"."}); err != nil || res.Unchanged != files || res.New+res.Modified != 0 {
		t.Errorf("add = %+v, %v; want %d unchanged", res, err, files)
	}
	for _, branch := range []string{"other", "main"} {
		if res := switchTo(t, dir, branch); res.Already || res.Written != changed || res.Removed != 0 {
			t.Errorf("checkout %s = %+v, want %d files written", branch, res, changed)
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
