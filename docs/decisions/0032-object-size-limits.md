# 0032 - Size limits on objects

- **Status:** accepted (2026-12-30). The learner chose the hardening story; the design and the numbers are Claude's, to be questioned at the defend step. Story: M001-H1f. Closes the decompression limit that ADR 0019 deferred.
- **Context:** objects are compressed with zlib, which can turn one kilobyte into about one megabyte. JoAT decompressed an object completely before it looked at the header or the hash, so a small damaged or hostile file in `objects/` could use up all memory, also in `fsck`. This matters more once objects come from other people (the hub, M003).
- **Options:**
  1. **Trust the header, and stop there.** It stops an object that expands to more than it declares, but the header is hostile too: it can declare 100 GB.
  2. **The header, and a fixed limit per kind (chosen).** Both checks need only the first 32 bytes.
  3. **Stream everything and never hold an object in memory.** The real answer for large files, but `diff`, `merge`, `add` and `checkout` all work on whole contents today. A larger, separate story.
  4. **A setting.** There is no configuration file yet, and a repository that only some people can read is what these stories try to prevent.
- **Decision:**
  - **Limits:** a file (blob) 512 MiB, a folder (tree) 128 MiB, a commit 1 MiB. A commit that follows its own rules stays below 128 KiB.
  - **Reading** parses the header first, refuses a size over the limit (`ErrTooLarge`), and then decompresses at most one byte more than declared. More or less than declared is `ErrCorrupt`, as before. Memory grows with the data that really arrives, not with the size the header claims.
  - **Writing** uses the same limits, so nothing can be stored that cannot be read back.
  - **`add`** looks at the size of every file before it reads or stores any, and refuses the whole command if one is too large. A file that grows in between is caught when it is read.
  - **`fsck`** reports an object over the limit as a problem and goes on with the others.
- **Consequences:** files over 512 MiB cannot be stored, and an object over the limit in an old repository can no longer be read. Reading a blob near the limit still takes that much memory and more, because the buffer is copied as it grows.
- **Known gaps:**
  - `status` and `hash-object` still read a working file completely, whatever its size.
  - The limit is per object. Many objects just under it can still fill a disk; a server needs a quota as well.
  - The index, `HEAD`, branch files and the merge record are read without a limit.
- **Revisit if:** people need larger files (then stream them, option 3), or objects arrive over a network (M003).
