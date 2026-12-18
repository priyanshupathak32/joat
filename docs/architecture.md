# JoAT architecture at a glance

Diagrams are [Mermaid](https://mermaid.js.org/); GitHub renders them in the browser. Everything under "Built" matches the code at the time of writing (checked against the imports and functions in `cmd/joat` and `internal/`). Diagram 5 mixes both and colours each part. Everything else under "Planned" is a map from [ADR 0012](decisions/0012-platform-roadmap-and-service-boundaries.md), not built.

## Built

### 1. Packages and who imports whom
Arrows point from the importer to the package it uses. There are no cycles; `store` and `textsafe` import no other JoAT package, and `tree` sits on top of `index` and `store`.

```mermaid
flowchart TD
    cli["cmd/joat<br/>command line"]
    stage["stage<br/>joat add"]
    status["status<br/>joat status"]
    index["index<br/>staging file"]
    repo["repo<br/>init, find the root"]
    store["store<br/>blob and tree objects"]
    textsafe["textsafe<br/>safe printing of names"]
    tree["tree<br/>folder listings, joat write-tree"]

    cli --> stage
    cli --> status
    cli --> index
    cli --> repo
    cli --> store
    cli --> textsafe
    cli --> tree
    tree --> index
    tree --> store
    stage --> index
    stage --> repo
    stage --> store
    stage --> textsafe
    status --> index
    status --> repo
    status --> store
    status --> textsafe
    index --> repo
    index --> store
    repo --> textsafe
```

### 2. What is on disk
`joat init` creates `.joat/` with `objects/` and `refs/` ([repo.Init](../internal/repo/repo.go)). `objects/` fills when you `add`, `hash-object -w` or `write-tree` ([ADR 0005](decisions/0005-blob-object-format.md)); `index` appears on the first `add` ([ADR 0006](decisions/0006-index-format.md)). `refs/` is empty until commits exist.

```mermaid
flowchart LR
    project["project folder"]
    work["your files<br/>working folder"]
    joat[".joat/"]
    objects["objects/<br/>ab/cdef... one file per object<br/>zlib of 'kind size NUL bytes'<br/>named by SHA-256"]
    index["index<br/>joat-index 1<br/>mode id path, sorted"]
    refs["refs/<br/>empty until M001-D"]

    project --> work
    project --> joat
    joat --> objects
    joat --> index
    joat --> refs
```

### 3. What `joat add` and `joat status` do
`add` copies content into the object store and records it in the index. `status` never writes: it hashes working files and compares them with the index (ADR 0011).

```mermaid
sequenceDiagram
    actor U as you
    participant C as cmd/joat
    participant S as stage
    participant O as store (objects/)
    participant I as index (.joat/index)
    participant W as status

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
    W->>I: Read
    W->>W: walk the folder, hash each file
    W-->>C: staged, modified, deleted, untracked
    C-->>U: report
```

### 4. The states a file moves through
These are the four groups `joat status` reports today. There is no commit yet, so "staged" is as far as a file gets.

```mermaid
stateDiagram-v2
    [*] --> Untracked: file created
    Untracked --> Staged: joat add
    Staged --> Modified: edit after add
    Modified --> Staged: joat add again
    Staged --> Deleted: file removed after add
    Deleted --> [*]
    Staged --> Committed: M001-D (not built)
```

## Built and planned

### 5. Today and the next object types
Blobs and trees exist (`joat write-tree`, [ADR 0013](decisions/0013-tree-object-format.md)). M001-D2 adds commits (a snapshot plus parent), and then `refs/` holds branch names. This is the picture a future `joat viz` would draw from real data (see the backlog).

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
    class b0,b1,b2,t1,t2 built
    class ref,c1,c2 planned
```

Green: exists. Yellow: planned. Note `b.txt` is one blob shared by both snapshots; that sharing is what content addressing buys.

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
- Diagram 5 is built only where green (blobs and trees, in `internal/store` and `internal/tree`); commits and refs are plans. Diagrams 6 and 7 are plans; they are not evidence of anything built.
