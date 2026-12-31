# 0038 - Packs: many objects in one file

- **Status:** proposed (2026-12-31). Story: M002-P1; built in M002-P2 to P6. The learner chose the phase; the design is Claude's, to be questioned at the defend step.
- **Context:** every object is a file of its own ("loose"). That is simple and safe, but each small file takes at least a block of the disk, and two versions of one file share nothing. The hosting phase (M003) also needs one file that holds many objects, to send them.
- **What must stay true:** an object ID is still `sha256(header + body)` and is checked at every read (ADR 0005). At every moment, whatever is killed, each object that could be read before can still be read. The size limits (ADR 0032) hold for packs too.

## Options and choices

1. **One file or two.** Git has a `.pack` and an `.idx`, written in an order that makes a crash harmless, and the index can be built again from the pack. **Chosen: one file with its index at the end**, because one rename then makes the whole pack appear and there is no pair to keep in step. Cost: the index cannot be replaced without writing the pack again.
2. **What goes in.** (a) Only what branches, index and an unfinished merge reach; the rest is deleted after a waiting period, as `git gc` does (two weeks by default). There is no reflog here, so an object that nothing points at may be the only trace of a lost commit, and the period needs trustworthy file times. (b) **Chosen: every readable object; nothing is ever thrown away.** The command is therefore called `joat repack` and not `gc`. Deleting unreachable objects is a separate decision for later.
3. **Many packs or one.** **Chosen: `repack` always makes one pack of everything**, old packs included, at the price of writing everything again each time. Several packs still have to work: a crash, a damaged pack, or a file held open on Windows can leave an old one behind. There is no cache of open packs in the first version. Whether a lookup is then fast enough is an assumption that M002-P7 measures.
4. **When.** Only when the person runs it. No automatic run: it takes time and needs the lock.
5. **Which copy is read.** Loose first, then each pack. If a copy is damaged or cannot be opened, the next one is tried; the first error is reported only if no copy is good.
6. **Deltas** ("copy these bytes from that object, insert these") come in M002-P5 as version 2 of the format, with their own description. Fixed now: the base is an earlier object of the same kind in the same pack, so there are no cycles and a pack is complete by itself; both the instructions and the result declare their size; and the total size of all results along one chain is limited, not only the number of steps. Without that last rule a pack of a few megabytes could cost hours: thousands of tiny entries that each unfold a large chain.

## Format, version 1

File: `.joat/packs/pack-<checksum>.pack`, read-only. Numbers are big endian; `uvarint` is the variable-length number of Go's `encoding/binary`, only in its shortest form and only up to 2^63-1.

```
header    "JOATPACK"  version uint32 = 1
entries   type byte (1 blob, 2 tree, 3 commit; every other value is an error)
          uvarint  size of the body
          uvarint  size of the compressed data
          zlib data, exactly that long
index     fan-out: 256 x uint32, number of IDs whose first byte is <= i
          count x ID (32 bytes), sorted, no duplicates
          count x position of the entry (uint64), in the same order
trailer   count uint32
          sha256 of everything before it (32 bytes)
```

The count is at the end, so a pack can be written in one go. The place of the index follows from the file size and the count, so no pointer to it can lie. The checksum is also the name.

Two levels of checking:
- **A normal read** checks what it touches: bounds of every position and size, and at the end the object's own ID. It does not read the whole file for the checksum. If the index is damaged, a lookup can miss an object that is there; the answer is then "not found" and not "damaged".
- **The full check** (`fsck`, `repack`) also checks the checksum and that it is the one in the name, the order of the index, and that the entries fill the space between header and index with no gap and no overlap. So no two IDs can share an entry.

## Format, version 2: deltas (M002-P5)

New packs have version 2. Version 1 can still be read, and a repository whose only pack has version 1 is packed again by the next `joat repack`. An entry may now also be a delta: its type is 16 more than the kind (17 blob, 18 tree, 19 commit), and two numbers follow the two sizes:

```
delta     type byte, uvarint size of the body, uvarint size of the compressed data
          uvarint  distance back to the start of the entry of the base
          uvarint  size of the instructions
          zlib data: the instructions
instruction   uvarint n; the length is n / 2, never 0
          n odd    copy that many bytes of the base, from the position in the uvarint that follows
          n even   insert the bytes that follow
```

**Commits are always whole** in packs that JoAT writes (since M002-P7). Readers still accept a commit that is a delta. With deltas `joat log` took ten times as long, and they saved less than 1% ([measured](../benchmarks/README.md)).

**Limits, checked from the sizes before anything is unpacked.** A delta and its base have at most 16 MiB each, because applying one needs both in memory; larger objects are stored whole. The instructions are shorter than the body. At most 32 deltas follow each other. All bodies and instructions of one chain together have at most 64 MiB. The full check also requires that every base is an entry of the pack and has the same kind.

**Finding a base.** The writer keeps the last 10 objects (at most 64 MiB) in memory and takes the one that gives the shortest instructions, if the result is smaller than the whole object compressed. So the order decides. `repack` sorts by kind, then by the name in the first folder that lists the object, then by size, largest first. Versions of one file become neighbours. Git does much the same. The alternative, finding similar content by fingerprints, needs no names, but is harder to explain and to test. Price: `repack` reads every object twice, once for the order.

**How copies are found.** Every 16th position of the base goes into a table of hashes; the new body is searched at every position, and a hit is made longer in both directions. Copies shorter than 16 bytes are never found, those from 31 bytes on always, unless another block has the same place in the table.

**What it costs in safety.** A damaged byte in a base damages every object that builds on it, up to a whole chain and its branches. The limits per object do not limit a whole pack: many tiny entries can each cost 64 MiB of work. So there is a limit for the pack, below.

The numbers 10, 16, 32 and 64 are choices, not measurements; M002-P7 looks at them.

## Order of `joat repack`

Under the operation lock (ADR 0029), and like every command that takes it refused while an interrupted checkout or merge is recorded. A merge that stopped on conflicts does not matter: nothing is thrown away.

1. Create `packs/` if needed and sync `.joat`. Delete temp files of earlier runs in `packs/`.
2. If there is no loose object and at most one pack, stop: nothing to do, unless that pack has an older version of the format. (Whether it is good is a question for `fsck`.)
3. List the loose objects and the IDs of the old packs. Read each object from any good copy and write it to `packs/tmp-*`. One without a good copy is left where it is, and reported. If not one object could be read, nothing is written.
4. Sync and close the temp file. **Open it again, do the full check, and read every object from it, with its hash.**
5. Give it its final name and sync the folder. **If a file of that name exists already**, there are three cases. (Only a regular file counts. A link or a folder of that name stops the run: readers ignore it, so it cannot hold the copy that stays.) Its checksum is right and is its name, and every object in it reads back: keep it and drop the temp file. Its checksum is right but is not its name: somebody renamed another pack, which may hold objects that are nowhere else; stop and report it. Anything else is a damaged copy of the same pack: replace it (on Windows after taking away its read-only mark). If any of this fails, stop here. Then list the packs as a reader does: if the final name is not in the list (for example because the disk ignores letter case and the file there is spelled differently), stop too. *Safe* are the objects that were read, in step 4 or here, from the file that now has the final name.
6. Delete each loose object whose ID is safe. Empty folders stay, because a writer may be about to use one.
7. Delete each old pack that is **not the new one**, passes the full check, and of which every ID is safe. A damaged pack is kept and reported: its list of IDs cannot be trusted.

The rule behind steps 6 and 7: **a copy is deleted only after another copy, which stays, was read and found good in this run.** A stop before step 5 leaves the old state and a temp file. A stop after it leaves duplicates, which are harmless, and the next `repack` removes them.

**Readers without the lock** (`status`, `log`, `diff`, `fsck`). Look for the loose file first, then list the packs. The pack exists before the loose file goes, so this order cannot miss an object that moves. Before any answer other than a good copy ("not found" or "damaged"), the packs are listed again; if the list has changed or a listed pack was gone, the whole lookup is repeated, at most 10 times with a short pause. After that the error says that the packs keep changing, never "not found". Only regular files count as packs, so a broken link cannot cause this. `fsck` lists loose objects before packs, and a listed copy that has vanished is looked up again, not reported.

**Writers without the lock** (`hash-object -w`, `write-tree`). An object written after step 3 is not in the new pack, so step 6 leaves it. One that is "stored already" stays stored, by the rule above.

**Windows.** Handles are closed before anything is deleted. A file that somebody else holds open may not be deletable: it is tried a few times, then it stays, `repack` says so, and the next run removes it.

## What changes in the existing store
- **`WriteObject`** may skip an object only if a loose file exists or a packed copy **reads back correctly**. Otherwise it writes a loose copy, which then wins (choice 5). The same rule decides at its end, when the rename failed because another writer was faster. So `joat add` repairs a file whose packed copy is damaged. Price: `add` unpacks every unchanged file that is packed; to be measured in M002-P7.
- **`Exists`** stays a check of names, for loose and packed objects.
- **`KindOf`** reads a packed object completely before it answers, because the type byte alone is not covered by the ID until the hash is checked.
- **Advice in errors.** Today a damaged object leads to "delete this file, then run `joat add`" (ADR 0036). For a packed copy there is no such file, and the nearest thing to delete is the pack with everything in it. The error says which copies are damaged; a path to delete is named only for a loose file, and for a packed copy the advice is `joat add` alone.

## Limits for a pack made by somebody else

- The count must fit the file size before anything is allocated for it. A lookup reads the index by position and does not load it.
- Fan-out values must be in order and within the count, or the lookup reports damage. A position must point between header and index, and the compressed data must end before the index.
- Body sizes have the limits of ADR 0032, checked before unpacking; unpacking stops one byte after the declared size.
- **Work.** For each delta, count the bytes that its whole chain unfolds, plus 128 times the compressed bytes of the chain. Compressed data can be long and unfold to nothing: empty blocks with code tables took 70 ns for each byte, a copied byte 0.45 ns (measured, Linux container). All deltas of a pack together may have at most 2^40, which is some 10 minutes of unpacking at that speed. This does not count what `fsck` does with a tree after it is unpacked, see the known gaps. The writer stores objects whole when that is used up, so no pack of its own is refused. The full check and `fsck` refuse a pack above it.
- An object in a pack costs its maker only some 50 bytes, not a file. So the argument of ADR 0033, that a problem about a damaged object may be listed because it costs a file, does not hold here: `fsck` lists at most 1,000 problems about packed objects and counts the rest. What it keeps for each object (150 to 200 bytes, ADR 0033) still grows with their number, so one pack may hold at most 5 million objects: about 1 GB for `fsck` for each such pack. (Estimated; to be measured in M002-P6.)

## Consequences
- `fsck` looks at every copy of an object, not only at the first good one (M002-P6). It walks through each pack once, in the order of the file, with the last objects in memory, so most deltas find their base there. It then reads trees and commits once more, each from the copy that it found good and from no other.
- `fsck` keeps at most 50 million pointers between objects in memory (200 MB) and reads the other objects again. A tree of 200,000 entries can be a delta of 40 bytes, so their number is not limited by the size of a pack.
- An older `joat` does not know packs: after `repack` it reports objects as missing. There is no release yet, so no version check is added now.
- `repack` needs free disk space for a second copy of everything.

## Known gaps
- The limit on work is per pack. Many small packs that each stay just below it can still keep `fsck` busy for a long time.
- The limit counts unpacking and copying. `fsck` also reads every line of every tree and looks up its ID, which is slower. A pack of thousands of tiny deltas on one huge tree can keep it busy for an hour or more (estimated, not measured). Its memory stays limited.
- After a power failure the promise needs the new name of step 5 to reach the disk before the deletions of step 6. Linux and macOS: the folder is synced. Windows: Go's standard library offers neither that nor a rename that waits for the disk, so there it depends on the file system. The stake is higher than in ADR 0036: every packed object. To be looked at again before a first release.
- A damaged pack, or a loose object without a good copy, is never deleted. As long as it is there, every `repack` does all its work again, and `fsck` fails. `repack` names the file, and says whether all objects that it lists are safe elsewhere; then the person can move it out of `.joat`.
- A repository with more than 5 million objects cannot be repacked. `repack` counts first and says so before it writes anything.
- Nothing is ever deleted, so a repository with abandoned large files stays large.

## How it will be tested
Round trips against the loose store as the reference; a stop before every change of `repack`, simulated and with a killed process, after which every object must be readable; damaged and hostile packs from a table and from fuzzing; size and speed, loose against packed, with the method of ADR 0035.

## Revisit if
Repacking everything takes too long (then several packs, by age), unreachable objects take too much space (then deletion with a waiting period), or the network phase needs packs whose bases are elsewhere.
