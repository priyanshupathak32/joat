package mergestate

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Reading a record must not cost the square of its length: someone else may have made it (ADR
// 0039). Now this takes a fraction of a second; a search in the list took about a minute.
func TestReadOfALongRecord(t *testing.T) {
	id := strings.Repeat("a", 64)
	s := &State{Ready: true, Ours: id, Theirs: id, Branch: "dev", Conflicts: map[string]string{}}
	const n = 200_000
	for i := range n {
		p := fmt.Sprintf("some/folder/file-%06d", i)
		s.Touched = append(s.Touched, p)
		s.Conflicts[p] = id
	}
	dir := t.TempDir()
	if err := s.Write(dir); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	got, err := Read(dir)
	if err != nil || len(got.Conflicts) != n {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Errorf("it took %v", d)
	}
}
