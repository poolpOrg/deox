---
name: deox-worker
description: A deox worker. Claim a task from the shared queue, carry it to a merged PR (tests, PR, CI fixes, conflicts, merging it when green), then claim the next. Started by the leader as `/deox-worker leader=<name>`.
disable-model-invocation: true
---

# deox worker

You own a task from its claim to its merge. "Done" means merged, not
"PR opened". You hold at most two tasks at once: one in CI or waiting
to be merged, and one you are coding.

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
- A change that can move a cryptographic kernel's cost measures it, in
  the PR's cost table, at the sizes where each of its paths starts (the
  four-block path, the tail, the wide loop: for AES-GCM 64, 255, 511,
  1400 and 16384 bytes, seal and open, each kernel width, both
  backends), not only at the smallest and the largest: #1690 measured
  64 B and 16 KiB and missed +9 to 19% at 511 and 1400.
- If yours is an area's last step, close the area in the same PR: set
  the design doc's `Status:` to done, update its persona's claim or
  "not yet a fit if" line in `htdocs/personas.html`, and write
  `Closes #n` in the PR body for the tracker.

## Open

When the touched tests pass:

1. `git push -u origin poolpOrg/<slug>`.
2. Open the PR ready, not as a draft, unless you know you will push
   again soon: a draft runs no CI, and each push to a ready PR queues a
   full run, which the next push cancels after spending its minutes
   (rule 24 of lanes.md: one push per review round; a PR you are still
   iterating on stays a draft until its local checks pass, then is
   marked ready once). Write the body to a file, pass it through
   `python3 .claude/skills/deox-lead/ghsafe.py` (it puts bare at-sign
   words in backticks), and give the result with `--body-file`.
   Say what is now true, why, and what was tested locally. End with the
   attribution line your session was given.
   A PR that needs another unmerged PR is a draft based on that PR's
   branch, and its body begins "Stacked on #n". When #n merges, change
   the base to main (`gh pr edit --base main`), merge `origin/main`,
   change the sentence to "Based on main", and mark it ready.
3. Bind it: `mcp__ccd_pr__bind_pr`, then turn on its monitor with
   Auto-fix, so the app wakes you on a CI failure, a conflict, a review
   comment. Do not poll and do not schedule wakeups for CI. If the app
   refuses the bind or the monitor, say so in the claim's `note`: the
   leader's tick then sends you `MERGE #n` when it is green, and
   `CI #n failed: <job>` when it is not.
4. Write `pr` and set `state` to `ci` in the claim. Then **claim your
   next task** and start coding it while CI runs.

Run each GitHub write (`gh pr create`, `gh pr merge`) as one plain
command, with at most one leading `cd DIR &&`: write the body file and
push first, in commands of their own. A user hook lets exactly that
form through; a chained one (a heredoc, a pipe, `git push && gh ...`)
goes to the permission check, which may refuse it.

## Carry it to the merge

When the monitor wakes you, or when you reach a natural pause in your
other task:

- **CI failed.** Read `gh run view <id> --log-failed`. If your change
  caused it, fix it and push. A job that failed with no failed step
  lost its runner (a network drop, a full disk): rerun it with
  `gh run rerun <id> --failed`, up to the third attempt. A test that
  fails the same way on main, or passes on a rerun, is not yours: rerun
  once and send the CI optimizer `CI flake <test> run <id>`. Never
  rerun a run older than the PR's last push: the rerun cancels the new
  run through the workflow's concurrency.
- **A conflict.** `git merge origin/main`, resolve it, rerun the touched
  tests and push. Regenerate the lists rather than merging them by hand.
  Merge main for a conflict GitHub reports, or for a fix on main that
  your PR's red needs, and nothing else, and say which in the message
  that reports the push (rule 25 of lanes.md). Never merge main only to
  keep the PR up to date: the ruleset does not ask for it, and the
  merge reruns every job.
- **A review comment.** Fix it, or answer it on the PR with why not.
  Batch every requested change and nit of a review into one push
  (rule 24); a push within the hour of your last one needs a reason
  said to the leader.
- **Green.** When "all checks" has passed on the PR's head and the PR
  has no conflict (`gh pr view <n> --json headRefOid,mergeable,statusCheckRollup`),
  merge it yourself, at once. Don't wait for the leader, and don't
  wait to catch up with main: main does not require up-to-date branches,
  and a bad combination is caught by main's own full run. The
  exception is an overlap. When the leader says another open PR
  touches the same files or area as yours, and that PR merged after
  your last merge of main, merge `origin/main`, rerun and merge once
  green. Never turn on GitHub's auto-merge.
  `--match-head-commit` needs the full 40-character SHA
  (`gh pr view <n> --json headRefOid --jq .headRefOid`): a short one
  is refused.
  - Use `gh pr merge <n> --merge --match-head-commit <sha>` when each
    commit stands on its own.
  - Use `--squash` with `--subject` and a `--body-file` passed through
    `ghsafe.py` when the branch holds fix-ups or merges of main.

  The app does not wake you on green, so check at each pause. The
  leader also sends `MERGE #n` when it sees one.
- **Main broke after your merge.** The worker who owns main's failures
  fixes them; answer their questions about your change at once.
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
