// Package diff finds the line differences between two texts and prints them in unified
// format (ADR 0018). It is pure: strings in, strings out, no files.
package diff

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Kind says what an Op does to the old text to make the new one.
type Kind byte

const (
	Equal  Kind = ' '
	Delete Kind = '-'
	Insert Kind = '+'
)

// Op is one line of an edit script. Line keeps its trailing newline (if it has one), so a
// final line with and without a newline are different lines.
type Op struct {
	Kind Kind
	Line string
}

// maxCells caps the table the algorithm builds, (n+1)*(m+1) cells of 4 bytes.
const maxCells = 4_000_000

// ErrTooLarge is returned when the changed region is too big for the table.
var ErrTooLarge = errors.New("too large to diff")

// SplitLines cuts s into lines, each keeping its "\n". The last line has none if s does
// not end in a newline. The empty string has no lines.
func SplitLines(s string) []string {
	var lines []string
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			lines = append(lines, s)
			break
		}
		lines = append(lines, s[:i+1])
		s = s[i+1:]
	}
	return lines
}

// Compute returns a shortest edit script turning a into b: the longest common subsequence
// of lines is kept (Equal), everything else is a Delete or Insert. When two scripts are
// equally short, deletions come before insertions.
func Compute(a, b []string) ([]Op, error) {
	return compute(a, b, false, maxCells)
}

// compute is Compute with two choices. cells caps the table. With earliest, the suffix is
// not trimmed and each line of a is kept, matched to the first possible line of b, whenever
// any shortest script keeps it. Merge3 needs that: among repeated lines there are several
// shortest scripts, and two sides making the same edit must pick the same one.
func compute(a, b []string, earliest bool, cells int64) ([]Op, error) {
	// Trim what both ends share; it is Equal in every shortest script.
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for !earliest && s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	ma, mb := a[p:len(a)-s], b[p:len(b)-s]
	n, m := len(ma), len(mb)
	if int64(n+1)*int64(m+1) > cells { // 64-bit product: it cannot wrap on 32-bit systems
		return nil, ErrTooLarge
	}

	// t[i*(m+1)+j] = length of the longest common subsequence of ma[i:] and mb[j:].
	w := m + 1
	t := make([]int32, (n+1)*w)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if ma[i] == mb[j] {
				t[i*w+j] = t[(i+1)*w+j+1] + 1
			} else {
				t[i*w+j] = max(t[(i+1)*w+j], t[i*w+j+1])
			}
		}
	}

	ops := make([]Op, 0, len(a)+len(b)-p-s)
	for _, l := range a[:p] {
		ops = append(ops, Op{Equal, l})
	}
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && ma[i] == mb[j]:
			ops = append(ops, Op{Equal, ma[i]})
			i++
			j++
		case earliest && i < n && j < m && keepAt(t, w, mb, ma[i], i, j) >= 0:
			for k := keepAt(t, w, mb, ma[i], i, j); j < k; j++ {
				ops = append(ops, Op{Insert, mb[j]})
			}
			// The next turn of the loop sees ma[i] == mb[j] and keeps it.
		case i < n && (j == m || t[(i+1)*w+j] >= t[i*w+j+1]):
			ops = append(ops, Op{Delete, ma[i]})
			i++
		default:
			ops = append(ops, Op{Insert, mb[j]})
			j++
		}
	}
	for _, l := range a[len(a)-s:] {
		ops = append(ops, Op{Equal, l})
	}
	return ops, nil
}

// keepAt returns the first position in mb, from j on, holding line, if matching a's line i
// there still gives a longest common subsequence; otherwise -1. t and w are compute's table.
func keepAt(t []int32, w int, mb []string, line string, i, j int) int {
	for k := j; k < len(mb); k++ {
		if mb[k] == line {
			if t[(i+1)*w+k+1]+1 == t[i*w+j] {
				return k
			}
			return -1
		}
	}
	return -1
}

// IsBinary reports whether the text should not be shown line by line: it holds a NUL
// byte or is not valid UTF-8.
func IsBinary(s string) bool {
	return strings.IndexByte(s, 0) >= 0 || !utf8.ValidString(s)
}

const context = 3

// Unified returns the unified diff of old to new, with the file headers using oldName and
// newName (callers pass "/dev/null" for a missing side). It returns "" when the texts are
// equal. Binary text gives a one-line note. The result is raw text: the caller makes it
// safe to print.
func Unified(oldName, newName, oldText, newText string) (string, error) {
	if oldText == newText {
		return "", nil
	}
	if IsBinary(oldText) || IsBinary(newText) {
		return fmt.Sprintf("Binary files %s and %s differ\n", oldName, newName), nil
	}
	ops, err := Compute(SplitLines(oldText), SplitLines(newText))
	if err != nil {
		return "", err
	}
	var changes []int
	for i, op := range ops {
		if op.Kind != Equal {
			changes = append(changes, i)
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", oldName, newName)
	for i := 0; i < len(changes); {
		j := i
		for j+1 < len(changes) && changes[j+1]-changes[j]-1 <= 2*context {
			j++
		}
		start := max(changes[i]-context, 0)
		end := min(changes[j]+context+1, len(ops))
		writeHunk(&sb, ops, start, end)
		i = j + 1
	}
	return sb.String(), nil
}

func writeHunk(sb *strings.Builder, ops []Op, start, end int) {
	oldBefore, newBefore := 0, 0
	for _, op := range ops[:start] {
		if op.Kind != Insert {
			oldBefore++
		}
		if op.Kind != Delete {
			newBefore++
		}
	}
	oldCount, newCount := 0, 0
	for _, op := range ops[start:end] {
		if op.Kind != Insert {
			oldCount++
		}
		if op.Kind != Delete {
			newCount++
		}
	}
	oldStart, newStart := oldBefore+1, newBefore+1
	if oldCount == 0 { // an empty range is named by the line before it
		oldStart--
	}
	if newCount == 0 {
		newStart--
	}
	fmt.Fprintf(sb, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
	for _, op := range ops[start:end] {
		sb.WriteByte(byte(op.Kind))
		sb.WriteString(op.Line)
		if !strings.HasSuffix(op.Line, "\n") {
			sb.WriteString("\n\\ No newline at end of file\n")
		}
	}
}
