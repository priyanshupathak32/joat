package fsck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/priyanshupathak32/joat/internal/store"
)

// A pack whose list of objects cannot be read is a problem, even if nothing else is wrong.
func TestAnUnreadablePackIsAProblem(t *testing.T) {
	rd := t.TempDir()
	name := store.PackName(strings.Repeat("0", 64))
	if err := os.MkdirAll(filepath.Join(rd, store.PacksDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rd, store.PacksDir, name), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Check(rd)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(r.Problems, "\n"), name) {
		t.Errorf("problems = %q, want one about %s", r.Problems, name)
	}
}
