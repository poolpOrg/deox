# aljunalang

A compiled, statically typed, general-purpose language: C's reach, Go's
feel and concurrency, Rust's safety without lifetimes, deterministic
cleanup, no tracing garbage collector.

- `SPEC.md` — semantics: memory model, concurrency, types, errors, packages,
  FFI, compiler plan.
- `SYNTAX.md` — how the semantics are spelled, with a complete example.
- `examples/` — the programs from `SYNTAX.md` as `.aj` files; they are the
  parser's test inputs.
- `cmd/aljuna` — the compiler driver. Today: `tokens`, `parse`, `check`.
- `internal/token`, `internal/lexer`, `internal/ast`, `internal/parser` —
  the front end, in Go.
- `internal/types`, `internal/checker` — semantic types and the type and
  ownership checker.
- `std/` — the standard library, written in aljunalang. Today it is
  signatures with `@builtin` bodies plus a few real functions.
- `bench/` — the word-count benchmark against C, Rust, and Go, with results.

## Status

Front end and type checker. `aljuna check` resolves names and types,
infers generics, checks interface satisfaction, and enforces the ownership
rules of SPEC §2: moves, scoped borrows, explicit copies, parameter modes,
returned borrows, and what may cross a task boundary. The word counter in
`examples/wordcount.aj` checks clean; the other examples are syntax
sketches with undefined names. There is no code generation yet.

```
go build -o aljuna ./cmd/aljuna
./aljuna check examples/wordcount.aj
go test ./...
```
