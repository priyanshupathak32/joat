package operation

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// What Read accepts is exactly what Write writes.
func FuzzRead(f *testing.F) {
	id := strings.Repeat("a", 64)
	record := func(command, branch, commit string) []byte {
		return []byte(header + "\ncommand " + command + "\nbranch " + branch + "\ncommit " + commit +
			"\ntarget dev\ntarget-commit " + id + "\ntoken " + strings.Repeat("0", 32) + "\nend\n")
	}
	f.Add(record(Checkout, "main", id))
	f.Add(record(Merge, "main", noCommit))
	f.Add(record(Merge, "../main", id))
	f.Add(record(Merge, "main", ""))
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		if err := os.WriteFile(Path(dir), data, 0o644); err != nil {
			t.Fatal(err)
		}
		r, err := Read(dir)
		if err != nil || r == nil {
			return
		}
		if err := r.Write(dir); err != nil {
			t.Fatal(err)
		}
		if again, err := os.ReadFile(Path(dir)); err != nil || !bytes.Equal(again, data) {
			t.Fatalf("%q becomes %q, %v", data, again, err)
		}
	})
}
