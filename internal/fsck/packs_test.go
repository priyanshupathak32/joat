package fsck

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/packtest"
	"github.com/priyanshupathak32/joat/internal/store"
)

func change(t *testing.T, path string, f func(b []byte) []byte) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err == nil {
		err = errors.Join(os.Chmod(path, 0o644), os.WriteFile(path, f(b), 0o644))
	}
	if err != nil {
		t.Fatal(err)
	}
}

func only(t *testing.T, what string, r Report, damaged int, parts ...string) {
	t.Helper()
	if len(r.Problems) != 1 || r.Hidden != 0 || r.Damaged != damaged {
		t.Errorf("%s: %+v, want one problem and %d damaged objects", what, r, damaged)
		return
	}
	for _, p := range parts {
		if !strings.Contains(r.Problems[0], p) {
			t.Errorf("%s: %q does not say %q", what, r.Problems[0], p)
		}
	}
}

func TestPackedRepository(t *testing.T) {
	_, rd := healthy(t)
	want := fmt.Sprintf("%+v", check(t, rd))
	packtest.All(t, rd)
	if got := fmt.Sprintf("%+v", check(t, rd)); got != want {
		t.Errorf("packed: %s\nloose: %s", got, want)
	}
}

// Every other command is content with one good copy. fsck looks at all of them.
func TestEveryCopyIsChecked(t *testing.T) {
	t.Run("damaged in a pack, good loose", func(t *testing.T) {
		_, rd := healthy(t)
		id := firstOf(t, rd, store.KindBlob)
		body, err := store.ReadObject(rd, store.KindBlob, id)
		if err != nil {
			t.Fatal(err)
		}
		packtest.All(t, rd, id)
		if _, err := store.WriteObject(rd, store.KindBlob, body); err != nil {
			t.Fatal(err)
		}
		only(t, "pack", check(t, rd), 0, id, "packs/pack-", "another copy is good")
	})
	t.Run("damaged loose, good in a pack", func(t *testing.T) {
		_, rd := healthy(t)
		id := firstOf(t, rd, store.KindBlob)
		b, err := os.ReadFile(objectFile(rd, id))
		if err != nil {
			t.Fatal(err)
		}
		packtest.All(t, rd)
		b[len(b)-1] ^= 1
		if err := errors.Join(os.MkdirAll(filepath.Dir(objectFile(rd, id)), 0o755), os.WriteFile(objectFile(rd, id), b, 0o644)); err != nil {
			t.Fatal(err)
		}
		only(t, "loose", check(t, rd), 0, id, "another copy is good")
	})
	t.Run("no good copy", func(t *testing.T) {
		_, rd := healthy(t)
		id := firstOf(t, rd, store.KindBlob)
		packtest.All(t, rd, id)
		r := check(t, rd)
		wantProblem(t, r, "missing or damaged")
		wantProblem(t, r, "hash mismatch")
		if r.Damaged != 1 {
			t.Errorf("%+v", r)
		}
		for _, p := range r.Problems {
			if strings.Contains(p, "another copy") {
				t.Error(p)
			}
		}
	})
}

func TestDamagedPacks(t *testing.T) {
	_, rd := healthy(t)
	path := packtest.All(t, rd)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	put := func(b []byte) { change(t, path, func([]byte) []byte { return append([]byte{}, b...) }) }

	change(t, path, func(b []byte) []byte { b[len(b)-1] ^= 1; return b })
	only(t, "wrong checksum", check(t, rd), 0, filepath.Base(path), "wrong checksum")

	put([]byte("junk"))
	r := check(t, rd)
	wantProblem(t, r, "too short")
	if r.Objects() != 0 {
		t.Errorf("junk: %+v", r)
	}

	put(good)
	other := filepath.Join(filepath.Dir(path), store.PackName(strings.Repeat("0", 64)))
	if err := os.Rename(path, other); err != nil {
		t.Fatal(err)
	}
	only(t, "wrong name", check(t, rd), 0, "does not match", filepath.Base(path))
}

// Problems in a pack cost its maker a few bytes each: all are counted, few are kept.
func TestProblemsInPacksAreCapped(t *testing.T) {
	was := maxCheapProblems
	maxCheapProblems = 10
	defer func() { maxCheapProblems = was }()
	for name, make := range map[string]func(t *testing.T, rd string) (ids, damaged []string){
		"damaged": func(t *testing.T, rd string) (ids, damaged []string) {
			for i := range 30 {
				id, err := store.WriteObject(rd, store.KindBlob, fmt.Appendf(nil, "%d", i))
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, id)
			}
			return ids, ids
		},
		"no trees": func(t *testing.T, rd string) (ids, damaged []string) {
			for i := range 30 {
				id, err := store.WriteObject(rd, store.KindTree, fmt.Appendf(nil, "no tree %d", i))
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, id)
			}
			return ids, nil
		},
		"commits of a missing tree": func(t *testing.T, rd string) (ids, damaged []string) {
			_, from := healthy(t)
			body, err := store.ReadObject(from, store.KindCommit, firstOf(t, from, store.KindCommit))
			if err != nil {
				t.Fatal(err)
			}
			first, rest, _ := strings.Cut(string(body), "\n") // "tree <id>"
			for i := range 30 {
				id, err := store.WriteObject(rd, store.KindCommit, fmt.Appendf(nil, "%s%064d\n%s", first[:len(first)-64], i, rest))
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, id)
			}
			return ids, nil
		},
	} {
		_, rd := healthy(t)
		ids, damaged := make(t, rd)
		packtest.Some(t, rd, ids, damaged...)
		r := check(t, rd)
		if len(r.Problems) != 10 || r.Found() < 30 {
			t.Errorf("%s: %d problems shown, %d found", name, len(r.Problems), r.Found())
		}
	}
}

// during calls f once when Check reaches the first step whose name starts with at.
func during(t *testing.T, at string, f func()) {
	was := step
	t.Cleanup(func() { step = was })
	step = func(name string) {
		if f != nil && strings.HasPrefix(name, at) {
			g := f
			f = nil
			g()
		}
	}
}

// Other commands may run next to fsck. What they move or add is not damage.
func TestCheckNextToOtherCommands(t *testing.T) {
	for _, at := range []string{"listed", "checked", "read"} {
		_, rd := healthy(t)
		want := fmt.Sprintf("%+v", check(t, rd))
		path := packtest.All(t, rd)
		// As "joat repack" does: a new pack with everything, then the old one goes.
		during(t, at, func() {
			if _, err := store.WriteObject(rd, store.KindBlob, []byte("one more")); err != nil {
				t.Fatal(err)
			}
			if next := packtest.All(t, rd); next == path {
				t.Fatal("the same pack")
			}
			if err := errors.Join(os.Chmod(path, 0o644), os.Remove(path)); err != nil {
				t.Fatal(err)
			}
		})
		if got := fmt.Sprintf("%+v", check(t, rd)); got != want {
			t.Errorf("a pack replaced when %s:\n%s\nwant %s", at, got, want)
		}
	}
	t.Run("next to a junk pack", func(t *testing.T) {
		_, rd := healthy(t)
		junk := filepath.Join(rd, store.PacksDir, store.PackName(strings.Repeat("0", 64)))
		if err := errors.Join(os.Mkdir(filepath.Dir(junk), 0o755), os.WriteFile(junk, []byte("junk"), 0o644)); err != nil {
			t.Fatal(err)
		}
		during(t, "listed", func() { packtest.All(t, rd) })
		only(t, "junk", check(t, rd), 0, "too short")
	})
	t.Run("a pack replaced after a junk pack was read", func(t *testing.T) {
		_, rd := healthy(t)
		path := packtest.All(t, rd)
		junk := store.PackName(strings.Repeat("0", 64)) // read before the other one
		if err := os.WriteFile(filepath.Join(filepath.Dir(path), junk), []byte("junk"), 0o644); err != nil {
			t.Fatal(err)
		}
		during(t, "checked "+junk, func() {
			if _, err := store.WriteObject(rd, store.KindBlob, []byte("one more")); err != nil {
				t.Fatal(err)
			}
			packtest.All(t, rd)
			if err := errors.Join(os.Chmod(path, 0o644), os.Remove(path)); err != nil {
				t.Fatal(err)
			}
		})
		only(t, "junk", check(t, rd), 0, "too short")
	})
	t.Run("loose objects move into a pack", func(t *testing.T) {
		_, rd := healthy(t)
		want := fmt.Sprintf("%+v", check(t, rd))
		during(t, "listed", func() { packtest.All(t, rd) })
		if got := fmt.Sprintf("%+v", check(t, rd)); got != want {
			t.Errorf("got %s\nwant %s", got, want)
		}
	})
	t.Run("a damaged object while others move", func(t *testing.T) {
		_, rd := healthy(t)
		// Large, so that its kind can be read although its end is damaged.
		bad, err := store.WriteObject(rd, store.KindBlob, []byte(strings.Repeat("some text ", 10_000)))
		if err != nil {
			t.Fatal(err)
		}
		list, err := store.List(rd)
		if err != nil {
			t.Fatal(err)
		}
		var others []string
		for _, id := range list.IDs {
			if id != bad {
				others = append(others, id)
			}
		}
		change(t, objectFile(rd, bad), func(b []byte) []byte { b[len(b)-1] ^= 1; return b })
		during(t, "listed", func() { packtest.Some(t, rd, others) })
		r := check(t, rd)
		if r.Damaged != 1 {
			t.Errorf("%+v", r)
		}
		for _, p := range r.Problems {
			if strings.Contains(p, "another copy") {
				t.Error(p)
			}
		}
	})
	t.Run("a pack without any trace is told", func(t *testing.T) {
		_, rd := healthy(t)
		n := check(t, rd).Objects()
		path := packtest.All(t, rd)
		during(t, "listed", func() {
			if err := errors.Join(os.Chmod(path, 0o644), os.Remove(path)); err != nil {
				t.Fatal(err)
			}
		})
		r := check(t, rd)
		wantProblem(t, r, "object not found")
		if r.Damaged != n {
			t.Errorf("%+v, want %d damaged", r, n)
		}
	})
	t.Run("an object without any trace is told", func(t *testing.T) {
		_, rd := healthy(t)
		id, err := store.WriteObject(rd, store.KindBlob, []byte("nothing points at this"))
		if err != nil {
			t.Fatal(err)
		}
		during(t, "listed", func() { remove(t, rd, id) })
		only(t, "gone", check(t, rd), 1, id, "not found")
	})
}

// A broken index can have an ID twice, once for a good entry and once for a bad one. The
// second reading uses the one that was good.
func TestAnIDTwiceInAPack(t *testing.T) {
	_, rd := healthy(t)
	tree := firstOf(t, rd, store.KindTree)
	path := packtest.Some(t, rd, []string{tree, firstOf(t, rd, store.KindBlob)})
	change(t, path, func(b []byte) []byte {
		// Both rows of the index name the tree; the first one points into the middle of nowhere.
		n := 2
		ids := len(b) - 36 - n*8 - n*32
		raw, err := hex.DecodeString(tree)
		if err != nil {
			t.Fatal(err)
		}
		at := binary.BigEndian.Uint64(b[ids+n*32:])
		if !bytes.Equal(b[ids:ids+32], raw) {
			at = binary.BigEndian.Uint64(b[ids+n*32+8:])
		}
		copy(b[ids:], raw)
		copy(b[ids+32:], raw)
		binary.BigEndian.PutUint64(b[ids+n*32:], at+1)
		binary.BigEndian.PutUint64(b[ids+n*32+8:], at)
		for i := range 256 { // the fan-out: both have its first byte
			v := uint32(0)
			if i >= int(raw[0]) {
				v = 2
			}
			binary.BigEndian.PutUint32(b[ids-1024+i*4:], v)
		}
		return b
	})
	r := check(t, rd)
	for _, p := range r.Problems {
		if strings.HasPrefix(p, "tree "+tree) {
			t.Error(p)
		}
	}
	if r.Trees != 3 {
		t.Errorf("%+v", r)
	}
}

// Pointers that are not kept are read again, with the same result.
func TestFewPointersInMemory(t *testing.T) {
	_, rd := healthy(t)
	if _, err := store.WriteObject(rd, store.KindBlob, []byte("unreachable")); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%+v", check(t, rd))
	was := maxChildren
	defer func() { maxChildren = was }()
	for _, n := range []int{0, 1, 3} {
		maxChildren = n
		if got := fmt.Sprintf("%+v", check(t, rd)); got != want {
			t.Errorf("%d kept: %s\nwant %s", n, got, want)
		}
	}
}

// A pack that takes too much work is one problem. What is only in there is not looked up again,
// object by object, because that would be the same work without a limit.
func TestAPackThatIsTooMuchWork(t *testing.T) {
	_, rd := healthy(t)
	was := check(t, rd)
	const n = 3000
	large, err := store.WriteObject(rd, store.KindBlob, make([]byte, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	path := packtest.Some(t, rd, []string{large})
	// The same entry again and again: n IDs, all at the same place.
	change(t, path, func(b []byte) []byte {
		out := bytes.Clone(b[:len(b)-36-40-1024])
		out = append(out, make([]byte, n*11)...) // the least that n entries need
		for i := range 256 {
			out = binary.BigEndian.AppendUint32(out, uint32(min(n, (i+1)*256)))
		}
		for i := range n {
			id := make([]byte, 32)
			binary.BigEndian.PutUint16(id, uint16(i))
			out = append(out, id...)
		}
		for range n {
			out = binary.BigEndian.AppendUint64(out, 12)
		}
		out = binary.BigEndian.AppendUint32(out, n)
		return append(out, make([]byte, 32)...)
	})
	gone, err := store.WriteObject(rd, store.KindBlob, []byte("gone soon"))
	if err != nil {
		t.Fatal(err)
	}
	during(t, "listed", func() { remove(t, rd, gone) })
	r := check(t, rd)
	wantProblem(t, r, filepath.Base(path))
	if r.Damaged != n+1 || r.Commits != was.Commits || r.Trees != was.Trees || r.Blobs != was.Blobs {
		t.Errorf("%d damaged, %d commits, %d trees, %d blobs", r.Damaged, r.Commits, r.Trees, r.Blobs)
	}
	for _, p := range r.Problems {
		if strings.Contains(p, gone) {
			t.Errorf("looked up although a pack was too much work: %s", p)
		}
	}
}

// An object that was good a moment ago cannot be read for the last pass.
func TestDamageBeforeTheLastPass(t *testing.T) {
	_, rd := healthy(t)
	was := maxChildren
	maxChildren = 0
	defer func() { maxChildren = was }()
	id := firstOf(t, rd, store.KindCommit)
	during(t, "decoded", func() {
		change(t, objectFile(rd, id), func(b []byte) []byte { b[len(b)-1] ^= 1; return b })
	})
	wantProblem(t, check(t, rd), "commit "+id)
}
