# Documentation

Start here:

- [The tutorial](tutorial/README.md): eleven chapters, from installing
  the compiler to a small complete tool.
- Coming from another language, a page of equivalents and the three
  things that will surprise you: [Go](from-go.md), [Rust](from-rust.md),
  [Python](from-python.md), [C](from-c.md).

Reference:

- [SYNTAX.md](../SYNTAX.md): how the language is spelled, in one
  document short enough to read whole.
- [SPEC.md](../SPEC.md): the semantics. Memory model (§2), types (§3),
  numbers (§4), strings (§5), concurrency (§6), errors (§7), packages
  and modules (§8), calling C (§9), the toolchain (§10).
- The standard library documents itself: `deox doc strings`,
  `deox doc strings.split`, or `deox doc -html -o site std` for a
  static site of all of it.
- [`examples/`](../examples): about thirty programs, each with a
  self-test, that the test suite builds and runs.

Tools and project:

- Systems: [macOS](macos.md), [Windows](windows.md),
  [FreeBSD](freebsd.md): what to install, what differs, what is
  tested where.
- [Debugging](debugging.md): gdb and lldb on a `-g` build, values and
  tasks as the source reads, core files after a panic.
- [Editor support](../editors/README.md): VS Code, Vim and Neovim,
  Emacs, Helix.
- [CONTRIBUTING.md](../CONTRIBUTING.md): building, testing, adding to
  the standard library.
- [README.md](../README.md): what deox is, how to install it, and the
  commands.
- [The implementation](implementation.md): the layout of the
  repository, the status of each part, debugging, profiling,
  cross-compiling, modules and the build cache.

Design sketches, for what is not settled:

- [Freestanding and WebAssembly builds](freestanding.md): a kernel's
  object, a WASI module, and a page that runs one.
- [Arenas](arenas.md): a region allocator made safe by the borrow
  rules, and the one struct that may hold a borrow.
- [Compile-time reflection](reflection.md): loops over a type's fields,
  checked where they are written, in place of macros.
- [Compile-time evaluation](consteval.md): `const` values computed by
  ordinary pure functions, emitted as read-only data.
- [Literals for user types](literals.md): exact constants that a
  decimal, a big integer or a rational takes as written.
- [Units of measure](units.md): dimensions on numbers, checked at
  compile time and erased before code is generated.
- [Operators with a scalar](operators.md): `v * k` from one declared
  scalar type, indexing and `**`, with no overloading.
- [Portable SIMD](simd.md): vector types with lane-wise operators,
  lowered by both backends.
- [Declarative binary layout](layout.md): bit-field structs, wire
  formats with a byte order, and register blocks.
- [Checked effects](effects.md): `@noalloc`, `@nopanic`, `@noblock`
  and `@realtime`, checked through every call.
- [Secret types](secrets.md): constant-time code that the checker holds
  to its promise, and secrets wiped when they end.
- [Structured concurrency](scopes.md): task scopes that join, cancel,
  carry deadlines and let tasks borrow from the frame.
- [Deterministic simulation](simulation.md): tests run on a seeded
  schedule and a virtual clock, replayed from the seed.
- [Capabilities per package](capabilities.md): what each dependency may
  reach, granted in the manifest and checked through imports.
- [Commands as literals](commands.md): `cmd"..."` split at compile
  time, so no argument can be re-split, and scripts without `main`.

Every program, compiler error and output shown in the tutorial and in
the language pages is checked by `go test ./internal/tutorial`.
