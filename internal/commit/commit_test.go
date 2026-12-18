package commit

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// Vectors computed independently of this code, with printf and sha256sum (use \x00, not
// \0: printf reads "\0100644" style sequences as octal escapes):
//
//	printf 'commit 130\x00tree <emptyTree>\nauthor Test User <test@example.com> 1700000000 +0530\n\nfirst\n' | sha256sum
//	printf 'commit 216\x00tree <emptyTree>\nparent <first>\nauthor Test User <test@example.com> 1700000060 -0700\n\nsecond\n\nmore detail\n' | sha256sum
const (
	emptyTreeID = "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
	firstID     = "7ab9ecb75d1019b3cdabbfb47e64803b46add11b643475f3850b607b2d532219"
	secondID    = "9301481bb07a81e30a0c68d7d80a2f372c5342ce84680304286d8b47e3f14f24"
)

var tester = Identity{Name: "Test User", Email: "test@example.com"}

func newRepo(t *testing.T) string {
	t.Helper()
	root, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func emptyTree(t *testing.T, r string) string {
	t.Helper()
	id, err := tree.Write(r, nil)
	if err != nil || id != emptyTreeID {
		t.Fatalf("empty tree = %s, %v", id, err)
	}
	return id
}

func countObjects(t *testing.T, r string) int {
	t.Helper()
	n := 0
	filepath.WalkDir(filepath.Join(r, "objects"), func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestKnownVectors(t *testing.T) {
	r := newRepo(t)
	emptyTree(t, r)
	first := Commit{Tree: emptyTreeID, Author: tester, Time: 1700000000, Zone: "+0530", Message: "first\n"}
	got, err := Write(r, first)
	if err != nil || got != firstID {
		t.Fatalf("first commit = %s, %v; want %s", got, err, firstID)
	}
	second := Commit{Tree: emptyTreeID, Parents: []string{firstID}, Author: tester, Time: 1700000060, Zone: "-0700", Message: "second\n\nmore detail\n"}
	got, err = Write(r, second)
	if err != nil || got != secondID {
		t.Fatalf("second commit = %s, %v; want %s", got, err, secondID)
	}
	for id, want := range map[string]Commit{firstID: first, secondID: second} {
		back, err := Read(r, id)
		if err != nil {
			t.Fatal(err)
		}
		if back.Tree != want.Tree || back.Author != want.Author || back.Time != want.Time ||
			back.Zone != want.Zone || back.Message != want.Message || strings.Join(back.Parents, ",") != strings.Join(want.Parents, ",") {
			t.Errorf("round trip of %s changed it: %+v", id, back)
		}
	}
}

func TestWritingTheSameCommitTwiceStoresOneObject(t *testing.T) {
	r := newRepo(t)
	emptyTree(t, r)
	c := Commit{Tree: emptyTreeID, Author: tester, Time: 1, Zone: "+0000", Message: "m\n"}
	a, err := Write(r, c)
	if err != nil {
		t.Fatal(err)
	}
	n := countObjects(t, r)
	b, err := Write(r, c)
	if err != nil || a != b || countObjects(t, r) != n {
		t.Errorf("second Write = %s, %v (objects %d -> %d)", b, err, n, countObjects(t, r))
	}
}

func TestRoundTripWithAwkwardIdentity(t *testing.T) {
	r := newRepo(t)
	emptyTree(t, r)
	for _, who := range []Identity{
		{"Ada Lovelace", "ada+joat@example.org"},
		{"Zoë Ünïcode 山田", "zoe@例え.jp"},
		{"Name With  Two  Spaces", "a@b"},
		{`Quote"Name`, "q@x"},
	} {
		c := Commit{Tree: emptyTreeID, Author: who, Time: 5, Zone: "+0100", Message: "x\n"}
		id, err := Write(r, c)
		if err != nil {
			t.Errorf("%+v: %v", who, err)
			continue
		}
		back, err := Read(r, id)
		if err != nil || back.Author != who {
			t.Errorf("%+v read back as %+v, %v", who, back.Author, err)
		}
	}
}

func TestDecodeRejectsCorruptBodies(t *testing.T) {
	const tr = "tree " + emptyTreeID + "\n"
	const au = "author A <a@b> 1 +0000\n"
	parent := "parent " + firstID + "\n"
	manyParents := ""
	for i := 0; i < 17; i++ {
		manyParents += "parent " + strings.Repeat(string(rune('a'+i%6)), 62) + string(rune('0'+i/10)) + string(rune('0'+i%10)) + "\n"
	}
	tests := map[string]string{
		"no blank line":          tr + au + "msg\n",
		"first line not tree":    au + tr + "\nmsg\n",
		"short tree id":          "tree abc\n" + au + "\nmsg\n",
		"uppercase tree id":      "tree " + strings.ToUpper(emptyTreeID) + "\n" + au + "\nmsg\n",
		"parent after author":    tr + au + parent + "\nmsg\n",
		"no author":              tr + "\nmsg\n",
		"two authors":            tr + au + au + "\nmsg\n",
		"duplicate parent":       tr + parent + parent + au + "\nmsg\n",
		"bad parent id":          tr + "parent xyz\n" + au + "\nmsg\n",
		"17 parents":             tr + manyParents + au + "\nmsg\n",
		"empty message":          tr + au + "\n",
		"message only newline":   tr + au + "\n\n",
		"no final newline":       tr + au + "\nmsg",
		"two final newlines":     tr + au + "\nmsg\n\n",
		"trailing space":         tr + au + "\nmsg \n",
		"NUL in message":         tr + au + "\nm\x00sg\n",
		"invalid UTF-8 message":  tr + au + "\nm\xffsg\n",
		"CR LF in message":       tr + au + "\nmsg\r\nmore\n",
		"CR CR LF in message":    tr + au + "\nmsg\r\r\nmore\n",
		"zone minutes 60":        tr + "author A <a@b> 1 +0560\n\nmsg\n",
		"zone hours 24":          tr + "author A <a@b> 1 +2400\n\nmsg\n",
		"zone without sign":      tr + "author A <a@b> 1 0530\n\nmsg\n",
		"zone too short":         tr + "author A <a@b> 1 +530\n\nmsg\n",
		"leading zero timestamp": tr + "author A <a@b> 01 +0000\n\nmsg\n",
		"negative timestamp":     tr + "author A <a@b> -1 +0000\n\nmsg\n",
		"timestamp overflow":     tr + "author A <a@b> 99999999999999999999 +0000\n\nmsg\n",
		"plus in timestamp":      tr + "author A <a@b> +1 +0000\n\nmsg\n",
		"no timestamp":           tr + "author A <a@b> +0000\n\nmsg\n",
		"no brackets":            tr + "author A a@b 1 +0000\n\nmsg\n",
		"empty name":             tr + "author  <a@b> 1 +0000\n\nmsg\n",
		"empty email":            tr + "author A <> 1 +0000\n\nmsg\n",
		"space in email":         tr + "author A <a @b> 1 +0000\n\nmsg\n",
		"leading space in name":  tr + "author  A <a@b> 1 +0000\n\nmsg\n",
		"angle in name":          tr + "author A<B <a@b> 1 +0000\n\nmsg\n",
		"empty body":             "",
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode([]byte(body)); !errors.Is(err, ErrCorrupt) {
				t.Errorf("Decode accepted it, or wrong error: %v", err)
			}
		})
	}
	if _, err := Decode([]byte(tr + parent + au + "\nmsg\n")); err != nil {
		t.Errorf("a well-formed commit with a parent was rejected: %v", err)
	}
}

func TestEncodeRejectsInvalidCommits(t *testing.T) {
	good := Commit{Tree: emptyTreeID, Author: tester, Time: 1, Zone: "+0000", Message: "m\n"}
	mutate := map[string]func(*Commit){
		"bad tree":            func(c *Commit) { c.Tree = "x" },
		"bad parent":          func(c *Commit) { c.Parents = []string{"x"} },
		"duplicate parent":    func(c *Commit) { c.Parents = []string{firstID, firstID} },
		"negative time":       func(c *Commit) { c.Time = -1 },
		"bad zone":            func(c *Commit) { c.Zone = "+2460" },
		"message not trimmed": func(c *Commit) { c.Message = "m \n" },
		"message no newline":  func(c *Commit) { c.Message = "m" },
		"CR LF in message":    func(c *Commit) { c.Message = "a\r\nb\n" },
		"empty message":       func(c *Commit) { c.Message = "" },
		"newline in name":     func(c *Commit) { c.Author.Name = "A\nB" },
		"angle in email":      func(c *Commit) { c.Author.Email = "a>b" },
		"empty name":          func(c *Commit) { c.Author.Name = "" },
		"padded name":         func(c *Commit) { c.Author.Name = " A" },
		"email with space":    func(c *Commit) { c.Author.Email = "a b" },
		"email with tab":      func(c *Commit) { c.Author.Email = "a\tb" },
		"long name":           func(c *Commit) { c.Author.Name = strings.Repeat("n", 257) },
	}
	if _, err := Encode(good); err != nil {
		t.Fatal(err)
	}
	for name, f := range mutate {
		c := good
		f(&c)
		if _, err := Encode(c); err == nil {
			t.Errorf("%s: Encode accepted %+v", name, c)
		}
	}
}

func TestWriteChecksTheKindOfTreeAndParents(t *testing.T) {
	r := newRepo(t)
	emptyTree(t, r)
	blob, _ := store.WriteBlob(r, []byte("a file"))
	good := Commit{Tree: emptyTreeID, Author: tester, Time: 1, Zone: "+0000", Message: "m\n"}
	parentID, err := Write(r, good)
	if err != nil {
		t.Fatal(err)
	}
	before := countObjects(t, r)
	absent := strings.Repeat("9", 64)
	for name, c := range map[string]Commit{
		"a blob as the tree":    {Tree: blob, Author: tester, Time: 2, Zone: "+0000", Message: "m\n"},
		"a commit as the tree":  {Tree: parentID, Author: tester, Time: 2, Zone: "+0000", Message: "m\n"},
		"a missing tree":        {Tree: absent, Author: tester, Time: 2, Zone: "+0000", Message: "m\n"},
		"a tree as the parent":  {Tree: emptyTreeID, Parents: []string{emptyTreeID}, Author: tester, Time: 2, Zone: "+0000", Message: "m\n"},
		"a blob as the parent":  {Tree: emptyTreeID, Parents: []string{blob}, Author: tester, Time: 2, Zone: "+0000", Message: "m\n"},
		"a missing parent":      {Tree: emptyTreeID, Parents: []string{absent}, Author: tester, Time: 2, Zone: "+0000", Message: "m\n"},
		"good parent, bad tree": {Tree: blob, Parents: []string{parentID}, Author: tester, Time: 2, Zone: "+0000", Message: "m\n"},
	} {
		if _, err := Write(r, c); err == nil {
			t.Errorf("%s: Write succeeded", name)
		}
	}
	if got := countObjects(t, r); got != before {
		t.Errorf("objects %d -> %d: a refused Write stored something", before, got)
	}
	// The error says which kind was wrong.
	if _, err := Write(r, Commit{Tree: blob, Author: tester, Time: 2, Zone: "+0000", Message: "m\n"}); !errors.Is(err, store.ErrWrongType) {
		t.Errorf("blob as tree: err = %v, want ErrWrongType", err)
	}
}

func TestReadChecksKindAndFormat(t *testing.T) {
	r := newRepo(t)
	if _, err := Read(r, emptyTree(t, r)); !errors.Is(err, store.ErrWrongType) {
		t.Errorf("Read of a tree: err = %v, want ErrWrongType", err)
	}
	// An intact commit object whose body breaks the format.
	id, err := store.WriteObject(r, store.KindCommit, []byte("not a commit body"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Read(r, id); !errors.Is(err, ErrCorrupt) {
		t.Errorf("err = %v, want ErrCorrupt", err)
	}
}

func TestStamp(t *testing.T) {
	at := time.Date(2023, 11, 14, 22, 13, 20, 0, time.UTC) // 1700000000
	tests := []struct {
		name string
		loc  *time.Location
		zone string
	}{
		{"utc", time.UTC, "+0000"},
		{"india", time.FixedZone("IST", 5*3600+30*60), "+0530"},
		{"minus seven", time.FixedZone("MST", -7*3600), "-0700"},
		{"newfoundland", time.FixedZone("NST", -(3*3600 + 30*60)), "-0330"},
		{"kiribati", time.FixedZone("LINT", 14*3600), "+1400"},
	}
	for _, tt := range tests {
		sec, zone, err := Stamp(at.In(tt.loc))
		if err != nil || sec != 1700000000 || zone != tt.zone {
			t.Errorf("%s: Stamp = %d, %q, %v; want 1700000000, %q", tt.name, sec, zone, err, tt.zone)
		}
	}
	if _, _, err := Stamp(time.Date(1969, 12, 31, 0, 0, 0, 0, time.UTC)); err == nil {
		t.Error("a time before 1970 was accepted")
	}
}

func TestNormalizeMessage(t *testing.T) {
	good := map[string]string{
		"hello":                "hello\n",
		"hello\n":              "hello\n",
		"hello\n\n\n":          "hello\n",
		"  keep leading  \n":   "  keep leading\n",
		"line1\n\nline3":       "line1\n\nline3\n",
		"tabs\t\r\n":           "tabs\n",
		"windows\r\nlines\r\n": "windows\nlines\n",
		"a\r\r\nb":             "a\nb\n",
		"a\r\r\r\nb\r\r\n":     "a\nb\n",
		"lone\rcarriage":       "lone\rcarriage\n",
		"nbsp end\u00a0":       "nbsp end\n",
		"esc \x1b[2J ok":       "esc \x1b[2J ok\n", // data, not printed raw by any command
	}
	for in, want := range good {
		if got, err := NormalizeMessage(in); err != nil || got != want {
			t.Errorf("NormalizeMessage(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "   ", "\n\n", "\f", "\v\n", "\u00a0", "\u3000", "a\x00b", "a\xffb", strings.Repeat("x", 64*1024)} {
		if _, err := NormalizeMessage(bad); err == nil {
			t.Errorf("NormalizeMessage accepted %.20q", bad)
		}
	}
	// The limit is on the stored form: text plus one newline is at most 64 KiB.
	for _, n := range []int{64*1024 - 1} {
		got, err := NormalizeMessage(strings.Repeat("x", n))
		if err != nil || len(got) != 64*1024 {
			t.Errorf("a message of %d bytes: %d stored, %v", n, len(got), err)
		}
	}
}

// plant stores raw (header and body) as an object file by hand, bypassing store's own
// header writing, so a damaged header can be tested.
func plant(t *testing.T, r, raw string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(raw))
	id := hex.EncodeToString(sum[:])
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write([]byte(raw))
	zw.Close()
	path := filepath.Join(r, "objects", id[:2], id[2:])
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestReadRejectsAWrongOrNonCanonicalSize(t *testing.T) {
	r := newRepo(t)
	body := "tree " + emptyTreeID + "\nauthor A <a@b> 1 +0000\n\nmsg\n"
	n := len(body)
	for name, header := range map[string]string{
		"size too small":      fmt.Sprintf("commit %d", n-1),
		"size too big":        fmt.Sprintf("commit %d", n+1),
		"leading zero":        fmt.Sprintf("commit 0%d", n),
		"plus sign":           fmt.Sprintf("commit +%d", n),
		"no size":             "commit ",
		"kind word is a tree": fmt.Sprintf("tree %d", n),
		"unknown kind word":   fmt.Sprintf("widget %d", n),
	} {
		id := plant(t, r, header+"\x00"+body)
		_, err := Read(r, id)
		switch name {
		case "kind word is a tree":
			if !errors.Is(err, store.ErrWrongType) {
				t.Errorf("%s: err = %v, want ErrWrongType", name, err)
			}
		default:
			if !errors.Is(err, store.ErrCorrupt) {
				t.Errorf("%s: err = %v, want store.ErrCorrupt", name, err)
			}
		}
	}
	// The same body with the right header is fine.
	if _, err := Read(r, plant(t, r, fmt.Sprintf("commit %d\x00", n)+body)); err != nil {
		t.Errorf("a correct header was refused: %v", err)
	}
}

// Property: for every short string over an alphabet of the awkward characters, normalising
// twice gives the same text as once, and whatever NormalizeMessage accepts, Encode and
// Decode accept and give back unchanged. (This is what "refuse half-way, after trees were
// written" bugs look like: an input accepted early and refused late.)
func TestNormalizeMessageIsIdempotentAndEncodable(t *testing.T) {
	alphabet := []string{"a", " ", "\t", "\r", "\n", "\u00a0"}
	var gen func(prefix string, left int)
	checked := 0
	gen = func(prefix string, left int) {
		once, err := NormalizeMessage(prefix)
		if err == nil {
			checked++
			twice, err2 := NormalizeMessage(once)
			if err2 != nil || twice != once {
				t.Fatalf("NormalizeMessage(%q) = %q, but again gives %q, %v", prefix, once, twice, err2)
			}
			c := Commit{Tree: emptyTreeID, Author: tester, Time: 1, Zone: "+0000", Message: once}
			body, err := Encode(c)
			if err != nil {
				t.Fatalf("message %q was accepted by NormalizeMessage but Encode refused it: %v", prefix, err)
			}
			back, err := Decode(body)
			if err != nil || back.Message != once {
				t.Fatalf("message %q did not survive Encode and Decode: %q, %v", prefix, back.Message, err)
			}
		}
		if left == 0 {
			return
		}
		for _, a := range alphabet {
			gen(prefix+a, left-1)
		}
	}
	gen("", 7)
	if checked < 1000 {
		t.Fatalf("only %d messages were accepted; the generator is broken", checked)
	}
}

// Hostile input must not be slow: a million CRs before a newline is refused as corrupt
// at once, both as a message to normalise and as the body of a stored object.
func TestHostileMessagesAreCheap(t *testing.T) {
	start := time.Now()
	huge := strings.Repeat("\r", 2_000_000) + "\nx\n"
	if got, err := NormalizeMessage(strings.Repeat("\r", 60_000) + "\nx"); err != nil || got != "\nx\n" {
		t.Errorf("NormalizeMessage(60000 CRs, LF, x) = %q, %v", got, err)
	}
	body := "tree " + emptyTreeID + "\nauthor A <a@b> 1 +0000\n\n" + huge
	if _, err := Decode([]byte(body)); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Decode of a 2 MB message: err = %v, want ErrCorrupt", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("hostile messages took %v; normalisation is not linear", d)
	}
}

// A quadratic dropCRBeforeLF would need minutes for 8 MB of CRs; a linear one needs milliseconds.
func TestDropCRBeforeLFIsLinear(t *testing.T) {
	in := strings.Repeat("\r", 8_000_000) + "\nx"
	start := time.Now()
	if got := dropCRBeforeLF(in); got != "\nx" {
		t.Fatalf("dropCRBeforeLF dropped the wrong bytes (len %d)", len(got))
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("dropCRBeforeLF took %v on 8 MB; it is not linear", d)
	}
}

// validate must refuse an oversized message with its own early size error, before any
// normalisation work runs (NormalizeMessage would also refuse it, but with a different text).
func TestValidateRefusesOversizeBeforeNormalising(t *testing.T) {
	c := Commit{Tree: emptyTreeID, Author: Identity{Name: "A", Email: "a@b"}, Zone: "+0000", Message: strings.Repeat("a", maxMessageLen) + "\n"}
	err := c.validate()
	if err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("validate(oversize) = %v, want the early size error", err)
	}
}
