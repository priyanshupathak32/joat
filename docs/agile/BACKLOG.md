# JoAT product backlog

Ordered, top = next. Each story needs acceptance criteria (AC) before it enters a sprint. Sizes: S (<2h), M (2-4h), L (split it).

| ID | Story | Size | Status |
|----|-------|------|--------|
| M001-0 | Setup: install Go, `go mod init`, `git init`, first commit with `.gitignore` | S | Done (sprint 1) |
| M001-L1 | Learn Git objects: blob, tree, commit, refs (hands-on in `git-lab`) | M | In progress (sprint 1) |
| M001-L2 | Learn Go basics: Tour of Go Basics and Flow control, then first tested function (`hexid.Short`) | M | Planned (sprint 1) |
| M001-A | As a dev I can run `joat init` to create a repository directory | M | Built, critic r1 (no blocker/major) + eval green (branch `story/M001-A-init`, stacked on M001-B); awaiting learner defend (note 03) |
| M001-B | Content-addressed object store (SHA-256 blobs) | M | Built, critic + eval green (branch `story/M001-B-object-store`); awaiting learner defend (note 02) |
| M001-C | File tracking and staging (index) | L | Todo |
| M001-D | Trees and commits | L | Todo |
| M001-E | History (`joat log`) | M | Todo |

Source of scope: M001 in the master plan. Keep the backlog in sync when the plan changes.

## Draft acceptance criteria (not yet in a sprint)
### M001-A `joat init`
- [ ] `joat init [dir]` creates `<dir>/.joat/` with `objects/` and `refs/` (default dir is the current one).
- [ ] Running it twice does not destroy anything and exits non-zero with a clear message (already initialised).
- [ ] Tests cover: fresh dir, existing repo, nonexistent parent path.

### M001-B object store (format: ADR 0005)
- [ ] `store.HashBlob(content []byte) string` returns `sha256("blob <len>\0" + content)` as lowercase hex; test against a known vector.
- [ ] `store.WriteBlob(repo, content)` writes the zlib-compressed header + content to `objects/xx/rest` and returns the ID; writing the same content twice is a no-op.
- [ ] `store.ReadBlob(repo, id)` returns the original bytes; it fails on an unknown ID and on a corrupted object (hash mismatch).
- [ ] `joat hash-object [-w] <file>` prints the ID, and with `-w` writes it.
- [ ] Round-trip test: write then read returns identical bytes, including empty and binary content.

## Icebox (not scheduled)
| ID | Story | Size | Note |
|----|-------|------|------|
| FUT-1 | Git import/export in both directions with an old-to-new ID mapping | L | See ADR 0003 |
