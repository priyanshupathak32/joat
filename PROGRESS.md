# JoAT progress

Single source of truth for "where are we". A new session reads this first. Update it at the end of every session.

## Now
- **Sprint:** 1 (2026-12-14 to 2026-12-20), see `docs/agile/sprint-1.md`
- **Story:** M001-L1 learn Git objects (in progress); M001-0 setup done
- **Last verified checkpoint:** blob storage reproduced by hand in a scratch repo; repo public with CI green; eval skipped (no Go code yet)
- **Next action:** Lesson 1 part 2: trees and commits, using the `C:\Users\priya\git-lab` scratch repo. Start by having the learner answer, in their own words, the 3 blob questions and the 4 study questions in `docs/learning/01-git-objects.md` (the tutor answered the blob questions today; the learner has not yet).

## Done (verified only)
- Repo, public GitHub repo, MIT license, README, CI (green on `7f5d070`).
- Critic/fix/eval harness, `joat-eod` skill, `scripts/eval.ps1` (green and red cases checked).
- Go 1.27.4 installed, `go.mod` created.
- Learning: blob = header + content, SHA-1 ID, zlib, `objects/xx/yyyy` (hands-on; not yet defended by the learner).

## Blockers
- None. Native `go test` is blocked by Windows Application Control (no bypass attempted); `scripts/eval.ps1` runs tests in a `golang:1.27` Docker container instead (the script starts and stops Docker itself; it also enables `-race`). Verified: green on passing code, red on a bug.
- Module path is `github.com/priyanshupathak32/joat`.

## Open questions / deferred
- Learner has not yet answered the defend questions in their own words.
- Line-ending policy for JoAT objects (CRLF changes hashes); decide when designing the format.
- Git import/export deferred, see ADR 0003.

## Session log (newest first, 5 lines max each)
### 2026-12-14 (session 1)
- Setup: repo, public GitHub, MIT, README, CI, harness, Docker-on-demand eval (ADR 0004). Go installed.
- Lesson 1 part 1: hashing, SHA-1 vs SHA-256, `.git` layout, `HEAD` is a name, blob algorithm verified by hand.
- Mistakes: predicted `HEAD` held a hash; cwd confusion with .NET paths. Predictions often skipped.
- Decisions: ADR 0001 (docs), 0002 (MIT), 0003 (defer interop), 0004 (tests in Docker).
- Eval: skipped (no .go files). Defend questions not yet attempted by the learner.
