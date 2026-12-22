package commit

import (
	"container/heap"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// maxGraphCommits caps how many commits one LoadGraph call will read (ADR 0022). A variable
// only so a test can lower it.
var maxGraphCommits = 100_000

var (
	// ErrNoMergeBase means the two commits share no ancestor (unrelated histories).
	ErrNoMergeBase = errors.New("no common ancestor")
	// ErrAmbiguousMergeBase means two or more equally good common ancestors exist (a
	// criss-cross history). v1 refuses to pick one (ADR 0022).
	ErrAmbiguousMergeBase = errors.New("more than one best common ancestor")
	// ErrHistoryTooLarge means the history is longer than maxGraphCommits.
	ErrHistoryTooLarge = errors.New("history is too large")
)

// node is what a Graph remembers about a commit: only the parents and the time, never the
// message, so memory is bounded by the number of commits, not by their size.
type node struct {
	parents []string // unique, in the order stored in the commit
	time    int64
}

// Graph is the set of commits reachable from some tips, with their parent links. It is
// built by LoadGraph and never changes afterwards.
type Graph struct {
	nodes map[string]node
}

// LoadGraph reads every commit reachable from tips through any parent (not only the first)
// and returns the graph. Each commit is read once however many paths lead to it. It uses a
// loop and an explicit stack, not recursion, so a very long history cannot overflow the
// stack, and it stops with ErrHistoryTooLarge after maxGraphCommits commits.
//
// Every commit goes through Read, so an ID that is not a commit is an error. An error on a
// tip is returned as it is; an error on an ancestor says "history is damaged" and names the
// child that pointed at it.
func LoadGraph(repoDir string, tips ...string) (*Graph, error) {
	type item struct{ id, child string }
	g := &Graph{nodes: make(map[string]node)}
	var stack []item
	for i := len(tips) - 1; i >= 0; i-- {
		stack = append(stack, item{tips[i], ""})
	}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if _, seen := g.nodes[it.id]; seen {
			continue
		}
		if len(g.nodes) >= maxGraphCommits {
			return nil, fmt.Errorf("%w: more than %d commits", ErrHistoryTooLarge, maxGraphCommits)
		}
		c, err := Read(repoDir, it.id)
		if err != nil {
			if it.child != "" {
				return nil, fmt.Errorf("history is damaged: the parent of commit %s: %w", it.child, err)
			}
			return nil, err
		}
		n := node{time: c.Time}
		for _, p := range c.Parents {
			if !contains(n.parents, p) { // at most 16, so a scan is fine
				// Clone: p is a slice of the whole decoded commit body (message
				// included); keeping it would keep that body alive for the whole Graph.
				n.parents = append(n.parents, strings.Clone(p))
			}
		}
		g.nodes[it.id] = n
		for i := len(n.parents) - 1; i >= 0; i-- {
			stack = append(stack, item{n.parents[i], it.id})
		}
	}
	return g, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Has reports whether id is in the graph.
func (g *Graph) Has(id string) bool { _, ok := g.nodes[id]; return ok }

// Len is the number of commits in the graph.
func (g *Graph) Len() int { return len(g.nodes) }

// ancestors returns the set made of the given commits and everything reachable from them
// through parent links. IDs that are not in the graph are ignored.
func (g *Graph) ancestors(from ...string) map[string]bool {
	seen := make(map[string]bool)
	stack := append([]string(nil), from...)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n, ok := g.nodes[id]
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		stack = append(stack, n.parents...)
	}
	return seen
}

// IsAncestor reports whether anc is desc itself or one of its ancestors. Both must be in
// the graph, otherwise the answer is false.
func (g *Graph) IsAncestor(anc, desc string) bool {
	if !g.Has(anc) || !g.Has(desc) {
		return false
	}
	return g.ancestors(desc)[anc]
}

// MergeBase returns the best common ancestor of a and b: a commit that is an ancestor of
// both (a commit counts as its own ancestor, so if a is an ancestor of b the answer is a),
// and that is not an ancestor of any other common ancestor. This is "nearest in the graph",
// not "newest by date": clocks can be wrong, links cannot.
//
// If there is no common ancestor it returns ErrNoMergeBase. If two or more common
// ancestors are equally good (neither is an ancestor of the other, which a history with
// crossing merges produces) it returns ErrAmbiguousMergeBase, with the IDs listed, and
// does not guess.
func (g *Graph) MergeBase(a, b string) (string, error) {
	if !g.Has(a) || !g.Has(b) {
		return "", errors.New("merge base: a commit is not in the loaded history")
	}
	fromA, fromB := g.ancestors(a), g.ancestors(b)
	var common []string
	dominated := make(map[string]bool)
	for id := range fromA {
		if fromB[id] {
			common = append(common, id)
			for _, p := range g.nodes[id].parents {
				dominated[p] = true
			}
		}
	}
	if len(common) == 0 {
		return "", ErrNoMergeBase
	}
	// A common ancestor is an ancestor of both, so all of its own ancestors are common too
	// (the set is closed upwards). So a common commit is an ancestor of another common
	// commit exactly when it is a direct parent of one: those are "dominated", not best.
	var best []string
	for _, id := range common {
		if !dominated[id] {
			best = append(best, id)
		}
	}
	sort.Strings(best)
	if len(best) != 1 {
		return "", fmt.Errorf("%w: %s", ErrAmbiguousMergeBase, listIDs(best))
	}
	return best[0], nil
}

// listIDs joins up to 10 IDs and says how many more there were, so an error message stays
// short even for a hostile history with thousands of candidates.
func listIDs(ids []string) string {
	const show = 10
	if len(ids) <= show {
		return strings.Join(ids, " ")
	}
	return fmt.Sprintf("%s ... and %d more", strings.Join(ids[:show], " "), len(ids)-show)
}

// MergeBase loads the history of a and b and returns their best common ancestor.
func MergeBase(repoDir, a, b string) (string, error) {
	g, err := LoadGraph(repoDir, a, b)
	if err != nil {
		return "", err
	}
	return g.MergeBase(a, b)
}

// order returns the commits reachable from start in "children before parents" order
// (a reverse topological order): a commit is listed only after every commit that has it as
// a parent. Among commits that may come next, the newest by commit time goes first, and
// equal times are broken by the smaller ID, so the order is the same on every run. It
// stops after limit commits (limit <= 0 means no limit).
//
// Time is only a tie-breaker. If a clock was wrong and a parent looks newer than its child,
// the child still comes first.
func (g *Graph) order(start string, limit int) []string {
	reach := g.ancestors(start)
	waiting := make(map[string]int, len(reach)) // commit -> children not yet listed
	for id := range reach {
		for _, p := range g.nodes[id].parents {
			waiting[p]++
		}
	}
	ready := &readyHeap{g: g}
	heap.Push(ready, start) // nothing in reach has start as a parent, so it is ready now
	var out []string
	for ready.Len() > 0 && (limit <= 0 || len(out) < limit) {
		id := heap.Pop(ready).(string)
		out = append(out, id)
		for _, p := range g.nodes[id].parents {
			if waiting[p]--; waiting[p] == 0 {
				heap.Push(ready, p)
			}
		}
	}
	return out
}

// readyHeap is a priority queue of commit IDs: newest first, then smaller ID first.
type readyHeap struct {
	g   *Graph
	ids []string
}

func (h *readyHeap) Len() int { return len(h.ids) }
func (h *readyHeap) Less(i, j int) bool {
	a, b := h.g.nodes[h.ids[i]], h.g.nodes[h.ids[j]]
	if a.time != b.time {
		return a.time > b.time
	}
	return h.ids[i] < h.ids[j]
}
func (h *readyHeap) Swap(i, j int) { h.ids[i], h.ids[j] = h.ids[j], h.ids[i] }
func (h *readyHeap) Push(x any)    { h.ids = append(h.ids, x.(string)) }
func (h *readyHeap) Pop() any {
	last := h.ids[len(h.ids)-1]
	h.ids = h.ids[:len(h.ids)-1]
	return last
}
