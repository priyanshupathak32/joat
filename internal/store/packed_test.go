package store_test

import (
	"bytes"
	"compress/zlib"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/packtest"
	"github.com/priyanshupathak32/joat/internal/store"
)

func write(t *testing.T, dir, kind, text string) string {
	t.Helper()
	id, err := store.WriteObject(dir, kind, []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func loose(dir, id string) string { return filepath.Join(dir, "objects", id[:2], id[2:]) }

func isLoose(dir, id string) bool {
	_, err := os.Stat(loose(dir, id))
	return err == nil
}

func breakLoose(t *testing.T, dir, id string) {
	t.Helper()
	os.Chmod(loose(dir, id), 0o644)
	if err := os.WriteFile(loose(dir, id), []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
}

const absent = "00000000000000000000000000000000000000000000000000000000000000aa"

func TestPackedObjectsReadLikeLooseOnes(t *testing.T) {
	dir := t.TempDir()
	ids := map[string]string{}
	for _, kind := range []string{store.KindBlob, store.KindTree, store.KindCommit} {
		ids[kind] = write(t, dir, kind, "text of a "+kind)
	}
	packtest.All(t, dir)
	other := write(t, dir, store.KindBlob, "a loose one")
	packtest.Some(t, dir, []string{other}) // a second pack
	still := write(t, dir, store.KindBlob, "still loose")

	for kind, id := range ids {
		if isLoose(dir, id) {
			t.Fatal("not packed")
		}
		if got, err := store.KindOf(dir, id); err != nil || got != kind {
			t.Errorf("KindOf = %q, %v", got, err)
		}
		if got, err := store.ReadObject(dir, kind, id); err != nil || string(got) != "text of a "+kind {
			t.Errorf("ReadObject(%s) = %q, %v", kind, got, err)
		}
		if ok, err := store.Exists(dir, id); err != nil || !ok {
			t.Errorf("Exists = %v, %v", ok, err)
		}
		if write(t, dir, kind, "text of a "+kind); isLoose(dir, id) {
			t.Error("writing a packed object again made a loose copy")
		}
	}
	if _, err := store.ReadBlob(dir, ids[store.KindTree]); !errors.Is(err, store.ErrWrongType) {
		t.Errorf("a packed tree as a blob: %v", err)
	}
	if _, err := store.ReadBlobUpTo(dir, other, 3); !errors.Is(err, store.ErrTooLarge) {
		t.Errorf("a packed blob over the limit of the caller: %v", err)
	}
	if got, err := store.ReadBlobUpTo(dir, other, 11); err != nil || string(got) != "a loose one" {
		t.Errorf("a packed blob within the limit: %q, %v", got, err)
	}
	_, kerr := store.KindOf(dir, absent)
	_, rerr := store.ReadBlob(dir, absent)
	if ok, err := store.Exists(dir, absent); ok || err != nil || !errors.Is(kerr, store.ErrNotFound) || !errors.Is(rerr, store.ErrNotFound) {
		t.Errorf("an object that is not there: %v %v %v %v", ok, err, kerr, rerr)
	}
	want := slices.Sorted(slices.Values([]string{ids["blob"], ids["tree"], ids["commit"], other, still}))
	if l, err := store.List(dir); err != nil || !slices.Equal(l.IDs, want) || len(l.Strays)+len(l.Packs) != 0 {
		t.Errorf("List = %+v, %v", l, err)
	}
}

func TestAGoodCopyIsUsedWhereverItIs(t *testing.T) {
	const text = "the content"
	for name, tc := range map[string]struct {
		looseCopy   string // "", "good" or "bad"
		packs       []bool // one pack each: is its copy good?
		good, loose bool   // is there a good copy, and if not, does the error blame a loose file?
	}{
		"loose bad, packed good":    {"bad", []bool{true}, true, false},
		"loose good, packed bad":    {"good", []bool{false}, true, false},
		"one pack bad, one good":    {"", []bool{false, true}, true, false},
		"only packed, bad":          {"", []bool{false}, false, false},
		"loose bad, packed bad":     {"bad", []bool{false}, false, true},
		"loose bad, nothing packed": {"bad", nil, false, true},
	} {
		dir := t.TempDir()
		id := write(t, dir, store.KindBlob, text)
		file, err := os.ReadFile(loose(dir, id))
		if err != nil {
			t.Fatal(err)
		}
		for i, good := range tc.packs {
			if err := os.WriteFile(loose(dir, id), file, 0o644); err != nil && !os.IsPermission(err) {
				t.Fatal(err)
			}
			// Another object, so that the packs have different names.
			extra := write(t, dir, store.KindBlob, strings.Repeat("x", i+1))
			if good {
				packtest.Some(t, dir, []string{id, extra})
			} else {
				packtest.Some(t, dir, []string{id, extra}, id)
			}
		}
		os.Remove(loose(dir, id))
		if tc.looseCopy != "" {
			if err := os.WriteFile(loose(dir, id), file, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if tc.looseCopy == "bad" {
			breakLoose(t, dir, id)
		}

		got, err := store.ReadBlob(dir, id)
		kind, kerr := store.KindOf(dir, id)
		if tc.good {
			if err != nil || string(got) != text || kerr != nil || kind != store.KindBlob {
				t.Errorf("%s: %q, %v; %q, %v", name, got, err, kind, kerr)
			}
			continue
		}
		if !errors.Is(err, store.ErrCorrupt) || !errors.Is(kerr, store.ErrCorrupt) || store.LooseDamaged(err) != tc.loose {
			t.Errorf("%s: %v (loose: %v); %v", name, err, store.LooseDamaged(err), kerr)
		}
		// Writing the content again repairs it, if no damaged loose file is in the way.
		if tc.loose {
			os.Remove(loose(dir, id))
		}
		write(t, dir, store.KindBlob, text)
		if got, err := store.ReadBlob(dir, id); err != nil || string(got) != text {
			t.Errorf("%s: after writing again: %q, %v", name, got, err)
		}
	}
}

// A pack that is no pack hides nothing: what is elsewhere is found, and "not found" is never
// claimed, because the object may be in there.
func TestAnUnreadablePack(t *testing.T) {
	dir := t.TempDir()
	packed := write(t, dir, store.KindBlob, "packed")
	packtest.All(t, dir)
	bad := filepath.Join(dir, store.PacksDir, store.PackName(strings.Repeat("0", 64))) // sorts first
	if err := os.WriteFile(bad, bytes.Repeat([]byte("junk"), 1000), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := store.ReadBlob(dir, packed); err != nil || string(got) != "packed" {
		t.Errorf("an object in the good pack: %q, %v", got, err)
	}
	if _, err := store.ReadBlob(dir, absent); !errors.Is(err, store.ErrCorrupt) || errors.Is(err, store.ErrNotFound) || !strings.Contains(err.Error(), "packs/pack-0000") || !strings.Contains(err.Error(), absent) {
		t.Errorf("an object in neither: %v", err)
	}
	if ok, err := store.Exists(dir, absent); ok || err == nil {
		t.Errorf("Exists = %v, %v", ok, err)
	}
	if id := write(t, dir, store.KindBlob, "new"); !isLoose(dir, id) {
		t.Error("a new object was not stored")
	}
	l, err := store.List(dir)
	if err != nil || len(l.IDs) != 2 || len(l.Packs) != 1 || !strings.Contains(l.Packs[0].Error(), "pack-0000") {
		t.Errorf("List = %+v, %v", l, err)
	}
}

// A reader that wants only small files gets "too large" for a big one, whatever else is damaged:
// "joat diff" and "joat merge" have a way to go on after that answer, and none after "corrupt".
func TestTooLargeForTheReaderIsAnAnswer(t *testing.T) {
	for _, damage := range []string{"an unreadable pack", "a damaged loose copy", "none, loose"} {
		dir := t.TempDir()
		id := write(t, dir, store.KindBlob, "longer than ten bytes")
		switch damage {
		case "an unreadable pack":
			packtest.All(t, dir)
			bad := filepath.Join(dir, store.PacksDir, store.PackName(strings.Repeat("0", 64)))
			if err := os.WriteFile(bad, []byte("junk"), 0o644); err != nil {
				t.Fatal(err)
			}
		case "a damaged loose copy":
			packtest.All(t, dir)
			if err := os.WriteFile(loose(dir, id), []byte("junk"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.ReadBlobUpTo(dir, id, 10); !errors.Is(err, store.ErrTooLarge) || errors.Is(err, store.ErrCorrupt) {
			t.Errorf("%s: %v", damage, err)
		}
		if _, err := store.ReadBlobUpTo(dir, id, 100); err != nil {
			t.Errorf("%s, within the limit: %v", damage, err)
		}
	}
}

// A size is only a claim until the object was read: a small file whose loose copy says that it
// is large is still found in a pack.
func TestAFalseSizeDoesNotHideAGoodCopy(t *testing.T) {
	dir := t.TempDir()
	id := write(t, dir, store.KindBlob, "small")
	packtest.All(t, dir)
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write([]byte("blob 5000\x00small"))
	zw.Close()
	if err := os.WriteFile(loose(dir, id), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := store.ReadBlobUpTo(dir, id, 10); err != nil || string(b) != "small" {
		t.Errorf("%q, %v", b, err)
	}
}

// Without packs, a loose file that cannot be opened is not blamed on a pack.
func TestAnUnreadableLooseFile(t *testing.T) {
	dir := t.TempDir()
	id := write(t, dir, store.KindBlob, "x")
	os.Remove(loose(dir, id))
	if err := os.Mkdir(loose(dir, id), 0o755); err != nil { // a folder: it opens, or does not, but is no object
		t.Fatal(err)
	}
	_, err := store.ReadBlob(dir, id)
	if err == nil || strings.Contains(err.Error(), "a pack cannot") || !store.LooseDamaged(err) {
		t.Errorf("err = %v", err)
	}
}

func TestWhatCountsAsAPack(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, store.KindBlob, "x")
	path := packtest.All(t, dir)
	packs := filepath.Dir(path)
	for _, name := range []string{"tmp-1", "pack-1.pack", "README", store.PackName(strings.Repeat("A", 64))} {
		if err := os.WriteFile(filepath.Join(packs, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(packs, store.PackName(strings.Repeat("1", 64))), 0o755); err != nil {
		t.Fatal(err)
	}
	// A link that leads nowhere would otherwise make every lookup start again.
	if err := os.Symlink("nowhere", filepath.Join(packs, store.PackName(strings.Repeat("2", 64)))); err != nil {
		t.Logf("no symbolic links here: %v", err)
	}
	if names, err := store.Packs(dir); err != nil || !slices.Equal(names, []string{filepath.Base(path)}) {
		t.Errorf("Packs = %v, %v", names, err)
	}
	if _, err := store.ReadBlob(dir, absent); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// "joat repack" runs beside a lookup: the packs that were listed go away, and the object is in
// a new one.
func TestPacksThatChangeDuringALookup(t *testing.T) {
	for name, read := range map[string]func(dir, id string) error{
		"ReadBlob": func(dir, id string) error { _, err := store.ReadBlob(dir, id); return err },
		"KindOf":   func(dir, id string) error { _, err := store.KindOf(dir, id); return err },
		"Exists": func(dir, id string) error {
			ok, err := store.Exists(dir, id)
			if err == nil && !ok {
				err = store.ErrNotFound
			}
			return err
		},
		"List": func(dir, id string) error {
			l, err := store.List(dir)
			if err == nil && (!slices.Contains(l.IDs, id) || len(l.Packs) > 0) {
				err = store.ErrNotFound
			}
			return err
		},
	} {
		dir := t.TempDir()
		id := write(t, dir, store.KindBlob, "moving")
		old := packtest.All(t, dir)
		n := 0
		move := func(every bool) func() {
			return func() {
				if n++; n > 1 && !every {
					return
				}
				b, err := os.ReadFile(old)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(old); err != nil {
					t.Fatal(err)
				}
				// The name is not the checksum here; a lookup does not check that.
				old = filepath.Join(filepath.Dir(old), store.PackName(strings.Repeat("0", 62)+string("0123456789abcdef"[n/16])+string("0123456789abcdef"[n%16])))
				if err := os.WriteFile(old, b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		*store.AfterListing = move(false)
		err := read(dir, id)
		if err != nil || n != 2 {
			t.Errorf("%s: the pack moved once: %v after %d listings", name, err, n)
		}
		n = 1
		*store.AfterListing = move(true)
		err = read(dir, id)
		*store.AfterListing = func() {}
		if !errors.Is(err, store.ErrPacksChanging) || errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: the pack moves all the time: %v", name, err)
		}
	}

	// A pack is replaced by one of the same name (repack does that with a damaged one): for a
	// moment it is not there, and the listings do not differ.
	{
		dir := t.TempDir()
		id := write(t, dir, store.KindBlob, "replaced")
		path := packtest.All(t, dir)
		n := 0
		*store.AfterListing = func() {
			if n++; n == 1 {
				if err := os.Rename(path, path+".away"); err != nil {
					t.Error(err)
				}
			}
		}
		*store.BeforeSecondListing = func() {
			if n == 1 {
				if err := os.Rename(path+".away", path); err != nil {
					t.Error(err)
				}
			}
		}
		_, err := store.ReadBlob(dir, id)
		*store.AfterListing, *store.BeforeSecondListing = func() {}, func() {}
		if err != nil {
			t.Errorf("a pack that was replaced: %v", err)
		}
	}

	// A new pack appears, but nothing listed goes away.
	dir := t.TempDir()
	other := t.TempDir()
	id := write(t, other, store.KindBlob, "late")
	late := packtest.All(t, other)
	write(t, dir, store.KindBlob, "early")
	packs := filepath.Dir(packtest.All(t, dir))
	*store.AfterListing = func() {
		b, err := os.ReadFile(late)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(packs, filepath.Base(late)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, err := store.ReadBlob(dir, id)
	*store.AfterListing = func() {}
	if err != nil {
		t.Errorf("a pack that came late: %v", err)
	}
}
