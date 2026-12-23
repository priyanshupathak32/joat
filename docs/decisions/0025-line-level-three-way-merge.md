# 0025 - Line-level three-way merge

- **Status:** accepted (2026-12-23). The learner asked Claude to do the whole sprint; every choice here is Claude's, to be questioned at the defend step. Story: M001-M4a. Builds on ADR 0018 (line diff).
- **Context:** `joat merge` (ADR 0024) treats a file as one value, so two people editing different lines of one file conflict. Combining them needs a merge of the text.
- **Options:**
  1. **diff3 from two line diffs (chosen).** Diff base to ours and base to theirs with the existing LCS diff, then combine the changed regions of base. Small, pure, no new dependency.
  2. Call an external `diff3` or `git merge-file`. Not present on every machine, and the point of the project is to build it.
  3. Patience or histogram diff first, for better alignment of repeated lines. Better results on moved code, much more to build; can replace the diff underneath later.
- **Decision:**
  - A region changed by one side is taken. A region changed the same way by both is taken once.
  - Different changes that **overlap or touch** are a conflict. Changes to neighbouring lines often depend on each other, so refusing to guess is safer than joining them.
  - Conflicts are written as `<<<<<<< ours`, `=======`, `>>>>>>> theirs`, using CRLF when the conflicting lines do. The base section (git's `diff3` style) is not shown.
  - Binary text (ADR 0018's rule), more than 1 MiB on a side, or a diff table over the cap (below) is an error.
  - **The same edit must land in the same place.** Among repeated lines a diff can put an insert or delete at several equally good spots. If the two sides pick different ones, a shared edit is applied twice with no conflict (found by the critic, twice). So a merge trims only the ending that all three texts share, and among equally short diffs it keeps each base line at the first possible place on both sides. This is tested (100,000 random shared edits among repeated lines), not proven.
- **Consequences:** `diff.Merge3` is pure (strings in, strings out). The diff table covers everything from the first change to the shared ending, capped at 16 million cells (about 4,000 lines); beyond that the merge refuses. A marker line that lacks a final newline in the source gains one inside a conflict.
- **Known gaps:** **a clean merge can still be wrong.** Two cases are known. (1) Moved lines: if both sides move a line to different places it ends up twice, and if one moves it while the other deletes it, it stays; a swap of two neighbouring lines against a delete can silently drop the delete. (2) A further edit on one side that adds or removes another repeated line right beside a shared edit: base `b`, ours `a b`, theirs `b a b N` gives `a b a b N` cleanly. In the review's comparison `git merge-file` made the same mistake in most of these, but it reports a conflict for some, including the simple swap. Check a merged file before relying on it. Repeated lines can be aligned in a way a person would not choose. Two sides that differ only in the final newline look identical inside the markers. A CRLF file can get LF markers if the conflicting lines have no line ending. No rename handling; no whitespace-insensitive mode; common lines at the edges of a conflict are not pulled out of it.
- **Revisit if:** conflicts are larger than they need to be, or a clean merge ever produces text a person finds wrong.
