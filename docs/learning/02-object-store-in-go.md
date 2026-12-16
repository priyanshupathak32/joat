# 02 - The JoAT object store in Go (M001-B)

Session 2026-12-16. Code written by Claude; this note explains it so the learner can read and defend it while learning Go separately. Code: `internal/store/store.go`. Format decision: ADR 0005.

## The idea in one paragraph
Lesson 01 showed Git storing a file as `hash(header + content)` inside `objects/xx/yyyy`. `store` does exactly that with SHA-256: `WriteBlob` turns bytes into an ID and a file, `ReadBlob` turns the ID back into the same bytes and refuses anything that does not check out.

## Go constructs used, and why
- **Package and module:** the module (`go.mod`, `github.com/priyanshupathak32/joat`) is the whole project; a package is one folder of `.go` files. `internal/` is special: only code inside this module may import it.
- **`[]byte`:** a slice of bytes, Go's type for "arbitrary file content". `string` is for text; conversions between them copy.
- **`sha256.Sum256(b)` returns `[32]byte`** (an array, fixed size), so `sum[:]` is needed to get a slice for `hex.EncodeToString`.
- **Errors are values:** functions return `(result, error)`; you check `if err != nil`. `errors.Is(err, os.ErrNotExist)` asks "is this error, or something it wraps, that one?". `fmt.Errorf("...%w", err)` wraps a cause while adding context; `%w` keeps `errors.Is` working, `%v` would not.
- **Sentinel errors** (`ErrNotFound`, `ErrCorrupt`): exported variables callers can test with `errors.Is`. The CLI and tests rely on that instead of matching message text.
- **`defer f.Close()`:** runs when the function returns, so cleanup cannot be forgotten on an early return.
- **`io.Reader` / `io.Writer`:** tiny interfaces ("something you can read from / write to"). `zlib.NewWriter(&buf)` writes into an in-memory buffer; `main.run` takes an `io.Writer` so tests can capture output instead of printing.
- **Why `zw.Close()` matters:** zlib buffers data; `Close` flushes the last block. Without it the stored object is truncated.

## Design points worth being able to explain
1. **Same content, same ID, so writes are idempotent.** `WriteBlob` checks whether the file exists and does nothing if so. This is the dedupe from lesson 01 (two files with the same bytes = one object).
2. **Atomic write:** write to a temp file in the same directory, `Sync` it to disk, then `Rename` it to the final path. A reader (or a process crash) never sees a half-written object. (This is "never half-written", not full durability: the parent directory is not fsynced, so after a power cut a just-written object can be missing, though not corrupt.) The critic found that the first version skipped `Sync`, so a power cut could leave an empty object that dedupe would then treat as valid forever.
3. **`ReadBlob` does not trust the disk.** It checks: the ID is 64 lowercase hex characters (so `../../x` cannot escape `objects/`), the zlib data decodes, the hash of the decoded bytes equals the ID, the header is `blob <size>`, and `<size>` matches the real length and is written canonically (`5`, not `05`, otherwise two IDs could name one content).
4. **Objects are read-only (0444)** because they are immutable by design (lesson 01, defend question 3). That is why tests replace a corrupted object by deleting it first.
5. **Table-driven tests:** one slice of `{name, input, want}` and a loop with `t.Run`. Adding a case is one line; each case reports separately. The test vectors were computed with `printf ... | sha256sum`, independent of the code under test.

## Review round 1 (critic), summary
- Fixed: dedupe test could not fail (now compares file identity with `os.SameFile`); the CLI had no tests (now `cmd/joat/main_test.go`); no `Sync` before rename; non-canonical size accepted; objects writable; errors lacked context; Windows rename race tolerated.
- Round 2: no blockers or majors. Added a regular-file check on the rename fallback and a concurrent-writers test.
- Deferred (recorded in the sprint file): unfsynced parent directory, dedupe trusting an existing file without validating it, leftover `tmp-*` files after a crash, unbounded decompression size (zip bomb), streaming for huge files, `hash-object -w` creating `./.joat` silently (goes away when `joat init` exists in M001-A).

## Questions to answer in your own words (defend step)
1. Why is the header part of the hash? What would go wrong with content-only hashing?
2. Why write to a temp file and rename instead of writing straight to the final path?
3. Why does `ReadBlob` verify the hash after reading, if the file name already is the hash?
4. What does `%w` do in `fmt.Errorf`, and why does it matter for `errors.Is`?
5. What does a table-driven test buy over five separate test functions?

## Answer key (tutor-written 2026-12-16; learner studies, then restates in own words)
1. The header (type + size) is hashed so a blob and another object type with identical bytes get different IDs, and truncation changes the ID.
2. Writing straight to the final path can leave a half-written object after a crash; rename is atomic, and `Sync` before it puts the data on disk first.
3. The path says what the file should contain, not that it does. Bit rot, partial writes or edits keep the name; re-hashing detects them.
4. `%w` wraps the original error so `errors.Is` can still find it; `%v` only copies text.
5. A new case is one line, each case runs and reports under its own name, and the check logic is written once.
