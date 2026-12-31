# 0031 - Windows reserved names

- **Status:** accepted (2026-12-30). The learner chose the hardening story; the design is Claude's, to be questioned at the defend step. Story: M001-H1e. Closes known gaps of ADRs 0006 and 0016.
- **Context:** Windows takes some names for devices, in every folder: `NUL`, `CON`, `COM1` and others. Writing to `NUL` succeeds and stores nothing. Many versions do the same for `aux.c`, because the extension is ignored. A repository made on Linux with a file `aux.c` could therefore lose that file on Windows, or fail halfway through a checkout.
- **Options:**
  1. **Refuse only on Windows.** Linux users notice nothing, and make commits that Windows users cannot check out.
  2. **Refuse new names everywhere, still read old ones (chosen).** The same choice as for letter case (ADR 0030).
  3. **Add the rule to `ValidateComponent`.** One line, but that function also runs when an index or a tree is read, so an old repository with `aux.c` could no longer be opened.
  4. **Ask the operating system.** Go's `filepath.IsLocal` knows these names, but only when it runs on Windows, and the answer depends on the Windows version. Good for "can this computer store it", wrong for "can everyone".
- **Decision:**
  - **Reserved** are `CON`, `PRN`, `AUX`, `NUL`, `CONIN$`, `CONOUT$`, and `COM` or `LPT` followed by 1 to 9 or a superscript 1, 2 or 3; in any letter case, also with an extension, and with spaces before the extension. This is the strictest reading; newer Windows versions allow some of these.
  - **`add`** refuses a new path if any part of it is reserved, and then stores and stages nothing. A path that is already staged can still be updated.
  - **`branch <name>` and `checkout -b`** refuse such a name.
  - **On Windows, `checkout` and `merge`** refuse, before any file changes, if they would have to write a file that this Windows version takes for a device. For a name with an extension Windows itself is asked, through Go's `filepath.IsLocal`: a version that stores `aux.c` properly gets the file. The bare names (`aux`, `con`) are always refused. A file that is the same before and after is not written, so it is not checked. On other systems all of this works.
  - So the rule for new names is the strictest one, for the sake of others, and the rule for existing commits is only as strict as the computer needs. Two stricter versions of the second rule were built first and dropped in review: with them, a person could leave a branch that holds `aux.c` and not get back to it.
- **Consequences:** a project with a file such as `aux.c` cannot be added to JoAT without renaming it, also on Linux, and there is no override. To repair an old repository, rename the file on Linux or macOS and commit; Windows can check out that commit.
- **Known gaps:**
  - Newer Windows versions also store most bare names: Windows 11 (build 26300) resolves `aux`, `con` and `com1` in a folder to an ordinary path, and only `nul` to a device. Go refuses them all, so there a person can still leave a branch that holds a file called exactly `aux` and not get back to it on that computer. No committed data is lost.
  - Characters that Windows forbids in names (`?`, `*`, `|`, `<`, `>`, `"`) are not checked by any command. By reading the code, a commit from Linux with `new/what?.txt` can stop a checkout on Windows halfway, when the folder `new` does not exist yet (backlog: M001-H1g).
  - `merge` on Linux or macOS accepts such a name if the other branch already holds it.
  - `fsck` does not report these names.
  - `merge --abort` does not check them. It only brings back files that were in the working folder before the merge, and refusing would block the undo.
- **Revisit if:** Git import is built (ADR 0003), or someone needs such a name on Linux.
- **Update (2026-12-31):** the known gap about forbidden characters is handled by [ADR 0034](0034-characters-windows-forbids.md).
- **Correction (2026-12-31):** the known gap about `merge --abort` is not complete. If a merge that touches a file or folder called exactly `nul` was stopped on Linux and copied to Windows, the abort is refused there every time, before any change (by reading the code, not tried). Abort it on Linux or macOS.
