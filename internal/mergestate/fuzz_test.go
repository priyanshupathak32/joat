package mergestate

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// "merge --abort" deletes and writes the paths in this file, so none may leave the project. What
// Read accepts is the same after it is written and read again.
func FuzzRead(f *testing.F) {
	id := strings.Repeat("a", 64)
	head := header + "\nstatus ready\nours " + id + "\ntheirs " + id + "\nbranch dev\nmessage \"m\"\n"
	f.Add([]byte(head + "touched a b\nconflict " + id + " a b\nend\n"))
	f.Add([]byte(head + "touched ../a\nconflict " + id + " ../a\nend\n"))
	f.Add([]byte(head + "touched a\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		if err := os.WriteFile(path(dir), data, 0o644); err != nil {
			t.Fatal(err)
		}
		s, err := Read(dir)
		if err != nil || s == nil {
			return
		}
		for _, p := range s.Touched {
			if !inside(p) {
				t.Fatalf("path %q", p)
			}
		}
		if err := s.Write(dir); err != nil {
			t.Fatal(err)
		}
		if again, err := Read(dir); err != nil || !reflect.DeepEqual(again, s) {
			t.Fatalf("%+v becomes %+v, %v", s, again, err)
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
