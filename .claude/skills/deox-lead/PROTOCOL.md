# How the deox agents work together

Three roles share this file: the leader (`/deox-lead`), the CI optimizer
(`/deox-ci`) and the workers (`/deox-worker`). Every role reads it
before its first action.

## The shared state

It lives in the repository's common git directory, which every worktree
sees and nothing commits:

```bash
AGENTS="$(git rev-parse --path-format=absolute --git-common-dir)/agents"
mkdir -p "$AGENTS/claims"
```

| Path | Owner | What |
| --- | --- | --- |
| `$AGENTS/leader` | leader | the leader's session name, as `ListAgents` prints it |
| `$AGENTS/ci` | CI optimizer | the CI optimizer's session name |
| `$AGENTS/queue.md` | leader | the tasks waiting to be taken, in order |
| `$AGENTS/claims/<slug>/` | the worker that made it | one task taken: see below |
| `$AGENTS/ci-notes.md` | anyone appends, the CI optimizer reads | CI waste and flakes seen in passing |
| `$AGENTS/testlock.sh` | nobody | runs every local build, test and probe in a test slot and a memory scope (its locks: test.lock, test2.lock, test3.lock, light.lock) |
| `$AGENTS/map.md` | leader | the open areas, how close each is to done, what is ready |
| `$AGENTS/sweep` | leader | the one to three areas the team is finishing now, and why |
| `$AGENTS/gaps.md` | leader | each persona's "not yet a fit if", and the issue tracking it |
| `$AGENTS/surveys.md` | leader | each area and the date it was last surveyed |
| `$AGENTS/workers` | leader | one line per worker session: its name, its usual areas |
| `$AGENTS/scope.md` | leader | what the user put out of scope, and the design answers they gave, in their words |

### The queue

One task per line, the first line next. The leader writes and orders
the lines. Workers only remove the line they claim.

```
- <slug> | <source> | areas: <a>,<b> | <what is true when it is done>
```

- `slug`: lower-case with dashes, also the branch's suffix
  (`poolpOrg/<slug>`).
- `source`: `#608 step 9c`, `adopt PR #718`, or `user`.
- `areas`: the parts of the tree it touches (`cgen`, `checker`,
  `std/crypto`, `docs`, `ci`). The leader keeps two tasks with a shared
  area out of flight at the same time.

A line whose source is `adopt PR #n` hands over an existing pull
request. Its branch is the PR's branch, and the task is done when that
PR is merged or closed.

### Claims

A worker claims a task with `mkdir`, which only one process can win:

```bash
mkdir "$AGENTS/claims/<slug>" || echo "taken"   # then the next line
```

It then writes these files into the claim directory and keeps them
current:

| File | Content |
| --- | --- |
| `owner` | the worker's session name |
| `line` | the queue line, as it was |
| `branch` | `poolpOrg/<slug>` |
| `worktree` | the absolute path of the task's worktree |
| `pr` | the PR number, once it exists |
| `state` | `coding`, `ci`, `green` (all checks passed, to merge), `blocked`, `merged`, `closed` |
| `note` | for `blocked`: what is needed and from whom |

When the PR is merged or closed, the worker removes the worktree and
the claim directory together.

## Messages between sessions

Sessions message each other with `SendMessage`. The name in
`$AGENTS/leader`, `$AGENTS/ci` or a claim's `owner` says who; check it
against `ListAgents` and send to the name as it lists it, never to an
id read from a file. A message is one line that starts with a verb:

| From | Message | Meaning |
| --- | --- | --- |
| worker → leader | `IDLE` | the queue had nothing this worker could take |
| worker → leader | `BLOCKED <slug>: <what is needed>` | needs a decision, a download, or the user |
| worker → leader | `DONE <slug> PR #n` | merged |
| worker → CI optimizer | `CI <what was seen> run <id>` | waste or a flake, also appended to `ci-notes.md` |
| leader → worker | `MERGE #n` | your PR is green on its head: merge it |
| leader → worker | `NEXT` | the queue has work again: claim the first line you can |
| leader → worker | `ANSWER <slug>: <text>` | the reply to a `BLOCKED` |
| leader → any | `STOP` | finish the current commit, push, set state, take nothing new |

Never wait on a reply. Send the message, set the claim's state, and go
on with whatever else is yours.

## Rules every role keeps

- **GitHub.** Workers and the CI optimizer write to GitHub themselves:
  they open, edit, mark ready and enqueue their own PRs, comment on
  them, and tick their step in the tracker issue. The leader opens
  issues (for persona gaps and survey findings) and appends steps to
  trackers, but opens no PR. Nobody touches a PR someone else has
  claimed.
- **Mentions.** Every word that starts with an at sign goes in
  backticks: in commits, PR bodies, comments, issue edits, and messages
  between sessions. Never escape a backtick with a backslash. Pass
  every text bound for GitHub through
  `python3 .claude/skills/deox-lead/ghsafe.py`, and grep commit
  messages for a bare at-sign before committing.
- **Staging.** Run `git add` with the paths named, never `-A` or `.`.
  Before each commit, read `git status` and `git diff --cached --stat`.
  Stop if a core file, a log or a `.env` is staged.
- **Pushing.** Never force-push. Resolve a conflict by merging
  `origin/main` into the branch.
- **One push per review round** (lanes.md rule 24). Each push to a ready
  PR starts its whole run again, and a run a newer push replaces is
  cancelled after spending its minutes: 86 of 322 PR runs, 21% of their
  job-minutes, over 48 hours to 14 December. A PR stays a draft while
  you iterate (CI does nothing for drafts) and is marked ready once,
  when its local checks have passed. After a review, batch every
  requested change and nit into one push. A push that follows another
  within the hour needs a reason said to the leader.
- **Main into a PR only for a reason** (lanes.md rule 25). Merge
  `origin/main` into a PR only for a conflict GitHub reports, or to
  take a fix from main that the PR's red needs, and say which in the
  message that reports the push. Never to keep it up to date: the
  ruleset does not ask for that, and each such merge reruns every job
  on a change main's own run already tests (49 of the same 322 runs,
  16% of the minutes).
- **A stale base.** A pull request's run tests GitHub's
  refs/pull/N/merge, made at the last push and kept when main moves, so
  a ready mark's run tests an older main (30 of 54 ready runs on 30
  December). The changes job's step "The run's base and main's tip"
  (scripts/ci-stale-base.sh) says how many of main's commits the run's
  base is behind and which files both sides touched, and fails only
  when a file is in common; ready.sh refuses the same case before the
  mark. Then merge `origin/main` into the pull request and push, rule
  25's reason being "its ready run tested a stale base that overlaps",
  and the reviewers confirm the new head. The leader's merge check reads
  that line, and merges the trees by hand only when main moved again,
  after the ready run, on a file the pull request changes.
- **A PR that touches a workflow file** (anything under
  `.github/workflows` or `.github/actions`). A workflow file GitHub
  will not load makes no run at all, so there is no red check to see:
  #2435's 6648f0632 had run 52903915184, "a workflow file issue", with
  no job. ci-quick-test catches the cheap part: a file that does not
  load as YAML, and a `${{ }}` not closed in its value or on its line.
  Before merging such a PR, the leader checks that the ready run on its
  head exists and has jobs, not only that no check is red. The author
  checks that its draft lint ran on each head.
- **A driver test with no weight** (quick's "driver weights" warning,
  repeated in "all checks"). A cmd/deox test of 30 s or more that the
  pull request edits, with no entry in `driver_weights`, is a warning
  and never a red. #2431 merged past one, TestFreestandingQemuUser at
  60 s on ready run 52916556694, and its weight came later in a pull
  request of its own. When the warning shows on a draft or ready run,
  the author adds the line it names to `scripts/test.sh` before the
  merge, in its place by weight, and the reviewers confirm that head.
  The figure is the runner's own. Main's driver weights step gives the
  shard's figure, and a refresh corrects the line if it drifts.
- **GitHub's API budget** (lanes.md rule 27). Every session shares the
  user's token and its hourly limit, which the sessions ran out of on
  30 December. Never run `gh run watch` or `gh pr checks --watch`
  without `--interval 90` or more: at its default, one watch reads
  every 3 seconds and spends about half the hour's budget. Only one
  session waits on a given PR, reading at most once every 90 seconds,
  or with `gh event listen`, which waits for an event instead of
  polling. Run `scripts/ci-red-prs.sh` once per pause, never in a
  loop.
- **Generated lists.** `docs/README.md`'s table and `SPEC.md`'s std lists
  come from `go run ./internal/lists`. On a conflict there, take either
  side, then regenerate. Never edit them by hand. scripts/std-platforms.txt
  is the exception a pull request writes itself: after adding, removing
  or renaming a std `.dx` file or changing an `@build` line, run
  `go run ./internal/lists platforms` and commit it; draft lint fails
  while it is stale.
- **Local tests.** Run only the tests your change touches; CI runs the
  full suite. Every build, test and probe goes through
  `$AGENTS/testlock.sh` (lanes.md rule 15), which takes one of the
  three test slots and runs the command in a 24 GB memory scope
  (`DEOX_TEST_MEM`), with at most 4 jobs:

  ```bash
  env -u DISPLAY -u WAYLAND_DISPLAY GOMAXPROCS=4 "$AGENTS/testlock.sh" timeout 35m go test -p 4 -timeout 30m ./internal/checker/...
  ```

  `env -u DISPLAY -u WAYLAND_DISPLAY` keeps GTK and SDL tests off the
  user's screen. internal/checker in full needs `-timeout 30m`: it took
  688 s on CI's amd64 runner and 782 s on arm64 (main's run
  52748225206), and 745 to 888 s on this desk at load, past go test's
  default 10 minutes; CI gives it 25 (#2352 is to make it faster). The
  outer `timeout` is inside testlock.sh, so the wait for a slot does not
  count. A stress or repeat loop of a light program takes the light
  slot instead, with `DEOX_TEST_LIGHT=1`. Never `flock` the slots'
  locks by hand: testlock.sh takes them, and a bare flock runs without
  the memory scope. Within it, a compiler probe can add `ulimit -v
  8000000` and a `timeout`: a runaway compiler once took the machine
  down. ASan binaries are the exception to `ulimit -v`, since they need
  the address space.
- **Design questions.** The tracker's "Decided" section, SPEC.md and
  SYNTAX.md are the spec, with the answers in `$AGENTS/scope.md`. What
  they leave open is the user's to decide: send `BLOCKED`, and never
  decide it yourself.
- **Big migrations.** Several steps can rewrite std at once. Before
  pushing a change of more than about 50 files, send
  `BLOCKED <slug>: migration of N files` and wait for the leader's
  `ANSWER`, which orders the migrations so that two don't race. Keep
  migration PRs mechanical and small enough to redo.
- **Downloads.** `gh api` of raw files, RFCs, test vectors: ask the
  leader with `BLOCKED`, and the leader asks the user. Do not fetch
  first.
- **CI files belong to the CI optimizer.** These files are its alone:
  `.github/workflows/*`, `.github/actions/*`, `scripts/ci-*.sh` and the
  `ci-job` part of `scripts/test.sh`. A worker who needs a change there
  sends `CI ...` and works around it.
- **A shard near its timeout is the weights step's only red.** The
  driver job's "The shard weights against this shard's times" step
  (scripts/test.sh's stale_weights) is red when a shard's go test took
  three quarters of its timeout or more (#2319's shard timed out at
  1800 s). A test off its weight is a warning annotation, on a pull
  request's run too, never a red. When main's run is red on that step
  alone (its last lines say whether the tests passed), merges go on;
  the leader sends the CI optimizer the line, and it rebalances
  driver_weights, or adds a shard, in a PR of its own.
- **macOS runners.** At most five macOS jobs run at once, and main's
  Safari job, which holds main's ci verdict and its concurrency group,
  needs one of them. Main's apple run takes three, for 18 to 30
  minutes; an apple.yml dispatch with `jobs: all` takes three, one
  with `macos` or `ios` takes one. So while main's apple run is in
  progress (`gh run list -w apple.yml -b main -s in_progress`), at
  most one one-runner dispatch; `all` only when main's apple run is
  idle, and one at a time. On 30 December an `all` dispatch beside
  main's apple run kept Safari queued 6m43 and main's ci group with it.
  A dispatch is the leader's word, as before.
- **Main's red issues.** ci.yml's report opens or comments on the issue
  "main is red…" on a red push run and closes it on a green one;
  apple.yml's report does the same on "main's apple run is red…". The
  leader's tick reads both with one call, `gh issue list --state open
  --search 'in:title "is red"' --json number,title,updatedAt,url`:
  empty when neither is red, and a changed `updatedAt` is a new red.
  ci.yml's report also keeps "the driver's shard weights need a
  refresh: TestX…" open while the same test drifts from driver_weights
  on two main runs in a row, and closes it on a run where none does.
  It is no red, and its title has no "is red", so the first query
  misses it; a second one finds it, `gh issue list --state open
  --search 'in:title "need a refresh"' --json number,title,updatedAt,url`.
  Its fix is the CI optimizer's refresh of driver_weights.
- **A draft verdict, on demand.** ci.yml's dispatch with `tier: quick`
  runs on a branch the jobs a ready run would, with the CI runners'
  tools, on the branch merged into main's tip, one main for the whole
  run, and never the Safari or Mac jobs, whatever `platforms` or the
  repository variable CI_PLATFORMS say (the Mac queue is the scarce
  one). The leader dispatches it
  on a lane's request (`gh workflow run ci.yml --ref BRANCH -f
  tier=quick`), one per head; a lane does not dispatch it itself. The
  request names the head and why the desk cannot show it. Its verdict is
  "draft verdict (dispatch)", never the required "all checks", so it is
  no ready run: the ready mark and its run still come after the reviews.
  It costs a ready run's minutes (8 to 31 job-minutes on 30 December),
  and it is a run, not a push (rule 24). The runner's tools against a
  desk's are in runner-tools.md, beside this file, with the date they
  were read. A test that needs a host tool runs once with the tool
  hidden; a change that depends on the compiler's choices (inlining,
  frame layout, a diagnostic's words) asks for a draft verdict before
  its reviews.
- **Commits** follow CONTRIBUTING.md: `area: what is now true`, lower
  case, under 72 characters, no full stop, and a body that says why.
  End each commit with the attribution trailer your session was given.
