# 0005 - JoAT blob object format

- **Status:** accepted (2026-12-16)
- **Context:** M001-B needs a content-addressed object store. The format fixes object IDs, so changing it later changes every ID. Git's own format (SHA-1, `blob <size>\0` header, zlib, `objects/xx/yyyy`) was reproduced by hand in lesson M001-L1 and is the reference.
- **Options and choices:**
  1. Hash: SHA-256 (already in the backlog; SHA-1 is broken for collisions). Hash input is a header plus the content, not content alone. **Chosen: header + content.** Content-only would give a blob and any other object type with identical bytes the same ID.
  2. Header: `blob <size>\0` followed by the bytes, as in Git. The type and length are part of what is hashed.
  3. Compression: **zlib** (`compress/zlib` in the Go standard library). Plain files were the alternative; adding compression later would change the stored bytes (not the IDs), so it is cheap to defer, but zlib is little extra code now.
  4. Path: `objects/<first 2 hex chars>/<remaining 62 hex chars>`, which keeps directories small.
  5. Line endings: **store bytes verbatim**, no CRLF/LF conversion. IDs are therefore predictable; the same text with CRLF vs LF has different IDs.
- **Decision:** a blob's ID is `sha256("blob " + decimal size + "\0" + content)` in lowercase hex. The stored file is the zlib compression of that same header + content, at the path above.
- **Consequences:** the format is documented and testable against known vectors. Text files edited on Windows and Linux may get different IDs until a normalisation policy exists. Not Git-compatible (see ADR 0003).
- **Revisit if:** line-ending differences cause real pain, a second object type (tree, commit) needs a different header layout, or we decide to support Git import/export.
- **Update (2026-12-30):** a blob is at most 512 MiB ([ADR 0032](0032-object-size-limits.md)).
