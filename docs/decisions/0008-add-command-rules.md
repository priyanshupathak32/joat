# 0008 - Rules for `joat add`

- **Status:** accepted (2026-12-16), amended 2026-12-17 (rules 7-9; rule 6 now covers a linked project folder)
- **Context:** `joat add` reads arbitrary files from the working folder, so it is a trust boundary. Review found a Windows junction bypass and a check-to-read race in the first version.
- **Decision:**
  1. All paths are validated before anything is stored or staged; an error leaves the index untouched (blobs already stored may remain unreferenced, which is harmless).
  2. Symlinks, Windows junctions and other reparse points, special files and paths outside the repository root are refused. A path component must be a plain folder, the last a plain folder or file. Go reports junctions as `ModeIrregular`, not `ModeSymlink`, so both are checked.
  3. Each file is opened once and its identity (device and file number, loaded eagerly) must equal what was collected, so a swap between check and read is not followed.
  4. Any entry named `.joat` (any case, any depth) is repository internals and is skipped when adding a folder; explicitly naming a path inside one is an error.
  5. If a path changes between file and folder, the conflicting index entries are removed (like Git), and the count is reported.
  6. Commands run from the repository root; there is no search of parent folders yet. If the project folder itself is a symlink, it is resolved once (`repo.ResolveRoot`) and an absolute path argument may name the project through the link, by its real path, or through links or short names above it; it is mapped onto the real root and every component below the root is still checked. A project folder that is a Windows junction (or other reparse point) is refused with a clear message.
  7. Each part of a typed path is replaced by the name the filesystem stores (`canonicalName`: exact match, else the one name differing only in case, else the entry that is the same file), so `add a.txt` for a file stored as `A.txt`, a different Unicode spelling (macOS), or an 8.3 short name stages the stored spelling. The same file can never get two index paths.
  8. File identity comes from `os.Lstat(path)`, not the folder listing (FAT/exFAT/SMB listings carry none), and a file whose identity cannot be read is refused.
  9. Names in error messages are quoted (`%q`) so a newline in a name cannot add a line.
- **Consequences:** safe against link tricks on the tested paths; cloud-sync placeholder files (OneDrive) are refused with a clear message; no locking between two simultaneous `add` runs yet. Verified natively in CI (M001-X1): on Windows a real junction inside the project and as the project folder; on Windows and macOS the case and, on macOS, Unicode spelling. Each path argument costs one directory listing per path component (fine for typed arguments; `add .` has none).
- **Revisit if:** parent-folder discovery is added, executable files or symlinks need support (ADR 0006), or concurrent runs matter.
