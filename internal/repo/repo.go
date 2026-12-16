// Package repo creates and locates JoAT repositories on disk.
//
// A repository is a directory named DirName inside the project directory:
//
//	<project>/.joat/objects/   content-addressed objects (see package store)
//	<project>/.joat/refs/      branch and tag pointers (used from a later story)
package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// DirName is the name of the repository directory inside a project.
const DirName = ".joat"

// ErrAlreadyInitialised is returned by Init when the project already has a repository.
var ErrAlreadyInitialised = errors.New("already a joat repository")

// ErrNotRepo is returned by Check when the project has no repository.
var ErrNotRepo = errors.New("not a joat repository: no .joat in the current directory (run commands from the repository root; 'joat init' creates one)")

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
	for _, sub := range []string{"objects", "refs"} {
		if err := os.Mkdir(filepath.Join(root, sub), 0o755); err != nil {
			os.RemoveAll(root) // we created root just now, so undo a half-built repository
			return "", fmt.Errorf("create repository: %w", err)
		}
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
