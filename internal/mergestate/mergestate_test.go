package mergestate

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Reading a record must not cost the square of its length: someone else may have made it (ADR
// 0039). Eight times the length takes about 8 times as long; a search in the list took 64 times.
func TestReadOfALongRecord(t *testing.T) {
	id := strings.Repeat("a", 64)
	took := func(n int) time.Duration {
		s := &State{Ready: true, Ours: id, Theirs: id, Branch: "dev", Conflicts: map[string]string{}}
		for i := range n {
			p := fmt.Sprintf("some/folder/file-%06d", i)
			s.Touched = append(s.Touched, p)
			s.Conflicts[p] = id
		}
		dir := t.TempDir()
		if err := s.Write(dir); err != nil {
			t.Fatal(err)
		}
		best := time.Hour
		for range 3 { // the fastest one is the least disturbed one
			start := time.Now()
			if got, err := Read(dir); err != nil || len(got.Conflicts) != n {
				t.Fatal(err)
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	if small, large := took(8_000), took(64_000); large > 30*small {
		t.Errorf("8,000 lines took %v, 64,000 took %v", small, large)
	}
}
