# 0028 - `joat checkout -b <name>` and `joat branch -d <name>`

- **Status:** accepted (2026-12-28). The choices are Claude's, to be questioned at the defend step. Story: M001-B3. Extends ADR 0016 and ADR 0017.
- **Context:** starting work took two commands, and refused when files were already edited, because `checkout` needs a clean tree. Finished branches could not be deleted.
- **Decision, `checkout -b`:**
  - It creates the branch at the current commit, then points HEAD at it. Files and index are not touched, because both branches name the same commit. **So a dirty tree is allowed,** and staged and unstaged changes come along.
  - It refuses an existing or invalid name, a branch with no commits (as `branch` does) and an unfinished merge (as `checkout` does).
  - The branch file is written before HEAD. If writing HEAD fails, the new branch exists but is not current; the error says so.
- **Decision, `branch -d`:**
  - It deletes only a branch whose commit is the current branch's commit or one of its ancestors. Otherwise commits could become unreachable. There is no force option.
  - It refuses the current branch in any letter case, and under any other name the file system resolves to the same file (a Windows short name). It requires the exact spelling of other branches, also on file systems that ignore case.
  - `refs.Delete` holds the branch's lock and checks again that the branch is not current and has not moved, like `refs.Update`. A commit made to that branch in the meantime is therefore never lost.
  - It prints the commit the branch was at.
- **Alternatives not chosen:** "merged into any branch" as the test (safe too, but the answer then depends on branches the person is not looking at); a `-D` force flag (no recovery command such as a reflog exists yet).
- **Known gaps:** no lock covers HEAD or several branches at once. If another process switches branches or deletes one at the same moment, HEAD can end up on a deleted branch, or two branches that each made the other safe to delete can both go, which leaves their commits unreachable (the objects stay in the store). If another process commits or switches during `checkout -b`, HEAD can name the new branch at the older commit while the index and files are newer; `status` then shows the difference. A crash while deleting can leave a `.lock` file, as with `commit`; if the lock cannot be removed, the error says so. A corrupt branch file makes `branch -d` fail for every branch, as listing does. No start point for `-b`.
- **Revisit if:** a reflog or an operation lock is added, or remote branches exist (M003).
- **Update (2026-12-28):** joat commands that write now exclude each other ([ADR 0029](0029-operation-lock.md)); the gaps above about other joat processes are closed, those about editors and crashes are not.
