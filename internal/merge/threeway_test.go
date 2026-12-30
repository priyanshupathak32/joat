package merge

import (
	"reflect"
	"strings"
	"testing"
)

func TestCombineOnePathAtATime(t *testing.T) {
	type m = map[string]string
	cases := []struct {
		name                string
		base, ours, theirs  m
		want                m
		conflictPaths       []string
		wantReasonSubstring string
	}{
		{name: "nothing changed", base: m{"a": "1"}, ours: m{"a": "1"}, theirs: m{"a": "1"}, want: m{"a": "1"}},
		{name: "only theirs modified", base: m{"a": "1"}, ours: m{"a": "1"}, theirs: m{"a": "2"}, want: m{"a": "2"}},
		{name: "only ours modified", base: m{"a": "1"}, ours: m{"a": "2"}, theirs: m{"a": "1"}, want: m{"a": "2"}},
		{name: "only theirs added", base: m{}, ours: m{}, theirs: m{"n": "9"}, want: m{"n": "9"}},
		{name: "only ours added", base: m{}, ours: m{"n": "9"}, theirs: m{}, want: m{"n": "9"}},
		{name: "only theirs deleted", base: m{"a": "1"}, ours: m{"a": "1"}, theirs: m{}, want: m{}},
		{name: "only ours deleted", base: m{"a": "1"}, ours: m{}, theirs: m{"a": "1"}, want: m{}},
		{name: "same change on both sides", base: m{"a": "1"}, ours: m{"a": "2"}, theirs: m{"a": "2"}, want: m{"a": "2"}},
		{name: "same file added on both sides", base: m{}, ours: m{"n": "9"}, theirs: m{"n": "9"}, want: m{"n": "9"}},
		{name: "deleted on both sides", base: m{"a": "1"}, ours: m{}, theirs: m{}, want: m{}},
		{name: "different changes, different files", base: m{"a": "1", "b": "1"}, ours: m{"a": "2", "b": "1"}, theirs: m{"a": "1", "b": "3"}, want: m{"a": "2", "b": "3"}},
		{name: "no base at all (unrelated roots are refused earlier)", base: nil, ours: m{"a": "1"}, theirs: m{"b": "2"}, want: m{"a": "1", "b": "2"}},

		{name: "both modified differently", base: m{"a": "1"}, ours: m{"a": "2"}, theirs: m{"a": "3"}, conflictPaths: []string{"a"}, wantReasonSubstring: "changed differently"},
		{name: "modified here, deleted there", base: m{"a": "1"}, ours: m{"a": "2"}, theirs: m{}, conflictPaths: []string{"a"}, wantReasonSubstring: "deleted on the other"},
		{name: "deleted here, modified there", base: m{"a": "1"}, ours: m{}, theirs: m{"a": "2"}, conflictPaths: []string{"a"}, wantReasonSubstring: "deleted on the other"},
		{name: "added differently on both sides", base: m{}, ours: m{"n": "1"}, theirs: m{"n": "2"}, conflictPaths: []string{"n"}, wantReasonSubstring: "added differently"},
		{name: "ours made a file, theirs a folder", base: m{}, ours: m{"x": "1"}, theirs: m{"x/y": "2"}, conflictPaths: []string{"x"}, wantReasonSubstring: "file on one side and a folder"},
		{name: "theirs made a file, ours a folder, deeper", base: m{}, ours: m{"p/q/r": "1"}, theirs: m{"p/q": "2"}, conflictPaths: []string{"p/q"}, wantReasonSubstring: "file on one side and a folder"},
		{name: "a file with several paths under it is reported once", base: m{}, ours: m{"x": "1"}, theirs: m{"x/a": "2", "x/b": "3"}, conflictPaths: []string{"x"}, wantReasonSubstring: "file on one side and a folder"},
		{name: "theirs adds our name in another case", base: m{}, ours: m{"README": "1"}, theirs: m{"readme": "2"}, conflictPaths: []string{"readme"}, wantReasonSubstring: "letter case"},
		{name: "the same content does not help", base: m{}, ours: m{"README": "1"}, theirs: m{"readme": "1"}, conflictPaths: []string{"readme"}, wantReasonSubstring: "letter case"},
		{name: "a folder in another case", base: m{}, ours: m{"Dir/a": "1"}, theirs: m{"dir/b": "2"}, conflictPaths: []string{"dir/b"}, wantReasonSubstring: "letter case"},
		{name: "theirs renamed only the case", base: m{"README": "1"}, ours: m{"README": "1"}, theirs: m{"readme": "1"}, want: m{"readme": "1"}},
		{name: "ours renamed only the case", base: m{"README": "1"}, ours: m{"readme": "1"}, theirs: m{"README": "1"}, want: m{"readme": "1"}},
		{name: "ours already has both", base: m{"A": "1", "a": "2"}, ours: m{"A": "1", "a": "2"}, theirs: m{"A": "1", "a": "2", "b": "3"}, want: m{"A": "1", "a": "2", "b": "3"}},
		{name: "a path in conflict counts too", base: m{"README": "1"}, ours: m{"README": "2"}, theirs: m{"README": "3", "readme": "4"}, conflictPaths: []string{"README", "readme"}},
		{name: "one clean path and two conflicts, sorted", base: m{"a": "1", "b": "1", "c": "1"}, ours: m{"a": "2", "b": "2", "c": "1"}, theirs: m{"a": "3", "b": "3", "c": "9"}, conflictPaths: []string{"a", "b"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, conflicts := Combine(c.base, c.ours, c.theirs)
			var paths []string
			for _, cf := range conflicts {
				paths = append(paths, cf.Path)
			}
			if !reflect.DeepEqual(paths, c.conflictPaths) {
				t.Fatalf("conflicts = %v, want %v", conflicts, c.conflictPaths)
			}
			if len(c.conflictPaths) > 0 {
				if got != nil {
					t.Errorf("a result was returned together with conflicts: %v", got)
				}
				if c.wantReasonSubstring != "" && !strings.Contains(conflicts[0].Reason, c.wantReasonSubstring) {
					t.Errorf("reason = %q, want it to contain %q", conflicts[0].Reason, c.wantReasonSubstring)
				}
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("merged = %v, want %v", got, c.want)
			}
		})
	}
}

// The inputs must not be changed (a caller keeps using them for the index and the checkout).
func TestCombineDoesNotChangeItsInputs(t *testing.T) {
	base := map[string]string{"a": "1"}
	ours := map[string]string{"a": "2", "n": "1"}
	theirs := map[string]string{"a": "1", "m": "1"}
	Combine(base, ours, theirs)
	if !reflect.DeepEqual(base, map[string]string{"a": "1"}) ||
		!reflect.DeepEqual(ours, map[string]string{"a": "2", "n": "1"}) ||
		!reflect.DeepEqual(theirs, map[string]string{"a": "1", "m": "1"}) {
		t.Error("Combine changed an input map")
	}
}
