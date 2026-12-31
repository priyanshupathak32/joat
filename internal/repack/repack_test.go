package repack

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/crashtest"
	"github.com/priyanshupathak32/joat/internal/pack"
	"github.com/priyanshupathak32/joat/internal/packtest"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// objects maps the ID of each object of a test repository to its content.
type objects map[string]string

func (o objects) add(t *testing.T, dir string, texts ...string) (ids []string) {
	t.Helper()
	for _, text := range texts {
		id, err := store.WriteBlob(dir, []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		o[id] = text
		ids = append(ids, id)
	}
	return ids
}

// check fails unless every object can be read.
func (o objects) check(t *testing.T, dir, when string) {
	t.Helper()
	for id, text := range o {
		if b, err := store.ReadBlob(dir, id); err != nil || string(b) != text {
			t.Errorf("%s: object %q is lost: %q, %v", when, text, b, err)
		}
	}
}

func loosePath(dir, id string) string { return filepath.Join(dir, "objects", id[:2], id[2:]) }

// files lists the packs folder and the loose objects.
func files(t *testing.T, dir string) (packs, loose []string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, store.PacksDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	for _, e := range entries {
		packs = append(packs, e.Name())
	}
	loose, _, err = store.Loose(dir)
	if err != nil {
		t.Fatal(err)
	}
	return packs, loose
}

// tidy fails unless everything is in one intact pack.
func tidy(t *testing.T, dir, when string, o objects) {
	t.Helper()
	packs, loose := files(t, dir)
	if len(packs) != 1 || len(loose) != 0 {
		t.Errorf("%s: packs %v, loose %v", when, packs, loose)
		return
	}
	info, err := store.CheckPack(dir, packs[0], true)
	if err != nil || store.PackName(info.Checksum) != packs[0] || len(info.IDs) != len(o) {
		t.Errorf("%s: the pack: %d objects of %d, %v", when, len(info.IDs), len(o), err)
	}
	o.check(t, dir, when)
}

// overwrite changes a read-only file.
func overwrite(t *testing.T, path string, change func([]byte) []byte) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err == nil {
		err = errors.Join(os.Chmod(path, 0o644), os.WriteFile(path, change(b), 0o644))
	}
	if err != nil {
		t.Fatal(err)
	}
}

func junk([]byte) []byte { return []byte("junk") }

// states are repositories without lost objects. Whatever is in them, a run must end with one
// pack, and must be able to end anywhere before that.
var states = map[string]func(t *testing.T, dir string, o objects){
	"only loose": func(t *testing.T, dir string, o objects) {
		o.add(t, dir, "a", "b", "", strings.Repeat("long ", 10_000))
	},
	"packs, loose objects and duplicates": func(t *testing.T, dir string, o objects) {
		ids := o.add(t, dir, "a", "b")
		packtest.All(t, dir)
		c := o.add(t, dir, "c")
		packtest.Some(t, dir, append(c, ids[0]))
		o.add(t, dir, "d")
		copyLoose(t, dir, "b")
	},
	// A run that ended after its new pack had its name.
	"the new pack exists": func(t *testing.T, dir string, o objects) {
		o.add(t, dir, "a", "b")
		packtest.All(t, dir)
		o.add(t, dir, "c", "d")
		ids := o.add(t, t.TempDir(), "a")
		runPack(t, dir)
		packtest.Some(t, dir, ids)
		copyLoose(t, dir, "c", "d")
	},
	// The same objects as in a pack that is damaged by now, and a repaired loose copy.
	"the new pack exists and is damaged": func(t *testing.T, dir string, o objects) {
		o.add(t, dir, "a", "b", strings.Repeat("c", 100))
		path := runPack(t, dir)
		overwrite(t, path, func(b []byte) []byte { b[17] ^= 0xff; return b }) // in the first entry
		for _, text := range o {
			o.add(t, dir, text)
		}
		if _, loose := files(t, dir); len(loose) != 1 {
			t.Fatalf("one object is damaged, but %d were stored again", len(loose))
		}
	},
	"one pack of the older format": func(t *testing.T, dir string, o objects) {
		o.add(t, dir, "a", "b")
		oldFormat(t, packtest.All(t, dir))
	},
	"versions of a file": func(t *testing.T, dir string, o objects) {
		o.add(t, dir, versions(5)...)
		packtest.All(t, dir)
		o.add(t, dir, versions(8)[5:]...)
	},
	"a damaged loose copy of a packed object": func(t *testing.T, dir string, o objects) {
		id := o.add(t, dir, "a", "b")[0]
		packtest.All(t, dir)
		copyLoose(t, dir, "a")
		overwrite(t, loosePath(dir, id), junk)
	},
}

// runPack is Run, and returns the path of the pack.
func runPack(t *testing.T, dir string) string {
	t.Helper()
	res, err := Run(dir)
	if err != nil || res.Pack == "" {
		t.Fatalf("%+v, %v", res, err)
	}
	return filepath.Join(dir, store.PacksDir, res.Pack)
}

// oldFormat gives a pack without deltas version 1 of the format, and its new name.
func oldFormat(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b[11] = 1 // after the magic: a number of 4 bytes
	sum := sha256.Sum256(b[:len(b)-32])
	copy(b[len(b)-32:], sum[:])
	name := filepath.Join(filepath.Dir(path), store.PackName(hex.EncodeToString(sum[:])))
	if err := errors.Join(os.Chmod(path, 0o644), os.Remove(path), os.WriteFile(name, b, 0o444)); err != nil {
		t.Fatal(err)
	}
}

// versions returns n texts of 100 lines that differ in one line each.
func versions(n int) (out []string) {
	for i := range n {
		var sb strings.Builder
		for line := range 100 {
			if line == i {
				line = 1000
			}
			fmt.Fprintf(&sb, "%x\n", sha256.Sum256(fmt.Appendf(nil, "%d", line)))
		}
		out = append(out, sb.String())
	}
	return out
}

// copyLoose makes loose files of objects that are packed already.
func copyLoose(t *testing.T, dir string, texts ...string) {
	t.Helper()
	other := t.TempDir()
	for _, text := range texts {
		id := objects{}.add(t, other, text)[0]
		b, err := os.ReadFile(loosePath(other, id))
		if err != nil {
			t.Fatal(err)
		}
		to := loosePath(dir, id)
		os.Remove(to)
		if err := errors.Join(os.MkdirAll(filepath.Dir(to), 0o755), os.WriteFile(to, b, 0o444)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEverythingEndsInOnePack(t *testing.T) {
	for name, build := range states {
		dir, o := t.TempDir(), objects{}
		build(t, dir, o)
		_, loose := files(t, dir)
		res, err := Run(dir)
		if err != nil || len(res.Unreadable)+len(res.Kept) != 0 || res.Objects != len(o) || res.Loose != len(loose) {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
		tidy(t, dir, name, o)

		path := filepath.Join(dir, store.PacksDir, res.Pack)
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if before.Mode().Perm()&0o222 != 0 {
			t.Errorf("%s: the pack is writable: %v", name, before.Mode())
		}
		if again, err := Run(dir); err != nil || again.Pack != "" {
			t.Errorf("%s: second run: %+v, %v", name, again, err)
		}
		if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
			t.Errorf("%s: the second run wrote the pack again: %v", name, err)
		}
	}
}

// The process ends before each change to the disk. Every object can still be read, and the next
// run finishes, also if that one ends early too.
func TestRunThatEndsAnywhere(t *testing.T) {
	for name, build := range states {
		for n := 1; ; n++ {
			dir, o := t.TempDir(), objects{}
			build(t, dir, o)
			run := func() error { _, err := Run(dir); return err }
			crashed, err := crashtest.At(&BeforeChange, n, run)
			if !crashed {
				if err != nil || n < 4 {
					t.Errorf("%s: finished after %d changes: %v", name, n-1, err)
				}
				break
			}
			o.check(t, dir, fmt.Sprintf("%s, ended before change %d", name, n))
			crashtest.At(&BeforeChange, 3, run)
			o.check(t, dir, fmt.Sprintf("%s, ended before change %d, then again", name, n))
			if err := run(); err != nil {
				t.Errorf("%s, ended before change %d: the next run: %v", name, n, err)
			}
			tidy(t, dir, fmt.Sprintf("%s, ended before change %d, next run", name, n), o)
		}
	}
}

// Versions of a file are neighbours although other files have the same size, because the trees
// know their name.
func TestOrder(t *testing.T) {
	dir := t.TempDir()
	put := func(kind string, body []byte) string {
		id, err := store.WriteObject(dir, kind, body)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	var want, all []string
	files := map[string][]string{}
	for v := range 3 {
		var entries []tree.Entry
		for _, name := range []string{"a", "b", "c"} {
			// All names have the same sizes; a later version is shorter.
			id := put(store.KindBlob, []byte(name+strings.Repeat("!", 3-v)))
			files[name] = append(files[name], id)
			entries = append(entries, tree.Entry{Mode: "100644", ID: id, Name: name})
		}
		id, err := tree.Write(dir, entries)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, id)
	}
	for _, name := range []string{"a", "b", "c"} {
		want = append(want, files[name]...)
	}
	all = append(all, want...)
	bad := put(store.KindBlob, []byte("bad"))
	overwrite(t, loosePath(dir, bad), junk)
	all = append(all, bad, put(store.KindTree, []byte("no tree")))
	slices.Sort(all)
	got := order(dir, all)
	if len(got) != len(all) || got[0] != bad || !slices.Equal(got[1:10], want) {
		t.Fatalf("order %v\nwant %v", got, want)
	}
	slices.Sort(got)
	if !slices.Equal(got, all) {
		t.Errorf("not the same IDs: %v", got)
	}
}

// Several files change in every version, so by ID the versions of one file are far apart. Only
// the order by name brings them together.
func TestManyFilesInManyVersions(t *testing.T) {
	size := func(versions int) int64 {
		dir := t.TempDir()
		for v := range versions {
			var entries []tree.Entry
			for file := range 30 {
				noise := make([]byte, 2000)
				rand.New(rand.NewSource(int64(file))).Read(noise)
				noise[v] ^= 0xff
				id, err := store.WriteObject(dir, store.KindBlob, noise)
				if err != nil {
					t.Fatal(err)
				}
				entries = append(entries, tree.Entry{Mode: tree.ModeFile, ID: id, Name: fmt.Sprintf("f%02d", file)})
			}
			if _, err := tree.Write(dir, entries); err != nil {
				t.Fatal(err)
			}
		}
		fi, err := os.Stat(runPack(t, dir))
		if err != nil {
			t.Fatal(err)
		}
		return fi.Size()
	}
	// The trees are full of new IDs, some 2 KB in each version, and cannot get much smaller.
	if one, ten := size(1), size(10); ten > 2*one {
		t.Errorf("10 versions take %d bytes, one takes %d", ten, one)
	}
}

// Large trees are read one after the other and not kept, nor are the IDs they name.
func TestOrderKeepsNoTrees(t *testing.T) {
	dir := t.TempDir()
	const trees, lines = 60, 5_000 // 25 MB
	var ids []string
	for v := range trees {
		some, err := store.WriteObject(dir, store.KindBlob, fmt.Appendf(nil, "blob %d", v))
		if err != nil {
			t.Fatal(err)
		}
		var body strings.Builder
		for i := range lines {
			id := fmt.Sprintf("%064d", v*lines+i) // not in the repository
			if i == v {
				id = some
			}
			fmt.Fprintf(&body, "%s %s file%06d\n", tree.ModeFile, id, i)
		}
		id, err := store.WriteObject(dir, store.KindTree, []byte(body.String()))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, some, id)
	}
	slices.Sort(ids)
	live := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	before := live()
	stop, most := make(chan bool), make(chan uint64)
	go func() {
		highest := uint64(0)
		for {
			select {
			case <-stop:
				most <- highest
				return
			case <-time.After(5 * time.Millisecond):
				highest = max(highest, live())
			}
		}
	}()
	order(dir, ids)
	close(stop)
	if used := int64(<-most) - int64(before); used > 8<<20 {
		t.Errorf("%d MB in use for 25 MB of trees", used>>20)
	}
}

func TestVersionsTakeLittleSpace(t *testing.T) {
	one, many := t.TempDir(), t.TempDir()
	objects{}.add(t, one, versions(1)...)
	o := objects{}
	o.add(t, many, versions(50)...)
	var sizes []int64
	for _, dir := range []string{one, many} {
		fi, err := os.Stat(runPack(t, dir))
		if err != nil {
			t.Fatal(err)
		}
		sizes = append(sizes, fi.Size())
	}
	tidy(t, many, "versions", o)
	if sizes[1] > 5*sizes[0] {
		t.Errorf("50 versions take %d bytes, one takes %d", sizes[1], sizes[0])
	}
}

func TestWhatIsDamagedStays(t *testing.T) {
	t.Run("a loose object", func(t *testing.T) {
		dir, o := t.TempDir(), objects{}
		o.add(t, dir, "good")
		bad := objects{}.add(t, dir, "bad")[0]
		overwrite(t, loosePath(dir, bad), junk)
		for range 2 {
			res, err := Run(dir)
			if err != nil || len(res.Unreadable) != 1 || !strings.Contains(res.Unreadable[0], bad) || res.Objects != 1 {
				t.Errorf("%+v, %v", res, err)
			}
			if b, err := os.ReadFile(loosePath(dir, bad)); err != nil || string(b) != "junk" {
				t.Errorf("the damaged file: %q, %v", b, err)
			}
			o.check(t, dir, "after the run")
		}
	})
	t.Run("the only copy is damaged in a pack", func(t *testing.T) {
		dir, o := t.TempDir(), objects{}
		o.add(t, dir, "good")
		bad := objects{}.add(t, dir, "bad")[0]
		old := packtest.All(t, dir, bad)
		o.add(t, dir, "new")
		res, err := Run(dir)
		if err != nil || len(res.Unreadable) != 1 || len(res.Kept) != 1 || !strings.Contains(res.Kept[0], "1 objects that are not in the new pack") {
			t.Errorf("%+v, %v", res, err)
		}
		if _, err := os.Stat(old); err != nil {
			t.Errorf("the pack with the damaged object: %v", err)
		}
		// Storing it again is the way out.
		o.add(t, dir, "bad")
		if _, err := Run(dir); err != nil {
			t.Fatal(err)
		}
		tidy(t, dir, "after the repair", o)
	})
	t.Run("nothing can be read", func(t *testing.T) {
		dir := t.TempDir()
		overwrite(t, loosePath(dir, objects{}.add(t, dir, "bad")[0]), junk)
		res, err := Run(dir)
		if err != nil || res.Pack != "" || len(res.Unreadable) != 1 {
			t.Errorf("%+v, %v", res, err)
		}
		if packs, loose := files(t, dir); len(packs) != 0 || len(loose) != 1 {
			t.Errorf("packs %v, loose %v", packs, loose)
		}
	})
	// The advice that a person gets for a damaged pack depends on what is safe elsewhere.
	t.Run("a pack with a wrong checksum", func(t *testing.T) {
		dir, o := t.TempDir(), objects{}
		o.add(t, dir, "a", "b")
		old := packtest.All(t, dir)
		overwrite(t, old, func(b []byte) []byte { b[len(b)-1] ^= 1; return b })
		o.add(t, dir, "new")
		res, err := Run(dir)
		if err != nil || res.Objects != 3 || len(res.Kept) != 1 || !strings.Contains(res.Kept[0], "all 2 objects in its list are in the new pack") {
			t.Fatalf("%+v, %v", res, err)
		}
		if err := os.Rename(old, filepath.Join(t.TempDir(), "old.pack")); err != nil {
			t.Fatal(err)
		}
		tidy(t, dir, "after moving it away", o)
	})
	// The end of the file was never written, as after a power failure. The count then reads 0.
	t.Run("a pack with zeros at the end", func(t *testing.T) {
		dir, o := t.TempDir(), objects{}
		o.add(t, dir, "a", "b")
		overwrite(t, packtest.All(t, dir), func(b []byte) []byte { clear(b[len(b)-100:]); return b })
		o2 := objects{}
		o2.add(t, dir, "new")
		res, err := Run(dir)
		if err != nil || len(res.Kept) != 1 || !strings.Contains(res.Kept[0], "so is its list") {
			t.Errorf("%+v, %v", res, err)
		}
		o2.check(t, dir, "after the run")
	})
	t.Run("only packs without a readable list", func(t *testing.T) {
		dir := t.TempDir()
		packs := filepath.Join(dir, store.PacksDir)
		err := os.Mkdir(packs, 0o755)
		for _, c := range []string{"0", "1"} {
			err = errors.Join(err, os.WriteFile(filepath.Join(packs, store.PackName(strings.Repeat(c, 64))), junk(nil), 0o644))
		}
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(dir)
		if err != nil || res.Pack != "" || len(res.Kept) != 2 {
			t.Errorf("%+v, %v", res, err)
		}
		if left, _ := files(t, dir); len(left) != 2 {
			t.Errorf("packs left: %v", left)
		}
	})
	t.Run("a pack that is no pack", func(t *testing.T) {
		dir, o := t.TempDir(), objects{}
		o.add(t, dir, "a")
		bad := filepath.Join(dir, store.PacksDir, store.PackName(strings.Repeat("0", 64)))
		if err := errors.Join(os.Mkdir(filepath.Dir(bad), 0o755), os.WriteFile(bad, junk(nil), 0o644)); err != nil {
			t.Fatal(err)
		}
		res, err := Run(dir)
		if err != nil || len(res.Kept) != 1 || !strings.Contains(res.Kept[0], "so is its list") {
			t.Errorf("%+v, %v", res, err)
		}
		o.check(t, dir, "after the run")
	})
	t.Run("a pack with a wrong index", func(t *testing.T) {
		dir, o := t.TempDir(), objects{}
		o.add(t, dir, "a", "b", "c")
		old := packtest.All(t, dir)
		// The count and the size still fit, but the first ID is another one now.
		overwrite(t, old, func(b []byte) []byte { b[len(b)-36-3*40] ^= 1; return b })
		o2 := objects{}
		o2.add(t, dir, "new")
		res, err := Run(dir)
		if err != nil || len(res.Kept) != 1 || !strings.Contains(res.Kept[0], "1 of the 3 objects in its list have no good copy in a new pack") {
			t.Errorf("%+v, %v", res, err)
		}
		if _, err := os.Stat(old); err != nil {
			t.Errorf("the damaged pack: %v", err)
		}
		o2.check(t, dir, "after the run")
	})
}

// A good pack under the name of the new one is not what the name says. It may hold objects that
// are nowhere else.
func TestAMisnamedPackIsNotReplaced(t *testing.T) {
	probe := t.TempDir()
	objects{}.add(t, probe, "x", "y")
	res, err := Run(probe)
	if err != nil {
		t.Fatal(err)
	}

	dir, o := t.TempDir(), objects{}
	hidden := objects{}
	hidden.add(t, dir, "only here")
	other := packtest.All(t, dir)
	b, err := os.ReadFile(other)
	if err != nil {
		t.Fatal(err)
	}
	// Its list cannot be read while the run makes its own, so the new pack does not have it.
	o.add(t, dir, "x", "y")
	name := filepath.Join(filepath.Dir(other), res.Pack)
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	n := 0
	old := BeforeChange
	defer func() { BeforeChange = old }()
	BeforeChange = func() {
		if n++; n == 2 { // the objects are listed, and the temp file comes next
			if err := os.WriteFile(name, b, 0o644); err != nil {
				t.Error(err)
			}
		}
	}
	if _, err := Run(dir); !errors.Is(err, ErrMisnamed) || !strings.Contains(err.Error(), filepath.Base(other)) {
		t.Fatalf("err = %v, want ErrMisnamed and the right name", err)
	}
	if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, b) {
		t.Errorf("the misnamed pack changed: %v", err)
	}
	o.check(t, dir, "after the refusal")
	if packs, _ := files(t, dir); len(packs) != 1 {
		t.Errorf("a temp file was left: %v", packs)
	}
	// The advice works.
	BeforeChange = old
	if err := os.Rename(name, other); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(dir); err != nil {
		t.Fatal(err)
	}
	for id, text := range hidden {
		o[id] = text
	}
	tidy(t, dir, "after the advice", o)
}

// Something that readers do not take for a pack has the name of the new one. Taking it for the
// pack would delete the loose files, and then nothing could be read.
func TestTheNameIsTakenByNoPack(t *testing.T) {
	for _, kind := range []string{"link", "link inside", "folder", "other letter case"} {
		dir, o := t.TempDir(), objects{}
		o.add(t, dir, "a", "b")
		full := crashtest.Clone(t, dir)
		res, err := Run(full)
		if err != nil {
			t.Fatal(err)
		}
		real := filepath.Join(full, store.PacksDir, res.Pack)
		packs := filepath.Join(dir, store.PacksDir)
		name := filepath.Join(packs, res.Pack)
		b, err := os.ReadFile(real)
		if err == nil {
			err = os.Mkdir(packs, 0o755)
		}
		if err != nil {
			t.Fatal(err)
		}
		switch kind {
		case "link":
			err = os.Symlink(real, name)
		case "link inside":
			inside := filepath.Join(packs, store.PackName(strings.Repeat("1", 64)))
			err = errors.Join(os.WriteFile(inside, b, 0o444), os.Symlink(inside, name))
		case "folder":
			err = os.Mkdir(name, 0o755)
		case "other letter case":
			err = os.WriteFile(filepath.Join(packs, strings.ToUpper(res.Pack[:5])+res.Pack[5:]), b, 0o444)
		}
		if err != nil {
			t.Logf("%s: cannot be made here: %v", kind, err)
			continue
		}
		_, err = Run(dir)
		o.check(t, dir, kind)
		if kind == "other letter case" && err == nil {
			continue // here it is simply another file
		}
		if !errors.Is(err, ErrNotAPack) {
			t.Errorf("%s: err = %v, want ErrNotAPack", kind, err)
		}
		if _, loose := files(t, dir); len(loose) != 2 {
			t.Errorf("%s: %d loose objects left, want 2", kind, len(loose))
		}
	}
}

// The disk does not give back what was written: nothing may be deleted.
func TestTheNewPackIsReadBack(t *testing.T) {
	defer func() { written = func(string) {} }()
	for name, damage := range map[string]func(t *testing.T, path string){
		"a changed byte": func(t *testing.T, path string) {
			overwrite(t, path, func(b []byte) []byte { b[17] ^= 0xff; return b })
		},
		"cut short": func(t *testing.T, path string) {
			overwrite(t, path, func(b []byte) []byte { return b[:len(b)/2] })
		},
		// The frame is right, only the object is not what its ID says.
		"another content": func(t *testing.T, path string) {
			other := t.TempDir()
			id := objects{}.add(t, other, "a")[0]
			b, err := os.ReadFile(packtest.All(t, other, id))
			if err != nil {
				t.Fatal(err)
			}
			overwrite(t, path, func([]byte) []byte { return b })
		},
	} {
		dir, o := t.TempDir(), objects{}
		o.add(t, dir, "a")
		written = func(path string) { damage(t, path) }
		if _, err := Run(dir); !errors.Is(err, store.ErrCorrupt) {
			t.Errorf("%s: err = %v", name, err)
		}
		if packs, loose := files(t, dir); len(packs) != 0 || len(loose) != 1 {
			t.Errorf("%s: packs %v, loose %v", name, packs, loose)
		}
	}
}

// Writing fails half way, as on a full disk: no half pack stays, or the disk would stay full.
func TestAFailedWriteLeavesNothing(t *testing.T) {
	dir, o := t.TempDir(), objects{}
	o.add(t, dir, "a", "b", "c")
	oldMax, oldHook := pack.MaxObjects, BeforeChange
	defer func() { pack.MaxObjects, BeforeChange = oldMax, oldHook }()
	BeforeChange = func() { pack.MaxObjects = 2 } // after the count was checked, so Add fails
	if _, err := Run(dir); err == nil {
		t.Error("no error")
	}
	if packs, loose := files(t, dir); len(packs) != 0 || len(loose) != 3 {
		t.Errorf("packs %v, loose %v", packs, loose)
	}
}

func TestLeftoverFiles(t *testing.T) {
	dir, o := t.TempDir(), objects{}
	o.add(t, dir, "a")
	Run(dir)
	packs := filepath.Join(dir, store.PacksDir)
	for _, name := range []string{"tmp-123", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(packs, name), []byte("half a pack"), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := Run(dir); err != nil || res.Pack != "" {
		t.Errorf("%+v, %v", res, err)
	}
	if names, _ := files(t, dir); len(names) != 2 || !slices.Contains(names, "notes.txt") {
		t.Errorf("packs = %v, want the pack and notes.txt", names)
	}
}

func TestNothingToPack(t *testing.T) {
	dir := t.TempDir()
	if res, err := Run(dir); err != nil || res.Pack != "" {
		t.Errorf("%+v, %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, store.PacksDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an empty repository got a packs folder: %v", err)
	}
}

func TestTooManyObjectsForOnePack(t *testing.T) {
	old := pack.MaxObjects
	defer func() { pack.MaxObjects = old }()
	pack.MaxObjects = 2
	dir, o := t.TempDir(), objects{}
	o.add(t, dir, "a", "b", "c")
	if _, err := Run(dir); err == nil || !strings.Contains(err.Error(), "3 objects") {
		t.Errorf("err = %v", err)
	}
	if packs, loose := files(t, dir); len(packs) != 0 || len(loose) != 3 {
		t.Errorf("packs %v, loose %v", packs, loose)
	}
}

// Another program has files open. Windows refuses to delete them: they stay, are named, and the
// next run deletes them. Other systems do not care.
func TestFilesHeldOpen(t *testing.T) {
	dir, o := t.TempDir(), objects{}
	o.add(t, dir, "packed")
	old := packtest.All(t, dir)
	id := o.add(t, dir, "loose")[0]
	var open []*os.File
	for _, path := range []string{old, loosePath(dir, id)} {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, f)
	}
	res, err := Run(dir)
	if err != nil {
		t.Errorf("err = %v", err)
	}
	want := 0
	if runtime.GOOS == "windows" {
		want = 2
	}
	if len(res.Kept) != want {
		t.Errorf("kept = %q, want %d", res.Kept, want)
	}
	o.check(t, dir, "while the files are open")
	for _, f := range open {
		f.Close()
	}
	if _, err := Run(dir); err != nil {
		t.Fatal(err)
	}
	tidy(t, dir, "after they were closed", o)
}
