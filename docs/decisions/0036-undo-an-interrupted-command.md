# 0036 - Undoing a `checkout` or `merge` that was interrupted

- **Status:** accepted by the learner (2026-12-31), who chose the story and asked for the design before any code; the design is Claude's. Story: M001-H1c, split into H1c1 to H1c4 below.
- **Context:** `checkout` and `merge` change many files, then the index, then HEAD or the branch. If the process ends in between (killed, computer off) or a step fails (disk full, a file held open), the project is a mix of two commits. What happens then was tried on 2026-12-31 on Linux, by recreating the states a crash leaves (the moment around a folder's change of case, in row 3, comes from reading the code):

  | Interrupted | State | Way out today |
  |---|---|---|
  | `checkout`, or a merge without conflicts, while changing files | some files old, some new, index old | None that joat offers. The same command refuses because of "changes" and advises to commit them; following that with `add` and `commit` would commit the mix. If only new files were written so far, it asks to delete those, and that does help. |
  | The same, before HEAD or the branch moves | files and index new, HEAD or branch old | None; it looks like staged work. |
  | A merge with conflicts, or its `--abort` | recorded in `MERGE_STATE`, except in the moment between renaming a folder in case and writing the record (ADR 0030) | `joat merge --abort` (ADR 0026) |
  | `rm` | some files deleted, index old | The same command again finishes it (ADR 0027). With a pattern such as `*.txt` the shell now leaves out the files already deleted, so they have to be named. |

  Two more findings. The temp file of an interrupted write (`.joat-tmp-*`) stays behind, and `joat add .` stages it. And `checkout` deletes or replaces a file without checking that its stored copy can be read: if that copy is lost, the last one is destroyed. `rm` does check this.
- **Options:**
  1. **Finish or undo?**
     - *Finish:* what the person asked for, but the reason it stopped (disk full, a file in the way) may still be there.
     - *Undo (chosen):* leads back to the files, index and branch from before the command, which can then be run again. The branch and HEAD have not moved yet, so only files and the index change. The same cause can stop an undo as well, but it has less to do: a file that still has its old content is not touched.
     - *Both:* twice the cases to test, for little more.
  2. **By itself or on request?**
     - *By itself, at the next command:* nobody has to know about it, but `joat add` would suddenly rewrite files, and the person may have edited some since.
     - *On request (chosen):* `joat checkout --abort` and `joat merge --abort`, as for conflicts. The exception is a command that fails while it is still running: nobody can have worked on the files since, so it undoes itself at once, with the same checks.
  3. **What is recorded?**
     - *Every changed path with its old content:* a true journal, large and slow to write.
     - *The two commits (chosen):* all contents are in the store already, and comparing two trees gives the paths. The record has the same small size for every project.
  4. **Where?** *In `MERGE_STATE`:* its format requires conflicts and is read by older versions. *In a file of its own (chosen).*
- **Decision:**
  - **The record** is `.joat/OPERATION`: a header, the command (`checkout` or `merge`), the current branch, its commit (or none), the target branch, the target commit, a random token, and an `end` line. The target commit is the one whose files are being written: for a merge of two histories that is the new merge commit, which is stored before the first file changes, not the tip of the other branch. It is written like `MERGE_STATE` (temp file, sync, rename), after every check and before the first change, the renaming of folders included (the hook that `MERGE_STATE` uses comes after that, so this needs an earlier one). If the renaming fails and is put back, the record is deleted again. Otherwise it is deleted last. A merge that stops on conflicts keeps using `MERGE_STATE` instead; there are never both.
  - **Done or not?** HEAD (for `checkout`) or the branch (for `merge`) is still the last thing to move. Three cases:
    - HEAD and the branch are as before the command: it is unfinished.
    - HEAD, or the branch, is at the recorded target: it was complete, and only the record is left. The next command that holds the lock deletes it, and stops if it cannot: after a later switch back, the record would look unfinished. `status` holds no lock, so it neither deletes nor mentions it.
    - Anything else: somebody changed it by hand or with an older joat. Undo refuses, says what it found, and says that deleting `.joat/OPERATION` accepts the files as they are. The same goes for a record that is damaged.
  - **While an unfinished record exists,** every command that takes the operation lock refuses and names the command that undoes it. The check stands in one place, right after the lock is taken. Reading commands work, and `status` says first what was interrupted.
  - **Undo** works on the paths that differ between the two commits, in this order:
    1. check everything; a file that is missing is fine, because the store has it;
    2. delete leftover temp files;
    3. rename folders back that differ from the old commit only in case, looking at every path that differs, not only at files still to be written;
    4. delete files that only the new commit has;
    5. remove folders on the new commit's paths that are empty now;
    6. write the old versions, then the index;
    7. delete the record.

    It can be interrupted at any point and run again. It gets a function of its own beside `Restore`, sharing its helpers, because three rules differ:
    - *A file that already has its old content under its old name is left alone.* This matters most on Windows: the file that another program holds open is usually the one that could not be replaced.
    - *Leftovers of joat are not "in the way".* Where the old commit has a file `a` and the new one `a/b`, an interruption can leave a folder `a` that is empty or holds only a temp file. `Restore` refuses there. Undo ignores its own temp files and folders that are otherwise empty when it checks; steps 2 and 5 remove them.
    - *Edits made since the interruption are not lost.* A file is replaced or deleted only if its content is a version that the old or the new commit has for it, both of which are in the store. Anything else is the person's: undo then changes nothing and names the file, which has to be moved away first. `merge --abort` after a conflict discards edits instead, because there they are expected.
  - **"Has for it" is decided by the file on disk, not by the path alone.** Where `README` and `readme` are one file, its content may be the version of either path. The same holds for names that differ only in Unicode form on macOS. What happens to the file then depends on how the disk spells its whole path. If that is a path of the old commit, the file is never deleted as "new". Any other spelling is deleted in step 4, and the old file is written in step 6 even if the content is equal. "Any other" matters: after step 3 has renamed `docs` back to `Docs`, a new file in it is `Docs/c`, a path that neither commit has. Each step looks at the disk again instead of trusting what the check saw.
  - **Before the first change,** the old version of every file that will be replaced or deleted must be readable from the store, as `rm` already requires. The undo checks the same for the new versions that it deletes.
  - **Temp files** carry the token in their name. Undo deletes those of its own token in the folders it touches, and nothing else.
- **Consequences:** `checkout` and `merge` read the old versions as well, and write one more small file. The benchmark `Checkout` (ADR 0035) will show the cost. The record needs the two commits and the command, so `MoveTo` became `Change`, which takes them, and also moves HEAD or the branch and deletes the record; `checkout` and both kinds of merge without conflicts use it.
- **How it will be tested:** the code gets a hook before each change to the disk. A test stops at the first change, then at the second, and so on until the command completes; after each stop it runs the undo and compares files, folders and their spelling, index, HEAD and branches with the state before, apart from the known gaps below. The cases include a file that becomes a folder and back, a name that changes only in case, a folder that changes only in case and also gets a new file, a branch without commits, and a merge that combined lines. The undo is stopped at each of its own changes in the same way. One test really kills a running process.
- **Stories,** each useful by itself:

  | ID | Content | Size |
  |---|---|---|
  | H1c1 | Check that old versions are readable before `checkout` and `merge` change anything (the bug above) | S |
  | H1c2 | The record, and `joat checkout --abort` with all the rules of undo | M, the largest |
  | H1c3 | The same for merges without conflicts, through `joat merge --abort` | S |
  | H1c4 | A command that fails without crashing (a file held open on Windows) undoes itself at once; the test that kills a process | S |

- **Known gaps:**
  - **Small things that undo does not bring back:** the spelling of a folder without tracked files that was renamed only in case, an empty folder of the person's in a place where the new commit has files, and an executable bit that a person set on a file the command had already replaced (`checkout` drops it anyway). A folder that was emptied and made again gets the standard permissions.
  - **Merges with conflicts keep their own rules.** A temp file left by one that was killed, or by its abort, still has to be deleted by hand, and `merge --abort` can still refuse at an empty folder as described above, until that folder is deleted (tried). Moving them to the new undo is possible later.
  - **Power failure.** File contents are synced, but folders are not, so after a power failure the disk may hold a later change without an earlier one. On Linux and macOS the `.joat` folder can be synced after the record is written, and will be. Go has no portable way to do this on Windows. The promise is therefore about a process that ends, not about power.
  - An older joat does not know the record and would work on the mix.
  - Another program that changes files during the undo is not noticed, as in ADR 0029.
  - If an old version becomes unreadable between the interruption and the undo, the undo refuses. `joat fsck` names the object.
  - A crash can still leave a branch's `.lock` file (ADR 0014), which must then be deleted by hand before the command is run again.
  - **The check of H1c1 always refuses safely, but its advice has limits.** For a file over the size limit, stored before there was one (ADR 0032), "stop tracking it" helps when the other version does not have the file; if that version has changed or renamed it, more has to be done by hand. If several files are unreadable for different reasons, one that cannot be opened (no permission, for example) is named without its reason until the others are repaired. And when a merge with conflicts is finished by `joat commit`, a missing stored copy of a file the merge left alone is reported without the advice; `joat add` on that file repairs it.
  - A process that is killed while it writes a small file inside `.joat` (record, index, HEAD) leaves a temp file there (`*-tmp-*`). Nothing reads or stages it; it can be deleted by hand.
- **Revisit if:** people want to finish instead of undo, or a new command changes many files.
