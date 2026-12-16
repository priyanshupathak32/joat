# Sprint 1 (2026-12-14 to 2026-12-20)

**Goal:** finish project setup and understand Git's object model well enough to design JoAT's own.

## Stories
### M001-0 Setup (done)
- [x] Go installed (1.27.4), `go.mod` created. Evidence: `go version`, `go.mod`.
- [x] `git init`, `.gitignore`, first commit. Evidence: `git log`.
- [x] Public GitHub repo with README, MIT license and CI. Evidence: CI green on `7f5d070`.
- [x] `scripts/eval.ps1` goes green on passing code and red on a bug (checked on a throwaway package, since deleted).

### M001-L1 Learn: Git objects (in progress)
- [x] Blob storage explained and reproduced by hand (hash, header, zlib, path).
- [x] Trees and commits explored in `git-lab` (tutor ran it: tree/commit contents, dedupe, 4 new objects on a one-file change).
- [ ] Learner answers the blob and study questions in their own words (not yet attempted).

### M001-L2 Learn: Go basics + first tested program (todo)
Acceptance criteria:
- [ ] Tour of Go Basics and Flow control done (log in a learning note).
- [ ] `internal/hexid/hexid.go` has `func Short(id string, n int) string` returning the first n chars of id, or all of id if shorter, and "" if n <= 0.
- [ ] `internal/hexid/hexid_test.go` is a table-driven test covering: normal, n longer than id, n == 0, negative n, empty id.
- [ ] `scripts/eval.ps1` green; `/joat-loop` critic has no blockers.
- [ ] Learner can explain: package vs module, why tests live in `_test.go`, what a table-driven test buys.

## Loop log (critic -> fix -> eval)
| Round | Critic findings | Fixed | Deferred | Eval |
|-------|-----------------|-------|----------|------|
| - | not run: no Go code yet | - | - | skipped (no .go files) |

## Review
Not held yet (sprint in progress).

## Retro
Not held yet.

## Next action
M001-L2: learner does Tour of Go (Basics, Flow control), then writes `internal/hexid/hexid.go` (`Short`) and a table-driven `hexid_test.go` per the acceptance criteria in `docs/agile/sprint-1.md`, then runs `/joat-loop`. Also restate the 7 defend answers in own words (answer key: `docs/learning/01-git-objects.md`); refs/branches (Pro Git 10.3) still to read.
