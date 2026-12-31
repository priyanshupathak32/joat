package bench

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/fsck"
	"github.com/priyanshupathak32/joat/internal/packtest"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repack"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/status"
)

// This file compares ways to store the same history (ADR 0038). It is separate from
// bench_test.go, because older commits have no packs.

const (
	historyFiles   = 1_000
	historyCommits = 100
	edited         = 100 // files that change again and again, ten in each commit
	historyBlobs   = historyFiles + (historyCommits-1)*10
)

// history makes a repository with 100 commits. Branch start is the first one, main the last.
func history(tb testing.TB) (dir, repoDir string) {
	tb.Helper()
	dir = tb.TempDir()
	repoDir, err := repo.Init(dir)
	if err != nil {
		tb.Fatal(err)
	}
	put := func(i int, content string) {
		p := filepath.Join(dir, filepath.FromSlash(path(i)))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	for i := range historyFiles {
		put(i, text(i, 35))
	}
	clock := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	for c := range historyCommits {
		if c > 0 {
			for k := range 10 { // one line more in each version
				i := (c*10 + k) % edited
				p := filepath.Join(dir, filepath.FromSlash(path(i*historyFiles/edited)))
				b, err := os.ReadFile(p)
				if err != nil {
					tb.Fatal(err)
				}
				put(i*historyFiles/edited, fmt.Sprintf("%s\tchanged(%d, %d)\n", b, c, k))
			}
		}
		if _, err := stage.Add(dir, []string{"."}); err != nil {
			tb.Fatal(err)
		}
		clock = clock.Add(time.Minute)
		in := commit.Input{Author: commit.Identity{Name: "Bench", Email: "bench@example.com"}, Message: fmt.Sprintf("commit %d", c), Now: clock}
		if _, err := commit.Do(repoDir, in); err != nil {
			tb.Fatal(err)
		}
		if c == 0 {
			if _, err := refs.Create(repoDir, "start"); err != nil {
				tb.Fatal(err)
			}
		}
	}
	return dir, repoDir
}

type layout struct {
	name string
	make func(tb testing.TB, repoDir string)
}

var layouts = []layout{
	{"loose", func(testing.TB, string) {}},
	{"packed-whole", func(tb testing.TB, repoDir string) { packtest.Whole(tb, repoDir) }},
	{"packed-deltas", func(tb testing.TB, repoDir string) {
		if res, err := repack.Run(repoDir); err != nil || res.Pack == "" {
			tb.Fatalf("%+v, %v", res, err)
		}
	}},
}

func historyOps() []op {
	branches := [2]string{"start", "main"}
	switches := 0
	return []op{
		{"Status", func(dir, _ string, _ int) error {
			st, err := status.Compute(dir)
			if err == nil && len(st.Added)+len(st.Changed)+len(st.Removed)+len(st.Modified)+len(st.Deleted)+len(st.Untracked) != 0 {
				err = fmt.Errorf("the project is not clean")
			}
			return err
		}},
		{"Log", func(_, repoDir string, _ int) error { // all 100 commits
			tip, found, err := refs.Branch(repoDir, "main")
			if err != nil || !found {
				return fmt.Errorf("main: %v, %v", found, err)
			}
			n := 0
			err = commit.Walk(repoDir, tip, 0, func(string, commit.Commit) error { n++; return nil })
			if err == nil && n != historyCommits {
				err = fmt.Errorf("%d commits", n)
			}
			return err
		}},
		{"AddUnchanged", func(dir, _ string, files int) error {
			res, err := stage.Add(dir, []string{"."})
			if err == nil && (res != stage.Result{Unchanged: files}) {
				err = fmt.Errorf("unexpected result: %+v", res)
			}
			return err
		}},
		{"Fsck", func(_, repoDir string, _ int) error {
			r, err := fsck.Check(repoDir)
			if err == nil && (r.Found() != 0 || r.Blobs != historyBlobs || r.Commits != historyCommits || r.Unreachable != 0) {
				err = fmt.Errorf("unexpected report: %+v", r)
			}
			return err
		}},
		{"Checkout", func(dir, _ string, _ int) error { // 100 files differ
			res, err := checkout.Switch(dir, branches[switches%2])
			switches++
			if err == nil && (res.Already || res.Written != edited) {
				err = fmt.Errorf("unexpected result: %+v", res)
			}
			return err
		}},
		{"Control", readAndHash},
	}
}

func BenchmarkStored(b *testing.B) {
	for _, l := range layouts {
		b.Run(l.name, func(b *testing.B) {
			dir, repoDir := history(b)
			l.make(b, repoDir)
			for _, o := range historyOps() {
				b.Run(o.name, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						if err := o.run(dir, repoDir, historyFiles); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}

// size returns the bytes in all object files, and what they take in blocks of 4 KiB.
func size(tb testing.TB, repoDir string) (files, bytes, blocks int64) {
	for _, sub := range []string{"objects", "packs"} {
		filepath.WalkDir(filepath.Join(repoDir, sub), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil // packs is not always there
			}
			fi, err := d.Info()
			if err != nil {
				tb.Fatal(err)
			}
			files++
			bytes += fi.Size()
			blocks += (fi.Size() + 4095) / 4096 * 4096
			return nil
		})
	}
	return files, bytes, blocks
}

func TestThePackBenchmarksDoTheirWork(t *testing.T) {
	sizes := map[string]int64{}
	for _, l := range layouts {
		dir, repoDir := history(t)
		l.make(t, repoDir)
		files, bytes, blocks := size(t, repoDir)
		sizes[l.name] = bytes
		t.Logf("%s: %d files, %d bytes, %d in blocks", l.name, files, bytes, blocks)
		if (files == 1) == (l.name == "loose") {
			t.Errorf("%s: %d files", l.name, files)
		}
		for _, o := range historyOps() {
			for range 2 {
				if err := o.run(dir, repoDir, historyFiles); err != nil {
					t.Errorf("%s, %s: %v", l.name, o.name, err)
				}
			}
		}
	}
	if sizes["packed-deltas"] >= sizes["packed-whole"] {
		t.Errorf("deltas save nothing: %v", sizes)
	}
}
