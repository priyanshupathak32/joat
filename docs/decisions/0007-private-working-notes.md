# 0007 - Keep learning notes and sprint logs out of the repository

- **Status:** accepted (2026-12-16)
- **Context:** the repository is public. Learning notes (with answer keys for the learner's own study) and per-sprint logs are working material for one person, and they grew faster than the code. ADR 0001 had put sprint files under `docs/agile/`.
- **Options:** (1) keep everything committed; (2) delete the notes; (3) keep them locally in a git-ignored `notes/` folder. **Chosen: 3.**
- **Decision:** `notes/learning/` (learning notes) and `notes/sprints/` (sprint files and template) are git-ignored. Committed continuity stays: `PROGRESS.md`, `docs/decisions/`, `docs/agile/BACKLOG.md` (roadmap), README. Critic findings and verification live in PR descriptions and the private sprint log. This amends ADR 0001 for sprint files.
- **Consequences:** less churn and no study material on GitHub. The notes exist only on this machine, so the learner must back up `notes/` (cloud drive or a private repository). Earlier versions of these files remain in the public git history; they contain no secrets, and history was not rewritten.
- **Revisit if:** a collaborator joins and needs the sprint history, or the notes should be published as a learning resource.
