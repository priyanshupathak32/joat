# 0010 - A study guide at the end of every sprint

- **Status:** accepted (2026-12-17); the length and the required sections are replaced by ADR 0037 (2026-12-31)
- **Context:** work is continuous, but the learner needs to understand the whole project, code included, without relying on chat history or on having followed each session. PROGRESS.md is state for the next Claude session; sprint files are logs. Neither teaches.
- **Options:** (1) keep per-story learning notes only; (2) one growing document edited every sprint; (3) one self-contained guide per sprint, each building on the previous, plus a cumulative glossary and decision index. **Chosen: 3.**
- **Decision:**
  - At the end of each sprint (and after any significant milestone) Claude writes `notes/study-guides/sprint-N.md`. It is the single source of truth for the project as of that sprint, written for a reader who knows nothing: no earlier chat, no earlier guide needed to follow it.
  - Required sections: what the project is and where it stands; the architecture with diagrams; the tech stack and why; a code tour per package (what each file does, the non-obvious Go or Rust explained, how to run and read the tests); every decision made (link to the ADR, the options we did not choose and what they would have cost); known weaknesses, deferred work and why; a glossary (cumulative); self-check questions with answer keys and small exercises; "how to verify this yourself" commands; what comes next and why.
  - Sprint N+1's guide starts from sprint N's: it restates the essentials in a short recap and links back, so each guide stands alone but the series builds.
  - Facts in the guide are checked against the code and the last eval run; unverified claims are marked as such (CLAUDE.md maturity rule).
  - Per-story learning notes (`notes/learning/`) stay as working notes; the guide is the consolidated, cleaned version.
  - Stored in the git-ignored `notes/` folder (ADR 0007), because it contains answer keys. The learner backs it up.
  - Definition of Done for a sprint: the study guide exists and the learner has read it (end-of-sprint review).
- **Consequences:** more Claude time at sprint end (roughly one long writing session), but understanding no longer depends on chat. The guide can go stale if code changes after it is written; each guide names the commit it describes.
- **Revisit if:** the guides stop being read, or the learner wants them published (then strip the answer keys and move them to `docs/`).
