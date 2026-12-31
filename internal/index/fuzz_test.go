package index

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What Read accepts is exactly what Write writes, and holds no path that leaves the project.
func FuzzRead(f *testing.F) {
	id := strings.Repeat("a", 64)
	f.Add([]byte(header + "\n"))
	f.Add([]byte(header + "\n100644 " + id + " a b.txt\n100644 " + id + " sub/c\n"))
	f.Add([]byte(header + "\n100644 " + id + " ../c\n"))
	f.Add([]byte(header + "\r\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		file := filepath.Join(dir, fileName)
		if err := os.WriteFile(file, data, 0o644); err != nil {
			t.Fatal(err)
		}
		ix, err := Read(dir)
		if err != nil {
			return
		}
		for _, e := range ix.Entries() {
			if !filepath.IsLocal(filepath.FromSlash(e.Path)) {
				t.Fatalf("path %q", e.Path)
			}
		}
		if err := ix.Write(dir); err != nil {
			t.Fatal(err)
		}
		if again, err := os.ReadFile(file); err != nil || !bytes.Equal(again, data) {
			t.Fatalf("%q becomes %q, %v", data, again, err)
		}
	})
}
