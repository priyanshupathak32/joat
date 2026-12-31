# 0038 - Packs: many objects in one file

- **Status:** proposed (2026-12-31). Story: M002-P1; built in M002-P2 to P6. The learner chose the phase; the design is Claude's, to be questioned at the defend step.
- **Context:** every object is a file of its own ("loose"). That is simple and safe, but 10,000 small files cost 10,000 opens, a block of disk each, and two versions of one file share nothing. The hosting phase (M003) also needs one file that holds many objects, to send them.
- **What must stay true:** an object ID is still `sha256(header + body)` and is checked at every read (ADR 0005). At every moment, whatever is killed, each object that could be read before can still be read. The size limits (ADR 0032) hold for packs too.

## Options and choices

1. **One file or two.** Git has a `.pack` and a separate `.idx`. Two files can disagree, or one can be missing after a crash. **Chosen: one file with its index at the end**, so that one rename makes the whole pack appear. Cost: the index cannot be replaced without writing the pack again.
2. **What goes in.** (a) Only what branches, index and an unfinished merge reach, deleting the rest, as `git gc` does. There is no reflog here, so an object that nothing points at may be the only trace of a lost commit; and a command that only adds objects (`hash-object -w`) runs without the lock, so its object could be deleted while it is new. (b) **Chosen: every readable object; nothing is ever thrown away.** The command is therefore called `joat repack` and not `gc`. Deleting unreachable objects is a separate decision for later.
3. **Many packs or one.** **Chosen: `repack` always makes one pack of everything**, old packs included. Lookup stays fast without a cache, at the price of writing everything again each time. Several packs still have to work: a crash, or a file held open on Windows, can leave an old one behind.
4. **When.** Only when the person runs it. No automatic run: it takes time and needs the lock.
5. **Which copy is read.** Loose first, then each pack. If a copy is damaged, the next one is tried; the first error is reported only if no copy is good. So a damaged packed object can be repaired by adding the file again: a loose copy wins.
6. **Deltas** (M002-P5): an object may be stored as "copy these bytes from that object, insert these". **The base must be an earlier object in the same pack**, given by its position. That makes cycles impossible and a pack complete by itself. Chains have at most 32 steps, and only bodies up to 16 MiB take part, on writing and on reading, which bounds the work for a hostile pack.

## Format, version 1

File: `.joat/packs/pack-<checksum>.pack`. Numbers are big endian; `uvarint` is the variable-length number of Go's `encoding/binary`, shortest form only.

```
header    "JOATPACK"  version uint32 = 1  count uint32
entries   type byte (1 blob, 2 tree, 3 commit; 17, 18, 19 the same as a delta)
          uvarint  size of the body
          uvarint  size of the compressed data
          [delta only] uvarint  distance back to the start of the base entry
          zlib data
index     fan-out: 256 x uint32, number of IDs whose first byte is <= i
          count x ID (32 bytes), sorted, no duplicates
          count x position of the entry (uint64), in the same order
trailer   sha256 of everything before it (32 bytes)
```

The place of the index follows from the file size and the count, so no pointer to it can lie. The checksum in the trailer is also the name. A normal read does not check it, because that would mean reading the whole file; the object's own ID is checked instead. `fsck` and `repack` do check it.

## Order of `joat repack`

Under the operation lock (ADR 0029), refused while a checkout or merge is unfinished as for every other command that takes it.

1. Delete temp files in `packs/` of earlier runs.
2. List the loose objects and all IDs of the old packs. Read each object (which checks it) and write it to `packs/tmp-*`. One that has no readable copy is left where it is, and reported.
3. Sync the temp file and close it. **Open it again and read every object from it**, with its hash, and the checksum.
4. Rename it to its final name and sync the folder.
5. Delete each loose object whose ID is in the new pack.
6. Delete each old pack of which every ID is in the new pack.

A stop before step 4 leaves the old state and a temp file. A stop after it leaves duplicates, which are harmless, and the next `repack` removes them. If the new pack would be the same as the only existing one, nothing is written.

**Readers without the lock** (`status`, `log`, `diff`) can run at the same time. They look for the loose file first and for packs second, and the pack exists before the loose file goes. If a listed pack is gone when it is opened, the list is read again. On Windows a file that is held open may not be deletable: then it stays, `repack` says so, and the next run removes it.

**Writers without the lock** (`hash-object -w`, `write-tree`): writing an object that is already stored does nothing today. With packs that is a danger only if the copy it relied on disappears, and `repack` never removes the last copy.

## Limits for a pack made by somebody else

- The count must fit the file size before anything is allocated for it. The index is read by position, not loaded, except by `fsck` and `repack`.
- A position must point between the header and the index. The compressed data must end before the index.
- Body sizes have the limits of ADR 0032, checked before unpacking; unpacking stops one byte after the declared size.
- A delta may only produce its declared size, and may only copy from inside its base.

## Consequences
- `fsck` must look at every copy of an object, not only at the first good one (M002-P6).
- An older `joat` does not know packs: after `repack` it reports objects as missing. There is no release yet, so no version check is added now.
- `repack` needs free disk space for a second copy of everything.

## Known gaps
- After a power failure the promise needs the rename of step 4 to reach the disk before the deletions of step 5. The folder is synced where the system can do that; Windows cannot, and there it depends on the file system.
- Nothing is ever deleted, so a repository with abandoned large files stays large.

## How it will be tested
Round trips against the loose store as the reference; a stop before every change of `repack`, simulated and with a killed process, after which every object must be readable; damaged and hostile packs from a table and from fuzzing; size and speed, loose against packed, with the method of ADR 0035.

## Revisit if
Repacking everything takes too long (then several packs, by age), unreachable objects take too much space (then deletion with a waiting period), or the network phase needs packs whose bases are elsewhere.
