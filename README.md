# JoAT - Jack of All Technologies

An integrated developer platform built from scratch in Go, as a two-year, free-first learning project: build the infrastructure that builds, ships and operates software.

> **Status:** early. The first VCS pieces work from the command line: `joat init`, `joat add`, `joat rm [--cached] [-r]`, `joat ls-files [-s]`, `joat status`, `joat write-tree`, `joat commit -m`, `joat log [--oneline] [-n N]`, `joat branch [name]`, `joat branch -d <name>`, `joat checkout [-b] <branch>`, `joat checkout --abort` (undoes a checkout that was interrupted; switching to an existing branch, or a merge without conflicts, that fails while running puts everything back by itself if it can, and otherwise names the `--abort` command to run later), `joat diff [--staged]`, `joat fsck`, `joat repack` (moves all objects into one file), `joat viz [--objects] [-n N]`, `joat merge [-m msg] <branch>` (up to date, fast-forward, or a merge commit; changes to different lines of a text file are combined, overlapping ones get conflict markers, other conflicts are refused), `joat merge --abort` (after conflicts or an interruption), `joat merge-base <branch> <branch>`, `joat hash-object [-w]` and `joat cat-file` (staging, status, trees, commits and history of the current branch work).

## Goal
Learn backend, systems and infrastructure engineering by building the interesting parts of a developer platform, and integrate mature tools where rebuilding them teaches little.

| Subsystem | Purpose | Status |
|-----------|---------|--------|
| JoAT VCS | Local version-control engine (content-addressed objects, index, commits, history) | In progress: repository init, blob, tree and commit object store (SHA-256), staging index, `joat add`, `joat rm`, `joat ls-files`, `joat status`, `joat write-tree`, `joat commit`, `joat log`, `joat branch` (list, create and delete), `joat checkout`, `joat merge` with a line-level three-way merge, `joat diff`, `joat fsck`, packs (many objects in one file, made by `joat repack`; every command reads them), `joat viz` (Mermaid diagram of commits, branches and objects), a lock-protected branch pointer, and a repository lock so that only one writing command runs at a time |
| JoAT Hub | Remote repositories and collaboration | Planned |
| JoAT CI | Workflows, runners, builds and tests | Planned |
| JoAT Deploy | Container-based deployment | Planned |
| JoAT Observe | Logs, metrics, traces, alerts | Planned |
| JoAT Shield | Auth, secrets, isolation | Planned |

Git interoperability (import and export in both directions) is not in the first milestone but is planned for the future; see [ADR 0003](docs/decisions/0003-defer-git-interoperability.md).

## Diagrams
[`docs/architecture.md`](docs/architecture.md) has Mermaid diagrams (rendered by GitHub): package graph, what is on disk, the `add` and `status` flows, file states, and the planned phases and service boundaries. Built and planned parts are labelled separately. There is no graphical interface yet; the web UI is a later phase.

## Principles
Free tools only, local-first, correctness before optimisation, tests for failure paths, security as a design requirement, and every meaningful decision written down.

## Working on it
- **Language:** Go (backend and CLI), TypeScript (later frontend). Rust is planned only for components where it is the best fit (see ADR 0009); the only Rust so far is a "hello" crate in `rust/hello` that proves the toolchain (format, lint, build, test in eval and CI); no real component exists yet.
- **Process:** one-week agile sprints, roadmap in [`docs/agile/BACKLOG.md`](docs/agile/BACKLOG.md). Current state is in [`PROGRESS.md`](PROGRESS.md); decisions are in [`docs/decisions/`](docs/decisions/).
- **Quality gate:** every story goes through critic -> fix -> eval. Run the eval locally with `powershell -File scripts/eval.ps1` (gofmt, vet, build, tests, and for the Rust crate fmt, clippy, build, test). On Windows machines that block freshly built executables, tests run in a Docker Go container that the script starts and stops itself. CI runs the same checks (gofmt, vet, build, tests with the race detector) on Linux, Windows and macOS for every push and pull request.
- **Try it:** `bash scripts/demo.sh` builds JoAT and goes through the whole workflow in a temporary folder; CI runs it on Linux, Windows and macOS. What is checked, and what is missing: [docs/m001-local-vcs.md](docs/m001-local-vcs.md).
- **Benchmarks:** `powershell -File scripts/bench.ps1` measures the work of the main commands in a container, and `-Against <commit>` compares them with an older version. Results, method and limits: [docs/benchmarks](docs/benchmarks/README.md).

## Roadmap (planned, not built)
Local version control first, then a hosting service, pull requests, CI with a separate runner, a web UI, security gates, observability, and artifacts/deploy. Each phase resembles a familiar tool (Git, GitHub, GitHub Actions, Prometheus, Terraform and so on) and must meet a written depth bar (tests, a measured result, failure-mode tests) before the next starts; see [ADR 0012](docs/decisions/0012-platform-roadmap-and-service-boundaries.md). Only the local version-control commands listed above exist today.

## Requirements
Go 1.27+. Docker Desktop is optional (only for running tests on locked-down Windows machines).

## Limits
One file may have at most 512 MiB, and the list of names in one folder at most 32 MiB (some 300,000 files). `joat diff` and the line-level merge work on files of at most 1 MiB, and less when very many lines changed. See [ADR 0032](docs/decisions/0032-object-size-limits.md).

## License
[MIT](LICENSE).
