# 0035 - How JoAT is benchmarked

- **Status:** accepted (2026-12-31). The learner chose the story; the design is Claude's, to be questioned at the defend step. Story: M001-P1.
- **Context:** Sprint 7 added checks to `fsck`, `add`, `checkout` and the reading of objects. Nothing measured whether they made the commands slower, and ADR 0012 asks for a measured result with method and hardware. The numbers come from a laptop that does other things too, so one run proves little.
- **Options:**
  - *Time the finished program with a stopwatch script:* closest to what a person feels, but starting the process and the disk hide small differences.
  - *Go benchmarks run natively:* not possible on this machine, where Windows blocks freshly built test programs.
  - *Go benchmarks in the Docker container that already runs the tests:* standard tool, nothing to install. Chosen.
  - *`benchstat` for the statistics:* the usual companion tool, with a significance test. Not chosen for now: one more download, and a median, a range and a count of rounds are easier to explain.
  - *Benchmarks in the eval gate or CI with a limit:* shared and busy machines give false alarms. Not chosen.
- **Decision:**
  - `internal/bench` holds the benchmarks, as test files only, so nothing of it is in the program. `scripts/bench.ps1` runs them and prints median, lowest and highest. Comparing texts is measured without the rest of `joat diff`, which lives in the program itself and cannot be called from here.
  - With `-Against <commit>` the same benchmark file is also compiled into that older commit. Rounds of both versions alternate in one container and swap who goes first. The script counts in how many rounds the newer version was slower.
  - A control without any JoAT code (find, read and hash every file) shows how much two equal versions differ by chance.
  - Repositories live in memory (tmpfs), so the numbers are about JoAT's own work and not about the disk.
  - The eval gate does not measure. Each measured function checks its own result, such as "ten files were written", and a test in the gate runs those same functions.
- **Consequences:** the benchmarks may only use functions that the older commit has as well; if one of them changes, comparing with commits before that needs an adapted copy. A slowdown is noticed only when someone runs the script.
- **Known gaps:** waiting for a disk, native Windows and macOS, and starting the process are not measured. Checks that run only on Windows, or only where the disk ignores letter case, are therefore not measured either; most new checks of `checkout` are of that kind.
- **Revisit if:** a speed target is set, small differences start to matter (then `benchstat`), or the storage format changes (then measure on a real disk too).
