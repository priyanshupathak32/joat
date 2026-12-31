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

// Check returns the repository directory of project, or ErrNotRepo if there is none.
func Check(project string) (string, error) {
	root := filepath.Join(project, DirName)
	fi, err := os.Stat(root)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !fi.IsDir()) {
		return "", ErrNotRepo
	}
	if err != nil {
		return "", err
	}
	return root, nil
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
