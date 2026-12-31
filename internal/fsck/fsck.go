// Package fsck checks that a repository is internally consistent (ADR 0019): every stored
// object matches its ID and format, everything an object, a branch or the index points at
// exists and has the right kind, and HEAD is valid. It only reads.
package fsck

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
	Damaged               int // objects that could not be read or verified
	Problems              []string
	Hidden                int      // problems about folder entries beyond maxEntryProblems, counted only
	Notes                 []string // things worth knowing that are not damage
	Unreachable           int
	Strays                []string
}

// Objects is the number of stored objects of every kind.
func (r Report) Objects() int { return r.Blobs + r.Trees + r.Commits + r.Damaged }

// Found is the number of problems, those not listed in Problems included.
func (r Report) Found() int { return len(r.Problems) + r.Hidden }

// maxEntryProblems bounds how many problems about the entries of trees are kept as text. One
// small compressed tree can hold hundreds of thousands of entries that all point at nothing.
// Every other problem costs a file or a line on disk, so those need no bound; that is not true
// for objects in a pack, which get a bound of their own in M002-P6. It is a variable so that a
// test can lower it.
var maxEntryProblems = 1000

// Check inspects the repository at repoDir (the .joat folder). It returns an error only
// when the checking itself cannot run (for example the objects folder cannot be listed);
// damage in the repository is reported in Problems.
func Check(repoDir string) (Report, error) {
	var r Report
	problem := func(format string, a ...any) { r.Problems = append(r.Problems, fmt.Sprintf(format, a...)) }

	// Read the things that point at objects BEFORE listing the objects. Commands write an
	// object before anything points at it, so a check that runs next to "joat commit" can
	// then at worst see an object nobody points at yet, never a pointer to a missing object.
	type pointer struct{ from, id, want, what string }
	var pointers []pointer
	head, err := refs.Head(repoDir)
	if err != nil {
		problem("HEAD: %v", err)
	}
	branches := map[string]bool{}
	entries, err := os.ReadDir(filepath.Join(repoDir, "refs", "heads"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		problem("branches: %v", err)
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasSuffix(name, ".lock"):
			r.Notes = append(r.Notes, fmt.Sprintf("leftover lock file refs/heads/%s (a crash during commit or branch?)", textsafe.Quote(name)))
		case !e.Type().IsRegular() || refs.ValidBranch(name) != nil:
			problem("refs/heads/%s is not a branch file (a folder, link, or invalid name)", textsafe.Quote(name))
		default:
			id, found, err := refs.Branch(repoDir, name)
			if err != nil {
				problem("branch %s: %v", textsafe.Quote(name), err)
			} else if found {
				branches[name] = true
				pointers = append(pointers, pointer{"branch " + textsafe.Quote(name), id, store.KindCommit, "its commit"})
			}
		}
	}
	if head != "" && len(branches) > 0 && !branches[head] {
		r.Notes = append(r.Notes, fmt.Sprintf("HEAD names branch %s, which has no commits (a typo, or a new branch?)", textsafe.Quote(head)))
	}
	if ix, err := index.Read(repoDir); err != nil {
		problem("index: %v", err)
	} else {
		for _, e := range ix.Entries() {
			pointers = append(pointers, pointer{"index", e.ID, store.KindBlob, textsafe.Quote(e.Path)})
		}
	}

	list, err := store.List(repoDir)
	if err != nil {
		return r, fmt.Errorf("list objects: %w", err)
	}
	ids := list.IDs
	r.Strays = list.Strays
	for _, err := range list.Packs {
		problem("%v", err)
	}

	// Pass 1: every object is read and verified (hash, header, size). Good ones are decoded.
	kinds := make(map[string]string, len(ids))
	// children[i] holds what ids[i] points at, as positions in ids: 4 bytes for each entry of a
	// tree, where a copy of the ID takes 80. Something missing is a problem, not a child.
	children := make([][]int32, len(ids))
	child := func(i int, id string) {
		if j, ok := slices.BinarySearch(ids, id); ok { // List sorts them
			children[i] = append(children[i], int32(j))
		}
	}
	for _, id := range ids {
		kind, err := store.KindOf(repoDir, id)
		if err != nil {
			problem("object %s: %v", id, err)
			r.Damaged++
			continue
		}
		if _, err := store.ReadObject(repoDir, kind, id); err != nil {
			problem("object %s: %v", id, err)
			r.Damaged++
			continue
		}
		kinds[id] = kind
	}
	entryProblems := 0
	for i, id := range ids {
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
				child(i, e.ID) // also if it has the wrong kind: something does point at it
				if kinds[e.ID] == want {
					continue
				}
				if entryProblems++; entryProblems > maxEntryProblems {
					r.Hidden++
				} else {
					expect(&r, kinds, id, "tree", e.ID, want, textsafe.Quote(e.Name))
				}
			}
		case store.KindCommit:
			r.Commits++
			c, err := commit.Read(repoDir, id)
			if err != nil {
				problem("commit %s: %v", id, err)
				continue
			}
			expect(&r, kinds, id, "commit", c.Tree, store.KindTree, "its tree")
			child(i, c.Tree)
			for _, p := range c.Parents {
				expect(&r, kinds, id, "commit", p, store.KindCommit, "a parent")
				child(i, p)
			}
		}
	}

	// Pass 2: what the branches and the index point at (read above).
	seen := make([]bool, len(ids))
	var stack []int32
	visit := func(i int32) { // marked when pushed, so the stack never holds an object twice
		if !seen[i] {
			seen[i] = true
			stack = append(stack, i)
		}
	}
	for _, p := range pointers {
		expect(&r, kinds, p.from, "", p.id, p.want, p.what)
		if i, ok := slices.BinarySearch(ids, p.id); ok {
			visit(int32(i))
		}
	}

	// Pass 3: what can be reached from the roots; the rest is unreachable.
	for len(stack) > 0 {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range children[i] {
			visit(c)
		}
	}
	for i, id := range ids {
		if !seen[i] && kinds[id] != "" { // a damaged object is a problem already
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
