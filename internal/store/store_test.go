package store

import (
	"bytes"
	"compress/zlib"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Vectors computed independently with: printf 'blob N\0...' | sha256sum
func TestHashBlob(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{"empty", "", "473a0f4c3be8a93681a267e3b1e9a7dcda1185436fe141f7749120a303721813"},
		{"hello", "hello", "8aec4e4876f854f688d0ebfc8f37598f38e5fd6903cccc850ca36591175aeb60"},
		{"trailing newline", "hello world\n", "0bd69098bd9b9cc5934a610ab65da429b525361147faa7b5b922919e9a23143d"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HashBlob([]byte(tt.content)); got != tt.want {
				t.Errorf("HashBlob(%q) = %s, want %s", tt.content, got, tt.want)
			}
		})
	}
}

func TestRoundTrip(t *testing.T) {
	tests := []struct {
		name    string
		content []byte
	}{
		{"empty", []byte{}},
		{"text", []byte("hello world\n")},
		{"crlf kept verbatim", []byte("a\r\nb\r\n")},
		{"binary with NULs", []byte{0, 1, 2, 0, 255, 254, 0}},
		{"large", bytes.Repeat([]byte("abc"), 100000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := t.TempDir()
			id, err := WriteBlob(repo, tt.content)
			if err != nil {
				t.Fatal(err)
			}
			if id != HashBlob(tt.content) {
				t.Errorf("WriteBlob id %s != HashBlob %s", id, HashBlob(tt.content))
			}
			got, err := ReadBlob(repo, id)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, tt.content) {
				t.Errorf("round trip changed the content")
			}
		})
	}
}

func TestWriteBlobLayoutAndDedupe(t *testing.T) {
	repo := t.TempDir()
	id1, err := WriteBlob(repo, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, "objects", id1[:2], id1[2:])

	// The file is zlib(header + content).
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("object not at expected path: %v", err)
	}
	zr, err := zlib.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	raw.ReadFrom(zr)
	f.Close()
	if raw.String() != "blob 5\x00hello" {
		t.Errorf("stored bytes = %q", raw.String())
	}

	// Writing again is a no-op: same ID, file untouched.
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode().Perm()&0o222 != 0 {
		t.Errorf("object is writable, mode %v", before.Mode())
	}
	id2, err := WriteBlob(repo, []byte("hello"))
	if err != nil || id2 != id1 {
		t.Fatalf("second write: id %s err %v", id2, err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// A rewrite goes through a temp file + rename, which gives the path a new file identity.
	if !os.SameFile(before, after) {
		t.Error("second write replaced the object instead of doing nothing")
	}

	// No temp files left behind.
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("expected 1 file in object dir, got %d", len(entries))
	}
}

// plant replaces the object at path with data (objects are read-only, so remove first).
func plant(t *testing.T, path string, data []byte) {
	t.Helper()
	os.Remove(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func zlibBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write(raw)
	zw.Close()
	return buf.Bytes()
}

func TestReadBlobErrors(t *testing.T) {
	repo := t.TempDir()
	id, err := WriteBlob(repo, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, "objects", id[:2], id[2:])

	t.Run("unknown id", func(t *testing.T) {
		_, err := ReadBlob(repo, strings.Repeat("0", 64))
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("malformed ids", func(t *testing.T) {
		for _, bad := range []string{"", "abc", strings.Repeat("g", 64), strings.Repeat("A", 64), "../../" + strings.Repeat("0", 58)} {
			if _, err := ReadBlob(repo, bad); err == nil || errors.Is(err, ErrNotFound) {
				t.Errorf("ReadBlob(%q) err = %v, want invalid id error", bad, err)
			}
		}
	})

	t.Run("not zlib", func(t *testing.T) {
		plant(t, path, []byte("garbage"))
		if _, err := ReadBlob(repo, id); !errors.Is(err, ErrCorrupt) {
			t.Errorf("err = %v, want ErrCorrupt", err)
		}
	})

	t.Run("hash matches but header lies about size", func(t *testing.T) {
		raw := []byte("blob 9\x00hello")
		badID := hashBytes(raw)
		plant(t, filepath.Join(repo, "objects", badID[:2], badID[2:]), zlibBytes(t, raw))
		if _, err := ReadBlob(repo, badID); !errors.Is(err, ErrCorrupt) {
			t.Errorf("err = %v, want ErrCorrupt", err)
		}
	})

	t.Run("non-canonical size is rejected", func(t *testing.T) {
		for _, raw := range []string{"blob 05\x00hello", "blob +5\x00hello"} {
			badID := hashBytes([]byte(raw))
			plant(t, filepath.Join(repo, "objects", badID[:2], badID[2:]), zlibBytes(t, []byte(raw)))
			if _, err := ReadBlob(repo, badID); !errors.Is(err, ErrCorrupt) {
				t.Errorf("%q: err = %v, want ErrCorrupt", raw, err)
			}
		}
	})

	t.Run("valid zlib but wrong content for the id", func(t *testing.T) {
		plant(t, path, zlibBytes(t, []byte("blob 5\x00HELLO")))
		if _, err := ReadBlob(repo, id); !errors.Is(err, ErrCorrupt) {
			t.Errorf("err = %v, want ErrCorrupt", err)
		}
	})
}

// Several writers storing the same content at once must all succeed with the same ID
// (run under -race by the eval gate).
func TestConcurrentWritesSameContent(t *testing.T) {
	repo := t.TempDir()
	const writers = 8
	ids := make([]string, writers)
	errs := make([]error, writers)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids[i], errs[i] = WriteBlob(repo, []byte("same content"))
		}()
	}
	wg.Wait()
	for i := range ids {
		if errs[i] != nil {
			t.Errorf("writer %d: %v", i, errs[i])
		}
		if ids[i] != HashBlob([]byte("same content")) {
			t.Errorf("writer %d: id %s", i, ids[i])
		}
	}
	if got, err := ReadBlob(repo, ids[0]); err != nil || string(got) != "same content" {
		t.Errorf("read back: %q, %v", got, err)
	}
}

// Objects of different kinds never share an ID, even with identical bytes (ADR 0013).
func TestKindIsPartOfTheID(t *testing.T) {
	blobID := HashBlob([]byte("same"))
	treeID, err := HashObject(KindTree, []byte("same"))
	if err != nil {
		t.Fatal(err)
	}
	if blobID == treeID {
		t.Errorf("a blob and a tree with identical bytes got the same ID %s", blobID)
	}
	// Independent vector: printf 'tree 0\x00' | sha256sum
	empty, _ := HashObject(KindTree, nil)
	if want := "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"; empty != want {
		t.Errorf("empty tree ID = %s, want %s", empty, want)
	}
	if _, err := HashObject("widget", nil); err == nil {
		t.Error("HashObject accepted an unknown kind")
	}
}

func TestReadObjectChecksTheKind(t *testing.T) {
	repo := t.TempDir()
	blobID, err := WriteBlob(repo, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	treeID, err := WriteObject(repo, KindTree, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBlob(repo, treeID); !errors.Is(err, ErrWrongType) {
		t.Errorf("ReadBlob of a tree: err = %v, want ErrWrongType", err)
	}
	if _, err := ReadObject(repo, KindTree, blobID); !errors.Is(err, ErrWrongType) {
		t.Errorf("ReadObject(tree) of a blob: err = %v, want ErrWrongType", err)
	}
	if got, err := ReadObject(repo, KindTree, treeID); err != nil || string(got) != "hello" {
		t.Errorf("ReadObject(tree) = %q, %v", got, err)
	}
	if _, err := WriteObject(repo, "widget", nil); err == nil {
		t.Error("WriteObject accepted an unknown kind")
	}
	if _, err := ReadObject(repo, "widget", blobID); err == nil {
		t.Error("ReadObject accepted an unknown kind")
	}
}

func TestUnknownKindInStoredHeaderIsCorrupt(t *testing.T) {
	repo := t.TempDir()
	raw := []byte("widget 3\x00abc")
	id := hashBytes(raw)
	plant(t, filepath.Join(repo, "objects", id[:2], id[2:]), zlibBytes(t, raw))
	if _, err := ReadBlob(repo, id); !errors.Is(err, ErrCorrupt) {
		t.Errorf("err = %v, want ErrCorrupt (a wrong kind word is not a wrong-type object we know)", err)
	}
}

func TestTreeHeaderSizeMustBeCanonical(t *testing.T) {
	repo := t.TempDir()
	for _, raw := range []string{"tree 05\x00hello", "tree +5\x00hello", "tree 9\x00hello", "tree \x00hello"} {
		id := hashBytes([]byte(raw))
		plant(t, filepath.Join(repo, "objects", id[:2], id[2:]), zlibBytes(t, []byte(raw)))
		if _, err := ReadObject(repo, KindTree, id); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%q: err = %v, want ErrCorrupt", raw, err)
		}
	}
}

func TestExists(t *testing.T) {
	repo := t.TempDir()
	id, err := WriteBlob(repo, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := Exists(repo, id); err != nil || !ok {
		t.Errorf("Exists(stored) = %v, %v", ok, err)
	}
	if ok, err := Exists(repo, strings.Repeat("0", 64)); err != nil || ok {
		t.Errorf("Exists(absent) = %v, %v", ok, err)
	}
	if _, err := Exists(repo, "../x"); err == nil {
		t.Error("Exists accepted an invalid ID")
	}
	// A folder where an object file should be does not count as stored.
	other := strings.Repeat("1", 64)
	if err := os.MkdirAll(filepath.Join(repo, "objects", other[:2], other[2:]), 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, err := Exists(repo, other); err != nil || ok {
		t.Errorf("Exists(folder) = %v, %v, want false", ok, err)
	}
}

func TestKindOf(t *testing.T) {
	repo := t.TempDir()
	blobID, _ := WriteBlob(repo, []byte("x"))
	emptyBlob, _ := WriteBlob(repo, nil) // the whole object is only 7 bytes: shorter than the header buffer
	treeID, _ := WriteObject(repo, KindTree, nil)
	commitID, err := WriteObject(repo, KindCommit, []byte("anything: the body is not checked here"))
	if err != nil {
		t.Fatal(err)
	}
	// A blob far bigger than the header buffer.
	bigID, _ := WriteBlob(repo, bytes.Repeat([]byte("z"), 5000))
	for id, want := range map[string]string{blobID: KindBlob, emptyBlob: KindBlob, bigID: KindBlob, treeID: KindTree, commitID: KindCommit} {
		if got, err := KindOf(repo, id); err != nil || got != want {
			t.Errorf("KindOf(%s) = %q, %v; want %q", id, got, err, want)
		}
	}
	if _, err := KindOf(repo, strings.Repeat("0", 64)); !errors.Is(err, ErrNotFound) {
		t.Errorf("absent: err = %v, want ErrNotFound", err)
	}
	if _, err := KindOf(repo, "../x"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("invalid id: err = %v", err)
	}

	// Damaged headers are ErrCorrupt, not a guess.
	for name, raw := range map[string][]byte{
		"unknown kind":       []byte("widget 3\x00abc"),
		"no terminator":      []byte("blob 3"),
		"no space in header": []byte("blob\x00abc"),
	} {
		id := hashBytes(raw)
		plant(t, filepath.Join(repo, "objects", id[:2], id[2:]), zlibBytes(t, raw))
		if _, err := KindOf(repo, id); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: err = %v, want ErrCorrupt", name, err)
		}
	}
	notZlib := strings.Repeat("1", 64)
	plant(t, filepath.Join(repo, "objects", notZlib[:2], notZlib[2:]), []byte("garbage"))
	if _, err := KindOf(repo, notZlib); !errors.Is(err, ErrCorrupt) {
		t.Errorf("not zlib: err = %v, want ErrCorrupt", err)
	}
}

func TestCommitKindHashesDifferentlyFromTheOthers(t *testing.T) {
	a, _ := HashObject(KindBlob, []byte("same"))
	b, _ := HashObject(KindTree, []byte("same"))
	c, err := HashObject(KindCommit, []byte("same"))
	if err != nil {
		t.Fatal(err)
	}
	if a == c || b == c {
		t.Error("a commit shares an ID with a blob or tree of identical bytes")
	}
}

func TestListReturnsSortedIDsAndStrays(t *testing.T) {
	dir := t.TempDir()
	if l, err := List(dir); err != nil || len(l.IDs) != 0 || len(l.Strays) != 0 {
		t.Fatalf("no objects folder: %+v %v", l, err)
	}
	a, _ := WriteBlob(dir, []byte("a"))
	b, _ := WriteBlob(dir, []byte("b"))
	if err := os.WriteFile(filepath.Join(dir, "objects", a[:2], "tmp-123"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "objects", "README"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "objects", "zz"), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	ids, strays := l.IDs, l.Strays
	if !slices.IsSorted(ids) || !slices.Equal(ids, slices.Sorted(slices.Values([]string{a, b}))) {
		t.Errorf("ids = %v", ids)
	}
	if len(strays) != 3 {
		t.Errorf("strays = %v, want README, zz and the tmp file", strays)
	}
}

// Objects whose bytes match their ID, so that only the size rules can refuse them (ADR 0032).
func plantRaw(t *testing.T, repo string, raw []byte) string {
	t.Helper()
	id := hashBytes(raw)
	plant(t, filepath.Join(repo, "objects", id[:2], id[2:]), zlibBytes(t, raw))
	return id
}

func TestReadStopsAtTheLimits(t *testing.T) {
	repo := t.TempDir()
	for _, c := range []struct {
		name, kind, header string
		body               int
		want               error
	}{
		{"a blob that declares too much", KindBlob, "blob 536870913\x00", 5, ErrTooLarge},
		{"a tree that declares too much", KindTree, "tree 33554433\x00", 5, ErrTooLarge},
		{"more than 32 bits can count", KindBlob, "blob 5000000000\x00", 5, ErrTooLarge},
		{"a commit that is too large", KindCommit, "commit 1048577\x00", 1<<20 + 1, ErrTooLarge},
		{"too large for its own kind, asked for as a blob", KindBlob, "commit 1048577\x00", 1<<20 + 1, ErrTooLarge},
		{"the largest commit", KindCommit, "commit 1048576\x00", 1 << 20, nil},
		{"more than declared", KindBlob, "blob 5\x00", 6, ErrCorrupt},
		{"less than declared", KindBlob, "blob 536870912\x00", 5, ErrCorrupt},
		{"a negative size", KindBlob, "blob -1\x00", 0, ErrCorrupt},
		{"a size that does not fit an int", KindBlob, "blob 99999999999999999999\x00", 0, ErrCorrupt},
		{"a header without an end", KindBlob, "blob " + strings.Repeat("1", 100), 0, ErrCorrupt},
		{"nothing at all", KindBlob, "", 0, ErrCorrupt},
	} {
		id := plantRaw(t, repo, append([]byte(c.header), make([]byte, c.body)...))
		body, err := ReadObject(repo, c.kind, id)
		if !errors.Is(err, c.want) || (c.want == nil && len(body) != c.body) {
			t.Errorf("%s: %d bytes, %v; want %v", c.name, len(body), err, c.want)
		}
	}
}

// A small file that expands to 32 MiB while its header says 5 bytes.
func TestReadDoesNotExpandABomb(t *testing.T) {
	repo := t.TempDir()
	id := strings.Repeat("a", 64)
	path := filepath.Join(repo, "objects", id[:2], id[2:])
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zlib.NewWriter(f)
	zw.Write([]byte("blob 5\x00"))
	chunk := make([]byte, 1<<20)
	for range 32 {
		zw.Write(chunk)
	}
	if err := errors.Join(zw.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	readsCheaply(t, repo, id)
}

// The other lie: a few bytes that claim to be 512 MiB.
func TestReadDoesNotTrustALargeSize(t *testing.T) {
	repo := t.TempDir()
	readsCheaply(t, repo, plantRaw(t, repo, []byte("blob 536870912\x00small")))
}

func readsCheaply(t *testing.T, repo, id string) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := ReadBlob(repo, id)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrCorrupt) {
		t.Errorf("%v, want ErrCorrupt", err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
		t.Errorf("reading allocated %d bytes", used)
	}
}

func TestReadBlobUpTo(t *testing.T) {
	repo := t.TempDir()
	id, err := WriteBlob(repo, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ReadBlobUpTo(repo, id, 5); err != nil || string(got) != "hello" {
		t.Errorf("%q, %v", got, err)
	}
	if _, err := ReadBlobUpTo(repo, id, 4); !errors.Is(err, ErrTooLarge) {
		t.Errorf("%v, want ErrTooLarge", err)
	}
	huge := plantRaw(t, repo, []byte("blob 536870913\x00small"))
	if _, err := ReadBlobUpTo(repo, huge, 1<<40); !errors.Is(err, ErrTooLarge) {
		t.Errorf("%v, want the limit of the kind to hold", err)
	}
}

func TestWriteRefusesWhatCouldNotBeReadBack(t *testing.T) {
	repo := t.TempDir()
	if _, err := WriteObject(repo, KindCommit, make([]byte, 1<<20+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("%v, want ErrTooLarge", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "objects")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("something was stored: %v", err)
	}
	id, err := WriteObject(repo, KindCommit, make([]byte, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadObject(repo, KindCommit, id); err != nil {
		t.Error(err)
	}
	for _, kind := range []string{KindBlob, KindTree, KindCommit} {
		if checkSize(kind, maxSize(kind), maxSize(kind)) != nil || checkSize(kind, maxSize(kind)+1, maxSize(kind)) == nil {
			t.Errorf("%s: the limit is off by one", kind)
		}
	}
}

// The object is right up to the declared size; what follows it was never part of the ID.
func TestReadRefusesAnythingAfterAValidObject(t *testing.T) {
	repo := t.TempDir()
	raw := []byte("blob 5\x00hello")
	id := hashBytes(raw)
	path := filepath.Join(repo, "objects", id[:2], id[2:])
	good := zlibBytes(t, raw)
	badSum := bytes.Clone(good)
	badSum[len(badSum)-1] ^= 1 // zlib's own checksum is the end of the file
	for name, data := range map[string][]byte{
		"more content":       zlibBytes(t, append(bytes.Clone(raw), "junk"...)),
		"a damaged checksum": badSum,
	} {
		plant(t, path, data)
		if _, err := ReadBlob(repo, id); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v, want ErrCorrupt", name, err)
		}
	}
	plant(t, path, good)
	if got, err := ReadBlob(repo, id); err != nil || string(got) != "hello" {
		t.Errorf("%q, %v", got, err)
	}
}

// A link to an object of another repository does not count as stored: it could go at any time
// (ADR 0039).
func TestWriteReplacesALink(t *testing.T) {
	repo, other := t.TempDir(), t.TempDir()
	id, err := WriteBlob(other, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	p := objectPath(repo, id)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(objectPath(other, id), p); err != nil {
		t.Skip("cannot make a symlink here:", err)
	}
	if ok, err := Exists(repo, id); ok || err != nil {
		t.Errorf("Exists = %v, %v", ok, err)
	}
	if _, err := WriteBlob(repo, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("%v, %v; want a file", fi, err)
	}
	if _, err := ReadBlob(other, id); err != nil {
		t.Error("the other repository changed:", err)
	}
}
