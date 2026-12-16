# 04 - The staging index in Go (M001-C1)

Session 2026-12-16. Code written by Claude; this note explains it. Code: `internal/index/index.go`. Format: ADR 0006.

## What the index is
A sorted list of `path -> blob ID` that says what the next commit will contain. Lesson 01: a commit points at a tree, a tree points at blobs. The index is the draft of that tree, built one `joat add` at a time. File: `.joat/index`.

```
joat-index 1
100644 <64 hex> README.md
100644 <64 hex> src/main.go
```

## Go ideas
- **Maps (`map[string]Entry`)** are dictionaries. A map must be created with `make` before writing (a nil map panics on write). **Iteration order is random on purpose**, so anything written to disk must be sorted first (`Entries()` does).
- **Struct with a private field + constructor:** `entries` is lower-case, so only this package can change it. All writes go through `Set`, which validates. That is how the package guarantees "every entry in an `Index` is valid".
- **Pointer receivers:** `func (ix *Index) Set(...)` operates on the caller's index, not a copy.
- **Closures as values:** the sort comparison and the `corrupt` helper are functions stored in variables.
- **Variadic `args ...any`:** accepts any number of arguments, like `fmt.Printf`.
- **`strings.SplitN(line, " ", 3)`** keeps spaces inside the last field (the path). `Fields` would break names like `my file.txt`.
- **`strings.CutSuffix`** returns the string without the suffix and whether it was there; used to demand a final newline.
- **Wrapping with `%w`** (again): `ErrCorrupt` stays testable with `errors.Is` while the message names the bad line.

## Design points to defend
1. **Never trust a file you did not just write.** `Read` runs every line through the same validation as `Set`, and rejects unsorted or duplicate paths, a missing final newline (truncation) and CRLF. A hand-edited or cloned index cannot smuggle in `../../x`.
2. **Paths are a security boundary.** Rejected: empty parts, `.`/`..`, absolute paths, backslashes, NUL/newline/CR, colons, anything inside `.joat` (any letter case), parts ending in a dot or space, and `JOAT~1`. Reason: on Windows `.joat.` and `JOAT~1` name the same folder as `.joat`, and a colon can name an NTFS data stream or a drive. Git fixed the same class of bug as CVE-2019-1353. The first version missed this; the critic found it.
3. **Atomic write:** temp file, `Sync`, `Rename`, so a crash leaves the old index or the new one. Mode set to 0644 (`CreateTemp` defaults to 0600).
4. **Missing index = empty index**, not an error: a fresh repository has nothing staged.
5. **API shape:** `(*Index).Write(repoDir)` instead of `Write(repo, entries)`, because entries only enter through validated `Set` or `Read`, so the data is already valid and sorted.

## Deferred (also in the sprint file)
Windows reserved names (`CON`, `NUL`) and case-only or Unicode-normalisation duplicates (decide at checkout); no locking, so two simultaneous `joat add` runs can lose an update, and Windows can refuse the rename while another process holds the file (C2/C3).

## Questions to answer in your own words
1. Why does `Entries()` sort, when a map already holds the entries?
2. Why does `Read` re-validate everything instead of trusting `Write`?
3. Why is `.joat.` (with a trailing dot) rejected as a path?
4. What would break if `Set` were skipped and code wrote into `entries` directly? (Hint: lower-case field.)

## Answer key (tutor-written 2026-12-16; learner studies, then restates in own words)
1. Go map iteration order is random on purpose; sorting makes the written file deterministic and satisfies `Read`'s order check.
2. The index file is outside input (hand-edited, truncated, cloned); `Write` only guards what this program writes.
3. Windows drops trailing dots and spaces, so `.joat.` resolves to the `.joat` folder and would reach repository internals.
4. Validation would be skipped, storing bad paths, modes or IDs; the private field plus `Set` enforces the rules.
