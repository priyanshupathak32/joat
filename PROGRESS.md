# JoAT progress

Single source of truth for "where are we". A new session reads this first. Update it at the end of every session.

## Now
- **Sprint:** none started (plan Sprint 1 from `docs/agile/BACKLOG.md`)
- **Story:** M001-0 setup (nearly done)
- **Last verified checkpoint:** Go 1.27.4 installed (winget), `go.mod` created, `go vet`/`go build` work
- **Next action:** pick the module path and GitHub repo, then Lesson 1 (Git internals)

## Done (verified only)
- Repo + `.gitignore` + CLAUDE.md + critic/fix/eval harness scaffolding (eval not yet run: no Go)

## Blockers
- None. Native `go test` is blocked by Windows Application Control (no bypass attempted); `scripts/eval.ps1` runs tests in a `golang:1.27` Docker container instead (Docker Desktop must be running; it also enables `-race`). Verified: green on passing code, red on a bug.
- Module path `github.com/priyanshu/joat` is a placeholder; change it before the first push.

## Open questions / deferred
- (none)

## Session log (newest first, 5 lines max each)
### 2026-12-14
- Set up repo, agile structure, harness, eval skill. Installed Go; fixed eval script (empty project, no gcc). Test-exe policy blocker solved via Docker; eval verified green/red. Added .gitattributes (LF for Go, gofmt rejects CRLF).
