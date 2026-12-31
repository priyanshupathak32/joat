// Package pack reads and writes pack files: many objects in one file, with an index at the
// end (docs/decisions/0038-packs.md). It knows the file format only. Package store decides
// where packs live, how large an object may be, and checks each object's ID.
//
//	header   "JOATPACK", version uint32
//	entries  type byte, uvarint body size, uvarint compressed size, zlib data
//	         a delta (type + 16) has two more numbers before the data: the distance back to the
//	         entry of its base, and the size of its instructions (delta.go)
//	index    256 x uint32 (IDs whose first byte is <= i), count x ID, count x uint64 position
//	trailer  count uint32, sha256 of everything before the hash
//
// Numbers are big endian. Nothing in a file is trusted: every position, the count, and the size
// of compressed data are checked against the size of the file before they are used. The size of
// a body cannot be checked that way: the caller of Read must compare it with a limit of its own.
package pack

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"slices"
	"sort"
)

const (
	magic   = "JOATPACK"
	version = 2 // 1 had no deltas; it can still be read

	deltaBit = 16 // added to the type of a delta

	idSize      = sha256.Size
	headerSize  = int64(len(magic) + 4)
	fanoutSize  = int64(256 * 4)
	trailerSize = int64(4 + sha256.Size)
	perObject   = int64(idSize + 8) // in the index
	minEntry    = int64(3 + 8)      // type, two sizes, and the shortest zlib stream
	maxEntryLen = 1 + 4*binary.MaxVarintLen64
)

// MaxObjects is the largest number of objects in one pack. fsck keeps something for each, and an
// object costs whoever makes the file only some 50 bytes (ADR 0038). It is a variable so that a
// test can lower it.
var MaxObjects = 5_000_000

// maxWork is the largest total of what all deltas of one pack unfold, each with its whole chain.
// Without it a pack of a few megabytes could keep "joat fsck" busy for days, because an entry of
// 20 bytes may cost maxChainBytes. Compressed bytes count too, because zlib data can be long and
// unfold to nothing. The writer stores objects whole when it is used up. Whole objects need no
// such limit, as each is read once: zlib data unfolds at most some 1,000 times. It is a variable
// so that a test can lower it.
var maxWork int64 = 1 << 40

// ErrCorrupt means that the file is not a valid pack, or that a part of it is damaged.
var ErrCorrupt = errors.New("pack is corrupt")

func corrupt(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrCorrupt}, args...)...)
}

const typeCommit = 3

var kinds = map[byte]string{1: "blob", 2: "tree", typeCommit: "commit"}

func typeOf(kind string) (byte, bool) {
	for t, k := range kinds {
		if k == kind {
			return t, true
		}
	}
	return 0, false
}

type rawID [idSize]byte

func parseID(id string) (rawID, error) {
	var out rawID
	b, err := hex.DecodeString(id)
	if err != nil || len(b) != idSize || hex.EncodeToString(b) != id { // the last: no upper case
		return out, fmt.Errorf("invalid object id %q", id)
	}
	copy(out[:], b)
	return out, nil
}

// Writer writes one pack from start to end, so its target needs no seeking.
type Writer struct {
	w     io.Writer // the target and the hash at once
	sum   hash.Hash
	pos   int64
	index map[rawID]int64
	zw    *zlib.Writer // used again for each object: a new one allocates some 800 KB
	err   error        // the first failure; the file is useless after it

	// Whole makes Add store every object whole, without deltas.
	Whole  bool
	recent []candidate
	work   int64 // of all deltas so far, see maxWork
}

// candidate is a recent object that can be the base of the next ones.
type candidate struct {
	kind  byte
	pos   int64
	body  []byte
	index *deltaIndex // made when it is first needed
	chain chain
}

// chain is what reading an object costs.
type chain struct {
	deltas int
	bytes  int64 // all results and instructions
	packed int64 // the same, compressed
}

// packedWeight is what a compressed byte counts in work. Data made of nothing but empty blocks
// with code tables was measured at 70 ns for each byte, a copy of a delta at 0.45 ns.
const packedWeight = 128

// work is what maxWork limits.
func (c chain) work() int64 { return c.bytes + packedWeight*c.packed }

// ok reports whether a reader accepts it.
func (c chain) ok() bool { return c.deltas <= maxChain && (c.deltas == 0 || c.bytes <= maxChainBytes) }

const (
	windowObjects = 10
	windowBytes   = 64 << 20 // of bodies in memory
)

// NewWriter starts a pack on w.
func NewWriter(w io.Writer) (*Writer, error) {
	sum := sha256.New()
	p := &Writer{w: io.MultiWriter(w, sum), sum: sum, index: map[rawID]int64{}, zw: zlib.NewWriter(io.Discard)}
	p.write(binary.BigEndian.AppendUint32([]byte(magic), version))
	return p, p.err
}

func (p *Writer) write(b []byte) {
	if p.err != nil {
		return
	}
	n, err := p.w.Write(b)
	p.pos += int64(n)
	p.err = err
}

// Add appends one object. The caller vouches that id belongs to kind and body, and does not
// change body afterwards. Adding an ID twice is an error.
//
// The object becomes a delta if one of the last few objects of its kind is similar enough to
// save space. So the order matters: versions of one file should come one after the other.
func (p *Writer) Add(id, kind string, body []byte) error {
	if p.err != nil {
		return p.err
	}
	raw, err := parseID(id)
	if err != nil {
		return err
	}
	t, ok := typeOf(kind)
	if !ok {
		return fmt.Errorf("unknown object kind %q", kind)
	}
	if _, dup := p.index[raw]; dup {
		return fmt.Errorf("object %s is already in the pack", id)
	}
	if len(p.index) == MaxObjects {
		return errors.New("too many objects for one pack")
	}
	head := binary.AppendUvarint([]byte{t}, uint64(len(body)))
	data, err := p.deflate(body)
	if err != nil {
		return err
	}
	cost := chain{0, int64(len(body)), int64(len(data))}
	if base, delta := p.findBase(t, body); base != nil {
		small, err := p.deflate(delta)
		if err != nil {
			return err
		}
		// Up to 8 bytes more for the two numbers. If it is close, whole is better: it is faster
		// to read.
		with := base.chain.add(int64(len(body)+len(delta)), int64(len(small)))
		if len(small)+8 < len(data) && p.work+with.work() <= maxWork {
			head[0] |= deltaBit
			cost = with
			p.work += with.work()
			data = small
			head = binary.AppendUvarint(head, uint64(len(data)))
			head = binary.AppendUvarint(head, uint64(p.pos-base.pos))
			head = binary.AppendUvarint(head, uint64(len(delta)))
		}
	}
	if cost.deltas == 0 {
		head = binary.AppendUvarint(head, uint64(len(data)))
	}
	p.index[raw] = p.pos
	p.remember(candidate{kind: t, pos: p.pos, body: body, chain: cost})
	p.write(head)
	p.write(data)
	return p.err
}

func (p *Writer) deflate(b []byte) ([]byte, error) {
	var data bytes.Buffer
	p.zw.Reset(&data)
	if _, err := p.zw.Write(b); err != nil {
		return nil, err
	}
	err := p.zw.Close()
	return data.Bytes(), err
}

// add is the chain with one more delta.
func (c chain) add(bytes, packed int64) chain {
	return chain{c.deltas + 1, c.bytes + bytes, c.packed + packed}
}

// findBase returns the recent object from which body has the shortest delta, and the delta.
// Both are nil if none is worth it.
func (p *Writer) findBase(kind byte, body []byte) (best *candidate, delta []byte) {
	// Commits stay whole. They are small, so little is saved, and "joat log" reads all of them:
	// with deltas it took ten times as long (docs/benchmarks).
	if p.Whole || kind == typeCommit || len(body) > maxDeltaBody {
		return nil, nil
	}
	limit := len(body) // instructions as long as the body are useless, and readers refuse them
	for i := len(p.recent) - 1; i >= 0; i-- {
		c := &p.recent[i]
		if c.kind != kind || !c.chain.add(int64(len(body)), 0).ok() {
			continue
		}
		if c.index == nil {
			c.index = indexBase(c.body)
		}
		if d := makeDelta(c.body, c.index, body, limit); d != nil && c.chain.add(int64(len(body)+len(d)), 0).ok() {
			best, delta, limit = c, d, len(d)
		}
	}
	return best, delta
}

func (p *Writer) remember(c candidate) {
	if p.Whole || c.kind == typeCommit || len(c.body) < blockSize || len(c.body) > maxDeltaBody {
		return
	}
	p.recent = keep(p.recent, c)
}

// keep adds c to the recent objects and forgets the oldest ones. Reader and writer use the same
// rule, so when a pack is read from start to end, the base of a delta is still in memory.
func keep(recent []candidate, c candidate) []candidate {
	recent = append(recent, c)
	total := 0
	for _, c := range recent {
		total += len(c.body)
	}
	for len(recent) > windowObjects || total > windowBytes {
		total -= len(recent[0].body)
		recent = slices.Delete(recent, 0, 1) // it also clears the last place, so the body can go
	}
	return recent
}

// Close writes the index and the trailer and returns the checksum as hex. It does not close
// the target.
func (p *Writer) Close() (string, error) {
	ids := make([]rawID, 0, len(p.index))
	for id := range p.index {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b rawID) int { return bytes.Compare(a[:], b[:]) })

	index := make([]byte, 0, fanoutSize+int64(len(ids))*perObject+4)
	n := 0
	for i := range 256 {
		for n < len(ids) && int(ids[n][0]) <= i {
			n++
		}
		index = binary.BigEndian.AppendUint32(index, uint32(n))
	}
	for _, id := range ids {
		index = append(index, id[:]...)
	}
	for _, id := range ids {
		index = binary.BigEndian.AppendUint64(index, uint64(p.index[id]))
	}
	p.write(binary.BigEndian.AppendUint32(index, uint32(len(ids))))
	sum := p.sum.Sum(nil) // before the hash itself is written
	p.write(sum)
	if p.err != nil {
		return "", p.err
	}
	p.err = errors.New("the pack is closed")
	return hex.EncodeToString(sum), nil
}

// Pack is an open pack. It holds no part of the file in memory and may be used by several
// goroutines if its ReaderAt may.
type Pack struct {
	r     io.ReaderAt
	size  int64
	old   bool // version 1
	count int64
	index int64 // where the entries end and the index starts
}

// Open checks the frame of a pack of the given size: header, version, and that the number of
// objects fits. It does not verify the checksum; Verify does.
func Open(r io.ReaderAt, size int64) (*Pack, error) {
	if size < headerSize+fanoutSize+trailerSize {
		return nil, corrupt("a file of %d bytes is too short", size)
	}
	p := &Pack{r: r, size: size}
	head, err := p.bytes(0, headerSize)
	if err != nil {
		return nil, err
	}
	if string(head[:len(magic)]) != magic {
		return nil, corrupt("not a pack file")
	}
	v := binary.BigEndian.Uint32(head[len(magic):])
	if v != 1 && v != version {
		return nil, fmt.Errorf("pack version %d is not supported", v)
	}
	p.old = v == 1
	tail, err := p.bytes(size-trailerSize, 4)
	if err != nil {
		return nil, err
	}
	p.count = int64(binary.BigEndian.Uint32(tail))
	if p.count > int64(MaxObjects) {
		return nil, corrupt("%d objects, the limit is %d", p.count, MaxObjects)
	}
	p.index = size - trailerSize - p.count*perObject - fanoutSize
	if p.index < headerSize+p.count*minEntry {
		return nil, corrupt("%d objects do not fit in %d bytes", p.count, size)
	}
	return p, nil
}

// bytes reads n bytes at off. Callers ask only for ranges that they have checked.
func (p *Pack) bytes(off, n int64) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(io.NewSectionReader(p.r, off, n), b); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) { // it got shorter
			return nil, corrupt("the file ends early")
		}
		return nil, err
	}
	return b, nil
}

// Count returns the number of objects.
func (p *Pack) Count() int64 { return p.count }

// Old reports whether the pack has an older format than Writer writes.
func (p *Pack) Old() bool { return p.old }

// Size returns the size of the file.
func (p *Pack) Size() int64 { return p.size }

func (p *Pack) idAt(i int64) (rawID, error) {
	b, err := p.bytes(p.index+fanoutSize+i*idSize, idSize)
	if err != nil {
		return rawID{}, err
	}
	return rawID(b), nil
}

func (p *Pack) positionAt(i int64) (int64, error) {
	b, err := p.bytes(p.index+fanoutSize+p.count*idSize+i*8, 8)
	if err != nil {
		return 0, err
	}
	return p.position(b)
}

func (p *Pack) position(b []byte) (int64, error) {
	pos := binary.BigEndian.Uint64(b)
	if pos < uint64(headerSize) || pos >= uint64(p.index) {
		return 0, corrupt("position %d of an object is outside the entries", pos)
	}
	return int64(pos), nil
}

// Entry describes one stored object.
type Entry struct {
	Kind string
	Size int64 // of the body, as the file declares it

	Pos int64 // where the entry starts

	data, packed int64 // where the compressed data starts, and its size
	base         int64 // position of the entry of the base, or 0 if this is no delta
	delta        int64 // size of the instructions
}

// Find looks up an object. found is false if the pack does not have it.
func (p *Pack) Find(id string) (e Entry, found bool, err error) {
	want, err := parseID(id)
	if err != nil {
		return Entry{}, false, err
	}
	// The fan-out gives the range of IDs with the same first byte.
	lo, hi := int64(0), int64(0)
	from, n := p.index+int64(want[0])*4, int64(4)
	if want[0] > 0 {
		from, n = from-4, 8
	}
	b, err := p.bytes(from, n)
	if err != nil {
		return Entry{}, false, err
	}
	if want[0] > 0 {
		lo = int64(binary.BigEndian.Uint32(b))
	}
	hi = int64(binary.BigEndian.Uint32(b[n-4:]))
	if lo > hi || hi > p.count {
		return Entry{}, false, corrupt("the index is not in order")
	}
	var rerr error
	i := lo + int64(sort.Search(int(hi-lo), func(k int) bool {
		if rerr != nil {
			return true
		}
		got, err := p.idAt(lo + int64(k))
		rerr = err
		return bytes.Compare(got[:], want[:]) >= 0
	}))
	if rerr != nil {
		return Entry{}, false, rerr
	}
	if i == hi {
		return Entry{}, false, nil
	}
	if got, err := p.idAt(i); err != nil || got != want {
		return Entry{}, false, err
	}
	pos, err := p.positionAt(i)
	if err != nil {
		return Entry{}, true, err
	}
	e, err = p.entry(pos)
	return e, true, err
}

// entry reads the head of the entry at pos, which positionAt has checked.
func (p *Pack) entry(pos int64) (Entry, error) {
	b, err := p.bytes(pos, min(maxEntryLen, p.index-pos))
	if err != nil {
		return Entry{}, err
	}
	isDelta := b[0]&deltaBit != 0 && !p.old
	t := b[0]
	if isDelta {
		t -= deltaBit
	}
	kind, ok := kinds[t]
	if !ok {
		return Entry{}, corrupt("unknown entry type %d", b[0])
	}
	size, n, ok := number(b[1:])
	packed, m, ok2 := number(b[1+n:])
	if !ok || !ok2 {
		return Entry{}, corrupt("bad size of an entry")
	}
	e := Entry{Kind: kind, Size: size, Pos: pos, packed: packed}
	head := 1 + n + m
	if isDelta {
		back, n, ok := number(b[head:])
		delta, m, ok2 := number(b[head+n:])
		if !ok || !ok2 {
			return Entry{}, corrupt("bad size of an entry")
		}
		head += n + m
		// The base comes before its deltas, so a chain cannot go round in a circle.
		if back == 0 || back > pos-headerSize {
			return Entry{}, corrupt("the base of a delta is not before it")
		}
		if size > maxDeltaBody || delta >= size {
			return Entry{}, corrupt("a delta of %d bytes for a body of %d", delta, size)
		}
		e.base, e.delta = pos-back, delta
	}
	e.data = pos + int64(head)
	if packed > p.index-e.data {
		return Entry{}, corrupt("an entry runs into the index")
	}
	return e, nil
}

// number reads a uvarint in its shortest form that fits an int64. If it fails, n is 0.
func number(b []byte) (v int64, n int, ok bool) {
	u, n := binary.Uvarint(b)
	if n <= 0 || n > 1 && b[n-1] == 0 || u > math.MaxInt64 {
		return 0, 0, false
	}
	return int64(u), n, true
}

// baseOf returns the entry of the base of a delta.
func (p *Pack) baseOf(e Entry) (Entry, error) {
	b, err := p.entry(e.base)
	if err != nil {
		return Entry{}, err
	}
	if b.Kind != e.Kind {
		return Entry{}, corrupt("a %s is a delta of a %s", e.Kind, b.Kind)
	}
	if b.Size > maxDeltaBody {
		return Entry{}, corrupt("the base of a delta has %d bytes", b.Size)
	}
	return b, nil
}

var (
	errChain = corrupt("a chain of deltas is too long")
)

// ErrWork means that reading all objects of a pack would take too much work. It wraps ErrCorrupt,
// because no Writer makes such a pack.
var ErrWork = corrupt("reading all its objects would take too much work")

// maxUnfold is more than how many bytes zlib can make of one.
const maxUnfold = 1100

// Read returns the body of an entry. The caller must have checked e.Size against its own
// limit: at most e.Size bytes, and one more, are unpacked, and for a delta at most
// maxChainBytes on the way to it. It does not check the object's ID.
func (p *Pack) Read(e Entry) ([]byte, error) {
	deltas, whole, _, err := p.chainOf(e)
	if err != nil {
		return nil, err
	}
	body, err := p.unfold(whole, whole.Size)
	for i := len(deltas) - 1; i >= 0 && err == nil; i-- {
		body, err = p.apply(body, deltas[i])
	}
	if err != nil {
		return nil, err
	}
	return body, nil
}

// chainOf follows an entry to the whole body it is built on. It looks only at sizes, so a chain
// that is too long is refused before anything is unpacked. deltas[0] is e itself if e is a delta.
func (p *Pack) chainOf(e Entry) (deltas []Entry, whole Entry, cost chain, err error) {
	for e.base != 0 {
		cost = cost.add(e.Size+e.delta, e.packed)
		if !cost.ok() {
			return nil, Entry{}, cost, errChain
		}
		deltas = append(deltas, e)
		if e, err = p.baseOf(e); err != nil {
			return nil, Entry{}, cost, err
		}
	}
	cost.bytes += e.Size
	cost.packed += e.packed
	if !cost.ok() {
		return nil, Entry{}, cost, errChain
	}
	return deltas, e, cost, nil
}

// At returns the entry at a position that Walk gave.
func (p *Pack) At(pos int64) (Entry, error) {
	if pos < headerSize || pos >= p.index {
		return Entry{}, corrupt("position %d of an object is outside the entries", pos)
	}
	return p.entry(pos)
}

// apply makes the body of the delta e from the body of its base.
func (p *Pack) apply(base []byte, e Entry) ([]byte, error) {
	delta, err := p.unfold(e, e.delta)
	if err != nil {
		return nil, err
	}
	return applyDelta(base, delta, e.Size)
}

// Walk reads every object, in the order of the file, and calls f for each ID in the index. It
// needs no Verify before it: what cannot be read is reported to f, and the walk goes on. It ends
// if f returns an error, or with ErrCorrupt if that takes more work than for any pack from a
// Writer. allow is asked before a body is unpacked and may refuse its size.
func (p *Pack) Walk(allow func(id string, e Entry) error, f func(id string, e Entry, body []byte, err error) error) error {
	index, err := p.bytes(p.index+fanoutSize, p.count*perObject)
	if err != nil {
		return err
	}
	rows := make([]int32, p.count) // MaxObjects fits
	position := func(row int32) []byte { return index[p.count*idSize+int64(row)*8:][:8] }
	for i := range rows {
		rows[i] = int32(i)
	}
	slices.SortFunc(rows, func(a, b int32) int { return bytes.Compare(position(a), position(b)) })

	// Entries of a broken index may overlap, so whole objects have a limit here too: more than
	// zlib data as long as the file can cost.
	deltas, whole := maxWork, (maxUnfold+packedWeight)*p.size
	stop := false
	var recent []candidate
	read := func(id string, row int32) (e Entry, body []byte, err error) {
		pos, err := p.position(position(row))
		if err != nil {
			return e, nil, err
		}
		if e, err = p.entry(pos); err != nil {
			return e, nil, err
		}
		if err := allow(id, e); err != nil {
			return e, nil, err
		}
		_, base, cost, err := p.chainOf(e)
		if err != nil {
			return e, nil, err
		}
		// Nothing has checked the declared size of the whole body. If it is damaged, it must not
		// use up what the other objects need, so it counts as what its data can give at most.
		if base.packed < base.Size/maxUnfold {
			cost.bytes -= base.Size - maxUnfold*base.packed
		}
		budget := &whole
		if e.base != 0 {
			budget = &deltas
		}
		if *budget -= cost.work(); *budget < 0 {
			stop = true
			return e, nil, nil
		}
		i := slices.IndexFunc(recent, func(c candidate) bool { return e.base != 0 && c.pos == e.base })
		if i >= 0 {
			body, err = p.apply(recent[i].body, e)
		} else {
			body, err = p.Read(e)
		}
		if err == nil && len(body) >= blockSize && len(body) <= maxDeltaBody {
			recent = keep(recent, candidate{pos: pos, body: body})
		}
		return e, body, err
	}
	for _, row := range rows {
		id := hex.EncodeToString(index[int64(row)*idSize:][:idSize])
		e, body, err := read(id, row)
		if stop {
			return ErrWork
		}
		if err := f(id, e, body, err); err != nil {
			return err
		}
	}
	return nil
}

// unfold unpacks the data of an entry, which must have size bytes then.
func (p *Pack) unfold(e Entry, size int64) ([]byte, error) {
	src := &source{r: io.NewSectionReader(p.r, e.data, e.packed)}
	body, err := unpack(src, size)
	if src.err != nil {
		return nil, src.err // the disk failed; that says nothing about the pack
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	return body, nil
}

// source remembers a failed read, which the decompressor may report as damaged data.
type source struct {
	r   io.Reader
	err error
}

func (s *source) Read(b []byte) (int, error) {
	n, err := s.r.Read(b)
	if err != nil && !errors.Is(err, io.EOF) {
		s.err = err
	}
	return n, err
}

func unpack(r io.Reader, size int64) ([]byte, error) {
	// A bufio.Reader, because then the decompressor does not read past the end of its data and
	// bytes left over can be noticed.
	br := bufio.NewReader(r)
	zr, err := zlib.NewReader(br)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	limit := size
	if limit < math.MaxInt64 {
		limit++ // to notice a longer body, and to reach the end, where zlib checks its checksum
	}
	body, err := io.ReadAll(io.LimitReader(zr, limit)) // it grows with what arrives, not with what is declared
	if err != nil {
		return nil, err
	}
	if int64(len(body)) != size {
		return nil, fmt.Errorf("an object does not have the declared %d bytes", size)
	}
	if _, err := br.ReadByte(); err == nil {
		return nil, errors.New("unused bytes after an object")
	}
	return body, nil
}

// IDs returns the IDs of all objects, in the order of the index.
func (p *Pack) IDs() ([]string, error) {
	b, err := p.bytes(p.index+fanoutSize, p.count*idSize)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, p.count)
	for id := range slices.Chunk(b, idSize) {
		ids = append(ids, hex.EncodeToString(id))
	}
	return ids, nil
}

// Verify checks the frame completely: the checksum, the order of the index, and that the
// entries fill the file without gaps, and that every delta has a base and a chain that Read
// accepts. It returns the checksum. It does not unpack objects.
func (p *Pack) Verify() (string, error) {
	sum := sha256.New()
	if n, err := io.Copy(sum, io.NewSectionReader(p.r, 0, p.size-sha256.Size)); err != nil {
		return "", err
	} else if n != p.size-sha256.Size {
		return "", corrupt("the file ends early")
	}
	want, err := p.bytes(p.size-sha256.Size, sha256.Size)
	if err != nil {
		return "", err
	}
	if !bytes.Equal(sum.Sum(nil), want) {
		return "", corrupt("wrong checksum")
	}
	index, err := p.bytes(p.index, fanoutSize+p.count*perObject)
	if err != nil {
		return "", err
	}
	fanout, ids, rows := index[:fanoutSize], index[fanoutSize:fanoutSize+p.count*idSize], index[fanoutSize+p.count*idSize:]
	n := int64(0)
	for i := range 256 {
		for n < p.count && int(ids[n*idSize]) <= i {
			n++
		}
		if int64(binary.BigEndian.Uint32(fanout[i*4:])) != n {
			return "", corrupt("the index is not in order")
		}
	}
	positions := make([]int64, p.count)
	for i := range p.count {
		if i > 0 && bytes.Compare(ids[(i-1)*idSize:i*idSize], ids[i*idSize:(i+1)*idSize]) >= 0 {
			return "", corrupt("the index is not in order")
		}
		if positions[i], err = p.position(rows[i*8:]); err != nil {
			return "", err
		}
	}
	slices.Sort(positions)
	next := headerSize
	chains := make([]chain, p.count) // in the order of positions
	work := int64(0)
	for i, pos := range positions {
		if pos != next {
			return "", corrupt("the entries overlap or leave a gap")
		}
		e, err := p.entry(pos)
		if err != nil {
			return "", err
		}
		next = e.data + e.packed
		chains[i] = chain{0, e.Size, e.packed}
		if e.base == 0 {
			continue
		}
		k, found := slices.BinarySearch(positions, e.base)
		if !found {
			return "", corrupt("the base of a delta is not an entry")
		}
		if _, err := p.baseOf(e); err != nil {
			return "", err
		}
		if chains[i] = chains[k].add(e.Size+e.delta, e.packed); !chains[i].ok() {
			return "", errChain
		}
		if work += chains[i].work(); work > maxWork {
			return "", ErrWork
		}
	}
	if next != p.index {
		return "", corrupt("unused bytes before the index")
	}
	return hex.EncodeToString(want), nil
}
