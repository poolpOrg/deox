# Contributing

## Build

The compiler is one Go module with no dependencies. Go 1.26 or later
and a C compiler (`cc`) are all it takes.

```
go build -o aljuna ./cmd/aljuna
./aljuna check examples/hello/hello.aj
./aljuna build -o hello examples/hello/hello.aj && ./hello
```

The binary is ignored by git. The standard library is embedded in it at
build time and unpacked into `~/.cache/aljuna` on first use, so after
editing a file under `std/` either rebuild the driver or point it at
the tree: `ALJUNA_STD=$PWD/std ./aljuna test std/json`. The Go tests
always read `std/` from the tree.

## Where things live

| Path | What |
| --- | --- |
| `cmd/aljuna` | the driver: every command, the build cache, cross-compilation |
| `internal/token`, `lexer`, `ast`, `parser` | the front end |
| `internal/types`, `checker` | types, and the type and ownership checker |
| `internal/cgen` | the C backend (`gen.go`, `body.go`, `builtins.go`), the LLVM backend (`llvm*.go`), and the C runtime under `runtime/` |
| `internal/format`, `doc`, `lsp`, `testrun`, `cover`, `prof`, `modget` | `aljuna fmt`, `doc`, `lsp`, `test`, `cover`, `prof`, `get` |
| `internal/debugger` | the gdb and lldb scripts for `-g` builds, in Python; `aljuna gdb-script`, `lldb-script` |
| `std/` | the standard library, in aljunalang; each package's `_test.aj` files are its tests |
| `examples/` | programs that are also test inputs: each has an expected output in `internal/cgen/cgen_test.go` |
| `docs/` | the tutorial and the pages for readers of other languages, checked by `internal/tutorial` |
| `editors/` | editor support; `tree-sitter-aljuna/` is the tree-sitter grammar, which `go test ./editors` checks against the tree when `tree-sitter` is installed |
| `SPEC.md`, `SYNTAX.md` | the language: semantics, and how they are spelled |
| `scripts/` | `ci-test.sh` (the suite, failing on unexpected skips), `release.sh`, `linux-test.sh` (the suite in Docker) |

## Tests

```
go vet ./...
gofmt -l .                  # must print nothing; a test at the root enforces it
go test ./...               # everything
```

`go test ./...` takes a while, almost all of it in two packages. What
each costs, measured on a four-core machine that was busy with other
work at the time (an idle one is faster):

| Command | Time | What it runs |
| --- | --- | --- |
| `go test . ./internal/doc ./internal/format` | 4 s | gofmt over the tree; the doc guards over `std/`; the formatter's round trip over every `.aj` file |
| `go test ./internal/checker` | 40 s | the checker's accept and reject cases |
| `go test ./internal/lsp` | 25 s | the language server over the repository |
| `go test ./internal/testrun` | 10 s idle, over 2 min loaded | every std package's `@test` functions |
| `go test ./internal/tutorial` | 7 s, 30 s with a cold cache | every block of `docs/` |
| `go test ./internal/cgen` | about 7 min | every example and test program under both backends, and the interop tests |
| `go test ./cmd/aljuna` | several minutes | the driver end to end: gdb, valgrind, profiles, coverage, cross builds |

Run the two long ones once, at the end, and not at the same time: each
starts many C compilers, and several heavy runs at once have run a
machine out of memory. While working, run one subtest:

```
go test ./internal/cgen -run 'TestPrograms/lisp|TestLLVMBackend/lisp'
go test ./internal/testrun -run 'TestStdPackages/json$'
./aljuna test std/json                     # the same tests, through the driver
./aljuna test -bench std/sha256            # and its benchmarks
go test ./internal/checker -run TestErrors
```

Many tests compare the library with a reference tool and skip, saying
why, when the tool is missing: clang, gdb, valgrind, qemu, musl-gcc,
OpenSSL, python3 with `cryptography`, `pynacl` and `blake3`, `b3sum`.
`go test -v` shows the skips. CI installs the tools and runs the suite
through `scripts/ci-test.sh`, which fails on a skip the job does not
list, so that a missing tool cannot hide a test; see
`.github/workflows/ci.yml` for what each job installs.

## The documentation is tested

Every fenced block under `docs/` that shows a program, an error or an
output is tied to a file under a `code/` directory, and
`go test ./internal/tutorial` compiles, runs and compares them; its
package comment (`internal/tutorial/doc.go`) lists the markers. To
change an example, edit the `.aj` file, run `./aljuna fmt` on it, then

```
go test ./internal/tutorial -update
```

which copies the files into the pages and rewrites the shown errors and
outputs from what the toolchain says now. Read the diff: a changed
error message is a change to the tutorial's prose as well.

## Adding a standard package

1. Create `std/NAME/NAME.aj`. Open the file with a `//` comment: that
   is the package's overview, which `aljuna doc NAME` prints first.
   Every exported declaration (`pub`) carries a `///` comment directly
   above it.
2. Create `std/NAME/NAME_test.aj` with `@test fn` functions that test
   behaviour: known answers, round trips, a comparison with a system
   tool.
3. Run `./aljuna fmt` on the files you added, and only on those.
4. `go test ./internal/doc ./internal/testrun ./internal/format`. The
   first fails for a package without an overview or an exported name
   without a comment (`TestStd`); the second for a package without a
   test file or with a failing test; the third if the formatter's
   output for a file does not parse back to the same tree.
5. List the package in SPEC.md §8.2 and in the README, in a sentence.

Nothing registers a package: `stdlib.go` embeds the whole `std/` tree,
and an import path without a dot in its first element resolves there.

## Adding a builtin

Most of the library is written in the language. A function that must
be implemented in C is declared in its package with no body:

```
/// What it does.
@builtin pub fn name(s: string) -> size
```

Its body is written by `emitBuiltin` in `internal/cgen/builtins.go`:
add a `case "PACKAGE.RECEIVER.NAME":` (the receiver is empty for a
plain function, as in `"strings..index"`) that sets `body` to C. In it
a parameter `x` is `p_x` and the receiver is `self`. Anything longer
than a few lines belongs in a function of the runtime,
`internal/cgen/runtime/aj.c`, declared in `aj.h`, that the body calls.
The LLVM backend reaches builtins through their C instances, so there
is usually nothing to add there; `TestLLVMBackend` tells you when there
is. Then test it from the package's `_test.aj`.

A new attribute, keyword or piece of syntax is a change to SYNTAX.md
first: the set of attributes is closed.

## Go code

`gofmt`, `go vet`. Errors are wrapped with `%w` and context. No `panic`
outside `main`. No unbounded read of input the program did not produce.
Exported identifiers are documented. Comments say why, briefly. The
module has no dependencies and should keep none.

## Commits

One commit per change that stands on its own, with its tests and its
documentation. The subject is an area, a colon, and what is now true,
in lower case, under 72 characters, with no full stop:

```
checker: a slice variable borrows what it views
runtime: a keyed hash for Map and Set
http, net: a server outlives a temporary accept error
std: hkdf and pbkdf2, over any hash
```

The area is the package or the part of the tree (`checker`, `cgen`,
`runtime`, `parser`, `lsp`, `std`, `std/aes`, `docs`, `ci`); two areas
are joined with a comma. The body says what the change does and why, in
plain sentences, and what was found on the way. Read `git log` for the
tone.

## Changing the runtime for Windows

The runtime is written against POSIX, and what a system does its own
way is behind `internal/cgen/runtime/aj_os.h`: `aj_os_posix.c` for
Linux, macOS and the BSDs, `aj_os_windows.h` and `aj_os_windows.c`
for Windows. `aj.c` never names a system; a POSIX call it starts
making needs a counterpart in `aj_os_windows.h` (the list of names
there, and the same list undone at the top of `aj_os_windows.c`).

Without a Windows machine a change can be compiled, linked and, where
it is text, tested:

```
sudo apt install gcc-mingw-w64-x86-64
./aljuna build -target windows/amd64 -o hello.exe examples/hello/hello.aj
go test ./cmd/aljuna -run 'TestWindows|TestCrossObjects'   # every example and every std package's tests, compiled and linked
go test ./internal/cgen -run TestWindows                   # command-line quoting and UTF-16, on this machine
./aljuna test std/winpath                                  # Windows path rules, on this machine
```

The runtime's Windows files are kept free of warnings under `-Wall
-Wextra` with both `x86_64-w64-mingw32-gcc` and `clang
--target=x86_64-w64-mingw32`. Running is the Windows job's part in
CI: it builds natively under MSYS2, runs the standard library's tests
and the examples' selftests, and runs what the Linux job cross-built;
read its log, every step of it runs whatever the one before did.
docs/windows.md describes what users see.

## Continuous integration and releases

`.github/workflows/ci.yml` runs on every push to `main` and every pull
request: gofmt, vet and shellcheck; the fast packages; `./cmd/aljuna`;
`./internal/cgen` in two halves; and jobs for macOS and Windows (native,
and cross-built on Linux) that do not yet fail the workflow.
`.github/workflows/platforms.yml` runs once a week and on request
(Actions, "platforms", Run workflow): the driver's and the backends'
suites on macOS, and FreeBSD in a virtual machine, which cost too many
runner-minutes for every push. `.github/workflows/release.yml` runs on a tag `v*`:
`scripts/release.sh` builds the driver for linux and darwin on amd64
and arm64, and the archives and their `SHA256SUMS` are attested and
published. `install.sh` at the root installs from a release.
