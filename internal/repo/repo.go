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
var ErrNotRepo = errors.New("not a joat repository (run 'joat init' first)")

// Init creates a repository in project, creating project itself (and any missing
// parents) if needed, like "git init <dir>". It returns the path of the repository
// directory. It never modifies an existing repository.
func Init(project string) (string, error) {
	root := filepath.Join(project, DirName)

	_, err := os.Stat(root)
	if err == nil {
		return "", fmt.Errorf("%w: %s", ErrAlreadyInitialised, root)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	// MkdirAll creates every missing directory on the way, and succeeds if one exists.
	for _, sub := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o755); err != nil {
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
