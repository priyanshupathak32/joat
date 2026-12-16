# JoAT progress

Single source of truth for "where are we". A new session reads this first. Update it at the end of every session.

## Now
- **Sprint:** 1 (2026-12-14 to 2026-12-20), see `docs/agile/sprint-1.md`
- **Story:** M001-B merged (PR #1) and M001-A merged (PR #2), both awaiting learner defend (notes 02, 03); M001-C1 index package built (PR open; awaiting defend, note 04), C2 and C3 todo, ADR 0006 accepted; M001-L1 learn Git objects (tutor part done, learner restatement pending); M001-L2 learn Go basics (planned, AC written)
- **Last verified checkpoint:** blob, tree and commit behaviour reproduced in `git-lab` by the tutor (dedupe, 4 new objects on a one-file change); repo public with CI green; eval skipped (no Go code yet)
- **Next action:** merge PR #3, answer the defend questions in `docs/learning/02-object-store-in-go.md` and `03-init-and-packages-in-go.md`, then M001-C2 (`joat add`) once the C1 PR is merged. In parallel (own time): M001-L2: learner does Tour of Go (Basics, Flow control), then writes `internal/hexid/hexid.go` (`Short`) and a table-driven `hexid_test.go` per the acceptance criteria in `docs/agile/sprint-1.md`, then runs `/joat-loop`. Also restate the 7 defend answers in own words (answer key: `docs/learning/01-git-objects.md`); refs/branches (Pro Git 10.3) still to read.

## Done (verified only)
- Repo, public GitHub repo, MIT license, README, CI (green on `7f5d070`).
- Critic/fix/eval harness, `joat-eod` skill, `scripts/eval.ps1` (green and red cases checked).
- Go 1.27.4 installed, `go.mod` created.
- Learning (tutor-demonstrated, not yet defended by learner): trees, commits, branch-as-pointer, object counts (answer key in learning note).
- Learning: blob = header + content, SHA-1 ID, zlib, `objects/xx/yyyy` (hands-on; not yet defended by the learner).

## Blockers
- None. Native `go test` is blocked by Windows Application Control (no bypass attempted); `scripts/eval.ps1` runs tests in a `golang:1.27` Docker container instead (the script starts and stops Docker itself; it also enables `-race`). Verified: green on passing code, red on a bug.
- Module path is `github.com/priyanshupathak32/joat`.

## Open questions / deferred
- Learner has not yet restated the 7 defend answers in their own words (tutor supplied the answer key on 2026-12-15 at the learner's request).
- Line-ending policy for JoAT objects (CRLF changes hashes); decide when designing the format.
- Git import/export deferred, see ADR 0003.

## Session log (newest first, 5 lines max each)
### 2026-12-16 (session 3, later)
- M001-B and M001-A merged (PRs #1, #2). M001-C split into C1-C3; ADR 0006 (plain-text index) accepted.
- M001-C1 built: `internal/index` (Set/Remove/Entries/Write/Read, strict validation). Critic r1 found a Windows `.joat` bypass (fixed); r2 no blocker/major.
- Eval green (Docker, -race). Learning notes 02-04 have defend questions pending. Windows-native paths (rename, chmod) not run natively.
### 2026-12-16 (session 3)
- Learner studies Go on own time; Claude now writes project code too (CLAUDE.md rule updated). ADR 0005: SHA-256, header+content, zlib, verbatim bytes.
- M001-B built: `internal/store` (HashBlob/WriteBlob/ReadBlob), `joat hash-object`/`cat-file`, tests incl. CLI and concurrency. Critic r1 3 major fixed, r2 no blocker/major; 5 minors deferred (sprint file).
- M001-A built (stacked branch `story/M001-A-init`): `joat init`, `internal/repo`; critic r1 no blocker/major, minors fixed or deferred. PR #1 (M001-B) open, not merged.
- Eval green (Docker, -race). Learning notes 02 and 03 written; defend questions pending. Windows-native rename fallback not run (tests run on Linux only).
### 2026-12-15 (session 2)
- Tutor answered all 7 defend questions, verified in `git-lab` (tree/commit contents, dedupe, 6 -> 10 objects on a one-file change); answer key added to learning note.
- Planned M001-L2 (Go basics, `hexid.Short` + table test) with acceptance criteria. Learner is now studying Go.
- Eval: skipped (no .go files). No ADRs today. Nothing committed to a story branch.
### 2026-12-14 (session 1)
- Setup: repo, public GitHub, MIT, README, CI, harness, Docker-on-demand eval (ADR 0004). Go installed.
- Lesson 1 part 1: hashing, SHA-1 vs SHA-256, `.git` layout, `HEAD` is a name, blob algorithm verified by hand.
- Mistakes: predicted `HEAD` held a hash; cwd confusion with .NET paths. Predictions often skipped.
- Decisions: ADR 0001 (docs), 0002 (MIT), 0003 (defer interop), 0004 (tests in Docker).
- Eval: skipped (no .go files). Defend questions not yet attempted by the learner.
