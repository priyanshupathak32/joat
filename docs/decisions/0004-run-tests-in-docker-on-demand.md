# 0004 - Run tests in a Docker golang container, started on demand

- **Status:** accepted (2026-12-14)
- **Context:** the development laptop has a Windows Application Control policy that blocks freshly built executables, including Go test binaries (tried the default temp folder and a project-local `GOTMPDIR`). It also has no C compiler, so `go test -race` cannot run natively. The machine has 7.7 GB of RAM and Docker Desktop is heavy; its VM is already capped at 2 GB in `.wslconfig`.
- **Options:**
  1. Ask for a policy exclusion for the project folder. Not available to us; a security decision for the machine owner. No bypass was attempted.
  2. Install a C compiler (for `-race`) and still be blocked by the policy.
  3. Run `go test` in a `golang` container; the script starts Docker Desktop only for the run and quits it afterwards. **Chosen.** CI on GitHub also runs the same checks on every push.
- **Decision:** `scripts/eval.ps1` runs gofmt, vet and build natively (these work) and runs tests with `-race` in `golang:1.27`. It starts Docker only if it was not running, and only stops Docker if it started it. Without Docker it falls back to native `go test`.
- **Consequences:** tests need Docker installed and about a minute for a cold start. `-race` works. Go files must use LF line endings (enforced by `.gitattributes`) or gofmt fails.
- **Revisit if:** the policy is relaxed for the project folder, Docker RAM use becomes a problem again, or the first slow-test complaints appear (then consider native tests for the quick loop and Docker for the full eval).
