package store

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// An object file under the ID that belongs to its content: only the header and the size can be
// wrong then. What is accepted is what WriteObject would have written.
func FuzzLooseObject(f *testing.F) {
	f.Add([]byte("blob 5\x00hello"))
	f.Add([]byte("tree 0\x00"))
	f.Add([]byte("blob 05\x00hello"))
	f.Add([]byte("blob 99999999999999999999\x00"))
	f.Add([]byte("no header"))
	f.Fuzz(func(t *testing.T, content []byte) {
		sum := sha256.Sum256(content)
		id := hex.EncodeToString(sum[:])
		var file bytes.Buffer
		zw := zlib.NewWriter(&file)
		zw.Write(content)
		zw.Close()
		if kind, body, err := readFile(t, id, file.Bytes()); err == nil && fmt.Sprintf("%s %d\x00%s", kind, len(body), body) != string(content) {
			t.Fatalf("%q read as %s %q", content, kind, body)
		}
		// KindOf looks at the start only, so it may accept more, but never says something else.
		if kind, _, err := readFile(t, id, file.Bytes()); err == nil {
			if quick, err := KindOf(lastRepo, id); err != nil || quick != kind {
				t.Fatalf("%q: KindOf says %q, %v; want %s", content, quick, err, kind)
			}
		} else if quick, err := KindOf(lastRepo, id); err == nil && !bytes.HasPrefix(content, []byte(quick+" ")) {
			t.Fatalf("%q: KindOf says %q", content, quick)
		}
		// The same bytes without compression: any file must give an error, not a panic.
		if _, _, err := readFile(t, id, content); err == nil {
			t.Fatalf("%q is not an object", content)
		}
	})
}

var lastRepo string // the repository that readFile made last

func readFile(t *testing.T, id string, b []byte) (kind string, body []byte, err error) {
	repo := t.TempDir()
	lastRepo = repo
	path := objectPath(repo, id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return Read(repo, id)
}
