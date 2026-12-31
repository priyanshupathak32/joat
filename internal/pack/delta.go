package pack

import (
	"encoding/binary"
	"math/bits"
)

// A delta describes a body as pieces of another body, the base, and new bytes. It is a list of
// instructions. Each starts with a uvarint n; n>>1 is a length, never 0:
//
//	n odd    copy that many bytes of the base; a uvarint with their position follows
//	n even   insert that many bytes; they follow
//
// Both the size of the instructions and the size of the result are declared in the entry.

const (
	// Only bodies up to this size are deltas or bases. Applying one needs both in memory.
	maxDeltaBody = 16 << 20
	// The number of deltas from an object to the whole body at the end of its chain.
	maxChain = 32
	// The bytes that reading one object may unfold: all results and instructions of its chain.
	// The number of deltas alone is no limit for the work, because each can be large.
	maxChainBytes = 64 << 20

	blockSize = 16 // a copy is found if it is at least about twice this long
)

// deltaIndex finds the places in a base where a block of bytes occurs.
type deltaIndex struct {
	table []int32 // hash of a block -> its position + 1
	shift int
}

func blockHash(b []byte) uint64 {
	x, y := binary.LittleEndian.Uint64(b), binary.LittleEndian.Uint64(b[8:])
	return (x*0x9E3779B97F4A7C15 ^ bits.RotateLeft64(y, 31)) * 0xD6E8FEB86659FD93
}

// indexBase notes every block of the base: not every position, so the table stays small. A
// block that occurs twice keeps its first place.
func indexBase(base []byte) *deltaIndex {
	size := bits.Len(uint(len(base) / blockSize)) // a power of two above the number of blocks
	ix := &deltaIndex{table: make([]int32, 1<<size), shift: 64 - size}
	for pos := 0; pos+blockSize <= len(base); pos += blockSize {
		slot := &ix.table[blockHash(base[pos:])>>ix.shift]
		if *slot == 0 {
			*slot = int32(pos + 1)
		}
	}
	return ix
}

// makeDelta returns the instructions that turn base into body, or nil if they would have limit
// bytes or more.
func makeDelta(base []byte, ix *deltaIndex, body []byte, limit int) []byte {
	var out []byte
	done := 0 // body[:done] is described by out
	insert := func(end int) {
		if done < end {
			out = binary.AppendUvarint(out, uint64(end-done)<<1)
			out = append(out, body[done:end]...)
			done = end
		}
	}
	for at := 0; at+blockSize <= len(body); {
		if len(out)+at-done >= limit {
			return nil
		}
		from := int(ix.table[blockHash(body[at:])>>ix.shift]) - 1
		if from < 0 || string(base[from:from+blockSize]) != string(body[at:at+blockSize]) {
			at++
			continue
		}
		start, end := at, at+blockSize
		for start > done && from > 0 && base[from-1] == body[start-1] {
			start, from = start-1, from-1
		}
		for n := end - start; end < len(body) && from+n < len(base) && base[from+n] == body[end]; n++ {
			end++
		}
		insert(start)
		out = binary.AppendUvarint(out, uint64(end-start)<<1|1)
		out = binary.AppendUvarint(out, uint64(from))
		at, done = end, end
	}
	insert(len(body))
	if len(out) >= limit {
		return nil
	}
	return out
}

// applyDelta carries out instructions. The result has exactly size bytes, or it is an error.
func applyDelta(base, delta []byte, size int64) ([]byte, error) {
	var out []byte // it grows with what the instructions give, not with what is declared
	for len(delta) > 0 {
		op, n, ok := number(delta)
		if !ok {
			return nil, corrupt("bad instruction of a delta")
		}
		delta = delta[n:]
		length := op >> 1
		if length == 0 || length > size-int64(len(out)) {
			return nil, corrupt("a delta does not give the declared %d bytes", size)
		}
		if op&1 == 0 {
			if length > int64(len(delta)) {
				return nil, corrupt("a delta ends early")
			}
			out = append(out, delta[:length]...)
			delta = delta[length:]
			continue
		}
		from, n, ok := number(delta)
		if !ok || from > int64(len(base)) || length > int64(len(base))-from {
			return nil, corrupt("a delta copies from outside its base")
		}
		delta = delta[n:]
		out = append(out, base[from:from+length]...)
	}
	if int64(len(out)) != size {
		return nil, corrupt("a delta does not give the declared %d bytes", size)
	}
	return out, nil
}
