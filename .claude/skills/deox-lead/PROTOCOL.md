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
| `$AGENTS/leader` | leader | the leader's session id (`local_...`), one line |
| `$AGENTS/ci` | CI optimizer | the CI optimizer's session id |
| `$AGENTS/queue.md` | leader | the tasks waiting to be taken, in order |
| `$AGENTS/claims/<slug>/` | the worker that made it | one task taken: see below |
| `$AGENTS/ci-notes.md` | anyone appends, the CI optimizer reads | CI waste and flakes seen in passing |
| `$AGENTS/test.lock` | nobody | `flock` on it around every local test run |
| `$AGENTS/map.md` | leader | the open areas, how close each is to done, what is ready |
| `$AGENTS/sweep` | leader | the one to three areas the team is finishing now, and why |
| `$AGENTS/gaps.md` | leader | each persona's "not yet a fit if", and the issue tracking it |
| `$AGENTS/surveys.md` | leader | each area and the date it was last surveyed |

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
| `owner` | the worker's session id |
| `line` | the queue line, as it was |
| `branch` | `poolpOrg/<slug>` |
| `worktree` | the absolute path of the task's worktree |
| `pr` | the PR number, once it exists |
| `state` | `coding`, `ci`, `queued` (in the merge queue), `blocked`, `merged`, `closed` |
| `note` | for `blocked`: what is needed and from whom |

When the PR is merged or closed, the worker removes the worktree and
the claim directory together.

## Messages between sessions

Sessions message each other with `SendMessage`, addressed to the
`local_...` id read from `$AGENTS/leader`, `$AGENTS/ci` or a claim's
`owner`. A message is one line that starts with a verb:

| From | Message | Meaning |
| --- | --- | --- |
| worker → leader | `IDLE` | the queue had nothing this worker could take |
| worker → leader | `BLOCKED <slug>: <what is needed>` | needs a decision, a download, or the user |
| worker → leader | `DONE <slug> PR #n` | merged |
| worker → CI optimizer | `CI <what was seen> run <id>` | waste or a flake, also appended to `ci-notes.md` |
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
  between sessions. Never escape a backtick with a backslash.
- **Staging.** Run `git add` with the paths named, never `-A` or `.`.
  Before each commit, read `git status` and `git diff --cached --stat`.
  Stop if a core file, a log or a `.env` is staged.
- **Pushing.** Never force-push. Resolve a conflict by merging
  `origin/main` into the branch.
- **Generated lists.** `docs/README.md`'s table and `SPEC.md`'s std lists
  come from `go run ./internal/lists`. On a conflict there, take either
  side, then regenerate. Never edit them by hand.
- **Local tests.** Run only the tests your change touches; CI runs the
  full suite. Run them one at a time across the whole machine, with at
  most 4 jobs:

  ```bash
  flock "$AGENTS/test.lock" env GOMAXPROCS=4 timeout 20m go test -p 4 ./internal/checker/...
  ```

  Use `ulimit -v` and `timeout` on builds and probes, but not on ASan
  binaries. Run everything headless.
- **Downloads.** `gh api` of raw files, RFCs, test vectors: ask the
  leader with `BLOCKED`, and the leader asks the user. Do not fetch
  first.
- **CI files belong to the CI optimizer.** These files are its alone:
  `.github/workflows/*`, `.github/actions/*`, `scripts/ci-*.sh` and the
  `ci-job` part of `scripts/test.sh`. A worker who needs a change there
  sends `CI ...` and works around it.
- **Commits** follow CONTRIBUTING.md: `area: what is now true`, lower
  case, under 72 characters, no full stop, and a body that says why.
  End each commit with the attribution trailer your session was given.
