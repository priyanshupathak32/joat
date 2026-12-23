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
  - Binary text (ADR 0018's rule), more than 1 MiB on a side, or a diff table over the ADR 0018 cap is an error. The function never guesses.
- **Consequences:** `diff.Merge3` is pure (strings in, strings out). A marker line that lacks a final newline in the source gains one inside a conflict.
- **Known gaps:** repeated lines can be aligned in a way a person would not choose; no rename or moved-block handling; no whitespace-insensitive mode; common lines at the edges of a conflict are not pulled out of it.
- **Revisit if:** conflicts are larger than they need to be, or a clean merge ever produces text a person finds wrong.
