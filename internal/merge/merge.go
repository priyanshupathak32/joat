// Package merge implements "joat merge <branch>" (ADR 0023, ADR 0024). Three cases:
//
//   - the branch is already part of the current history: nothing to do;
//   - the current branch is part of the branch's history: the current branch simply moves
//     forward to it (a fast-forward, ADR 0023);
//   - the two have each gone their own way: a three-way merge at the level of whole files
//     (ADR 0024), recorded as a merge commit with two parents. A text file both sides changed
//     is merged line by line (ADR 0025); where the changes overlap, it is left with conflict
//     markers for a person to finish or abort (ADR 0026). Any other conflict refuses and
//     changes nothing.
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
	"github.com/priyanshupathak32/joat/internal/diff"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/mergestate"
	"github.com/priyanshupathak32/joat/internal/operation"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/textsafe"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// ErrDiverged is returned when each branch has commits the other lacks and they share no
// history at all, so there is nothing to merge them against.
var ErrDiverged = errors.New("the branches have diverged")

// ErrConflicts is returned when both sides changed the same path and the changes cannot be
// combined. If Result.Conflicts is empty, Merge changed nothing; otherwise it left those
// files with conflict markers. The error text names up to five paths.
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
	Branch      string   // the branch that was merged in
	Current     string   // the branch that was current
	UpToDate    bool     // nothing to do: Branch is already part of the current history
	FastForward bool     // the current branch moved forward to Branch's commit
	Merged      bool     // a merge commit with two parents was created
	From, To    string   // commit IDs the current branch moved between (From is "" on a branch with no commits); To is the new merge commit after a merge
	Base        string   // the merge base (set for a merge commit)
	Written     int      // files created or changed
	Removed     int      // files deleted
	Conflicts   []string // files left with conflict markers; no commit was made
	Unstaged    []string // by Abort: staged entries dropped because they clashed with a restored file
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
	if st, err := commit.PendingMerge(repoDir); err != nil {
		return res, err
	} else if st != nil {
		return res, mergestate.ErrInProgress
	}
	cur, err := refs.Head(repoDir)
	if err != nil {
		return res, err
	}
	res.Current = cur
	if err := checkout.CheckCurrent(repoDir, cur, branch); err != nil {
		return res, err
	}
	if cur == branch { // a branch merged into itself, also true on a fresh repository
		res.UpToDate = true
		return res, nil
	}
	targetID, err := checkout.FindBranch(repoDir, branch)
	if err != nil {
		return res, err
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
	// moved, and everything would have to be put back. This is a preflight, not a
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
	// The branch moves last: it is what makes the merge official. A stale lock or a moved
	// branch was ruled out above. If the lock file appears in the few milliseconds since, this
	// fails and Change puts the files back. If something that ignores the operation
	// lock moved the branch, it is unclear what to go back to, and the error says so (ADR 0036).
	rec := operation.Record{Command: operation.Merge, Branch: cur, Commit: tip.Commit, Target: branch, TargetCommit: targetID}
	res.Written, res.Removed, err = checkout.Change(project, rec, from, to, "branch "+branch, func() error {
		return moveBranch(repoDir, cur, tip.Commit, targetID)
	})
	if err != nil {
		return res, err
	}
	res.FastForward = true
	return res, nil
}

// mergeThreeWay is the case where both branches have commits the other lacks (ADR 0024).
// Everything that can fail is checked before the first file changes: the message and time,
// the merge base, a clean tree, the branch update, the combination of the three snapshots,
// and for a merge commit the author. With conflicting lines it stops in stopOnConflicts.
// Then, in this order: the new trees and the merge commit are written (unreferenced objects
// until the very end), the working folder and the index move to the combined files, and the
// current branch moves to the merge commit last.
func mergeThreeWay(project, repoDir string, g *commit.Graph, tip commit.Tip, theirsID string, res Result, opt Options) (Result, error) {
	cur, branch := res.Current, res.Branch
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

	merged, conflicts := combine(baseFiles, ours, theirs)
	marked := map[string]string{} // path -> blob of the text with conflict markers
	if len(conflicts) > 0 {
		if marked, err = mergeLines(repoDir, baseFiles, ours, theirs, merged, conflicts, cur, branch); err != nil {
			return res, err
		}
	}
	if len(marked) > 0 {
		return stopOnConflicts(project, repoDir, ours, merged, marked, res, mergestate.State{
			Ours: tip.Commit, Theirs: theirsID, Branch: branch, Message: message,
		})
	}
	if err := opt.Author.Validate(); err != nil {
		return res, fmt.Errorf("a merge commit needs an author (the command line reads JOAT_AUTHOR_NAME and JOAT_AUTHOR_EMAIL): %w", err)
	}

	ix := index.New()
	for _, p := range slices.Sorted(maps.Keys(merged)) {
		// A commit must not name a blob that is missing, even for a file the merge leaves alone.
		// tree.Build refuses that too, but cannot say that the working folder has the content.
		if ok, err := store.Exists(repoDir, merged[p]); !ok {
			if err == nil {
				err = fmt.Errorf("%w: %s", store.ErrNotFound, merged[p])
			}
			err = checkout.ExplainUnreadable(ours, merged[p], err)
			return res, fmt.Errorf("the merge of branch %s: file %s: %w", branch, textsafe.Quote(p), err)
		}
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

	// The commit being written to the working folder is the new one, not theirs.
	rec := operation.Record{Command: operation.Merge, Branch: cur, Commit: tip.Commit, Target: branch, TargetCommit: mergeID}
	res.Written, res.Removed, err = checkout.Change(project, rec, ours, merged, "the merge of branch "+branch, func() error {
		return moveBranch(repoDir, cur, tip.Commit, mergeID)
	})
	if err != nil {
		return res, err
	}
	res.Merged, res.To = true, mergeID
	return res, nil
}

// moveBranch is the last step of a merge. refs.Update speaks to a person who is committing, and
// says to run the command again; here the files are already changed, so that would be wrong.
func moveBranch(repoDir, branch, from, to string) error {
	err := refs.Update(repoDir, branch, from, to)
	if errors.Is(err, refs.ErrMoved) {
		return fmt.Errorf("%w: something else changed %s during the merge; the working folder and index hold the merged files", refs.ErrMoved, textsafe.Quote(branch))
	}
	if err != nil {
		return fmt.Errorf("branch %s was not updated: %w", textsafe.Quote(branch), err)
	}
	return nil
}

// mergeLines merges, line by line, the files both sides changed. Results without overlaps
// are added to merged; the others are returned as marked-up blobs. If any conflict is not
// such a file (deleted on one side, file against folder) or cannot be read as lines
// (binary, too large), it returns an error for all of them and the working folder is not
// touched. Blobs written before a late refusal are unreferenced and harmless.
func mergeLines(repoDir string, base, ours, theirs, merged map[string]string, conflicts []Conflict, cur, branch string) (map[string]string, error) {
	for _, c := range conflicts {
		if c.Reason != reasonBothChanged && c.Reason != reasonBothAdded {
			return nil, conflictError(conflicts)
		}
	}
	read := func(id string) (string, error) {
		if id == "" { // added on both sides: there is no base version
			return "", nil
		}
		b, err := store.ReadBlobUpTo(repoDir, id, diff.MaxMergeBytes)
		return string(b), err
	}
	marked := map[string]string{}
	for i, c := range conflicts {
		var texts [3]string
		for j, id := range []string{base[c.Path], ours[c.Path], theirs[c.Path]} {
			t, err := read(id)
			if errors.Is(err, store.ErrTooLarge) { // for a merge by lines, not for the store
				conflicts[i].Reason += ", " + diff.ErrTooLarge.Error()
				return nil, conflictError(conflicts)
			}
			if err != nil {
				return nil, fmt.Errorf("file %s: %w", textsafe.Quote(c.Path), checkout.ExplainUnreadable(ours, id, err))
			}
			texts[j] = t
		}
		text, n, err := diff.Merge3(texts[0], texts[1], texts[2], cur, branch)
		if errors.Is(err, diff.ErrBinary) || errors.Is(err, diff.ErrTooLarge) {
			conflicts[i].Reason += ", " + err.Error()
			return nil, conflictError(conflicts)
		}
		if err != nil {
			return nil, fmt.Errorf("file %s: %w", textsafe.Quote(c.Path), err)
		}
		id, err := store.WriteBlob(repoDir, []byte(text))
		if err != nil {
			return nil, err
		}
		if n == 0 {
			merged[c.Path] = id
		} else {
			marked[c.Path] = id
		}
	}
	return marked, nil
}

// stopOnConflicts puts the merge result, markers included, into the working folder and the
// index, records the merge, and leaves the branch where it is. The record is written after
// every check and before the first file changes, as "started"; it becomes "ready" (and can be
// committed) only once everything is in place.
func stopOnConflicts(project, repoDir string, ours, merged, marked map[string]string, res Result, st mergestate.State) (Result, error) {
	maps.Copy(merged, marked)
	st.Conflicts = marked
	for p, id := range merged {
		if ours[p] != id {
			st.Touched = append(st.Touched, p)
		}
	}
	for p := range ours {
		if _, ok := merged[p]; !ok {
			st.Touched = append(st.Touched, p)
		}
	}
	slices.Sort(st.Touched)

	recorded := false
	written, removed, err := checkout.MoveToAfter(project, ours, merged, "the merge of branch "+st.Branch, func() error {
		err := st.Write(repoDir)
		recorded = err == nil
		return err
	})
	if err == nil {
		st.Ready = true
		err = st.Write(repoDir)
	}
	if err != nil {
		if recorded {
			return res, fmt.Errorf("the merge stopped part way; undo it with joat merge --abort: %w", err)
		}
		return res, err
	}
	res.Written, res.Removed, res.Conflicts = written, removed, st.ConflictPaths()
	var named []string
	for i, p := range res.Conflicts {
		if i == maxNamed {
			named = append(named, fmt.Sprintf("and %d more", len(res.Conflicts)-maxNamed))
			break
		}
		named = append(named, textsafe.Quote(p))
	}
	return res, fmt.Errorf("%w: fix the marked lines in %s, then joat add and joat commit; or joat merge --abort", ErrConflicts, strings.Join(named, ", "))
}

// ErrNoMerge is returned by Abort when there is no unfinished merge.
var ErrNoMerge = errors.New("there is no merge to abort")

// Abort undoes a merge that stopped on conflicts: every path the merge changed goes back to
// the current commit's version, in the working folder and the index, and the record is
// removed. Edits made to those paths since the merge are discarded, but a copy of them stays in
// the repository; other files and other
// staged changes are kept. It refuses, before changing anything, if something is in the way.
//
// It also undoes a merge without conflicts that was interrupted (ADR 0036). There, edits are
// not expected, so it refuses instead of discarding them (checkout.Abort).
//
// discarding is called before the first change, with the discarded files whose content was not
// stored until then and the IDs under which it is now (ADR 0039).
func Abort(project string, discarding func([]checkout.Copy)) (Result, error) {
	return abort(project, discarding, func() error { return nil })
}

// abort is Abort with a hook that runs after the files are restored and before the record is
// deleted, so that a test can stop there the way a crash would.
func abort(project string, discarding func([]checkout.Copy), beforeRemove func() error) (Result, error) {
	var res Result
	repoDir, err := repo.Check(project)
	if err != nil {
		return res, err
	}
	if rec, complete, err := checkout.Unfinished(repoDir); err != nil {
		return res, err
	} else if complete { // only its record is left; there may be a later merge to abort
		if err := checkout.CheckUnfinished(repoDir); err != nil {
			return res, err
		}
	} else if rec != nil {
		undone, err := checkout.Abort(project, operation.Merge)
		if err != nil {
			return res, err
		}
		res.Branch, res.Current, res.To = undone.Target, undone.Branch, undone.Commit
		res.Written, res.Removed = undone.Written, undone.Removed
		return res, nil
	}
	st, err := commit.PendingMerge(repoDir)
	if err != nil {
		return res, err
	}
	if st == nil {
		return res, ErrNoMerge
	}
	res.Branch = st.Branch
	tip, err := commit.ReadTip(repoDir)
	if err != nil {
		return res, err
	}
	res.Current, res.To = tip.Branch, tip.Commit
	head, err := tree.Flatten(repoDir, tip.Tree)
	if err != nil {
		return res, fmt.Errorf("branch %s: %w", tip.Branch, err)
	}
	done, err := checkout.Restore(project, st.Touched, head, func(kept []checkout.Copy) error {
		discarding(kept)
		// From here until the record is gone, the files are a mix that must never be
		// committed: restored files would otherwise look like resolved ones.
		st.Ready = false
		return st.Write(repoDir)
	})
	if err != nil {
		return res, err
	}
	res.Written, res.Removed, res.Unstaged = done.Written, done.Removed, done.Dropped
	if err := beforeRemove(); err != nil {
		return res, err
	}
	return res, mergestate.Remove(repoDir)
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
