// Package packtest puts the objects of a test repository into packs. Only tests import it.
package packtest

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/priyanshupathak32/joat/internal/pack"
	"github.com/priyanshupathak32/joat/internal/store"
)

// All moves every stored object into one new pack, deletes the loose files, and returns the
// path of the pack. For an ID in damaged the pack gets other content, so that copy is corrupt.
func All(t testing.TB, repoDir string, damaged ...string) string {
	t.Helper()
	list, err := store.List(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	return Some(t, repoDir, list.IDs, damaged...)
}

// Some is All for a choice of objects.
func Some(t testing.TB, repoDir string, ids []string, damaged ...string) string {
	t.Helper()
	dir := filepath.Join(repoDir, store.PacksDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.CreateTemp(dir, "tmp-*")
	if err != nil {
		t.Fatal(err)
	}
	w, err := pack.NewWriter(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		kind, err := store.KindOf(repoDir, id)
		if err != nil {
			t.Fatal(err)
		}
		body, err := store.ReadObject(repoDir, kind, id)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(damaged, id) {
			body = append(body, "damaged"...)
		}
		if err := w.Add(id, kind, body); err != nil {
			t.Fatal(err)
		}
	}
	sum, err := w.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, store.PackName(sum))
	if err := os.Rename(f.Name(), path); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		loose := filepath.Join(repoDir, "objects", id[:2], id[2:])
		os.Chmod(loose, 0o644) // Windows does not delete a read-only file
		if err := os.Remove(loose); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	return path
}
