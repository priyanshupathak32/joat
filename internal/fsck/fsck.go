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
	Damaged               int // objects without a copy that can be read and verified
	Problems              []string
	Hidden                int      // problems beyond maxCheapProblems, counted only
	Notes                 []string // things worth knowing that are not damage
	Unreachable           int
	Strays                []string
}

// Objects is the number of stored objects of every kind.
func (r Report) Objects() int { return r.Blobs + r.Trees + r.Commits + r.Damaged }

// Found is the number of problems, those not listed in Problems included.
func (r Report) Found() int { return len(r.Problems) + r.Hidden }

// maxCheapProblems bounds how many problems are kept as text that cost whoever makes them only a
// few bytes: those about the entries of trees, and those about objects in packs. One small
// compressed tree can hold hundreds of thousands of entries that all point at nothing. Every
// other problem costs a file or a line on disk, so those need no bound. It is a variable so that
// a test can lower it.
var maxCheapProblems = 1000

// maxChildren bounds how many pointers between objects are kept in memory, 4 bytes each.
var maxChildren = 50_000_000

// step is called between the parts of Check. Tests change the repository here, as "joat repack"
// or "joat add" can.
var step = func(string) {}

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
	ids := list.IDs // sorted, so a position in it can stand for an object
	r.Strays = list.Strays
	step("listed")
	packs, err := store.Packs(repoDir)
	if err != nil {
		return r, fmt.Errorf("list packs: %w", err)
	}
	cheap := 0
	hide := func() bool { // counts one more cheap problem
		if cheap++; cheap > maxCheapProblems {
			r.Hidden++
			return true
		}
		return false
	}
	isLoose := func(id string) bool {
		_, ok := slices.BinarySearch(list.Loose, id)
		return ok
	}
	about := func(id, format string, a ...any) { // a problem with the content of object id
		if isLoose(id) || !hide() {
			problem(format, a...)
		}
	}

	// Pass 1: every copy of every object is read and verified (hash, header, size). Any other
	// command is content with one good copy; this is where a person learns that another is damaged.
	kinds := make([]string, len(ids)) // "" without a good copy
	kindOf := func(id string) string {
		if i, ok := slices.BinarySearch(ids, id); ok {
			return kinds[i]
		}
		return ""
	}
	type badCopy struct {
		id  string
		err error
	}
	var bad []badCopy
	isBad := make([]bool, len(ids)) // also those that bad has no room for
	// source is where the good copy is: 0 for loose, else the position in packs + 1. Pass 2 reads
	// that copy again and no other, so it costs no more than pass 1, which is limited.
	source := make([]int32, len(ids))
	place := make([]int64, len(ids)) // and where it is in that pack
	note := func(id, kind string, err error, from int, pos int64) {
		i, ok := slices.BinarySearch(ids, id)
		switch {
		case !ok: // it came after the listing
		case err == nil:
			kinds[i], source[i], place[i] = kind, int32(from), pos
		default:
			isBad[i] = true
			if from == 0 || !hide() {
				bad = append(bad, badCopy{id, err})
			}
		}
	}
	moved := false   // something went away meanwhile: "joat repack" is running
	stopped := false // a pack was too much work to read, and that is a problem already
	for _, id := range list.Loose {
		kind, err := store.CheckLoose(repoDir, id)
		if errors.Is(err, store.ErrNotFound) {
			moved = true
			continue
		}
		note(id, kind, err, 0, 0)
	}
	for k, name := range packs {
		info, err := store.CheckPack(repoDir, name, false)
		if errors.Is(err, os.ErrNotExist) {
			moved = true
			continue
		}
		if err != nil {
			problem("%v", err)
		} else if name != store.PackName(info.Checksum) {
			problem("%s/%s: the name does not match the checksum; rename it to %s", store.PacksDir, name, store.PackName(info.Checksum))
		}
		step("checked " + name)
		werr := store.WalkPack(repoDir, name, func(id, kind string, pos int64, err error) {
			if err != nil {
				err = fmt.Errorf("%s/%s: %w", store.PacksDir, name, err)
			}
			note(id, kind, err, k+1, pos)
		})
		if errors.Is(werr, os.ErrNotExist) {
			moved = true
		} else if werr != nil {
			stopped = stopped || errors.Is(werr, store.ErrTooMuchWork)
			if err == nil { // otherwise the pack has its problem already
				problem("%v", werr)
			}
		}
	}
	const elsewhere = -1 // a source that pass 2 has to look for
	for i, id := range ids {
		if kinds[i] != "" {
			continue
		}
		// It moved, or it was written while the packs were listed. Not after a pack that was too much
		// work: looking up its objects one by one would be the same work without a limit.
		if !stopped && (moved || !isBad[i]) {
			kind, _, err := store.Read(repoDir, id)
			if err == nil {
				kinds[i], source[i] = kind, elsewhere
				continue
			}
			if !isBad[i] {
				about(id, "object %s: %v", id, err)
			}
		}
		r.Damaged++ // bad has the reason, or it is a problem of the whole pack
	}
	for _, b := range bad {
		if kindOf(b.id) != "" {
			problem("object %s: %v (another copy is good)", b.id, b.err)
		} else {
			problem("object %s: %v", b.id, b.err)
		}
	}
	read := func(i int32) (body []byte, err error) { // the good copy of ids[i]
		if k := source[i]; k != elsewhere {
			name := ""
			if k > 0 {
				name = packs[k-1]
			}
			_, body, err = store.ReadCopy(repoDir, name, place[i], ids[i])
			if err == nil || !errors.Is(err, store.ErrNotFound) && !errors.Is(err, os.ErrNotExist) {
				return body, err
			}
		}
		_, body, err = store.Read(repoDir, ids[i]) // it moved
		return body, err
	}

	step("read")
	// Pass 2: trees and commits are decoded, and what they point at is compared with pass 1.
	// children[i] holds what ids[i] points at, as positions in ids: 4 bytes for each entry of a
	// tree, where a copy of the ID takes 80. Something missing is a problem, not a child. In a pack
	// even that is much, because a tree of 200,000 entries can be a delta of 40 bytes. So only the
	// first maxChildren are kept, and pass 4 reads the other objects again.
	children := make([][]int32, len(ids))
	forgotten := make([]bool, len(ids))
	kept := 0
	keep := func(i int, points []string) {
		if kept += len(points); kept > maxChildren {
			kept -= len(points)
			forgotten[i] = true
			return
		}
		children[i] = positions(ids, points)
	}
	for i, id := range ids {
		switch kinds[i] {
		case store.KindBlob:
			r.Blobs++
		case store.KindTree:
			r.Trees++
			body, err := read(int32(i))
			var entries []tree.Entry
			if err == nil {
				entries, err = tree.Decode(body)
			}
			if err != nil {
				about(id, "tree %s: %v", id, err)
				continue
			}
			points := make([]string, len(entries))
			for k, e := range entries {
				want := store.KindBlob
				if e.Mode == tree.ModeDir {
					want = store.KindTree
				}
				points[k] = e.ID // also if it has the wrong kind: something does point at it
				if got := kindOf(e.ID); got != want && !hide() {
					expect(&r, got, "tree "+id, e.ID, want, textsafe.Quote(e.Name))
				}
			}
			keep(i, points)
		case store.KindCommit:
			r.Commits++
			body, err := read(int32(i))
			var c commit.Commit
			if err == nil {
				c, err = commit.Decode(body)
			}
			if err != nil {
				about(id, "commit %s: %v", id, err)
				continue
			}
			if got := kindOf(c.Tree); got != store.KindTree && (isLoose(id) || !hide()) {
				expect(&r, got, "commit "+id, c.Tree, store.KindTree, "its tree")
			}
			for _, p := range c.Parents {
				if got := kindOf(p); got != store.KindCommit && (isLoose(id) || !hide()) {
					expect(&r, got, "commit "+id, p, store.KindCommit, "a parent")
				}
			}
			keep(i, append([]string{c.Tree}, c.Parents...))
		}
	}
	childrenOf := func(i int32) []int32 {
		if !forgotten[i] {
			return children[i]
		}
		body, err := read(i)
		if err != nil { // it was good a moment ago
			about(ids[i], "%s %s: %v", kinds[i], ids[i], err)
			return nil
		}
		var points []string
		if kinds[i] == store.KindTree {
			entries, _ := tree.Decode(body)
			for _, e := range entries {
				points = append(points, e.ID)
			}
		} else if c, err := commit.Decode(body); err == nil {
			points = append([]string{c.Tree}, c.Parents...)
		}
		return positions(ids, points)
	}

	step("decoded")
	// Pass 3: what the branches and the index point at (read above).
	seen := make([]bool, len(ids))
	var stack []int32
	visit := func(i int32) { // marked when pushed, so the stack never holds an object twice
		if !seen[i] {
			seen[i] = true
			stack = append(stack, i)
		}
	}
	for _, p := range pointers {
		expect(&r, kindOf(p.id), p.from, p.id, p.want, p.what)
		if i, ok := slices.BinarySearch(ids, p.id); ok {
			visit(int32(i))
		}
	}

	// Pass 4: what can be reached from the roots; the rest is unreachable.
	for len(stack) > 0 {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range childrenOf(i) {
			visit(c)
		}
	}
	for i := range ids {
		if !seen[i] && kinds[i] != "" { // a damaged object is a problem already
			r.Unreachable++
		}
	}
	slices.Sort(r.Problems)
	return r, nil
}

// positions returns where the given IDs stand in ids, without those that are not there.
func positions(ids, points []string) []int32 {
	out := make([]int32, 0, len(points))
	for _, id := range points {
		if i, ok := slices.BinarySearch(ids, id); ok {
			out = append(out, int32(i))
		}
	}
	return out
}

// expect records a problem unless object id, whose good copy has the kind got ("" without one),
// has the wanted kind. from names the thing that points at it.
func expect(r *Report, got, from, id, want, what string) {
	switch got {
	case want:
	case "":
		r.Problems = append(r.Problems, fmt.Sprintf("%s: %s points at %s, which is missing or damaged", from, what, id))
	default:
		r.Problems = append(r.Problems, fmt.Sprintf("%s: %s points at %s, a %s, not a %s", from, what, id, got, want))
	}
}

// ErrInconsistent is what the command returns when Problems is not empty.
var ErrInconsistent = errors.New("the repository has problems")
