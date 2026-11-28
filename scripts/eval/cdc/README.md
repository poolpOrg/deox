# Agent porting eval: go-cdc-chunkers

Harness for measuring how fast and how cheaply a headless agent ports
github.com/PlakarKorp/go-cdc-chunkers v2.0.0 to deox, Rust and Go (the Go
run is a control: a fresh implementation). The report is meant for
docs/eval/agent-cdc.md.

    EVAL_ROOT=/some/dir ./setup.sh     # clone the reference, make vectors, build deox
    EVAL_ROOT=/some/dir CLAUDE=claude ./run.sh deox    # also: rust, go
    EVAL_ROOT=/some/dir ./check.sh deox

- refdump/ is the oracle: it writes seeded inputs and the boundaries the Go
  library gives for them, for 10 algorithms and 2 option sets: 100 public
  cases the agent sees and 100 held-out ones that only grade.
- prompt.md is the shared prompt; lang/*.md fills its one per-language block.
- run.sh runs `claude -p --output-format stream-json` in an empty directory
  (same model, effort and budget cap for every language; web tools and
  subagents off) and keeps the transcript and timings.
- check.sh runs the language's clean checks (fmt, vet/clippy/deox check,
  tests), builds cdcdump and compares it on every case.

Status: postponed until in-flight work lands. The grader passes 200/200 on a
wrapper around the original library. First deox and Go runs were stopped
after 4 minutes and 28 turns each ($1.92 and $2.00); no results yet. Rust
needs a toolchain installed (`brew install rust`).
