// Package merge implements "joat merge <branch>" (ADR 0023, ADR 0024). Three cases:
//
//   - the branch is already part of the current history: nothing to do;
//   - the current branch is part of the branch's history: the current branch simply moves
//     forward to it (a fast-forward, ADR 0023);
//   - the two have each gone their own way: a three-way merge at the level of whole files
//     (ADR 0024), recorded as a merge commit with two parents. If both sides changed the same
//     path differently it refuses and changes nothing.
package merge

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/textsafe"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// ErrDiverged is returned when each branch has commits the other lacks and they share no
// history at all, so there is nothing to merge them against.
var ErrDiverged = errors.New("the branches have diverged")

// ErrConflicts is returned when both sides changed the same path differently. The error text
// names up to five of them; Merge changed nothing.
var ErrConflicts = errors.New("merge conflicts")

// maxNamed caps how many conflicting paths an error names.
const maxNamed = 5

// Options is what a merge commit needs. It is not used for "up to date" or a fast-forward,
// which create no commit.
type Options struct {
	Author  commit.Identity
	Message string    // "" means "Merge branch '<name>'"
	Now     time.Time // the commit time
}

// Result says what Merge did.
type Result struct {
	Branch      string // the branch that was merged in
	Current     string // the branch that was current
	UpToDate    bool   // nothing to do: Branch is already part of the current history
	FastForward bool   // the current branch moved forward to Branch's commit
	Merged      bool   // a merge commit with two parents was created
	From, To    string // commit IDs the current branch moved between (From is "" on a branch with no commits); To is the new merge commit after a merge
	Base        string // the merge base (set for a merge commit)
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
//   - otherwise a three-way merge (mergeThreeWay): ErrDiverged if the histories are unrelated,
//     ErrConflicts if both sides changed a path differently; otherwise a merge commit.
//
// The order of work for a fast-forward is checkout's, with the branch pointer in the place
// of HEAD: files, then index, then the branch last, with a compare-and-swap that fails if the
// branch moved in the meantime (refs.Update).
func Merge(project, branch string, opt Options) (Result, error) {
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
			return mergeThreeWay(project, repoDir, g, tip, targetID, res, opt)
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

// mergeThreeWay is the case where both branches have commits the other lacks (ADR 0024).
// Everything that can fail is checked before the first file changes: the author and message,
// the merge base, a clean tree, the branch update, the combination of the three snapshots.
// Then, in this order: the new trees and the merge commit are written (unreferenced objects
// until the very end), the working folder and the index move to the combined files, and the
// current branch moves to the merge commit last.
func mergeThreeWay(project, repoDir string, g *commit.Graph, tip commit.Tip, theirsID string, res Result, opt Options) (Result, error) {
	cur, branch := res.Current, res.Branch
	if err := opt.Author.Validate(); err != nil {
		return res, fmt.Errorf("a merge commit needs an author (the command line reads JOAT_AUTHOR_NAME and JOAT_AUTHOR_EMAIL): %w", err)
	}
	msg := opt.Message
	if msg == "" {
		msg = "Merge branch '" + branch + "'"
	}
	message, err := commit.NormalizeMessage(msg)
	if err != nil {
		return res, err
	}
	seconds, zone, err := commit.Stamp(opt.Now)
	if err != nil {
		return res, err
	}

	base, err := g.MergeBase(tip.Commit, theirsID)
	if errors.Is(err, commit.ErrNoMergeBase) {
		return res, fmt.Errorf("%w: %s and %s have no history in common", ErrDiverged, textsafe.Quote(cur), textsafe.Quote(branch))
	}
	if err != nil {
		return res, err
	}
	res.Base = base

	if err := checkout.RequireClean(project); err != nil {
		return res, err
	}
	if err := refs.CheckUpdate(repoDir, cur, tip.Commit); err != nil {
		return res, err
	}

	flat := func(what, commitID string) (map[string]string, error) {
		c, err := commit.Read(repoDir, commitID)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		files, err := tree.Flatten(repoDir, c.Tree)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		return files, nil
	}
	baseFiles, err := flat("merge base", base)
	if err != nil {
		return res, err
	}
	ours, err := flat("branch "+cur, tip.Commit)
	if err != nil {
		return res, err
	}
	theirs, err := flat("branch "+branch, theirsID)
	if err != nil {
		return res, err
	}

	merged, conflicts := Combine(baseFiles, ours, theirs)
	if len(conflicts) > 0 {
		return res, conflictError(conflicts)
	}

	ix := index.New()
	for _, p := range slices.Sorted(maps.Keys(merged)) {
		if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: merged[p]}); err != nil {
			return res, err
		}
	}
	root, err := tree.Build(repoDir, ix)
	if err != nil {
		return res, err
	}
	mergeID, err := commit.Write(repoDir, commit.Commit{
		Tree: root, Parents: []string{tip.Commit, theirsID}, Author: opt.Author,
		Time: seconds, Zone: zone, Message: message,
	})
	if err != nil {
		return res, err
	}

	res.Written, res.Removed, err = checkout.MoveTo(project, ours, merged, "the merge of branch "+branch)
	if err != nil {
		return res, err
	}
	if err := refs.Update(repoDir, cur, tip.Commit, mergeID); err != nil {
		return res, fmt.Errorf("the working folder and index now hold the merged files, but branch %s did not move: %w", textsafe.Quote(cur), err)
	}
	res.Merged, res.To = true, mergeID
	return res, nil
}

// conflictError names up to maxNamed conflicting paths, with the reason for each, and says
// how many more there are. Paths go through textsafe.Quote: they come from stored trees.
func conflictError(cs []Conflict) error {
	var parts []string
	for i, c := range cs {
		if i == maxNamed {
			parts = append(parts, fmt.Sprintf("and %d more", len(cs)-maxNamed))
			break
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", textsafe.Quote(c.Path), c.Reason))
	}
	return fmt.Errorf("%w: %d path(s) changed on both sides, nothing was changed: %s", ErrConflicts, len(cs), strings.Join(parts, "; "))
}
