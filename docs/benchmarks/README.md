# Benchmarks

How long the work behind JoAT's main commands takes, and whether a change made it slower. Why it is done this way: [ADR 0035](../decisions/0035-benchmarks.md).

```powershell
powershell -ExecutionPolicy Bypass -File scripts/bench.ps1                               # the current code
powershell -ExecutionPolicy Bypass -File scripts/bench.ps1 -Against ddec96b -Rounds 20   # and an older commit
```

It needs Docker Desktop. Close other programs first. The comparison took about seven and a half minutes.

## Results of 2026-12-31

The code of Sprint 7 (commit `d0a36a8`) against the end of Sprint 6 (`ddec96b`), 20 rounds. Times are milliseconds for one run: the median, then the lowest and highest. "Slower in" counts the rounds in which the newer code was the slower one of the pair.

| Work | Files | Before | After | Change | Slower in |
|---|---|---|---|---|---|
| `status`, nothing changed | 1,000 | 13.7 (11.5-20.0) | 12.7 (11.7-17.5) | -7% | 5 of 20 |
| | 10,000 | 138 (122-193) | 135 (121-177) | -2% | 10 of 20 |
| `fsck` | 1,000 | 62 (50-89) | 57 (49-95) | -8% | 9 of 20 |
| | 10,000 | 542 (495-881) | 543 (480-831) | 0% | 11 of 20 |
| `add .`, everything staged already | 1,000 | 13.6 (11.6-20.0) | 14.2 (12.5-22.1) | +5% | 13 of 20 |
| | 10,000 | 137 (122-199) | 151 (138-226) | **+10%** | **18 of 20** |
| `add .`, nothing staged, contents stored already | 1,000 | 13.7 (11.7-18.0) | 14.4 (12.6-25.1) | +5% | 13 of 20 |
| | 10,000 | 143 (125-190) | 152 (141-205) | +6% | 15 of 20 |
| `checkout`, 10 files differ | 1,000 | 18.4 (15.6-25.0) | 17.7 (14.0-34.4) | -4% | 9 of 20 |
| | 10,000 | 180 (160-240) | 173 (151-308) | -4% | 9 of 20 |
| Control: find, read and hash every file | 1,000 | 5.7 (4.8-8.3) | 5.7 (4.4-12.5) | +1% | 9 of 20 |
| | 10,000 | 59 (51-71) | 55 (50-109) | -6% | 8 of 20 |

Comparing two texts in memory, the inner part of `joat diff`:

| Texts | Before | After | Change | Slower in |
|---|---|---|---|---|
| 1 line of 10,000 edited | 0.76 (0.69-1.25) | 0.77 (0.66-1.32) | +1% | 9 of 20 |
| 10 lines edited, spread over 1,801 | 13.3 (11.2-17.6) | 13.3 (11.0-15.7) | 0% | 7 of 20 |
| all of 1,900 lines | 11.3 (9.5-14.5) | 11.3 (9.8-14.4) | 0% | 9 of 20 |

**How to read this.** The control contains no JoAT code and is the same in both versions, yet its medians differ by up to 6%. The code that compares texts did not change either. So a change of a few percent means nothing by itself. The last column helps: if two versions were equally fast, 15 or more of 20 rounds would go the same way in about 1 of 24 comparisons, and 18 or more in about 1 of 2,500. With 15 comparisons on this page, one 15 of 20 by luck would be no surprise; an 18 would be.

**Did the checks of Sprint 7 make anything slower?**

- **`add` with 10,000 files that are staged already: yes, by about 10%,** 14 ms in this run. An earlier run of 20 rounds, with a first version of these benchmarks, gave 15%.
- **`add` in the other three cases: probably.** All point the same way and it allocates 4 to 6% more memory in each, but none is clear by itself.
- **The cause was not measured.** `add` now compares all names for letter case (ADR 0030) and checks sizes (ADR 0032) on every run. It looks for names that Windows cannot store (ADRs 0031, 0034) only for paths that are not staged yet.
- **`status` and `fsck`: no slowdown shown.** `fsck` allocates 4% more.
- **`checkout`: no slowdown shown, but most of its new checks did not run.** They run only on Windows, or where the disk ignores letter case. What they cost there is not known.

## Packs (2026-12-31)

`joat repack` puts all objects into one file ([ADR 0038](../decisions/0038-packs.md)). What does that save, and what does it cost?

**Size.** Every commit of this repository up to `1c4efe2` was committed again with JoAT and with Git: 224 commits, 2,150 objects.

| | Files | Size | In disk blocks of 4 KiB |
|---|---|---|---|
| JoAT, one file for each object | 2,150 | 3,794 KiB | 10,200 KiB |
| Git, one file for each object | 2,150 | 4,057 KiB | 10,556 KiB |
| **JoAT, packed** | 1 | **786 KiB** | 788 KiB |
| Git, packed | 3 | 686 KiB | 692 KiB |

A pack takes about a fifth of the space, and a thirteenth on disk, where each small file fills whole blocks. Git's pack is 13% smaller. `joat repack` took 0.6 and 1.1 seconds in two runs.

```powershell
docker run --rm --tmpfs /tmp:exec -v "${PWD}:/src:ro" -v "${PWD}:/repo:ro" -e REV=1c4efe2 golang:1.27 sh /src/scripts/pack-size.sh
```

**Speed.** A made-up project with 1,000 files of about 2 KB and 100 commits that change ten files each. Milliseconds: median, then the lowest and highest of 8 rounds. "Whole" is a pack without deltas; it exists only for this comparison.

| Work | Loose | Packed, whole | Packed, with deltas |
|---|---|---|---|
| `status`, nothing changed | 12.5 (10.9-19.3) | 12.5 (12.1-14.8) | 13.9 (13.0-15.0) |
| `log`, 100 commits | 3.8 (3.0-6.6) | 5.2 (4.6-5.7) | 5.0 (4.6-5.7) |
| `add .`, everything staged already | 14.6 (13.0-19.1) | **49 (46-67)** | **51 (47-56)** |
| `fsck` | 95 (83-128) | 83 (79-117) | 98 (89-115) |
| `checkout`, 100 files differ | 28 (24-37) | 29 (27-36) | **57 (50-128)** |
| Control: read and hash every file | 5.7 (5.0-10.7) | 5.5 (5.2-6.9) | 6.1 (5.2-12.7) |

```powershell
powershell -ExecutionPolicy Bypass -File scripts/bench.ps1 -Bench Stored -Rounds 8 -Time 200ms
```

- **Packs save space, not time.** Nothing here got clearly faster. In memory, opening many small files costs almost nothing; on a real disk that may be different, and it was not measured.
- **`add` takes over three times as long.** For a loose object it is enough that the file exists. A packed copy is read and checked each time, so that adding a file again repairs a damaged one (ADR 0038).
- **`checkout` takes twice as long with deltas,** because each old version is put together from several pieces.
- **`log` was ten times slower at first:** 35 ms, because commits were deltas too. Now they are stored whole. That made the pack of this repository less than 1% larger (780 to 786 KiB).

## Method

- Standard Go benchmarks in `internal/bench`, called as functions: starting the process and printing are not included.
- Each run also checks its own result, for example that `checkout` wrote ten files, and fails if it is wrong. The eval gate runs the same functions once more as a test, without measuring.
- Each repository has files of about 2 KB of source-like text, 100 in a folder, and two commits. The content is the same in every run.
- Both versions are compiled first. Then their rounds alternate in one container and swap who goes first. A round measures each benchmark for about 300 ms, or for at least one run if that takes longer.
- Repositories are in memory (tmpfs).
- Computer: laptop with an Intel Core 5 120U (12 logical processors), Windows 11, Docker Desktop with the Linux image `golang:1.27` (Go 1.27.5).

## What the numbers do not say

- **Nothing about a real disk.** In memory, waiting until data is safely stored costs almost nothing. On a disk, commands that write (`add` with new files, `checkout`) take longer.
- **Nothing about Windows or macOS** outside the container. Opening many small files can cost more there, and some checks run only there.
- **Nothing about the whole `joat diff` command.** It first does the work of `status` and reads the files, so it takes at least as long as `status`.
- **Nothing about `merge`, `commit`, `rm`, `branch` and `viz`,** or about adding files whose contents are not stored yet.
- **Nothing about other projects:** large files, long histories and deep folders were not measured.
