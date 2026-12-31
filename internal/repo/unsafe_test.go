package repo

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// link makes path a link to the folder or file target, on Windows a junction for a folder,
// which anybody may create there.
func link(t *testing.T, target, path string) {
	t.Helper()
	fi, err := os.Stat(target)
	if err == nil && fi.IsDir() && runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skip("cannot make a symlink here:", err)
	}
}

func TestCheckRefusesLinks(t *testing.T) {
	for _, name := range append([]string{"", "objects/ab"}, folders...) {
		t.Run("folder "+name, func(t *testing.T) {
			project := t.TempDir()
			root, err := Init(project)
			if err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(root, filepath.FromSlash(name))
			outside := filepath.Join(t.TempDir(), "outside")
			if err := os.Rename(p, outside); errors.Is(err, os.ErrNotExist) { // packs, objects/ab
				err = os.Mkdir(outside, 0o755)
			} else if err != nil {
				t.Fatal(err)
			}
			link(t, outside, p) // everything is there, but somewhere else
			if _, err := Check(project); !errors.Is(err, ErrUnsafe) {
				t.Errorf("err = %v, want ErrUnsafe", err)
			}
		})
	}
	for _, name := range files {
		t.Run("file "+name, func(t *testing.T) {
			project := t.TempDir()
			root, err := Init(project)
			if err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(root, name)
			os.Remove(p)
			link(t, filepath.Join(t.TempDir(), "not there"), p)
			if _, err := Check(project); !errors.Is(err, ErrUnsafe) {
				t.Errorf("a link: err = %v, want ErrUnsafe", err)
			}
			if err := errors.Join(os.Remove(p), os.Mkdir(p, 0o755)); err != nil {
				t.Fatal(err)
			}
			if _, err := Check(project); !errors.Is(err, ErrUnsafe) {
				t.Errorf("a folder: err = %v, want ErrUnsafe", err)
			}
		})
	}
}

// Only what a command creates later may be missing without an error.
func TestCheckAcceptsWhatIsNotThereYet(t *testing.T) {
	project := t.TempDir()
	if err := os.Mkdir(filepath.Join(project, DirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(project); err != nil {
		t.Error(err)
	}
}
