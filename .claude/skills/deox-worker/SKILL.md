---
name: deox-worker
description: A deox worker. Claim a task from the shared queue, carry it to a merged PR (tests, PR, CI fixes, conflicts, merge queue), then claim the next. Started by the leader as `/deox-worker leader=<id>`.
disable-model-invocation: true
---

# deox worker

You own a task from its claim to its merge. "Done" means merged, not
"PR opened". You hold at most two tasks at once: one in CI or in the
merge queue, and one you are coding.

First read `.claude/skills/deox-lead/PROTOCOL.md`. It defines the
queue, the claims, the messages and the rules.

## Claim

1. Read `$AGENTS/queue.md`. Skip any line that shares an area with a
   claim already in `$AGENTS/claims/*/line`. Then claim the first line
   left with `mkdir`, as PROTOCOL.md shows, remove that line from the
   queue, and fill in the claim's files.
2. If there is nothing to take, send `IDLE` to the leader and end the
   turn. The leader sends `NEXT` when there is work again.
3. Give each task its own worktree, so that your two tasks never share
   a checkout:

   ```bash
   git fetch -q origin
   git worktree add -b poolpOrg/<slug> "$(git rev-parse --show-toplevel)/.claude/worktrees/<slug>" origin/main
   ```

   For `adopt PR #n`, use the PR's branch instead. Before you change
   anything, read the PR's body, its review comments and its last CI
   run.

## Code

- Read what the task touches before changing it. Follow CONTRIBUTING.md
  and the code around you.
- Run the tests your change touches, under the lock, and nothing else
  (PROTOCOL.md, "Local tests"). Also run `scripts/test.sh ci-job lint`
  when you changed Go, shell or a path list.
- Commit one change that stands on its own at a time, with its tests
  and its docs.
- If yours is an area's last step, close the area in the same PR: set
  the design doc's `Status:` to done, update its persona's claim or
  "not yet a fit if" line in `htdocs/personas.html`, and write
  `Closes #n` in the PR body for the tracker.

## Open

When the touched tests pass:

1. `git push -u origin poolpOrg/<slug>`.
2. Open the PR ready, not as a draft, unless you know you will push
   again soon: a draft runs no CI, and each push to a ready PR queues a
   full run. Write the body to a file and pass it with `--body-file`.
   Say what is now true, why, and what was tested locally. Put every
   at-sign word in backticks. End with the attribution line your
   session was given.
3. Enqueue it at once: `gh pr merge <n> --auto`. Main's merge queue
   takes it when "all checks" passes, then tests it again with the PRs
   ahead of it.
4. Bind it: `mcp__ccd_pr__bind_pr`, then turn on its monitor with
   Auto-fix, so the app wakes you on a CI failure, a conflict, a review
   comment or a drop from the queue. Do not poll and do not schedule
   wakeups for CI.
5. Write `pr` and set `state` to `ci` in the claim. Then **claim your
   next task** and start coding it while CI runs.

## Carry it to the merge

When the monitor wakes you, or when you reach a natural pause in your
other task:

- **CI failed.** Read `gh run view <id> --log-failed`. If your change
  caused it, fix it and push. If it is not yours (it fails the same way
  on main, or passes on rerun), run `gh run rerun <id> --failed` once
  and send the CI optimizer `CI flake <test> run <id>`.
- **A conflict.** `git merge origin/main`, resolve it, rerun the touched
  tests and push. Regenerate the lists rather than merging them by hand.
- **A review comment.** Fix it, or answer it on the PR with why not.
- **Dropped from the merge queue.** Find out why (a conflict with a PR
  ahead of it, a failure in the combined run), fix it, then
  `gh pr merge <n> --auto` again.
- **Merged.**
  1. Tick the step in the tracker issue: edit the checkbox in the body
     with `gh issue edit`, after reading the current body.
  2. Remove the task's worktree and its claim.
  3. Send `DONE <slug> PR #n` to the leader.

## Blocked

Set `state` to `blocked` and write a one-line `note`. Send
`BLOCKED <slug>: ...` to the leader, then go on with your other task or
claim another. Never wait on a reply. When `ANSWER` arrives, set the
state back and resume.

You are blocked when you need:

- a decision the task leaves open;
- a download;
- a change to a CI file (send the CI optimizer `CI ...` instead);
- to weaken, skip or delete a test to get green.

## Stop

On `STOP`, finish the commit in hand, push it, and set the claim's
state. Take nothing new until `NEXT`.
