package diff

import (
	"errors"
	"slices"
	"strings"
)

// Three-way line merge (ADR 0025). base is the text both sides started from. Each side is
// compared with base, which gives a list of hunks: "base lines [start, end) became these
// lines". A hunk that only one side has is taken. Hunks of the two sides that overlap or
// touch are looked at together: if both sides end up with the same lines, those are taken,
// otherwise both versions are written between conflict markers.

// ErrBinary is returned by Merge3 for text that cannot be merged line by line.
var ErrBinary = errors.New("binary file")

// MaxMergeBytes is the largest text Merge3 accepts on any side.
const MaxMergeBytes = 1 << 20

// maxMergeCells is the table cap for a merge, about 64 MB. It is higher than a plain diff's
// because the table here covers everything from the first change to the shared ending.
const maxMergeCells = 16_000_000

const (
	markOurs   = "<<<<<<< "
	markMiddle = "======="
	markTheirs = ">>>>>>> "
)

// Markers returns the opening and closing marker lines (without line endings) that Merge3
// writes for these labels, so a caller can check that they were removed.
func Markers(ours, theirs string) (open, closing string) {
	return markOurs + ours, markTheirs + theirs
}

// hunk says that base lines [start, end) were replaced by lines. start == end is a pure
// insertion before base line start.
type hunk struct {
	start, end int
	lines      []string
}

func hunks(base, side []string) ([]hunk, error) {
	ops, err := compute(base, side, false, maxMergeCells)
	if err != nil {
		return nil, err
	}
	var out []hunk
	pos := 0 // how many base lines are behind us
	open := false
	for _, op := range ops {
		if op.Kind == Equal {
			pos++
			open = false
			continue
		}
		if !open {
			out = append(out, hunk{start: pos, end: pos})
			open = true
		}
		h := &out[len(out)-1] // a pointer, so the changes below stay in the slice
		if op.Kind == Delete {
			pos++
			h.end = pos
		} else {
			h.lines = append(h.lines, op.Line)
		}
	}
	return out, nil
}

// apply returns what one side made of base[lo:hi], given that side's hunks inside that range.
func apply(base []string, lo, hi int, hs []hunk) []string {
	var out []string
	for _, h := range hs {
		out = append(out, base[lo:h.start]...)
		out = append(out, h.lines...)
		lo = h.end
	}
	return append(out, base[lo:hi]...)
}

// Merge3 merges the changes ours and theirs each made to base. labelOurs and labelTheirs
// name the sides in the conflict markers. conflicts counts the marked regions; with 0 the
// result is a clean merge. It returns ErrBinary or ErrTooLarge when it cannot merge.
func Merge3(base, ours, theirs, labelOurs, labelTheirs string) (merged string, conflicts int, err error) {
	for _, s := range []string{base, ours, theirs} {
		if len(s) > MaxMergeBytes {
			return "", 0, ErrTooLarge
		}
		if IsBinary(s) {
			return "", 0, ErrBinary
		}
	}
	b, o, t := SplitLines(base), SplitLines(ours), SplitLines(theirs)
	// Cut off the ending that all three share, the same amount for both sides (ADR 0025).
	s := 0
	for s < len(b) && s < len(o) && s < len(t) && b[len(b)-1-s] == o[len(o)-1-s] && b[len(b)-1-s] == t[len(t)-1-s] {
		s++
	}
	tail := b[len(b)-s:]
	b, o, t = b[:len(b)-s], o[:len(o)-s], t[:len(t)-s]
	ho, err := hunks(b, o)
	if err != nil {
		return "", 0, err
	}
	ht, err := hunks(b, t)
	if err != nil {
		return "", 0, err
	}

	var sb strings.Builder
	write := func(lines []string) {
		for _, l := range lines {
			sb.WriteString(l)
		}
	}
	done := 0 // base lines already written
	i, j := 0, 0
	for i < len(ho) || j < len(ht) {
		// Start a cluster at the earliest hunk, then pull in every hunk of either side that
		// starts at or before the cluster's end (at the end means "touching").
		var lo int
		if j >= len(ht) || (i < len(ho) && ho[i].start <= ht[j].start) {
			lo = ho[i].start
		} else {
			lo = ht[j].start
		}
		hi, i0, j0 := lo, i, j
		for {
			if i < len(ho) && ho[i].start <= hi {
				hi = max(hi, ho[i].end)
				i++
			} else if j < len(ht) && ht[j].start <= hi {
				hi = max(hi, ht[j].end)
				j++
			} else {
				break
			}
		}
		write(b[done:lo])
		done = hi
		o := apply(b, lo, hi, ho[i0:i])
		t := apply(b, lo, hi, ht[j0:j])
		switch {
		case j == j0: // only ours changed this region
			write(o)
		case i == i0: // only theirs did
			write(t)
		case slices.Equal(o, t):
			write(o)
		default:
			conflicts++
			eol := lineEnding(o, t)
			section := func(lines []string) {
				write(lines)
				// The next marker must start on its own line.
				if n := len(lines); n > 0 && !strings.HasSuffix(lines[n-1], "\n") {
					sb.WriteString(eol)
				}
			}
			sb.WriteString(markOurs + labelOurs + eol)
			section(o)
			sb.WriteString(markMiddle + eol)
			section(t)
			sb.WriteString(markTheirs + labelTheirs + eol)
		}
	}
	write(b[done:])
	write(tail)
	return sb.String(), conflicts, nil
}

// lineEnding picks CRLF for the marker lines when the conflicting text uses it.
func lineEnding(sides ...[]string) string {
	for _, s := range sides {
		for _, l := range s {
			if strings.HasSuffix(l, "\r\n") {
				return "\r\n"
			}
		}
	}
	return "\n"
}
