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

// Limits. They keep the output readable (and renderable: Mermaid refuses very large graphs).
const (
	DefaultCommits = 30
	MaxCommits     = 500
	maxNodes       = 2000
	labelMax       = 40
)

// ErrTooBig is returned when --objects would print more than maxNodes tree and blob nodes.
var ErrTooBig = errors.New("the object graph is too large to draw; lower -n or leave out --objects")

// Options selects what Graph draws.
type Options struct {
	Commits int  // at most this many commits in total, newest first per branch; <= 0 means DefaultCommits
	Objects bool // also draw trees and blobs, and the staged files
}

// Graph writes the Mermaid text for the repository at repoDir (the .joat folder).
func Graph(repoDir string, o Options, w io.Writer) error {
	if o.Commits <= 0 {
		o.Commits = DefaultCommits
	}
	if o.Commits > MaxCommits {
		return fmt.Errorf("-n is at most %d", MaxCommits)
	}
	head, err := refs.Head(repoDir)
	if err != nil {
		return err
	}
	names, err := refs.List(repoDir)
	if err != nil {
		return err
	}
	// A branch that is HEAD's target but has no commits yet is not in the list; it is
	// still worth showing as the place the next commit will go.
	type tip struct {
		name, id string
	}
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

	// Breadth first over all parents, so every branch gets its newest commits drawn
	// before any branch's old history uses up the limit.
	commits := map[string]commit.Commit{}
	var order, queue []string
	for _, t := range tips {
		queue = append(queue, t.id)
	}
	truncated := false
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if _, seen := commits[id]; seen {
			continue
		}
		if len(order) >= o.Commits {
			truncated = true
			break
		}
		c, err := commit.Read(repoDir, id)
		if err != nil {
			return fmt.Errorf("commit %s: %w", id, err)
		}
		commits[id] = c
		order = append(order, id)
		queue = append(queue, c.Parents...)
	}

	var b strings.Builder
	b.WriteString("flowchart BT\n")
	for _, id := range order {
		c := commits[id]
		fmt.Fprintf(&b, "    c%s[\"%s<br/>%s\"]\n", id, id[:8], label(firstLine(c.Message)))
	}
	for _, id := range order {
		for _, p := range commits[id].Parents {
			if _, shown := commits[p]; shown {
				fmt.Fprintf(&b, "    c%s --> c%s\n", id, p)
			}
		}
	}
	if truncated {
		b.WriteString("    %% older commits are not shown (raise -n)\n")
	}
	for i, t := range tips {
		if _, shown := commits[t.id]; !shown {
			continue
		}
		fmt.Fprintf(&b, "    br%d([\"%s\"]) --> c%s\n", i, label(t.name), t.id)
	}
	// HEAD points at a branch, not at a commit, so draw it that way.
	headIdx := slices.IndexFunc(tips, func(t tip) bool { return t.name == head })
	if headIdx >= 0 {
		// Even when the branch's commit is older than the limit, HEAD still names the branch.
		if _, shown := commits[tips[headIdx].id]; shown {
			fmt.Fprintf(&b, "    HEAD{{\"HEAD\"}} --> br%d\n", headIdx)
		} else {
			fmt.Fprintf(&b, "    HEAD{{\"HEAD<br/>%s\"}}\n", label(head))
		}
	} else {
		fmt.Fprintf(&b, "    HEAD{{\"HEAD<br/>%s, no commits yet\"}}\n", label(head))
	}

	if o.Objects {
		if err := objects(repoDir, order, commits, &b); err != nil {
			return err
		}
	}
	_, err = io.WriteString(w, b.String())
	return err
}

// objects adds the tree and blob nodes behind every drawn commit, and the index.
func objects(repoDir string, order []string, commits map[string]commit.Commit, b *strings.Builder) error {
	nodes := 0
	seen := map[string]bool{}
	var walk func(id string) error
	walk = func(id string) error {
		if seen[id] {
			return nil
		}
		seen[id] = true
		if nodes++; nodes > maxNodes {
			return ErrTooBig
		}
		fmt.Fprintf(b, "    t%s{{\"tree %s\"}}\n", id, id[:8])
		entries, err := tree.Read(repoDir, id)
		if err != nil {
			return fmt.Errorf("tree %s: %w", id, err)
		}
		for _, e := range entries {
			if e.Mode == tree.ModeDir {
				if err := walk(e.ID); err != nil {
					return err
				}
				fmt.Fprintf(b, "    t%s -->|\"%s\"| t%s\n", id, label(e.Name), e.ID)
				continue
			}
			if !seen["b"+e.ID] {
				seen["b"+e.ID] = true
				if nodes++; nodes > maxNodes {
					return ErrTooBig
				}
				fmt.Fprintf(b, "    b%s[/\"blob %s\"/]\n", e.ID, e.ID[:8])
			}
			fmt.Fprintf(b, "    t%s -->|\"%s\"| b%s\n", id, label(e.Name), e.ID)
		}
		return nil
	}
	for _, id := range order {
		t := commits[id].Tree
		if err := walk(t); err != nil {
			return err
		}
		fmt.Fprintf(b, "    c%s --> t%s\n", id, t)
	}
	ix, err := index.Read(repoDir)
	if err != nil {
		return err
	}
	if len(ix.Entries()) == 0 {
		return nil
	}
	b.WriteString("    IDX[(\"index\")]\n")
	for _, e := range ix.Entries() {
		if !seen["b"+e.ID] {
			seen["b"+e.ID] = true
			if nodes++; nodes > maxNodes {
				return ErrTooBig
			}
			fmt.Fprintf(b, "    b%s[/\"blob %s\"/]\n", e.ID, e.ID[:8])
		}
		if nodes++; nodes > maxNodes {
			return ErrTooBig
		}
		fmt.Fprintf(b, "    IDX -->|\"%s\"| b%s\n", label(e.Path), e.ID)
	}
	return nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// label turns repository text into something safe inside a quoted Mermaid label: letters,
// digits, spaces and a few plain punctuation marks pass through; every other character
// (quotes, angle brackets, "#", "|", backticks, brackets...) becomes a numeric entity, which
// Mermaid shows as that character without treating it as syntax; control and formatting
// characters become "?". Long text is cut with "...".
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
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || strings.ContainsRune(".,_-/:+=@!?'()", r):
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, "#%d;", r)
		}
	}
	return b.String()
}
