# JoAT progress

Single source of truth for "where are we". A new session reads this first. Update it at the end of every session. Private sprint logs and learning notes live in `notes/` (git-ignored, ADR 0007).

## Now
- **Sprint:** 3 (started 2026-12-21, early, because the coding was delegated; the Sprint 2 review and retro are still not held). Sprint file: `notes/sprints/sprint-2.md` (it has a "Sprint 3" section; there is no separate `sprint-3.md`).
- **Sprint 4 (planned and accepted 2026-12-22, `notes/sprints/sprint-4.md`):** goal `joat merge` for safe cases. Decisions (learner accepted): conflicts refuse in v1; criss-cross merge base is an error; M2 split into M2a (fast-forward) then M2b (three-way). Stories M001-M1, M2a, M2b, M3. Learner track: defend step (B1/B2 questions asked, unanswered), `hexid.Short`, Mermaid render check, retros.
- **Story (Sprint 3 note):** none in progress. Sprint 3 coding was delegated to Claude by the learner and is merged: #17 M001-B1 `joat branch` (ADR 0016), #18 M001-B2 `joat checkout` (0017), #19 M001-DF1 `joat diff` (0018), #20 M001-H1a `joat fsck` (0019), #21 M001-V2 `joat viz` (0020), #22 M002-R2 Rust hello crate with eval and CI (0021). `main` is at `59a553a`.
- **Last verified checkpoint:** `main` `59a553a` (merge of #22, 2026-12-21): `scripts/eval.ps1` green (gofmt, vet, build, `go test -race` in Docker, cargo fmt/clippy/build/test in Docker `rust:1.100`); CI was green on #17-#22 before merge (Go on Linux, Windows, macOS; Rust on Linux), CI on the merge commits themselves not re-checked. The rust CI job was seen red once on a deliberate formatting error. **Not verified:** `joat viz` output in a real Mermaid renderer; a clippy or test failure in the Rust gate; the native-cargo path of eval; anything the learner can defend. Lesson: Docker eval runs as root, so permission tests only fail in CI.
- **Study guides:** `notes/study-guides/sprint-1.md`, `sprint-2.md` (+ short PDFs) and now `sprint-3.md` + `sprint-3.pdf` (+ demo script and captured output) are written (ADR 0010). The learner has **not read any of them**. The Sprint 3 PDF was checked on page 1 only (screenshot); the Sprint 2 short PDF layout was never seen.
- **What works:** `init`, `add`, `ls-files [-s]`, `status`, `write-tree`, `commit -m`, `log [--oneline] [-n N]`, `branch [name]`, `checkout <branch>`, `diff [--staged]`, `fsck`, `viz [--objects] [-n N]`, `hash-object [-w]`, `cat-file`; plus `rust/hello` (toolchain proof only). No merge, `rm` (a deletion cannot be staged), `checkout -b`, detached HEAD, or diff between commits.
- **Visualization:** `joat viz` prints Mermaid (merged, string-tested only); `docs/architecture.md` diagrams are **not updated for Sprint 3** and their GitHub rendering is not confirmed by the learner; web UI is M006.
- **Next stories (to plan with the learner as Sprint 4):** merge (multi-parent commits, common ancestor, three-way merge, full-graph `log`); rest of hardening M001-H1 (Windows reserved names, case-colliding names, decompressed-size cap, lock or journal for `checkout`, read caps in `viz`); `joat rm` / staging deletions, `checkout -b`, `branch -d`; update `docs/architecture.md`; one `rust-toolchain.toml` for the pinned Rust version; benchmarks for `diff`/`fsck`; M002-R1 (Rust Book, the learner) then M002-R3.
- **Next action (same in the sprint file and the master plan):** The learner reads the Sprint 3 study guide (`notes/study-guides/sprint-3.md` or `sprint-3.pdf`) and, if not yet done, the Sprint 1 and 2 guides, and answers section 14 in their own words; then the defend step for every merged story that has none (suggest Sprint 2 D1, D2, D3, E first, then Sprint 3 B2 checkout, DF1 diff, H1a fsck, V2 viz); renders a `joat viz` diagram in a real Mermaid viewer (exercise 5) and checks the architecture diagrams on GitHub; writes `hexid.Short` (M001-L2, hints only); holds the Sprint 1, 2 and 3 reviews and retros and plans Sprint 4; backs up `notes/`.

## Done (verified only)
- Repo, public GitHub repo, MIT license, README, CI, critic/fix/eval harness, Docker-on-demand eval.
- M001-B object store (PR #1), M001-A `joat init` (PR #2), M001-C1 index package (PR #4): each merged with eval green and critic r2 free of blockers/majors; minors deferred in the sprint log.
- M001-C2 `joat add` (PR #5): merged with eval green and critic r2 free of blockers/majors.
- M001-C3 `ls-files` and `status` (PR #6) and M001-X1 CI matrix on three OSes (PR #7): merged, green.
- M001-F1/F2 `add` hardening: built, eval and three-OS CI green on `a7c273d`, critic r3 free of blockers/majors (PR #8, merged).
- M001-G1/G2 study guides for Sprints 1 and 2: written (not yet read by the learner).
- ADRs 0001-0015 (0012 platform roadmap and depth bar, 0013 tree format, 0014 commit objects/refs/HEAD, 0015 `joat log`; 0011 amended for `status` vs the last commit).
- M001-V1 diagrams (PR #10), M001-D1 trees (PR #11), M001-D2 commits (PR #12), M001-D3 status vs last commit (PR #13), M001-E log (PR #16; ADR PR #15, progress PR #14): all merged; eval and three-OS CI green; critic rounds D1 3, D2 4, D3 2, E 2, last round of each free of blocker/major.
- M001-B1 branch, B2 checkout, DF1 diff, H1a fsck, V2 viz (PRs #17-#21) and M002-R2 Rust hello crate (#22): merged; eval green on `main` `59a553a`; critic rounds B1 1, B2 2, DF1 2, H1a 1, V2 2, R2 1, each last round free of blocker/major (H1a, R2 and B1 had no round 2); ADRs 0016-0021. M001-G3 Sprint 3 study guide written (not read).
- Not verified: anything the learner can "defend" (none of the merged stories, including all of Sprints 1 to 3). No learning topic is marked verified. Run natively in CI (Windows and macOS): the whole suite, real junctions, case and Unicode spellings, 8.3 short names. Still only reasoned: FAT/exFAT/network volumes, a FIFO swapped in before open, concurrent `add`s, huge files.

## Blockers
- None. Native `go test` is blocked by Windows Application Control (no bypass attempted); eval runs tests in a `golang:1.27` Docker container (ADR 0004).
- Module path is `github.com/priyanshupathak32/joat`.

## Open questions / deferred
- Learner has not restated any defend answers yet (tutor supplied answer keys; learner is studying Go first).
- `notes/` exists only on this machine: learner should back it up (ADR 0007).
- Deferred (ADR 0008/0011, study guide section 11): an unreadable untracked folder aborts `status`; a traversable-but-unreadable folder keeps the typed spelling in `add`; `os.SameFile` unreliable on volumes with no file IDs; Windows drive aliases (`subst`, `\\?\`) refused as outside; no test for a file replaced by a folder mid-scan; no locking; no size limits.
- Deferred (details in the private sprint log): decompression size limit, streaming large files, parent-dir fsync, tmp-file cleanup, locking between concurrent `add`s, Windows reserved names, case/Unicode duplicate paths, parent-folder repository discovery.
- Line-ending policy: objects store bytes verbatim (ADR 0005). Git import/export deferred (ADR 0003).
- ARCH-1 (microservice boundaries, icebox): decide only after the local VCS works (modular monolith first).

## Session log (newest first, 5 lines max each)
### 2026-12-21 (session 7, same day, later)
- Merged by the learner: #17-#20 earlier, then #21 and #22. Built V2 `viz` (ADR 0020; critic r1 4 major, r2 1 major) and M002-R2 Rust crate (ADR 0021; r1 2 major, incl. a toolchain that was frozen not floating). Docker eval runs cargo; CI has a rust job, seen red once on purpose.
- Wrote the Sprint 3 study guide (`sprint-3.md`, `sprint-3.pdf`, demo). Eval green on `main` `59a553a`. Nothing defended or read by the learner. Mistakes recorded in the guide: a wrong "newest at top" ADR claim, a truncated file from my own edit script, limits invented instead of taken from Mermaid.
### 2026-12-21 (session 6)
- Learner said "you complete the coding part". Built B1 branch, B2 checkout, DF1 diff (with `internal/diff`), H1a fsck (with `store.List`); ADRs 0016-0019; PRs #17-#20 stacked, none merged (merge is denied to Claude).
- Critic found real safety issues in B2 (a relative root left half-switched trees) and DF1 (read through a parent link; Windows file identity); all fixed. CI caught a test bug that Docker (root) hid.
- Not done: Sprint 3 study guide (ADR 0010), learner reading and defending anything, Sprint 2 review and retro.
### 2026-12-18 (session 5)
- Answered "no visualization": diagrams now (`docs/architecture.md`), `joat viz` later. Roadmap ADR 0012. Built and merged D1 trees (ADR 0013), D2 commits with locked branch update (ADR 0014), D3 `status` vs last commit (ADR 0011 amendment), E `log` (ADR 0015); PRs #9-#16 merged by the learner via pinned merge blocks.
- Critic rounds: D1 3, D2 4 (a fourth approved by the learner), D3 2, E 2. Notable: my D2 normalisation fix was itself quadratic; D3 memory cap counted entries not bytes; E broken-pipe test must use a real OS pipe. CI found two Windows-only test problems (folder mtimes, escape char in a file name); macOS jobs twice cancelled for lack of a runner.
- Wrote the Sprint 2 study guide (full, short PDF, demo output). Learner decisions: weekly hours not a constraint, Rust timing is the tutor's call (hello crate in Sprint 3).
- Eval green on `main` `50ce9ce`. Nothing defended by the learner yet.
### 2026-12-14 to 2026-12-17 (sessions 1-4, summarised)
- Setup (repo, MIT, README, CI, harness, ADRs 0001-0004), lesson 1; ADRs 0005-0011; built and merged store, init, index, add, ls-files, status, the three-OS CI matrix and the `add` hardening batch (PRs #1-#8); ADR 0009 (Rust where optimal), ADR 0010 (study guides), ADR 0012 (platform roadmap, depth bar); Sprint 1 guide and short PDF. Details: ADRs and the Sprint 1 guide.
