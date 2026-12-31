# deox

A compiled, statically typed, general-purpose language: C's reach, Go's
feel and concurrency, Rust's safety without lifetimes, deterministic
cleanup, and no tracing garbage collector.

> **Status:** deox is young. The design is a draft that still moves
> ([SPEC.md](SPEC.md)), and nothing about it is stable yet.

DISCLAIMER:
This is an experiment using AI to fully write the language compiler
based on my ideas and see if it can reach completion and provide me
with a working version. I have hand-written multiple interpreters
and a couple compilers, I know what I'm doing but lack time to make
my ideas a reality so let's see if Claude can help me there.

## A taste

A word counter that reads each file in a task of its own, the tasks
of one scope, and reports in the order it was given the files
([examples/wordcount.dx](examples/wordcount.dx)):

```dx
// A concurrent word counter over files: a task per file, in a task
// scope (docs/scopes.md). SYNTAX.md §13.
import "os"
import "io"
import "strings"
import "task"

enum CountError {
    Io(io.Error)
    Empty(path: string)
}

fn (e: CountError) format() -> string {
    return match e {
        Io(inner)   => inner.message()
        Empty(path) => f"{path}: empty"
    }
}

fn count_words(path: string) -> Result[int, CountError] {
    let f = os.open(path)?
    onexit f.close()
    let text = f.read_all()?
    if text.len() == 0 { return Err(Empty(path.copy())) }
    let mut n: int = 0
    for _ in strings.fields(text) { n += 1 }
    return Ok(n)
}

fn main() -> Result[(), Error] {
    let args = os.args()
    let mut counts = [task.Handle[(string, Result[int, CountError])]][]
    with s = task.scope() {
        for p in args[1..] {
            let path = p.copy()
            // A file that cannot be counted is a line of the report,
            // not a failure of the scope: its Result is the task's value.
            counts.push(s.start(fn() {
                let n = count_words(path)
                return Ok((path.copy(), n))
            }))
        }
        s.wait()?
    }

    let mut total: int = 0
    for h in counts.into_iter() {
        let (path, r) = h.take()
        match r {
            Ok(n)  => { total += n; println(f"{path}: {n}") }
            Err(e) => println(f"{path}: {e}")
        }
    }
    println(f"total: {total}")
    return Ok
}
```

```
$ deox build -o wordcount examples/wordcount.dx
$ ./wordcount examples/*.dx
```

## What it offers

- **Safe by default.** Safe code cannot read freed memory, overrun a
  buffer, dereference null or race on shared data. Overflow, bounds and
  empty-`Option` checks stay on in every build. Anything unchecked lives
  in an `unsafe` block, which grep can find.
- **No collector.** Values have one owner and are destroyed when their
  scope ends; `onexit` and `onerror` run on the way out. Counted handles
  cover what outlives a scope, and arenas free a whole tree at once.
- **Go's concurrency.** Channels and `select` over cheap stackful
  tasks on a pool of threads, each task started in a task scope that
  joins it or a task group that owns it. The compiler refuses to send a
  value to another task unless it can prove the value is safe to share.
- **Errors are values.** `Result` and `Option`, `?` to pass an error
  up, `or` for a default, `wrap` for context. Ignoring a `Result` is a
  compile error.
- **C is one import away.** `import "zlib.h"` binds a header when the
  program is checked; `deox bind` writes bindings to edit by hand.
- **One tool.** Build, test with coverage, format, document, profile,
  debug with gdb or lldb, and a language server, all in the `deox`
  binary.
- **Two backends.** C, through the system's C compiler, and LLVM.

## Install

From a checkout of this repository, install the latest release:

```
sh install.sh                    # to ~/.local/bin; --prefix DIR for elsewhere
```

The script verifies the download's checksum before installing anything.
It installs on Linux and macOS, amd64 and arm64.

deox compiles through C, so the machine that builds programs needs a C
compiler (`cc`, `gcc` or `clang`). `-backend=llvm` needs clang 15 or
later, and clang 17 or later to link the C unit into the IR's module
and inline across the two; with clang 15 or 16 the unit is compiled on
its own.

To build from source instead, you need Go 1.26.10:

```
go build -o deox ./cmd/deox
```

## Getting started

```
deox run examples/hello            # build into the cache and run
deox build -o hello examples/hello # an executable
deox test std/strings              # a package's @test functions
deox fmt .                         # the one canonical style
deox doc strings.split             # the documentation of a declaration
```

Then:

- [The tutorial](docs/tutorial/README.md): eleven chapters, from
  installing the compiler to a small complete tool.
- Coming from another language: [Go](docs/from-go.md),
  [Rust](docs/from-rust.md), [Python](docs/from-python.md),
  [C](docs/from-c.md).
- [SYNTAX.md](SYNTAX.md): how the language is spelled, in one document
  short enough to read whole.
- [SPEC.md](SPEC.md): the semantics, including the memory model,
  concurrency, errors, packages and the C interface.
- [docs/](docs/README.md): everything else, including the design
  sketches for what is not settled.

## Examples

[`examples/`](examples) has about thirty programs, which the test suite
builds and runs, and checks, with the docs' programs and the
benchmarks, for every hosted target and wasi/wasm32; programs written
for a none target live in cmd/deox's testdata and boot tests. A few to
start with:

| Program | What it is |
|---|---|
| [`http.dx`](examples/http.dx) | an HTTP server and its client, a task per connection |
| [`kv.dx`](examples/kv.dx) | a key-value server with its own load test |
| [`lisp.dx`](examples/lisp.dx) | a small Lisp in an arena: code, values and environments, closures and their cycles included |
| [`rx.dx`](examples/rx.dx) | regular expressions on a Pike VM, and a grep |
| [`chip8.dx`](examples/chip8.dx) | a CHIP-8 emulator |
| [`mk.dx`](examples/mk.dx) | a parallel task runner that skips what has not changed |
| [`sum.dx`](examples/sum.dx) | SHA-256 or BLAKE3 over a tree of files, by a pool of tasks |
| [`errors.dx`](examples/errors.dx) | a tour of `?`, `or`, `wrap`, `onexit` and `onerror` |
| [`orbit.dx`](examples/orbit.dx) | a satellite's orbit and a throw, every quantity with its SI unit checked at compile time |

## Standard library

Written in deox wherever it can be. `deox doc PACKAGE` documents any of
it, and `deox doc -html -o site std` builds a site of all of it.

- **System:** `os`, `os/process`, `os/term`, `os/pty`, `io`, `path`,
  `flag`, `log`, `time` (with IANA time zones and calendar days),
  `time/business` (holiday calendars, from data), `context`, `sync`,
  `task` (task scopes),
  and `atomic` and `volatile` for unsafe code; `js` for a page's
  JavaScript, called from a program built for WebAssembly, `dom`
  for its document, and `ui` for components: a state, an update and a
  view, which a page keeps its document in step with.
- **Network:** TCP and UDP, HTTP/1.1, HTTP/2, HTTP/3, TLS (through
  OpenSSL 3), WebSocket, and QUIC; gRPC is a module of its own,
  [deox-grpc](https://github.com/poolpOrg/deox-grpc).
- **Data:** `strings`, `unicode`, `regex`, `bytes`, `slices`, and JSON,
  CSV, protocol buffers, hex, base64 and binary encodings; `peg`,
  parsers from parsing expression grammars, decoded into typed trees; `frame`,
  dataframes of typed columns.
- **Databases:** `database/sql`, with a driver for SQLite; PostgreSQL's is a module of its own, [deox-postgres](https://github.com/poolpOrg/deox-postgres).
- **Cryptography:** hashes, MACs, key derivation, password hashing,
  AEADs, X25519 and Ed25519, and the post-quantum ML-KEM and ML-DSA, all written
  in deox in constant time (but as of 2026-12-21 four timing tests of curve25519
  and curve448 fail against an all-zeros input, cause not yet known; #1896; and
  until #1940, on 2026-12-21, ML-KEM's compress compiled to a conditional
  increment on a secret on arm64 under clang and LLVM, not a measured leak;
  #1938). RSA,
  ECDSA, ECDH and X.509 use the system's libcrypto.
- **Compression and archives:** gzip, zlib, zstd and lz4 both ways; xz
  and bzip2 to decompress; tar and zip.
- **Numbers:** `math`, `math/bigint`, `math/bigfloat`, floats of any
  precision, `math/decimal` for money, `math/special`, `stats`, ten distributions, `math/rational`, `math/complex`, `math/random`, `tensor`, n-dimensional arrays of numbers,
  `linalg`, `linalg/sparse`, `ode` and `fft`, held to NumPy's and SciPy's results,
  `units/si`, the SI units that numbers carry and the compiler checks
  (`units.name` says one), and `literal`, the shapes a type takes a literal in.
- **Quantum:** `quantum`, single-qubit gates and adjoints, state-vector simulation,
  controlled operations, circuits, seeded shots, QFT, phase estimation,
  Grover search, bounded Shor factoring and computational-basis measurement;
  `quantum/qasm` imports and exports a bounded, phase-preserving OpenQASM 3 circuit subset,
  and `quantum/backend` checks provider-neutral shot requests and counts, with
  a local adapter that executes the serialized circuit.
- **GPU:** `gpu`, a Vulkan device, buffers of device memory, and a
  SPIR-V module run over them (docs/gpu.md), and `tensor/device`, tensors
  on it that the gradient tape trains (docs/tensors.md).

A program links OpenSSL, libcrypto or the Vulkan loader only if it
imports a package that needs them.

## Commands

As `deox help` lists them; `deox help COMMAND` prints the flags of one:

```
deox tokens FILE                 print the token stream
deox parse FILE                  print the syntax tree
deox check PATH                  type-check the package at PATH (a file or a directory); DIR/... for every package below DIR
deox emit PATH                   print the generated C
deox build PATH                  compile the package at PATH to an executable (-o NAME; -g for a debugger; -profile for exact profiles)
                                 check, emit and build take -target OS/ARCH to work for another platform
deox run PATH [ARG...]           build the package at PATH into the cache and run it with the arguments
deox repl [-json]                read declarations, statements and expressions one input at a time, run each and show its value and type
deox test DIR                    build the test binary of the package at DIR and run its @test functions; DIR/... for every package below DIR
                                 -cover reports the share of the package's statements the tests ran,
                                 -coverprofile=FILE writes the profile, -coverpkg=PATH,... instruments other packages
deox cover -func=FILE            print the coverage of each function in a profile, and the total
deox cover -html=FILE -o OUT     write a page of the sources with what ran and what did not
deox fmt PATH...                 rewrite the .dx files at PATH (files or directories) in the canonical style; -l lists instead,
                                 -d prints what would change as a diff, and - formats standard input to standard output
deox fix PATH...                 make the fixes the errors of the packages at PATH spell out; DIR/... for every package below DIR
deox explain PATH                list what the checker decided that the source does not write: copies, kept parameters, asked bounds, adapters, and why
deox bind HEADER                 print the deox declarations of a C header, read by clang: functions, structs, types, constants
deox expand PATH NAME[TYPE]      print a function that walks the fields of a type as it is for TYPE, unrolled, and check it
deox web PATH                    build the program for wasi/wasm32 into a directory with a page that runs it in a browser: app.wasm, deox_host.js, index.html
deox get DIR                     fetch the git dependencies of the module above DIR and write deox.lock and deox.sum
deox mod tidy DIR                drop the requirements nothing imports, then fetch; mod verify DIR checks deox.sum;
                                 mod download fetches what deox.lock pins, mod vendor copies it under vendor/, mod graph and mod why PKG explain it,
                                 mod allow writes an allow line for each dependency with what it uses
deox audit DIR                   list what each module built for DIR uses: files, network, environment, processes, clock, randomness, C, unsafe; -json
deox doc PATH                    print the documentation of the package at PATH, or of one NAME in it; -html -o DIR writes a site
deox prof FILE                   print a profile the program wrote (DEOX_CPUPROFILE, DEOX_MEMPROFILE): -tree, -collapsed, -html OUT
deox lsp                         serve the Language Server Protocol on standard input and output
deox gdb-script                  print the path of the script that makes gdb show a program as its source reads; lldb-script for lldb
deox lldb-script                 the same for lldb
deox version                     print the version, the commit and date it was built from, and the toolchain it will use
deox env [NAME]                  print the cache directory, the standard library, the target and the C compiler in use
deox cache ls|why PATH           list what the build cache holds, or say why a build of the program at PATH would take its objects or not
deox clean                       empty the build cache; -modcache also removes the fetched dependencies
deox completion SHELL            print a completion script for bash, zsh or fish
deox help [COMMAND]              print this list, or the flags of one command
```

## Platforms

Tested on Linux (amd64 and arm64) and macOS (arm64). Windows (x86-64, C
backend only) and FreeBSD are newer ports, with notes in
[docs/windows.md](docs/windows.md) and [docs/freebsd.md](docs/freebsd.md).
`deox build -target OS/ARCH` cross-compiles, `linux-musl` targets musl,
and `-target none/amd64` builds a freestanding object for a kernel or
firmware. `deox web` builds a WebAssembly module and a page that runs
it.

Editor support for VS Code, Vim and Neovim, Emacs, Helix and Zed, and a
tree-sitter grammar, are in [`editors/`](editors/README.md). They use
`deox lsp`.

## More

- [docs/quantum-execution.md](docs/quantum-execution.md): explicit gate fusion
  and prepare-once terminal-measurement sampling, with native benchmarks.

- [docs/quantum-performance.md](docs/quantum-performance.md): portable SIMD
  state-vector execution, explicit `quantum/device` GPU simulation and
  reproducible native kernel benchmarks, plus bounded density-matrix noise simulation.

- [docs/quantum-safety.md](docs/quantum-safety.md): `quantum/owned` provides
  move-only simulated registers, unitary program capabilities and checked effects.

- [docs/implementation.md](docs/implementation.md): the layout of the
  repository and the status of each part, plus debugging, profiling,
  cross-compiling, modules and the build cache.
- [bench/RESULTS.md](bench/RESULTS.md): benchmarks against C, Rust, Go,
  Zig and V, with the machine and method of each run.
- [CONTRIBUTING.md](CONTRIBUTING.md): how to build, test and add to the
  standard library.

## Licence

ISC; see [LICENSE](LICENSE). `std/crypto/aes` and `std/crypto/aesgcm` follow BearSSL's
constant-time code and carry its MIT notice; the runtime holds an
excerpt of Valgrind's client-request header under its BSD-style notice.
