# 0039 - A repository that someone else made

- **Status:** accepted (2026-12-31). Found by the security review that closes M001; the design is Claude's, to be questioned at the defend step. Story: M001-H2. Changes ADR 0026 (`merge --abort`).
- **Context:** a project can arrive with its `.joat` folder, as an archive or on a shared disk. Everything in it is then chosen by its maker. The review found two ways to harm the person who runs a command there:
  - `joat repack` followed links. With `.joat/packs` as a link it deleted every file named `tmp-*` in the folder behind it. With `.joat/objects` as a link to another project's objects, it moved those into its own pack and deleted them there. Links at other places let `commit` and others create or change files outside.
  - `joat merge --abort` deleted every file that `MERGE_STATE` lists, without a copy. A forged record can name a file that the person creates later.
- **Options for links:** (1) resolve links and check that they stay inside; more rules, and a race between check and use; (2) check before each access, easy to forget in a new command; (3) **refuse the whole repository, in the one function that every command calls to find it (chosen).**
- **Options for the record:** (1) compare its list with the commits; the maker controls those too; (2) refuse if a file was edited, which breaks the promise that `--abort` always gets you out; (3) **store a copy first (chosen).**
- **Decision:**
  - `repo.Check` refuses if `.joat` itself, `objects`, `packs`, `refs` or `refs/heads` is not a plain folder, or if `HEAD`, `index`, `lock`, `MERGE_STATE` or `OPERATION` is there and is not a plain file. That covers symbolic links, junctions and pipes. A new fixed file or folder in `.joat` must be added to its lists.
  - Storing an object refuses a link in the place of one of the 256 folders in `objects`. Listing never entered those. A branch file must be a plain file.
  - Before `merge --abort` changes anything, the content of every file that it will replace or delete is stored, if no readable copy exists yet. The command prints the ID of each such file. If a copy cannot be stored, or the stored one is damaged, it stops and says to move the file away.
  - Two searches whose time grew with the square of the input are now lookups: many spellings of one name in the index, and the list in `MERGE_STATE`.
- **Consequences:** nobody can keep `.joat`, or the objects, somewhere else with a link. `--abort` reads each file it replaces, and discarded edits stay in the repository as objects that nothing points at.
- **Known gaps:**
  - The check comes once, at the start. A program that runs on the same computer at that moment can still swap a folder for a link.
  - A pipe in the place of one loose object makes a command that reads it wait for ever.
  - Files in `.joat` other than branches are read without a size limit (ADR 0032).
  - `joat cat-file` prints a blob as it is, as `git cat-file` does. A blob from someone else can hold control sequences for the terminal. Send it to a file if in doubt.
- **Revisit if:** the hosting service (M003) opens repositories of others on a server, or someone needs `.joat` on another disk.
