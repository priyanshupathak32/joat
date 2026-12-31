package refs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The two pointer files have one valid form each. A branch name never leaves refs/heads.
func FuzzPointers(f *testing.F) {
	id := strings.Repeat("a", 64)
	f.Add([]byte("ref: refs/heads/main\n"))
	f.Add([]byte("ref: refs/heads/../../x\n"))
	f.Add([]byte(id + "\n"))
	f.Add([]byte(id))
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "refs", "heads"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{filepath.Join(dir, headFile), branchPath(dir, "b")} {
			if err := os.WriteFile(file, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if name, err := Head(dir); err == nil {
			if headPrefix+name+"\n" != string(data) || filepath.Dir(branchPath(dir, name)) != filepath.Join(dir, "refs", "heads") {
				t.Fatalf("HEAD %q names %q", data, name)
			}
		}
		if got, found, err := Branch(dir, "b"); err == nil && (!found || got+"\n" != string(data)) {
			t.Fatalf("branch %q holds %q, %v", data, got, found)
		}
	})
}
