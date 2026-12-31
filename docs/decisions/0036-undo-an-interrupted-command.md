# 0036 - Undoing a `checkout` or `merge` that was interrupted

- **Status:** proposed (2026-12-31). The learner chose the story and asked for the design before any code; the design is Claude's. Story: M001-H1c, split into H1c1 to H1c4 below.
- **Context:** `checkout` and `merge` change many files, then the index, then HEAD or the branch. If the process ends in between (killed, computer off) or a step fails (disk full, a file held open), the project is a mix of two commits. What happens then was tried on 2026-12-31 by recreating the state a crash leaves:

  | Interrupted | State | Way out today |
  |---|---|---|
  | `checkout`, or a merge without conflicts, while changing files | some files old, some new, index old | None. The same command refuses because of "changes", and advises to commit them, which would commit the mix. |
  | The same, before HEAD or the branch moves | files and index new, HEAD or branch old | None; it looks like staged work. |
  | A merge with conflicts, or its `--abort` | recorded in `MERGE_STATE` | `joat merge --abort` (ADR 0026) |
  | `rm` | some files deleted, index old | The same command again finishes it (ADR 0027). |

  Two more findings. The temp file of an interrupted write (`.joat-tmp-*`) stays behind, and `joat add .` stages it. And `checkout` deletes or replaces a file without checking that its stored copy can be read: if that copy is lost, the last one is destroyed. `rm` does check this.
- **Options:**
  1. **Finish or undo?**
     - *Finish:* what the person asked for, but the reason it stopped (disk full, a file in the way) may still be there.
     - *Undo (chosen):* always leads to a known state, the one before the command, which can then be run again. The branch and HEAD have not moved yet, so only files and the index change, and `Restore`, which `merge --abort` uses, does most of it already.
     - *Both:* twice the cases to test, for little more.
  2. **By itself or on request?**
     - *By itself, at the next command:* nobody has to know about it, but `joat add` would suddenly rewrite files, and the person may have edited some since.
     - *On request (chosen):* `joat checkout --abort` and `joat merge --abort`, as for conflicts.
  3. **What is recorded?**
     - *Every changed path with its old content:* a true journal, large and slow to write.
     - *The two commits (chosen):* all contents are in the store already, and comparing two trees gives the paths. The record has the same small size for every project.
  4. **Where?** *In `MERGE_STATE`:* its format requires conflicts and is read by older versions. *In a file of its own (chosen).*
- **Decision:**
  - **The record** is `.joat/OPERATION`: a header, the command (`checkout` or `merge`), the current branch, its commit (or none), the target branch, the target commit, a random token, and an `end` line. It is written like `MERGE_STATE` (temp file, sync, rename), after every check and before the first change, the renaming of folders included. It is deleted last. A merge that stops on conflicts keeps using `MERGE_STATE` instead; there are never both.
  - **Done or not?** HEAD (for `checkout`) or the branch (for `merge`) is still the last thing to move. If it has moved, the command was complete, and a record that is still there is only deleted.
  - **While an unfinished record exists,** every command that takes the operation lock refuses and names the command that undoes it. The check stands in one place, right after the lock is taken. Reading commands work, and `status` says first what was interrupted.
  - **Undo** sets every path that differs between the two commits back to the old commit's version, in the folder and the index, then deletes the record. It can itself be interrupted and run again.
  - **Edits made since the interruption are not lost.** A file is replaced or deleted only if its content is the old or the new version, both of which are in the store. Anything else is the person's: undo then changes nothing and names the file, which has to be moved away first. This is stricter than `merge --abort` after a conflict, where edits are expected and discarded.
  - **Before the first change,** the old version of every file that will be replaced or deleted must be readable from the store, as `rm` already requires.
  - **Temp files** carry the token in their name. Undo deletes those of its own token in the folders it touches, and nothing else.
- **Consequences:** `checkout` and `merge` read the old versions as well, and write one more small file. The benchmark `Checkout` (ADR 0035) will show the cost. `MoveTo` needs to know its two commits and its command, so its signature changes.
- **How it will be tested:** the code gets a hook before each change to the disk. A test stops at the first change, then at the second, and so on until the command completes; after each stop it runs the undo and compares files, index, HEAD and branches with the state before. The undo is stopped at each of its own changes in the same way. One test really kills a running process.
- **Stories,** each useful by itself:

  | ID | Content | Size |
  |---|---|---|
  | H1c1 | Check that old versions are readable before `checkout` and `merge` change anything (the bug above) | S |
  | H1c2 | The record, and `joat checkout --abort` | M |
  | H1c3 | The same for merges without conflicts, through `joat merge --abort` | S |
  | H1c4 | A command that fails without crashing (a file held open on Windows) undoes itself at once; the test that kills a process | S |

- **Known gaps:**
  - **Power failure.** File contents are synced, but folders are not, so after a power failure the disk may hold a later change without an earlier one. On Linux and macOS the `.joat` folder can be synced after the record is written, and will be. Go has no portable way to do this on Windows. The promise is therefore about a process that ends, not about power.
  - An older joat does not know the record and would work on the mix.
  - Another program that changes files during the undo is not noticed, as in ADR 0029.
  - If an old version becomes unreadable between the interruption and the undo, the undo refuses. `joat fsck` names the object.
  - A crash can still leave a branch's `.lock` file (ADR 0014), which must then be deleted by hand before the command is run again.
- **Revisit if:** people want to finish instead of undo, or a new command changes many files.
