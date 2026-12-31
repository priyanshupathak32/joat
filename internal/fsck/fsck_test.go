package fsck

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// healthy makes a repository with two commits, a subfolder and a second branch. It returns
// the project folder and the .joat folder.
func healthy(t *testing.T) (dir, rd string) {
	t.Helper()
	dir = t.TempDir()
	rd, err := repo.Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	save := func(msg string) {
		t.Helper()
		if _, err := stage.Add(dir, []string{"a.txt", "sub"}); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(time.Minute)
		if _, err := commit.Do(rd, commit.Input{Author: commit.Identity{Name: "T", Email: "t@example.com"}, Message: msg, Now: clock}); err != nil {
			t.Fatal(err)
		}
	}
	put := func(rel, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("a.txt", "one")
	put("sub/b.txt", "bee")
	save("first")
	put("a.txt", "two")
	save("second")
	if _, err := refs.Create(rd, "dev"); err != nil {
		t.Fatal(err)
	}
	return dir, rd
}

func check(t *testing.T, rd string) Report {
	t.Helper()
	r, err := Check(rd)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestHealthyRepository(t *testing.T) {
	_, rd := healthy(t)
	r := check(t, rd)
	if len(r.Problems) != 0 || r.Unreachable != 0 || len(r.Strays) != 0 {
		t.Fatalf("report = %+v", r)
	}
	// 2 commits, trees: root+sub for each commit, a.txt differs, sub is shared: 3 trees; blobs: one, two, bee.
	if r.Commits != 2 || r.Trees != 3 || r.Blobs != 3 {
		t.Errorf("counts = %d blobs, %d trees, %d commits", r.Blobs, r.Trees, r.Commits)
	}
}

func TestEmptyRepository(t *testing.T) {
	rd, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if r := check(t, rd); len(r.Problems) != 0 || r.Objects() != 0 {
		t.Errorf("report = %+v", r)
	}
}

func objectFile(rd, id string) string { return filepath.Join(rd, "objects", id[:2], id[2:]) }

// firstOf returns the ID of some stored object of the kind.
func firstOf(t *testing.T, rd, kind string) string {
	t.Helper()
	list, err := store.List(rd)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range list.IDs {
		if k, _ := store.KindOf(rd, id); k == kind {
			return id
		}
	}
	t.Fatalf("no %s in the store", kind)
	return ""
}

func remove(t *testing.T, rd, id string) {
	t.Helper()
	p := objectFile(rd, id)
	os.Chmod(p, 0o644)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
}

func wantProblem(t *testing.T, r Report, substr string) {
	t.Helper()
	for _, p := range r.Problems {
		if strings.Contains(p, substr) {
			return
		}
	}
	t.Errorf("no problem mentioning %q in %q", substr, r.Problems)
}

func TestDamageIsFound(t *testing.T) {
	cases := []struct {
		name   string
		damage func(t *testing.T, dir, rd string)
		want   string
	}{
		{"missing blob", func(t *testing.T, dir, rd string) { remove(t, rd, firstOf(t, rd, store.KindBlob)) }, "missing or damaged"},
		{"missing tree", func(t *testing.T, dir, rd string) { remove(t, rd, firstOf(t, rd, store.KindTree)) }, "missing or damaged"},
		{"missing commit", func(t *testing.T, dir, rd string) {
			tip, _, _ := refs.Branch(rd, "main")
			remove(t, rd, tip)
		}, "its commit"},
		{"corrupt blob", func(t *testing.T, dir, rd string) {
			p := objectFile(rd, firstOf(t, rd, store.KindBlob))
			os.Chmod(p, 0o644)
			if err := os.WriteFile(p, []byte("garbage"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "corrupt"},
		{"branch names a blob", func(t *testing.T, dir, rd string) {
			b := firstOf(t, rd, store.KindBlob)
			if err := os.WriteFile(filepath.Join(rd, "refs", "heads", "odd"), []byte(b+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "a blob, not a commit"},
		{"branch names nothing", func(t *testing.T, dir, rd string) {
			if err := os.WriteFile(filepath.Join(rd, "refs", "heads", "ghost"), []byte(strings.Repeat("a", 64)+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "branch \"ghost\""},
		{"corrupt branch file", func(t *testing.T, dir, rd string) {
			if err := os.WriteFile(filepath.Join(rd, "refs", "heads", "bad"), []byte("zzz\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, `branch "bad"`},
		{"corrupt HEAD", func(t *testing.T, dir, rd string) {
			if err := os.WriteFile(filepath.Join(rd, "HEAD"), []byte("junk"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "HEAD:"},
		{"corrupt index", func(t *testing.T, dir, rd string) {
			if err := os.WriteFile(filepath.Join(rd, "index"), []byte("junk"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "index:"},
		{"index names a missing blob", func(t *testing.T, dir, rd string) {
			ix, err := index.Read(rd)
			if err != nil {
				t.Fatal(err)
			}
			ix.Set(index.Entry{Path: "ghost.txt", Mode: index.ModeFile, ID: strings.Repeat("b", 64)})
			if err := ix.Write(rd); err != nil {
				t.Fatal(err)
			}
		}, "ghost.txt"},
		{"tree names a blob as a folder", func(t *testing.T, dir, rd string) {
			b := firstOf(t, rd, store.KindBlob)
			body, err := tree.Encode([]tree.Entry{{Mode: tree.ModeDir, ID: b, Name: "d"}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.WriteObject(rd, store.KindTree, body); err != nil {
				t.Fatal(err)
			}
			// Make it reachable: a commit whose tree is it, on a new branch.
			c, err := commit.Write(rd, commit.Commit{Tree: mustTree(t, rd, body), Author: commit.Identity{Name: "T", Email: "t@example.com"}, Time: 1, Zone: "+0000", Message: "x\n"})
			if err != nil {
				t.Fatal(err)
			}
			if err := refs.Update(rd, "wrongkind", "", c); err != nil {
				t.Fatal(err)
			}
		}, "a blob, not a tree"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, rd := healthy(t)
			c.damage(t, dir, rd)
			r := check(t, rd)
			if len(r.Problems) == 0 {
				t.Fatal("damage not found")
			}
			wantProblem(t, r, c.want)
		})
	}
}

func mustTree(t *testing.T, rd string, body []byte) string {
	t.Helper()
	id, err := store.HashObject(store.KindTree, body)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestUnreachableAndStraysAreNotProblems(t *testing.T) {
	_, rd := healthy(t)
	if _, err := store.WriteBlob(rd, []byte("nobody points here")); err != nil {
		t.Fatal(err)
	}
	b := firstOf(t, rd, store.KindBlob)
	if err := os.WriteFile(filepath.Join(rd, "objects", b[:2], "tmp-leftover"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := check(t, rd)
	if len(r.Problems) != 0 {
		t.Errorf("problems = %q", r.Problems)
	}
	if r.Unreachable != 1 {
		t.Errorf("unreachable = %d, want 1", r.Unreachable)
	}
	if len(r.Strays) != 1 || !strings.HasSuffix(r.Strays[0], "tmp-leftover") {
		t.Errorf("strays = %q", r.Strays)
	}
}

func TestAnObjectWhoseContentDoesNotMatchItsIDIsFound(t *testing.T) {
	_, rd := healthy(t)
	id := firstOf(t, rd, store.KindBlob)
	// Valid zlib, valid header, wrong content for this ID: only the hash check can notice.
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write([]byte("blob 3\x00xyz"))
	zw.Close()
	p := objectFile(rd, id)
	os.Chmod(p, 0o644)
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	r := check(t, rd)
	wantProblem(t, r, "object "+id)
	wantProblem(t, r, "hash mismatch")
	if r.Damaged != 1 || r.Objects() != r.Blobs+r.Trees+r.Commits+1 {
		t.Errorf("damaged = %d, objects = %d", r.Damaged, r.Objects())
	}
}

func TestOneCorruptBranchDoesNotHideAnother(t *testing.T) {
	_, rd := healthy(t)
	if err := os.WriteFile(filepath.Join(rd, "refs", "heads", "bad"), []byte("zzz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tip, _, _ := refs.Branch(rd, "main")
	remove(t, rd, tip)
	r := check(t, rd)
	wantProblem(t, r, `branch "bad"`)
	wantProblem(t, r, `branch "main"`)
	wantProblem(t, r, tip) // the message names the damaged ID
}

func TestUndecodableObjectsAndWrongKindPointers(t *testing.T) {
	_, rd := healthy(t)
	if _, err := store.WriteObject(rd, store.KindTree, []byte("not a tree body")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteObject(rd, store.KindCommit, []byte("not a commit body")); err != nil {
		t.Fatal(err)
	}
	blob := firstOf(t, rd, store.KindBlob)
	// A commit whose tree is a blob and whose parent does not exist.
	body, err := commit.Encode(commit.Commit{Tree: blob, Parents: []string{strings.Repeat("c", 64)},
		Author: commit.Identity{Name: "T", Email: "t@example.com"}, Time: 1, Zone: "+0000", Message: "x\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteObject(rd, store.KindCommit, body); err != nil {
		t.Fatal(err)
	}
	r := check(t, rd)
	wantProblem(t, r, "tree ")
	wantProblem(t, r, "commit ")
	wantProblem(t, r, "a blob, not a tree")
	wantProblem(t, r, "a parent points at "+strings.Repeat("c", 64))
}

func TestDetachedHeadIsAProblem(t *testing.T) {
	_, rd := healthy(t)
	tip, _, _ := refs.Branch(rd, "main")
	if err := os.WriteFile(filepath.Join(rd, "HEAD"), []byte(tip+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, check(t, rd), "detached")
}

func TestNotesForLocksStrayRefsAndTypoedHead(t *testing.T) {
	_, rd := healthy(t)
	heads := filepath.Join(rd, "refs", "heads")
	if err := os.WriteFile(filepath.Join(heads, "dev.lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(heads, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := refs.SetHead(rd, "mian"); err != nil {
		t.Fatal(err)
	}
	r := check(t, rd)
	wantProblem(t, r, "is not a branch file")
	found := map[string]bool{}
	for _, n := range r.Notes {
		found["lock"] = found["lock"] || strings.Contains(n, "leftover lock")
		found["head"] = found["head"] || strings.Contains(n, "HEAD names branch")
	}
	if !found["lock"] || !found["head"] {
		t.Errorf("notes = %q", r.Notes)
	}
}

// listing records every file under dir with its size and modification time.
func listing(t *testing.T, dir string) string {
	t.Helper()
	var sb strings.Builder
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		fi, _ := d.Info()
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() { // Windows updates a folder's time lazily, so only its name is compared
			sb.WriteString(rel + "/\n")
			return nil
		}
		sb.WriteString(fmt.Sprintf("%s %s %d\n", rel, fi.ModTime(), fi.Size()))
		return nil
	})
	return sb.String()
}

func TestCheckWritesNothing(t *testing.T) {
	_, rd := healthy(t)
	os.WriteFile(filepath.Join(rd, "refs", "heads", "bad"), []byte("zzz\n"), 0o644)
	remove(t, rd, firstOf(t, rd, store.KindBlob))
	before := listing(t, rd)
	check(t, rd)
	if after := listing(t, rd); after != before {
		t.Errorf("fsck changed the repository:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// AC3 of M001-H1f: an object over the limit is reported, and the others are still checked.
func TestAnObjectOverTheLimitDoesNotStopTheCheck(t *testing.T) {
	_, rd := healthy(t)
	was := check(t, rd)
	raw := []byte("blob 536870913\x00small")
	sum := sha256.Sum256(raw)
	path := objectFile(rd, hex.EncodeToString(sum[:]))
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write(raw)
	if err := errors.Join(zw.Close(), os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, buf.Bytes(), 0o644)); err != nil {
		t.Fatal(err)
	}
	r := check(t, rd)
	wantProblem(t, r, "too large")
	if r.Damaged != 1 || r.Blobs != was.Blobs || r.Trees != was.Trees || r.Commits != was.Commits || len(r.Problems) != 1 {
		t.Errorf("%+v, want the earlier counts %+v and one problem", r, was)
	}
}

// One tree can name hundreds of thousands of missing files. All are counted, few are kept, and
// a problem elsewhere is still shown.
func TestProblemsOfTreeEntriesAreCapped(t *testing.T) {
	_, rd := healthy(t)
	was := maxCheapProblems
	maxCheapProblems = 10
	defer func() { maxCheapProblems = was }()
	var body strings.Builder
	for i := range 25 {
		fmt.Fprintf(&body, "%s %s f%02d\n", tree.ModeFile, strings.Repeat("0", 64), i)
	}
	if _, err := store.WriteObject(rd, store.KindTree, []byte(body.String())); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rd, "refs", "heads", "bad"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := check(t, rd)
	if len(r.Problems) != 11 || r.Hidden != 15 || r.Found() != 26 {
		t.Errorf("%d problems, %d hidden, %d found; want 11, 15, 26", len(r.Problems), r.Hidden, r.Found())
	}
	wantProblem(t, r, "branch \"bad\"")
}

// Something that is pointed at with the wrong kind is a problem, but not unreachable.
func TestAnObjectOfTheWrongKindIsStillReached(t *testing.T) {
	rd, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(kind, body string) string {
		t.Helper()
		id, err := store.WriteObject(rd, kind, []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	file := put(store.KindBlob, "x")
	sub := put(store.KindTree, tree.ModeFile+" "+file+" f\n")
	root := put(store.KindTree, tree.ModeFile+" "+sub+" notafile\n")
	if err := os.WriteFile(filepath.Join(rd, "refs", "heads", "main"), []byte(root+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := check(t, rd)
	wantProblem(t, r, "a tree, not a blob")
	if r.Unreachable != 0 {
		t.Errorf("%d unreachable, want 0", r.Unreachable)
	}
}
