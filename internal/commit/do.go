package commit

import (
	"errors"
	"fmt"
	"time"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// ErrNothingToCommit is returned by Do when there is nothing new to record.
var ErrNothingToCommit = errors.New("nothing to commit")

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
func Do(repoDir string, in Input) (Result, error) {
	if err := in.Author.Validate(); err != nil {
		return Result{}, err
	}
	message, err := NormalizeMessage(in.Message)
	if err != nil {
		return Result{}, err
	}
	seconds, zone, err := Stamp(in.Now)
	if err != nil {
		return Result{}, err
	}

	branch, err := refs.Head(repoDir)
	if err != nil {
		return Result{}, err
	}
	parent, hasParent, err := refs.Branch(repoDir, branch)
	if err != nil {
		return Result{}, err
	}
	ix, err := index.Read(repoDir)
	if err != nil {
		return Result{}, err
	}

	var parents []string
	var parentTree string
	if hasParent {
		pc, err := Read(repoDir, parent)
		if err != nil {
			return Result{}, fmt.Errorf("branch %s: %w", branch, err)
		}
		parents, parentTree = []string{parent}, pc.Tree
	} else if len(ix.Entries()) == 0 {
		// Checked before tree.Build, which would store the empty tree.
		return Result{}, fmt.Errorf("%w: nothing is staged (use joat add)", ErrNothingToCommit)
	}

	root, err := tree.Build(repoDir, ix)
	if err != nil {
		return Result{}, err
	}
	if hasParent && root == parentTree {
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
	return Result{Branch: branch, ID: id, Parent: parent, Message: message}, nil
}
