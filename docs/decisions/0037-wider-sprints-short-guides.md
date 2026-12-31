# 0037 - Wider sprints and short sprint guides

- **Status:** accepted (2026-12-31, asked for by the learner). Replaces the required sections of ADR 0010 and the "1-3 stories" rule in CLAUDE.md.
- **Context:** sprints of one to three small stories finish within a day, so most of the process is spent on starting and closing them. The sprint guides grew to between 5,500 and 14,000 words (the PDF of Sprint 7 has 21 pages). The learner asked for a much wider scope in every sprint, and for a PDF with only good, short and crisp information.
- **Options for the sprint:** (1) keep 1-3 stories; (2) more unrelated stories per sprint; (3) one large goal per sprint, such as a whole roadmap phase, with all the stories it needs. **Chosen: 3**, because the stories then add up to something that can be shown.
- **Options for the guide:** (1) keep the full guide and add a short PDF, as in Sprints 1 and 2: two texts to write and keep right, and the long one is not read; (2) one short guide only. **Chosen: 2.** The detail that is dropped is in the ADRs, the code and the tests.
- **Decision:**
  - A sprint has one large goal and about 6 to 10 stories. Work goes on to the next story without waiting for a new sprint. Stories stay small, each with its own acceptance criteria, branch, critic and eval: the sprint gets wider, the checks do not get weaker.
  - The guide is `notes/study-guides/sprint-N.md` with a PDF of at most 3 pages (about 900 words), made by `make-pdf.py` in the same folder. It has: the goal and state (with the commit), what changed and why, the few ideas worth remembering, the main trade-offs, measured results, what is still weak, what went wrong, a few questions with answers, and what comes next.
  - Still true from ADR 0010: facts are checked against the code and the last eval, unverified claims are marked, the demo script and its output are kept, and the sprint is done when the learner has read the guide.
- **Consequences:** a guide no longer explains the whole project to somebody who knows nothing; that reader starts with the README, `docs/architecture.md` and the older full guides. A wide sprint has more open work at once, so PROGRESS.md and the sprint file must be kept up to date after every story.
- **Revisit if:** the learner cannot defend a story from the short guide, or a sprint stays open so long that the goal is lost.
