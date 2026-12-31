// Package packtest puts the objects of a test repository into packs. Only tests import it.
package packtest

import (
	"encoding/binary"
	"errors"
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

// Whole is All without deltas.
func Whole(t testing.TB, repoDir string) string {
	t.Helper()
	list, err := store.List(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	return write(t, repoDir, list.IDs, true)
}

// Some is All for a choice of objects.
func Some(t testing.TB, repoDir string, ids []string, damaged ...string) string {
	t.Helper()
	return write(t, repoDir, ids, false, damaged...)
}

func write(t testing.TB, repoDir string, ids []string, whole bool, damaged ...string) string {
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
	w.Whole = whole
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
	if err := errors.Join(f.Close(), os.Chmod(f.Name(), 0o444)); err != nil { // read-only, like a real one
		t.Fatal(err)
	}
	path := filepath.Join(dir, store.PackName(sum))
	if _, err := os.Stat(path); err == nil {
		// The same objects are packed already, and Windows does not replace a read-only file.
		err = errors.Join(os.Chmod(path, 0o644), os.Remove(path))
		if err != nil {
			t.Fatal(err)
		}
	}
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

// FalseSize makes a pack whose only object, id, says that it has a terabyte, and deletes the
// loose file.
func FalseSize(t testing.TB, repoDir, id string) {
	t.Helper()
	path := Some(t, repoDir, []string{id}, id)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The entry starts after the 12 bytes of the header: the type, then the size.
	_, n := binary.Uvarint(b[13:])
	huge := binary.AppendUvarint(nil, 1<<40)
	b = slices.Concat(b[:13], huge, b[13+n:])
	if err := errors.Join(os.Remove(path), os.WriteFile(path, b, 0o644)); err != nil {
		t.Fatal(err)
	}
}
