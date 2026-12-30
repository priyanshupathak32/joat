package index

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	id1 = strings.Repeat("a", 64)
	id2 = strings.Repeat("b", 64)
)

func entry(path, id string) Entry { return Entry{Path: path, Mode: ModeFile, ID: id} }

// A reader takes no lock, so it may have the index open when a writer replaces it. Windows
// refuses the rename for that moment; other systems allow it, so there this cannot fail.
func TestWriteWhileTheIndexIsBeingRead(t *testing.T) {
	dir := t.TempDir()
	ix := New()
	if err := ix.Write(dir); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(filepath.Join(dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		time.Sleep(25 * time.Millisecond)
		reader.Close()
	}()
	if err := ix.Set(entry("a.txt", id1)); err != nil {
		t.Error(err)
	}
	if err := ix.Write(dir); err != nil {
		t.Errorf("write while a reader has the index open: %v", err)
	}
	<-closed
	if got, err := Read(dir); err != nil || len(got.Entries()) != 1 {
		t.Errorf("after the write: %v, %v", got, err)
	}
}

func TestValidatePath(t *testing.T) {
	tests := []struct {
		path string
		ok   bool
	}{
		{"a.txt", true},
		{"dir/sub/file.go", true},
		{"with space/ünïcode-文件.txt", true},
		{".gitignore", true},
		{"", false},
		{"/abs", false},
		{"a//b", false},
		{"a/", false},
		{"./a", false},
		{"a/./b", false},
		{"../a", false},
		{"a/../b", false},
		{"a\\b", false},
		{"a\nb", false},
		{"a\rb", false},
		{"a\x00b", false},
		{".joat", false},
		{".joat/objects/x", false},
		{".JOAT/x", false},
		{"sub/.joat/objects/x", false},
		{"a/.JOAT", false},
		{"a/joat/x", true},
		// Windows treats these as the repository directory or as the same file as another path.
		{".joat./index", false},
		{".joat /index", false},
		{".joat. /x", false},
		{"JOAT~1/index", false},
		{"joat~2", false},
		{"JOAT~12/x", false},
		{"sub/JOAT~1/objects/x", false},
		{"joat~notes.txt", true},
		{"joat~", true},
		{"a./b", false},
		{"a /b", false},
		{"C:x", false},
		{"C:/x", false},
		{"file.txt:stream", false},
		{"joatx/ok", true},
		{strings.Repeat("a", 4097), false},
		{strings.Repeat("a", 4096), true},
	}
	for _, tt := range tests {
		err := ValidatePath(tt.path)
		if (err == nil) != tt.ok {
			t.Errorf("ValidatePath(%q) err = %v, want ok=%v", tt.path, err, tt.ok)
		}
	}
}

func TestSetValidates(t *testing.T) {
	ix := New()
	bad := []Entry{
		entry("../x", id1),
		entry("ok", "short"),
		entry("ok", strings.ToUpper(id1)),
		{Path: "ok", Mode: "100755", ID: id1},
		{Path: "ok", Mode: "", ID: id1},
	}
	for _, e := range bad {
		if err := ix.Set(e); err == nil {
			t.Errorf("Set(%+v) returned no error", e)
		}
	}
	if len(ix.Entries()) != 0 {
		t.Error("a rejected Set changed the index")
	}
}

func TestSetReplaceGetRemove(t *testing.T) {
	ix := New()
	if err := ix.Set(entry("a", id1)); err != nil {
		t.Fatal(err)
	}
	if err := ix.Set(entry("a", id2)); err != nil { // same path: replace
		t.Fatal(err)
	}
	if got, ok := ix.Get("a"); !ok || got.ID != id2 || len(ix.Entries()) != 1 {
		t.Errorf("after replace: %+v ok=%v entries=%d", got, ok, len(ix.Entries()))
	}
	if !ix.Remove("a") || ix.Remove("a") {
		t.Error("Remove should report true once, then false")
	}
	if _, ok := ix.Get("a"); ok {
		t.Error("entry still present after Remove")
	}
}

func TestEntriesSortedByPath(t *testing.T) {
	ix := New()
	for _, p := range []string{"b", "a/z", "a", "a b", "B"} {
		if err := ix.Set(entry(p, id1)); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, e := range ix.Entries() {
		got = append(got, e.Path)
	}
	want := []string{"B", "a", "a b", "a/z", "b"} // byte order: ' ' (0x20) < '/' (0x2f), uppercase < lowercase
	if !slices.Equal(got, want) {
		t.Errorf("order = %q, want %q", got, want)
	}
}

func TestMissingIndexIsEmpty(t *testing.T) {
	ix, err := Read(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(ix.Entries()) != 0 {
		t.Error("missing index should be empty")
	}
}

func TestWriteReadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	ix := New()
	want := []Entry{
		entry("README.md", id1),
		entry("dir with spaces/ünïcode-文件.txt", id2),
		entry("src/main.go", id1),
	}
	for _, e := range want {
		if err := ix.Set(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := ix.Write(dir); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Entries(), want) {
		t.Errorf("round trip changed entries:\n got %+v\nwant %+v", got.Entries(), want)
	}
}

func TestWriteFormatAndNoLeftovers(t *testing.T) {
	dir := t.TempDir()
	ix := New()
	mustSet(t, ix, entry("b.txt", id2))
	mustSet(t, ix, entry("a.txt", id1))
	if err := ix.Write(dir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "index"))
	if err != nil {
		t.Fatal(err)
	}
	want := "joat-index 1\n100644 " + id1 + " a.txt\n100644 " + id2 + " b.txt\n"
	if string(raw) != want {
		t.Errorf("file = %q, want %q", raw, want)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("expected only the index file, got %d entries", len(entries))
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, "index"))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o644 {
			t.Errorf("index mode = %v, want 0644", fi.Mode().Perm())
		}
	}
}

// A second Write with different entries must replace the file's contents.
func TestWriteReplacesExistingIndex(t *testing.T) {
	dir := t.TempDir()
	ix := New()
	mustSet(t, ix, entry("a.txt", id1))
	if err := ix.Write(dir); err != nil {
		t.Fatal(err)
	}
	mustSet(t, ix, entry("a.txt", id2))
	mustSet(t, ix, entry("b.txt", id1))
	if err := ix.Write(dir); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Entries(), ix.Entries()) || len(got.Entries()) != 2 {
		t.Errorf("second write did not replace the index: %+v", got.Entries())
	}
}

func mustSet(t *testing.T, ix *Index, e Entry) {
	t.Helper()
	if err := ix.Set(e); err != nil {
		t.Fatal(err)
	}
}

func TestWriteEmptyIndexRoundTrips(t *testing.T) {
	dir := t.TempDir()
	if err := New().Write(dir); err != nil {
		t.Fatal(err)
	}
	ix, err := Read(dir)
	if err != nil || len(ix.Entries()) != 0 {
		t.Errorf("empty index: %v, %d entries", err, len(ix.Entries()))
	}
}

func TestReadRejectsCorruptIndex(t *testing.T) {
	ok := "100644 " + id1 + " a\n"
	tests := []struct {
		name string
		file string
	}{
		{"empty file", ""},
		{"no version line", ok},
		{"wrong version", "joat-index 2\n" + ok},
		{"missing fields", "joat-index 1\n100644 " + id1 + "\n"},
		{"bad id", "joat-index 1\n100644 nothex a\n"},
		{"uppercase id", "joat-index 1\n100644 " + strings.ToUpper(id1) + " a\n"},
		{"bad mode", "joat-index 1\n100755 " + id1 + " a\n"},
		{"bad path", "joat-index 1\n100644 " + id1 + " ../a\n"},
		{"duplicate path", "joat-index 1\n" + ok + ok},
		{"unsorted", "joat-index 1\n100644 " + id1 + " b\n100644 " + id1 + " a\n"},
		{"blank line", "joat-index 1\n" + ok + "\n"},
		{"no final newline (truncated)", "joat-index 1\n100644 " + id1 + " a"},
		{"CRLF line endings", "joat-index 1\r\n100644 " + id1 + " a\r\n"},
		{"CRLF after header only", "joat-index 1\r\n"},
		{"LF header but CRLF entry", "joat-index 1\n100644 " + id1 + " a\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "index"), []byte(tt.file), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Read(dir)
			if !errors.Is(err, ErrCorrupt) {
				t.Errorf("err = %v, want ErrCorrupt", err)
			}
		})
	}
}

func TestReadErrorMentionsLine(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index"), []byte("joat-index 1\nnonsense\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Read(dir)
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("error should name the bad line: %v", err)
	}
}

func TestTruncationErrorNamesTheLastLine(t *testing.T) {
	dir := t.TempDir()
	file := "joat-index 1\n100644 " + id1 + " a\n100644 " + id1 + " b" // no final newline, 3rd line
	if err := os.WriteFile(filepath.Join(dir, "index"), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("error should name line 3: %v", err)
	}
}
