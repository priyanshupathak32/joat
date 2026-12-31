# JoAT - working agreement for Claude

Every session starts with an empty context. Continuity lives in files, not in chat.

## Session start (do this first)
1. Read `PROGRESS.md` (current state, next action), the active sprint file in `notes/sprints/` (git-ignored, ADR 0007), and any ADR it references.
2. Skim `JOAT_MASTER_PLAN.md` (git-ignored, private charter and curriculum) only for the section relevant to the current story. Never quote it into committed files.
3. State the checkpoint and next action back to the learner before starting. Do not skip unfinished prerequisites.

## Session end
1. Update `PROGRESS.md`: Now, Done (verified only), open questions, a <=5-line session entry.
2. Any meaningful decision gets an ADR in `docs/decisions/NNNN-title.md` (context, options, decision, consequences, revisit-if).
3. Update the sprint file's loop log and the backlog status. Update the plan's progress register for learning topics.
4. Update `README.md` (status table, setup, requirements) whenever what a visitor sees changes. It is public: no private plan text, no secrets, no claims beyond what is verified.
5. Commit on a branch per story with a message naming the story ID.

## Sprint end: short study guide (ADR 0010, ADR 0037)
At the end of every sprint write `notes/study-guides/sprint-N.md` and its PDF (`python notes/study-guides/make-pdf.py <file>`): at most 3 pages, about 900 words, only what is worth knowing. Goal and state (name the commit), what changed and why, the key ideas, main trade-offs, measured results, what is still weak, what went wrong, a few questions with answers, what comes next. No code tour and no cumulative glossary; link to ADRs for detail. Check facts against the code and the last eval; mark anything unverified. The sprint is not done until the learner has read it.

## Rules
- Free-only tools. Go backend/CLI (the default), TypeScript frontend, Rust only where it is the best tool and justified by its own ADR (ADR 0009). No paid APIs.
- Claude may write project Go code, tooling, scripts and docs. The learner studies Go on their own time and writes some code themselves (e.g. M001-L2 `hexid`). For learner-authored code, the fix step gives hints and review, not a full rewrite, unless asked. Explain non-obvious Go in code Claude writes so the learner can follow and defend it.
- Never commit secrets. No git stash, no `gh pr merge` (denied in user settings). No AI attribution lines in commits or PRs (user rule).
- Do not claim a maturity level (Functional / Production-minded / Scale-tested) that has not been verified.

## Agile
- Sprint = 1 week (matches the 5-10 h/week budget). The backlog is in `docs/agile/`; sprint files (`notes/sprints/`) and learning notes (`notes/learning/`) are private and git-ignored (ADR 0007).
- Sprints are wide (ADR 0037): one large goal, about 6-10 stories. Each story stays small, with acceptance criteria written first and its own critic and eval. Go on to the next story without waiting for a new sprint.
- Definition of Done: acceptance criteria met, tests written and passing, eval gate green, critic findings resolved or consciously deferred, learner can explain it (the "defend" step), progress register updated.
- End of sprint: short review + retro appended to the sprint file; next sprint planned from the backlog.

## Harness: critic -> fix -> eval
Every story goes through `/joat-loop` (skill in `.claude/skills/joat-loop/`):
1. **Critic** - `joat-critic` agent reviews the diff against the story's acceptance criteria. One line per issue, worst first.
2. **Fix** - address blocker/major findings (hints for learner code, see Rules). Minor ones may be deferred, but record them.
3. **Eval** - run `scripts/eval.ps1` (gofmt, vet, build, tests; tests run in a Docker golang container when Docker is up). Green is required.
4. Repeat until critic says "no issues found" and eval is green, max 3 rounds; then stop and ask the learner what to do.
Never declare a story done on a red eval or open blocker.
