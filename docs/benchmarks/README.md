# Benchmarks

How long JoAT's commands take, and whether a change made them slower. Why it is done this way: [ADR 0035](../decisions/0035-benchmarks.md).

```powershell
powershell -ExecutionPolicy Bypass -File scripts/bench.ps1                    # the current code
powershell -ExecutionPolicy Bypass -File scripts/bench.ps1 -Against ddec96b   # and an older commit
```

It needs Docker Desktop. Close other programs first. The comparison takes about five minutes.

## Results of 2026-12-31

The code of Sprint 7 (commit `d0a36a8`) against the end of Sprint 6 (`ddec96b`). Times are milliseconds for one run of the command: the median of 6 rounds, then the lowest and highest.

| Command | Files | Before | After | Change |
|---|---|---|---|---|
| `status`, nothing changed | 1,000 | 14.3 (11.5-16.8) | 12.3 (11.4-13.4) | not shown |
| | 10,000 | 129 (123-159) | 138 (123-192) | not shown |
| `fsck` | 1,000 | 59 (52-74) | 58 (53-61) | not shown |
| | 10,000 | 550 (514-877) | 535 (504-696) | not shown |
| `checkout`, 10 files differ | 1,000 | 20.0 (16.6-36.4) | 18.0 (16.4-20.7) | not shown |
| | 10,000 | 183 (163-305) | 184 (166-205) | not shown |

"Not shown" means that this run cannot tell a difference from noise, not that there is none. The run has a built-in control: the code of `diff` did not change between the two commits, and its medians still differed by 5 to 9%. `status` with 1,000 files came out 14% faster, although nothing was done to make it faster.

`add` looked slower than that noise, so it was measured again with 20 longer rounds, with `diff` as the control:

```powershell
powershell -ExecutionPolicy Bypass -File scripts/bench.ps1 -Against ddec96b -Rounds 20 -Time 500ms -Bench 'AddUnchanged|Diff'
```

| Command | Size | Before | After | Change |
|---|---|---|---|---|
| `add .`, nothing changed | 1,000 files | 14.1 (11.8-19.6) | 15.5 (14.1-18.6) | **+10%** |
| | 10,000 files | 143 (125-228) | 165 (145-211) | **+15%** |
| `diff` (control) | 2 changed lines of 10,000 | 0.84 (0.71-1.82) | 0.85 (0.67-0.99) | +1% |
| | 20 changed lines spread over 1,801 | 14.0 (13.2-25.9) | 14.2 (12.3-23.9) | +1% |
| | all of 1,900 lines | 12.0 (9.8-21.0) | 12.0 (10.3-15.3) | 0% |

**Did the checks of Sprint 7 make anything slower? Yes, `add`:** about 2 microseconds for each file, or 21 ms for 10,000 files. It also allocates 6% more memory (92.2 instead of 87.3 MB with 10,000 files). `add` now compares all names for letter case and looks for names that Windows cannot store (ADRs 0030, 0031, 0034); that these checks are the cause is likely, but was not measured one by one. For the other commands no slowdown was shown. `fsck` allocates 4% more.

## Method

- Standard Go benchmarks in `internal/bench`, called as functions: starting the process and printing are not included.
- Each repository has files of about 2 KB of source-like text, 100 in a folder, and two commits. The content is the same in every run.
- Both versions are compiled first. Then their rounds alternate in one container and swap who goes first. A round measures each benchmark for about 300 ms, or for at least one run if that takes longer.
- Repositories are in memory (tmpfs).
- A test in the eval gate checks that the benchmarks do what they say, for example that `checkout` writes ten files.
- Computer: laptop with an Intel Core 5 120U (12 logical processors), Windows 11, Docker Desktop with the Linux image `golang:1.27` (Go 1.27.5).

## What the numbers do not say

- **Nothing about a real disk.** In memory, waiting until data is safely stored costs almost nothing. On a disk, commands that write (`add` with new files, `checkout`) take longer.
- **Nothing about Windows or macOS** outside the container, where opening many small files can cost more.
- **Nothing about other projects:** large files, long histories and deep folders were not measured.
- **No significance test.** Read a small difference with overlapping ranges as "not shown".
