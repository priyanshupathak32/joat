# 0006 - Index (staging area) format

- **Status:** accepted (2026-12-16). Learner accepted all recommendations below.
- **Context:** `joat add` needs somewhere to record "this path will be in the next commit, with this content". That is the index: a sorted map of path -> (mode, blob ID). It sits between the working folder and the object store (ADR 0005). Git's index is a binary file; it also caches timestamps so `status` is fast.
- **Options for the file format:**
  1. **Plain text, one line per entry, sorted by path** (`<mode> <id> <path>`), after a version line (`joat-index 1`). Easy to read and diff, easy to test, no parsing library. Paths cannot contain newlines (rejected on add). **Recommended.**
  2. JSON. Standard library support and easy to extend, but verbose, key order and whitespace need care to stay deterministic, and it hides the real structure.
  3. Binary like Git. Compact and fast, but needs careful encoding and is hard to inspect while learning. Revisit only if index size or speed becomes a measured problem.
- **Open points to decide (recommendations in brackets):**
  - Mode field now? [Store `100644` for every file; the executable bit is not meaningful on Windows. Keep the field so the format does not change later.]
  - Symlinks? [Refuse them in `add` for now, with a clear error.]
  - Path form? [Relative to the repository root, forward slashes, no `.` or `..` parts, never inside `.joat`.]
  - Timestamps and sizes for fast `status`? [Not yet. `status` hashes the working files; add cached stat data later as a measured optimisation.]
  - Where the index lives? [`.joat/index`, written atomically like objects.]
- **Decision:** `.joat/index` is a plain-text file: first line `joat-index 1`, then one line per entry `<mode> <id> <path>`, sorted by path, written atomically. Mode is `100644` for every file. Symlinks are refused. Paths are relative to the repository root, use forward slashes, have no `.`/`..`/empty parts, never enter `.joat`, and contain no newline. No cached timestamps or sizes; `status` hashes working files.
- **Validation rules added during review (2026-12-16), part of the format:** the file uses LF only and must end with a newline (a file without one is treated as truncated); a path is at most 4096 bytes and contains no backslash, colon, NUL, CR or LF; no part of a path ends in a dot or a space (Windows drops them silently); no part is `.joat` in any letter case (so nested repositories are never staged) and no part is `joat~<digits>` (NTFS short name of `.joat`). `Read` enforces all of this and rejects the file as corrupt otherwise.
- **Known gaps (deferred):** Windows reserved names (`CON`, `NUL`), case-only and Unicode-normalisation duplicates, zero-width characters that HFS+ ignores (CVE-2014-9390 class), hashed NTFS short names, locking between concurrent writers.
- **Consequences:** the index is human-readable and trivially testable; `status` is slower on big trees; supporting executable files and symlinks needs a later, backward-compatible change (version line makes that possible).
- **Revisit if:** `status` is too slow on a real tree, paths with newlines are needed, or we add Git interoperability (ADR 0003).
- **Update (2026-12-30):** the known gap about case-only duplicates is handled by [ADR 0030](0030-names-that-differ-only-in-case.md).
- **Update (2026-12-30):** the known gap about Windows reserved names is handled by [ADR 0031](0031-windows-reserved-names.md).
