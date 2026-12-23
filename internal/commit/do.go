package commit

import (
	"errors"
	"fmt"
	"time"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/mergestate"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/textsafe"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// ErrNothingToCommit is returned by Do when there is nothing new to record.
var ErrNothingToCommit = errors.New("nothing to commit")

// ErrUnresolved is returned by Do while a merge still has conflicted files.
var ErrUnresolved = errors.New("unresolved conflicts")

// Input is what the person gives to "joat commit".
type Input struct {
	Author  Identity
	Message string    // raw; Do normalises it
	Now     time.Time // the clock reading; passed in so tests can fix it
}

// Result describes the commit Do made.
type Result struct {
	Branch  string
	ID      string
	Parent  string // "" for the first commit on the branch
	Message string // the message as stored (normalised, ends in one newline)
}

// Do commits the index to the current branch in the repository at repoDir (the .joat
// directory): it builds the trees, writes a commit whose parent is the branch's current
// commit, and moves the branch to it (see refs.Update for the locking). It refuses, and
// writes no commit, when the author or message is invalid, when the staged files give the
// same root tree as the parent commit, or when the first commit would be empty. If the
// branch moves while it works, the commit object stays in the store, unreferenced and
// harmless, and Do returns refs.ErrMoved.
//
// During a merge that stopped on conflicts (ADR 0026) it makes the merge commit instead:
// two parents, every conflicted file resolved first, an empty message meaning the merge's
// own, and an unchanged tree allowed. It then removes the merge record.
func Do(repoDir string, in Input) (Result, error) {
	if err := in.Author.Validate(); err != nil {
		return Result{}, err
	}
	merging, err := PendingMerge(repoDir)
	if err != nil {
		return Result{}, err
	}
	if merging != nil && in.Message == "" {
		in.Message = merging.Message
	}
	message, err := NormalizeMessage(in.Message)
	if err != nil {
		return Result{}, err
	}
	seconds, zone, err := Stamp(in.Now)
	if err != nil {
		return Result{}, err
	}

	tip, err := ReadTip(repoDir)
	if err != nil {
		return Result{}, err
	}
	branch, parent := tip.Branch, tip.Commit
	ix, err := index.Read(repoDir)
	if err != nil {
		return Result{}, err
	}

	var parents []string
	if merging != nil {
		if !merging.Ready {
			return Result{}, errors.New("the merge or its abort was interrupted; finish undoing it with joat merge --abort (this discards edits to the files the merge changed)")
		}
		if parent != merging.Ours {
			return Result{}, fmt.Errorf("%w: %s moved since the merge started; undo it with joat merge --abort", refs.ErrMoved, branch)
		}
		open, err := Unresolved(repoDir, merging, ix, branch)
		if err != nil {
			return Result{}, err
		}
		if len(open) > 0 {
			return Result{}, fmt.Errorf("%w: edit, then joat add (%d file(s), first %s)", ErrUnresolved, len(open), textsafe.Quote(open[0]))
		}
		parents = []string{parent, merging.Theirs}
	} else if parent != "" {
		parents = []string{parent}
	} else if len(ix.Entries()) == 0 {
		// Checked before tree.Build, which would store the empty tree.
		return Result{}, fmt.Errorf("%w: nothing is staged (use joat add)", ErrNothingToCommit)
	}
	hasParent, parentTree := parent != "", tip.Tree

	root, err := tree.Build(repoDir, ix)
	if err != nil {
		return Result{}, err
	}
	if merging == nil && hasParent && root == parentTree {
		return Result{}, fmt.Errorf("%w: the staged files are the same as the last commit", ErrNothingToCommit)
	}

	id, err := Write(repoDir, Commit{
		Tree: root, Parents: parents, Author: in.Author,
		Time: seconds, Zone: zone, Message: message,
	})
	if err != nil {
		return Result{}, err
	}
	if err := refs.Update(repoDir, branch, parent, id); err != nil {
		return Result{}, err
	}
	if merging != nil {
		// The branch has moved, so the commit is made whatever happens here. If the record
		// cannot be deleted now, PendingMerge sees the merge commit and deletes it later.
		_ = mergestate.Remove(repoDir)
	}
	return Result{Branch: branch, ID: id, Parent: parent, Message: message}, nil
}

// Tip is where the current branch stands: its name, the newest commit on it and that
// commit's root tree. Commit and Tree are empty on a branch with no commits yet.
type Tip struct {
	Branch string
	Commit string
	Tree   string
}

// ReadTip reads HEAD and the branch it names in the repository at repoDir (the .joat
// directory). A branch file that names a missing or non-commit object is an error, never
// "no commits": treating damage as an empty history would show every file as new.
// Both "joat commit" and "joat status" use it, so they agree about the last commit.
func ReadTip(repoDir string) (Tip, error) {
	branch, err := refs.Head(repoDir)
	if err != nil {
		return Tip{}, err
	}
	id, found, err := refs.Branch(repoDir, branch)
	if err != nil {
		return Tip{}, err
	}
	if !found {
		return Tip{Branch: branch}, nil
	}
	c, err := Read(repoDir, id)
	if err != nil {
		return Tip{}, fmt.Errorf("branch %s: %w", branch, err)
	}
	return Tip{Branch: branch, Commit: id, Tree: c.Tree}, nil
}
