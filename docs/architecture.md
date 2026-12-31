# JoAT architecture at a glance

Diagrams are [Mermaid](https://mermaid.js.org/); GitHub renders them in the browser. Everything under "Built" matches the code at the time of writing (checked against the imports and functions in `cmd/joat` and `internal/`). Diagram 5 is built as well, and so are 3a and 3b (Sprints 3 and 4). Diagrams 6 and 7 are a map from [ADR 0012](decisions/0012-platform-roadmap-and-service-boundaries.md), not built.

## Built

### 1. Packages and who imports whom
Arrows point from the importer to the package it uses (generated from `go list` on 2026-12-23, Sprint 5; `remove` added 2026-12-28, `operation`, `pack` and `repack` 2026-12-31). There are no cycles. `pack`, `textsafe`, `diff` and `oplock` import no other JoAT package, and `store` only `pack`; `mergestate` (the record of an unfinished merge) is separate so that `commit` and `checkout` can respect it without importing `merge`; `operation` is the record of a running checkout or merge, from which an interrupted one is undone (ADR 0036); `crashtest` and `packtest` (not shown) are used only by tests; `tree` sits on top of `index` and `store`, `commit` on top of `tree` and `refs`, `checkout` on top of `commit` and `status`, and `merge` on top of `checkout` (it reuses checkout's safety code) and `commit` (the graph and the merge base).

```mermaid
flowchart TD
    cli["cmd/joat<br/>command line"]
    stage["stage<br/>joat add"]
    oplock["oplock<br/>one writing command at a time"]
    remove["remove<br/>joat rm"]
    status["status<br/>joat status"]
    checkout["checkout<br/>joat checkout, RequireClean, Change, undo"]
    merge["merge<br/>joat merge: fast-forward, three-way"]
    fsck["fsck<br/>joat fsck"]
    viz["viz<br/>joat viz (Mermaid output)"]
    diff["diff<br/>line diff for joat diff"]
    index["index<br/>staging file"]
    repo["repo<br/>init, find the root"]
    store["store<br/>blob, tree and commit objects, loose and packed"]
    pack["pack<br/>format of a pack file, deltas"]
    repack["repack<br/>joat repack"]
    textsafe["textsafe<br/>safe printing of names"]
    tree["tree<br/>folder listings, joat write-tree"]
    commit["commit<br/>commit objects, joat commit, graph, merge base, log walk"]
    refs["refs<br/>HEAD and branch files, lock"]
    mergestate["mergestate<br/>MERGE_STATE file"]
    operation["operation<br/>OPERATION file"]

    cli --> stage
    cli --> oplock
    cli --> remove
    cli --> status
    cli --> checkout
    cli --> merge
    cli --> fsck
    cli --> viz
    cli --> diff
    cli --> index
    cli --> repo
    cli --> store
    cli --> textsafe
    cli --> tree
    cli --> commit
    cli --> refs
    merge --> checkout
    merge --> commit
    merge --> tree
    merge --> index
    merge --> refs
    merge --> repo
    merge --> textsafe
    merge --> diff
    merge --> store
    merge --> mergestate
    merge --> operation
    checkout --> mergestate
    checkout --> operation
    cli --> operation
    cli --> repack
    repack --> operation
    repack --> pack
    repack --> store
    repack --> tree
    store --> pack
    operation --> refs
    operation --> store
    commit --> mergestate
    commit --> diff
    commit --> textsafe
    mergestate --> index
    mergestate --> store
    checkout --> status
    checkout --> commit
    checkout --> tree
    checkout --> index
    checkout --> refs
    checkout --> repo
    checkout --> store
    checkout --> textsafe
    fsck --> commit
    fsck --> tree
    fsck --> index
    fsck --> refs
    fsck --> store
    fsck --> textsafe
    viz --> commit
    viz --> tree
    viz --> index
    viz --> refs
    tree --> index
    tree --> store
    commit --> tree
    commit --> index
    commit --> refs
    commit --> store
    refs --> index
    refs --> repo
    refs --> store
    remove --> checkout
    remove --> commit
    remove --> store
    remove --> status
    remove --> index
    remove --> repo
    remove --> textsafe
    stage --> index
    stage --> repo
    stage --> store
    stage --> textsafe
    status --> index
    status --> commit
    status --> tree
    status --> repo
    status --> store
    status --> textsafe
    index --> repo
    index --> store
    repo --> textsafe
```

### 2. What is on disk
`joat init` creates `.joat/` with `objects/`, `refs/heads/` and a `HEAD` file ([repo.Init](../internal/repo/repo.go)). `objects/` fills when you `add`, `hash-object -w`, `write-tree` or `commit` ([ADR 0005](decisions/0005-blob-object-format.md)); `index` appears on the first `add` ([ADR 0006](decisions/0006-index-format.md)). `HEAD` names the current branch ([ADR 0014](decisions/0014-commit-object-refs-and-head.md)); `refs/heads/main` appears with the first commit. `packs/` appears with the first `joat repack`, which moves every object into one pack and then deletes the other copies ([ADR 0038](decisions/0038-packs.md)); reading looks for a loose file first, then in the packs.

```mermaid
flowchart LR
    project["project folder"]
    work["your files<br/>working folder"]
    joat[".joat/"]
    objects["objects/<br/>ab/cdef... one file per object<br/>zlib of 'kind size NUL bytes'<br/>named by SHA-256"]
    packs["packs/<br/>pack-CHECKSUM.pack<br/>many objects in one file"]
    index["index<br/>joat-index 1<br/>mode id path, sorted"]
    head["HEAD<br/>ref: refs/heads/main"]
    refs["refs/heads/main<br/>newest commit ID<br/>main.lock only while committing"]

    lock["lock<br/>empty; held by the running command"]
    project --> work
    project --> joat
    joat --> objects
    joat --> packs
    joat --> index
    joat --> head
    joat --> refs
    joat --> lock
```

### 3. What `joat add` and `joat status` do
`add` copies content into the object store and records it in the index. `status` never writes: it reads the last commit's tree and the index, hashes working files, and compares both pairs (ADR 0011, amended). `commit` turns the index into trees and a commit object, then moves the branch under a lock (ADR 0014); if the branch moved meanwhile it fails and the new commit stays unreferenced. `log` reads the branch tip, loads every reachable commit through all parents with `commit.LoadGraph`, and prints them children before parents (ADR 0015, amended by ADR 0022); `merge-base` uses the same graph to find the best common ancestor of two branches. Neither writes.

```mermaid
sequenceDiagram
    actor U as you
    participant C as cmd/joat
    participant S as stage
    participant O as store (objects/)
    participant I as index (.joat/index)
    participant W as status
    participant K as commit
    participant R as refs

    U->>C: joat add notes.txt
    C->>S: Add(project, args)
    S->>S: check path rules, refuse links and outside paths
    S->>O: WriteBlob(bytes)
    O-->>S: blob ID (same bytes, same ID, no rewrite)
    S->>I: Set(path, mode, ID), Write (atomic rename)
    S-->>C: result
    C-->>U: added notes.txt

    U->>C: joat status
    C->>W: Compute(project)
    W->>R: ReadTip (HEAD, branch, last commit)
    W->>O: tree.Flatten(last commit's tree)
    W->>I: Read
    W->>W: index vs last commit, then walk the folder and hash each file
    W-->>C: added, changed, removed, modified, deleted, untracked
    C-->>U: report

    U->>C: joat commit -m "msg"
    C->>K: Do(repo, author, message, now)
    K->>I: Read, then tree.Build (trees into objects/)
    K->>O: write the commit object
    K->>R: Update(main, expected parent, new commit)
    R->>R: take main.lock, check the branch, rename over it
    K-->>C: branch and new ID
    C-->>U: [main] id subject
```

### 3a. Branches, checkout, diff, fsck, viz (Sprint 3)
`branch` creates a second file under `refs/heads/` holding the same commit ID (ADR 0016). `checkout` refuses unless the tree is clean, then changes the working folder, then the index, and writes `HEAD` last (ADR 0017). Before the first change it records what it is doing in `.joat/OPERATION` and deletes that at the end, so an interrupted checkout can be undone with `joat checkout --abort` (ADR 0036). A merge without conflicts does the same, with `joat merge --abort`. If either fails while it is still running, it puts everything back by itself; if that fails too, the record stays and the message names the `--abort` command. `checkout -b` keeps the new branch if only the switch fails (ADR 0028). `diff` compares working files with the index, or with `--staged` the index with the last commit, with a tested line-diff package (ADR 0018). `fsck` only reads: it checks every object's hash, every pointer and the index, and reports damage as problems and oddities as notes (ADR 0019). `viz` prints the commit graph, and with `--objects` the trees, blobs and index, as Mermaid text (ADR 0020).

Commands that write take the operation lock `.joat/lock` first; a second one fails at once instead of waiting (ADR 0029).

### 3b. What `joat merge` does (Sprints 4 and 5)
`merge` decides from the commit graph (ADR 0022), then either does nothing, moves the branch forward (ADR 0023) or combines two lines of work file by file (ADR 0024), and line by line inside a text file both sides changed (ADR 0025). Where the lines overlap it stops with conflict markers, to be finished with `joat commit` or undone with `joat merge --abort` (ADR 0026). Refusals are checked before the first file changes; the branch pointer always moves last. A merge without conflicts that is interrupted before that is undone with the same `joat merge --abort`, from its record in `.joat/OPERATION` (ADR 0036).

```mermaid
flowchart TD
    start["joat merge branch"] --> q1{"is the branch's commit<br/>the current commit or one of its ancestors?"}
    q1 -- yes --> up["Already up to date<br/>nothing is written"]
    q1 -- no --> q2{"is the current commit<br/>an ancestor of the branch?"}
    q2 -- yes --> ff["fast-forward<br/>clean tree and branch preflight,<br/>then the record OPERATION,<br/>files and index (checkout.Change),<br/>then the branch moves"]
    q2 -- no --> q3{"merge base"}
    q3 -- "none, or two equally good" --> refuse1["refuse<br/>nothing changes"]
    q3 -- "one" --> combine["combine base, ours and theirs<br/>one path at a time (merge.Combine)"]
    combine -- "deleted on one side, file against folder,<br/>binary or too large" --> refuse2["refuse, naming the paths<br/>nothing changes"]
    combine -- "text changed on both sides" --> lines{"do the changed<br/>lines overlap?"}
    lines -- yes --> marks["write conflict markers and MERGE_STATE<br/>the branch does not move"]
    marks --> fix["edit, joat add, joat commit<br/>(two parents)"]
    marks --> del["delete the file, joat rm, joat commit<br/>(resolve by deleting)"]
    marks --> abort["joat merge --abort<br/>restore what the merge changed"]
    lines -- no --> mc
    combine -- "no conflicts" --> mc["write the trees and a merge commit<br/>(two parents, ours first),<br/>then the record OPERATION,<br/>files and index (checkout.Change),<br/>then the branch moves to the merge commit"]
```

### 4. The states a file moves through
`joat status` now compares twice (ADR 0011, amended for M001-D3): the index against the last commit ("To be committed": new, modified, deleted) and the working folder against the index ("Not staged"), then lists untracked files. A path can be in both of the first two groups. The diagram shows the life of one file.

```mermaid
stateDiagram-v2
    [*] --> Untracked: file created
    Untracked --> Staged: joat add
    Staged --> Modified: edit after add
    Modified --> Staged: joat add again
    Staged --> Deleted: file removed after add
    Deleted --> StagedDeletion: joat rm
    Committed --> StagedDeletion: joat rm (also deletes the file)
    StagedDeletion --> [*]: joat commit
    Staged --> Committed: joat commit (status then shows nothing to commit)
    Committed --> Modified: edit after commit
```

## The object graph, then the plans

### 5. The object graph
Blobs, trees ([ADR 0013](decisions/0013-tree-object-format.md)), commits and a branch file ([ADR 0014](decisions/0014-commit-object-refs-and-head.md)) all exist. This is the picture a future `joat viz` would draw from real data (see the backlog).

```mermaid
flowchart LR
    ref["refs/main"] --> c2["commit B"]
    c2 --> c1["commit A"]
    c2 --> t2["tree<br/>root folder"]
    c1 --> t1["tree<br/>root folder"]
    t2 --> b1["blob<br/>a.txt v2"]
    t2 --> b2["blob<br/>b.txt"]
    t1 --> b0["blob<br/>a.txt v1"]
    t1 --> b2
    classDef built fill:#dff5e1,stroke:#2e7d32,color:#1b1b1b
    classDef planned fill:#fff3cd,stroke:#b58900,color:#1b1b1b
    class b0,b1,b2,t1,t2,ref,c1,c2 built
```

Everything in this diagram exists. Note `b.txt` is one blob shared by both snapshots; that sharing is what content addressing buys.

### 6. Phase order (ADR 0012, planned)
Each phase must meet the depth bar before the next starts. Only M001 is under way, and only its first half.

```mermaid
flowchart LR
    M1["M001<br/>Local VCS"] --> M2["M002<br/>Pack, Rust candidate"]
    M2 --> M3["M003<br/>Hub: HTTP, Postgres"]
    M3 --> M4["M004<br/>Pull requests"]
    M4 --> M5["M005<br/>CI and runner"]
    M5 --> M6["M006<br/>Web UI"]
    M6 --> M7["M007<br/>Security gates"]
    M7 --> M8["M008<br/>Observability"]
    M8 --> M9["M009<br/>Artifacts and deploy"]
    classDef active fill:#dff5e1,stroke:#2e7d32,color:#1b1b1b
    classDef todo fill:#eeeeee,stroke:#777777,color:#1b1b1b
    class M1 active
    class M2,M3,M4,M5,M6,M7,M8,M9 todo
```

### 7. Where the service boundaries would fall (planned)
Modular monolith until a component has a different trust boundary, language, scaling need or release cycle. The first two splits are the CI runner (runs untrusted code) and the Rust pack tool. Nothing here exists yet.

```mermaid
flowchart TB
    subgraph mono["One Go deployable (modular monolith)"]
        hub["Hub API and VCS core"]
        pr["Pull requests"]
        ui["UI API"]
        gate["Policy gate"]
    end
    runner["CI runner<br/>separate: untrusted code"]
    pack["Pack tool in Rust<br/>separate: language"]
    pg[("Postgres")]
    cache[("Redis or Valkey<br/>after a Postgres-only baseline")]
    web["Web UI, TypeScript"]

    web --> ui
    hub --> pg
    pr --> pg
    hub -.-> cache
    hub -- subprocess first --> pack
    pr --> gate
    gate -- job request, result --> runner
```

## How to check these against the code
- Package graph: `grep -rn "joat/internal" cmd internal --include=*.go | grep -v _test` lists every import used in diagram 1.
- On-disk layout: run `joat init` in an empty folder, then `joat add` a file, and list `.joat/`.
- Diagram 3b: follow `merge.Merge` and `mergeThreeWay` in [internal/merge/merge.go](../internal/merge/merge.go); the combine rule is `Combine` in [threeway.go](../internal/merge/threeway.go). The conflict path is in [merge.go](../internal/merge/merge.go) (`mergeLines`, `stopOnConflicts`, `Abort`).
- Diagram 5 is built (objects in `internal/store`, `internal/tree`, `internal/commit`, the branch file in `internal/refs`). Diagrams 6 and 7 are plans; they are not evidence of anything built.
