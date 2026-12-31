# 0033 - Memory budget for walks and `fsck`

- **Status:** accepted (2026-12-31). The learner asked to widen the sprint; the choice of story and the design are Claude's, to be questioned at the defend step. Story: M001-H1h. Closes a known gap of ADR 0032.
- **Context:** ADR 0032 limits one object. Many objects just under the limit could still use up memory, because three places kept something for every object they had opened: the walk through a commit's folders kept the decoded list of every folder above the current one, `viz --objects` did the same, and `fsck` kept a copy of the ID behind every entry and a line of text for every problem.
- **Options for the walk:**
  1. **A new limit on what is held at one moment.** Precise, but it refuses commits that worked before, and it is one more number to explain.
  2. **Charge a folder to the existing limits when it is loaded (chosen).** The limits (a million entries, 256 MiB of paths) stay as they are; before, an entry counted only when the walk reached it, so the folders above the current one were mostly not counted. A walk that finishes has the same total of entries either way.
  3. **Read a folder again after each subfolder.** Holds almost nothing, but reads a folder with a thousand subfolders a thousand times.
- **Options for `fsck`:** walk again from disk for the reachability pass (half the memory, twice the reading), or keep positions in the sorted list of IDs (chosen: 4 bytes for each entry instead of 80).
- **Decision:**
  - **`tree.Flatten`** adds all entries of a folder, and the length of all their paths, before it goes into the first subfolder. Paths of folders now count as well as paths of files.
  - **`viz --objects`** counts one edge for each entry of a folder before it goes deeper.
  - **`fsck`** keeps at most 1,000 problems about entries of folders as text and counts the others. The report says how many are not shown, the total includes them, and the command fails. Problems about damaged objects, commits, branches, `HEAD` and the index are never left out: each of those costs a file or a line on disk.
- **Measured** (2026-12-31, Linux container, peak heap, repositories of about 9 MB on disk):

  | Repository | Before | After |
  |---|---|---|
  | walk through 30 nested folders of 30,000 long names | 1384 MB | 412 MB, refused |
  | `fsck`, 12 folders of 300,000 names, all files missing | 1574 MB | 99 MB |
  | `fsck`, the same, all files present | 552 MB | 134 MB |

- **Consequences:** a commit whose file and folder paths together pass 256 MiB is now refused; before, only the paths of files counted. When many entries are missing, `fsck` no longer names all of them.
- **Known gaps:**
  - One walk can still take some 400 MB. A merge does several walks and keeps their results. A server needs lower limits (M003).
  - `fsck` keeps some 150 to 200 bytes for every stored object (estimated, not measured), so its memory still grows with the number of files in `objects/`.
  - The index is still read without a limit (ADR 0032).
- **Changed by M002-P6 (ADR 0038):** objects in packs cost their maker only a few bytes, so problems about them share the limit of 1,000 with those about folder entries.
- **Revisit if:** objects arrive over a network (M003), or a real project reaches one of the limits.
