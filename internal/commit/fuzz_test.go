package commit

import (
	"bytes"
	"strings"
	"testing"
)

// What Decode accepts is exactly what Encode writes: one commit has one form, and so one ID.
func FuzzDecode(f *testing.F) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	f.Add([]byte("tree " + a + "\nauthor A B <a@b.c> 1 +0100\n\nmessage\n"))
	f.Add([]byte("tree " + a + "\nparent " + a + "\nparent " + b + "\nauthor A <a@b.c> 1767182400 -0330\n\nsubject\n\nbody\n"))
	f.Add([]byte("tree " + a + "\nauthor <> 1 +0000\n\nx"))
	f.Fuzz(func(t *testing.T, body []byte) {
		c, err := Decode(body)
		if err != nil {
			return
		}
		if again, err := Encode(c); err != nil || !bytes.Equal(again, body) {
			t.Fatalf("%q becomes %q, %v", body, again, err)
		}
	})
}
