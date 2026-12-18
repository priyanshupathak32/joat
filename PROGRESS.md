# JoAT progress

Single source of truth for "where are we". A new session reads this first. Update it at the end of every session. Private sprint logs and learning notes live in `notes/` (git-ignored, ADR 0007).

## Now
- **Sprint:** 1 (2026-12-14 to 2026-12-20), sprint file `notes/sprints/sprint-1.md`
- **Story:** none in progress; Sprint 1 build work is complete. Last: M001-F1/F2 `add` hardening (PR #8, **merged**, `bddd8b4`): `add` stages the on-disk spelling of a path (case, Unicode form, 8.3 names), supports a symlinked project folder, shares `repo.ResolveRoot` with `status`, new `textsafe` package. Critic r1 3 major, r2 1 major, r3 none; CI green on Ubuntu, Windows and macOS (run 50000385610) and eval green on `a7c273d`. Merged and awaiting learner defend: M001-B (object store), M001-A (`init`), M001-C1 (index), M001-C2 (`add`, PR #5), M001-C3 (`ls-files`/`status`, PR #6). Learning stories M001-L1 (Git objects) and M001-L2 (Go basics, `hexid.Short`) still open on the learner's side.
- **Last verified checkpoint:** `bddd8b4` (main; code identical to `a7c273d`, eval re-run green 2026-12-17): `scripts/eval.ps1` green (gofmt, vet, build, `go test -race` in Docker; packages cmd/joat, index, repo, stage, status, store, textsafe) and the CI matrix green natively on Linux, Windows and macOS. CLI works: `init`, `add`, `ls-files [-s]`, `status`, `hash-object [-w]`, `cat-file` (a captured session is in the study guide).
- **Study guide:** `notes/study-guides/sprint-1.md` written (ADR 0010, story M001-G1); the learner has **not read it yet** (sprint review pending).
- **Visualization:** none in the product yet (web UI is M006). Mermaid diagrams written in `docs/architecture.md` (M001-V1, branch `docs/visual-architecture`, stacked on the ADR 0012 branch, docs only, not rendered locally, check on GitHub). `joat viz` planned as M001-V2 after M001-D. Draft Sprint 1 review and draft Sprint 2 plan (`notes/sprints/sprint-2.md`, goal: first commit) written; learner has not approved.
- **PR #10** (diagrams) open, stacked on #9. **M001-D1 (trees) built** on `story/M001-D1-trees` (stacked on `docs/ADR-0013-tree-format` and `docs/visual-architecture`, nothing pushed yet): ADR 0013 accepted by the learner, new `internal/tree` package, kind-aware `store`, `joat write-tree`, `cat-file` lists trees. Critic r1 1 major, r2 2 major, r3 none; eval green (8 packages, `-race`) on the last commit. Deferred gaps are listed in ADR 0013 (child kind unchecked, Unicode/case duplicates, HFS+, reserved names). Not run on CI yet. Learner has not defended it. Sprint 2 decisions: hours not a constraint, Rust hello crate in Sprint 3, D1/D2 split approved.
- **M001-D2 (commits) built** on `story/M001-D2-commits` (stacked on D1 and the ADR 0014 branch; **not pushed**): ADR 0014 accepted; new `internal/commit` and `internal/refs`, `store.KindOf`, `joat commit -m`, `cat-file` shows commits, `init` writes HEAD. Critic r1 0 major 11 minor, r2 1 major (normalisation not idempotent), r3 1 major (my fix was quadratic) and 3 minor; all fixed and eval green (10 packages, `-race`), but **no fourth critic round was run** (cap is 3; learner to decide). Not run on CI yet (Windows rename/lock behaviour and the real-process test are the things to watch). PR #11 (D1): macOS passed, others pending when last checked. Learner has not defended D1 or D2.
- **M001-D3 (status vs last commit) built** on `story/M001-D3-status` (stacked on D2 and the ADR 0011 amendment branch; not pushed): `tree.Flatten`, `commit.ReadTip` shared with `commit.Do`, `status` shows To be committed / Not staged / Untracked with a branch header; corrupt history is an error. Eval green; critic 2 rounds done (r1 2 major, r2 none), fixes in.
- **Next stories:** M001-E (`log`), then Sprint 2 review; Sprint 3 starts the Rust hello crate.
- **Next action:** Learner merges PR #9 (ADR 0012 roadmap), reads the Sprint 1 study guide (full or sprint-1-short.pdf) and does its self-check; then Sprint 1 review, retro and Sprint 2 planning (M001-D trees and commits, split first; M001-L2 hexid; Rust track M002-R1..R3). Learner decides: Rust timing (Sprint 2 all Go with Rust reading, or hello crate in week 1) and weekly hours. Learner backs up notes/.

## Done (verified only)
- Repo, public GitHub repo, MIT license, README, CI, critic/fix/eval harness, Docker-on-demand eval.
- M001-B object store (PR #1), M001-A `joat init` (PR #2), M001-C1 index package (PR #4): each merged with eval green and critic r2 free of blockers/majors; minors deferred in the sprint log.
- M001-C2 `joat add` (PR #5): merged with eval green and critic r2 free of blockers/majors.
- M001-C3 `ls-files` and `status` (PR #6) and M001-X1 CI matrix on three OSes (PR #7): merged, green.
- M001-F1/F2 `add` hardening: built, eval and three-OS CI green on `a7c273d`, critic r3 free of blockers/majors (PR #8, merged).
- M001-G1 Sprint 1 study guide: written (not yet read by the learner).
- ADRs 0001-0012 (0012 platform roadmap and depth bar, 0005 blob format, 0006 index format, 0007 private notes, 0008 `add` rules (amended), 0009 Rust where optimal, 0010 sprint study guide, 0011 status rules).
- ADR 0012 (platform roadmap M001-M009, build vs integrate, depth bar, 1.5-2 year horizon, no timeline pressure): written, PR #9 open awaiting learner merge. Planning only; nothing beyond M001 is built.
- Not verified: anything the learner can "defend". No learning topic is marked verified. Run natively in CI (Windows and macOS): the whole suite, real junctions, case and Unicode spellings, 8.3 short names. Still only reasoned: FAT/exFAT/network volumes, a FIFO swapped in before open, concurrent `add`s, huge files.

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
### 2026-12-18 (session 5, later)
- Built M001-D2 (ADR 0014 accepted): commit objects, lock-protected branch update, `joat commit`. Three critic rounds found two majors in message normalisation (not idempotent, then quadratic); lessons: validate with an exhaustive property test, and bound work on untrusted input before normalising it.
### 2026-12-18 (session 5)
- Built M001-D1 (ADR 0013 accepted, trees, `write-tree`): 3 critic rounds, eval green. Two bugs worth remembering: printf `\0` followed by digits is an octal escape (wrong test vectors; use `\x00`), and a 255-byte name cap would have rejected legal NTFS names.
- Learner asked how to get visualization. Agreed: diagrams now, `joat viz` after commits exist, web UI stays M006.
- Wrote `docs/architecture.md` (7 Mermaid diagrams, built vs planned labelled), README link, backlog M001-V1/V2. Drafted Sprint 1 review and Sprint 2 plan (private). Docs only, eval not run.
### 2026-12-17 (session 4, later)
- PR #8 merged. Made a 5-page short study guide PDF (`notes/study-guides/sprint-1-short.pdf`). Learner and Claude shaped the long-term plan: ADR 0012 (PR #9) with phases M001-M009 (pull requests, CI, UI, security gates, observability, artifacts/deploy), build-vs-integrate rule, Redis/Valkey placement, depth bar. Horizon 1.5-2 years, no timeline pressure, resume only when finished.
- Eval green on `bddd8b4`. Decisions open: Rust timing, weekly hours.
### 2026-12-17 (session 4)
- Built and merged C3 (PR #6, ADR 0011) and the CI matrix (PR #7: Windows/macOS native runs green). Built the `add` hardening batch (PR #8): case/Unicode/8.3 spelling, linked project folder, `textsafe`, quoted errors; the real runners caught a `/var` vs `/private/var` and `RUNNER~1` bug Linux could not. Wrote the Sprint 1 study guide (`notes/study-guides/sprint-1.md`, plus a 5-page `sprint-1-short.pdf`). PR #8 merged by the learner. EOD eval green on `bddd8b4`.
- Plan change: Rust only where optimal, each component its own ADR (0009; Rust learning starts sprint 2, backlog M002-R1..R3). Sprint-end study guide, a standalone document per sprint (0010; M001-G1 due end of sprint 1).
- Critic: C3 r1 4 major, r2 4 major (3 caused by my own r1 fix), r3 none; hardening r1 3 major, r2 1 major, r3 none. Eval and CI green on `a7c273d`.
### 2026-12-16 (session 3)
- Learner studies Go on own time; Claude now writes project code (CLAUDE.md updated). ADR 0005 and 0006 decided with the learner; 0007 (private notes) and 0008 (`add` rules) recorded.
- Built and merged M001-B, M001-A, M001-C1; built M001-C2 (unpushed). Critic found a Windows `.joat` bypass (C1) and a Windows junction bypass (C2), both fixed.
- Eval green on `b630f40`. Answer keys written for notes 02-05; learner defended nothing yet.
### 2026-12-15 (session 2)
- Tutor answered the 7 lesson-1 defend questions (verified in `git-lab`); planned M001-L2. Eval skipped (no Go code).
### 2026-12-14 (session 1)
- Setup (repo, MIT, README, CI, harness, ADR 0001-0004), lesson 1 part 1. Eval skipped (no Go code).
