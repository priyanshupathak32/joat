package pack

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"testing"
)

// versions returns n versions of one text, each with one changed line.
func versions(n int) []object {
	r := rand.New(rand.NewSource(3))
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d %x\n", i, r.Int63())
	}
	var out []object
	for i := range n {
		lines[r.Intn(len(lines))] = fmt.Sprintf("changed in version %d %x\n", i, r.Int63())
		var body []byte
		for _, l := range lines {
			body = append(body, l...)
		}
		out = append(out, obj("blob", body))
	}
	return out
}

func delta(base, body []byte) []byte {
	return makeDelta(base, indexBase(base), body, len(body)*2+100)
}

func TestDeltaRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	noise := make([]byte, 5000)
	r.Read(noise)
	zeros := make([]byte, 5000)
	for name, tc := range map[string]struct {
		base, body []byte
		max        int // the instructions may not be longer
	}{
		"the same":             {noise, noise, 5},
		"changed in between":   {noise, slices.Concat(noise[:2000], []byte("new"), noise[2003:]), 20},
		"longer at the start":  {noise, slices.Concat([]byte("start"), noise), 15},
		"longer at the end":    {noise, slices.Concat(noise, []byte("end")), 15},
		"cut at both ends":     {noise, noise[7:4990], 10},
		"parts change places":  {noise, slices.Concat(noise[3000:], noise[:3000]), 15},
		"nothing in common":    {noise, zeros, 5010},
		"only repeated blocks": {zeros, zeros[:4000], 10},
		"longer than the base": {zeros[:100], zeros, 300},
		"short":                {noise, []byte("short"), 10},
		"exactly one block":    {noise[:16], noise[:16], 5},
	} {
		d := delta(tc.base, tc.body)
		if len(d) == 0 || len(d) > tc.max {
			t.Errorf("%s: %d bytes of instructions, want 1 to %d", name, len(d), tc.max)
		}
		if got, err := applyDelta(tc.base, d, int64(len(tc.body))); err != nil || !bytes.Equal(got, tc.body) {
			t.Errorf("%s: %d bytes, %v", name, len(got), err)
		}
		if makeDelta(tc.base, indexBase(tc.base), tc.body, len(d)) != nil {
			t.Errorf("%s: the limit is not kept", name)
		}
	}
}

func FuzzDelta(f *testing.F) {
	f.Add([]byte("0123456789abcdef0123456789abcdef"), []byte("x0123456789abcdefy"))
	f.Fuzz(func(t *testing.T, base, body []byte) {
		if len(base) < blockSize || len(body) == 0 {
			return
		}
		if got, err := applyDelta(base, delta(base, body), int64(len(body))); err != nil || !bytes.Equal(got, body) {
			t.Fatalf("%q, %v", got, err)
		}
		applyDelta(base, body, 1000) // any instructions: only no panic
	})
}

func ins(s string) []byte { return append(binary.AppendUvarint(nil, uint64(len(s))<<1), s...) }

func cp(from, n uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(nil, n<<1|1), from)
}

func TestBadInstructions(t *testing.T) {
	base := []byte("0123456789")
	if got, err := applyDelta(base, slices.Concat(cp(8, 2), ins("x"), cp(0, 10)), 13); err != nil || string(got) != "89x0123456789" {
		t.Fatalf("honest: %q, %v", got, err)
	}
	for name, d := range map[string][]byte{
		"nothing":               nil,
		"too short":             ins("abcd"),
		"insert too long":       ins("abcdef"),
		"copy too long":         cp(0, 6),
		"copy past the end":     cp(6, 5),
		"copy from far away":    cp(1<<62, 5),
		"copy of a huge length": cp(0, 1<<61),
		"empty copy":            append(cp(0, 0), ins("abcde")...),
		"empty insert":          append([]byte{0}, ins("abcde")...),
		"insert ends early":     ins("abcde")[:4],
		"copy without position": {5<<1 | 1},
		"number not finished":   {0x80},
		"bytes after it":        append(ins("abcde"), 2, 'x'),
	} {
		if _, err := applyDelta(base, d, 5); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func entryOf(t *testing.T, p *Pack, id string) Entry {
	t.Helper()
	e, found, err := p.Find(id)
	if err != nil || !found {
		t.Fatalf("Find(%s) = %v, %v", id, found, err)
	}
	return e
}

func TestVersionsBecomeDeltas(t *testing.T) {
	objects := versions(100)
	objects = append(objects, obj("commit", objects[99].body)) // another kind: never a base
	b, sum := build(t, objects)
	var whole bytes.Buffer
	w, err := NewWriter(&whole)
	if err != nil {
		t.Fatal(err)
	}
	w.Whole = true
	for _, o := range objects {
		if err := w.Add(o.id, o.kind, o.body); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if len(b)*5 > whole.Len() {
		t.Errorf("%d bytes with deltas, %d without", len(b), whole.Len())
	}
	p, err := open(b)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.Verify(); err != nil || got != sum {
		t.Errorf("Verify = %s, %v", got, err)
	}
	deltas := 0
	for _, o := range objects {
		e := entryOf(t, p, o.id)
		if e.base != 0 {
			deltas++
		}
		if body, err := p.Read(e); err != nil || !bytes.Equal(body, o.body) {
			t.Fatalf("%d bytes, %v", len(body), err)
		}
	}
	if deltas < 90 {
		t.Errorf("%d deltas in 100 versions", deltas)
	}
	if entryOf(t, p, objects[100].id).base != 0 {
		t.Error("a commit is a delta of a blob")
	}
}

// What is written can be read, also at the limits.
func TestWriterKeepsTheLimits(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	big := make([]byte, maxDeltaBody+1)
	r.Read(big)
	var objects []object
	for i := range 6 { // together more than one chain may unfold
		body := bytes.Clone(big[:maxDeltaBody])
		body[i] ^= 0xff
		objects = append(objects, obj("blob", body))
	}
	over := bytes.Clone(big)
	over[0] ^= 1
	objects = append(objects, obj("blob", big), obj("blob", over))
	b, _ := build(t, objects)
	p, err := open(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Verify(); err != nil {
		t.Error(err)
	}
	for i, o := range objects {
		e := entryOf(t, p, o.id)
		if body, err := p.Read(e); err != nil || !bytes.Equal(body, o.body) {
			t.Errorf("%d: %d bytes, %v", i, len(body), err)
		}
		if i >= 6 && e.base != 0 {
			t.Errorf("%d: a delta of %d bytes", i, e.Size)
		}
	}
	if entryOf(t, p, objects[1].id).base == 0 {
		t.Error("a body of the largest size is no delta")
	}
}

// deltaEntry is an entry of our choice whose base is back bytes before it.
func deltaEntry(kind byte, size, back, declared uint64, z []byte) []byte {
	b := binary.AppendUvarint([]byte{kind | deltaBit}, size)
	b = binary.AppendUvarint(b, uint64(len(z)))
	b = binary.AppendUvarint(b, back)
	b = binary.AppendUvarint(b, declared)
	return append(b, z...)
}

// packOf makes a pack of entries, with IDs 1, 2, 3 ... in this order.
func packOf(entries ...[]byte) []byte {
	var rows []row
	pos := uint64(headerSize)
	for i, e := range entries {
		rows = append(rows, row{rawID{byte(i >> 8), byte(i), 1}, pos})
		pos += uint64(len(e))
	}
	return forgeIndex(slices.Concat(entries...), honest(rows), rows, uint32(len(rows)))
}

// readLast reads the last object of a pack of n.
func readLast(t *testing.T, b []byte, n int) (body []byte, rerr, verr error) {
	t.Helper()
	p, err := open(b)
	if err != nil {
		t.Fatal(err)
	}
	_, verr = p.Verify()
	id := rawID{byte((n - 1) >> 8), byte(n - 1), 1}
	e, _, err := p.Find(hex.EncodeToString(id[:]))
	if err != nil {
		return nil, err, verr
	}
	body, rerr = p.Read(e)
	return body, rerr, verr
}

func TestHostileDeltas(t *testing.T) {
	z := func(b []byte) []byte { return deflate(t, b) }
	text := []byte("some text that is the base")
	zt := z(text)
	base := entryBytes(1, uint64(len(text)), uint64(len(zt)), zt)
	back := uint64(len(base))
	d := cp(0, 20)
	zd := z(d)
	good := deltaEntry(1, 20, back, 2, zd)
	if body, rerr, verr := readLast(t, packOf(base, good), 2); rerr != nil || verr != nil || string(body) != string(text[:20]) {
		t.Fatalf("honest: %q, %v, %v", body, rerr, verr)
	}
	// An entry whose data has another whole entry in it, stored without compression.
	var stored bytes.Buffer
	zw, err := zlib.NewWriterLevel(&stored, zlib.NoCompression)
	if err != nil {
		t.Fatal(err)
	}
	zw.Write(base)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	outer := entryBytes(1, uint64(len(base)), uint64(stored.Len()), stored.Bytes())
	toInner := uint64(len(outer) - bytes.Index(outer, base))
	if body, rerr, _ := readLast(t, packOf(outer, deltaEntry(1, 20, toInner, 2, zd)), 2); rerr != nil || string(body) != string(text[:20]) {
		t.Fatalf("the entry inside: %q, %v", body, rerr) // a lookup cannot notice it, and the ID decides
	}
	if _, _, verr := readLast(t, packOf(outer, deltaEntry(1, 20, toInner, 2, zd)), 2); !errors.Is(verr, ErrCorrupt) {
		t.Errorf("a base inside another entry: Verify = %v", verr)
	}

	large := z(make([]byte, maxDeltaBody+1))
	hugeBase := entryBytes(1, maxDeltaBody+1, uint64(len(large)), large)
	for name, tc := range map[string]struct {
		entries [][]byte
		verify  bool // Verify sees it without unpacking
	}{
		"its own base":              {[][]byte{base, deltaEntry(1, 20, 0, 2, zd)}, true},
		"base in the header":        {[][]byte{base, deltaEntry(1, 20, back+1, 2, zd)}, true},
		"base before the file":      {[][]byte{base, deltaEntry(1, 20, 1<<62, 2, zd)}, true},
		"base inside an entry":      {[][]byte{base, deltaEntry(1, 20, back-1, 2, zd)}, true},
		"base of another kind":      {[][]byte{base, deltaEntry(2, 20, back, 2, zd)}, true},
		"base too large":            {[][]byte{hugeBase, deltaEntry(1, 20, uint64(len(hugeBase)), 2, zd)}, true},
		"result too large":          {[][]byte{base, deltaEntry(1, maxDeltaBody+1, back, 2, zd)}, true},
		"instructions too large":    {[][]byte{base, deltaEntry(1, 20, back, 20, zd)}, true},
		"other size of the result":  {[][]byte{base, deltaEntry(1, 21, back, 2, zd)}, false},
		"fewer instructions":        {[][]byte{base, deltaEntry(1, 20, back, 3, zd)}, false},
		"more instructions":         {[][]byte{base, deltaEntry(1, 20, back, 1, zd)}, false},
		"instructions are no zlib":  {[][]byte{base, deltaEntry(1, 20, back, 2, []byte("not zlib at all"))}, false},
		"the base has another size": {[][]byte{entryBytes(1, 25, uint64(len(zt)), zt), good}, false},
	} {
		_, rerr, verr := readLast(t, packOf(tc.entries...), len(tc.entries))
		if !errors.Is(rerr, ErrCorrupt) {
			t.Errorf("%s: Read = %v", name, rerr)
		}
		if tc.verify != (verr != nil) || verr != nil && !errors.Is(verr, ErrCorrupt) {
			t.Errorf("%s: Verify = %v", name, verr)
		}
	}

	// Version 1 has no deltas.
	b := packOf(base, good)
	b[len(magic)+3] = 1
	if _, rerr, _ := readLast(t, b, 2); !errors.Is(rerr, ErrCorrupt) {
		t.Errorf("a delta in version 1: %v", rerr)
	}
}

// chainOf makes a chain of n deltas, each a copy of a body of the given size.
func chainOf(t *testing.T, n, size int) []byte {
	z := deflate(t, make([]byte, size))
	entries := [][]byte{entryBytes(1, uint64(size), uint64(len(z)), z)}
	d := cp(0, uint64(size))
	zd := deflate(t, d)
	for range n {
		entries = append(entries, deltaEntry(1, uint64(size), uint64(len(entries[len(entries)-1])), uint64(len(d)), zd))
	}
	return packOf(entries...)
}

func TestLongChains(t *testing.T) {
	for name, tc := range map[string]struct {
		n, size int
		ok      bool
	}{
		"longest":       {maxChain, 100, true},
		"one too long":  {maxChain + 1, 100, false},
		"300 deltas":    {300, 100, false},
		"most bytes":    {6, 9 << 20, true},
		"too many":      {7, 9 << 20, false},
		"far too many":  {maxChain, maxDeltaBody, false},
		"too many by 1": {3, maxDeltaBody, false}, // the instructions count too
	} {
		b := chainOf(t, tc.n, tc.size)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, rerr, verr := readLast(t, b, tc.n+1)
		runtime.ReadMemStats(&after)
		for _, err := range []error{rerr, verr} {
			if tc.ok != (err == nil) || err != nil && !errors.Is(err, ErrCorrupt) {
				t.Errorf("%s: %v", name, err)
			}
		}
		// A chain that is refused is refused before anything is unpacked.
		if used := after.TotalAlloc - before.TotalAlloc; !tc.ok && used > 1<<20 {
			t.Errorf("%s: %d bytes allocated", name, used)
		}
	}
}

type countReads struct {
	*bytes.Reader
	n int
}

func (c *countReads) ReadAt(p []byte, off int64) (int, error) {
	c.n++
	return c.Reader.ReadAt(p, off)
}

// A chain of a million deltas must not be followed to its end for each of them.
func TestALongChainIsNotFollowed(t *testing.T) {
	b := chainOf(t, 1000, 100)
	r := &countReads{Reader: bytes.NewReader(b)}
	p, err := Open(r, int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	id := rawID{1000 >> 8, 1000 & 0xff, 1}
	e := entryOf(t, p, hex.EncodeToString(id[:]))
	r.n = 0
	if _, err := p.Read(e); !errors.Is(err, ErrCorrupt) || r.n > maxChain+2 {
		t.Errorf("%d reads, %v", r.n, err)
	}
}

// A few bytes of instructions that copy far more than they declare must not cost the memory.
func TestCopiesStopAtTheDeclaredSize(t *testing.T) {
	base := make([]byte, 1<<20)
	d := bytes.Repeat(cp(0, 1<<20), 100)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := applyDelta(base, d, 1000)
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; !errors.Is(err, ErrCorrupt) || used > 1<<20 {
		t.Errorf("%d bytes allocated, %v", used, err)
	}
}

// One byte over the limit for deltas, and nearly the same as the object before it.
func TestLargeObjectsAreWhole(t *testing.T) {
	big := make([]byte, maxDeltaBody+1)
	rand.New(rand.NewSource(6)).Read(big)
	objects := []object{obj("blob", big[:maxDeltaBody]), obj("blob", big)}
	b, _ := build(t, objects)
	p, err := open(b)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := p.Read(entryOf(t, p, objects[1].id)); err != nil || !bytes.Equal(body, big) {
		t.Errorf("%d bytes, %v", len(body), err)
	}
}

func FuzzDeltaEntry(f *testing.F) {
	z := deflate(f, []byte("some text that is the base"))
	base := entryBytes(1, 26, uint64(len(z)), z)
	d := cp(0, 20)
	f.Add(deltaEntry(1, 20, uint64(len(base)), 2, deflate(f, d)))
	f.Fuzz(func(t *testing.T, entry []byte) {
		if len(entry) > 0 {
			check(t, packOf(base, entry))
		}
	})
}

// "joat log" reads every commit, so none may need a chain of others.
func TestCommitsAreWhole(t *testing.T) {
	var objects []object
	for _, o := range versions(5) {
		objects = append(objects, obj("commit", o.body))
	}
	b, _ := build(t, objects)
	p, err := open(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objects {
		if e := entryOf(t, p, o.id); e.base != 0 {
			t.Errorf("commit %s is a delta", o.id)
		}
	}
}
