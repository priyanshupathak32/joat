// Package pack reads and writes pack files: many objects in one file, with an index at the
// end (docs/decisions/0038-packs.md). It knows the file format only. Package store decides
// where packs live, how large an object may be, and checks each object's ID.
//
//	header   "JOATPACK", version uint32
//	entries  type byte, uvarint body size, uvarint compressed size, zlib data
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
	version = 1

	idSize      = sha256.Size
	headerSize  = int64(len(magic) + 4)
	fanoutSize  = int64(256 * 4)
	trailerSize = int64(4 + sha256.Size)
	perObject   = int64(idSize + 8) // in the index
	minEntry    = int64(3 + 8)      // type, two sizes, and the shortest zlib stream
	maxEntryLen = 1 + 2*binary.MaxVarintLen64
)

// MaxObjects is the largest number of objects in one pack. fsck keeps something for each, and an
// object costs whoever makes the file only some 50 bytes (ADR 0038). It is a variable so that a
// test can lower it.
var MaxObjects = 5_000_000

// ErrCorrupt means that the file is not a valid pack, or that a part of it is damaged.
var ErrCorrupt = errors.New("pack is corrupt")

func corrupt(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrCorrupt}, args...)...)
}

var kinds = map[byte]string{1: "blob", 2: "tree", 3: "commit"}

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
}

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

// Add appends one object. The caller vouches that id belongs to kind and body. Adding an ID
// twice is an error.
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
	var data bytes.Buffer
	p.zw.Reset(&data)
	if _, err := p.zw.Write(body); err != nil {
		return err
	}
	if err := p.zw.Close(); err != nil {
		return err
	}
	p.index[raw] = p.pos
	head := binary.AppendUvarint([]byte{t}, uint64(len(body)))
	p.write(binary.AppendUvarint(head, uint64(data.Len())))
	p.write(data.Bytes())
	return p.err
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
	if v := binary.BigEndian.Uint32(head[len(magic):]); v != version {
		return nil, fmt.Errorf("pack version %d is not supported", v)
	}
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

	data, packed int64 // where the compressed data starts, and its size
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
	kind, ok := kinds[b[0]]
	if !ok {
		return Entry{}, corrupt("unknown entry type %d", b[0])
	}
	size, n, ok := number(b[1:])
	packed, m, ok2 := number(b[1+n:])
	if !ok || !ok2 {
		return Entry{}, corrupt("bad size of an entry")
	}
	e := Entry{Kind: kind, Size: size, data: pos + int64(1+n+m), packed: packed}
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

// Read returns the body of an entry. The caller must have checked e.Size against its own
// limit: at most e.Size bytes, and one more, are unpacked. It does not check the object's ID.
func (p *Pack) Read(e Entry) ([]byte, error) {
	src := &source{r: io.NewSectionReader(p.r, e.data, e.packed)}
	body, err := unpack(src, e.Size)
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
// entries fill the file without gaps. It returns the checksum. It does not unpack objects.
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
	for _, pos := range positions {
		if pos != next {
			return "", corrupt("the entries overlap or leave a gap")
		}
		e, err := p.entry(pos)
		if err != nil {
			return "", err
		}
		next = e.data + e.packed
	}
	if next != p.index {
		return "", corrupt("unused bytes before the index")
	}
	return hex.EncodeToString(want), nil
}
