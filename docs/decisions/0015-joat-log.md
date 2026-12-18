# 0015 - `joat log`: walking and printing history

- **Status:** proposed (2026-12-18), waiting for the learner's decision. Recommendations are marked **Recommended**. Story: M001-E.
- **Context:** commits now exist (ADR 0014) and each names its parent, so the history of a branch is a chain: newest commit, its parent, that commit's parent, and so on until a commit with no parent. `joat log` walks that chain and prints it. It is also the first command that reads *many* commits, and the commits are untrusted data (a damaged or hand-made object store must not crash it, loop or print terminal escape codes). Today only `joat cat-file <id>` shows a commit, and you need the ID first.
- **Options and choices:**
  1. **Which commits to visit.**
     - (a) **Follow the first parent only. Recommended.** A commit may list up to 16 parents (ADR 0014), but JoAT cannot create a commit with more than one yet (no merge). Following the first parent is a plain loop, needs no memory beyond the current commit, and shows exactly the branch's own line of history. A commit with more than one parent is printed with a `Merge:` line naming the others, so extra parents are visible, not silently hidden.
     - (b) Visit every ancestor in time order, skipping ones already seen (what Git does). Correct for merges, but needs a queue ordered by commit time and a set of seen IDs, and nothing can produce a merge yet. Not chosen now.
  2. **Output: stream, do not collect. Recommended.** Each commit is printed as soon as it is read, so memory use does not grow with the length of history. If a parent is missing or damaged part-way, the commits already printed stay on the screen and the command then fails with a clear error naming the commit it was trying to read, and exits non-zero. (Collecting first would show nothing at all for a repository with one bad old commit.)
  3. **Command shape: `joat log [--oneline] [-n <count>]`. Recommended.** No argument shows the whole history of the current branch. `-n` takes a whole number of at least 1 and stops after that many commits. `--oneline` prints one line per commit. Anything else (an unknown option, `-n 0`, `-n abc`, a stray argument) is a usage error, and nothing is read. Starting from a given commit ID or branch (`joat log <id>`) is left for later, when there is more than one branch to choose from.
  4. **Default format. Recommended.** One block per commit, newest first, separated by a blank line:
     ```
     commit <64-hex id>
     Merge: <id> <id>            (only when there is more than one parent)
     Author: <name> <<email>>
     Date:   <weekday month day hh:mm:ss year +hhmm>

         <message, every line indented four spaces>
     ```
     The date is shown **in the zone stored in the commit** (the writer's own clock, which is what the stored `+hhmm` is for), not in the reader's zone, so the same history prints the same text on every machine. Empty lines in the message stay empty (no trailing spaces).
     `--oneline` prints `<first 12 hex characters of the id> <first line of the message>`. Twelve characters of a 256-bit ID are enough to tell commits apart in any history this project will see; the function that shortens an ID is the same one the learner writes in M001-L2 (`hexid.Short`), and until it exists a one-line helper inside the log code does the same, to be swapped later.
  5. **Terminal safety. Recommended.** Name, email, subject and every message line go through the same `display` check as `status` and `cat-file`: text with control characters, format characters or invalid UTF-8 is shown in Go quoted form. A commit message cannot move the cursor, clear the screen or reverse text.
  6. **No commits yet. Recommended.** On a branch with no commits `joat log` prints `No commits yet on branch <name>.` and exits successfully. An empty history is a normal state, not an error. A branch file naming a missing object or an object that is not a commit is an error (the same rule as `status`, ADR 0011 amendment, through `commit.ReadTip`).
  7. **Where the code lives. Recommended.** `commit.Walk(repoDir, startID, limit, visit)` in package `commit` reads one commit at a time through the checked `commit.Read` (so a blob or tree where a commit should be is a clear error) and calls `visit(id, commit)`; it stops when `visit` returns an error, when `limit` commits were visited, or at a commit with no parent. All formatting stays in `cmd/joat`. The walk is read-only: no locks, no writes. It reads the branch once, so a commit made while it runs is not shown.
  8. **No cycle check, and why.** An object's ID is the hash of its content, including its parent's ID, so a commit cannot be its own ancestor. A hand-made loop would need a hash collision. The walk therefore needs no "seen" set. (If it ever follows several parents, option 1b, it will need one for shared ancestors.)
- **Acceptance criteria:**
  - After three commits, `joat log` prints three blocks, newest first, each with the right ID, author, date (in the stored zone) and indented message; the oldest has no `Merge:` line; with a fixed clock the whole output is an exact string in a test.
  - `-n 2` prints the two newest; `-n 1` prints one; `-n` larger than the history prints everything; `-n 0`, `-n abc`, `-n` with no number, `-n 2 -n 3`, an unknown option and a stray argument are usage errors that read nothing.
  - `--oneline` prints `<12 hex> <subject>` per commit; it combines with `-n`.
  - A multi-line message keeps its blank lines (without trailing spaces); a message with only a subject prints one indented line.
  - A hand-made commit with two parents prints a `Merge:` line naming the second parent, and the walk still follows only the first.
  - A branch with no commits prints the "No commits yet" line and succeeds.
  - Terminal safety: an author name and a message containing an escape character are printed quoted, with no raw escape byte in the output.
  - Damaged history: when the second commit's parent is missing, the newest commit is printed and then the command fails naming the missing object; a parent that is a blob gives a wrong-type error; a branch naming a missing object fails before printing anything.
  - `joat log` outside a repository fails with the usual "not a repository" error and changes nothing; the repository bytes are identical before and after a successful `log`.
  - `commit.Walk` tests: stops at `limit`; stops when `visit` errors and returns that error unchanged; visits in newest-first order; the start commit itself is visited.
- **Consequences:** the first command that can print a lot of text; piping to `head` closes the pipe early, and the command must exit quietly then rather than print an error for the broken pipe (tested by closing the writer). The README command list and the architecture diagrams gain `log`. `joat viz` (M001-V2) will reuse `commit.Walk`.
- **Known gaps (deferred):** no way to start from another commit or branch; no graph drawing; no filtering (by author, date or path); no merge-aware order; no `--format` option; no paging.
- **Revisit if:** merges or more than one branch exist (visit all ancestors, option 1b, and accept a start point), history gets long enough that reading every commit object is slow (a commit-graph cache), or the abbreviated ID needs to be checked for ambiguity.
