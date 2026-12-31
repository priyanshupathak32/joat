package operation

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func sample() Record {
	return Record{Command: Checkout, Branch: "main", Commit: strings.Repeat("a", 64),
		Target: "dev", TargetCommit: strings.Repeat("b", 64), Token: NewToken()}
}

func TestWriteReadRemove(t *testing.T) {
	dir := t.TempDir()
	if r, err := Read(dir); r != nil || err != nil {
		t.Errorf("no record: %v, %v", r, err)
	}
	for _, commit := range []string{strings.Repeat("a", 64), ""} {
		want := sample()
		want.Commit = commit
		if commit == "" {
			want.Command = Merge
		}
		if err := want.Write(dir); err != nil {
			t.Fatal(err)
		}
		if got, err := Read(dir); err != nil || !reflect.DeepEqual(*got, want) {
			t.Errorf("Read = %+v, %v; want %+v", got, err, want)
		}
	}
	if err := errors.Join(Remove(dir), Remove(dir)); err != nil {
		t.Errorf("Remove, twice: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("left behind: %v, %v", entries, err)
	}
	if NewToken() == NewToken() {
		t.Error("two tokens are equal")
	}
}

func TestReadRefusesDamage(t *testing.T) {
	dir := t.TempDir()
	r := sample()
	if err := r.Write(dir); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	text := string(good)
	for name, bad := range map[string]string{
		"empty":            "",
		"cut short":        strings.TrimSuffix(text, "end\n"),
		"no last newline":  strings.TrimSuffix(text, "\n"),
		"more after end":   text + "x\n",
		"other version":    strings.Replace(text, "operation 1", "operation 2", 1),
		"unknown command":  strings.Replace(text, "command checkout", "command bisect", 1),
		"invalid branch":   strings.Replace(text, "branch main", "branch ../x", 1),
		"same branches":    strings.Replace(text, "target dev", "target main", 1),
		"invalid commit":   strings.Replace(text, "commit aaaa", "commit zzzz", 1),
		"no target commit": strings.Replace(text, r.TargetCommit, "none", 1),
		"short token":      strings.Replace(text, r.Token, "", 1),
		"token is a path":  strings.Replace(text, r.Token, "../"+r.Token[3:], 1),
		"missing key":      strings.Replace(text, "target dev", "goal dev", 1),
	} {
		if bad == text {
			t.Fatalf("%s: the test changes nothing", name)
		}
		if err := os.WriteFile(Path(dir), []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(dir); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "deleting") {
			t.Errorf("%s: %v, want ErrCorrupt with the way out", name, err)
		}
	}
}
