// Package fsck checks that a repository is internally consistent (ADR 0019): every stored
// object matches its ID and format, everything an object, a branch or the index points at
// exists and has the right kind, and HEAD is valid. It only reads.
package fsck

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/textsafe"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// Report is what Check found. Problems make a repository inconsistent; Unreachable objects
// and Strays are only worth knowing about (an unreferenced object is normal after a refused
// or interrupted command).
type Report struct {
	Blobs, Trees, Commits int
	Problems              []string
	Unreachable           int
	Strays                []string
}

// Objects is the number of stored objects of every kind.
func (r Report) Objects() int { return r.Blobs + r.Trees + r.Commits }

// Check inspects the repository at repoDir (the .joat folder). It returns an error only
// when the checking itself cannot run (for example the objects folder cannot be listed);
// damage in the repository is reported in Problems.
func Check(repoDir string) (Report, error) {
	var r Report
	ids, strays, err := store.List(repoDir)
	if err != nil {
		return r, fmt.Errorf("list objects: %w", err)
	}
	r.Strays = strays
	problem := func(format string, a ...any) { r.Problems = append(r.Problems, fmt.Sprintf(format, a...)) }

	// Pass 1: every object is read and verified (hash, header, size). Good ones are decoded.
	kinds := make(map[string]string, len(ids))
	children := make(map[string][]string, len(ids)) // object -> objects it points at
	for _, id := range ids {
		kind, err := store.KindOf(repoDir, id)
		if err != nil {
			problem("object %s: %v", id, err)
			continue
		}
		if _, err := store.ReadObject(repoDir, kind, id); err != nil {
			problem("object %s: %v", id, err)
			continue
		}
		kinds[id] = kind
	}
	for _, id := range ids {
		switch kinds[id] {
		case store.KindBlob:
			r.Blobs++
		case store.KindTree:
			r.Trees++
			entries, err := tree.Read(repoDir, id)
			if err != nil {
				problem("tree %s: %v", id, err)
				continue
			}
			for _, e := range entries {
				want := store.KindBlob
				if e.Mode == tree.ModeDir {
					want = store.KindTree
				}
				expect(&r, kinds, id, "tree", e.ID, want, textsafe.Quote(e.Name))
				children[id] = append(children[id], e.ID)
			}
		case store.KindCommit:
			r.Commits++
			c, err := commit.Read(repoDir, id)
			if err != nil {
				problem("commit %s: %v", id, err)
				continue
			}
			expect(&r, kinds, id, "commit", c.Tree, store.KindTree, "its tree")
			children[id] = append(children[id], c.Tree)
			for _, p := range c.Parents {
				expect(&r, kinds, id, "commit", p, store.KindCommit, "a parent")
				children[id] = append(children[id], p)
			}
		}
	}

	// Pass 2: the roots: HEAD, every branch, the index.
	var roots []string
	if _, err := refs.Head(repoDir); err != nil {
		problem("HEAD: %v", err)
	}
	names, err := refs.List(repoDir)
	if err != nil {
		problem("branches: %v", err)
	}
	for _, name := range names {
		id, _, err := refs.Branch(repoDir, name)
		if err != nil {
			problem("branch %s: %v", textsafe.Quote(name), err)
			continue
		}
		expect(&r, kinds, "branch "+textsafe.Quote(name), "", id, store.KindCommit, "its commit")
		roots = append(roots, id)
	}
	ix, err := index.Read(repoDir)
	if err != nil {
		problem("index: %v", err)
	} else {
		for _, e := range ix.Entries() {
			expect(&r, kinds, "index", "", e.ID, store.KindBlob, textsafe.Quote(e.Path))
			roots = append(roots, e.ID)
		}
	}

	// Pass 3: what can be reached from the roots; the rest is unreachable.
	seen := make(map[string]bool, len(kinds))
	stack := slices.Clone(roots)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[id] || kinds[id] == "" {
			continue
		}
		seen[id] = true
		stack = append(stack, children[id]...)
	}
	for id := range maps.Keys(kinds) {
		if !seen[id] {
			r.Unreachable++
		}
	}
	slices.Sort(r.Problems)
	return r, nil
}

// expect records a problem unless object id exists and has the wanted kind. from names the
// thing that points at it.
func expect(r *Report, kinds map[string]string, from, fromKind, id, want, what string) {
	if fromKind != "" {
		from = fromKind + " " + from
	}
	got, ok := kinds[id]
	switch {
	case !ok:
		r.Problems = append(r.Problems, fmt.Sprintf("%s: %s points at %s, which is missing or damaged", from, what, id))
	case got != want:
		r.Problems = append(r.Problems, fmt.Sprintf("%s: %s points at %s, a %s, not a %s", from, what, id, got, want))
	}
}

// ErrInconsistent is what the command returns when Problems is not empty.
var ErrInconsistent = errors.New("the repository has problems")
