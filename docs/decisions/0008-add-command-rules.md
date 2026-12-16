# 0008 - Rules for `joat add`

- **Status:** accepted (2026-12-16)
- **Context:** `joat add` reads arbitrary files from the working folder, so it is a trust boundary. Review found a Windows junction bypass and a check-to-read race in the first version.
- **Decision:**
  1. All paths are validated before anything is stored or staged; an error leaves the index untouched (blobs already stored may remain unreferenced, which is harmless).
  2. Symlinks, Windows junctions and other reparse points, special files and paths outside the repository root are refused. A path component must be a plain folder, the last a plain folder or file. Go reports junctions as `ModeIrregular`, not `ModeSymlink`, so both are checked.
  3. Each file is opened once and its identity (device and file number, loaded eagerly) must equal what was collected, so a swap between check and read is not followed.
  4. Any entry named `.joat` (any case, any depth) is repository internals and is skipped when adding a folder; explicitly naming a path inside one is an error.
  5. If a path changes between file and folder, the conflicting index entries are removed (like Git), and the count is reported.
  6. Commands run from the repository root; there is no search of parent folders yet.
- **Consequences:** safe against link tricks on the tested paths; cloud-sync placeholder files (OneDrive) are refused with a clear message; no locking between two simultaneous `add` runs yet.
- **Revisit if:** parent-folder discovery is added, executable files or symlinks need support (ADR 0006), or concurrent runs matter.
