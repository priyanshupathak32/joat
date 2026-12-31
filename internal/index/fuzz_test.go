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
	f.Add([]byte(header + "\n100644 " + id + " .Joat/HEAD\n100644 " + id + " NUL\n"))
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
			if !inside(e.Path) {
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

// inside reports whether slash path p stays in the project and out of .joat. It does not use
// filepath.IsLocal, which on Windows also refuses names that Read accepts on purpose (ADR 0031).
func inside(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".joat") || strings.ContainsAny(part, `\:`) {
			return false
		}
	}
	return true
}
