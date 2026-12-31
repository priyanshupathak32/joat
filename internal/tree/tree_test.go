package tree

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/store"
)

// ID of the blob "hello" (see package store tests).
const helloID = "8aec4e4876f854f688d0ebfc8f37598f38e5fd6903cccc850ca36591175aeb60"

// Vectors computed independently of this code, with printf and sha256sum:
//
//	empty:  printf 'tree 0\x00' | sha256sum
//	one:    printf 'tree 78\x00100644 <helloID> a.txt\n' | sha256sum
//	nested: printf 'tree <n>\x00040000 <one> d\n' | sha256sum
//
// (Use \x00, not \0: printf reads "\0100644" as an octal escape.)
const (
	emptyTreeID  = "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
	oneEntryID   = "1e7f3b7682a836bd768b43577b3ab737b7c15f27209e84dccfe9733d28d68027"
	nestedRootID = "947a5b3e529ee10c6ca6c0c856d95d60c272d4917d3aeaa755865c47af40f69d"
)

func blob(t *testing.T, repo, content string) string {
	t.Helper()
	id, err := store.WriteBlob(repo, []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func countObjects(t *testing.T, repo string) int {
	t.Helper()
	n := 0
	filepath.WalkDir(filepath.Join(repo, "objects"), func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestKnownVectors(t *testing.T) {
	repo := t.TempDir()
	blob(t, repo, "hello")

	got, err := Write(repo, nil)
	if err != nil || got != emptyTreeID {
		t.Errorf("empty tree = %s, %v; want %s", got, err, emptyTreeID)
	}
	one, err := Write(repo, []Entry{{ModeFile, helloID, "a.txt"}})
	if err != nil || one != oneEntryID {
		t.Fatalf("one-entry tree = %s, %v; want %s", one, err, oneEntryID)
	}
	root, err := Write(repo, []Entry{{ModeDir, one, "d"}})
	if err != nil || root != nestedRootID {
		t.Errorf("nested tree = %s, %v; want %s", root, err, nestedRootID)
	}
}

func TestIDDoesNotDependOnEntryOrder(t *testing.T) {
	repo := t.TempDir()
	h := blob(t, repo, "hello")
	w := blob(t, repo, "world")
	a := []Entry{{ModeFile, h, "a"}, {ModeFile, w, "b"}, {ModeFile, h, "c d"}}
	b := []Entry{a[2], a[0], a[1]}
	ida, err := Write(repo, a)
	if err != nil {
		t.Fatal(err)
	}
	idb, err := Write(repo, b)
	if err != nil || ida != idb {
		t.Errorf("ids differ: %s vs %s (%v)", ida, idb, err)
	}
	// The caller's slice is not reordered.
	if b[0].Name != "c d" {
		t.Error("Write reordered the caller's slice")
	}
}

func TestRoundTripWithAwkwardNames(t *testing.T) {
	repo := t.TempDir()
	h := blob(t, repo, "hello")
	in := []Entry{
		{ModeFile, h, "with space.txt"},
		{ModeFile, h, "ünïcode"},
		{ModeFile, h, "joat~notes.txt"}, // legal: only joat~<digits> is refused
		{ModeFile, h, "UPPER"},
		{ModeFile, h, "lower"},
	}
	id, err := Write(repo, in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Read(repo, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != len(in) {
		t.Fatalf("read %d entries, wrote %d", len(out), len(in))
	}
	for i := 1; i < len(out); i++ {
		if out[i-1].Name >= out[i].Name {
			t.Errorf("entries not sorted by raw bytes: %q before %q", out[i-1].Name, out[i].Name)
		}
	}
	if out[0].Name != "UPPER" { // 'U' (0x55) sorts before lowercase
		t.Errorf("first entry = %q, want UPPER (byte order)", out[0].Name)
	}
}

func TestEncodeRejectsBadEntries(t *testing.T) {
	good := Entry{ModeFile, helloID, "a"}
	tests := []struct {
		name string
		es   []Entry
	}{
		{"duplicate name", []Entry{good, good}},
		{"duplicate name, different kind", []Entry{good, {ModeDir, helloID, "a"}}},
		{"bad mode", []Entry{{"100755", helloID, "a"}}},
		{"short mode", []Entry{{"40000", helloID, "a"}}},
		{"short id", []Entry{{ModeFile, "abc", "a"}}},
		{"uppercase id", []Entry{{ModeFile, strings.ToUpper(helloID), "a"}}},
		{"empty name", []Entry{{ModeFile, helloID, ""}}},
		{"dot", []Entry{{ModeFile, helloID, "."}}},
		{"dotdot", []Entry{{ModeFile, helloID, ".."}}},
		{"slash", []Entry{{ModeFile, helloID, "a/b"}}},
		{"backslash", []Entry{{ModeFile, helloID, `a\b`}}},
		{"colon", []Entry{{ModeFile, helloID, "a:b"}}},
		{"newline", []Entry{{ModeFile, helloID, "a\nb"}}},
		{"carriage return", []Entry{{ModeFile, helloID, "a\rb"}}},
		{"NUL", []Entry{{ModeFile, helloID, "a\x00b"}}},
		{"trailing dot", []Entry{{ModeFile, helloID, "a."}}},
		{"trailing space", []Entry{{ModeFile, helloID, "a "}}},
		{"repository folder", []Entry{{ModeDir, helloID, ".joat"}}},
		{"repository folder, other case", []Entry{{ModeDir, helloID, ".JOAT"}}},
		{"short name of repository folder", []Entry{{ModeDir, helloID, "JOAT~1"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Encode(tt.es); err == nil {
				t.Errorf("Encode accepted %+v", tt.es)
			}
		})
	}
}

func TestDecodeRejectsCorruptBodies(t *testing.T) {
	a := "100644 " + helloID + " a\n"
	b := "100644 " + helloID + " b\n"
	tests := []struct {
		name string
		body string
	}{
		{"missing final newline", strings.TrimSuffix(a, "\n")},
		{"unsorted", b + a},
		{"duplicate", a + a},
		{"blank line", a + "\n" + b},
		{"two fields", "100644 " + helloID + "\n"},
		{"bad mode", "100755 " + helloID + " a\n"},
		{"short id", "100644 abc a\n"},
		{"uppercase id", "100644 " + strings.ToUpper(helloID) + " a\n"},
		{"bad name", "100644 " + helloID + " ..\n"},
		{"slash in name", "100644 " + helloID + " a/b\n"},
		{"carriage return", "100644 " + helloID + " a\r\n"},
		{"just a newline", "\n"},
		{"repository folder in another case", "040000 " + helloID + " .JOAT\n"},
		{"name over 1024 bytes", "100644 " + helloID + " " + strings.Repeat("n", 1025) + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Decode([]byte(tt.body))
			if !errors.Is(err, ErrCorrupt) {
				t.Errorf("Decode(%q) err = %v, want ErrCorrupt", tt.body, err)
			}
		})
	}
	if es, err := Decode(nil); err != nil || len(es) != 0 {
		t.Errorf("Decode(empty) = %v, %v; want no entries and no error", es, err)
	}
}

func TestReadChecksKindAndFormat(t *testing.T) {
	repo := t.TempDir()
	h := blob(t, repo, "hello")
	if _, err := Read(repo, h); !errors.Is(err, store.ErrWrongType) {
		t.Errorf("Read of a blob: err = %v, want ErrWrongType", err)
	}
	// An intact tree object whose body breaks the format (unsorted).
	bad := "100644 " + helloID + " b\n100644 " + helloID + " a\n"
	id, err := store.WriteObject(repo, store.KindTree, []byte(bad))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Read(repo, id); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Read of an unsorted tree: err = %v, want ErrCorrupt", err)
	}
	if _, err := Read(repo, strings.Repeat("0", 64)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Read of an absent tree: err = %v, want ErrNotFound", err)
	}
}

func TestWriteRefusesMissingChildrenAndWritesNothing(t *testing.T) {
	repo := t.TempDir()
	h := blob(t, repo, "hello")
	before := countObjects(t, repo)
	_, err := Write(repo, []Entry{{ModeFile, h, "ok"}, {ModeFile, strings.Repeat("0", 64), "gone"}})
	if err == nil || !strings.Contains(err.Error(), "not in the store") {
		t.Fatalf("err = %v, want a missing-object error", err)
	}
	if after := countObjects(t, repo); after != before {
		t.Errorf("object count %d -> %d: a tree was written despite the failure", before, after)
	}
}

func setIndex(t *testing.T, repo string, files map[string]string) *index.Index {
	t.Helper()
	ix := index.New()
	for p, content := range files {
		if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: blob(t, repo, content)}); err != nil {
			t.Fatal(err)
		}
	}
	return ix
}

// treeIDs returns every tree ID reachable from root, root included.
func treeIDs(t *testing.T, repo, root string) map[string]bool {
	t.Helper()
	seen := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		seen[id] = true
		es, err := Read(repo, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range es {
			if e.Mode == ModeDir {
				walk(e.ID)
			}
		}
	}
	walk(root)
	return seen
}

func TestBuildEmptyIndexIsTheEmptyTree(t *testing.T) {
	repo := t.TempDir()
	id, err := Build(repo, index.New())
	if err != nil || id != emptyTreeID {
		t.Errorf("Build(empty) = %s, %v; want %s", id, err, emptyTreeID)
	}
}

func TestBuildMatchesTheKnownNestedVector(t *testing.T) {
	repo := t.TempDir()
	id, err := Build(repo, setIndex(t, repo, map[string]string{"d/a.txt": "hello"}))
	if err != nil || id != nestedRootID {
		t.Errorf("Build = %s, %v; want %s", id, err, nestedRootID)
	}
}

func TestBuildNestedFolders(t *testing.T) {
	repo := t.TempDir()
	ix := setIndex(t, repo, map[string]string{
		"top.txt":     "t",
		"a/b/c.txt":   "c",
		"a/b/d.txt":   "d",
		"a/e.txt":     "e",
		"a.txt":       "sorts between a and a/ in path order",
		"x/same1.txt": "same",
	})
	root, err := Build(repo, ix)
	if err != nil {
		t.Fatal(err)
	}
	// root, a, a/b, x
	if got := len(treeIDs(t, repo, root)); got != 4 {
		t.Errorf("reachable trees = %d, want 4 (root, a, a/b, x)", got)
	}
	es, err := Read(repo, root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a", "a.txt", "top.txt", "x"}
	if len(es) != len(want) {
		t.Fatalf("root has %d entries, want %d", len(es), len(want))
	}
	for i, e := range es {
		if e.Name != want[i] {
			t.Errorf("root entry %d = %q, want %q", i, e.Name, want[i])
		}
	}
	if es[0].Mode != ModeDir || es[1].Mode != ModeFile {
		t.Errorf("modes = %s, %s; want folder then file", es[0].Mode, es[1].Mode)
	}
}

func TestIdenticalFoldersShareOneTreeAndBuildIsIdempotent(t *testing.T) {
	repo := t.TempDir()
	files := map[string]string{"one/f.txt": "same", "two/f.txt": "same", "two/g.txt": "other"}
	ix := setIndex(t, repo, files)
	first, err := Build(repo, ix)
	if err != nil {
		t.Fatal(err)
	}
	n := countObjects(t, repo)
	second, err := Build(repo, ix)
	if err != nil || second != first {
		t.Fatalf("second Build = %s, %v; want %s", second, err, first)
	}
	if countObjects(t, repo) != n {
		t.Error("a repeated Build wrote new objects")
	}

	// "one" and a folder with identical content share an ID: add "three/f.txt".
	files["three/f.txt"] = "same"
	root, err := Build(repo, setIndex(t, repo, files))
	if err != nil {
		t.Fatal(err)
	}
	es, _ := Read(repo, root)
	ids := map[string]string{}
	for _, e := range es {
		ids[e.Name] = e.ID
	}
	if ids["one"] != ids["three"] {
		t.Error("folders with identical content have different tree IDs")
	}
	if ids["one"] == ids["two"] {
		t.Error("folders with different content have the same tree ID")
	}
}

func TestChangingOneFileChangesExactlyTheTreesOnItsPath(t *testing.T) {
	repo := t.TempDir()
	files := map[string]string{"a/b/c.txt": "v1", "a/other.txt": "o", "z/z.txt": "z"}
	before, err := Build(repo, setIndex(t, repo, files))
	if err != nil {
		t.Fatal(err)
	}
	files["a/b/c.txt"] = "v2"
	after, err := Build(repo, setIndex(t, repo, files))
	if err != nil {
		t.Fatal(err)
	}
	old, now := treeIDs(t, repo, before), treeIDs(t, repo, after)
	if len(old) != 4 || len(now) != 4 { // root, a, a/b, z
		t.Fatalf("tree counts = %d and %d, want 4 and 4", len(old), len(now))
	}
	common := 0
	for id := range now {
		if old[id] {
			common++
		}
	}
	// Root, a and a/b change (3 new IDs); z is untouched and shared (1 common).
	if common != 1 {
		t.Errorf("%d trees unchanged, want exactly 1 (the z folder)", common)
	}
}

func TestBuildRefusesFileAndFolderWithTheSameName(t *testing.T) {
	for _, files := range []map[string]string{
		{"a": "file", "a/b": "inside"},
		{"x/a": "file", "x/a/b": "inside"},
	} {
		repo := t.TempDir() // fresh each time, so the blob count below is exact
		ix := setIndex(t, repo, files)
		blobs := countObjects(t, repo)
		_, err := Build(repo, ix)
		if err == nil || !strings.Contains(err.Error(), "both a file and a folder") {
			t.Errorf("Build(%v) err = %v", files, err)
		}
		if got := countObjects(t, repo); got != blobs {
			t.Errorf("Build(%v) wrote %d tree objects despite the conflict", files, got-blobs)
		}
	}
}

func TestBuildWithAMissingBlobWritesNoTree(t *testing.T) {
	repo := t.TempDir()
	ix := index.New()
	if err := ix.Set(index.Entry{Path: "d/x.txt", Mode: index.ModeFile, ID: strings.Repeat("a", 64)}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(repo, ix); err == nil || !strings.Contains(err.Error(), "not in the store") {
		t.Errorf("err = %v, want a missing-object error", err)
	}
	if n := countObjects(t, repo); n != 0 {
		t.Errorf("%d objects written, want 0", n)
	}
}

// Missing blobs are found before any tree is written, wherever they are, and the error
// names the staged path of the first one (sorted order), not just the file name.
func TestBuildChecksEveryBlobBeforeWritingAnyTree(t *testing.T) {
	for range 20 { // folder order inside Build comes from a map: repeat to cover both orders
		repo := t.TempDir()
		ix := setIndex(t, repo, map[string]string{"a/ok.txt": "ok", "top.txt": "t"})
		for _, p := range []string{"b/deep/late1.txt", "c/late2.txt"} {
			if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: store.HashBlob([]byte(p))}); err != nil {
				t.Fatal(err)
			}
		}
		blobs := countObjects(t, repo)
		_, err := Build(repo, ix)
		if err == nil || !strings.Contains(err.Error(), `"b/deep/late1.txt"`) || !strings.Contains(err.Error(), "not in the store") {
			t.Fatalf("err = %v, want it to name b/deep/late1.txt", err)
		}
		if got := countObjects(t, repo); got != blobs {
			t.Fatalf("%d tree objects were written before the failure", got-blobs)
		}
	}
}

// A crash after some folder trees were written but before the root leaves only harmless
// unreferenced trees. Simulate it by writing the "a" folder's tree by hand, then run the
// full Build: it must reuse that tree, write no duplicate, and give the ID of a clean run.
func TestBuildReusesTreesLeftByAnInterruptedRun(t *testing.T) {
	files := map[string]string{"a/ok.txt": "ok", "b/late.txt": "late"}

	clean := t.TempDir()
	want, err := Build(clean, setIndex(t, clean, files))
	if err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	ix := setIndex(t, repo, files)
	leftover, err := Write(repo, []Entry{{ModeFile, store.HashBlob([]byte("ok")), "ok.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	before := countObjects(t, repo)
	got, err := Build(repo, ix)
	if err != nil || got != want {
		t.Fatalf("Build after an interrupted run = %s, %v; want %s", got, err, want)
	}
	if !treeIDs(t, repo, got)[leftover] {
		t.Error("the tree left by the earlier run is not part of the result")
	}
	// Only the missing trees were added: b and the root.
	if added := countObjects(t, repo) - before; added != 2 {
		t.Errorf("Build wrote %d objects, want 2 (b and the root)", added)
	}
	if countObjects(t, repo) != countObjects(t, clean) {
		t.Error("the interrupted-then-retried repository differs from a clean one")
	}
}

// A name over the cap is refused before anything is written, and the error names the
// staged path, not just the name.
func TestBuildRefusesAnOverlongNameBeforeWritingAnything(t *testing.T) {
	repo := t.TempDir()
	long := strings.Repeat("n", maxNameLen+1)
	// Two shapes. With the long name at the root, a check done late (inside Write) would
	// always write the "a" tree first, so this case fails deterministically on such code;
	// the nested case checks that the error names the staged path.
	for _, tc := range []struct {
		files map[string]string
		want  string
	}{
		{map[string]string{"a/ok.txt": "ok", long: "x"}, "longer than"},
		{map[string]string{"a/ok.txt": "ok", "z/" + long: "x"}, "z/"},
	} {
		ix := setIndex(t, repo, tc.files)
		blobs := countObjects(t, repo)
		_, err := Build(repo, ix)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "longer than") {
			t.Fatalf("err = %v, want it to mention %q and the length rule", err, tc.want)
		}
		if got := countObjects(t, repo); got != blobs {
			t.Errorf("%d tree objects written before the refusal", got-blobs)
		}
	}
	// A name exactly at the cap is fine.
	ok := setIndex(t, repo, map[string]string{strings.Repeat("n", maxNameLen): "x"})
	if _, err := Build(repo, ok); err != nil {
		t.Errorf("name of %d bytes refused: %v", maxNameLen, err)
	}
}

func TestConcurrentBuildsAgree(t *testing.T) {
	repo := t.TempDir()
	ix := setIndex(t, repo, map[string]string{"a/b/c.txt": "c", "a/d.txt": "d", "e.txt": "e"})
	const workers = 8
	ids := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids[i], errs[i] = Build(repo, ix)
		}()
	}
	wg.Wait()
	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d: %v", i, errs[i])
		}
		if ids[i] != ids[0] {
			t.Errorf("worker %d got %s, worker 0 got %s", i, ids[i], ids[0])
		}
	}
}

func setFile(t *testing.T, ix *index.Index, path, id string) {
	t.Helper()
	if err := ix.Set(index.Entry{Path: path, Mode: index.ModeFile, ID: id}); err != nil {
		t.Fatal(err)
	}
}

func TestFlatten(t *testing.T) {
	repo := t.TempDir()
	ix := index.New()
	a := blob(t, repo, "a")
	b := blob(t, repo, "b")
	c := blob(t, repo, "c")
	setFile(t, ix, "top.txt", a)
	setFile(t, ix, "d/mid.txt", b)
	setFile(t, ix, "d/e/deep.txt", c)
	root, err := Build(repo, ix)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Flatten(repo, root)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"top.txt": a, "d/mid.txt": b, "d/e/deep.txt": c}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Flatten = %v, want %v", got, want)
	}
}

func TestFlattenEmptyTreeAndWrongKind(t *testing.T) {
	repo := t.TempDir()
	empty, err := Write(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Flatten(repo, empty); err != nil || len(got) != 0 {
		t.Errorf("Flatten(empty) = %v, %v; want no files", got, err)
	}
	if _, err := Flatten(repo, blob(t, repo, "x")); !errors.Is(err, store.ErrWrongType) {
		t.Errorf("Flatten(blob) err = %v, want ErrWrongType", err)
	}
	// A blob in a folder slot.
	bad, err := store.WriteObject(repo, store.KindTree, []byte(ModeDir+" "+blob(t, repo, "y")+" d\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Flatten(repo, bad); !errors.Is(err, store.ErrWrongType) {
		t.Errorf("Flatten(tree with a blob as folder) err = %v, want ErrWrongType", err)
	}
}

// Decode already refuses such a name, so this checks the end result (an error) rather than
// which layer refused it; the path-length limit that only Flatten enforces is tested below.
func TestFlattenRefusesUnstageableNames(t *testing.T) {
	repo := t.TempDir()
	// ".joat" is refused already by Decode (via ValidateComponent), so Flatten never sees it.
	body := []byte(ModeFile + " " + blob(t, repo, "z") + " .joat\n")
	id, err := store.WriteObject(repo, store.KindTree, body)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Flatten(repo, id); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Flatten(tree naming .joat) err = %v, want ErrCorrupt", err)
	}
}

func TestFlattenStopsAtTheEntryLimit(t *testing.T) {
	repo := t.TempDir()
	ix := index.New()
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		setFile(t, ix, n+".txt", blob(t, repo, n))
	}
	root, err := Build(repo, ix)
	if err != nil {
		t.Fatal(err)
	}
	old := maxFlatEntries
	maxFlatEntries = 4
	defer func() { maxFlatEntries = old }()
	if _, err := Flatten(repo, root); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Flatten over the limit err = %v, want ErrCorrupt", err)
	}
	maxFlatEntries = 5
	if _, err := Flatten(repo, root); err != nil {
		t.Errorf("Flatten at exactly the limit: %v", err)
	}
}

// One tree named many times in a row must not expand without bound.
func TestFlattenSharedSubtreeBlowUpIsCapped(t *testing.T) {
	repo := t.TempDir()
	leaf, err := Write(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := leaf
	for level := 0; level < 12; level++ { // 12 levels, 4 names each: 4^12 visits if not capped
		var es []Entry
		for _, n := range []string{"a", "b", "c", "d"} {
			es = append(es, Entry{Mode: ModeDir, ID: id, Name: n})
		}
		if id, err = Write(repo, es); err != nil {
			t.Fatal(err)
		}
	}
	old := maxFlatEntries
	maxFlatEntries = 10_000
	defer func() { maxFlatEntries = old }()
	if _, err := Flatten(repo, id); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Flatten of a shared-subtree blow-up err = %v, want ErrCorrupt", err)
	}
}

// Each name is legal alone (under 1024 bytes) but the combined path is over 4096 bytes: only
// Flatten's total-path check stops this, and it is what bounds the depth of the walk.
func TestFlattenRefusesPathsOverTheLengthLimit(t *testing.T) {
	repo := t.TempDir()
	id, err := Write(repo, []Entry{{Mode: ModeFile, ID: blob(t, repo, "leaf"), Name: "f.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("n", 1000)
	for level := 0; level < 5; level++ { // 5 x 1001 bytes plus "f.txt" is over 4096
		if id, err = Write(repo, []Entry{{Mode: ModeDir, ID: id, Name: name}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Flatten(repo, id); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Flatten of a 5000-byte path err = %v, want ErrCorrupt", err)
	}
}

// Few entries but long paths: the byte budget stops it where the entry cap would not.
func TestFlattenStopsAtThePathByteBudget(t *testing.T) {
	repo := t.TempDir()
	leaf, err := Write(repo, []Entry{{Mode: ModeFile, ID: blob(t, repo, "x"), Name: strings.Repeat("f", 500)}})
	if err != nil {
		t.Fatal(err)
	}
	var es []Entry
	for _, n := range []string{"a", "b", "c", "d"} {
		es = append(es, Entry{Mode: ModeDir, ID: leaf, Name: n})
	}
	root, err := Write(repo, es)
	if err != nil {
		t.Fatal(err)
	}
	old := maxFlatBytes
	defer func() { maxFlatBytes = old }()
	maxFlatBytes = 4 + 4*502 - 1 // four folders of 1 byte, four files of 502, one byte short
	if _, err := Flatten(repo, root); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Flatten over the byte budget err = %v, want ErrCorrupt", err)
	}
	maxFlatBytes = 4 + 4*502
	if got, err := Flatten(repo, root); err != nil || len(got) != 4 {
		t.Errorf("Flatten at exactly the budget = %d files, %v; want 4, nil", len(got), err)
	}
}

// A tree of nothing but newlines compresses about 500 times, so a small file could make a
// decoder that lists all lines first use up the memory (ADR 0032).
func TestDecodeStopsAtTheFirstBadLine(t *testing.T) {
	body := []byte(strings.Repeat("\n", 8<<20))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Decode(body)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "line 1:") {
		t.Errorf("%v, want ErrCorrupt at line 1", err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 2*uint64(len(body)) {
		t.Errorf("decoding %d bytes allocated %d", len(body), used)
	}
}

// The limit is on one folder's list of names, so the error has to say which folder.
func TestBuildNamesTheFolderThatIsTooLarge(t *testing.T) {
	repo := t.TempDir()
	id := blob(t, repo, "x")
	for _, c := range []struct{ folder, want string }{
		{"", "the top folder"},
		{"docs/big/", `folder "docs/big"`},
	} {
		ix := index.New()
		pad := strings.Repeat("n", 1000)
		for i := range 32_000 { // about 1,080 bytes each: over 32 MiB together
			setFile(t, ix, fmt.Sprintf("%s%05d%s", c.folder, i, pad), id)
		}
		_, err := Build(repo, ix)
		if !errors.Is(err, store.ErrTooLarge) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Build = %v, want ErrTooLarge naming %s", err, c.want)
		}
	}
	if n := countObjects(t, repo); n != 1 {
		t.Errorf("%d objects, want only the blob", n)
	}
}

// Every folder above the current one stays in memory, so a folder must count when it is loaded.
// The deepest folder is missing: a walk that counts too late gets there and says so.
func TestFlattenCountsAFolderBeforeGoingDeeper(t *testing.T) {
	repo := t.TempDir()
	file := blob(t, repo, "x")
	id := strings.Repeat("0", 64) // not stored
	for range 4 {
		body := ModeDir + " " + id + " a\n" + ModeFile + " " + file + " b\n" + ModeFile + " " + file + " c\n"
		var err error
		if id, err = store.WriteObject(repo, store.KindTree, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	entries, size := maxFlatEntries, maxFlatBytes
	defer func() { maxFlatEntries, maxFlatBytes = entries, size }()
	if _, err := Flatten(repo, id); err == nil || errors.Is(err, ErrCorrupt) {
		t.Fatalf("without a low limit: %v, want the missing folder", err)
	}
	maxFlatEntries = 11 // four folders of three entries are 12
	if _, err := Flatten(repo, id); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "entries") {
		t.Errorf("%v, want the entry limit", err)
	}
	maxFlatEntries = entries
	maxFlatBytes = 3 + 9 + 15 + 21 - 1 // the paths of the four levels, one byte short
	if _, err := Flatten(repo, id); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "paths") {
		t.Errorf("%v, want the path limit", err)
	}
}
