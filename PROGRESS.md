# JoAT progress

Single source of truth for "where are we". A new session reads this first. Update it at the end of every session. Private sprint logs and learning notes live in `notes/` (git-ignored, ADR 0007).

## Now
- **Sprint:** 1 (2026-12-14 to 2026-12-20), sprint file `notes/sprints/sprint-1.md`
- **Story:** M001-C3 `joat ls-files` and `joat status` built on branch `story/M001-C3-status` (ADR 0011; critic r3 no blocker/major; eval green on `426e490`; PR open, awaiting learner merge). Merged and awaiting learner defend: M001-B (object store), M001-A (`init`), M001-C1 (index), M001-C2 (`add`, PR #5). Learning stories M001-L1 (Git objects) and M001-L2 (Go basics, `hexid.Short`) still open on the learner's side.
- **Last verified checkpoint:** `scripts/eval.ps1` green (gofmt, vet, build, `go test -race` in Docker) on `426e490`: packages cmd/joat, index, repo, stage, status, store. CLI works: `init`, `add`, `ls-files [-s]`, `status`, `hash-object [-w]`, `cat-file`.
- **CI (PR #7, M001-X1):** the matrix ran green on ubuntu, windows and macos (all 6 packages, `-race`) on the branch merged with C3. This is the first native Windows/macOS run; it covers what the tests exercise, not the untested items below (case mismatch, junction roots, FAT/exFAT identity).
- **Next action:** Learner merges the M001-C3 PR. Then Claude writes the Sprint 1 study guide (M001-G1, ADR 0010, due 2026-12-20) and, if time remains, starts M001-D (trees and commits). Learner, in own time: continue Tour of Go, then M001-L2 (`internal/hexid`), and restate the defend answers (answer keys in `notes/learning/01`-`04`) when ready.

## Done (verified only)
- Repo, public GitHub repo, MIT license, README, CI, critic/fix/eval harness, Docker-on-demand eval.
- M001-B object store (PR #1), M001-A `joat init` (PR #2), M001-C1 index package (PR #4): each merged with eval green and critic r2 free of blockers/majors; minors deferred in the sprint log.
- M001-C2 `joat add` (PR #5): merged with eval green and critic r2 free of blockers/majors.
- M001-C3 `ls-files` and `status`: built, eval green on `426e490`, critic r3 free of blockers/majors (not merged yet).
- ADRs 0001-0011 (0005 blob format, 0006 index format, 0007 private notes, 0008 `add` rules, 0009 Rust where optimal, 0010 sprint study guide, 0011 status rules).
- Not verified: anything the learner can "defend". No learning topic is marked verified. Windows and macOS: the existing tests pass natively in CI (PR #7), but real junctions, FAT/exFAT volumes and case-mismatched paths have no tests yet (M001-F1/F2).

## Blockers
- None. Native `go test` is blocked by Windows Application Control (no bypass attempted); eval runs tests in a `golang:1.27` Docker container (ADR 0004).
- Module path is `github.com/priyanshupathak32/joat`.

## Open questions / deferred
- Learner has not restated any defend answers yet (tutor supplied answer keys; learner is studying Go first).
- `notes/` exists only on this machine: learner should back it up (ADR 0007).
- Deferred from C3 (ADR 0011, backlog M001-F1/F2): Windows case mismatch between typed and on-disk path in `add`; `add` with a project folder reached through a link; an unreadable untracked folder aborts `status`; a file name with a newline can add a fake line to an `add` error; no test for a file replaced by a folder mid-scan.
- Deferred (details in the private sprint log): decompression size limit, streaming large files, parent-dir fsync, tmp-file cleanup, locking between concurrent `add`s, Windows reserved names, case/Unicode duplicate paths, a real-junction test, parent-folder repository discovery.
- Line-ending policy: objects store bytes verbatim (ADR 0005). Git import/export deferred (ADR 0003).
- ARCH-1 (microservice boundaries, icebox): decide only after the local VCS works (modular monolith first).

## Session log (newest first, 5 lines max each)
### 2026-12-17 (session 4)
- Plan change: Rust only where optimal, each component its own ADR (0009; Rust learning starts sprint 2, backlog M002-R1..R3). Sprint-end study guide, a standalone document per sprint (0010; M001-G1 due end of sprint 1).
- Pushed C2 (PR #5, merged by the learner). Built M001-C3 (`ls-files`, `status`, ADR 0011): critic r1 4 major, r2 4 major (3 caused by my own r1 fix, partly reverted), r3 none; eval green on `426e490`.
### 2026-12-16 (session 3)
- Learner studies Go on own time; Claude now writes project code (CLAUDE.md updated). ADR 0005 and 0006 decided with the learner; 0007 (private notes) and 0008 (`add` rules) recorded.
- Built and merged M001-B, M001-A, M001-C1; built M001-C2 (unpushed). Critic found a Windows `.joat` bypass (C1) and a Windows junction bypass (C2), both fixed.
- Eval green on `b630f40`. Answer keys written for notes 02-05; learner defended nothing yet.
### 2026-12-15 (session 2)
- Tutor answered the 7 lesson-1 defend questions (verified in `git-lab`); planned M001-L2. Eval skipped (no Go code).
### 2026-12-14 (session 1)
- Setup (repo, MIT, README, CI, harness, ADR 0001-0004), lesson 1 part 1. Eval skipped (no Go code).
