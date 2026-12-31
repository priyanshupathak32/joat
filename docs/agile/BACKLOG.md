# JoAT product backlog

Ordered, top = next. Each story needs acceptance criteria (AC) before it enters a sprint. Sizes: S (<2h), M (2-4h), L (split it).

| ID | Story | Size | Status |
|----|-------|------|--------|
| M001-0 | Setup: install Go, `go mod init`, `git init`, first commit with `.gitignore` | S | Done (sprint 1) |
| M001-L1 | Learn Git objects: blob, tree, commit, refs (hands-on in `git-lab`) | M | In progress (sprint 1) |
| M001-L2 | Learn Go basics: Tour of Go Basics and Flow control, then first tested function (`hexid.Short`; `log --oneline` has a stand-in `shortID` to swap) | M | Planned; learner writes it (hints only) |
| M001-A | As a dev I can run `joat init` to create a repository directory | M | Merged (PR #2); awaiting learner defend (note 03) |
| M001-B | Content-addressed object store (SHA-256 blobs) | M | Merged (PR #1); awaiting learner defend (note 02) |
| M001-C1 | Index package: read, write and update the staging file | M | Merged (PR #4); awaiting learner defend |
| M001-C2 | `joat add <path>...` stages files and folders | M | Merged (PR #5); awaiting learner defend |
| M001-C3 | `joat ls-files` and `joat status` (staged, modified, deleted, untracked) | M | Merged (PR #6, ADR 0011); awaiting learner defend |
| M001-F2 | Support a project folder reached through a symlink in `add`, including absolute path arguments through the link or short names above the project (junction project folders are refused clearly) | S | Merged (PR #8), CI green on three OSes |
| M001-F1 | Fix: `add` stores the on-disk spelling of a typed path (case, Unicode form, 8.3 names) | S | Merged (PR #8), case/Unicode/8.3 verified natively in CI |
| M001-X1 | CI runs gofmt, vet, build and `go test -race` on Linux, Windows and macOS (first native run of the Windows/macOS-specific code); fix what it finds | S | Done (PR #7): first run green on all three OS, all 6 packages natively on Windows |
| M001-D1 | Tree objects, `tree.Build`, `joat write-tree`, `cat-file` lists trees (ADR 0013) | M | Done (merged #11); learner defend pending |
| M001-D2 | Commit objects, HEAD and branch file with a lock-protected update, `joat commit -m`, `cat-file` for commits (ADR 0014) | M | Done (merged #12); learner defend pending |
| M001-D3 | `status` compares the index with the HEAD tree (flatten a tree to path -> blob); amend ADR 0011 | M | Done (merged #13); learner defend pending |
| M001-E | History (`joat log [--oneline] [-n N]`, `commit.Walk`) (ADR 0015) | M | Done (merged #16, ADR 0015); learner defend pending |
| M001-B1 | `joat branch [name]`: list and create branches (ADR 0016); `checkout` is B2 | S | Done (merged #17, ADR 0016); learner defend pending |
| M001-B2 | `joat checkout <branch>`: switch HEAD, index and working files, refusing to lose work (ADR 0017) | M | Done (merged #18, ADR 0017); critic r1 1 blocker + 4 major fixed, r2 clean; learner defend pending |
| M001-DF1 | `joat diff [--staged]` with a tested line-diff package (ADR 0018) | M | Done (merged #19, ADR 0018); learner defend pending |
| M001-H1a | `joat fsck`: read-only consistency check (ADR 0019); first part of M001-H1 (name rules and `Walk` context remain) | M | Done (merged #20, ADR 0019); learner defend pending |
| M001-V1 | Mermaid architecture diagrams in `docs/architecture.md`, linked from the README | S | Done (merged #10); check rendering on GitHub |
| M001-V2 | `joat viz`: print the object graph and index as Mermaid (later also DOT), a learning and debugging aid, not the product UI | M | Done (merged #21, ADR 0020); output not checked in a real Mermaid renderer; learner defend pending |
| M001-M1 | Ancestry: full-graph ancestor walk, `MergeBase`, `joat merge-base`, `log` follows all parents | M | Done (merged #24, ADR 0022); learner defend pending |
| M001-M2a | `joat merge <branch>`: already up to date and fast-forward (checkout safety rules) | M | Done (merged #25, ADR 0023); learner defend pending |
| M001-M2b | `joat merge`: path-level three-way merge, two-parent merge commit; refuses on conflict, dirty state, no base, criss-cross | M | Done (merged #26, ADR 0024); learner defend pending |
| M001-M3 | Update `docs/architecture.md` and README for Sprints 3-4; `viz` draws merge commits | S | Done (merged #27); diagrams not render-checked |
| M001-M4a | Line-level three-way merge (`diff.Merge3`) | M | Done (merged #30, ADR 0025); learner defend pending |
| M001-M4b | Conflict markers, finish with `joat commit`, `joat merge --abort` | L | Done (merged #31, ADR 0026); learner defend pending |
| M001-R1 | `joat rm [--cached] [-r]`: stage a deletion; resolve a merge conflict by deleting | M | Done (merged #33, ADR 0027); learner defend pending |
| M001-B3 | `joat checkout -b` (create and switch) and `joat branch -d` (delete a merged branch) | S | Done (merged #34, ADR 0028); learner defend pending |
| M001-H1b | Operation lock: only one writing command at a time (part of M001-H1) | M | Done (merged #35, ADR 0029); learner defend pending |
| M001-H1d | Names that differ only in letter case: refuse new ones, never overwrite one with the other, allow case-only renames | M | Done (merged #38, ADR 0030); learner defend pending |
| M001-H1e | Windows reserved names (`CON`, `NUL`, ...) in `add`, `branch` and, on Windows, `checkout` and `merge` | S | Done (merged #39, ADR 0031); learner defend pending |
| M001-H1f | Size limit when reading and writing objects | S | Done (merged #40, ADR 0032); learner defend pending |
| M001-H1g | Characters that Windows forbids in names (`?`, `*`, ...): refuse new ones, never stop a checkout halfway (ADR 0034) | S | Done (merged #42, ADR 0034); learner defend pending |
| CI-1 | Move CI to action versions that use a supported Node version (`actions/checkout`, `actions/setup-go`) | S | Done (merged #36) |
| M001-H1h | A total memory budget for walking trees and for `fsck`: many nested objects just under the size limit can still use up memory (ADR 0033) | S | Done (merged #41, ADR 0033); learner defend pending |
| M001-H1c | Undo a `checkout` or `merge` that was interrupted (ADR 0036); split into H1c1 to H1c4. `rm` needs nothing: running it again finishes it | L (split) | Done (merged #46 to #49); learner defend pending |
| M001-H1c1 | `checkout` and `merge` refuse before any change if the stored copy of a file they replace or delete cannot be read | S | Done (merged #46); learner defend pending |
| M001-H1c2 | Record of a running `checkout`, and `joat checkout --abort` | M | Done (merged #47); learner defend pending |
| M001-H1c3 | The same for merges without conflicts, through `joat merge --abort` | S | Done (merged #48); learner defend pending |
| M001-H1c4 | A command that fails part way undoes itself; a test that kills a process | S | Done (merged #49); learner defend pending |
| M001-P1 | Benchmarks for `fsck`, `status`, `add`, `checkout` and the text comparison inside `diff` (not the whole command), also against an older commit (ADR 0035) | S | Done (merged #44, ADR 0035); learner defend pending |
| M001-G4 | Sprint 6 study guide (ADR 0010): md, PDF, demo | M | Written (`notes/study-guides/sprint-6.md`, `sprint-6.pdf`); read by the learner |
| M001-G5 | Sprint 7 study guide (ADR 0010): md, PDF, demo | M | Written (`notes/study-guides/sprint-7.md`, `sprint-7.pdf`), short version of 2 pages (`sprint-7-short.pdf`, ADR 0037); read by the learner |
| M001-G1 | Study guide for sprint 1 (ADR 0010) | M | Written (`notes/study-guides/sprint-1.md`); awaiting learner read |
| M001-G2 | Study guide for sprint 2 (ADR 0010): full, short PDF, demo output | M | Written (`notes/study-guides/sprint-2.md`, `sprint-2-short.pdf`); awaiting learner read |
| M001-G3 | Sprint 3 study guide (md + pdf, demo) | S | Done (written, learner has not read it) |
| M001-H1 | Hardening leftovers: name rules (Windows reserved names, Unicode forms, case-only duplicates), `fsck` (leaf blobs, child kinds, orphans), `Walk` context | M | Split: H1a, H1b (done), H1c (journal), H1d to H1h (done, sprint 7). Left here: Unicode forms (needs a normaliser, not in the standard library) and a `Walk` context (when a server needs it) |
| M002-R1 | Learn Rust: the Rust Book through ownership, borrowing, structs/enums, errors, tests | M | Planned (sprint 2, ADR 0009) |
| M002-R2 | "Hello" Rust crate with Docker eval (`cargo fmt/clippy/build/test`) and CI job | S | Done (merged #22, ADR 0021); learner defend pending |
| M001-Z | Close M001: check it against the depth bar of ADR 0012 (demo from a clean checkout, three levels of tests, measured result, failure list, security review) and fill the holes | M | Done (merged #56); learner defend pending |
| M001-H2 | A repository from someone else: links in `.joat` are refused, `merge --abort` keeps a copy of what it discards (ADR 0039) | S | Done (merged #57); learner defend pending |
| M002-P1 | Design of packs: file format, index, order of writes, limits (ADR 0038) | S | Done (merged #51); learner defend pending |
| M002-P2 | Pack writer and reader in Go, without deltas | M | Done (merged #51); learner defend pending |
| M002-P3 | Every command also reads objects from packs | M | Done (merged #52); learner defend pending |
| M002-P4 | `joat repack`: put every object into one pack, then delete the loose copies; nothing is lost if it is killed at any point (ADR 0038) | M | Done (merged #53); learner defend pending |
| M002-P5 | Delta compression in Go, the baseline for ADR 0009 | M | Done (merged #54); learner defend pending |
| M002-P6 | `fsck` checks packs; damaged and hostile packs cannot use up memory or time | M | Done (merged #55); learner defend pending |
| M002-P7 | Benchmarks: size on disk and speed, loose against packed, with and without deltas | S | Built, not reviewed (#59) |
| M002-R3 | Choose the first Rust component by the ADR 0009 criteria (candidates: packfile + delta, diff), using the numbers of M002-P7; write its ADR; one `rust-toolchain.toml` | S | Sprint 9; building it is sprint 10 |
| M003 | Hub: HTTP hosting, push/pull, tokens, Postgres metadata, rate limiting and ref cache (ADR 0012) | L | Icebox, after M001/M002 |
| M004 | Code review: pull requests, reviews, required checks, branch protection, CODEOWNERS (ADR 0012) | L | Icebox |
| M005 | CI: push-triggered jobs, separate runner in containers, build and dependency caches, logs and status (ADR 0012) | L | Icebox |
| M006 | Web UI in TypeScript over an OpenAPI contract (ADR 0012) | L | Icebox |
| M007 | Supply-chain and security gates: secret, dependency and static scanning, SBOM, signing, policy gate (ADR 0012) | L | Icebox |
| M008 | Observability and alerting: logs, metrics, traces, SLOs, alert rules, runbooks (ADR 0012) | L | Icebox (instrument from M003) |
| M009 | Artifact registry, deploy, infrastructure as code, GitOps reconciler, feature flags (ADR 0012) | L | Icebox |
| ARCH-2 | Roadmap and depth bar per phase: ADR 0012 accepted; split only for trust boundary, language, scaling or release cycle | S | Done (ADR 0012) |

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

### M001-C1 index package (format: ADR 0006, accepted)
- [ ] `index.Read(repo)` returns the entries; a missing index file means an empty index, not an error.
- [ ] `(*Index).Write(repoDir)` writes atomically (temp file, sync, rename), sorted by path. (Shape changed from `Write(repo, entries)`: entries can only enter through validated `Set`/`Read`.)
- [ ] `Entry{Path, Mode, ID}`; `Set` adds or replaces by path; `Remove` deletes by path.
- [ ] Round trip: write then read returns identical entries, including paths with spaces and unicode.
- [ ] Read rejects a corrupt index (bad version line, bad ID, bad mode, unsorted or duplicate paths) with a clear error.
- [ ] Paths are validated on `Set`: relative, forward slashes, no `..` or empty parts, not inside `.joat`, no newline.

### M001-C2 `joat add`
- [ ] `joat add <file>` stores the file as a blob (package store) and records its path, mode and ID in the index.
- [ ] `joat add <dir>` adds every regular file under it recursively, skipping `.joat`.
- [ ] Adding an unchanged file twice leaves the index and object store unchanged.
- [ ] Adding a file that changed replaces its entry; the old blob stays in the store.
- [ ] Missing path, path outside the repository, and symlinks fail with a clear message and change nothing.
- [ ] Works from a subdirectory only if repository discovery exists; otherwise documented as "run from the repository root".

### M001-C3 `ls-files` and `status`
- [ ] `joat ls-files` prints staged paths (and with `-s` mode and ID), sorted.
- [ ] `joat status` lists: staged files, files modified since staging, files deleted since staging, untracked files.
- [ ] Status compares by hashing the working file, not by timestamps (timestamps are a later optimisation).
- [ ] Tests cover each state and an empty repository.

## Icebox (not scheduled)
| ID | Story | Size | Note |
|----|-------|------|------|
| FUT-1 | Git import/export in both directions with an old-to-new ID mapping | L | See ADR 0003 |
| ARCH-1 | Architecture: decide which JoAT parts become separate services (Hub, CI, Deploy, Observe, Shield) and learn the microservice topics needed (service boundaries, APIs, messaging, deployment, observability) | L | Not before the local VCS works; write an ADR first, split into learning stories |
