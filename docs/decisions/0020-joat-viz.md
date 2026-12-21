# 0020 - `joat viz`: the repository as a Mermaid diagram

- **Status:** accepted (2026-12-21); the learner delegated Sprint 3 coding.
- **Context:** M001-V2. Commits, trees, refs and the index now exist, so the object graph can be drawn. This is a learning and debugging aid (see where branches point, why two files share one blob), not the product UI. `docs/architecture.md` already uses Mermaid, which GitHub renders.
- **Options:** (1) Mermaid only; (2) Mermaid and Graphviz DOT; (3) a local web page. **Chosen: 1.** DOT can be added later behind a flag (the graph building is separate from the text format only by being one small function; split it if DOT is ever wanted). A web page needs the TypeScript frontend, which has no story yet.
- **Decision:**
  - `joat viz [--objects] [-n N]` prints one `flowchart BT` (children above parents' arrows point child -> parent, newest at the top).
  - Default: commits reachable from every branch (all parents, so a merge commit shows both), one node per commit (`8 hex<br/>first line`), a rounded node per branch pointing at its commit, and a `HEAD` node pointing at the current branch. HEAD on a branch with no commits is drawn alone, saying so.
  - `-n N` caps the number of commits drawn (default 30, at most 500). Commits are taken breadth first from all branch tips, so every branch shows its newest commits before any branch's old history uses up the cap. A comment line says when commits were left out.
  - `--objects` also draws each drawn commit's tree, subtrees and blobs (a shared blob or tree is one node), and an `index` node with an edge to each staged file's blob. More than 2000 tree/blob/index nodes is an error (`ErrTooBig`), because Mermaid refuses graphs that large anyway.
  - Output is deterministic (sorted branches, ordered walk), built fully in memory and written once, so an error never leaves half a diagram.
  - Safety: branch names, commit messages and file names are repository content, possibly hostile. Every label passes through `label`: letters, digits, spaces and `.,_-/:+=@!?'()` pass; everything else (quotes, brackets, `<`, `>`, `#`, `|`, backticks, `;`) becomes a numeric entity (`#34;`), which Mermaid renders as that character without treating it as syntax; control and format characters and invalid UTF-8 become `?`; labels are cut at 40 characters. Node ids are only hex and fixed prefixes. Only the first line of a message is used.
- **Consequences:** read-only, no locks. A concurrent commit can make the picture one commit stale, never wrong. Not drawn: unreachable commits, detached HEAD (refused by `refs.Head` for now).
- **Acceptance criteria:**
  1. Empty repository: a valid diagram with a HEAD node and no edges.
  2. Two commits and two branches: both commit nodes, the parent edge, both branch nodes and HEAD -> current branch.
  3. `-n` limits commits and says so; above 500 is an error.
  4. A merge commit draws every parent.
  5. `--objects` draws trees, blobs (shared content once) and the index.
  6. Hostile message, branch or file name cannot add nodes, edges, tags or comments.
  7. A corrupt branch or object is an error with no partial output.
  8. Bad arguments (repeats, `-n 0`, `-n +2`, unknown words) are usage errors with no output.
- **Known gaps / revisit if:** the diagram is not checked by a real Mermaid renderer in CI (only by string assertions; render a sample on GitHub by hand); Mermaid's own limits (text size 50,000 characters) can still be hit by `--objects` with long names before the node cap; DOT output; drawing unreachable commits; colour for HEAD's branch. Revisit when merge exists (real merge commits to draw) or when the frontend story starts.
