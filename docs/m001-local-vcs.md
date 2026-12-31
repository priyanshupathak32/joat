# Local version control (M001): what is there and how it is checked

[ADR 0012](decisions/0012-platform-roadmap-and-service-boundaries.md) says what a phase needs before the next one starts. This page lists the evidence for each point, and what is missing. It covers one person on one computer; there is no server yet. It makes no claim that JoAT is ready for work that matters: nobody has used it for a real project so far.

| Point | Evidence | State |
|---|---|---|
| A demo from a clean checkout | [`scripts/demo.sh`](../scripts/demo.sh) builds JoAT and goes through the whole workflow, from `init` to a damaged file that `fsck` finds. CI runs it on Linux, Windows and macOS. | There |
| Architecture note | [Diagrams](architecture.md) and the [decisions](decisions/) | There |
| Tests at three levels | Tests of each package in `internal/`; tests of whole commands, some with killed processes, in `cmd/joat`; the demo from end to end | There |
| A measured result | [Benchmarks](benchmarks/README.md) of the main commands, with method, computer and limits | There, in memory only: a real disk was not measured |
| Failure modes with tests | The list below | There, with the gaps named below |
| Security review | Each change had a review. One of the whole program is part of this story. | In progress |
| The learner can explain it | | **Missing** |

## Failure modes and their tests

| What goes wrong | What JoAT does | Tests |
|---|---|---|
| `checkout` or a merge is killed part way | Nothing else may change the project until `--abort` has put it back | `TestAbortAfterACrashAtEveryChange`, `TestAbortAfterACrashAtEveryChangeOfAMerge`, `TestAbortAfterAKilledProcess` |
| The undo is interrupted too | It can be run again | `TestAbortCanBeInterruptedAndRunAgain`, `TestInterruptedAbortCannotBeCommittedAndCanBeRerun` |
| `checkout` or a merge fails while it runs, for example because a file is held open | It puts everything back by itself, or says what to run | `TestAFailedCheckoutPutsEverythingBack`, `TestAFailedCheckoutThatCannotBePutBack`, `TestCheckoutWithAFileHeldOpen` (Windows) |
| `repack` is killed part way | Every object can still be read, and the next run finishes | `TestRunThatEndsAnywhere`, `TestRepackAfterAKilledProcess` |
| `rm` fails part way | It can be run again | `TestRemoveFailingPartWayCanBeRunAgain` |
| `add` fails for one of several files | Nothing is staged | `TestAddFailuresChangeNothing` |
| Two commands write at once | The second one refuses; a killed process leaves no lock | `TestOnlyOneHolder`, `TestAKilledProcessReleasesTheLock`, `TestWritingCommandsNeedTheOperationLock` |
| The same command twice | No second copy, no lost data | `TestInitTwiceKeepsExistingData`, `TestWritingTheSameCommitTwiceStoresOneObject`, `TestWriteBlobLayoutAndDedupe` |
| The disk is full while a pack is written | The command fails and leaves nothing behind | `TestWriterReportsAFullDisk`, `TestAFailedWriteLeavesNothing` |
| A stored object is damaged or missing | Reading it is an error, `fsck` names it, and no command deletes the last readable copy of a file | `TestDamageIsFound`, `TestSwitchKeepsTheLastReadableCopy`, `TestMergeKeepsTheLastReadableCopy`, `TestRemoveKeepsTheLastReadableCopy`, `TestWhatIsDamagedStays` |
| The index, a branch, `HEAD` or a record is damaged | An error, no guess | `TestReadRejectsCorruptIndex`, `TestBranchReadsAndRefusesCorruptFiles`, `TestHeadRefusesDetachedAndCorrupt`, `TestReadRefusesDamage`, `TestDamagedRecordIsAnError` |
| Any bytes at all in a file of `.joat` | No panic, and what is accepted is well formed | The fuzz tests `FuzzDecode` (trees, commits), `FuzzRead` (index, merge record, operation record), `FuzzPointers` (branches and `HEAD`), `FuzzLooseObject`, `FuzzPack`, `FuzzEntry` |
| An object made to use up memory | It stops at fixed limits | `TestReadDoesNotExpandABomb`, `TestReadDoesNotTrustALargeSize`, `TestFlattenSharedSubtreeBlowUpIsCapped`, `TestHostilePacks` |
| A link in the project that leads outside | It is never followed | `TestLinksAreNeverFollowedOrListedAsUntracked`, `TestRemoveNeverGoesThroughALink`, `TestAbortNeverWritesThroughALink`, `TestJunctionInsideTheProjectIsNeverEnteredOrListed` (Windows) |
| A file changes while JoAT reads it | It is noticed | `TestReadCheckedDetectsSwap`, `TestReadCheckedRefusesAFileThatGrew` |
| Text made to confuse the terminal | It is shown escaped | `TestStatusOutputIsTerminalSafe`, `TestDiffHostileFileName`, `TestLogMakesTextSafeAndKeepsBlankLines` |

Timeouts, also named in ADR 0012, do not apply yet: JoAT waits for no other computer.

## Known holes
- **Power failure.** The tests end the process, not the computer. ADRs [0036](decisions/0036-undo-an-interrupted-command.md) and [0038](decisions/0038-packs.md) say what is not promised.
- **Full disk** is tested for packs only, not for `add`, `commit` or `checkout`.
- **Editors.** A file that another program saves between a check and a write can be lost ([ADR 0029](decisions/0029-operation-lock.md)).
- **Fuzzing** by hand was short, 8 seconds for each of the seven tests added here. The normal tests run only the starting examples.
- **Not built:** detached `HEAD`, `diff` between commits, detection of renames, a file with names to ignore.

The decisions list more gaps, each where it belongs.
