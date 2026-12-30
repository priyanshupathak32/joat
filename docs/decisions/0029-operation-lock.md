# 0029 - One writing command at a time: the operation lock

- **Status:** accepted (2026-12-28). The learner chose the story; the design is Claude's, to be questioned at the defend step. Story: M001-H1b.
- **Context:** the index is read, changed and written back, so two `add`s at once could lose one's work. `checkout`, `merge`, `rm` and `branch -d` check first and act later, and another command could change the repository in between (known gaps of ADRs 0008, 0017, 0023, 0026, 0028). Only moving a branch was guarded (ADR 0014).
- **Options:**
  1. **A file whose existence is the lock** (as for a branch, and git's `index.lock`). Simple and portable, but a crash leaves it behind and a person must decide whether to delete it.
  2. **A lock held by the operating system (chosen).** `flock` on Linux and macOS, an open with share mode 0 on Windows. Both are in Go's standard library, and both end with the process, so a stale lock is impossible.
  3. **A lock inside each package function.** Protects any caller, but the functions call each other, so it needs nesting rules.
- **Decision:**
  - One lock per repository, on the file `.joat/lock`. The file is empty, is created on first use and is never deleted: deleting it would let two processes lock two different files.
  - `cmd/joat` takes it before running a command that writes the index, a branch, HEAD, the merge record or the working folder: `add`, `rm`, `commit`, `checkout`, `merge` (and `--abort`), `branch <name>`, `branch -d`.
  - The others take no lock. `hash-object -w` and `write-tree` only add objects, which is safe at any time. `init` is guarded by creating the folder.
  - **It never waits.** A second command fails at once with `ErrBusy`. On Windows it first retries for about 0.1 s, because a virus scanner that has the file open looks the same.
  - **`status` no longer deletes a leftover merge record.** It runs without the lock, so it could have deleted the record of a merge that had just started. Commands that hold the lock still clean up.
  - The branch lock of ADR 0014 stays: it protects callers that do not go through the command line.
- **Consequences:** the cross-process races listed in ADRs 0008, 0017, 0023, 0026, 0027 and 0028 are closed between joat commands that write. A future server (M003) that calls the packages directly must take the lock itself.
- **Known gaps:**
  - Editors and other programs do not know the lock: a file saved between a check and a write can still be lost.
  - Reading commands can see a half-finished change, for example `status` during a `checkout`.
  - On Windows a reader that has the index open blocks its replacement. The write retries for about 0.1 s; a reader that holds it longer (another program) makes the command fail.
  - A writing command started while `joat init` is still creating `.joat` may see no repository when it takes the lock and one a moment later, and so run without the lock.
  - A Linux joat and a Windows joat on the same folder (WSL, a Docker mount) use different mechanisms, so do not count on them to exclude each other.
  - The lock file must be readable by everyone who uses the repository; a user with a strict umask who creates it first locks others out.
  - Go's standard library has no `flock` on Solaris-like systems, so joat does not build there.
  - It is not a journal: a crash part way through `checkout` still leaves a mixed working folder.
  - On a file system without `flock` support (some network shares), writing commands fail with the system's error.
  - A crash can still leave a branch's own `.lock` file (ADR 0014).
- **Revisit if:** waiting would help scripts, a journal is added, or another program uses the packages.
