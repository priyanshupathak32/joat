# JoAT progress

Single source of truth for "where are we". A new session reads this first. Update it at the end of every session. Private sprint logs and learning notes live in `notes/` (git-ignored, ADR 0007).

## Now
- **Sprint 8 (started 2026-12-31): M001-P1 benchmarks (ADR 0035) merged by the learner (#44, `main` `23bbf06`), CI 4 of 4; M001-H1c design (ADR 0036) accepted by the learner and merged (#45, `main` `08e06a8`); M001-H1c1 merged (#46, `main` `fe32f1a`); M001-H1c2 merged (#47, `main` `02bfc34`); M001-H1c3 merged (#48, `main` `8c5da49`), CI 4 of 4; M001-H1c4 in review** on `story/M001-H1c4-undo-on-failure`: a `checkout` or merge without conflicts that fails while running puts everything back by itself, and a test kills real processes. H1c3: `joat merge --abort` also undoes a merge without conflicts that was interrupted; `checkout` and `merge` share `checkout.Change`. H1c2: an interrupted `checkout` is recorded in `.joat/OPERATION` and undone with `joat checkout --abort`; tests stop the checkout before every change and the undo before each of its own. Eval green (Linux container), CI 4 of 4, critic 2 rounds, the last free of blocker and major; no slowdown shown in memory (12 rounds), the cost on a real disk is not measured. H1c1: `checkout` and `merge` refuse before any change if the stored copy of a file they need or would replace is unreadable, and say how to repair it. Eval green (Linux container), critic 2 rounds, the last free of blocker and major; `checkout` with 10 differing files not measurably slower (12 rounds). Result (20 rounds, Linux container): Sprint 7 made `add` with 10,000 staged files about 10% slower, the other `add` cases probably too; no slowdown shown for `status` and `fsck`; most new `checkout` checks run only on Windows and were not measured. Sprint file `notes/sprints/sprint-8.md`.
- **Sprint 7 (2026-12-30 to 2026-12-31, widened at the learner's request): all five stories merged, `main` `0f656a6`; the learner has not read the guide yet, so the sprint is not done (ADR 0010).** Nothing defended. Sprint file `notes/sprints/sprint-7.md`.
  - M001-H1d names that differ only in case (ADR 0030, #38), M001-H1e Windows reserved names (ADR 0031, #39) and M001-H1f size limits on objects (ADR 0032, #40): merged by the learner 2026-12-31 (`main` `4a6b6e1`); CI 4 of 4 on each PR before the merge; last critic round of each free of blocker and major.
  - M001-H1h memory budget for walks and `fsck` (ADR 0033, #41) and M001-H1g characters that Windows forbids (ADR 0034, #42): merged by the learner 2026-12-31; CI 4 of 4 on each PR before the merge; critic 2 rounds each, the last one free of blocker and major.
  - M001-G5 Sprint 7 study guide: written, with a PDF (pages checked), a demo script and its output; not read yet.
- **Sprint 6 (2026-12-28 to 2026-12-30): done:** merged, and the learner said they have read the guide (2026-12-30). Nothing defended. Sprint file `notes/sprints/sprint-6.md`.
  - M001-R1 `joat rm` (ADR 0027): merged (#33, `main` `d07f907`), CI 4 of 4 on the PR.
  - M001-B3 `checkout -b`, `branch -d` (ADR 0028): merged by the learner 2026-12-30 (#34, `main` `30c9d66`); CI 4 of 4 on the PR after a re-run of the macOS job.
  - M001-H1b operation lock (ADR 0029): merged by the learner 2026-12-30 (#35, `main` `364a9b1`); CI 4 of 4 on `bbd636a`, so the lock is tested on Linux, Windows and macOS.
  - CI-1 `actions/checkout@v7` and `actions/setup-go@v7` (Node 24): merged by the learner 2026-12-30 (#36, `main` `ddec96b`); CI 4 of 4.
- **Next action:** the learner merges M001-H1c4 (#49) and the new sprint rules (ADR 0037), reads the short Sprint 7 guide (`notes/study-guides/sprint-7-short.pdf`, 2 pages) and answers B1/B2 and one Sprint 6 defend question; then the Sprint 8 guide (short form), review and retro.
- **Sprint 5 (merged 2026-12-23):** line-level merge (M001-M4a, ADR 0025) and conflicts with `joat merge --abort` (M001-M4b, ADR 0026); PRs #29, #30, #31 merged by the learner. The learner said "do it all": scope, design and code are Claude's. The learner said they have read the Sprint 4 guide; nothing is defended.
- **After that:** Sprint 9, wide (ADR 0037), proposed: close M001 against the depth bar, then packs (M002-P1 to P7) and the choice of the first Rust component (M002-R3); see the backlog. The learner has not confirmed this list yet.
- **Defend debt:** no story is defended. The learner has read the Sprint 5 guide (2026-12-28) and asked Claude to answer the merge questions, so those answers do not count. Open: B1/B2, then Sprint 6 (why `rm` deletes files before writing the index; why `checkout -b` allows uncommitted changes; why `.joat/lock` is never deleted).
- **Sprint:** 4 (planned 2026-12-22; all four stories merged the same day). Sprint file: `notes/sprints/sprint-4.md`. The Sprint 2, 3 and 4 reviews and retros are still not held. Sprint 4 study guide written (`notes/study-guides/sprint-4.md`, 731 lines, with `sprint-4.pdf`, `sprint-4-demo.sh` and its captured output); the learner says they have read it. The PDF layout was checked from a screenshot of its source HTML, not the PDF pages.
- **Sprint 4 (done, merged 2026-12-22):** `joat merge` for the safe cases. Learner decisions: conflicts refuse in v1; a criss-cross merge base is an error; M2 split into M2a and M2b. Merged by the learner: #23 docs, #24 M001-M1 ancestry and merge base (ADR 0022), #25 M001-M2a fast-forward (ADR 0023), #26 M001-M2b three-way merge of whole files (ADR 0024), #27 M001-M3 architecture docs. `main` is at `8cea977`.
- **Earlier stories:** Sprint 3 (merged, `59a553a`): #17 B1 `branch` (ADR 0016), #18 B2 `checkout` (0017), #19 DF1 `diff` (0018), #20 H1a `fsck` (0019), #21 V2 `viz` (0020), #22 M002-R2 Rust hello crate (0021).
- **Last verified checkpoint:** `main` `0f656a6` (2026-12-31): `scripts/eval.ps1` green (Linux container); CI 4 of 4 on the last commit of each of #38 to #42. **Not verified:** anything the learner can defend.
- **Study guides:** `notes/study-guides/sprint-1.md`, `sprint-2.md`, `sprint-3.md` (+ PDFs) are written (ADR 0010). The learner says they have read Sprint 3; the Sprint 1 and 2 guides are not confirmed read. `sprint-4.md` is written (describes `main` `e4fb525`, code identical to `8cea977`) (+ `sprint-4.pdf`), and `sprint-5.md` (+ PDF); the learner says they have read both. `sprint-6.md` is written (describes `main` `ddec96b`) with `sprint-6.pdf` (pages checked), a demo script and its output; the learner says they have read it. `sprint-7.md` is written (describes `main` `0f656a6`) with `sprint-7.pdf`, a demo script and its output; not read yet.
- **What works:** `init`, `add`, `ls-files [-s]`, `status`, `write-tree`, `commit -m`, `log [--oneline] [-n N]` (follows all parents), `branch [name]`, `checkout <branch>`, `merge [-m msg] <branch>` (up to date, fast-forward, three-way; line-level merge of text with conflict markers; refuses other conflicts, dirty state, no or ambiguous merge base), `merge --abort`, `merge-base <a> <b>`, `diff [--staged]`, `fsck`, `viz [--objects] [-n N]`, `hash-object [-w]`, `cat-file`; plus `rust/hello` (toolchain proof only). Since Sprint 6: `rm [--cached] [-r]`, `checkout -b`, `branch -d`, and one writing command at a time. No rename detection, detached HEAD, or diff between commits.
- **Visualization:** `joat viz` prints Mermaid. On 2026-12-23 all diagrams in `docs/architecture.md` and real `viz --objects` output rendered with mermaid-cli (one parse error fixed); not looked at on GitHub itself. Web UI is M006.
- **Next stories (to plan with the learner):** journal for `checkout`, `merge` and `rm` (M001-H1c, to be split first); one `rust-toolchain.toml`; benchmarks for `diff`/`fsck`; M002-R1 (Rust Book, the learner) then M002-R3.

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
- M001-M1 ancestry and merge base, M2a fast-forward, M2b three-way merge of whole files, M3 architecture docs (PRs #24-#27, plus #23 docs): merged 2026-12-22; eval green on `main` `8cea977`; CI 4 of 4 before merge; critic rounds M1 2, M2a 2, M2b 2, last round of each free of blocker/major (M3 is docs only, no critic round); ADRs 0022-0024. Tests added include a 19-case table for the combine rule and integration tests for every conflict kind and refusal.
- M001-R1 `joat rm` (PR #33): merged 2026-12-28; CI 4 of 4 before the merge; critic 2 rounds, last one free of blocker/major; ADR 0027.
- M001-B3 `checkout -b`, `branch -d` (PR #34): merged 2026-12-30; CI 4 of 4 before the merge; critic 2 rounds, the round 2 fixes not re-reviewed; ADR 0028.
- M001-H1b operation lock (PR #35) and CI-1 (PR #36): merged 2026-12-30; CI 4 of 4 before each merge; H1b critic 2 rounds without blocker or major, the round 2 fixes not re-reviewed; ADR 0029. M001-G4 Sprint 6 study guide written (read by the learner).
- M001-H1d, H1e, H1f, H1h and H1g (PRs #38 to #42): merged 2026-12-31; CI 4 of 4 before each merge; the last critic round of each free of blocker and major; ADRs 0030 to 0034. M001-G5 Sprint 7 study guide written (not read).
- Not verified: anything the learner can "defend" (none of the merged stories, including all of Sprints 1 to 4). No learning topic is marked verified. Run natively in CI (Windows and macOS): the whole suite, real junctions, case and Unicode spellings, 8.3 short names. Still only reasoned: FAT/exFAT/network volumes, a FIFO swapped in before open, huge files.

## Blockers
- None. Native `go test` is blocked by Windows Application Control (no bypass attempted); eval runs tests in a `golang:1.27` Docker container (ADR 0004).
- Module path is `github.com/priyanshupathak32/joat`.

## Open questions / deferred
- Learner has not restated any defend answers yet (tutor supplied answer keys; learner is studying Go first).
- `notes/` exists only on this machine: learner should back it up (ADR 0007).
- Deferred (ADR 0008/0011, study guide section 11): an unreadable untracked folder aborts `status`; a traversable-but-unreadable folder keeps the typed spelling in `add`; `os.SameFile` unreliable on volumes with no file IDs; Windows drive aliases (`subst`, `\\?\`) refused as outside; no test for a file replaced by a folder mid-scan; `status` reads files of any size.
- Deferred (details in the private sprint log): streaming large files, parent-dir fsync, tmp-file cleanup, Unicode duplicate paths, parent-folder repository discovery.
- Deferred in Sprint 4 (ADRs 0022-0024): no test counts object reads; line-level merge, rename detection, criss-cross handling, `merge --abort`; a millisecond window between the stale-lock preflight and the branch update; four minor test-strength points from M2b critic round 2 (error-text and time-check cases).
- Line-ending policy: objects store bytes verbatim (ADR 0005). Git import/export deferred (ADR 0003).
- ARCH-1 (microservice boundaries, icebox): decide only after the local VCS works (modular monolith first).

## Session log (newest first, 5 lines max each)
### 2026-12-31 (session 13)
- The learner merged #43 and started Sprint 8 with the benchmarks. Built M001-P1 (ADR 0035): `internal/bench`, `scripts/bench.ps1`, `docs/benchmarks/README.md`.
- Critic round 1 found the first conclusions too strong; the benchmarks got a control without JoAT code and check their own work, and everything was measured again. Nothing defended.
- The learner merged #44. Tried what a crash leaves behind and wrote the design (ADR 0036). Found that `checkout` can destroy the last copy of a file whose stored copy is lost (M001-H1c1).
- The learner merged #45 and accepted ADR 0036. Built M001-H1c1; critic round 1 found three cases that refused without a way out, all fixed.
- The learner merged #46. Built M001-H1c2 (#47): the record and `joat checkout --abort`. Also fixed an old unreliable `status` test (inode reuse) that failed once in CI. The learner merged #47. Built M001-H1c3 (#48), the same undo for merges without conflicts. The learner merged it; built M001-H1c4.
### 2026-12-31 (session 12)
- Finished the review of M001-H1f (#40): critic rounds 2 and 3, no blocker or major. Added tests that `diff` and `merge` refuse a large stored file after its header; an over-large folder is now named in the error; limits added to the README.
- The learner merged #38 to #40 and asked to widen the sprint. Built M001-H1h (#41) and M001-H1g (#42), ADRs 0033 and 0034. Peak heap on hostile 9 MB repositories: walk 1384 to 412 MB, `fsck` 1574 to 99 MB.
- The H1g critic found that `merge --abort` could get stuck on Windows; fixed (one line can only be checked by the Windows CI job). The learner merged #41 and #42; eval green on `main` `0f656a6`.
- Wrote the Sprint 7 guide, PDF and demo; four checks removed on purpose were each caught by a test. Nothing defended.
### 2026-12-30 (session 11)
- Re-ran the macOS job of #34 (it passed); the learner merged #34. Pushed H1b as #35: the lock works on Linux, Windows and macOS.
- H1b critic round 2: 4 minors; fixed (index rename retry on Windows, no unlocked run after a failed check, wider AC5 test), except a tiny `joat init` window documented in ADR 0029.
- CI-1: action versions that run on Node 24 (#36). The learner merged #34, #35 and #36 and closed the sprint.
- Wrote the Sprint 6 guide and PDF; four safety checks removed on purpose were each caught by a test. Eval green on `ddec96b`.
- Started Sprint 7: built M001-H1d, H1e and H1f (PRs #38 to #40, ADRs 0030 to 0032). Critic: 4, 3 and 1 finished rounds; several majors were caused by earlier fixes. The learner has read the Sprint 6 guide.
### 2026-12-28 (session 10)
- The learner read the Sprint 5 guide and asked Claude to answer the merge questions and resume; nothing defended.
- Built R1 `rm` (ADR 0027, merged #33), B3 `checkout -b` and `branch -d` (ADR 0028, PR #34) and H1b operation lock (ADR 0029, not pushed). Without the lock, 8 parallel `add`s kept 1 file of 8.
- Critic found 3 majors, all fixed: `rm --cached` passed for a conflict resolution, `rm` could delete the last readable copy, and a race test passed on broken code. The last fixes of each story were not re-reviewed.
- My mistake: Git Bash rewrote a Docker path and cargo wrote a stray folder into `rust/hello`; removed. Eval green at the end.
### 2026-12-23 (session 9)
- Built M4a and M4b with ADRs 0025-0026. Critic: M4a 3 rounds (two silent wrong-merge bugs fixed), M4b 2 rounds (1 blocker: a half-finished abort could be committed; fixed). Eval green.
- Rendered all architecture diagrams and real `joat viz --objects` output with mermaid-cli (not on GitHub itself); one sequence diagram did not parse and is fixed.
- Limits: a clean line merge can still be wrong (moved or repeated lines, ADR 0025). Nothing defended or read.
### 2026-12-22 (session 8)
- Planned Sprint 4 (learner accepted three recommendations) and built M1, M2a, M2b, M3 as stacked PRs #23-#27 (ADRs 0022-0024); each critic round 1 found 1 major at most (memory retention, stale lock found too late, an empty-result test that was not empty), all fixed.
- The learner merged all five with a pinned script; eval green on `main` `8cea977`. Sprint 4 study guide not yet written; nothing defended or read.
- My mistakes: CRLF from a Python edit script, `merge -m` read as a branch name, a wrong claim that CI skips stacked PRs, a merge script that did not parse (`$n:`).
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
