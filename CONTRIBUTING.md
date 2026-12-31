# Contributing

## Build

The compiler is one Go module with no dependencies. Go 1.26 or later
and a C compiler (`cc`) are all it takes.

```
go build -o deox ./cmd/deox
./deox check examples/hello/hello.dx
./deox build -o hello examples/hello/hello.dx && ./hello
```

The binary is ignored by git. The standard library is embedded in it at
build time and unpacked into `~/.cache/deox` on first use, so after
editing a file under `std/` either rebuild the driver or point it at
the tree: `DEOX_STD=$PWD/std ./deox test std/encoding/json`. The Go tests
always read `std/` from the tree.

## Where things live

| Path | What |
| --- | --- |
| `cmd/deox` | the driver: every command, the build cache, cross-compilation |
| `internal/token`, `lexer`, `ast`, `parser` | the front end |
| `internal/types`, `checker` | types, and the type and ownership checker |
| `internal/cgen` | the C backend (`gen.go`, `body.go`, `builtins.go`), the LLVM backend (`llvm*.go`), and the C runtime under `runtime/` |
| `internal/gpugen` | a `@kernel`'s SPIR-V module, which `gpu.Device.run` hands to a Vulkan device (docs/gpu.md) |
| `internal/format`, `doc`, `lsp`, `testrun`, `cover`, `prof`, `modget`, `bind` | `deox fmt`, `doc`, `lsp`, `test`, `cover`, `prof`, `get`, `bind` |
| `internal/debugger` | the gdb and lldb scripts for `-g` builds, in Python; `deox gdb-script`, `lldb-script` |
| `std/` | the standard library, in deox; each package's `_test.dx` files are its tests |
| `examples/` | programs that are also test inputs: each has an expected output in `internal/cgen/cgen_test.go` |
| `docs/` | the tutorial and the pages for readers of other languages, checked by `internal/tutorial` |
| `editors/` | editor support; `tree-sitter-deox/` is the tree-sitter grammar, which `go test ./editors` checks against the tree when `tree-sitter` is installed |
| `SPEC.md`, `SYNTAX.md` | the language: semantics, and how they are spelled |
| `scripts/` | `test.sh` (one way into the tests, on a desk and in CI), `ci-test.sh` (`go test -v`, failing on unexpected skips), `selftests.sh` (the examples' own), `backends.sh` (every example under both backends), `ci-apt.sh`, `ci-npm.sh` and `ci-changes.sh` (CI's), `release.sh`, `linux-test.sh` (the suite in Docker) |

## Tests

```
scripts/test.sh quick           # gofmt, vet, go test -short ./...
scripts/test.sh full            # every Linux job of CI, one after another
scripts/test.sh ci-job driver   # one job, as CI runs it; `scripts/test.sh list` names them
scripts/test.sh pkg ./internal/x # these packages, failing on a skip CI would refuse
go test ./...                   # everything, package beside package
```

`quick` is what to run while working: every package, and in each the
quick part. `-short` leaves out, saying so in each skip, the groups
that are slow and seldom the ones a change breaks: what is built and
linked for other targets, valgrind, qemu, the tests that compare the
library with OpenSSL, python and the system's archivers, the
profiler's sampling, and fourteen slow programs of the backends'
tables. CI never passes `-short`.

What each costs, on a four-core machine that was busy with other work
(load average 3 to 12) while it was measured; an idle one is faster.
"Before" is before the runtime was compiled once a run and the tables
ran in parallel, for what a regression would look like:

| Command | Time | Before | What it runs |
| --- | --- | --- | --- |
| `go test . ./internal/doc ./internal/format` | 4 s | | gofmt over the tree; the doc guards over `std/`; the formatter's round trip over every `.dx` file |
| `go test -timeout 25m ./internal/checker` | 15.5 to 16.5 min, the whole package on one machine (933 s in CI's fast shard, 993 s on a desk at load 15 to 18, 31 December), against the 40 s this table gave when it was made: past go test's default `-timeout` of 10 minutes, which panics | | the checker's accept and reject cases |
| `go test ./internal/lsp` | 25 s | | the language server over the repository |
| `go test ./internal/tutorial` | 7 s, 30 s with a cold cache | | every block of `docs/` |
| `go test ./internal/testrun` | 1.5 to 2 min | | every std package's `@test` functions |
| `go test ./internal/cgen` | 3.5 to 4.5 min | 21 min | every example and test program under both backends, and the interop tests |
| `go test ./internal/cgen -run 'TestPrograms$'` | 35 s | 5.6 min | the C backend's table |
| `go test ./internal/cgen -run TestLLVMBackend` | 45 s after TestPrograms, which builds the C side of nearly every program; 1.5 min alone | 10.7 min | the LLVM backend's, each program against the C backend's build |
| `go test -timeout 2h ./cmd/deox` | 75 to 82 min, the sum of the go test times of CI's driver shards (five then), each the package's share on a 4-CPU runner (31 December), against the 5 to 7 min the whole package took on a desk when this table was made; one test or file at a time with `-run` | | the driver end to end: gdb, valgrind, profiles, coverage, cross builds |
| `go test -short ./...` | 5 min; 7 min with `-p 1 -parallel 2` on two processors | | |
| `scripts/test.sh full` | 17 min on two processors of an idle machine: driver 3.6, windows-cross 3.1, cgen-c 3.2, cgen-llvm 3.8, fast 3.2 | | |

Where the time goes inside the two long packages is the C compiler:
a unit of a program at `-O1` is a third of a second, the runtime a
second and a half. So the runtime is compiled once per compiler and
flags for a run, and a program is built once however many tests run
it. To see it again, put a `cc` that logs its runs first on the PATH.

`go test ./...` runs four packages at a time, and each of the long ones
four tests at a time, each a C compiler. That is some nineteen minutes
of processor time in all, seven of them `cmd/deox`'s, which shares
the machine with the others for most of its run: on four cores with
nothing else to do every package ends well inside Go's ten minutes a
package, and on a machine that is busy `cmd/deox` has passed them
(the tests that build for Windows alone are three minutes of mingw-w64).
`scripts/test.sh full` runs one package after another with the
timeouts CI gives them, and is what to run on a busy machine or one
short of memory; so is `go test -timeout 30m ./...`.

While working, run one subtest:

```
go test ./internal/cgen -run 'TestPrograms/lisp|TestLLVMBackend/lisp'
go test ./internal/testrun -run 'TestStdPackages/json$'
./deox test std/encoding/json                     # the same tests, through the driver
./deox test -bench std/crypto/sha256            # and its benchmarks
go test ./internal/checker -run TestErrors
go test ./cmd/deox -run 'TestPanicTrace/debug'
```

Many tests compare the library with a reference tool and skip, saying
why, when the tool is missing: clang, gdb, valgrind, qemu, musl-gcc,
the mingw-w64 cross compiler, OpenSSL, python3 with `cryptography`,
`pynacl` and `blake3`, `b3sum`. The tests of published vectors skip
without the files: the Wycheproof tests read `$DEOX_WYCHEPROOF`
(`testvectors_v1` of github.com/C2SP/wycheproof), and `TestACVP` reads
`$DEOX_ACVP` (`gen-val/json-files` of github.com/usnistgov/ACVP-Server),
which CI fetches at the commits .github/workflows/ci.yml pins; set
`DEOX_ACVP_LDT=all` for every one of ACVP's large data tests, 150 GiB
of hashing, rather than the smallest of each hash. `go test -v` shows
the skips. In CI a job installs the tools and fails on a skip that
`scripts/test.sh` does not allow it, so that a missing tool cannot hide
a test. On a desk `scripts/test.sh ci-job NAME` lists the skips and
allows them; `TEST_STRICT=1` holds it to CI's list.
Before pushing a test that skips, run its package with
`scripts/test.sh pkg PKG...`: it holds the package to the list of the
job that runs it in CI, so a `t.Skip` whose reason that job does not
list fails on the desk, not on a runner. Give the job's list the reason,
in `scripts/test.sh`, if the skip is right there.

### Writing a test that stays fast, and does not flake

- In `internal/cgen`, build through `compile`, `compileC` or
  `compileLLVM`: they link the runtime of the run and build a text
  once. In `cmd/deox`, pass `sharedCache(t)` as the driver's cache
  unless the test looks at the cache itself.
- A new entry of `TestPrograms` or `TestLLVMBackend` runs beside the
  others, in a directory of its own: it must not listen on a port it
  chose, write outside its directory, or depend on the time.
- A test that only builds and compares calls `t.Parallel()`. A test
  that measures time or processor shares, sends signals, starts a
  server on a port found a moment earlier, or runs under valgrind, gdb
  or qemu does not: go test runs those first, one at a time.
- A bound on time is a statement about the machine as much as about
  the code. Prefer the processor time of the child
  (`cmd.ProcessState.UserTime()`) to the clock, a ratio to a duration,
  and a margin of ten times to a margin of two; where only the clock
  will do, say in the comment what the regression costs, so the next
  reader can tell a slow runner from a real failure.
- Something slow that a quick run can do without calls
  `slow(t, "what it does")`, which skips it under `-short`.

## The documentation is tested

Every fenced block under `docs/` that shows a program, an error or an
output is tied to a file under a `code/` directory, and
`go test ./internal/tutorial` compiles, runs and compares them; its
package comment (`internal/tutorial/doc.go`) lists the markers. To
change an example, edit the `.dx` file, run `./deox fmt` on it, then

```
go test ./internal/tutorial -update
```

which copies the files into the pages and rewrites the shown errors and
outputs from what the toolchain says now. Read the diff: a changed
error message is a change to the tutorial's prose as well.

## The generated lists

Two lists are written by `go run ./internal/lists`, never by hand: the
table of design sketches in docs/README.md, and the list of standard
packages in SPEC.md §8.2. Each sits between a
`<!-- generated: NAME ... -->` and a `<!-- end generated: NAME -->`
line, and is made from the files it lists:

- a sketch's row, from its `docs/*.md` file: the title
  (`# Topic: a design sketch`), the `Issue:` line under its Status
  (`Issue: [#N](https://github.com/poolpOrg/deox/issues/N).`), the
  first sentence of its `Status:` line, and how many of the steps of
  "How it would be built" have a *Done*, a *Deferred* or a *Dropped*
  paragraph;
- a package's line, from the first sentence of its overview, the `//`
  comment that opens `std/PATH/NAME.dx`.

A pull request that adds a sketch, finishes one of its steps or adds a
package edits only that file and leaves the lists alone: two that each
added one used to change neighbouring rows and conflict. After a push
to main, .github/workflows/lists.yml writes the lists again and, when
they changed, opens or updates one pull request from the branch
lists/refresh, which is merged like any other once its checks pass.
`go test ./internal/lists` fails on main when a list is not what the
files say, and names the command; on a pull request it skips.
`go run ./internal/lists` still writes them on a desk, to see them.

A third is the other way round: scripts/std-platforms.txt, each std
`.dx` file and the platform targets that build it (linux/amd64,
linux/arm64, android/arm64, ios/arm64, windows/amd64), as the checker
reads its name and its `@build` lines. scripts/ci-changes.sh picks a
pull request's arm64, Android, iOS and Windows jobs by it, so a pull
request that adds, removes or renames a std file, or changes an
`@build` line, writes it itself:

    go run ./internal/lists platforms

which leaves the other two lists alone. The quick tier's lint part and
`go test ./internal/lists` fail on a pull request whose list is stale,
and a std file with no line in it runs every platform job.

## Adding a standard package

1. Create `std/NAME/NAME.dx`. Open the file with a `//` comment: that
   is the package's overview, which `deox doc NAME` prints first.
   Every exported declaration (`pub`) carries a `///` comment directly
   above it.
2. Create `std/NAME/NAME_test.dx` with `@test fn` functions that test
   behaviour: known answers, round trips, a comparison with a system
   tool.
3. Run `./deox fmt` on the files you added, and only on those.
4. `go test ./internal/doc ./internal/testrun ./internal/format`. The
   first fails for a package without an overview or an exported name
   without a comment (`TestStd`); the second for a package without a
   test file or with a failing test; the third if the formatter's
   output for a file does not parse back to the same tree.
5. Say what it is in the README, in a sentence. SPEC.md §8.2's list
   gets the package, with the first sentence of its overview, after
   the pull request merges (.github/workflows/lists.yml).

Nothing registers a package: `stdlib.go` embeds the whole `std/` tree,
and an import path without a dot in its first element resolves there.

## Adding a builtin

Most of the library is written in the language. A function that must
be implemented in C is declared in its package with no body:

```
/// What it does.
@builtin pub fn name(s: string) -> int
```

Its body is written by `emitBuiltin` in `internal/cgen/builtins.go`:
add a `case "PACKAGE.RECEIVER.NAME":` (the receiver is empty for a
plain function, as in `"strings..index"`) that sets `body` to C. In it
a parameter `x` is `p_x` and the receiver is `self`. Anything longer
than a few lines belongs in a function of the runtime,
`internal/cgen/runtime/deox.c`, declared in `deox.h`, that the body calls.
The LLVM backend reaches builtins through their C instances, so there
is usually nothing to add there; `TestLLVMBackend` tells you when there
is. Then test it from the package's `_test.dx`.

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
`runtime`, `parser`, `lsp`, `std`, `std/crypto/aes`, `docs`, `ci`); two areas
are joined with a comma. The body says what the change does and why, in
plain sentences, and what was found on the way. Read `git log` for the
tone.

## The runtime's core

`internal/cgen/runtime/deox_core.h` and `deox_core.c` are the part of
the runtime that needs no operating system: strings, builders, lists,
counted headers and the checks. They include only `stddef.h`,
`stdint.h` and `stdbool.h`, call `__builtin_memcpy` and the like rather
than the C library's, and reach the rest of the runtime only through
the hooks the header declares (allocation, `dx_panic_cstr`).
`TestCoreIsFreestanding` in `internal/cgen` compiles them alone with
`-ffreestanding -nostdinc` and fails on any other symbol. A change that
needs more belongs in `deox.h`/`deox.c`, or adds a hook.

## Changing the runtime for Windows

The runtime is written against POSIX, and what a system does its own
way is behind `internal/cgen/runtime/deox_os.h`: `deox_os_posix.c` for
Linux, macOS and the BSDs, `deox_os_windows.h` and `deox_os_windows.c`
for Windows. `deox.c` never names a system; a POSIX call it starts
making needs a counterpart in `deox_os_windows.h` (the list of names
there, and the same list undone at the top of `deox_os_windows.c`).

Without a Windows machine a change can be compiled, linked and, where
it is text, tested:

```
sudo apt install gcc-mingw-w64-x86-64
./deox build -target windows/amd64 -o hello.exe examples/hello/hello.dx
go test ./cmd/deox -run 'TestWindows|TestCrossObjects'   # every example and every std package's tests, compiled and linked
go test ./internal/cgen -run TestWindows                   # command-line quoting and UTF-16, on this machine
./deox test std/path/winpath                                  # Windows path rules, on this machine
```

The runtime's Windows files are kept free of warnings under `-Wall
-Wextra` with both `x86_64-w64-mingw32-gcc` and `clang
--target=x86_64-w64-mingw32`. Running is the Windows job's part in
CI: it builds natively under MSYS2, runs the standard library's tests
and the examples' selftests, and runs what the Linux job cross-built;
read its log, every step of it runs whatever the one before did.
docs/windows.md describes what users see.

## Continuous integration and releases

GitHub Actions does not run on a push to `main` for now (its minutes
are billed and the repository is private): `scripts/test.sh full` on
your own machine is the check before a push. `.github/workflows/ci.yml`
runs its Linux jobs for a push to the branch `ci` (`git push origin
main:ci`), and its macOS and Windows jobs, with `platforms.yml`, for a
push to the branch `platforms`. A job installs what its tests use and runs
`scripts/test.sh ci-job NAME`; which packages and tests that is, with
which timeout and which skips allowed, is written in `scripts/test.sh`
and nowhere else.

| Job | `ci-job` | What |
| --- | --- | --- |
| gofmt, vet, shellcheck | `lint` | and that the workflows' path lists agree with `scripts/ci-changes.sh` |
| test (all but the driver and the backends, 1/4 to 4/4) | `fast` | every package but `cmd/deox`, `internal/cgen` and `tools/frontend`, in four shards: `TestStdPackages`, `TestStdPackagesEffects`, the rest of `internal/testrun`, the other packages; the Linux arm64 job runs the same in three |
| the front end in deox | `frontend` | `tools/frontend`'s comparisons with the Go lexer, parser and formatter, then `dxfront`'s time and peak memory beside theirs, in the job's summary; on main, and where `scripts/ci-changes.sh --frontend` finds a path it compares changed |
| test ./cmd/deox (1/6 to 6/6) | `driver` | the driver's tests, less those that build for Windows, in six shards that `scripts/test.sh` evens out by the longest tests' times |
| test ./internal/cgen (c), (llvm) | `cgen-c`, `cgen-llvm` | the backends' suite in two halves; the LLVM half then runs the library's tests built by the LLVM backend, and `scripts/backends.sh` |
| Windows, cross-built on Linux | `windows-cross` | the tests that build for Windows with mingw-w64 (`TestWindows*`, of both packages), then the examples, built for the Windows job to run |
| Windows, macOS | | native: build, check, hello, `go test ./internal/testrun`, `scripts/selftests.sh` |

`SHARD=K/N` runs one shard of a sharded job on a desk, as CI does
(`SHARD=2/6 scripts/test.sh ci-job driver`); without it the job runs
whole. The shards together run the job's tests, each test in one of
them. The repository is public, so its jobs on GitHub's standard
runners cost no minutes: the two longest jobs run as four shards
(fast) and six (the driver), which repeats their setup as many times
and divides their time as many ways.

A push that changes only prose or editor support (`docs/**/*.md`,
`editors/`, `SYNTAX.md`, this file; the list is in
`scripts/ci-changes.sh`) does not start `ci.yml`; `prose.yml` runs for
it instead: lint, and the packages that check the pages, the grammar
and the tree (`scripts/test.sh ci-job prose`). `README.md`, `SPEC.md`
and the programs under `docs/` are read by the long suites and are not
on that list.

Packages are installed by `scripts/ci-apt.sh`, from `.deb` files a job
keeps in its cache: a job's time was once thirty minutes of `apt-get`
waiting on a mirror and five of tests.

`.github/workflows/platforms.yml` runs once a week and on request
(Actions, "platforms", Run workflow, or `git push origin
main:platforms`): the driver's and the backends' suites on macOS and on
Windows, FreeBSD in a virtual machine, and the library's tests under
the address and undefined-behaviour sanitizers
(`scripts/test.sh ci-job sanitizer`).
`.github/workflows/release.yml` runs on a tag `v*`:
`scripts/release.sh` builds the driver for linux and darwin on amd64
and arm64, and the archives and their `SHA256SUMS` are attested and
published. `install.sh` at the root installs from a release.
