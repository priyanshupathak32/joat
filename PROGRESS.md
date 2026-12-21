# JoAT progress

Single source of truth for "where are we". A new session reads this first. Update it at the end of every session. Private sprint logs and learning notes live in `notes/` (git-ignored, ADR 0007).

## Now
- **Sprint:** 2 (2026-12-18 to 2026-12-24), sprint file `notes/sprints/sprint-2.md`. All four build stories are merged; the sprint review and retro are not held yet (they need the learner).
- **Story:** Sprint 3 coding was delegated to Claude by the learner (2026-12-21). Four stories are built and pushed as a **stack of PRs, none merged**: #17 M001-B1 `joat branch` (ADR 0016), #18 M001-B2 `joat checkout` (ADR 0017), #19 M001-DF1 `joat diff` (ADR 0018), #20 M001-H1a `joat fsck` (ADR 0019). Each PR is based on the previous one: merge #17, then retarget #18 to `main` and merge, and so on. The Sprint 2 review/retro are still not held.
- **Last verified checkpoint:** top of the stack (`story/M001-H1a-fsck`, PR #20): `scripts/eval.ps1` green (Docker, Linux, runs as root) and the CI matrix green on Linux, Windows and macOS for #17-#20. `main` is still `50ce9ce`. Critic: B1 r1 clean of blocker/major; B2 r1 1 blocker + 4 major (fixed), r2 clean; DF1 r1 4 major, r2 1 major (fixed); H1a r1 2 major (fixed), no r2. Lesson: Docker eval runs as root, so permission-related test bugs only show in CI (a read-only-object test failed on all three CI systems).
- **Study guides:** `notes/study-guides/sprint-1.md` (+ short PDF) and `sprint-2.md` (+ `sprint-2-short.pdf`, demo script and captured output) are written (ADR 0010). The learner has **not read either**; the short PDF layout was not seen rendered.
- **What works:** `init`, `add`, `ls-files [-s]`, `status`, `write-tree`, `commit -m`, `log [--oneline] [-n N]`, `branch [name]`, `checkout <branch>`, `diff [--staged]`, `fsck`, `hash-object [-w]`, `cat-file`. No merge, rm, `checkout -b`, detached HEAD, or diff between commits.
- **Visualization:** Mermaid diagrams in `docs/architecture.md` (merged; rendering on GitHub **not confirmed** by the learner). `joat viz` (M001-V2) is the next visual step; web UI is M006.
- **Next stories:** review and merge the PR stack; then candidates: `joat viz` (M001-V2), Rust hello crate with CI (M002-R2), merge (multiple parents, full-ancestor `log`), the rest of hardening M001-H1 (Windows reserved names, case/Unicode names, `Walk` context, decompression limit), staging deletions (`add` cannot stage one yet).
- **Next action (same in the sprint file and the master plan):** the learner reads `sprint-2.md` (or `sprint-2-short.pdf`) and the Sprint 1 guide and answers section 14 in their own words; then the defend step for the seven merged stories (suggest D1, D2, D3, E first); then writes `hexid.Short` (M001-L2, hints only); then the Sprint 1 and Sprint 2 reviews and retros and Sprint 3 planning. The learner also checks the Mermaid diagrams on GitHub and backs up `notes/`.

## Done (verified only)
- Repo, public GitHub repo, MIT license, README, CI, critic/fix/eval harness, Docker-on-demand eval.
- M001-B object store (PR #1), M001-A `joat init` (PR #2), M001-C1 index package (PR #4): each merged with eval green and critic r2 free of blockers/majors; minors deferred in the sprint log.
- M001-C2 `joat add` (PR #5): merged with eval green and critic r2 free of blockers/majors.
- M001-C3 `ls-files` and `status` (PR #6) and M001-X1 CI matrix on three OSes (PR #7): merged, green.
- M001-F1/F2 `add` hardening: built, eval and three-OS CI green on `a7c273d`, critic r3 free of blockers/majors (PR #8, merged).
- M001-G1/G2 study guides for Sprints 1 and 2: written (not yet read by the learner).
- ADRs 0001-0015 (0012 platform roadmap and depth bar, 0013 tree format, 0014 commit objects/refs/HEAD, 0015 `joat log`; 0011 amended for `status` vs the last commit).
- M001-V1 diagrams (PR #10), M001-D1 trees (PR #11), M001-D2 commits (PR #12), M001-D3 status vs last commit (PR #13), M001-E log (PR #16; ADR PR #15, progress PR #14): all merged; eval and three-OS CI green; critic rounds D1 3, D2 4, D3 2, E 2, last round of each free of blocker/major.
- Not verified: anything the learner can "defend" (none of the seven merged stories, including D1, D2, D3 and E). No learning topic is marked verified. Run natively in CI (Windows and macOS): the whole suite, real junctions, case and Unicode spellings, 8.3 short names. Still only reasoned: FAT/exFAT/network volumes, a FIFO swapped in before open, concurrent `add`s, huge files.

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
### 2026-12-21 (session 6)
- Learner said "you complete the coding part". Built B1 branch, B2 checkout, DF1 diff (with `internal/diff`), H1a fsck (with `store.List`); ADRs 0016-0019; PRs #17-#20 stacked, none merged (merge is denied to Claude).
- Critic found real safety issues in B2 (a relative root left half-switched trees) and DF1 (read through a parent link; Windows file identity); all fixed. CI caught a test bug that Docker (root) hid.
- Not done: Sprint 3 study guide (ADR 0010), learner reading and defending anything, Sprint 2 review and retro.
### 2026-12-18 (session 5)
- Answered "no visualization": diagrams now (`docs/architecture.md`), `joat viz` later. Roadmap ADR 0012. Built and merged D1 trees (ADR 0013), D2 commits with locked branch update (ADR 0014), D3 `status` vs last commit (ADR 0011 amendment), E `log` (ADR 0015); PRs #9-#16 merged by the learner via pinned merge blocks.
- Critic rounds: D1 3, D2 4 (a fourth approved by the learner), D3 2, E 2. Notable: my D2 normalisation fix was itself quadratic; D3 memory cap counted entries not bytes; E broken-pipe test must use a real OS pipe. CI found two Windows-only test problems (folder mtimes, escape char in a file name); macOS jobs twice cancelled for lack of a runner.
- Wrote the Sprint 2 study guide (full, short PDF, demo output). Learner decisions: weekly hours not a constraint, Rust timing is the tutor's call (hello crate in Sprint 3).
- Eval green on `main` `50ce9ce`. Nothing defended by the learner yet.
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
