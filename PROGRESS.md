# JoAT progress

Single source of truth for "where are we". A new session reads this first. Update it at the end of every session.

## Now
- **Sprint:** none started (plan Sprint 1 from `docs/agile/BACKLOG.md`)
- **Story:** M001-0 setup (nearly done)
- **Last verified checkpoint:** Go 1.27.4 installed (winget), `go.mod` created, `go vet`/`go build` work
- **Next action:** decide how to run tests (see blockers), then write the first `hello` program + test

## Done (verified only)
- Repo + `.gitignore` + CLAUDE.md + critic/fix/eval harness scaffolding (eval not yet run: no Go)

## Blockers
- **Native `go test` blocked:** Windows Application Control policy blocks newly built .exe files (tried %TEMP% and a project-local GOTMPDIR). No bypass attempted. Options: run tests in a Docker golang container, or ask IT/enable an exclusion for the project folder.
- gcc not installed, so `-race` is unavailable natively.
- Module path `github.com/priyanshu/joat` is a placeholder; change it before publishing anywhere.

## Open questions / deferred
- (none)

## Session log (newest first, 5 lines max each)
### 2026-12-14
- Set up repo, agile structure, harness, eval skill. Installed Go; fixed eval script (empty project, no gcc). Found test-exe policy blocker. Added .gitattributes (LF for Go, gofmt rejects CRLF).
