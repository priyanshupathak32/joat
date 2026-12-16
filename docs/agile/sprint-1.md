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
| M001-B r1 | 3 major (weak dedupe test, CLI untested, no fsync before rename), 7 minor | 3 major + non-canonical size, read-only objects, error context, Windows rename race | zip-bomb limit, streaming large files, `-w` creating `./.joat` without init (fixed by M001-A) | green (store + cmd tests, `-race`) |
| M001-A r1 | 0 blocker, 0 major, 9 minor | atomic claim via `os.Mkdir` + cleanup on partial failure, `.joat`-is-a-file mismatch, arg validation, message/concurrency/file tests, README status | search for repo in parent dirs, `Check` does not validate repo structure, cleanup-on-failure branch untested | green (repo + cmd + store tests, `-race`) |
| M001-C1 r1 | 1 major (Windows `.joat` bypass via trailing dot/space, `JOAT~1`), 10 minor | major + colon ban, strict Read (final newline, no CRLF), path cap, 0644, atomic/replace test, test hygiene, AC text | reserved names, case/NFC duplicates, locking and Windows rename fallback (C2/C3) | green |
| M001-C1 r2 | 0 blocker, 0 major, 8 minor | `joat~<digits>` only, truncation line number, test panic, CRLF-entry test, ADR 0006 updated with the validation rules | atomic write is verified by code reading only (no test can fail on a plain `WriteFile`), hashed 8.3 names, HFS+ zero-width characters | green (index + repo + store + cmd, `-race`) |
| M001-B r2 | 0 blocker, 0 major, 5 minor | rename fallback only accepts a regular file; concurrent-writers test | parent-dir fsync, dedupe does not validate an existing object, leftover `tmp-*` files after a crash, Windows-only rename path untested natively | green (`-race`, incl. concurrent writers) |

## Review
Not held yet (sprint in progress).

## Retro
Not held yet.

## Next action
M001-L2: learner does Tour of Go (Basics, Flow control), then writes `internal/hexid/hexid.go` (`Short`) and a table-driven `hexid_test.go` per the acceptance criteria in `docs/agile/sprint-1.md`, then runs `/joat-loop`. Also restate the 7 defend answers in own words (answer key: `docs/learning/01-git-objects.md`); refs/branches (Pro Git 10.3) still to read.
