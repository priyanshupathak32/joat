package pack

import (
	"bytes"
	"errors"
	"runtime"
	"slices"
	"testing"
)

func allowAll(string, Entry) error { return nil }

func TestWalkReadsEverythingOnce(t *testing.T) {
	objects := append(versions(100), some(200)...)
	b, _ := build(t, objects)
	p, err := open(b)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]byte{}
	last := int64(0)
	err = p.Walk(allowAll, func(id string, e Entry, body []byte, err error) error {
		if err != nil || got[id] != nil || e.data <= last {
			t.Errorf("%s at %d after %d: %v", id, e.data, last, err)
		}
		got[id], last = append([]byte{}, body...), e.data
		return nil
	})
	if err != nil || len(got) != len(objects) {
		t.Fatalf("%d of %d objects, %v", len(got), len(objects), err)
	}
	for _, o := range objects {
		if !bytes.Equal(got[o.id], o.body) {
			t.Errorf("%s: %d bytes, want %d", o.id, len(got[o.id]), len(o.body))
		}
	}
	// f and allow can end it or refuse an object.
	stop, calls := errors.New("stop"), 0
	err = p.Walk(func(id string, _ Entry) error {
		if id == objects[0].id {
			return stop
		}
		return nil
	}, func(id string, _ Entry, body []byte, err error) error {
		if calls++; (id == objects[0].id) != errors.Is(err, stop) {
			t.Errorf("%s: %v", id, err)
		}
		if calls == 5 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || calls != 5 {
		t.Errorf("%d calls, %v", calls, err)
	}
}

// What is wrong with one object is told, and the others are still read.
func TestWalkGoesOnAfterDamage(t *testing.T) {
	objects := versions(3)
	b, _ := build(t, objects)
	p, err := open(b)
	if err != nil {
		t.Fatal(err)
	}
	e := entryOf(t, p, objects[2].id)
	b[e.data+3] ^= 0xff
	rows := p.index + fanoutSize + p.count*idSize
	ids, _ := p.IDs()
	i := int64(slices.Index(ids, objects[1].id))
	copy(b[rows+i*8:], bytes.Repeat([]byte{0xff}, 8)) // a position outside the file
	good := 0
	err = p.Walk(allowAll, func(id string, _ Entry, body []byte, err error) error {
		if err == nil && id == objects[0].id && bytes.Equal(body, objects[0].body) {
			good++
		} else if !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v", id, err)
		}
		return nil
	})
	if err != nil || good != 1 {
		t.Errorf("%d good, %v", good, err)
	}
}

func lowerWork(t *testing.T, to int64) {
	was := maxWork
	maxWork = to
	t.Cleanup(func() { maxWork = was })
}

// Many small entries that each unfold a lot are refused, and the writer never makes them.
func TestTooMuchWork(t *testing.T) {
	const size = 1 << 20
	b := chainOf(t, 20, size) // some 200 MiB of work in a few KB
	p, err := open(b)
	if err != nil {
		t.Fatal(err)
	}
	walk := func(p *Pack) (n int, err error) {
		err = p.Walk(allowAll, func(string, Entry, []byte, error) error { n++; return nil })
		return n, err
	}
	if n, err := walk(p); err != nil || n != 21 {
		t.Errorf("below the limit: %d objects, %v", n, err)
	}
	if _, err := p.Verify(); err != nil {
		t.Error(err)
	}
	lowerWork(t, 50*size)
	if n, err := walk(p); !errors.Is(err, ErrCorrupt) || n > 12 {
		t.Errorf("above the limit: %d objects, %v", n, err)
	}
	if _, err := p.Verify(); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Verify = %v", err)
	}

	objects := versions(50)
	lowerWork(t, 3_000_000)
	b, _ = build(t, objects)
	if p, err = open(b); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Verify(); err != nil {
		t.Errorf("a pack from the writer: %v", err)
	}
	if n, err := walk(p); err != nil || n != 50 {
		t.Errorf("a pack from the writer: %d objects, %v", n, err)
	}
	if entryOf(t, p, objects[1].id).base == 0 || entryOf(t, p, objects[49].id).base != 0 {
		t.Error("want deltas first, and whole objects when the work is used up")
	}
}

// Compressed data can be long and unfold to nothing: a stored block without bytes takes five.
func TestWorkCountsCompressedBytes(t *testing.T) {
	const blocks = 20_000
	long := append([]byte{0x78, 0x9c}, bytes.Repeat([]byte{0, 0, 0, 0xff, 0xff}, blocks)...)
	z := append(long, deflate(t, []byte("tiny"))[2:]...) // its end has "tiny" and the checksum
	lowerWork(t, 20*packedWeight*int64(len(z)))

	// It is the base of many deltas, each valid.
	d := cp(0, 4)
	d = append(d, cp(0, 4)...)
	entries := [][]byte{entryBytes(1, 4, uint64(len(z)), z)}
	pos := len(entries[0])
	for range 200 {
		e := deltaEntry(1, 8, uint64(pos), uint64(len(d)), deflate(t, d))
		pos += len(e)
		entries = append(entries, e)
	}
	if body, err, _ := readLast(t, packOf(entries[:2]...), 2); err != nil || string(body) != "tinytiny" {
		t.Fatalf("honest: %q, %v", body, err)
	}
	p, err := open(packOf(entries...))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	err = p.Walk(allowAll, func(string, Entry, []byte, error) error { n++; return nil })
	if !errors.Is(err, ErrCorrupt) || n < 10 || n > 25 {
		t.Errorf("Walk: %d objects, %v", n, err)
	}
	if _, err := p.Verify(); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Verify = %v", err)
	}

	// Many IDs name it, which only a broken index does.
	var rows []row
	for i := range 2000 {
		rows = append(rows, row{rawID{byte(i >> 8), byte(i)}, uint64(headerSize)})
	}
	pad := slices.Concat(entries[0], make([]byte, 2000*int(minEntry)))
	if p, err = open(forgeIndex(pad, honest(rows), rows, 2000)); err != nil {
		t.Fatal(err)
	}
	n = 0
	if err := p.Walk(allowAll, func(string, Entry, []byte, error) error { n++; return nil }); !errors.Is(err, ErrCorrupt) || n < 5 || n > 50 { // of 2000
		t.Errorf("one entry, many IDs: %d objects, %v", n, err)
	}
}

// The size of a whole object is only declared. If it is damaged, the other objects must not
// suffer: they are still read.
func TestAFalseSizeCostsOnlyItsObject(t *testing.T) {
	z := deflate(t, []byte("tiny"))
	entries := [][]byte{entryBytes(1, 500<<20, uint64(len(z)), z)}
	for i := range 5 {
		z := deflate(t, []byte{byte(i)})
		entries = append(entries, entryBytes(1, 1, uint64(len(z)), z))
	}
	p, err := open(packOf(entries...))
	if err != nil {
		t.Fatal(err)
	}
	good, bad := 0, 0
	err = p.Walk(allowAll, func(_ string, _ Entry, _ []byte, err error) error {
		if err != nil {
			bad++
		} else {
			good++
		}
		return nil
	})
	if err != nil || good != 5 || bad != 1 {
		t.Errorf("%d good, %d bad, %v", good, bad, err)
	}
}

// Walk names the place of each object, and At finds it again, also if a broken index has the
// same ID twice.
func TestAt(t *testing.T) {
	objects := versions(20)
	b, _ := build(t, objects)
	p, err := open(b)
	if err != nil {
		t.Fatal(err)
	}
	err = p.Walk(allowAll, func(id string, e Entry, body []byte, err error) error {
		again, aerr := p.At(e.Pos)
		got, rerr := p.Read(again)
		if err != nil || aerr != nil || rerr != nil || !bytes.Equal(got, body) {
			t.Errorf("%s: %v, %v, %v", id, err, aerr, rerr)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	for _, pos := range []int64{-1, 0, headerSize - 1, p.index, 1 << 62} {
		if _, err := p.At(pos); !errors.Is(err, ErrCorrupt) {
			t.Errorf("At(%d) = %v", pos, err)
		}
	}
}

// A walk keeps some objects, not all.
func TestWalkMemory(t *testing.T) {
	var buf bytes.Buffer
	w, err := NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	w.Whole = true
	const n, size = 40, 6 << 20 // 240 MiB
	for i := range n {
		o := obj("blob", append(make([]byte, size), byte(i)))
		if err := w.Add(o.id, o.kind, o.body); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p, err := open(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	most := uint64(0)
	err = p.Walk(allowAll, func(string, Entry, []byte, error) error {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		most = max(most, m.HeapAlloc)
		return nil
	})
	if err != nil || most > 2*windowBytes {
		t.Errorf("%d MiB in use, %v", most>>20, err)
	}
}

func FuzzWalk(f *testing.F) {
	good, _ := build(f, versions(4))
	f.Add(good)
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := open(b)
		if err != nil {
			return
		}
		small := func(_ string, e Entry) error {
			if e.Size > 1<<20 {
				return errors.New("too large")
			}
			return nil
		}
		p.Walk(small, func(id string, _ Entry, body []byte, err error) error {
			// The same answer as a lookup, if the index is in order.
			if _, verr := p.Verify(); verr != nil || err != nil {
				return nil
			}
			e, _, ferr := p.Find(id)
			if got, rerr := p.Read(e); ferr != nil || rerr != nil || !bytes.Equal(got, body) {
				t.Fatalf("%s: %v, %v", id, ferr, rerr)
			}
			return nil
		})
	})
}
