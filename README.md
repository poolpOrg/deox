# aljunalang

A compiled, statically typed, general-purpose language: C's reach, Go's
feel and concurrency, Rust's safety without lifetimes, deterministic
cleanup, no tracing garbage collector.

- `SPEC.md` — semantics: memory model, concurrency, types, errors, packages,
  FFI, compiler plan.
- `SYNTAX.md` — how the semantics are spelled, with a complete example.
- `examples/` — the programs from `SYNTAX.md` as `.aj` files; they are the
  parser's test inputs.
- `cmd/aljuna` — the compiler driver. Today: `tokens` and `parse`.
- `internal/token`, `internal/lexer`, `internal/ast`, `internal/parser` —
  the front end, in Go.
- `bench/` — the word-count benchmark against C, Rust, and Go, with results.

## Status

Front end only. The parser reads every example and dumps a syntax tree.
There is no type checker and no code generation yet.

```
go build -o aljuna ./cmd/aljuna
./aljuna parse examples/wordcount.aj
go test ./...
```
