# 0034 - Characters that Windows forbids in names

- **Status:** accepted (2026-12-31). The learner asked to widen the sprint; the choice of story and the design are Claude's, to be questioned at the defend step. Story: M001-H1g. Closes a known gap of ADR 0031.
- **Context:** Windows does not allow `<`, `>`, `"`, `|`, `?`, `*` and the control characters 1 to 31 in a file name. Linux and macOS do. A commit from Linux with `new/what?.txt` could stop a `checkout` on Windows halfway: some files already replaced, the index and the branch still the old ones.
- **Options:** the same as for reserved names (ADR 0031), and the same choice, so that there is one rule to remember: refuse new names everywhere, keep reading old ones, and refuse to write one only where it cannot be written. Not chosen: storing such a file under a changed name on Windows. The file would then show as deleted and untracked, and programs that look for it would not find it.
- **Decision:**
  - **`add`** refuses a new path with such a character in any part, on every system, and then stores and stages nothing. A path that is already staged can still be updated.
  - **`branch <name>` and `checkout -b`** refuse such a name.
  - **On Windows, `checkout` and `merge`** refuse, before any file changes, if they would have to write such a file. On other systems it works.
  - The backslash, the colon, NUL and line breaks stay forbidden for every use (ADR 0006), and so does a dot or space at the end of a name.
- **Consequences:** a file such as `what?.txt` cannot be added on Linux either, and there is no override. In a repository copied to Windows whose last commit holds such a name, the file shows as deleted; `joat rm` and a commit repair it, also on Windows. If a merge was stopped or interrupted elsewhere, `merge --abort` on Windows restores such a file in the index only, so it shows as deleted afterwards; refusing would have left no way out of the merge.
- **Known gaps:**
  - The check depends on the system, not on the disk: on Linux, a USB stick formatted for Windows can still stop a checkout halfway.
  - `merge` on Linux or macOS accepts such a name if the other branch already holds it, and `fsck` does not report it, as in ADR 0031.
  - Windows must repair the branch that holds the name: `rm` and commit on that branch. A person who repairs it on a new branch instead cannot go back to the old one on that computer, because its file would have to be written.
  - If `HEAD` names a branch that itself has such a character, most commands fail on Windows until `.joat/HEAD` is edited by hand or the branch is renamed elsewhere. Only branches made before this rule can have such a name.
  - On a disk that Linux and Windows share, Linux can create a file such as `what?.txt` in the working folder. Windows then lists it but cannot open it, so `status` and the commands that need it fail there until the file is renamed on Linux, and `merge --abort` leaves it as it is (by reading the code, not tried).
  - `merge --abort` does not say that a file was restored in the index only; `status` shows it.
- **Revisit if:** Git import is built (ADR 0003), or someone needs such a name on Linux.
