# JoAT progress

Single source of truth for "where are we". A new session reads this first. Update it at the end of every session. Private sprint logs and learning notes live in `notes/` (git-ignored, ADR 0007).

## Now
- **Sprint 6 (started 2026-12-28):** M001-R1 `joat rm [--cached] [-r]` (ADR 0027) is merged (#33, `main` `d07f907`): CI 4 of 4 on the PR, critic 2 rounds. M001-B3 `checkout -b` and `branch -d` (ADR 0028) is in PR #34 (open; Linux, Windows and Rust CI green, macOS waiting for a runner when last checked). M001-H1b operation lock (ADR 0029) is built on `story/M001-H1b-operation-lock`, stacked on B3: Go and Rust checks green in Docker, critic 1 round, no blocker/major. **H1b is not pushed;** its Windows and macOS code has never been run. Sprint file: `notes/sprints/sprint-6.md`.
- **Next action:** the learner merges #34 once CI is green; then push H1b, open its PR and check the lock on Windows and macOS. Small CI chore: `actions/checkout@v4` and `setup-go@v5` target a deprecated Node version. Then plan the next story (candidates under "Next stories"). The Sprint 6 study guide is due at sprint end.
- **Sprint 5 (merged 2026-12-23):** line-level merge (M001-M4a, ADR 0025) and conflicts with `joat merge --abort` (M001-M4b, ADR 0026); PRs #29, #30, #31 merged by the learner. The learner said "do it all": scope, design and code are Claude's. The learner said they have read the Sprint 4 guide; nothing is defended.
- **Defend debt:** the learner says they have read the Sprint 5 guide (2026-12-28). They asked Claude to answer the merge questions (merge base, fast-forward, branch moves last) and to resume work, so no story is defended. B1/B2 questions are still open. PR #32 (Sprint 5 close) is merged.
- **Sprint:** 4 (planned 2026-12-22; all four stories merged the same day). Sprint file: `notes/sprints/sprint-4.md`. The Sprint 2, 3 and 4 reviews and retros are still not held. Sprint 4 study guide written (`notes/study-guides/sprint-4.md`, 731 lines, with `sprint-4.pdf`, `sprint-4-demo.sh` and its captured output); the learner has not read it. The PDF layout was checked from a screenshot of its source HTML, not the PDF pages.
- **Sprint 4 (done, merged 2026-12-22):** `joat merge` for the safe cases. Learner decisions: conflicts refuse in v1; a criss-cross merge base is an error; M2 split into M2a and M2b. Merged by the learner: #23 docs, #24 M001-M1 ancestry and merge base (ADR 0022), #25 M001-M2a fast-forward (ADR 0023), #26 M001-M2b three-way merge of whole files (ADR 0024), #27 M001-M3 architecture docs. `main` is at `8cea977`.
- **Earlier stories:** Sprint 3 (merged, `59a553a`): #17 B1 `branch` (ADR 0016), #18 B2 `checkout` (0017), #19 DF1 `diff` (0018), #20 H1a `fsck` (0019), #21 V2 `viz` (0020), #22 M002-R2 Rust hello crate (0021).
- **Last verified checkpoint:** `main` `3f11b07` (merge of #31, 2026-12-23): `scripts/eval.ps1` green on it. CI was 4 of 4 on #29-#31 before the merges. **Not verified:** anything the learner can defend; CI on the merge commits. (The `main` run after #32 is red only because GitHub had no macOS runner free; its other jobs passed.)
- **Study guides:** `notes/study-guides/sprint-1.md`, `sprint-2.md`, `sprint-3.md` (+ PDFs) are written (ADR 0010). The learner says they have read Sprint 3; the Sprint 1 and 2 guides are not confirmed read. `sprint-4.md` is written (describes `main` `e4fb525`, code identical to `8cea977`) (+ `sprint-4.pdf`); not read yet.
- **What works:** `init`, `add`, `ls-files [-s]`, `status`, `write-tree`, `commit -m`, `log [--oneline] [-n N]` (follows all parents), `branch [name]`, `checkout <branch>`, `merge [-m msg] <branch>` (up to date, fast-forward, three-way; line-level merge of text with conflict markers; refuses other conflicts, dirty state, no or ambiguous merge base), `merge --abort`, `merge-base <a> <b>`, `diff [--staged]`, `fsck`, `viz [--objects] [-n N]`, `hash-object [-w]`, `cat-file`; plus `rust/hello` (toolchain proof only). Since Sprint 6: `rm [--cached] [-r]`; on unmerged branches: `checkout -b`, `branch -d`, and one writing command at a time. No rename detection, detached HEAD, or diff between commits.
- **Visualization:** `joat viz` prints Mermaid. On 2026-12-23 all diagrams in `docs/architecture.md` and real `viz --objects` output rendered with mermaid-cli (one parse error fixed); not looked at on GitHub itself. Web UI is M006.
- **Next stories (to plan with the learner as Sprint 5):** line-level three-way merge with conflict markers (builds on `internal/diff`); `merge --abort`; rest of hardening M001-H1 (Windows reserved names, case-colliding names, decompressed-size cap, journal for `checkout` and `merge`, read caps in `viz`); one `rust-toolchain.toml`; benchmarks for `diff`/`fsck`; M002-R1 (Rust Book, the learner) then M002-R3.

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
- Not verified: anything the learner can "defend" (none of the merged stories, including all of Sprints 1 to 4). No learning topic is marked verified. Run natively in CI (Windows and macOS): the whole suite, real junctions, case and Unicode spellings, 8.3 short names. Still only reasoned: FAT/exFAT/network volumes, a FIFO swapped in before open, concurrent `add`s, huge files.

## Blockers
- None. Native `go test` is blocked by Windows Application Control (no bypass attempted); eval runs tests in a `golang:1.27` Docker container (ADR 0004).
- Module path is `github.com/priyanshupathak32/joat`.

## Open questions / deferred
- Learner has not restated any defend answers yet (tutor supplied answer keys; learner is studying Go first).
- `notes/` exists only on this machine: learner should back it up (ADR 0007).
- Deferred (ADR 0008/0011, study guide section 11): an unreadable untracked folder aborts `status`; a traversable-but-unreadable folder keeps the typed spelling in `add`; `os.SameFile` unreliable on volumes with no file IDs; Windows drive aliases (`subst`, `\\?\`) refused as outside; no test for a file replaced by a folder mid-scan; no locking; no size limits.
- Deferred (details in the private sprint log): decompression size limit, streaming large files, parent-dir fsync, tmp-file cleanup, locking between concurrent `add`s, Windows reserved names, case/Unicode duplicate paths, parent-folder repository discovery.
- Deferred in Sprint 4 (ADRs 0022-0024): inflated-size cap in `store.ReadObject`; case-colliding names (`README` vs `readme`) give a misleading error on Windows and macOS; no test counts object reads; line-level merge, rename detection, criss-cross handling, `merge --abort`; a millisecond window between the stale-lock preflight and the branch update; four minor test-strength points from M2b critic round 2 (error-text and time-check cases).
- Line-ending policy: objects store bytes verbatim (ADR 0005). Git import/export deferred (ADR 0003).
- ARCH-1 (microservice boundaries, icebox): decide only after the local VCS works (modular monolith first).

## Session log (newest first, 5 lines max each)
### 2026-12-28 (session 10)
- Learner read the Sprint 5 guide and asked Claude to answer the three merge defend questions and resume; answers given, nothing defended.
- Built M001-R1 `joat rm` (ADR 0027). It also lets a merge conflict be resolved by deleting the file (gap in ADR 0026).
- Critic r1: 2 major (`--cached` passed for a conflict resolution; could delete the last readable copy), 5 minor, all fixed; r2: 2 minor test gaps, fixed. Eval green; merged by the learner (#33).
- Built M001-B3 `checkout -b` and `branch -d` (ADR 0028); critic r1: 8 minor; r2: 1 major (a race test that passed on broken code, replaced by a deterministic one), 3 minor; all fixed or documented. PR #34.
- Built M001-H1b operation lock (ADR 0029): without it, 8 parallel `add`s kept 1 file of 8. Critic r1: 7 minor, fixed or documented.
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
