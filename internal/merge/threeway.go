package merge

import (
	"maps"
	"slices"
	"strings"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/textsafe"
)

// Conflict is a path on which the two sides cannot be combined without a person deciding.
type Conflict struct {
	Path   string
	Reason string
}

// Reasons a path conflicts.
const (
	reasonBothChanged  = "changed differently on both sides"
	reasonModifyDelete = "changed on one side and deleted on the other"
	reasonBothAdded    = "added differently on both sides"
	reasonFileFolder   = "a file on one side and a folder on the other"
	reasonCase         = "differs only in letter case from "
)

// Combine merges two snapshots that both descend from base (ADR 0024). Each argument maps a
// path to the blob ID of its file, and a path that is absent from a map does not exist in
// that snapshot. It works one path at a time, and never looks inside files:
//
//   - ours and theirs agree (the same file, or both absent): that is the result.
//   - only theirs differs from base: take theirs (an addition, a change or a deletion).
//   - only ours differs from base: take ours.
//   - both differ from base, in different ways: a conflict.
//
// After that, a result that holds both a file "a" and a file "a/b" is a conflict on "a"
// (one side made it a file, the other a folder). A path that comes from theirs and differs
// only in letter case from one of ours is a conflict too (ADR 0030). When there are conflicts the returned map
// is nil: a half-combined result must never be used. Conflicts are sorted by path.
func Combine(base, ours, theirs map[string]string) (map[string]string, []Conflict) {
	merged, conflicts := combine(base, ours, theirs)
	if len(conflicts) > 0 {
		return nil, conflicts
	}
	return merged, nil
}

// combine is Combine, but it also returns the paths it could combine when there are
// conflicts, for the line merge to complete. A path in conflict is not in the map.
func combine(base, ours, theirs map[string]string) (map[string]string, []Conflict) {
	paths := make(map[string]struct{}, len(ours)+len(theirs))
	for p := range base {
		paths[p] = struct{}{}
	}
	for p := range ours {
		paths[p] = struct{}{}
	}
	for p := range theirs {
		paths[p] = struct{}{}
	}

	merged := make(map[string]string, len(paths))
	var conflicts []Conflict
	for p := range paths {
		b, inBase := base[p]
		o, inOurs := ours[p]
		t, inTheirs := theirs[p]
		same := func(x string, xin bool, y string, yin bool) bool { return xin == yin && x == y }

		var id string
		var present bool
		switch {
		case same(o, inOurs, t, inTheirs):
			id, present = o, inOurs
		case same(b, inBase, o, inOurs): // we did not touch it: theirs wins
			id, present = t, inTheirs
		case same(b, inBase, t, inTheirs): // they did not touch it: ours wins
			id, present = o, inOurs
		default:
			reason := reasonBothChanged
			switch {
			case !inBase:
				reason = reasonBothAdded
			case !inOurs || !inTheirs:
				reason = reasonModifyDelete
			}
			conflicts = append(conflicts, Conflict{Path: p, Reason: reason})
			continue
		}
		if present {
			merged[p] = id
		}
	}

	// A path that is a file must not also be a folder. Checking every proper parent folder
	// of every result path finds each such clash on the file's path (once per path under it;
	// the duplicates are removed below).
	for p := range merged {
		for rest := p; ; {
			i := strings.LastIndexByte(rest, '/')
			if i < 0 {
				break
			}
			rest = rest[:i]
			if _, isFile := merged[rest]; isFile {
				conflicts = append(conflicts, Conflict{Path: rest, Reason: reasonFileFolder})
			}
		}
	}

	// Names that differ only in case. What ours already holds is accepted as it is; only what
	// the merge adds is checked. A path in conflict stays in the result, so it counts as well.
	names := index.Spellings{}
	for p := range ours {
		if _, kept := merged[p]; kept {
			names.AddExisting(p)
		}
	}
	for _, c := range conflicts {
		names.AddExisting(c.Path)
	}
	for _, p := range slices.Sorted(maps.Keys(merged)) {
		if _, had := ours[p]; had {
			continue
		}
		if _, clash := names.Add(p); clash != "" {
			conflicts = append(conflicts, Conflict{Path: p, Reason: reasonCase + textsafe.Quote(clash)})
		}
	}

	if len(conflicts) > 0 {
		slices.SortFunc(conflicts, func(a, b Conflict) int { return strings.Compare(a.Path, b.Path) })
		conflicts = slices.CompactFunc(conflicts, func(a, b Conflict) bool { return a.Path == b.Path })
	}
	return merged, conflicts
}
