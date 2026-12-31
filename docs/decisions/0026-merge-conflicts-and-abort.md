# 0026 - Conflicts in `joat merge`, finishing and `--abort`

- **Status:** accepted (2026-12-23). The learner asked Claude to do the whole sprint; every choice here is Claude's, to be questioned at the defend step. Story: M001-M4b. Changes ADR 0024 point 2 (conflicts no longer always refuse). Builds on ADR 0025.
- **Context:** once files can be merged line by line, overlapping changes need a person. That means a repository can be half way through a merge, which every other command has to respect.
- **Options:**
  1. **Index stages** (git: up to three entries per conflicted path). Precise, but changes the index format of ADR 0006 and every reader of it.
  2. **A state file plus the normal index (chosen).** The index holds the marked-up text; `.joat/MERGE_STATE` remembers which blob that was. No format change.
  3. Write markers and keep no state. A commit would then lose the second parent, and nothing could abort.
- **Decision:**
  - **Markers only for text.** Files modified or added on both sides are line-merged. Any other conflict (modify/delete, file against folder, binary, too large) refuses as before and changes nothing, even if other files could have been marked.
  - **State file:** `status`, `ours`, `theirs`, `branch`, `message`, every `touched` path, and for each marked file the blob ID of the marked text, closed by an `end` line so a cut record is rejected. Written after every check and before the first change, as `started`; rewritten as `ready` when the files and index are in place.
  - **Resolved** means: `joat add` made the staged blob differ from the marked one, and it holds neither of the merge's marker lines (`<<<<<<< <current branch>`, `>>>>>>> <merged branch>`), ignoring surrounding spaces.
  - **Finishing:** `joat commit` (message optional) makes a commit with parents `[ours, theirs]`. An unchanged tree is allowed. The record is removed after the branch moves; if the process dies between the two, the next command sees the merge commit and removes it.
  - **`joat merge --abort`** puts every touched path back to the current commit's version, in the folder and the index. Edits to those paths are discarded; other files and staged changes stay, except a staged entry that clashes with a restored path and whose file is gone, which is unstaged and reported. It checks first and refuses if something is in the way, including a link above a path. It marks the record `started` before its first change, so a half-finished abort can only be run again, never committed.
  - While a record exists, `merge` and `checkout` refuse. `branch` and the read-only commands work.
- **Consequences:** `commit.Do` and `checkout` know about merges; the record lives in its own package (`mergestate`) to avoid an import cycle. `diff --staged` shows the markers, `diff` shows edits made since.
- **Known gaps:**
  - A conflict can only be resolved by editing, not by deleting the file (`joat rm` does not exist yet). *Closed 2026-12-28 by ADR 0027: delete the file, `joat rm` it, `joat commit`.*
  - A file that legitimately contains a line equal to one of the two markers cannot be committed during that merge. A file re-saved in another encoding (UTF-16) hides its markers from the check.
  - A record damaged from outside cannot be aborted; delete it, and the merged files stay as ordinary changes.
  - No lock: a command run by another process while a merge is writing can see a half-written state. `commit` refuses a `started` record.
  - No `merge --continue`, `checkout --ours/--theirs`, or diff3-style base section.
  - Paths differing only in case are still not detected (ADR 0017, 0024). *Closed 2026-12-30 by [ADR 0030](0030-names-that-differ-only-in-case.md), also for `--abort`.*
- **Revisit if:** `rm` arrives (deletion as a resolution), more commands change the working folder, or an operation lock is added (M001-H1).
- **Update (2026-12-28):** joat commands that write now exclude each other ([ADR 0029](0029-operation-lock.md)); two writing commands can no longer overlap. A reading command such as `status` can still see a half-written merge.
- **Update (2026-12-31):** on Windows, a touched path that cannot exist there is put back in the index only ([ADR 0034](0034-characters-windows-forbids.md)).
- **Update (2026-12-31):** `--abort` stores a copy of what it discards, and prints how to read it ([ADR 0039](0039-repositories-from-others.md)).
