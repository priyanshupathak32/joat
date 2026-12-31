# 0032 - Size limits on objects

- **Status:** accepted (2026-12-30). The learner chose the hardening story; the design and the numbers are Claude's, to be questioned at the defend step. Story: M001-H1f. Closes the decompression limit that ADR 0019 deferred.
- **Context:** objects are compressed with zlib, which can turn one kilobyte into about one megabyte. JoAT decompressed an object completely before it looked at the header or the hash, so a small damaged or hostile file in `objects/` could use up all memory, also in `fsck`. This matters more once objects come from other people (the hub, M003).
- **Options:**
  1. **Trust the header, and stop there.** It stops an object that expands to more than it declares, but the header is hostile too: it can declare 100 GB.
  2. **The header, and a fixed limit per kind (chosen).** Both checks need only the first 32 bytes.
  3. **Stream everything and never hold an object in memory.** The real answer for large files, but `diff`, `merge`, `add` and `checkout` all work on whole contents today. A larger, separate story.
  4. **A setting.** There is no configuration file yet, and a repository that only some people can read is what these stories try to prevent.
- **Decision:**
  - **Limits:** a file (blob) 512 MiB, a folder (tree) 32 MiB, some 300,000 files in one folder, a commit 1 MiB. A commit that follows its own rules stays below 128 KiB. The tree limit is low because a decoded tree takes several times its size.
  - **Reading** parses the header first, refuses a size over the limit (`ErrTooLarge`), and then takes at most one byte more than declared from the decompressor, which itself works a small, fixed buffer ahead. More or less than declared is `ErrCorrupt`, as before. Memory grows with the data that really arrives, not with the size the header claims.
  - **Decoding** a tree, and searching a resolved file for conflict markers, goes line by line and stops at the first bad line. The first version listed all lines beforehand: 16 bytes for each, so a 260 KB file with a tree of only newlines still got `fsck` killed.
  - **`diff` and `merge`** ask only for blobs up to their own limit of 1 MiB (`ReadBlobUpTo`), so a larger one is refused after its header.
  - **Writing** uses the same limits, so nothing can be stored that cannot be read back.
  - **`add`** looks at the size of every file before it reads or stores any, and refuses the whole command if one is too large. A file that grows in between is caught when it is opened or read.
  - **`fsck`** reports an object over the limit as a problem and goes on with the others.
- **Consequences:** files over 512 MiB cannot be stored. A folder whose list of names is over 32 MiB is not refused by `add`, only later, when the folder is written: by `commit`, `write-tree` or a `merge` that combines both sides. The error names the folder. An object over the limit in an old repository can no longer be read. Reading a blob near the limit still takes that much memory and more, because the buffer is copied as it grows.
- **Known gaps:**
  - `status` and `hash-object` still read a working file completely, whatever its size.
  - The limit is per object. Many objects just under it can still fill a disk, and also memory: walking a tree keeps the decoded list of every folder above the current one, and `fsck` keeps the child IDs and problems it has found. Measured on 2026-12-31: a chain of 30 nested folders near the limit takes 9 MB on disk, and walking it (as `status`, `checkout` and `merge` do) used about 1.4 GB of heap at its peak. The cost of `fsck` was not measured. The code is older than this story; a total budget for a walk is a separate story (M001-H1h), needed before objects come from other people. A server needs a quota as well.
  - The index, `HEAD`, branch files and the merge record are read without a limit.
- **Revisit if:** people need larger files (then stream them, option 3), or objects arrive over a network (M003).
- **Update (2026-12-31):** the memory gap for many nested objects is handled by [ADR 0033](0033-memory-budget-for-walks.md).
