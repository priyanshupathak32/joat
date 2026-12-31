// Package viz prints the repository as a Mermaid flowchart (ADR 0020): the commits reachable
// from the branches, the branch names and HEAD pointing at them and, on request, the trees
// and blobs behind each commit and the staged files. It is a learning and debugging aid: it
// only reads, and everything it prints that came from the repository (branch names, commit
// messages, file names) is turned into plain, inert label text first.
package viz

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// Limits. Mermaid refuses to render a diagram over 500 edges or 50,000 characters (its
// defaults), so a bigger one is an error here instead of a picture that will not draw. The
// edge limit also bounds the work done on a repository with huge trees.
const (
	DefaultCommits = 30
	// DefaultObjectCommits is the default with --objects: every drawn commit redraws all the
	// entries of its root tree, so many commits quickly pass the edge limit.
	DefaultObjectCommits = 3
	MaxCommits           = 200
	maxEdges             = 500
	maxBytes             = 45000
	labelMax             = 40
)

// ErrTooBig is returned when the diagram would pass Mermaid's limits.
var ErrTooBig = errors.New("the diagram is too large to draw (Mermaid allows about 500 edges and 50,000 characters); lower -n or leave out --objects")

// Options selects what Graph draws.
type Options struct {
	Commits int  // at most this many commits in total; <= 0 means DefaultCommits (DefaultObjectCommits with Objects)
	Objects bool // also draw trees and blobs, and the staged files
}

// drawer builds the text. Node names are short aliases (c1, t2, b3, br0) handed out in the
// order objects are first drawn, not the 64-character IDs, which keeps the text small; the
// real ID appears (first 8 characters) in the label.
type drawer struct {
	b     strings.Builder
	edges int
	alias map[string]string
	count map[byte]int
}

func newDrawer() *drawer {
	d := &drawer{alias: map[string]string{}, count: map[byte]int{}}
	d.b.WriteString("flowchart TB\n")
	return d
}

// name returns the alias for an object of the given kind ('c', 't' or 'b') and whether it
// is new (so its node has to be written).
func (d *drawer) name(kind byte, id string) (string, bool) {
	key := string(kind) + id
	if a, ok := d.alias[key]; ok {
		return a, false
	}
	d.count[kind]++
	a := fmt.Sprintf("%c%d", kind, d.count[kind])
	d.alias[key] = a
	return a, true
}

func (d *drawer) node(format string, a ...any) error {
	fmt.Fprintf(&d.b, "    "+format+"\n", a...)
	return d.check()
}

func (d *drawer) edge(format string, a ...any) error {
	if d.edges++; d.edges > maxEdges {
		return ErrTooBig
	}
	return d.node(format, a...)
}

func (d *drawer) check() error {
	if d.b.Len() > maxBytes {
		return ErrTooBig
	}
	return nil
}

// Graph writes the Mermaid text for the repository at repoDir (the .joat folder). Nothing is
// written to w unless the whole diagram could be built.
func Graph(repoDir string, o Options, w io.Writer) error {
	if o.Commits <= 0 {
		o.Commits = DefaultCommits
		if o.Objects {
			o.Commits = DefaultObjectCommits
		}
	}
	if o.Commits > MaxCommits {
		return fmt.Errorf("the commit limit is at most %d", MaxCommits)
	}
	head, err := refs.Head(repoDir)
	if err != nil {
		return err
	}
	names, err := refs.List(repoDir)
	if err != nil {
		return err
	}
	type tip struct{ name, id string }
	var tips []tip
	for _, n := range names {
		id, found, err := refs.Branch(repoDir, n)
		if err != nil {
			return err
		}
		if found {
			tips = append(tips, tip{n, id})
		}
	}

	// Breadth first over all parents (by generation, not by date). When there are more
	// distinct tips than the limit, the branches sorted last show no commits at all.
	commits := map[string]commit.Commit{}
	var order, queue []string
	for _, t := range tips {
		queue = append(queue, t.id)
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if _, seen := commits[id]; seen || len(order) >= o.Commits {
			continue
		}
		c, err := commit.Read(repoDir, id)
		if err != nil {
			return fmt.Errorf("commit %s: %w", id, err)
		}
		commits[id] = c
		order = append(order, id)
		queue = append(queue, c.Parents...)
	}

	d := newDrawer()
	hidden := false // something points at a commit that is not drawn
	for _, id := range order {
		a, _ := d.name('c', id)
		if err := d.node("%s[\"%s<br/>%s\"]", a, id[:8], label(firstLine(commits[id].Message))); err != nil {
			return err
		}
	}
	for _, id := range order {
		a, _ := d.name('c', id)
		for _, p := range commits[id].Parents {
			if _, shown := commits[p]; shown {
				pa, _ := d.name('c', p)
				if err := d.edge("%s --> %s", a, pa); err != nil {
					return err
				}
			} else {
				hidden = true
				if err := d.edge("%s --> MORE", a); err != nil {
					return err
				}
			}
		}
	}
	for i, t := range tips {
		target := "MORE"
		if _, shown := commits[t.id]; shown {
			target, _ = d.name('c', t.id)
		} else {
			hidden = true
		}
		if err := d.node("br%d([\"%s\"])", i, label(t.name)); err != nil {
			return err
		}
		if err := d.edge("br%d --> %s", i, target); err != nil {
			return err
		}
		if t.name == head {
			if err := d.node("HEAD{{\"HEAD\"}}"); err != nil {
				return err
			}
			if err := d.edge("HEAD --> br%d", i); err != nil {
				return err
			}
		}
	}
	if !slices.ContainsFunc(tips, func(t tip) bool { return t.name == head }) {
		// HEAD names a branch that has no commits yet: the place the next commit will go.
		if err := d.node("HEAD{{\"HEAD<br/>%s, no commits yet\"}}", label(head)); err != nil {
			return err
		}
	}
	if hidden {
		if err := d.node("MORE([\"more commits not shown\"])"); err != nil {
			return err
		}
	}

	if o.Objects {
		if err := objects(repoDir, d, order, commits); err != nil {
			return err
		}
	}
	_, err = io.WriteString(w, d.b.String())
	return err
}

// objects adds the tree and blob nodes behind every drawn commit, and the index.
func objects(repoDir string, d *drawer, order []string, commits map[string]commit.Commit) error {
	blob := func(id string) (string, error) {
		a, isNew := d.name('b', id)
		if isNew {
			return a, d.node("%s[/\"blob %s\"/]", a, id[:8])
		}
		return a, nil
	}
	var walk func(id string) (string, error)
	walk = func(id string) (string, error) {
		a, isNew := d.name('t', id)
		if !isNew {
			return a, nil
		}
		if err := d.node("%s{{\"tree %s\"}}", a, id[:8]); err != nil {
			return "", err
		}
		entries, err := tree.Read(repoDir, id)
		if err != nil {
			return "", err
		}
		// One edge per entry, all counted before the walk goes into a subfolder: entries stays in
		// memory until it comes back (ADR 0033).
		if d.edges += len(entries); d.edges > maxEdges {
			return "", ErrTooBig
		}
		for _, e := range entries {
			var child string
			if e.Mode == tree.ModeDir {
				child, err = walk(e.ID)
			} else {
				child, err = blob(e.ID)
			}
			if err != nil {
				return "", err
			}
			if err := d.node("%s -->|\"%s\"| %s", a, label(e.Name), child); err != nil { // an edge, counted above
				return "", err
			}
		}
		return a, nil
	}
	for _, id := range order {
		t, err := walk(commits[id].Tree)
		if err != nil {
			return err
		}
		ca, _ := d.name('c', id)
		if err := d.edge("%s --> %s", ca, t); err != nil {
			return err
		}
	}
	ix, err := index.Read(repoDir)
	if err != nil {
		return fmt.Errorf("index: %w", err)
	}
	if len(ix.Entries()) == 0 {
		return nil
	}
	if err := d.node("IDX[(\"index\")]"); err != nil {
		return err
	}
	for _, e := range ix.Entries() {
		b, err := blob(e.ID)
		if err != nil {
			return err
		}
		if err := d.edge("IDX -->|\"%s\"| %s", label(e.Path), b); err != nil {
			return err
		}
	}
	return nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// label turns repository text into something safe inside a quoted Mermaid label: letters,
// digits, spaces and a few plain punctuation marks pass through; every other character
// (quotes, brackets, "<", ">", "#", "|", ":", ";", backticks...) becomes a numeric entity,
// which Mermaid shows as that character without treating it as syntax; control and
// formatting characters and invalid UTF-8 become "?". Long text is cut with "...".
// The colon is escaped because Mermaid pre-processes lines that look like "style x: ... #...;".
func label(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == labelMax {
			b.WriteString("...")
			break
		}
		n++
		switch {
		case r == unicode.ReplacementChar || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) ||
			unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r):
			b.WriteByte('?')
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || strings.ContainsRune(".,_-/+=@!?'()", r):
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, "#%d;", r)
		}
	}
	return b.String()
}
