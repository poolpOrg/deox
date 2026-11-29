# Documentation

Start here:

- [The tutorial](tutorial/README.md): fourteen chapters, from installing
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

Design sketches, for what is not settled. Each says at its top which
steps of its "How it would be built" are done, and each finished step
has a *Done* paragraph: what was built and which tests hold it.

| Sketch | Issue | Done | Not built yet |
|---|---|---|---|
| [Freestanding and WebAssembly builds](freestanding.md): a kernel's object, a WASI module, and a page that runs one | [#6](https://github.com/poolpOrg/deox/issues/6) | all five steps; WebAssembly 1–4 | stack switching in place of Asyncify |
| [Arenas](arenas.md): a region allocator made safe by the borrow rules | [#7](https://github.com/poolpOrg/deox/issues/7) | all four steps | |
| [Compile-time reflection](reflection.md): loops over a type's fields, in place of macros | [#8](https://github.com/poolpOrg/deox/issues/8) | 1–4, 6, 7; 5 begun | 5, constants where required |
| [Compile-time evaluation](consteval.md): values computed by pure functions, emitted as read-only data | [#9](https://github.com/poolpOrg/deox/issues/9) | 1, for a package-level `let`; 2, `const` | 3–7, floats first |
| [Literals for user types](literals.md): exact constants a decimal, a big integer or a rational takes as written | [#10](https://github.com/poolpOrg/deox/issues/10) | 1, 2 | 3–6, conversion at build time first |
| [Units of measure](units.md): dimensions on numbers, checked and erased | [#11](https://github.com/poolpOrg/deox/issues/11) | 1, 2 | 3–6, unit parameters first |
| [Operators with a scalar](operators.md): `v * k`, indexing and `**`, with no overloading | [#12](https://github.com/poolpOrg/deox/issues/12) | 1, 2 | 3–7, `index_mut` first |
| [Portable SIMD](simd.md): vector types with lane-wise operators | [#13](https://github.com/poolpOrg/deox/issues/13) | 1–3 | 4–9, reductions and lane functions first |
| [Declarative binary layout](layout.md): bit-field structs, wire formats, register blocks | [#14](https://github.com/poolpOrg/deox/issues/14) | 1–3 | 4–6, `@wire` structs first |
| [Checked effects](effects.md): `@noalloc`, `@nopanic`, `@noblock`, `@realtime` | [#15](https://github.com/poolpOrg/deox/issues/15) | all nine steps | |
| [Secret types](secrets.md): constant-time code held to its promise, secrets wiped | [#16](https://github.com/poolpOrg/deox/issues/16) | 1–4 | 5–8, `@ct_test` first |
| [Structured concurrency](scopes.md): task scopes that join, cancel and borrow | [#17](https://github.com/poolpOrg/deox/issues/17) | 1, `std/task` | 2–7, the static checks first |
| [Deterministic simulation](simulation.md): a seeded schedule and a virtual clock | [#18](https://github.com/poolpOrg/deox/issues/18) | 1, 2, under `-DDX_SIM` | 3–8, `deox test -sched` first |
| [Capabilities per package](capabilities.md): what each dependency may reach | [#19](https://github.com/poolpOrg/deox/issues/19) | 1, 2: what each function uses | 3–7, `deox audit` first; nothing enforced |
| [Commands as literals](commands.md): `cmd"..."` split at compile time, and scripts | [#20](https://github.com/poolpOrg/deox/issues/20) | 1, streams and pipelines in `process` | 2–6, the literal first |
| [Hardened builds](hardening.md): OpenBSD's mitigations, by default where they fit | [#146](https://github.com/poolpOrg/deox/issues/146) | 1–3: the default flags, landing pads, OpenBSD guards | 4–8, pledge first |
| [YAML and TOML](config-formats.md): all of TOML, the configuration subset of YAML, typed by `@tag` | [#458](https://github.com/poolpOrg/deox/issues/458) | 1, the sketch; 2, `std/encoding/toml`; 3, `std/encoding/yaml` | 4, the site |
| [The front end in deox](front-end-in-deox.md): a lexer, parser and formatter in deox, checked against the Go ones | [#474](https://github.com/poolpOrg/deox/issues/474) | 1–3: the lexer, the parser and the formatter match the Go ones | 4, the CI job |
| [Plotting](plotting.md): line, scatter, bar and histogram charts, written as SVG and PNG and shown in a notebook | [#460](https://github.com/poolpOrg/deox/issues/460) | 1, 2: the sketch, and SVG in `std/plot` | 3, 4: PNG, then the notebook |
| [MessagePack](msgpack.md): kloset's on-disk format, a Value and structs by `@tag`, as Go's libraries map them | [#482](https://github.com/poolpOrg/deox/issues/482) | 1, the sketch | 2–4, the dynamic codec first |

Every program, compiler error and output shown in the tutorial and in
the language pages is checked by `go test ./internal/tutorial`.
