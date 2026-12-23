package commit

import (
	"fmt"
	"slices"
	"strings"

	"github.com/priyanshupathak32/joat/internal/diff"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/mergestate"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/textsafe"
)

// PendingMerge returns the unfinished merge of the repository at repoDir, or nil (ADR 0026).
// A record left behind after its merge commit was made (a crash between moving the branch
// and deleting the record) is removed and reported as no merge.
func PendingMerge(repoDir string) (*mergestate.State, error) {
	st, err := mergestate.Read(repoDir)
	if err != nil || st == nil {
		return nil, err
	}
	tip, err := ReadTip(repoDir)
	if err != nil {
		return nil, err
	}
	if tip.Commit != "" && tip.Commit != st.Ours {
		c, err := Read(repoDir, tip.Commit)
		if err != nil {
			return nil, err
		}
		if slices.Equal(c.Parents, []string{st.Ours, st.Theirs}) {
			return nil, mergestate.Remove(repoDir)
		}
	}
	return st, nil
}

// Unresolved returns the conflicted files that are not resolved yet, sorted: the staged
// version is still the one the merge wrote, or it still has one of the merge's marker
// lines. current is the branch being merged into.
func Unresolved(repoDir string, st *mergestate.State, ix *index.Index, current string) ([]string, error) {
	// Trimmed like the lines below: a branch name may itself end in white space.
	opening, closing := diff.Markers(current, st.Branch)
	opening, closing = strings.TrimSpace(opening), strings.TrimSpace(closing)
	var out []string
	for _, p := range st.ConflictPaths() {
		e, ok := ix.Get(p)
		if !ok {
			continue // removed from the index: that is a decision too
		}
		if e.ID == st.Conflicts[p] {
			out = append(out, p)
			continue
		}
		content, err := store.ReadBlob(repoDir, e.ID)
		if err != nil {
			return nil, fmt.Errorf("file %s: %w", textsafe.Quote(p), err)
		}
		for _, line := range strings.Split(string(content), "\n") {
			// Spaces around a marker (an editor indenting it) do not make it resolved.
			if line = strings.TrimSpace(line); line == opening || line == closing {
				out = append(out, p)
				break
			}
		}
	}
	return out, nil
}
