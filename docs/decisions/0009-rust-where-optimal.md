# 0009 - Use Rust where it is the best tool, Go stays the default

- **Status:** accepted (2026-12-17)
- **Context:** the learner wants to be strong in both Go and Rust. CLAUDE.md fixed "Go backend/CLI, TypeScript frontend". Using a second language everywhere would split effort and duplicate code; using it nowhere would not teach it.
- **Options:** (1) Go only; (2) rewrite or "twin" parts of JoAT in Rust for practice; (3) Rust only for components where it is the best fit, each justified in its own ADR. **Chosen: 3.**
- **Decision:**
  - Go remains the default for the CLI, the object store, the index and all glue.
  - A part moves to Rust only if at least one holds: (a) it parses untrusted binary input, where memory safety matters (packfiles, network protocols); (b) it is CPU- or memory-bound byte-level work where a Go baseline has been measured and is too slow or allocates too much (delta compression, diff, large-file chunking); (c) it must be a small, dependency-free native binary or library.
  - Rule of thumb: write the Go version first as the baseline and test oracle, measure, then decide. Skip the Go version only for (a), where there is nothing to measure.
  - Each Rust component gets its own ADR (what, why Rust, interface, how it is tested against the Go side). The first interface is a subprocess with a documented stdin/stdout format; FFI only if measurement demands it.
  - Candidates (none committed): packfile writer/reader with delta compression, diff engine. Revisit when M001 (local VCS) is done.
  - Tooling: Windows Application Control blocks native test runs, so Rust is built and tested in a Docker `rust` container, like Go (ADR 0004). `scripts/eval.ps1` gains `cargo fmt --check`, `cargo clippy -D warnings`, `cargo build` and `cargo test` when a `Cargo.toml` exists. CI gets the same job.
  - Learning: a Rust Book story (M002-R1) and a first "hello" crate with the full eval (M002-R2) come before any real component. Not before Sprint 2, so Go is not displaced.
- **Consequences:** two toolchains to maintain, a process boundary to design and test, more CI time. In return: a real, defensible reason for each Rust line and a Go reference implementation to compare against.
- **Revisit if:** no component meets the criteria after M001 (then drop Rust from this project and practise it in a separate exercise repository), or the process boundary proves too costly.
