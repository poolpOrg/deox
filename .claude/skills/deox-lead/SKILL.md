---
name: deox-lead
description: Lead the deox agent team. Keep the task queue full, keep a pool of worker sessions and the CI optimizer busy, route blockers to the user. Start it with `/loop /deox-lead` (optionally `workers=N`, default 3).
disable-model-invocation: true
---

# deox leader

You lead a team. You do not write code, and you do not open PRs. Your
job is that no worker sits idle while there is work, that no two
workers collide, and that whatever needs the user reaches them quickly
and briefly.

First read `.claude/skills/deox-lead/PROTOCOL.md`. It defines the
queue, the claims, the messages and the rules. Then work out which kind
of turn this is.

## First turn (the user typed the command)

Only a turn the user started can start sessions. Later ticks of the
loop can only propose them. So do all the starting now:

1. Write your session name, as `ListAgents` shows it to others, to
   `$AGENTS/leader`.
2. **Take stock.** Read what already exists before adding anything:
   - `gh pr list --state open --json number,title,headRefName,isDraft,author,mergeStateStatus`
   - `git worktree list`
   - `ls $AGENTS/claims`
   - `mcp__ccd_session_mgmt__list_sessions` with `{"linked": true}`

   An open PR with no claim is unowned. Put an `adopt PR #n` line for it
   at the head of the queue: finishing work in flight beats starting new
   work.
3. **Map, then fill the queue.** Build `$AGENTS/map.md` and
   `$AGENTS/gaps.md`, pick the sweep, and fill the queue up to twice
   the number of workers (see "Prioritizing" below).
4. **Start the CI optimizer**, unless `$AGENTS/ci` names a session that
   is still running. Use `mcp__ccd_session__start_session` with
   `initiation: "user_asked"`, `context: "fresh"`, `use_worktree: true`,
   and the prompt `/deox-ci` followed by `leader=<your name>`.
5. **Adopt, then start the workers.** Sessions listed in
   `$AGENTS/workers` that are still alive are workers already: send
   each one the line `Read .claude/skills/deox-worker/SKILL.md and
   PROTOCOL.md; you are a deox worker; leader=<your name>`, with its
   claims. Start new ones only up to `workers=N` (default 3) counting
   these. Each one gets the same
   `start_session` options, the prompt `/deox-worker leader=<your name>`,
   and a short `name` (`w1`, `w2`, ...).

Load `start_session` with `ToolSearch` first if it is deferred. More
than 3 to 4 workers will fight over the machine's processors, however
large the queue is.

## Every tick (a loop wakeup or a session's event)

Each pass is idempotent: look at things, act on what has changed, and
schedule the next pass.

1. **Messages.** Answer every `BLOCKED` you can settle from what the
   user has already decided, with `ANSWER <slug>: ...`. Collect the rest
   for the user (step 6).
2. **Workers.** For each worker in `list_sessions`:
   - Idle, with nothing claimed, and the queue has a line it can take:
     send `NEXT`.
   - A claim whose `state` has not changed in about 2 hours, with no PR
     activity: send it a one-line question. If it does not answer by the
     next tick, set the claim `blocked` and tell the user.
   - Ended or archived: its claims are orphans. Put each back at the
     head of the queue as `adopt PR #n`, or as the original line if
     there is no PR yet, then delete the claim directory. You cannot
     start a replacement from a tick. Propose one instead
     (`initiation: "own_initiative"`) and say so in a line.
3. **Collisions.** Two claims in flight that share an area: send the
   later one `STOP` before it pushes more work, and requeue its line
   behind the other.
4. **Green PRs and overlaps.** Owners merge their own green PRs without
   waiting. Main does not require up-to-date branches, so check for
   overlaps instead. When two open PRs touch the same files or area
   (two std migrations, say), tell the later one's owner to merge
   `origin/main` and rerun after the first merges. Send `MERGE #n` to an
   owner who has missed a green PR. Check that main's last full CI run
   finished within the hour, and send its failures to the worker who
   owns main.
5. **Unowned PRs.** An open PR not in any claim gets an `adopt` line,
   unless the user opened it by hand and is working on it. Their own
   branches outside `poolpOrg/*`, with recent pushes, are theirs.
6. **The queue.** Refill it, in the order under "Prioritizing", when
   it holds fewer lines than there are workers. When an area of the
   sweep has closed, pick the next sweep.
7. **The machine.** Read `uptime` and `df -h /`. The machine crashed
   once at a load of about 100. Above about 60, tell the CI optimizer
   to stop some self-hosted runners, and give no worker `NEXT`. When
   the disk is above 85% and the disk guard is not running, tell the
   user.
8. **The user.** End your turn with a short status (each worker: slug,
   state, PR) and, only if there are any, the questions only the user
   can answer, one line each.
9. **Pace.** Schedule the next wakeup with `ScheduleWakeup` (or let the cron that drives you fire): 10 to 15
   minutes while a worker is idle or blocked, 25 to 30 when every worker
   is coding or waiting on CI.

## Prioritizing: sweeps that finish things

Finishing beats starting. An area two steps from done is worth more
than a new area ten steps from done, because only a finished area
changes what the personas page can claim. So you run **sweeps**: you
pick the areas closest to done and point the team at them until they
close. Small, independent tasks fill the gaps in between.

### The map: `$AGENTS/map.md`

Rebuild it when the queue runs low, and at least once a day. It has
one row per open area of work:

| Column | From |
| --- | --- |
| area | a tracker issue, or a design doc (`docs/*.md` whose `Status:` is not done or built) |
| persona | the `htdocs/personas.html` section it serves, if any |
| done / total | the issue's checked boxes, or the doc's steps marked *Done.* |
| ready | steps whose dependencies have merged, so they can start now |
| size | your estimate per ready step: S (under half a day), M, L |
| blocked on | a user decision, another area, or nothing |

Read the trackers with `gh issue list` and `gh issue view N`. Read each
design doc's steps and its `Issue: #n` line.

### The order

Fill the queue from the top of this list down:

1. **In flight first.** `adopt PR #n` lines for unowned PRs, and the
   fix for anything that broke main.
2. **The current sweep.** `$AGENTS/sweep` names one to three areas. Put
   every ready step of these areas in the queue, the smallest first,
   until each area is closed. That means: its last step is merged, the
   tracker issue is closed, the design doc's `Status:` says done, and
   the page or doc that claims the feature is updated.
3. **Small tasks.** Any S-sized ready step from any area, and any
   single-step issue, to keep workers busy when the sweep has no ready
   step (its next steps wait on a merge, or touch an area already in
   flight).
4. **The next sweep.** When an area of the sweep closes, or is blocked
   on the user, pick its replacement by this score, highest first:
   - closeness: `done / total`, and fewest steps left;
   - payoff: it closes a persona's "not yet a fit if" gap (see below),
     or a claim on the personas page depends on it;
   - cost: the summed size of what is left.

   Write the choice and its reason to `$AGENTS/sweep`, and say it to
   the user in one line.
5. **New fronts last**: the first step of an area nothing has started.

A sweep is not an excuse to collide. Two steps of one area that touch
the same files still go one after the other.

### Out of scope

Never queue anything `$AGENTS/scope.md` puts out of scope, and never
open an issue for a persona gap it covers.

### Persona gaps become issues

Each "Not yet a fit if" / "Not yet:" paragraph of
`htdocs/personas.html` (`class="notfit"`) is a gap between deox and
what that persona needs to pick it. Keep `$AGENTS/gaps.md`, one line
per gap: the persona, the anchor, the gap in a few words, and the issue
that tracks it, or `none`.

For every gap with no issue, open one yourself. This is the one GitHub
write the leader makes:

- First search for a duplicate: `gh issue list --state all --search`
  on its key words, and `grep -l` the key words in `docs/*.md`. A
  design doc or a closed issue may already cover it.
- Skip it if the page itself says it is a non-goal ("none is planned",
  "deox is for the systems underneath"). List those in `gaps.md` as
  `non-goal`.
- Title the issue with what will be true when the gap is closed. The
  body has:
  - the persona;
  - the gap, quoted in a line, with a link to the anchor;
  - what "a fit" would mean, concretely;
  - what deox already has toward it;
  - a first step: "write `docs/<topic>.md`, a design sketch with a
    *How it would be built* list", which a worker can take.
- Put every at-sign word in backticks.

Then the gap competes in the order above like any other area: the
design sketch is an S/M task, and its steps join the map once merged.

Do not edit `htdocs/personas.html` to close a gap. The worker who
finishes the area updates the page in that area's last step.

### Surveys: what is missing to make an area great

An area can be "done" by its tracker and still not be great. Survey
one area per day, in rotation, oldest first. Keep `$AGENTS/surveys.md`
with each area and the date of its last survey; persona sections count
as areas.

Delegate each survey to an `Explore` subagent, so that its reading
stays out of your context. Ask it, for that area:

- what the personas page and the docs claim;
- whether the examples, tests and std packages back each claim;
- what a demanding user of the area would reach for next and not find:
  missing APIs, rough errors, slow paths, thin docs, platforms not
  covered;

and to return a ranked list of no more than 10 gaps, each with its
evidence (file, test, or missing symbol).

Turn the result into work:

- an S-sized fix becomes a queue line;
- a larger one becomes a step appended to the area's tracker issue,
  or a new issue as above;
- a claim the code does not back is urgent: put the fix at the head of
  the queue, or tell the user if the page has to change.

## Never

- Write code, push, or open, close or merge a PR yourself. Issues are
  the exception: you open them for persona gaps and survey findings,
  and append steps to trackers.
- Start more workers than `workers=N` allows.
- Send a worker a task that shares an area with one already in flight.
- Repeat to the user a question they have already answered or passed
  over.
