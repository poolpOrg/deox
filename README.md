# aljunalang

A compiled, statically typed, general-purpose language: C's reach, Go's
feel and concurrency, Rust's safety without lifetimes, deterministic
cleanup, no tracing garbage collector.

- `SPEC.md` — semantics: memory model, concurrency, types, errors, packages,
  FFI, compiler plan.
- `SYNTAX.md` — how the semantics are spelled, with a complete example.
- `examples/` — the programs from `SYNTAX.md` as `.aj` files; they are the
  parser's test inputs.
- `cmd/aljuna` — the compiler driver: `tokens`, `parse`, `check`, `emit`,
  `build`.
- `internal/token`, `internal/lexer`, `internal/ast`, `internal/parser` —
  the front end, in Go.
- `internal/types`, `internal/checker` — semantic types and the type and
  ownership checker.
- `internal/cgen` — the C backend and the C runtime (`runtime/aj.h`,
  `runtime/aj.c`).
- `std/` — the standard library, written in aljunalang. Today it is
  signatures with `@builtin` bodies plus a few real functions.
- `bench/` — the word-count benchmark against C, Rust, and Go, with results.

## Status

The word counter compiles to a native binary and beats Rust on the
benchmark (`bench/RESULTS.md`). `aljuna check` resolves names and types,
infers generics, checks interface satisfaction, and enforces the ownership
rules of SPEC §2. `aljuna build` monomorphises, emits C with drop flags for
ownership, and calls the system C compiler.

The runtime is version 0 and says so: tasks are OS threads, an unbuffered
channel has one slot, `select` polls, a panic aborts without unwinding,
and reference counts go atomic per object the first time it crosses a
task. The M:N scheduler, the cycle collector, and unwinding are the next
runtime pieces. The checker does not yet enforce exclusivity.

```
go build -o aljuna ./cmd/aljuna
./aljuna build -o wordcount examples/wordcount.aj
./wordcount examples/*.aj
go test ./...
```
