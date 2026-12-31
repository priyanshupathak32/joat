package repack

import (
	"cmp"
	"slices"
	"strings"

	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// order sorts IDs so that similar objects are neighbours, because the writer of a pack looks for
// the base of a delta only among the last few objects. Versions of one file have the same name
// in some folder, so the name decides; then the size, largest first, because to remove
// something takes fewer instructions than to add it. The order never decides what is
// packed: every ID is in the result, also one that cannot be read.
func order(repoDir string, ids []string) []string {
	type object struct {
		id, kind, name string
		size           int
	}
	objects := make([]object, len(ids))
	names := map[string]string{} // ID -> its name in the first tree that has it
	for i, id := range ids {
		objects[i].id = id
		kind, body, err := store.Read(repoDir, id)
		if err != nil {
			continue // write reads it again and reports it
		}
		objects[i].kind, objects[i].size = kind, len(body)
		if kind != store.KindTree {
			continue
		}
		entries, err := tree.Decode(body)
		if err != nil {
			continue // it is packed all the same; fsck reports it
		}
		for _, e := range entries {
			if _, known := names[e.ID]; !known {
				// Copies: both are parts of one string that holds the whole tree, which would stay
				// in memory with them.
				names[strings.Clone(e.ID)] = strings.Clone(e.Name)
			}
		}
	}
	for i := range objects {
		objects[i].name = names[objects[i].id]
	}
	slices.SortFunc(objects, func(a, b object) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.name, b.name), cmp.Compare(b.size, a.size), cmp.Compare(a.id, b.id))
	})
	out := make([]string, len(objects))
	for i, o := range objects {
		out[i] = o.id
	}
	return out
}
