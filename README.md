# deoxlang

A compiled, statically typed, general-purpose language: C's reach, Go's
feel and concurrency, Rust's safety without lifetimes, deterministic
cleanup, no tracing garbage collector.

New here: `docs/` has a [tutorial](docs/tutorial/README.md) and a page
of equivalents for readers of [Go](docs/from-go.md),
[Rust](docs/from-rust.md), [Python](docs/from-python.md) and
[C](docs/from-c.md); [`editors/`](editors/README.md) has support for VS
Code, Vim, Emacs, Helix and Zed, and a tree-sitter grammar;
[CONTRIBUTING.md](CONTRIBUTING.md) says how
to build and test. To install a release, `sh install.sh` (it verifies
the download's checksum and installs to `~/.local/bin`, or `--prefix
DIR`); the `deox` binary needs a C compiler on the machine it runs
on, and clang 15 or later for `-backend=llvm`.

- `SPEC.md` — semantics: memory model, concurrency, types, errors, packages,
  FFI, compiler plan.
- `SYNTAX.md` — how the semantics are spelled, with a complete example.
- `examples/` — `hello`, the word counter, `http.dx` (an HTTP server with
  its own client: a task per connection, a hit counter kept by an actor
  task behind channels), `ffi.dx` (libc and libm through the C FFI),
  `callbacks.dx` (`qsort` calling back into a comparator written here),
  `lisp.dx` (a small Lisp interpreter: recursive values, shared
  environments, closures, and the cycles they make), and `kv.dx` (a
  key-value server with a line protocol over persistent connections,
  an owner task for the map, a sweeper on a timer, and a load test of a
  thousand connections in the same program), and `mk.dx` (a task runner:
  a JSON project of shell commands with dependencies and inputs, run in
  parallel as tasks waiting on child processes, skipped when their
  inputs' hashes are unchanged, and cancelled on Ctrl-C by killing the
  children; `mk selftest` builds a project and runs it four times), and
  `rx.dx` (regular expressions with groups, alternation, classes and
  anchors, compiled to a Pike VM that runs in linear time, and a grep
  over files or standard input built on them; `rx selftest` prints a
  table of matches), and `chip8.dx` (a CHIP-8 emulator: the machine is
  one struct of fixed-size arrays, the 35 instructions are decoded with
  shifts and masks and computed in the machine's own widths with the
  truncating conversions; `chip8 selftest` runs a program assembled in
  the source and prints the display and the registers), and `diff.dx`
  (line differences as hunks with context, from a longest-common-
  subsequence table), `sum.dx` (SHA-256, or BLAKE3 with `-a blake3`, of a tree of files,
  hashed by a pool of tasks and checked against a list), `md.dx` (a subset of
  Markdown to HTML, scanned by byte) and `maze.dx` (a maze carved from a
  seed and solved with A* over a heap, checked by a breadth-first
  search); each has a `selftest`. Twelve more of the same kind:
  `calc.dx`, `csv.dx`, `tpl.dx` (parsing: a Pratt calculator, a CSV
  query tool, a template engine over JSON), `chat.dx`, `pipe.dx`,
  `fetch.dx` (tasks and sockets: a chat broker, a cancellable pipeline,
  an HTTP checker with retries), `lru.dx`, `sim.dx`, `big.dx` (generic
  containers on counted handles, a discrete-event simulation, big
  integers), and `tar.dx`, `asm.dx`, `pack.dx` (binary data: an
  archiver over the standard library's `tar` that reads and writes compressed archives and refuses the ones that try to write outside their directory, an assembler and its virtual machine, an LZ77 and Huffman
  compressor). And `gz.dx` (gzip files through the standard
  library's `gzip`, streamed both ways and readable by gzip(1)).
  Two short tours with a fixed output: `errors.dx` (an error enum per
  layer, `?`, `or`, `wrap`, `defer` and `errdefer`) and `shapes.dx`
  (structs, an enum, methods, an interface and generic functions).
  They are test inputs and run in the suite.
- `cmd/deox` — the compiler driver: `tokens`, `parse`, `check`, `emit`,
  `build`, `test`, `cover`, `get`, `mod`, `fmt`, `doc`, `prof`, `lsp`. `-backend=llvm` on `build` and `emit`
  selects the LLVM backend, which covers the language (SPEC §10);
  `-g` on `build` makes a debug build with the C backend, `-profile` a
  release build that keeps frame pointers for the profiler.
- `internal/token`, `internal/lexer`, `internal/ast`, `internal/parser` —
  the front end, in Go.
- `internal/types`, `internal/checker` — semantic types and the type and
  ownership checker.
- `internal/target` — the platform a build is for: an OS/ARCH pair, its
  C toolchain triple, and the host as the default.
- `internal/cgen` — the C backend, the LLVM backend over it (`llvm.go`,
  `llvm2.go`, `llvm3.go`) and the C runtime (`runtime/deox.h`,
  `runtime/deox.c`, over its freestanding core `runtime/deox_core.h` and
  `runtime/deox_core.c`).
- `std/` — the standard library: `prelude`, `io`, `os`, `path`, `flag`,
  `strings`, `unicode`, `regex`, `math`, `time`, `net`, `url`, `http`, `process`,
  `context`, `sync`, `atomic` and `volatile` (memory orders and device
  registers, in unsafe code), `random`, `log`, `hash`, the cryptography
  (`sha256`, `sha512`, `sha3`, `blake3`, `blake2`, `sha1`, `md5`, `hmac`, `hkdf`,
  `pbkdf2`, `subtle`, `password` for the passwords of users, over `argon2`,
  `scrypt` and `bcrypt`, the ciphers `chacha20`, `poly1305`,
  `chacha20poly1305`, `aes`, `aesgcm`, `aead`, and the public-key
  packages `x25519` and `ed25519` over `curve25519`, all written in the
  language with no C and in constant time, `rand`, the operating
  system's random bytes, `pem`, and `rsa`, `ecdsa`, `ecdh` and `x509`
  over `pkey`, a binding to the system's libcrypto), `hex`, `base64`,
  `binary`, `bytes`, `slices`, `json`, `flate`, `gzip`, `zlib`,
  the other compression formats (`zstd` and `lz4` both ways, `xz` and
  `bzip2` to decompress, `xxhash` for their checksums), the archives
  (`tar`, `zip`, and `archive`, which tells formats apart and holds the
  rules of safe extraction), `runtime`, `arena` (values made and released
  together, docs/arenas.md),
  `ffi`, `tls`, `https`, `http2`, `websocket`, `wss`, `bigint`, `decimal`, `sql`, `sqlite`, `term`, `pty`, `postgres`. Written in
  deoxlang where it can be, with `@builtin` bodies in the C runtime
  where it must be (SPEC §8.2); each package's `_test.dx` files are its
  tests. `time` has named time zones, read from the system's IANA
  database (`time.load_zone("Europe/Paris")`). `tls` is a binding to
  the system's OpenSSL 3 through the FFI, and `https` is `http` over
  it: `https.get("https://example.com/")`, `tls.dial(addr,
  tls.config())`, `tls.listen(addr, tls.server_config(cert, key))`.
  `https` speaks HTTP/2 (`http2`, RFC 9113 with HPACK) to whoever
  agrees on it by ALPN, with the handlers and the calls of HTTP/1.1.
  `bigint` is integers of any size, checked against Python's
  (`bigint.parse("123456789012345678901234567890")?.pow(3)`); it is
  not constant time and is not for secrets.
  `decimal` is exact decimal arithmetic for money, 38 digits and a
  scale, where rounding is always asked for by name
  (`total.div(count, 2, decimal.Rounding.HalfEven)?`).
  `sql` is the interface to SQL databases: parameters bound by type,
  never spliced into the text, typed rows, and transactions that a
  panic or an early return rolls back
  (`db.query("select name from item where id = ?", [sql.int(id)])?`).
  `sqlite` is its driver for SQLite, a binding to the system's
  libsqlite3 (`sqlite.open("app.db")?`).
  `term` is the program's terminal (size, raw mode behind a guard that
  restores it, a password without echo, colours that respect
  NO_COLOR), and `pty` runs a child on a pseudo-terminal
  (`pty.start(process.command("sh", args), term.Size{ rows: 24, cols: 80 })?`).
  `postgres` is its driver for PostgreSQL, the wire protocol written
  in the language, with SCRAM-SHA-256 and TLS
  (`postgres.open("postgres://app:secret@host/db?sslmode=verify-full")?`).
  `websocket` is RFC 6455 with permessage-deflate, a server inside an
  `http` handler (`websocket.upgrade(req, opts, f)`) and a client
  (`websocket.dial("ws://...")`); `wss` dials it over `tls`.
  Only a program that imports `tls`, `https` or `wss` links `libssl` and
  `libcrypto`, and only one that imports `rsa`, `ecdsa`, `ecdh`, `x509`
  or `pkey` links `libcrypto`; everything else, `http`, `websocket`, `ed25519` and
  `x25519` included, builds and runs without them, and their tests are
  skipped where the library is missing.
- `internal/testrun` — `deox test DIR`: builds the package's test
  binary and runs each `@test` function in a process of its own; with
  `-bench`, each `@bench` function after them, reporting ns/op; with
  `-cover`, the share of the package's statements the tests ran.
- `internal/cover` — coverage profiles (Go's text format), written by
  programs built with `-cover` under either backend (`internal/cgen/cover.go`
  places a counter per basic block): merging them, `deox cover
  -func` for a figure per function and `deox cover -html` for a page
  of the sources with what ran and what did not.
- `internal/debugger` — the gdb and lldb scripts (Python) that show a
  `-g` build as its source reads, and the C that puts gdb's inside the
  build; `internal/cgen/debuginfo.go` writes what they read.
- `internal/format` — `deox fmt`: prints a parsed file back in the
  canonical style of SYNTAX.md §20b with its comments, checked by a
  golden pair for each rule and a round trip over every source file in
  the repository.
- `internal/doc` — `deox doc`: the exported API of a package from
  its source and its `///` comments, as text in the terminal or as a
  static HTML site, checked against every package of the standard
  library.
- `internal/unicodegen` — writes `std/unicode/tables.dx`, the tables
  of the `unicode` package, from Go's own `unicode` package and, for
  normalisation, segmentation, width, folding, categories and scripts,
  from the files of the Unicode Character Database of the same version
  pinned in `ucd/` (`go run ./internal/unicodegen`); its tests compare
  what the library answers for every code point with Go and with
  Python's `unicodedata`, and run every line of the official
  `NormalizationTest.txt` and `GraphemeBreakTest.txt`.
- `internal/prof` — `deox prof`: reads the pprof profiles a program
  writes (`DEOX_CPUPROFILE`, `DEOX_MEMPROFILE`) and prints the flat
  table, the call tree, folded stacks or a static flame graph.
- `internal/lsp` — `deox lsp`: a language server on standard input and
  output, answering from the same parser, checker and formatter, with the
  editor's unsaved buffers laid over the files (see Editors below).
- `bench/` — nine benchmarks against C, Rust, and Go (`python3 bench/suite.py`),
  with results and the weak points they found in `bench/RESULTS.md`.
- `scripts/linux-test.sh` — the suite and every test program on Linux
  arm64 and amd64 in Docker.

## Status

The examples and the checker's test programs (`internal/checker/
testdata/ok`) compile to native binaries and run; the word counter beats
Rust on the benchmark (`bench/RESULTS.md`). The backend covers structs,
enums, generics, interfaces as values, closures as values, channels,
spawn, select, with, defer, `?` with lifting and boxing, `wrap`, `List`
with `sort` and `map`, `Map`, equality on any equatable type, and
package-level values (a constant array, tuple or struct is static data,
not start-up code). The compiled test programs run leak-free under
macOS `leaks`. `deox check` resolves names and types,
infers generics, checks interface satisfaction, and enforces the ownership
rules of SPEC §2. `deox build` monomorphises, emits C with drop flags for
ownership, and calls the system C compiler.

The runtime has the M:N scheduler from SPEC §6: stackful tasks switched in
assembly on slab-allocated stacks with prologue overflow checks, a worker
pool with per-worker run queues and stealing, channels that park tasks,
rendezvous for unbuffered channels, a waiting `select`, and a readiness
poller (kqueue, epoll) under the `net` package, so a task waiting on a
socket holds no thread. Foreign calls run on the thread's own stack and
callbacks from C come back onto the task's. The cycle collector of SPEC §2.4 reclaims `ref mut` cycles per task, and
a panic runs destructors and defers from the innermost frame outward
before aborting. Tested on macOS arm64, Linux arm64, and Linux amd64; Windows on
x86-64 is a new port (docs/windows.md), macOS has a page of its own
(docs/macos.md), FreeBSD is newer still (docs/freebsd.md); OpenBSD is a
target not yet built. The checker enforces every rule of SPEC §2.9,
exclusivity included.

```
go build -o deox ./cmd/deox
./deox build -o wordcount examples/wordcount.dx
./wordcount examples/*.dx
./deox build -o app internal/checker/testdata/modules/app/cmd/app   # a package in a module
./deox test std/strings                                            # a package's @test functions
./deox test -bench std/crypto/sha256                                      # its tests, then its @bench functions
./deox test -fuzz=NAME -fuzztime=1m DIR                            # feed a @fuzz function inputs; a failing one is kept
./deox test -cover -coverprofile=cover.out std/encoding/json                # and the share of its statements they ran
./deox test -cover std/...                                         # every package below a directory, a line each
./deox cover -func=cover.out                                       # per function; -html=cover.out -o cover.html for a page
./deox bind -l z -o zlib.dx /usr/include/zlib.h                    # the declarations of a C header, read by clang
./deox web -o site examples/maze.dx                                 # a WebAssembly build and a page that runs it: serve site/
./deox fmt std examples                                            # rewrite in the canonical style; -l lists
./deox doc strings.split                                           # a declaration's documentation; doc strings for the package
./deox doc -html -o site std                                       # the standard library as a static site
./deox build -g -o lisp examples/lisp.dx && gdb ./lisp             # a debug build: break lisp.dx:120, next, bt
./deox build -target linux/arm64 -o sum-arm64 examples/sum.dx      # for another platform (see Cross-compiling)
./deox build -profile -o lisp examples/lisp.dx                     # a release build the profiler can walk
DEOX_CPUPROFILE=cpu.prof ./lisp && ./deox prof cpu.prof          # where the time went; -tree, -collapsed, -html OUT
go test ./...
```

The commands, as `deox help` lists them (`deox help COMMAND` or
`deox COMMAND -h` prints the flags of one):

```
deox tokens FILE                 print the token stream
deox parse FILE                  print the syntax tree
deox check PATH                  type-check the package at PATH (a file or a directory)
deox emit PATH                   print the generated C
deox build PATH                  compile the package at PATH to an executable (-o NAME; -g for a debugger; -profile for exact profiles)
                                 check, emit and build take -target OS/ARCH to work for another platform
deox run PATH [ARG...]           build the package at PATH into the cache and run it with the arguments
deox test DIR                    build the test binary of the package at DIR and run its @test functions; DIR/... for every package below DIR
                                 -cover reports the share of the package's statements the tests ran,
                                 -coverprofile=FILE writes the profile, -coverpkg=PATH,... instruments other packages
deox cover -func=FILE            print the coverage of each function in a profile, and the total
deox cover -html=FILE -o OUT     write a page of the sources with what ran and what did not
deox fmt PATH...                 rewrite the .dx files at PATH (files or directories) in the canonical style; -l lists instead,
                                 -d prints what would change as a diff, and - formats standard input to standard output
deox fix PATH...                 make the fixes the errors of the packages at PATH spell out; DIR/... for every package below DIR
deox bind HEADER                 print the deoxlang declarations of a C header, read by clang: functions, structs, types, constants
deox expand PATH NAME[TYPE]      print a function that walks the fields of a type as it is for TYPE, unrolled, and check it
deox web PATH                    build the program for wasi/wasm32 into a directory with a page that runs it in a browser: app.wasm, deox_host.js, index.html
deox get DIR                     fetch the git dependencies of the module above DIR and write deox.lock and deox.sum
deox mod tidy DIR                drop the requirements nothing imports, then fetch; mod verify DIR checks deox.sum;
                                 mod download fetches what deox.lock pins, mod vendor copies it under vendor/, mod graph and mod why PKG explain it
deox doc PATH                    print the documentation of the package at PATH, or of one NAME in it; -html -o DIR writes a site
deox prof FILE                   print a profile the program wrote (DEOX_CPUPROFILE, DEOX_MEMPROFILE): -tree, -collapsed, -html OUT
deox lsp                         serve the Language Server Protocol on standard input and output
deox gdb-script                  print the path of the script that makes gdb show a program as its source reads; lldb-script for lldb
deox lldb-script                 the same for lldb
deox version                     print the version, the commit and date it was built from, and the toolchain it will use
deox env [NAME]                  print the cache directory, the standard library, the target and the C compiler in use
deox clean                       empty the build cache; -modcache also removes the fetched dependencies
deox completion SHELL            print a completion script for bash, zsh or fish
deox help [COMMAND]              print this list, or the flags of one command
```

`deox version` says what the binary was built from and which C
compiler it will run, `deox env` what it resolved from the environment
(the cache, the standard library, the target), `deox run FILE ARGS`
builds into the cache and runs (and `deox FILE.dx ARGS` is the same, so
a file whose first line is `#!/usr/bin/env deox` is a script), and `deox clean` empties the cache.
`deox fmt -l` (or `-check`) lists the files that are not formatted and
`-d` prints the diff, both with status 1 when there are any; `deox fmt
-` formats standard input, for an editor. `deox fix PATH` makes the
changes the errors spell out when there is one change to make (`mut`
for `var`, `mut` on a `let` that is assigned, `&` on a mut argument,
an unused import removed), checking again until nothing is left to fix;
`-n` lists and `-d` diffs. `deox completion bash|zsh|fish` prints a
completion script.

`deox build -g` makes a program a debugger can follow in its `.dx`
source: gdb and lldb set breakpoints by `.dx` file and line or by
source name (`break main.parse`), step by statement and show `.dx`
lines in backtraces. The build carries a script for gdb, and `deox
lldb-script` gives lldb's: values print as the source writes them
(`Some(42)`, `Rect{w: 3, h: 4}`, a list's elements, a string's text),
backtraces name `main.parse` and leave the runtime out,
`deox-locals` lists a frame's variables under their own names, and
`info tasks` and `task N` show every task and the stack of a parked
one, also in the core a panic left ([docs/debugging.md](docs/debugging.md)).
Under the debugger's own commands locals go by
their source name and a number (`total_1`), the
owning ones inside the frame struct `f_`; a struct's fields are
`m_<name>` (SPEC §10). A panic prints the
stack of its task after the message, with files and lines in a `-g`
build and function names alone otherwise; `DEOX_BACKTRACE=0` turns
that off (SPEC §7.6).

Profiling needs no other tool (SPEC §10). `DEOX_CPUPROFILE=FILE` makes
any program write a sampled CPU profile when it ends, and
`DEOX_MEMPROFILE=FILE` a heap profile (what each place allocated and
what of it is still in use); `deox prof FILE` prints either, and `go
tool pprof FILE` reads them too, since they are pprof's format with the
names already in them. A build with `-profile` (or `-g`) records whole
stacks; a plain release build on x86-64 records the function each
sample was in. `runtime.start_cpu_profile` and `stop_cpu_profile`
profile a window of a long run. When a program hangs, `kill -QUIT` it:
it prints every task, what each waits on and its stack, and carries on
(`DEOX_TASKDUMP=0` gives SIGQUIT back its usual meaning).

Cross-compiling: `deox build -target OS/ARCH` builds for another
platform, as Go's `GOOS`/`GOARCH` do, with `DEOX_OS` and `DEOX_ARCH`
as the defaults; `check` and `emit` take the flag too, and `test` does
not, since it runs what it builds. The targets are `linux`, `darwin`,
`openbsd`, `freebsd`, `netbsd` and `windows` on `amd64` and `arm64`, and
`linux-musl` for Linux with musl. The target picks the platform files
(`_linux.dx`, `_arm64.dx`, `@build(os == "openbsd")`, SPEC §8.5); the
rest is a C compiler that can build for it: `$CC` if set, else `zig cc`
if zig is installed, else `clang --target=TRIPLE`, with `-sysroot DIR`
(or `DEOX_SYSROOT`) handed on as `--sysroot`. What is known to work,
from Linux amd64: on Ubuntu, `apt install clang lld libc6-dev-arm64-cross
libgcc-13-dev-arm64-cross` and then `deox build -target linux/arm64 -o
sum examples/sum.dx`, which runs under `qemu-aarch64-static -L
/usr/aarch64-linux-gnu ./sum selftest` (package `qemu-user-static`), as
every example's selftest does under both backends; and, with
`musl-tools` installed, `CC=musl-gcc deox build -target
linux-musl/amd64`, whose programs run where they are built. The macOS and BSD
targets need a macOS SDK or an unpacked BSD base system as the sysroot,
or zig for macOS, and have not been built this way yet; `deox check
-target` works for all of them. When the compiler cannot build for the
target, the error says what is missing (compiler, headers, linker,
libraries) and how to provide it. Cached objects are kept per target.

Windows: `deox build -target windows/amd64 -o prog.exe prog.dx` from
Linux with the mingw-w64 cross compiler (`apt install
gcc-mingw-w64-x86-64`), or on Windows itself with a mingw-w64 gcc or
clang on `PATH` (MSYS2, WinLibs, LLVM-MinGW; not Microsoft's `cl`,
which does not read GNU C). The executable needs no DLL but the
system's. [docs/windows.md](docs/windows.md) says what to install and
what differs there: paths, signals, chmod, symbolic links, time zones,
OpenSSL, and what is not ported yet (profiling, the LLVM backend,
arm64). SPEC §10 has the table of what is supported on which system
and how it is verified.

## Editors

`deox lsp` speaks the Language Server Protocol on standard input and
output: diagnostics as you type, for the whole package and from unsaved
buffers; formatting of a file or a selection (what `deox fmt` would
write); hover with types, signatures and `///` comments; go to
definition, into the standard library too, and to a value's type;
references and rename across the workspace, a rename being refused when
it would reach outside it; the outline and workspace symbols;
completion after `pkg.`, after a value's dot, of the names in scope, of
attributes and of import paths; signature help; quick fixes for the
errors whose message is an edit, the same ones `deox fix` makes and the
arms a match lacks; inlay hints; semantic tokens; folding.
Its one setting, `target`, checks for another platform, so the files
only Windows builds can be edited on Linux. It needs no configuration
and no project file: a directory is a package, and
`deox.mod` is found by walking up (SPEC §8). Any editor with an LSP
client can start it. [`editors/`](editors/README.md) has a VS Code
extension with a grammar and a client, Vim files with the Neovim client
snippet, an Emacs mode registered with Eglot, a tree-sitter grammar
with its queries, a Helix configuration and a Zed extension that use
it, each with how to format on save. `deox` must be on the
`PATH`, or the editor given its full path. The
server writes nothing but protocol frames to standard output; what it
has to say otherwise, a handler that failed for instance, goes to
standard error, where the editor's LSP log shows it.

A module is a directory tree with an `deox.mod` naming its import
prefix and its dependencies, each a local directory or a git URL at a
version (SPEC §8). `deox get DIR` fetches the git ones into the module
cache and writes `deox.lock`, which pins each to a commit, and
`deox.sum`, which records the hash of each fetched tree as `go.sum`
does; the compiler builds from the two and never fetches. `deox mod
tidy` drops the requires nothing imports and brings both files up to
date; `deox mod verify` hashes the dependencies again. `deox mod
download` fetches what the lockfile pins and nothing else, for a
machine that builds what was committed; `deox mod vendor` copies the
dependencies under `vendor/`, from which the module is then built with
neither cache nor network; `deox mod graph` prints which module
requires which, and `deox mod why PKG` the chain of imports that
leads to a package. `internal/checker/testdata/modules` holds a
two-module example.

The `deox` binary is self-contained: the standard library is embedded
in it and unpacked once per version into `~/.cache/deox` (or
`$XDG_CACHE_HOME/deox`, or `$DEOX_CACHE`), where the compiled C
runtime, one object per package and every built executable are cached
as well, keyed by their inputs. Packages are compiled separately: a
change to one package recompiles that package and relinks, the standard
library's objects are shared by every program, and a rebuild with
nothing changed is a copy. `DEOX_STD` points the compiler at a source
tree instead, for work on the library. At run time `DEOX_WORKERS` sets the worker thread count
(`DEOX_MAX_THREADS`, 256, bounds the threads added for workers that
calls into C hold, SPEC §6.2) and
`DEOX_STACK` the stack size of a spawned task in bytes, rounded up to a
power of two (256 KiB by default), and `DEOX_MAIN_STACK` that of the
main task (8 MiB by default); `runtime.with_stack` runs a closure on a
larger stack where a deep recursion needs one (SPEC §6.1). A Map and a
Set hash under a key that is new in every process, so the order they
are walked in changes from run to run; `DEOX_HASH_SEED` fixes the
key when a run has to be repeated exactly (SPEC §8.2).

## Licence

ISC; see [LICENSE](LICENSE). `std/crypto/aes` and `std/crypto/aesgcm` follow BearSSL's
constant-time code and carry its MIT notice; the runtime holds an
excerpt of Valgrind's client-request header under its BSD-style notice.
