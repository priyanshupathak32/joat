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
	if parent != "" {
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
