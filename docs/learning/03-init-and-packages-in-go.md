# 03 - `joat init` and a second package (M001-A)

Session 2026-12-16. Code written by Claude; this note explains it. Code: `internal/repo/repo.go`, `cmd/joat/main.go`.

## What it does
`joat init [dir]` creates `<dir>/.joat/objects/` and `<dir>/.joat/refs/`. If `.joat` already exists it fails and touches nothing. `hash-object -w` and `cat-file` now refuse to run outside a repository instead of silently creating one.

## Go ideas this story adds
- **A second package and imports.** `repo` is its own folder with its own `package repo`. `main` imports it by module path (`github.com/priyanshupathak32/joat/internal/repo`). Exported names start with a capital letter (`Init`, `DirName`); lower-case names are private to the package. That is Go's whole visibility system.
- **Constants:** `const DirName = ".joat"` lives in one place, so the CLI, the tests and the store agree on it.
- **`os.Stat` and "does it exist?":** `Stat` returns an error if the path is missing. Missing is not a failure here, it is information, so we test `errors.Is(err, os.ErrNotExist)` and treat other errors (permissions, bad path) as real failures.
- **`os.MkdirAll`:** creates every missing folder on the path and succeeds if they already exist. That is why `init a/b/c` works with none of them present.
- **`for _, sub := range []string{"objects", "refs"}`:** `range` yields index and value; `_` discards the index you do not need (Go refuses unused variables).
- **Sentinel errors again:** `ErrAlreadyInitialised`, `ErrNotRepo`. The CLI tests use `errors.Is` rather than comparing text.
- **Dependency direction:** `main` depends on `repo` and `store`; `store` and `repo` do not depend on each other. Keeping packages independent makes each testable alone.

## Design points
1. Init never modifies an existing repository (a test plants a file and checks it survives a second init).
2. Missing parent directories are created, like `git init <dir>`. A path that is a regular file fails.
3. **Claiming atomically:** `os.Mkdir` (not `MkdirAll`) fails if the folder exists, so when two `init`s race exactly one wins and the other gets "already initialised". The first version did check-then-create, which the critic flagged. If a sub-folder cannot be created, `Init` removes the half-built `.joat` so a retry starts clean.
4. Deferred: `joat` does not yet search parent folders for a repository (it only looks in the current directory); the cleanup branch is untested.

## Questions to answer in your own words
1. What makes a name visible outside its package in Go?
2. Why does `Init` treat "does not exist" as fine but other `Stat` errors as failures?
3. Why did we stop `hash-object -w` from creating `.joat` by itself?

## Answer key (tutor-written 2026-12-16; learner studies, then restates in own words)
1. A capital first letter exports a name; lower-case names are private to the package.
2. "Does not exist" is the normal state of a fresh project (information); other errors mean the state is unknown, so we stop. The final code claims the folder with `Mkdir` and handles "already exists", for the same reason and without a race.
3. It would silently create a repository wherever the command ran (even inside another one) and hide a forgotten `init`.
