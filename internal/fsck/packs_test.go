package fsck

import (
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
