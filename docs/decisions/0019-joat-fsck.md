# 0019 - `joat fsck`: check the repository

- **Status:** accepted (2026-12-21); learner delegated Sprint 3 coding. Story: M001-H1a (the first part of the hardening story M001-H1).
- **Context:** several ADRs (0011, 0013, 0014, 0015, 0017) say "a later `fsck` checks this". Commands trust what they read only as far as they need to; nothing looks at the whole repository. After a crash, a copy to another disk, or a hand edit, there is no way to ask "is it all still there and intact?".
- **Options and choices:**
  1. **Read only.** `fsck` never repairs and never deletes (not even leftover temp files). **Recommended.** Repair is a different, riskier command.
  2. **What counts as a problem** (exit status 1, every problem printed first): an object whose bytes do not match its ID, header or size; a tree or commit that does not follow its format; a tree entry, commit tree or commit parent that is missing or of the wrong kind (file entry must be a blob, folder entry a tree, commit tree a tree, parent a commit); a branch that is corrupt, or whose commit is missing or not a commit; a HEAD that is corrupt or detached; an index that is corrupt, or an entry whose blob is missing or not a blob. **Recommended.**
  3. **What is only a note** (exit status 0): objects not reachable from any branch or the index (normal after a refused or interrupted command), and unexpected files in `objects/` (leftover `tmp-*` files, strays). **Recommended.** Reachability starts from branches and the index, not from HEAD alone, so work on other branches is not "unreachable".
  4. **How.** One pass reads and verifies every stored object once (`store.List`, then `KindOf` and `ReadObject`); trees and commits are decoded and their pointers checked against the map of what exists (no second read); then the roots; then a reachability walk with a visited set. **Recommended.** Not chosen: following only from the branches (would miss damage in unreferenced objects, and cannot count them).
  5. **Limits.** Memory is one decompressed object at a time plus a map of IDs and kinds (about 100 bytes per object). No time or size cap and no zlib-bomb guard (a decompressed size limit is a separate store change, deferred). **Recommended for now.**
  6. **Output.** `checked N objects (b blobs, t trees, c commits)`, then `problem: ...` lines (escaped like `status`), then notes, then `no problems found` or an error. **Recommended.**
- **Decision:** `store.List`, a new package `internal/fsck`, and the command `joat fsck`.
- **Consequences:** a corrupt repository is now detectable. `fsck` does not check that blobs hold what the working folder expects (that is `status`), commit history order or dates, or file names inside trees beyond what `tree.Decode` already enforces.
- **Acceptance criteria (M001-H1a):**
  - A healthy repository (two commits, a subfolder, two branches) and an empty one report no problems and the right counts.
  - Each of these is found, with a message naming it: missing blob, tree and commit; a corrupt object; a branch naming a blob, naming nothing, or corrupt; corrupt HEAD; corrupt index; an index entry naming a missing blob; a tree whose folder entry is a blob.
  - An unreachable object and a stray file are reported as notes, not problems.
  - `joat fsck` prints the report and fails (non-zero) when there are problems; outside a repository, or with an argument, it refuses.
  - `store.List` returns sorted IDs and lists strays; a missing `objects/` is an empty store.
- **Revisit if:** we add packfiles (ADR 0009: `fsck` must then verify packs), merges, or want `fsck --repair`, `--unreachable` listing or a decompression limit.
