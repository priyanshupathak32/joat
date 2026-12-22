// Package merge implements "joat merge <branch>" (ADR 0023). This first version handles the
// two cases that need no combining of content: the branch is already part of the current
// history (nothing to do), or the current branch is part of the branch's history, so the
// current branch can simply move forward to it (a fast-forward). Two branches that have each
// gone their own way are refused until the three-way merge exists (story M001-M2b).
package merge

import (
	"errors"
	"fmt"
	"strings"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/textsafe"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// ErrDiverged is returned when each branch has commits the other lacks.
var ErrDiverged = errors.New("the branches have diverged")

// Result says what Merge did.
type Result struct {
	Branch      string // the branch that was merged in
	Current     string // the branch that was current
	UpToDate    bool   // nothing to do: Branch is already part of the current history
	FastForward bool   // the current branch moved forward to Branch's commit
	From, To    string // commit IDs the current branch moved between (From is "" on a branch with no commits)
	Written     int    // files created or changed
	Removed     int    // files deleted
}

// Merge merges branch into the current branch of the repository at project (the folder that
// contains .joat).
//
//   - branch is the current branch, or its commit is the current commit or one of its
//     ancestors: nothing changes (UpToDate).
//   - the current commit is an ancestor of branch's commit (or the current branch has no
//     commits yet): the working folder and index move to branch's files, then the current
//     branch moves to branch's commit (FastForward). The tree must be clean, and no
//     untracked item may be in the way: the same rules and the same code as checkout.
//   - otherwise: ErrDiverged, and nothing changes.
//
// The order of work for a fast-forward is checkout's, with the branch pointer in the place
// of HEAD: files, then index, then the branch last, with a compare-and-swap that fails if the
// branch moved in the meantime (refs.Update).
func Merge(project, branch string) (Result, error) {
	res := Result{Branch: branch}
	if err := refs.ValidBranch(branch); err != nil {
		return res, err
	}
	repoDir, err := repo.Check(project)
	if err != nil {
		return res, err
	}
	cur, err := refs.Head(repoDir)
	if err != nil {
		return res, err
	}
	res.Current = cur
	if strings.EqualFold(cur, branch) && cur != branch {
		// A case-insensitive file system would find the branch file under either spelling.
		return res, fmt.Errorf("%w: %s (the current branch is spelled %s)", checkout.ErrNoSuchBranch, textsafe.Quote(branch), textsafe.Quote(cur))
	}
	if cur == branch { // a branch merged into itself, also true on a fresh repository
		res.UpToDate = true
		return res, nil
	}
	targetID, found, err := refs.Branch(repoDir, branch)
	if err != nil {
		return res, err
	}
	if !found {
		return res, fmt.Errorf("%w: %s (see: joat branch)", checkout.ErrNoSuchBranch, textsafe.Quote(branch))
	}
	tip, err := commit.ReadTip(repoDir)
	if err != nil {
		return res, err
	}
	if tip.Branch != cur { // HEAD changed between the two reads (another process ran checkout)
		return res, fmt.Errorf("HEAD changed while merging (was %s, now %s); run the command again", textsafe.Quote(cur), textsafe.Quote(tip.Branch))
	}
	res.From, res.To = tip.Commit, targetID

	if tip.Commit != "" {
		g, err := commit.LoadGraph(repoDir, tip.Commit, targetID)
		if err != nil {
			return res, err
		}
		if g.IsAncestor(targetID, tip.Commit) { // includes "the same commit"
			res.UpToDate = true
			return res, nil
		}
		if !g.IsAncestor(tip.Commit, targetID) {
			return res, fmt.Errorf("%w: %s and %s each have commits the other lacks (a three-way merge is not built yet)",
				ErrDiverged, textsafe.Quote(cur), textsafe.Quote(branch))
		}
	}

	// A fast-forward. The tree must be clean, so only the difference between the two commits
	// needs to change.
	if err := checkout.RequireClean(project); err != nil {
		return res, err
	}
	// The branch update must be possible BEFORE any file changes: a stale lock file (a crash
	// left one) would otherwise be found only after the working folder and the index had
	// moved, leaving a tree that looks like uncommitted changes. This is a preflight, not a
	// reservation (see refs.CheckUpdate); the real Update below can still lose a race.
	if err := refs.CheckUpdate(repoDir, cur, tip.Commit); err != nil {
		return res, err
	}
	var from map[string]string
	if tip.Commit != "" {
		if from, err = tree.Flatten(repoDir, tip.Tree); err != nil {
			return res, fmt.Errorf("branch %s: %w", cur, err)
		}
	}
	tc, err := commit.Read(repoDir, targetID)
	if err != nil {
		return res, fmt.Errorf("branch %s: %w", branch, err)
	}
	to, err := tree.Flatten(repoDir, tc.Tree)
	if err != nil {
		return res, fmt.Errorf("branch %s: %w", branch, err)
	}
	res.Written, res.Removed, err = checkout.MoveTo(project, from, to, "branch "+branch)
	if err != nil {
		return res, err
	}
	// The branch moves last: it is what makes the merge official. A stale lock or a moved
	// branch was ruled out above; if another process takes the lock or commits in the few
	// milliseconds since, this fails and the files are already the new ones; status then
	// shows the difference (a known gap, as in ADR 0017).
	if err := refs.Update(repoDir, cur, tip.Commit, targetID); err != nil {
		// Update's own text talks about committing; say what state the repository is in now.
		return res, fmt.Errorf("the working folder and index now hold the files of %s, but branch %s did not move: %w",
			textsafe.Quote(branch), textsafe.Quote(cur), err)
	}
	res.FastForward = true
	return res, nil
}
