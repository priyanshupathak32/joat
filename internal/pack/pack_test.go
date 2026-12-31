package pack

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type object struct {
	id, kind string
	body     []byte
}

func obj(kind string, body []byte) object {
	sum := sha256.Sum256(append(fmt.Appendf(nil, "%s %d\x00", kind, len(body)), body...))
	return object{hex.EncodeToString(sum[:]), kind, body}
}

func build(t testing.TB, objects []object) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objects {
		if err := w.Add(o.id, o.kind, o.body); err != nil {
			t.Fatal(err)
		}
	}
	sum, err := w.Close()
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), sum
}

func open(b []byte) (*Pack, error) { return Open(bytes.NewReader(b), int64(len(b))) }

func some(n int) []object {
	r := rand.New(rand.NewSource(1))
	kinds := []string{"blob", "tree", "commit"}
	var out []object
	for i := range n {
		body := fmt.Appendf(nil, "object %d ", i)
		if i%3 == 0 {
			body = append(body, bytes.Repeat([]byte("text "), r.Intn(300))...)
		} else {
			noise := make([]byte, r.Intn(300))
			r.Read(noise)
			body = append(body, noise...)
		}
		out = append(out, obj(kinds[i%3], body))
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	big := make([]byte, 3<<20)
	rand.New(rand.NewSource(2)).Read(big)
	for name, objects := range map[string][]object{
		"none":  nil,
		"empty": {obj("blob", nil), obj("tree", nil)},
		"large": {obj("blob", big), obj("blob", make([]byte, 5<<20))},
		"many":  some(2000), // several IDs for each first byte
	} {
		b, sum := build(t, objects)
		p, err := open(b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, err := p.Verify(); err != nil || got != sum {
			t.Errorf("%s: Verify = %s, %v, want %s", name, got, err, sum)
		}
		var want []string
		for _, o := range objects {
			want = append(want, o.id)
			e, found, err := p.Find(o.id)
			if err != nil || !found || e.Kind != o.kind || e.Size != int64(len(o.body)) {
				t.Fatalf("%s: Find(%s) = %+v, %v, %v", name, o.id, e, found, err)
			}
			if body, err := p.Read(e); err != nil || !bytes.Equal(body, o.body) {
				t.Fatalf("%s: Read(%s): %d bytes, %v", name, o.id, len(body), err)
			}
		}
		slices.Sort(want)
		if got, err := p.IDs(); err != nil || !slices.Equal(got, want) || p.Count() != int64(len(want)) {
			t.Errorf("%s: IDs: %d of %d, %v", name, len(got), len(want), err)
		}
		// Not there: before the first, after the last, and beside each one.
		absent := []string{strings.Repeat("0", 64), strings.Repeat("f", 64)}
		for _, id := range want {
			last := byte('0')
			if id[63] == '0' {
				last = '1'
			}
			absent = append(absent, id[:63]+string(last))
		}
		for _, id := range absent {
			if _, found, err := p.Find(id); found || err != nil {
				t.Errorf("%s: Find(absent %s) = %v, %v", name, id, found, err)
			}
		}
	}
}

func TestSameObjectsSameFile(t *testing.T) {
	a, _ := build(t, some(50))
	b, _ := build(t, some(50))
	if !bytes.Equal(a, b) {
		t.Error("two packs of the same objects differ")
	}
}

func TestWriterRefuses(t *testing.T) {
	var buf bytes.Buffer
	w, err := NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	o := obj("blob", []byte("x"))
	if err := w.Add(o.id, o.kind, o.body); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]object{
		"twice":        o,
		"kind":         {strings.Repeat("0", 64), "tag", nil},
		"short id":     {"abc", "blob", nil},
		"upper case":   {strings.Repeat("A", 64), "blob", nil},
		"not a number": {strings.Repeat("z", 64), "blob", nil},
	} {
		if err := w.Add(bad.id, bad.kind, bad.body); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if p, err := open(buf.Bytes()); err != nil || p.Count() != 1 {
		t.Errorf("a refused object must leave the pack as it was: %v", err)
	}
	if err := w.Add(strings.Repeat("0", 64), "blob", nil); err == nil {
		t.Error("Add after Close: no error")
	}
	if _, err := w.Close(); err == nil {
		t.Error("second Close: no error")
	}
}

// failAfter fails once n bytes have been written.
type failAfter struct{ n int }

var errFull = errors.New("disk full")

func (f *failAfter) Write(b []byte) (int, error) {
	if len(b) > f.n {
		n := f.n
		f.n = 0
		return n, errFull
	}
	f.n -= len(b)
	return len(b), nil
}

func TestWriterReportsAFullDisk(t *testing.T) {
	objects := some(5)
	whole, _ := build(t, objects)
	for n := 0; n < len(whole); n += 13 {
		w, err := NewWriter(&failAfter{n})
		for _, o := range objects {
			if err == nil {
				err = w.Add(o.id, o.kind, o.body)
			}
		}
		// Close must fail too if an Add did, also if the caller did not look.
		if _, cerr := w.Close(); !errors.Is(cerr, errFull) {
			t.Fatalf("%d bytes: Close = %v", n, cerr)
		}
	}
}

// use does everything a reader can do, to see that nothing panics, and returns what Open or
// Verify say.
func use(b []byte, objects []object) error {
	p, err := open(b)
	if err != nil {
		return err
	}
	p.IDs()
	for _, o := range objects {
		if e, found, err := p.Find(o.id); err == nil && found && e.Size < 1<<20 {
			p.Read(e)
		}
	}
	_, err = p.Verify()
	return err
}

// Every damaged byte and every shorter file is noticed by Open or Verify, and nothing panics.
func TestDamageIsNoticed(t *testing.T) {
	objects := some(6)
	good, _ := build(t, objects)
	if err := use(good, objects); err != nil {
		t.Fatalf("the undamaged pack: %v", err)
	}
	for i := range good {
		for _, bit := range []byte{1, 0x80, 0xff} {
			b := bytes.Clone(good)
			b[i] ^= bit
			if use(b, objects) == nil {
				t.Errorf("byte %d changed: not noticed", i)
			}
		}
	}
	for n := range good {
		if use(good[:n], objects) == nil {
			t.Errorf("cut to %d bytes: not noticed", n)
		}
	}
	if use(append(bytes.Clone(good), 0), objects) == nil {
		t.Error("one byte more: not noticed")
	}
}

func deflate(t testing.TB, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write(b)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// row is one line of an index.
type row struct {
	id  rawID
	pos uint64
}

// honest is the fan-out that belongs to rows.
func honest(rows []row) (out [256]uint32) {
	for i := range out {
		for _, r := range rows {
			if int(r.id[0]) <= i {
				out[i]++
			}
		}
	}
	return out
}

// forgeIndex makes a pack with entries and an index of our choice and a valid checksum.
func forgeIndex(entries []byte, fanout [256]uint32, rows []row, count uint32) []byte {
	b := binary.BigEndian.AppendUint32([]byte(magic), version)
	b = append(b, entries...)
	for _, n := range fanout {
		b = binary.BigEndian.AppendUint32(b, n)
	}
	for _, r := range rows {
		b = append(b, r.id[:]...)
	}
	for _, r := range rows {
		b = binary.BigEndian.AppendUint64(b, r.pos)
	}
	b = binary.BigEndian.AppendUint32(b, count)
	sum := sha256.Sum256(b)
	return append(b, sum[:]...)
}

// forge makes a pack with one entry of our choice.
func forge(id rawID, entry []byte, pos uint64, count uint32) []byte {
	rows := []row{{id, pos}}
	return forgeIndex(entry, honest(rows), rows, count)
}

func entryBytes(t byte, size, packed uint64, data []byte) []byte {
	return append(binary.AppendUvarint(binary.AppendUvarint([]byte{t}, size), packed), data...)
}

// A pack with a valid checksum can still lie: whoever makes it computes the checksum too.
func TestHostilePacks(t *testing.T) {
	id := rawID{7}
	hexID := hex.EncodeToString(id[:])
	z := deflate(t, []byte("hello"))
	n := uint64(len(z))
	const at = uint64(headerSize)
	good := entryBytes(1, 5, n, z)
	if p, err := open(forge(id, good, at, 1)); err != nil {
		t.Fatal(err)
	} else if e, found, err := p.Find(hexID); !found || err != nil {
		t.Fatalf("the honest one: %v, %v", found, err)
	} else if body, err := p.Read(e); err != nil || string(body) != "hello" {
		t.Fatalf("the honest one: %q, %v", body, err)
	}

	for name, b := range map[string][]byte{
		"too many objects":        forge(id, good, at, 2),
		"4 billion objects":       forge(id, good, at, 1<<32-1),
		"position in the header":  forge(id, good, 0, 1),
		"position in the index":   forge(id, good, at+uint64(len(good)), 1),
		"position far away":       forge(id, good, 1<<63+5, 1),
		"position in the middle":  forge(id, good, at+1, 1),
		"type 0":                  forge(id, entryBytes(0, 5, n, z), at, 1),
		"a delta without a base":  forge(id, entryBytes(17, 5, n, z), at, 1),
		"type 32":                 forge(id, entryBytes(32, 5, n, z), at, 1),
		"size too small":          forge(id, entryBytes(1, 4, n, z), at, 1),
		"size too large":          forge(id, entryBytes(1, 6, n, z), at, 1),
		"size 2^63":               forge(id, entryBytes(1, 1<<63, n, z), at, 1),
		"size 2^63-1":             forge(id, entryBytes(1, 1<<63-1, n, z), at, 1),
		"compressed size huge":    forge(id, entryBytes(1, 5, 1<<62, z), at, 1),
		"runs into the index":     forge(id, entryBytes(1, 5, n+1, z), at, 1),
		"compressed size small":   forge(id, entryBytes(1, 5, n-1, z), at, 1),
		"bytes after the data":    forge(id, entryBytes(1, 5, n+3, append(bytes.Clone(z), 1, 2, 3)), at, 1),
		"not zlib":                forge(id, entryBytes(1, 5, 12, []byte("not zlib at ")), at, 1),
		"number not the shortest": forge(id, append([]byte{1, 0x85, 0x00}, append([]byte{byte(n)}, z...)...), at, 1),
	} {
		p, err := open(b)
		if err != nil {
			if !errors.Is(err, ErrCorrupt) {
				t.Errorf("%s: Open: %v", name, err)
			}
			continue
		}
		e, found, err := p.Find(hexID)
		if err == nil && found {
			_, err = p.Read(e)
		}
		if !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: found %v, err = %v, want ErrCorrupt", name, found, err)
		}
	}

	// Data that would run into the index is refused before it is read.
	for _, packed := range []uint64{n + 1, 1 << 62} {
		p, err := open(forge(id, entryBytes(1, 5, packed, z), at, 1))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := p.Find(hexID); !errors.Is(err, ErrCorrupt) {
			t.Errorf("compressed size %d: Find = %v", packed, err)
		}
	}
	// Gaps are harmless for reading, but Verify reports them.
	b := forge(id, append(bytes.Clone(good), "hidden"...), at, 1)
	if p, err := open(b); err != nil {
		t.Error(err)
	} else if _, err := p.Verify(); !errors.Is(err, ErrCorrupt) {
		t.Errorf("hidden bytes: Verify = %v", err)
	}
	// Another version is not damage.
	b = forge(id, good, at, 1)
	b[len(magic)+3] = 3
	if _, err := open(b); err == nil || errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "version 3") {
		t.Errorf("version 3: %v", err)
	}
}

// repack deletes old packs because Verify vouches for their list of IDs, so each of its checks
// must hold by itself, also when the checksum is right.
func TestVerifyChecksTheIndex(t *testing.T) {
	entry := func(text string) []byte {
		z := deflate(t, []byte(text))
		return entryBytes(1, uint64(len(text)), uint64(len(z)), z)
	}
	one, two := entry("one"), entry("two!")
	entries := slices.Concat(one, two)
	first, second := uint64(headerSize), uint64(headerSize)+uint64(len(one))
	a, b := rawID{3, 1}, rawID{9, 1}
	rows := []row{{a, first}, {b, second}}
	change := func(at int, n uint32) [256]uint32 {
		f := honest(rows)
		f[at] = n
		return f
	}
	long := entry("long enough that two objects could fit")
	inside := entryBytes(1, 3, uint64(len(long)), long) // an entry whose data is an entry

	for name, tc := range map[string]struct {
		entries []byte
		fanout  [256]uint32
		rows    []row
		ok      bool
	}{
		"honest":                  {entries, honest(rows), rows, true},
		"honest, other positions": {entries, honest(rows), []row{{a, second}, {b, first}}, true},
		"not sorted":              {entries, honest([]row{{b, 0}, {b, 0}}), []row{{rawID{9, 2}, first}, {rawID{9, 1}, second}}, false},
		"the same ID twice":       {entries, honest([]row{{a, 0}, {a, 0}}), []row{{a, first}, {a, second}}, false},
		"two IDs, one entry":      {long, honest(rows), []row{{a, first}, {b, first}}, false},
		"last entry not listed":   {entries, honest(rows[:1]), rows[:1], false},
		"first entry not listed":  {entries, honest(rows[1:]), rows[1:], false},
		"entries overlap":         {inside, honest(rows), []row{{a, first}, {b, first + 3}}, false},
		"fan-out: last too small": {entries, change(255, 1), rows, false},
		"fan-out: last too large": {entries, change(255, 3), rows, false},
		"fan-out: going down":     {entries, change(5, 0), rows, false},
		"fan-out: one too early":  {entries, change(2, 1), rows, false},
	} {
		p, err := open(forgeIndex(tc.entries, tc.fanout, tc.rows, uint32(len(tc.rows))))
		if err != nil {
			t.Errorf("%s: Open: %v", name, err)
			continue
		}
		if _, err := p.Verify(); tc.ok != (err == nil) || err != nil && !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: Verify = %v", name, err)
		}
	}

	// A lookup checks only the two values it needs.
	down, high := honest(rows), honest(rows)
	down[8], down[9] = 2, 1
	high[9] = 3 // just one: then the search reads positions as if they were IDs
	for name, fanout := range map[string][256]uint32{"going down": down, "above the count": high} {
		p, err := open(forgeIndex(entries, fanout, rows, 2))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := p.Find(hex.EncodeToString(b[:])); !errors.Is(err, ErrCorrupt) {
			t.Errorf("fan-out %s: Find = %v", name, err)
		}
	}
}

func TestLimitOfObjects(t *testing.T) {
	old := MaxObjects
	defer func() { MaxObjects = old }()
	MaxObjects = 3
	three, _ := build(t, some(3))
	if _, err := open(three); err != nil {
		t.Errorf("as many as allowed: %v", err)
	}
	w, err := NewWriter(&bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range some(4) {
		if err := w.Add(o.id, o.kind, o.body); (err != nil) != (i == 3) {
			t.Errorf("object %d: Add = %v", i, err)
		}
	}
	MaxObjects = 2
	if _, err := open(three); !errors.Is(err, ErrCorrupt) {
		t.Errorf("one more than allowed: Open = %v", err)
	}
}

// A small file that unpacks to much more than it declares, or that declares much more than
// it has, must not cost the memory.
func TestReadDoesNotTrustSizes(t *testing.T) {
	id := rawID{7}
	bomb := deflate(t, make([]byte, 64<<20))
	z := deflate(t, []byte("hello"))
	for name, b := range map[string][]byte{
		"unpacks to 64 MiB": forge(id, entryBytes(1, 100, uint64(len(bomb)), bomb), uint64(headerSize), 1),
		"claims 1 TiB":      forge(id, entryBytes(1, 1<<40, uint64(len(z)), z), uint64(headerSize), 1),
	} {
		p, err := open(b)
		if err != nil {
			t.Fatal(err)
		}
		e, _, err := p.Find(hex.EncodeToString(id[:]))
		if err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err = p.Read(e)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v", name, err)
		}
		if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
			t.Errorf("%s: %d bytes allocated", name, used)
		}
	}
}

// brokenDisk fails every read from a position on.
type brokenDisk struct {
	b    []byte
	from int64
}

var errDisk = errors.New("input/output error")

func (d brokenDisk) ReadAt(p []byte, off int64) (int, error) {
	if off+int64(len(p)) > d.from {
		return 0, errDisk
	}
	return bytes.NewReader(d.b).ReadAt(p, off)
}

// A disk that cannot be read is not a damaged pack: the advice to the person differs.
func TestAReadErrorIsNotDamage(t *testing.T) {
	o := obj("blob", bytes.Repeat([]byte("some text "), 10))
	b, _ := build(t, []object{o})
	p, err := open(b)
	if err != nil {
		t.Fatal(err)
	}
	e, _, err := p.Find(o.id)
	if err != nil {
		t.Fatal(err)
	}
	for name, from := range map[string]int64{"at the start": e.data, "in the middle": e.data + e.packed/2} {
		p.r = brokenDisk{b, from}
		if _, err := p.Read(e); !errors.Is(err, errDisk) || errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: Read = %v", name, err)
		}
	}
	p.r = brokenDisk{b, 0}
	_, _, ferr := p.Find(o.id)
	_, verr := p.Verify()
	_, ierr := p.IDs()
	_, oerr := Open(p.r, int64(len(b)))
	for _, err := range []error{ferr, verr, ierr, oerr} {
		if !errors.Is(err, errDisk) || errors.Is(err, ErrCorrupt) {
			t.Errorf("err = %v", err)
		}
	}
}

// check uses a pack in every way. Whatever Verify accepts must be usable without an error.
func check(t *testing.T, b []byte) {
	p, err := open(b)
	if err != nil {
		return
	}
	_, verr := p.Verify()
	ids, err := p.IDs()
	if err != nil {
		t.Fatalf("IDs of an open pack in memory: %v", err)
	}
	for _, id := range ids {
		e, found, err := p.Find(id)
		if verr == nil && (!found || err != nil) {
			t.Fatalf("Verify passed, but Find(%s) = %v, %v", id, found, err)
		}
		if err != nil || !found || e.Size > 1<<20 {
			continue
		}
		if body, err := p.Read(e); err == nil && int64(len(body)) != e.Size {
			t.Fatalf("Read returned %d bytes, declared %d", len(body), e.Size)
		}
	}
}

func FuzzPack(f *testing.F) {
	good, _ := build(f, some(4))
	f.Add(good)
	deltas, _ := build(f, versions(4))
	f.Add(deltas)
	f.Fuzz(func(t *testing.T, b []byte) { check(t, b) })
}

// Random changes to a whole file rarely get past its frame. Here the frame is always right,
// and only what a lookup reads is random.
func FuzzEntry(f *testing.F) {
	z := deflate(f, []byte("hello"))
	f.Add(entryBytes(1, 5, uint64(len(z)), z), uint64(headerSize), byte(7))
	f.Add(entryBytes(1, 1<<40, uint64(len(z)), z), uint64(headerSize), byte(0))
	f.Add(entryBytes(3, 5, 1<<62, z), uint64(headerSize)+1, byte(255))
	f.Fuzz(func(t *testing.T, entry []byte, pos uint64, first byte) {
		check(t, forge(rawID{first}, entry, pos, 1))
	})
}
