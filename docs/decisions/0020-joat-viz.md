# 0020 - `joat viz`: the repository as a Mermaid diagram

- **Status:** accepted (2026-12-21); the learner delegated Sprint 3 coding.
- **Context:** M001-V2. Commits, trees, refs and the index now exist, so the object graph can be drawn. This is a learning and debugging aid (see where branches point, why two files share one blob), not the product UI. `docs/architecture.md` already uses Mermaid, which GitHub renders.
- **Options:** (1) Mermaid only; (2) Mermaid and Graphviz DOT; (3) a local web page. **Chosen: 1.** DOT can be added later behind a flag. A web page needs the TypeScript frontend, which has no story yet.
- **Decision:**
  - `joat viz [--objects] [-n N]` prints one `flowchart TB`. Edges point from child to parent, so with `TB` (top to bottom) the newest commit is drawn at the top and the root commit at the bottom; HEAD is above its branch, the branch above its commit.
  - Default: commits reachable from every branch (all parents, so a merge commit shows both), one node per commit (`first 8 hex<br/>first line of the message`), a rounded node per branch pointing at its commit, and a `HEAD` node pointing at the current branch. HEAD on a branch with no commits is drawn alone and says so.
  - `-n N` caps the commits drawn (default 30, at most 200). Commits are taken breadth first from all branch tips, by generation, not by date. When there are more distinct tips than N, the branches sorted last get no commit; they are still drawn, pointing at a `MORE` node ("older commits not shown"), and so does every drawn commit whose parent was cut. The truncation is therefore visible in the rendered picture, not only in a comment.
  - `--objects` also draws each drawn commit's tree, subtrees and blobs (shared content is one node), and an `index` node with an edge to each staged file's blob.
  - Size limits are Mermaid's defaults: at most 500 edges and 45,000 characters (Mermaid refuses 50,000). Going over is `ErrTooBig` ("lower -n or leave out --objects"). The edge count is checked before each edge is written, so a repository with a huge tree costs bounded work. Node names are short aliases (`c1`, `t2`, `b3`, `br0`); the real ID appears only as its first 8 characters in the label.
  - Output is deterministic (sorted branches, tree and index entries, ordered walk), built fully in memory and written once, so an error never leaves half a diagram.
  - Safety: branch names, commit messages and file names are repository content, possibly hostile. Every label passes through `label`: letters, digits, spaces and `.,_-/+=@!?'()` pass; everything else (quotes, brackets, braces, `<`, `>`, `#`, `%`, `|`, `:`, `;`, `&`, backticks) becomes a numeric entity (`#34;`), which Mermaid renders as that character without treating it as syntax; control and format characters and invalid UTF-8 become `?`; labels are cut at 40 characters. The colon is escaped because Mermaid pre-processes lines shaped like `style x: ... #...;`. Only the first line of a message is used. Node names are fixed prefixes plus a number, never repository text.
- **Consequences:** read-only, no locks. A concurrent commit can make the picture one commit stale, never wrong. Not drawn: unreachable commits, detached HEAD (refused by `refs.Head` for now). A repository with more than about 300 files cannot be drawn with `--objects` at all (edge limit).
- **Acceptance criteria:**
  1. Empty repository: a valid diagram with a HEAD node and no edges.
  2. Two commits and two branches: both commit nodes, the parent edge, both branch nodes and HEAD -> current branch.
  3. `-n` limits commits and the rendered picture shows a `MORE` node; a branch whose commit is cut is still drawn. Above 200 is an error (a usage-time error, before the repository is opened).
  4. A merge commit draws every parent.
  5. `--objects` draws trees, blobs (shared content once) and the index.
  6. Hostile message, branch, folder or file names cannot add nodes, edges, tags or comments (tested for all four, in node labels, tree edges and index edges).
  7. A corrupt branch, commit, parent, tree or index is an error with no output.
  8. More than 500 edges or 45,000 characters is `ErrTooBig` with no output.
  9. Bad arguments (repeats, `-n 0`, `-n +2`, unknown words) are usage errors with no output.
- **Known gaps / revisit if:** the output is checked by string assertions, not by a real Mermaid renderer (look at a sample on GitHub by hand); the 500-edge limit is Mermaid's default and can be raised by a site, but we do not know the viewer's setting; DOT output; drawing unreachable commits; colour for HEAD's branch; per-branch history (`-n` is a total, not per branch). Revisit when merge exists (real merge commits to draw) or when the frontend story starts.
