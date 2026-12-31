# 0016 - `joat branch`: list and create branches

- **Status:** accepted (2026-12-21). The learner delegated the coding for Sprint 3 and asked for it to continue; choices below are the recommended ones, to be questioned at the defend step. Story: M001-B1.
- **Context:** ADR 0014 stores each branch as one file, `refs/heads/<name>`, holding a commit ID, and HEAD names the current one. Only `main` can be made today (by committing). A branch is therefore a cheap name for a commit. This story adds creating and listing them. Switching (`checkout`) is the next story, M001-B2, because it must also rewrite the index and the working files and deserves its own critic loop.
- **Options and choices:**
  1. **Command shape.** `joat branch` lists; `joat branch <name>` creates at the current commit. No flags (no delete, rename or start point yet). **Recommended.** Not chosen: `-b`/`-d` flags now (each needs its own safety rules, such as refusing to delete the current branch).
  2. **List format.** One name per line, sorted bytewise, the current branch marked with `* ` and the others with two spaces. Names are printed through `display` (terminal safe). The list shows only branches that have a file, so a repository with no commits lists nothing (HEAD may name a branch that does not exist yet). **Recommended.**
  3. **Names.** Exactly the `refs.ValidBranch` rule (one path component; no `.lock` suffix; no leading dash). Names with `/` stay refused until a story needs them. **Recommended.**
  4. **Creating.** The new branch points at the commit the current branch points at. Refuse when: the name is invalid; the branch exists; the current branch has no commits yet (nothing to point at). The write goes through `refs.Update(repo, name, "", id)`, so two creators of one name cannot both win and a crash leaves at worst a `.lock` file. **Recommended.**
  5. **Reading the list.** Read `refs/heads`, ignore `*.lock` files and anything that is not a regular file or has a name `ValidBranch` refuses (a stray folder, a hand-made file); every listed branch file must hold a valid commit ID or the command fails as corrupt, naming the branch. The listing does not check that the commit object exists (a later `fsck`, M001-H1). **Recommended.**
  6. **Creating does not switch.** HEAD is unchanged. **Recommended.**
- **Decision:** as above. New in `refs`: `List(repoDir)` and `Create(repoDir, name)`. New command `joat branch [name]`.
- **Consequences:** branches exist but cannot be used until `checkout`; a commit on a new branch is only possible after editing HEAD by hand. Case-only duplicates (`Dev`, `dev`) are two branches on Linux and one on Windows/macOS, the same gap as file names (M001-H1).
- **Acceptance criteria (M001-B1):**
  - `refs.List`: empty for a fresh repository; returns created branches sorted; ignores `.lock` files, directories and invalid names; fails naming the branch when a file is corrupt.
  - `refs.Create`: refuses invalid names, an existing branch, and a current branch with no commits; on success the file holds exactly `<id>\n`; two concurrent creators of one name: exactly one succeeds.
  - `joat branch` lists with `*` on the current branch; `joat branch name` creates and prints `created branch <name> at <short id>`; HEAD unchanged; wrong argument counts and dash-leading names give a usage or invalid-name error; names are terminal safe.
  - Needs a repository (clear error outside one).
- **Revisit if:** we add delete/rename/start point, hierarchical names, or Git import (ADR 0003).
- **Known gaps (deferred to M001-H1, critic r1):** Windows reserved device names (`con`, `nul`) are not refused as branch names (the same gap exists for file names); the branch list ignores write errors to stdout (no sticky writer).
- **Update (2026-12-30):** the known gap about case-only duplicates of branch names is handled by [ADR 0030](0030-names-that-differ-only-in-case.md).
- **Update (2026-12-30):** the known gap about Windows reserved names is handled by [ADR 0031](0031-windows-reserved-names.md).
