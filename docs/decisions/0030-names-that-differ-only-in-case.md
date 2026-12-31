# 0030 - Names that differ only in letter case

- **Status:** accepted (2026-12-30). The learner chose the hardening story; the design is Claude's, to be questioned at the defend step. Story: M001-H1d. Closes known gaps of ADRs 0006, 0013, 0016 and 0017.
- **Context:** `README` and `readme` are two files on Linux and one on Windows and, by default, on macOS. A commit could hold both. Checking it out on Windows would write one over the other with no error, and the next `add` would record the wrong content. A file renamed only in case could not be switched to: `checkout` said an untracked file was in the way, although it was the tracked file itself.
- **Options:**
  1. **Refuse only where the file system ignores case.** Linux users keep full freedom, but they create commits that others cannot check out.
  2. **Refuse new clashes everywhere, and still read old ones (chosen).** One rule on every system, like the other name rules of ADR 0006.
  3. **Make clashing names invalid in the index and tree formats.** Simplest, but a repository that already has such a commit could no longer be read.
- **Decision:**
  - **`add`** refuses a new path if it, or a folder above it, differs only in case from another staged or new path. Nothing is stored or staged. A path that is already staged is not checked, so old repositories keep working. After a case-only rename, the person runs `joat rm` on the old name first; deleting stays explicit (ADR 0027).
  - **`branch <name>` and `checkout -b`** refuse a name that differs only in case from an existing branch.
  - **`merge`** treats a clash that the merge would create as a conflict, and changes nothing. A clash that is already on our side is accepted.
  - **`checkout`, and the file step of `merge`,** refuse a commit that holds a clash if the project folder ignores case, before any change. On a case-sensitive system it works.
  - **A case-only rename between two commits works.** The file "in the way" is recognised as the tracked file that is about to be deleted: same name apart from case, and the same file on disk.
  - **A folder whose name changes only in case is renamed** as the first step, where case is ignored. Otherwise a folder kept alive by an untracked file would keep its old spelling, and `status` would show its tracked files as deleted and untracked. If that fails, or the merge cannot write its record, the folders are put back. A crash right there leaves them renamed; `status` then shows their files as deleted and untracked until the folder is renamed back by hand. No content is lost.
  - **`merge --abort`** refuses, and names the file, if a path it must restore is stored under a spelling the merge did not write: that file is the person's own. Each folder above it may be spelled as in any of the merge's paths, because an interrupted merge or abort may have renamed some of them. A folder spelling that none of them has is the person's. A staged entry that differs only in case from a restored path is unstaged if its file is gone, and refused if it is still there.
  - **`checkout <branch>` and `merge <branch>`** accept only the stored spelling of a branch name, on every system. A new branch may not end in `.lock` in any case.
  - **A new file never replaces something that is already there,** checked just before the write. This catches names that the file system takes for one but `EqualFold` does not.
  - **Whether case is ignored is measured,** by looking for `.joat` as `.JOAT` and comparing file identity. It is not guessed from the operating system: macOS volumes come in both kinds.
  - **"Differs only in case" means `strings.EqualFold`** (Unicode simple folding). `index.Fold` gives the same answer as a map key, so a check is one pass over the paths.
- **Consequences:** a project that needs both `README` and `readme` cannot be added to JoAT, and there is no override. `add` and `checkout` do one more pass over all paths.
- **Known gaps:**
  - The case probe looks at the project folder only. A folder further down can differ (a mount, or a Windows folder marked case-sensitive).
  - Each file system has its own folding table, and it can differ from `EqualFold` in both directions. Where JoAT is stricter, a name is refused needlessly.
  - Where the file system is stricter, for example with accented letters in two Unicode forms (NFC and NFD) on macOS, the clash is found only at the second write. `checkout` then stops with an error in the middle: no file is lost, but the folder holds a mix of both commits. Go's standard library has no normaliser to find it earlier.
  - A file that becomes a folder whose name differs only in case, or a folder that becomes such a file, is still refused where case is ignored, with the misleading message that untracked files are in the way.
  - If an untracked file kept a folder `DOCS` alive, a merge renamed it to `docs`, and the person renames it back, `merge --abort` takes the merged files in it for the person's and refuses. Renaming the folder to `docs` again should clear it (not tried).
  - In an old repository that holds both `Zed` and `zed` as branches, `branch -d zed` is refused while `Zed` is current. Switch to another branch first.
- **Revisit if:** Git import is built (ADR 0003), or someone needs such names on Linux.
