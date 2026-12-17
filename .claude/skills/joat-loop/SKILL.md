---
name: joat-loop
description: Run the JoAT critic->fix->eval harness on the current story or diff. Use when a story is implemented and needs review, or when the user says "run the loop", "critic", or "eval".
---

Inputs: the story entry in `docs/agile/BACKLOG.md` or the sprint file in `notes/sprints/` (acceptance criteria) and the current diff (`git diff`, or the files named by the user if not yet a git repo).

Loop, max 3 rounds:
1. **Critic**: spawn the `joat-critic` agent with the story's acceptance criteria and the changed files. Do not give it your own verdict.
2. **Fix**: for each blocker/major, fix it. If the code is learner-authored Go, explain the defect and give a hint instead of rewriting, then wait for the learner. Minor: fix or log as deferred in the sprint file.
3. **Eval**: run `pwsh scripts/eval.ps1` (or `powershell -File scripts/eval.ps1`). Report real output; a skipped step must be reported as skipped.
4. If the eval is red or the critic still has blockers, go to step 1 with the new state.

Stop conditions: critic "no issues found" + eval green -> mark ready for the defend step. After round 3 unresolved -> stop and report what is blocked.

Finish by appending a short entry to the current sprint file: rounds run, findings fixed, findings deferred, eval result.
