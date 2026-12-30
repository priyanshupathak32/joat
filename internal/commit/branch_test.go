package commit

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/priyanshupathak32/joat/internal/refs"
)

func TestDeleteBranch(t *testing.T) {
	d := newDag(t)
	a := d.add("a", 1)
	b := d.add("b", 2, "a")
	side := d.add("side", 3, "a")
	orphan := d.add("orphan", 4)
	for name, id := range map[string]string{"main": b, "old": a, "same": b, "side": side, "orphan": orphan} {
		if err := refs.Update(d.r, name, "", id); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]error{
		"main": ErrCurrentBranch, "Main": ErrCurrentBranch, // the current branch, in any case
		"nope": ErrNoBranch, "OLD": ErrNoBranch,
		"side": ErrNotMerged, "orphan": ErrNotMerged,
	} {
		if _, err := DeleteBranch(d.r, name); !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", name, err, want)
		}
	}
	if _, err := DeleteBranch(d.r, "../HEAD"); err == nil {
		t.Error("invalid name accepted")
	}
	if names, err := refs.List(d.r); err != nil || len(names) != 5 {
		t.Fatalf("after the refusals: %q, %v", names, err)
	}
	for name, want := range map[string]string{"old": a, "same": b} {
		if id, err := DeleteBranch(d.r, name); err != nil || id != want {
			t.Errorf("%s: %s, %v; want %s", name, id, err, want)
		}
	}
	if names, _ := refs.List(d.r); len(names) != 3 {
		t.Errorf("left: %q", names)
	}

	// On a branch with no commits nothing is merged.
	if err := refs.SetHead(d.r, "unborn"); err != nil {
		t.Fatal(err)
	}
	if _, err := DeleteBranch(d.r, "side"); !errors.Is(err, ErrNotMerged) {
		t.Errorf("from an unborn branch: %v", err)
	}
}

func TestDeleteBranchWithDamagedHistory(t *testing.T) {
	d := newDag(t)
	a := d.add("a", 1)
	b := d.add("b", 2, "a")
	for name, id := range map[string]string{"main": b, "old": a} {
		if err := refs.Update(d.r, name, "", id); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(d.r, "objects", a[:2], a[2:])); err != nil {
		t.Fatal(err)
	}
	if _, err := DeleteBranch(d.r, "old"); err == nil {
		t.Error("deleted a branch although the history cannot be read")
	}
	if _, found, _ := refs.Branch(d.r, "old"); !found {
		t.Error("the branch is gone")
	}
}
