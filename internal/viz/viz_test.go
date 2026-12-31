package viz

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/tree"
)

type fixture struct {
	dir, rd       string
	first, second string
}

// twoCommits makes a repository with two commits (a file and a subfolder), and a second
// branch "dev" at the newest commit.
func twoCommits(t *testing.T, secondMsg string) fixture {
	t.Helper()
	dir := t.TempDir()
	rd, err := repo.Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{dir: dir, rd: rd}
	clock := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	put := func(rel, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	save := func(msg string) string {
		t.Helper()
		if _, err := stage.Add(dir, []string{"a.txt", "sub"}); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(time.Minute)
		res, err := commit.Do(rd, commit.Input{Author: commit.Identity{Name: "T", Email: "t@example.com"}, Message: msg, Now: clock})
		if err != nil {
			t.Fatal(err)
		}
		id, _, err := refs.Branch(rd, "main")
		if err != nil {
			t.Fatal(err)
		}
		_ = res
		return id
	}
	put("a.txt", "one")
	put("sub/b.txt", "bee")
	f.first = save("first")
	put("a.txt", "two")
	f.second = save(secondMsg)
	if _, err := refs.Create(rd, "dev"); err != nil {
		t.Fatal(err)
	}
	return f
}

func graph(t *testing.T, rd string, o Options) string {
	t.Helper()
	var b bytes.Buffer
	if err := Graph(rd, o, &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// alias finds the node name drawn for the object whose ID starts with id8.
func alias(t *testing.T, out, kind, id8 string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^    (` + kind + `\d+)(?:\[|\{\{|\[/)"[a-z ]*` + id8).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no %s node for %s in:\n%s", kind, id8, out)
	}
	return m[1]
}

func TestEmptyRepository(t *testing.T) {
	rd, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out := graph(t, rd, Options{})
	if !strings.HasPrefix(out, "flowchart TB\n") || !strings.Contains(out, "no commits yet") || strings.Contains(out, "-->") {
		t.Errorf("empty repository drew:\n%s", out)
	}
}

func TestCommitsBranchesAndHead(t *testing.T) {
	f := twoCommits(t, "second")
	out := graph(t, f.rd, Options{})
	c1, c2 := alias(t, out, "c", f.first[:8]), alias(t, out, "c", f.second[:8])
	for _, want := range []string{
		"flowchart TB\n",
		"    " + c1 + "[\"" + f.first[:8] + "<br/>first\"]\n",
		"    " + c2 + "[\"" + f.second[:8] + "<br/>second\"]\n",
		"    " + c2 + " --> " + c1 + "\n",
		"    br0([\"dev\"])\n    br0 --> " + c2 + "\n",
		"    br1([\"main\"])\n    br1 --> " + c2 + "\n",
		"    HEAD{{\"HEAD\"}}\n    HEAD --> br1\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "blob") || strings.Contains(out, "tree") || strings.Contains(out, "MORE") {
		t.Errorf("unexpected content without --objects or a limit:\n%s", out)
	}
	if again := graph(t, f.rd, Options{}); again != out {
		t.Error("two runs on the same repository differ")
	}
}

func TestLimitShowsAVisibleMarkerAndKeepsBranches(t *testing.T) {
	f := twoCommits(t, "second")
	out := graph(t, f.rd, Options{Commits: 1})
	if strings.Contains(out, f.first[:8]) {
		t.Errorf("the older commit was drawn with a limit of 1:\n%s", out)
	}
	c2 := alias(t, out, "c", f.second[:8])
	for _, want := range []string{c2 + " --> MORE\n", "MORE([\"more commits not shown\"])\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	var b bytes.Buffer
	if err := Graph(f.rd, Options{Commits: MaxCommits + 1}, &b); err == nil {
		t.Error("a limit above the maximum was accepted")
	}
}

func TestBranchBeyondTheLimitStillDrawnPointingAtMore(t *testing.T) {
	f := twoCommits(t, "second")
	// zzz sorts last and points at the older commit; dev and main point at the newest.
	if err := os.WriteFile(filepath.Join(f.rd, "refs", "heads", "zzz"), []byte(f.first+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := graph(t, f.rd, Options{Commits: 1})
	// dev is first in order, so its commit takes the only slot; zzz's tip is not drawn.
	if !strings.Contains(out, "([\"zzz\"])\n    br2 --> MORE\n") {
		t.Errorf("a branch whose commit is beyond the limit is not shown pointing at MORE:\n%s", out)
	}
	if !strings.Contains(out, "HEAD --> br1\n") { // main still draws HEAD
		t.Errorf("HEAD lost:\n%s", out)
	}
}

func TestHeadOnABranchCutByTheLimit(t *testing.T) {
	f := twoCommits(t, "second")
	if err := os.WriteFile(filepath.Join(f.rd, "refs", "heads", "zzz"), []byte(f.first+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.rd, "HEAD"), []byte("ref: refs/heads/zzz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := graph(t, f.rd, Options{Commits: 1})
	if !strings.Contains(out, "HEAD --> br2\n") || !strings.Contains(out, "br2 --> MORE\n") {
		t.Errorf("HEAD on a cut branch:\n%s", out)
	}
}

func TestHeadOnABranchWithoutCommits(t *testing.T) {
	f := twoCommits(t, "second")
	if err := os.WriteFile(filepath.Join(f.rd, "HEAD"), []byte("ref: refs/heads/unborn\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := graph(t, f.rd, Options{})
	if !strings.Contains(out, "HEAD{{\"HEAD<br/>unborn, no commits yet\"}}") || strings.Contains(out, "HEAD -->") {
		t.Errorf("unborn HEAD not shown:\n%s", out)
	}
}

func TestObjectsDrawsTreesBlobsAndIndex(t *testing.T) {
	f := twoCommits(t, "second")
	out := graph(t, f.rd, Options{Objects: true})
	for _, want := range []string{"{{\"tree ", "[/\"blob ", "-->|\"a.txt\"|", "-->|\"sub\"|", "-->|\"b.txt\"|", "IDX[(\"index\")]", "IDX -->|\"sub/b.txt\"|"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// b.txt has the same content in both commits and in the index: one blob node.
	if n := strings.Count(out, "[/\"blob "); n != 3 { // a.txt one, a.txt two, b.txt
		t.Errorf("%d blob nodes, want 3 (shared content drawn once):\n%s", n, out)
	}
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if line != "flowchart TB" && !strings.HasPrefix(line, "    ") {
			t.Errorf("line is not indented: %q", line)
		}
	}
}

func TestMergeCommitDrawsEveryParent(t *testing.T) {
	f := twoCommits(t, "second")
	c, err := commit.Read(f.rd, f.second)
	if err != nil {
		t.Fatal(err)
	}
	other := c
	other.Parents = []string{f.first}
	other.Message = "side\n"
	otherID, err := commit.Write(f.rd, other)
	if err != nil {
		t.Fatal(err)
	}
	m := c
	m.Parents = []string{f.second, otherID}
	m.Message = "merge\n"
	mid, err := commit.Write(f.rd, m)
	if err != nil {
		t.Fatal(err)
	}
	if out := graph(t, f.rd, Options{}); strings.Contains(out, mid[:8]) {
		t.Error("a commit no branch reaches was drawn")
	}
	if err := os.WriteFile(filepath.Join(f.rd, "refs", "heads", "merged"), []byte(mid+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := graph(t, f.rd, Options{})
	cm, c2, co := alias(t, out, "c", mid[:8]), alias(t, out, "c", f.second[:8]), alias(t, out, "c", otherID[:8])
	for _, want := range []string{cm + " --> " + c2 + "\n", cm + " --> " + co + "\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing edge %q in:\n%s", want, out)
		}
	}
}

func TestLabelTurnsSyntaxIntoEntities(t *testing.T) {
	cases := map[string]string{
		"plain text (ok)":       "plain text (ok)",
		`a"]b`:                  "a#34;#93;b",
		"<script>":              "#60;script#62;",
		"x|y#z":                 "x#124;y#35;z",
		"esc\x1b[2J":            "esc?#91;2J",
		"tab\there":             "tab?here",
		"bad\xffbyte":           "bad?byte",
		"back`tick;semi":        "back#96;tick#59;semi",
		"style:a#b":             "style#58;a#35;b",
		"%%{init}%%":            "#37;#37;#123;init#125;#37;#37;",
		strings.Repeat("a", 50): strings.Repeat("a", 40) + "...",
		"\u202eright-to-left":   "?right-to-left",
	}
	for in, want := range cases {
		if got := label(in); got != want {
			t.Errorf("label(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHostileCommitMessageCannotInjectSyntax(t *testing.T) {
	// The payload is on the first line, so it reaches label(); the second line must be dropped.
	f := twoCommits(t, "x\"]\n    evil --> c1 %% <img src=x onerror=alert(1)> \"\nsecond line")
	out := graph(t, f.rd, Options{})
	if strings.Contains(out, "second line") || !strings.Contains(out, "<br/>x#34;#93;\"]") {
		t.Errorf("message was not cut to its first line and escaped:\n%s", out)
	}
	g := twoCommits(t, "a\"] evil --> c1 %% <img src=x onerror=alert(1)> \"")
	out = graph(t, g.rd, Options{})
	if !strings.Contains(out, "a#34;#93; evil --#62; c1 #37;#37; #60;img") {
		t.Errorf("payload not escaped:\n%s", out)
	}
	if strings.Contains(out, "<img") || strings.Contains(out, "%%") {
		t.Errorf("raw payload in output:\n%s", out)
	}
	assertInert(t, out)
}

// assertInert checks that no line has a raw angle bracket (other than our own <br/>) or an
// unbalanced quote, which is what a label that broke out of its quotes would leave.
func assertInert(t *testing.T, out string) {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if strings.Contains(strings.ReplaceAll(line, "<br/>", ""), "<") || strings.Count(line, `"`)%2 != 0 || strings.Contains(line, "%%") {
			t.Errorf("suspicious line %q", line)
		}
	}
}

// Names that are legal on every file system but are syntax in Mermaid: branch, file and
// folder names must be escaped everywhere they are printed (node labels, tree edges, index edges).
func TestHostileBranchAndFileNamesAreEscaped(t *testing.T) {
	f := twoCommits(t, "second")
	if _, err := refs.Create(f.rd, "x#y;z`w"); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"h#1;x&y.txt", "d;'e/f`g.txt"} {
		p := filepath.Join(f.dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := stage.Add(f.dir, []string{"h#1;x&y.txt", "d;'e"}); err != nil {
		t.Fatal(err)
	}
	if _, err := commit.Do(f.rd, commit.Input{Author: commit.Identity{Name: "T", Email: "t@example.com"}, Message: "names", Now: time.Date(2026, 12, 21, 11, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	out := graph(t, f.rd, Options{Objects: true})
	for _, want := range []string{
		`(["x#35;y#59;z#96;w"])`,
		`-->|"h#35;1#59;x#38;y.txt"|`,
		`-->|"d#59;'e"|`,
		`-->|"f#96;g.txt"|`,
		`IDX -->|"d#59;'e/f#96;g.txt"|`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	assertInert(t, out)
	if strings.ContainsAny(strings.ReplaceAll(out, "<br/>", ""), "`&") {
		t.Errorf("raw backtick or ampersand in output:\n%s", out)
	}
}

func overwrite(t *testing.T, path, content string) {
	t.Helper()
	_ = os.Chmod(path, 0o644) // objects are read-only
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDamageIsAnErrorWithNoOutput(t *testing.T) {
	objPath := func(rd, id string) string { return filepath.Join(rd, "objects", id[:2], id[2:]) }
	cases := []struct {
		name    string
		objects bool
		damage  func(t *testing.T, f fixture)
	}{
		{"branch file", false, func(t *testing.T, f fixture) {
			overwrite(t, filepath.Join(f.rd, "refs", "heads", "bad"), "nonsense\n")
		}},
		{"commit object", false, func(t *testing.T, f fixture) { overwrite(t, objPath(f.rd, f.second), "junk") }},
		{"parent commit", false, func(t *testing.T, f fixture) { os.Remove(objPath(f.rd, f.first)) }},
		{"tree object", true, func(t *testing.T, f fixture) {
			c, err := commit.Read(f.rd, f.second)
			if err != nil {
				t.Fatal(err)
			}
			overwrite(t, objPath(f.rd, c.Tree), "junk")
		}},
		{"index", true, func(t *testing.T, f fixture) { overwrite(t, filepath.Join(f.rd, "index"), "junk") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := twoCommits(t, "second")
			tc.damage(t, f)
			var b bytes.Buffer
			if err := Graph(f.rd, Options{Objects: tc.objects}, &b); err == nil {
				t.Error("no error")
			}
			if b.Len() != 0 {
				t.Errorf("partial output: %q", b.String())
			}
		})
	}
	// A corrupt branch file is the specific, matchable error.
	f := twoCommits(t, "second")
	overwrite(t, filepath.Join(f.rd, "refs", "heads", "bad"), "nonsense\n")
	if err := Graph(f.rd, Options{}, &bytes.Buffer{}); !errors.Is(err, refs.ErrCorrupt) {
		t.Errorf("err = %v, want refs.ErrCorrupt", err)
	}
}

// Too many edges (here: one tree with many files) is ErrTooBig, with no output and without
// first building a huge string.
func TestTooManyEdgesIsTooBig(t *testing.T) {
	f := twoCommits(t, "second")
	for i := 0; i < maxEdges; i++ {
		if err := os.WriteFile(filepath.Join(f.dir, fmt.Sprintf("f%04d.txt", i)), []byte(fmt.Sprint(i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := stage.Add(f.dir, []string{"."}); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := Graph(f.rd, Options{Objects: true}, &b); !errors.Is(err, ErrTooBig) || b.Len() != 0 {
		t.Errorf("err = %v, output %d bytes; want ErrTooBig and nothing written", err, b.Len())
	}
	// Without --objects the same repository is small.
	if err := Graph(f.rd, Options{}, &bytes.Buffer{}); err != nil {
		t.Errorf("commits only: %v", err)
	}
}

// Long names that all need escaping (each ";" becomes a 4-character entity) pass Mermaid's
// character limit well before the 500-edge limit.
func TestTooManyCharactersIsTooBig(t *testing.T) {
	f := twoCommits(t, "second")
	for i := 0; i < 250; i++ {
		name := fmt.Sprintf("%s%04d", strings.Repeat(";", 35), i)
		if err := os.WriteFile(filepath.Join(f.dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := stage.Add(f.dir, []string{"."}); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	err := Graph(f.rd, Options{Objects: true}, &b)
	if !errors.Is(err, ErrTooBig) || b.Len() != 0 {
		t.Errorf("err = %v, output %d bytes; want ErrTooBig and nothing written", err, b.Len())
	}
}

// Every drawn commit redraws its whole root tree, so --objects defaults to few commits:
// the default works where an explicit large -n is too big.
func TestObjectsDefaultsToFewCommits(t *testing.T) {
	f := twoCommits(t, "second")
	for i := 0; i < 30; i++ {
		if err := os.WriteFile(filepath.Join(f.dir, fmt.Sprintf("f%02d.txt", i)), []byte("0"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 20; i++ {
		if err := os.WriteFile(filepath.Join(f.dir, "f00.txt"), []byte(fmt.Sprint(i)), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := stage.Add(f.dir, []string{"."}); err != nil {
			t.Fatal(err)
		}
		if _, err := commit.Do(f.rd, commit.Input{Author: commit.Identity{Name: "T", Email: "t@example.com"}, Message: fmt.Sprint("c", i), Now: time.Date(2026, 12, 22, 10, i, 0, 0, time.UTC)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := Graph(f.rd, Options{Objects: true}, &bytes.Buffer{}); err != nil {
		t.Errorf("default --objects: %v", err)
	}
	if err := Graph(f.rd, Options{Objects: true, Commits: 20}, &bytes.Buffer{}); !errors.Is(err, ErrTooBig) {
		t.Errorf("-n 20 --objects: err = %v, want ErrTooBig", err)
	}
}

// The deepest folder is missing: a walk that counts a folder's entries only after its
// subfolders gets there and says so.
func TestEdgesAreCountedBeforeGoingDeeper(t *testing.T) {
	f := twoCommits(t, "second")
	id := strings.Repeat("0", 64) // not stored
	for range 6 {
		var body strings.Builder
		fmt.Fprintf(&body, "%s %s a\n", tree.ModeDir, id)
		for i := range 99 {
			fmt.Fprintf(&body, "%s %s b%02d\n", tree.ModeFile, strings.Repeat("1", 64), i)
		}
		var err error
		if id, err = store.WriteObject(f.rd, store.KindTree, []byte(body.String())); err != nil {
			t.Fatal(err)
		}
	}
	d := newDrawer()
	err := objects(f.rd, d, []string{"c"}, map[string]commit.Commit{"c": {Tree: id}})
	if !errors.Is(err, ErrTooBig) {
		t.Errorf("%v, want ErrTooBig", err)
	}
}
