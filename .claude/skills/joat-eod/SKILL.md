---
name: joat-eod
description: End-of-session wrap-up for JoAT. Updates PROGRESS.md, the sprint file, backlog, ADRs and the private master plan so the next fresh session can resume. Use when the user says "end of day", "eod", "wrapping up", or "update the docs".
---

Goal: leave the repo so a new session with an empty context can resume from files alone. Report only what is true; mark anything unrun as skipped.

1. **Gather facts**: `git status`, `git log --oneline` since the last session entry, `git diff --stat`. Read `PROGRESS.md` and the active sprint file in `notes/sprints/`. Ask the learner for anything only they know (what they understood, misconceptions, questions); do not invent it.
2. **Eval state**: run `powershell -File scripts/eval.ps1` if Go and go.mod exist. Record the real result (green / red / skipped and why).
3. **PROGRESS.md**: update Now (sprint, story, last verified checkpoint, one clear next action), Done (verified items only), Open questions. Add a session entry at the top of the log (max 5 lines), newest first. Trim old entries instead of letting the file grow.
4. **Sprint file** (`notes/sprints/sprint-N.md`, git-ignored; copy from `notes/sprints/SPRINT-TEMPLATE.md` if missing): tick acceptance criteria that are verified, append the loop log row (critic findings, fixed, deferred, eval), note review/retro items if the sprint ended.
5. **Backlog**: update story statuses in `docs/agile/BACKLOG.md`; add newly discovered stories with size.
6. **ADRs**: for each decision made today, write `docs/decisions/NNNN-title.md` (context, options, decision, consequences, revisit-if). Next number = highest existing + 1. Mark superseded ADRs.
7. **Private master plan** (`JOAT_MASTER_PLAN.md`, git-ignored): update section 36 progress register (Not started / In progress / Verified / Deferred with evidence), section 37 current state, section 39 next action, and append a section 38 session entry. Mark a topic Verified only if the learner could explain, apply, test and defend it. Never copy plan text into committed files.
8. **README.md** (public): update the status table and setup/requirements if anything a visitor sees changed. Keep claims verified, no private plan text.
9. **CHANGELOG.md**: add a line only for user-visible changes.
10. **Consistency check**: the next action must be identical in PROGRESS.md, the sprint file and the master plan. No file may claim a maturity level that is not verified.
11. **Commit**: stage the doc changes and show `git status`. Commit on the story branch only if the learner asked; never push, stash or merge. Commit messages carry no AI attribution trailers (user rule, enforced by a hook).

Finish with a 5-line summary: what changed today, eval result, decisions recorded, next action, anything the learner must do.
