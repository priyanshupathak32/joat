# JoAT product backlog

Ordered, top = next. Each story needs acceptance criteria (AC) before it enters a sprint. Sizes: S (<2h), M (2-4h), L (split it).

| ID | Story | Size | Status |
|----|-------|------|--------|
| M001-0 | Setup: install Go, `go mod init`, `git init`, first commit with `.gitignore` | S | Done (sprint 1) |
| M001-L1 | Learn Git objects: blob, tree, commit, refs (hands-on in `git-lab`) | M | In progress (sprint 1) |
| M001-L2 | Learn Go basics: Tour of Go Basics and Flow control, then first `hello` program with a test | M | Todo |
| M001-A | As a dev I can run `joat init` to create a repository directory | M | Todo |
| M001-B | Content-addressed object store (SHA-256 blobs) | M | Todo |
| M001-C | File tracking and staging (index) | L | Todo |
| M001-D | Trees and commits | L | Todo |
| M001-E | History (`joat log`) | M | Todo |

Source of scope: M001 in the master plan. Keep the backlog in sync when the plan changes.

## Icebox (not scheduled)
| ID | Story | Size | Note |
|----|-------|------|------|
| FUT-1 | Git import/export in both directions with an old-to-new ID mapping | L | See ADR 0003 |
