package commit

import (
	"errors"
	"fmt"
	"slices"

	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/textsafe"
)

// Errors returned by DeleteBranch.
var (
	ErrCurrentBranch = refs.ErrCurrent
	ErrNoBranch      = errors.New("no such branch")
	ErrNotMerged     = errors.New("branch is not merged")
)

// DeleteBranch deletes a branch whose commits are all in the history of the current branch,
// and returns the commit it pointed at (ADR 0028). It lives here and not in package refs
// because the answer needs the commit graph.
func DeleteBranch(repoDir, name string) (string, error) {
	if err := refs.ValidBranch(name); err != nil {
		return "", err
	}
	tip, err := ReadTip(repoDir)
	if err != nil {
		return "", err
	}
	// refs.Delete checks this again under its lock; here it comes before the slower checks.
	if current, err := refs.IsCurrent(repoDir, name); err != nil {
		return "", err
	} else if current {
		return "", fmt.Errorf("%w: %s", ErrCurrentBranch, textsafe.Quote(tip.Branch))
	}
	// The listing has the stored spelling; opening the file would accept any letter case there.
	names, err := refs.List(repoDir)
	if err != nil {
		return "", err
	}
	if !slices.Contains(names, name) {
		return "", fmt.Errorf("%w: %s (see: joat branch)", ErrNoBranch, textsafe.Quote(name))
	}
	id, found, err := refs.Branch(repoDir, name)
	if err != nil {
		return "", err
	}
	if !found { // deleted since it was listed
		return "", fmt.Errorf("%w: %s", ErrNoBranch, textsafe.Quote(name))
	}
	merged := false
	if tip.Commit != "" {
		g, err := LoadGraph(repoDir, tip.Commit)
		if err != nil {
			return "", err
		}
		merged = g.Has(id) // the graph holds exactly the current commit and its ancestors
	}
	if !merged {
		return "", fmt.Errorf("%w: %s has commits that %s does not; merge it first", ErrNotMerged, textsafe.Quote(name), textsafe.Quote(tip.Branch))
	}
	if err := refs.Delete(repoDir, name, id); err != nil {
		return "", err
	}
	return id, nil
}
