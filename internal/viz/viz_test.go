package viz

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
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

func TestEmptyRepository(t *testing.T) {
	rd, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out := graph(t, rd, Options{})
	if !strings.HasPrefix(out, "flowchart BT\n") || !strings.Contains(out, "no commits yet") || strings.Contains(out, "-->") {
		t.Errorf("empty repository drew:\n%s", out)
	}
}

func TestCommitsBranchesAndHead(t *testing.T) {
	f := twoCommits(t, "second")
	out := graph(t, f.rd, Options{})
	for _, want := range []string{
		"flowchart BT\n",
		"    c" + f.first + "[\"" + f.first[:8] + "<br/>first\"]\n",
		"    c" + f.second + "[\"" + f.second[:8] + "<br/>second\"]\n",
		"    c" + f.second + " --> c" + f.first + "\n",
		"    br0([\"dev\"]) --> c" + f.second + "\n",
		"    br1([\"main\"]) --> c" + f.second + "\n",
		"    HEAD{{\"HEAD\"}} --> br1\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "blob") || strings.Contains(out, "tree") {
		t.Errorf("objects drawn without --objects:\n%s", out)
	}
	if again := graph(t, f.rd, Options{}); again != out {
		t.Error("two runs on the same repository differ")
	}
}

func TestLimitHidesOldCommitsAndSaysSo(t *testing.T) {
	f := twoCommits(t, "second")
	out := graph(t, f.rd, Options{Commits: 1})
	if strings.Contains(out, "c"+f.first) {
		t.Errorf("the older commit was drawn with a limit of 1:\n%s", out)
	}
	if !strings.Contains(out, "older commits are not shown") {
		t.Errorf("no truncation note:\n%s", out)
	}
	var b bytes.Buffer
	if err := Graph(f.rd, Options{Commits: MaxCommits + 1}, &b); err == nil {
		t.Error("a limit above the maximum was accepted")
	}
}

func TestHeadOnABranchWithoutCommits(t *testing.T) {
	f := twoCommits(t, "second")
	if err := os.WriteFile(filepath.Join(f.rd, "HEAD"), []byte("ref: refs/heads/unborn\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := graph(t, f.rd, Options{})
	if !strings.Contains(out, "HEAD{{\"HEAD<br/>unborn, no commits yet\"}}") {
		t.Errorf("unborn HEAD not shown:\n%s", out)
	}
}

func TestObjectsDrawsTreesBlobsAndIndex(t *testing.T) {
	f := twoCommits(t, "second")
	out := graph(t, f.rd, Options{Objects: true})
	for _, want := range []string{"tree ", "blob ", "-->|\"a.txt\"|", "-->|\"sub\"|", "-->|\"b.txt\"|", "IDX[(\"index\")]", "IDX -->|\"sub/b.txt\"|"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// "sub/b.txt" is the same content in both commits, so it is one blob node.
	if n := strings.Count(out, "[/\"blob "); n != 3 { // a.txt one, a.txt two, b.txt
		t.Errorf("%d blob nodes, want 3 (shared content drawn once):\n%s", n, out)
	}
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if line != "flowchart BT" && !strings.HasPrefix(line, "    ") {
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
	out := graph(t, f.rd, Options{})
	_ = mid // not on any branch, so it is not drawn
	if strings.Contains(out, "c"+mid) {
		t.Error("a commit no branch reaches was drawn")
	}
	if err := os.WriteFile(filepath.Join(f.rd, "refs", "heads", "merged"), []byte(mid+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out = graph(t, f.rd, Options{})
	for _, want := range []string{"c" + mid + " --> c" + f.second + "\n", "c" + mid + " --> c" + otherID + "\n"} {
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
	f := twoCommits(t, "x\"]\n    evil --> c1\n%% <img src=x onerror=alert(1)> \"")
	out := graph(t, f.rd, Options{})
	if strings.Contains(out, "evil") || !strings.Contains(out, "<br/>x#34;#93;\"]") {
		t.Errorf("message was not cut to its first line and escaped:\n%s", out)
	}
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if strings.Contains(strings.ReplaceAll(line, "<br/>", ""), "<") {
			t.Errorf("raw angle bracket in %q", line)
		}
		if strings.Count(line, `"`)%2 != 0 {
			t.Errorf("unbalanced quotes in %q", line)
		}
	}
}

func TestCorruptRepositoryIsAnError(t *testing.T) {
	f := twoCommits(t, "second")
	if err := os.WriteFile(filepath.Join(f.rd, "refs", "heads", "bad"), []byte("nonsense\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	err := Graph(f.rd, Options{}, &b)
	if err == nil || !errors.Is(err, refs.ErrCorrupt) {
		t.Errorf("err = %v, want a corrupt-branch error", err)
	}
	if b.Len() != 0 {
		t.Error("partial output written before the error")
	}
}
