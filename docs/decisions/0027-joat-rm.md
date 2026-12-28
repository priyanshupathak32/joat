# 0027 - `joat rm`

- **Status:** accepted (2026-12-28). The learner asked Claude to resume the work; the choices are Claude's, to be questioned at the defend step. Story: M001-R1. Closes the "conflict resolved by deleting" gap of ADR 0026.
- **Context:** a deletion could not be staged. `add` refuses a path that does not exist, so a file once committed stayed in every later commit.
- **Options:**
  1. **`joat add` stages deletions too** (as `git add` does for a tracked path). Convenient, but `add .` would then silently drop entries for files that are missing by accident.
  2. **A separate `joat rm` (chosen).** Deleting is always explicit.
- **Decision:**
  - **Command:** `joat rm [--cached] [-r] <path>...`, options first. It deletes the working file and the index entry; `--cached` drops only the entry. A folder, or `.`, needs `-r`.
  - **Paths are looked up in the index, not on disk,** because the file may already be gone. The spelling must match the index exactly; a path that differs only in case is refused with the staged spelling in the message.
  - **Refuse rather than lose content.** Without `--cached`: refuse if the working file differs from the staged one, or the staged one differs from the last commit. With `--cached` the file stays, so refuse only if the staged content is in neither the working file nor the last commit. A file about to be deleted must also have a readable, intact blob in the store; otherwise the working file may be the last copy. There is no `--force`: a person can delete the file first.
  - **A file that is already gone is always accepted:** the person made that decision outside JoAT. This is also how a merge conflict is resolved by deletion: delete the file, `joat rm` it, `joat commit`.
  - **A conflicted file that is still on disk is refused during a merge,** also with `--cached`: dropping only the entry would count as resolving by deletion while the file, markers included, stays behind (critic r1). The one exception is plain `rm` of a file already resolved to the current commit's version, which is safe.
  - **"Gone" means what `status` calls deleted:** nothing there, a folder in its place, or a folder above it replaced by a file or link. Only the entry is dropped then; what is on disk is not touched.
  - **All checks come before the first change,** for all arguments together.
  - **Order: working files first, then the index in one write.** After a crash between the two, `status` shows the files as deleted but not staged, and the same command finishes the job. The other order would leave files that look untracked, and a rerun would fail.
- **Consequences:** `Remove` uses `status.Compute` for the safety check, so it hashes every staged file even to remove one. Emptied parent folders are removed, as in `checkout`. Objects stay in the store.
- **Known gaps:** no lock, so an edit saved between the check and the deletion is lost (as in ADR 0017). An unreadable untracked folder makes `rm` fail, as it does `status`. An absolute path must name the project the way it was reached or by its real path; other spellings that `add` accepts are refused as outside. No patterns other than those the shell expands.
- **Revisit if:** an operation lock is added (M001-H1), `status` becomes slow on big trees, or `--force` is really missed.
- **Update (2026-12-28):** joat commands that write now exclude each other ([ADR 0029](0029-operation-lock.md)); the gaps above about other joat processes are closed, those about editors and crashes are not.
