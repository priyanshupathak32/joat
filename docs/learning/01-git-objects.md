# 01 - Git objects: blobs and content-addressable storage

Session 2026-12-14. Hands-on in a scratch repo (`git-lab`, outside this repo).

## What was covered
- A hash function gives a fixed-length fingerprint of any input; same input, same output; one changed byte, a different output.
- **Content-addressable storage:** data is stored under a name computed from its content.
- SHA-1 (160 bit, 40 hex chars, practical collision attack since 2017) vs SHA-256 (256 bit, 64 hex chars, none known). Git defaults to SHA-1; JoAT uses SHA-256. See ADR 0003 for the interop consequence.
- `.git` layout: `objects/`, `refs/`, `HEAD`, `config`, `hooks/`, `info/`, `description`.
- `HEAD` holds a **name** (`ref: refs/heads/master`), not a hash. Branch -> commit is a second hop, so committing moves the branch and leaves `HEAD` alone.

## Blob storage algorithm (verified by hand)
1. Read the file bytes (`hello\n`, 6 bytes).
2. Prepend header `blob 6\0`.
3. SHA-1 of header + content is the ID: `ce013625030ba8dba906f756967f9e9ca394464a`.
4. zlib-compress header + content (raw file starts `78 01`).
5. Write to `objects/<first 2 hex>/<remaining 38 hex>` if it does not already exist.

Check: `sha1(b'hello\n')` = `f572d396...` (does NOT match); `sha1(b'blob 6\x00hello\n')` = `ce013625...` (matches).

Why the header: the type is part of the ID, and the size detects truncation.

## Concepts to be able to defend (not yet attempted by the learner)
1. Two files, same contents, different names: how many objects? (One. The ID depends only on content.)
2. Edit one character and store again: what happens to the old object? (Nothing; a new object appears.)
3. Why does immutability help version control? (Tamper-evident, safe to share and cache, cheap integrity checks, no write conflicts.)

## Answer key (tutor-written; learner studies, then must restate in own words)
Verified in `git-lab` with `git cat-file -p` and `git count-objects`.

**Blob questions**
1. One object. `hello.txt` and `copy-of-hello.txt` both appear in the root tree pointing at blob `ce013625...`. Names live in the tree, not in the blob.
2. Nothing happens to it. The new content hashes to a new ID and a new object is written; the old one stays (until garbage collection, if unreferenced).
3. Immutability means an ID always means the same bytes: tamper-evident, safe to share and cache, integrity check is just re-hashing, no write conflicts, history cannot be silently rewritten.

**Study questions**
1. A **tree** is a directory listing. Each line is `mode  type  id  name`, e.g. `100644 blob ce0136... hello.txt` or `040000 tree 65b70c... src`. A file entry points to a blob, a sub-folder entry points to another tree, so trees nest recursively. The tree ID is the hash of this listing, so it covers every name, mode and child ID below it.
2. A **commit** holds: one `tree` (the root snapshot), zero or more `parent` commits, author, committer, timestamps and a message. A tree has no history, authorship or message; the commit adds "who, when, why, and what came before".
3. Four new objects in my test (3 files in 2 folders): the new blob, the new `src` tree, the new root tree, the new commit (loose count went 6 to 10). For 1,000 files in nested folders: 1 blob + one tree per directory on the path from the file to the root + 1 commit. Every other blob and tree is reused by ID. Changing a child changes its ID, which changes the parent's listing, which changes the parent's ID, all the way up.
4. A commit's ID is the hash of its content, so changing anything would make it a different commit; it is immutable. A branch is just a file (`.git/refs/heads/master`) holding one commit ID. Committing creates a new commit whose `parent` is the old tip, then rewrites that one file to the new ID. `HEAD` names the branch, so it does not change. The old commit still exists (`git cat-file -t <old>` = commit).

**Object-count check from the experiment**
| Step | Loose objects | Why |
|------|---------------|-----|
| after `git add` (hello, copy, a, b) | 3 | copy dedupes to the hello blob |
| after first commit | 6 | + root tree, src tree, commit |
| after editing `src/a.txt`, commit | 10 | + new blob, new src tree, new root tree, new commit |

## Mistakes worth remembering
- Predicted `HEAD` contained a hash; it holds a branch name.
- Relative paths: .NET's `WriteAllText` resolves against the process start folder, not PowerShell's `cd`. Check `pwd` and use `Set-Content`.
- Line endings change hashes. JoAT will need an explicit policy.

## Reading for next session
- Pro Git ch. 10: 10.1 Plumbing and Porcelain, 10.2 Git Objects, skim 10.3 Git References (https://git-scm.com/book/en/v2).
- MIT Missing Semester, Version Control (Git) lecture, the data model section (https://missing.csail.mit.edu/).
- A Tour of Go: Basics and Flow control (https://go.dev/tour/).

## Study questions for next session
1. What does a **tree** object contain, and how does it point to files and sub-folders?
2. What does a **commit** contain that a tree does not?
3. Change one file in a project of 1,000 files and commit: how many new objects are created? (Hint: which trees change?)
4. Why does a branch move when you commit, but a commit never changes?

## Resource log
| Resource | Section | Why | Learned | Unclear |
|----------|---------|-----|---------|---------|
| Pro Git | ch. 10 | objects, refs | not read yet | - |
| Missing Semester | Version Control | data model | not read yet | - |
| Tour of Go | Basics, Flow control | first Go code | not started | - |
