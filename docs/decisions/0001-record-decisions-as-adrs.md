# 0001 - Record decisions as ADRs and progress in PROGRESS.md

- **Status:** accepted (2026-12-14)
- **Context:** every Claude session starts with an empty context window. `JOAT_MASTER_PLAN.md` is git-ignored (private, local-only), so history and decisions in it are not versioned or visible to a fresh clone.
- **Decision:** committed files carry continuity: `PROGRESS.md` (current state), `docs/decisions/NNNN-*.md` (one ADR per meaningful decision), `docs/agile/` (backlog, sprints). The master plan stays the private charter and curriculum.
- **Consequences:** a session needs only CLAUDE.md + PROGRESS.md + the active sprint file to resume. Master plan and committed files can drift; PROGRESS.md wins on current state.
- **Revisit if:** the master plan is made public or the repo gets collaborators.
