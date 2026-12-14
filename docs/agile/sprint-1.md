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
- [ ] Trees and commits explored in `git-lab`.
- [ ] Learner answers the blob and study questions in their own words (not yet attempted).

## Loop log (critic -> fix -> eval)
| Round | Critic findings | Fixed | Deferred | Eval |
|-------|-----------------|-------|----------|------|
| - | not run: no Go code yet | - | - | skipped (no .go files) |

## Review
Not held yet (sprint in progress).

## Retro
Not held yet.

## Next action
Lesson 1 part 2: trees and commits, using the `C:\Users\priya\git-lab` scratch repo. Start by having the learner answer, in their own words, the 3 blob questions and the 4 study questions in `docs/learning/01-git-objects.md` (the tutor answered the blob questions today; the learner has not yet).
