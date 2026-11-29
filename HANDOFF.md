# deox: handoff of the multi-agent work

State as of 2026-11-29 ~10:30 UTC. Written for a new coordinating Claude
session on another machine, with no memory of the previous one. Read all of
this before starting any session.

## What this is

The user (gilles, deox's author) had one coordinating session run ~40
parallel Claude sessions against the issues of
[poolpOrg/deox](https://github.com/poolpOrg/deox). Each issue has a design
sketch in `docs/*.md` with numbered steps; the issue body carries a "Steps"
checklist. Each worker session did one step per PR, ticked the box when it
merged, and closed the issue when all steps were in. Issue #21 is the
roadmap tracker over all of them.

Nothing runs on the new machine yet. Every worker session lived on the old
machine and none of them moves with this file.

## Getting the work onto the new machine

```bash
git clone git@github.com:poolpOrg/deox.git ~/Wip/github.com/poolpOrg/deox
cd ~/Wip/github.com/poolpOrg/deox
git fetch origin 'refs/heads/*:refs/remotes/origin/*'
```

Tools the workers needed: Go, clang (17+ for `-backend=llvm`), gcc,
libssl-dev/libsqlite3-dev equivalents, python3, Docker (Linux test
containers on macOS), `tree-sitter-cli@0.27.2` (npm). Optional: shellcheck,
Valgrind (crypto step 4), Jupyter (#82), pyarrow in a scratch venv (#75).

Repo test entry points: `scripts/test.sh ci-job NAME` (lint, fast, prose,
...), `go test ./internal/checker -run TestStdCaps -update-caps`,
`go test ./internal/tutorial -run TestBlocks -update`. Build the compiler
with `go build -o deox ./cmd/deox`, never a stale `deox` from `~/go/bin`.

## Priorities the user set (keep to them)

The user asked for prioritization over raw parallelism:

1. **Tier 1: make main green.** Most failures every PR sees come from main.
2. **Tier 2: issues that unblock others or are 1-2 steps from closing.**
3. **Tier 3: long features: paused** until tiers 1 and 2 are done. Resume
   them one or two at a time, not all at once.

## Tier 1: main's CI

- **#217** `fix/ci-on-prs`: runs the Linux test jobs on PRs and on pushes
  to main, and makes arm64 count. Main must pass the full suite before it
  can merge. It's still red. Its latest run failed `test (all but the
  driver...)`, cgen and arm64.
- **Fix PRs in flight**, each with auto-merge on, waiting for CI:
  - #385 TestWasm
  - #387 REPL libm
  - #393 simulated sockets
  - #394 linux/386 panic traces
  - #395 iOS/macOS off pull requests, which the user approved
- **Already merged:** #384 (iOS skips), #388 (Jupyter) and #389
  (TestWebBrowser).
- Once they land: merge origin/main into #217, rerun, and fix what's left
  with one small PR per cause.
- **Known flakes:** `TestBuildConditionErrors` (checker) has been seen
  failing on main.

## Tier 2

| Issue | State | Next |
|---|---|---|
| #10 literals for user types | 3/6 | Step 4 merged as PR #382, but isn't ticked yet: tick it. Steps 5 and 6 are on `handoff/poolpOrg/literals-step5` and `handoff/poolpOrg/literals-step6`, which merge each previous step in. Open each as a PR once the step before it lands. |
| #81 complex/rational | 4/5 | Step 4 (literals) depends on #10's steps 3-5. Do it after #10. |

Closed in this pass: #9 (step 7 deferred), #15, #16, #17, #18, #63, #71
(optional SLH-DSA step 6 deferred) and #79.

## Tier 3: paused (each session landed or parked its step)

| Issue | Done | Where it stopped |
|---|---|---|
| #66 QUIC/HTTP3 | 6/10 | Steps 7-10 pushed on `poolpOrg/https-h3`, no PR. |
| #69 gRPC | 4/7 | Step 5 WIP on deox-grpc branch `streaming` (cfaf6dd). One streaming test in ~30 runs dies with no output, cause not found. |
| #72 hw crypto | 4/7 | Step 5 (AES) WIP on `handoff/poolpOrg/hwcrypto-aes`. |
| #73 crypto assurance | 5/8 | Paused before step 6. |
| #76 parser generator | 2/5 | Step 3 pushed on `poolpOrg/peg-step3` (c7b2fa44), no PR. The checker passes except TestBuildConditionErrors, which also fails on main. |
| #78 GPU | 6/9 | Step 7 not started. The design is decided (below), and the sketch change is on `poolpOrg/gpu-step7-decision` (e2b158ca), to go in as step 7's first commit. |
| #84 mobile | 5/6 | Step 6 (sample apps) not started. The new iOS job left four packages failing, one a crash in std/task. |
| #85 GUIs | 4/6 | Step 5 is PR #354, but CI never started on it, so it needs a push or a main merge. |
| #86 ML | 6/8 | Step 7 is PR #362 with auto-merge off and a stale arm64 failure, so it needs a main merge. Step 8 needs `brew install llama.cpp`: **ask the user first** (it's a download). |
| #82 Jupyter | all merged | Step 7 (Windows) has never run on Windows. It needs a `platforms` run (push `main:platforms`). |

**Parked by the user, don't touch:**
- **#68** (agent reference eval): "not now".
- **#146** (OpenBSD hardening): closed as not planned for now. Step 4 WIP
  is on `poolpOrg/hardening-step4` (63b65780).

**Other open PRs:**
- **#268:** an old std.golden refresh failing main-wide jobs. Check
  whether it's still needed, or let it rebase.

## Branches pushed for the handoff

Every local branch with commits that weren't on GitHub is pushed under
`handoff/<name>`. Some are leftovers kept only so nothing was lost:

- **Real work in progress:**
  - `handoff/poolpOrg/literals-step5` and `-step6` (#10)
  - `handoff/poolpOrg/hwcrypto-aes` (#72)
  - `handoff/poolpOrg/quic-recovery` and `handoff/poolpOrg/quic-udp` (#66)
  - `handoff/poolpOrg/scopes-tsan` (a ThreadSanitizer experiment from #17,
    to become its own issue)
  - `handoff/web/83-step1-event-loop` (#83)
  - `handoff/fix-linux-link`, `handoff/fix/ffi-handle-none` and
    `handoff/fix/floats-wip` (fix-main-suite agents' leftovers: check
    against main before reusing)
- **Probably obsolete:**
  - `handoff/poolpOrg/secret-step3-55c695` and `handoff/secret/step3-alt`
    (superseded by #48)
  - `handoff/tmp-bench2`
  - `handoff/poolpOrg/r2-16-step7` and `handoff/poolpOrg/simd-step7`
    (WIP docs)
  - `handoff/poolpOrg/sketch-63-1d5577`

Once you've used or dismissed them, delete them, but **ask the user first**.

## Design decisions the user made (don't reopen)

- QUIC: TLS written in deox.
- #72: widen `from_bits`.
- #84: Go-style `android/` and `ios/` names; fixed API 29 and iOS 15.
- #19: clock and random strict; env is its own capability.
- #77: drop step 4.
- #73: `std/internal/ct`.
- #66: Machine internal.
- #18: a task has a host.
- #20: a new warning class.
- #17: substitute test.
- #75: pyarrow installed in a scratch venv.
- #78 floats: exact `/` and sqrt, opt-in flushing.
- #78 workgroups: `@kernel(workgroup: N)` with a `tile: shared [N]T`
  parameter mode, `gpu.local_index()`/`gpu.group_index()`, barriers only
  at a kernel's top level or in constant-bounded range loops, writes only
  to your own `tile[gpu.local_index()]` between barriers, and `gpu.cpu()`
  runs phase by phase.
- #63: int, size and offset stay 64 bits.
- #85: counted handles, then A′.
- #69: http2 StreamHandler.
- #71: one attempt with a constant-time sampler.
- #146: golden list experimental, open before pledge.
- #82: install Jupyter in CI.
- #9 step 7: deferred, keep `internal/unicodegen`.

## CI and repo mechanics

- **Main's ruleset:** id 28308243, "main: all checks". It requires the
  check named `all checks`, with strict off and no approvals.
  `.github/workflows/automerge.yml` turns auto-merge on for every PR.
- **The two workflows:**
  - `ci.yml`: code. Its `all` job is the gate. The Linux test jobs run
    only on `ci` pushes until #217 lands.
  - `prose.yml`: docs, editors and htdocs. Its gate renames itself to
    `prose gate (ci.yml decides)` when ci.yml also runs, so a PR can't
    merge before its tests (#317).
- **htdocs:** generated pages aren't committed (`htdocs/.gitignore`).
  `site.yml` builds them from main onto branch `site`. The site has a red
  "work in progress, do not use" banner the user asked for.
- **Branch names:** can't start with `ci/` or `site/`, because branches
  `ci` and `site` exist. Use `fix/...`.
- **`gh pr update-branch`:** can falsely report conflicts when workflow
  files change. Merge locally and push instead.
- **Path filters:** a PR with zero changed files triggers no path-filtered
  workflow. Close it.
- **macOS runners:** scarce (public repo). Keep Apple jobs off PRs (#395).

## How the user wants the coordination run

- **Questions:** put blocking design questions to the user in chat with the
  options laid out, then relay the answer to the session. Don't leave them
  only as issue comments.
- **Continuous sessions:** when a worker finishes a step, it picks the next
  one right away. Avoid "waves" where everyone finishes and idles. Tell
  workers that main's own failures belong to the main-fixing session and
  aren't a reason to stop.
- **Cleanup:** close sessions that are done; tick issue boxes and close
  finished issues.
- **Never:**
  - Force-push.
  - Run paid evals.
  - Do for a worker an action its own permission check refused. Surface
    it to the user instead.
- **Ask the user first:** before downloads (brew/npm), deleting branches,
  or closing issues that aren't fully done.
- **Still owed by the user:**
  - A Safari manual check for #83.
  - A review of `poolpOrg/deox-postgres#3`.

## Commit and PR attribution

Commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
PR bodies end with
`🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
