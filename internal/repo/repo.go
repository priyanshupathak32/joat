// Package repo creates and locates JoAT repositories on disk.
//
// A repository is a directory named DirName inside the project directory:
//
//	<project>/.joat/objects/   content-addressed objects (see package store)
//	<project>/.joat/packs/     files with many objects each, once there are any (package pack)
//	<project>/.joat/refs/      branch pointers: refs/heads/<name> holds a commit ID (package refs)
//	<project>/.joat/HEAD       which branch is current: "ref: refs/heads/main"
package repo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/priyanshupathak32/joat/internal/textsafe"
)

// DirName is the name of the repository directory inside a project.
const DirName = ".joat"

// DefaultBranch is the branch a new repository starts on.
const DefaultBranch = "main"

// DefaultHEAD is the content of a new repository's HEAD file. A repository with no HEAD
// file (made before commits existed) is treated as if it held this.
const DefaultHEAD = "ref: refs/heads/" + DefaultBranch + "\n"

// ErrAlreadyInitialised is returned by Init when the project already has a repository.
var ErrAlreadyInitialised = errors.New("already a joat repository")

// ErrNotRepo is returned by Check when the project has no repository.
var ErrNotRepo = errors.New("not a joat repository: no .joat folder found (run commands from the repository root, or use 'joat init' to create one)")

// Init creates a repository in project, creating project itself (and any missing
// parents) if needed, like "git init <dir>". It returns the path of the repository
// directory. It never modifies an existing repository.
func Init(project string) (string, error) {
	root := filepath.Join(project, DirName)

	// MkdirAll creates every missing directory on the way, and succeeds if one exists.
	if err := os.MkdirAll(project, 0o755); err != nil {
		return "", fmt.Errorf("create repository: %w", err)
	}
	// Mkdir (not MkdirAll) fails if root exists, so exactly one caller can claim it,
	// even if two "joat init" processes race.
	if err := os.Mkdir(root, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			if fi, serr := os.Stat(root); serr == nil && !fi.IsDir() {
				return "", fmt.Errorf("%s exists and is not a directory", root)
			}
			return "", fmt.Errorf("%w: %s", ErrAlreadyInitialised, root)
		}
		return "", fmt.Errorf("create repository: %w", err)
	}
	for _, sub := range []string{"objects", "refs", filepath.Join("refs", "heads")} {
		if err := os.Mkdir(filepath.Join(root, sub), 0o755); err != nil {
			os.RemoveAll(root) // we created root just now, so undo a half-built repository
			return "", fmt.Errorf("create repository: %w", err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "HEAD"), []byte(DefaultHEAD), 0o644); err != nil {
		os.RemoveAll(root)
		return "", fmt.Errorf("create repository: %w", err)
	}
	return root, nil
}

// ErrUnsafe is returned by Check for a repository with a link, or something else unexpected, where
// joat keeps its own files.
var ErrUnsafe = errors.New("the repository folder is not safe to use")

// folders and files are what joat keeps at fixed places in a repository.
var (
	folders = []string{"objects", "packs", "refs", "refs/heads"}
	files   = []string{"HEAD", "index", "lock", "MERGE_STATE", "OPERATION"}
)

// Check returns the repository directory of project, or ErrNotRepo if there is none.
//
// It refuses (ErrUnsafe) a repository folder that is a link, or that has a link in the place of
// one of joat's own folders or files. A repository can come from someone else, and joat deletes
// and replaces files in these places: through a link, that would be another project's files (ADR
// 0039). Anything else that is no plain folder or file is refused too; reading a pipe, for
// example, would never end.
func Check(project string) (string, error) {
	root := filepath.Join(project, DirName)
	fi, err := lstat(root)
	if errors.Is(err, os.ErrNotExist) || (err == nil && fi.Mode().IsRegular()) {
		return "", ErrNotRepo
	}
	if err != nil {
		return "", err
	}
	// A folder, for Go, is never a link: neither a symlink nor a junction has the bit ModeDir.
	// A folder that OneDrive manages has it, together with ModeIrregular, and is welcome.
	if !fi.IsDir() {
		return "", unsafe(root, "folder")
	}
	for _, name := range folders {
		p := filepath.Join(root, filepath.FromSlash(name))
		if fi, err := lstat(p); err == nil && !fi.IsDir() {
			return "", unsafe(p, "folder")
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	// The up to 256 folders in objects/. A plain file there is only out of place; fsck names it.
	entries, err := os.ReadDir(filepath.Join(root, "objects"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	for _, e := range entries {
		if len(e.Name()) == 2 && !e.IsDir() && !e.Type().IsRegular() {
			return "", unsafe(filepath.Join(root, "objects", e.Name()), "folder")
		}
	}
	for _, name := range files {
		p := filepath.Join(root, name)
		if fi, err := lstat(p); err == nil && !PlainFile(p, fi) {
			return "", unsafe(p, "file")
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return root, nil
}

// PlainFile reports whether path, for which os.Lstat gave fi, is a file and no link to one.
func PlainFile(path string, fi fs.FileInfo) bool {
	if fi.Mode().Type() != fs.ModeIrregular {
		return fi.Mode().IsRegular()
	}
	// Windows: a junction, or a file that OneDrive manages. Stat follows the first and gives the
	// second as it is.
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().Type() == fs.ModeIrregular
}

// lstat is os.Lstat, with a few more tries: on Windows a file that another command is replacing
// at this moment can give "access denied".
func lstat(path string) (fi fs.FileInfo, err error) {
	for range 10 {
		if fi, err = os.Lstat(path); err == nil || errors.Is(err, os.ErrNotExist) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fi, err
}

func unsafe(path, want string) error {
	return fmt.Errorf("%w: %s is not a plain %s; joat follows no links there, because they can lead to files of another project", ErrUnsafe, textsafe.Quote(path), want)
}

// ResolveRoot returns the real folder to scan for an absolute project path. Go's directory
// walk does not enter a link, so a project folder that is itself a symlink (the user cd'd
// into one) would look empty and every file would seem to be missing. A symlink is
// therefore resolved once, since the user chose that folder; below it nothing is ever
// followed. A Windows junction (Go reports it as ModeIrregular, and EvalSymlinks does not
// resolve it) is refused with a clear message instead of a wrong answer. Links in the
// folders above the project are left to the operating system, as they always were.
func ResolveRoot(abs string) (string, error) {
	fi, err := os.Lstat(abs)
	if err != nil {
		return "", err
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return "", fmt.Errorf("resolve project folder %s: %w", textsafe.Quote(abs), err)
		}
		return resolved, nil
	case fi.Mode()&fs.ModeIrregular != 0:
		return "", fmt.Errorf("project folder %s is a junction or other reparse point (for example a OneDrive or mounted folder), which joat does not support; if it is a junction, run joat from its real path", textsafe.Quote(abs))
	}
	return abs, nil
}
