package tree

import (
	"bytes"
	"strings"
	"testing"
)

// What Decode accepts is exactly what Encode writes: one tree has one form, and so one ID.
func FuzzDecode(f *testing.F) {
	id := strings.Repeat("a", 64)
	f.Add([]byte(""))
	f.Add([]byte("100644 " + id + " a.txt\n040000 " + id + " sub\n"))
	f.Add([]byte("100644 " + id + " b\n100644 " + id + " a\n"))
	f.Add([]byte("100644 " + id + " ../x\n"))
	f.Fuzz(func(t *testing.T, body []byte) {
		entries, err := Decode(body)
		if err != nil {
			return
		}
		if again, err := Encode(entries); err != nil || !bytes.Equal(again, body) {
			t.Fatalf("%q becomes %q, %v", body, again, err)
		}
	})
}
