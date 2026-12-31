# Start-up, and builds without a system C compiler: a design sketch

Status: built. Steps 1 to 3 of "How it would be built" are done, and
their *Done* paragraphs say what was built. Step 4 was dropped: an
edited script stays bound by cc ("An edited script stays with cc").
It is written for issue #77, from the website's "Not yet a fit" line for
sysadmins: every machine that builds a script needs a C compiler, and
start-up is slower than sh or Python. It asks where the time of a
`deox run` goes, for a script that did not change and for one that
did, what can be cut without changing the language, and what "no C
compiler" can honestly mean for a compiler whose first backend is C
(SPEC §10). docs/commands.md (#20) has script mode and the first
figures; this builds on them.

Issue: [#77](https://github.com/poolpOrg/deox/issues/77).

## Why

A script is run far more often than it is edited. docs/commands.md
measured, on a four-processor Linux container, 0.10 s for an unchanged
script, 0.24 s for an edited one and 0.69 s for the first run with an
empty cache, against 0.016 s for `python3 -c pass` and 0.002 s for `sh
-c true`. A cron job or a git hook that runs a deox script pays
the first figure every time, and a loop in a shell that calls one pays
it per iteration.

And a build needs the system's C compiler and linker, `cc`: a machine
without one prints `exec: "cc": executable file not found in $PATH`
and `compiling the runtime failed`. Servers and container images often
have no compiler, and their owners would rather not install one.

## Where the time goes

The driver's stages, timed by marks added for this sketch at the end
of each one in `build` (cmd/deox/main.go) and `runCommand`
(cmd/deox/runcmd.go), for the script below. It runs `true` and prints
a line: the case where the program itself costs nothing.

```dx fragment
#!/usr/bin/env deox
import "os/process"
fn main() -> Result[(), Error] {
    let o = process.run("true", [string][])?
    println(o.stdout + "c")
    return Ok
}
```

Milliseconds, median of a few runs, on an Apple M-series laptop
(macOS, Apple clang 21, ten processors) and in a `golang:1.26-bookworm`
container on the same machine (gcc 12):

| stage | macOS unchanged | macOS edited | macOS cold | Linux unchanged | Linux edited | Linux cold |
|---|---:|---:|---:|---:|---:|---:|
| parse and check, std included | 36 | 36 | 54 | 42 | 45 | 70 |
| generate C | 13 | 13 | 13 | 17 | 19 | 19 |
| compile (cc `-O0`) | 0 | 70 | 250 | 0 | 99 | 543 |
| link | 0 | 31 | 30 | 0 | 13 | 21 |
| copy the cached executable to `run/` | 0.2 | | | 0.1 | | |
| first exec of that file | 105 | 225 | 250 | 1 | 1 | 1 |
| **`deox run` in all** | **160** | **380** | **600** | **62** | **176** | **654** |

For scale, on the same machine: `deox version` is 1 to 4 ms over
the cost of starting any process, `python3 -c pass` 11 on macOS and
4 in the container, `sh -c true` under 1. "Cold" compiles the runtime, which
nothing else needs to, and is paid once per version of deox, set of
flags and compiler. An edit compiles one unit, the script's own, and
links.

Three things stand out.

- **macOS checks every new executable.** The first exec of a file that
  the system has not seen costs some 105 ms, and 225 when its code
  signature is new as well, as a freshly linked one's is: syspolicyd
  and XProtect assess it before it runs. A second exec of the same
  file costs 1 ms, and so does a hard link to it, which is the same
  file; a copy, even an APFS clone (`cp -c`), is a new one. `deox run`
  copies the cached executable to a file of its own at every run
  (`runCommand`: "two runs of one program must not write the
  executable the other is running"), so on macOS an unchanged script
  pays the full assessment each time. That is two thirds of the
  macOS figure, and it is not the program's.
- **The front end is everything else of an unchanged run.** Some 50 ms
  on macOS and 60 on Linux are parsing, checking and generating the
  script and the standard packages it imports, to find the generated C
  unchanged and its objects and executable in the cache. bench/RESULTS.md
  found the same for a no-op build (85% front end) and that nearly all
  of the checking is of the imports.
- **An edit is bound by cc.** The one unit compiled is 70 to 100 ms,
  the link 13 to 31. The tcc fast path (internal/target/fast.go) is
  there for this and compiles nothing: tcc reports no frames, which a
  frame over half the stack's margin needs to be split (#2358), and the
  runtime and the generated code use `__int128`, which tcc lacks.

## What other languages do

- **Python** compiles to bytecode and caches it beside the source
  (`__pycache__`), keyed by the source's size and time. Start-up is the
  interpreter's own, some 10 to 20 ms, and an edit costs nothing more.
- **Go**'s `go run` caches objects, links at every run into a
  temporary directory, and runs the result: 100 ms or more for a hello
  world even when nothing changed, which is why tools such as
  `gorun` cache the executable by the source's hash. Go needs no C
  compiler at all: it has its own code generator, assembler and
  linker, and writes ELF, Mach-O and PE itself. That is a compiler
  project of its own, years of it.
- **rust-script** and **cargo script** cache the executable by a hash
  of the script and its manifest and exec it from the cache; rustc
  needs a system linker (`cc`) except where it ships `rust-lld`.
- **Zig** carries LLVM, lld and the C libraries of its targets (musl,
  glibc stubs, mingw-w64, macOS's libSystem stubs) in one tarball of
  some 50 MB, so a machine with zig and nothing else builds C and Zig
  for every target. deox already uses `zig cc` to build for other
  targets (SPEC §10), but not for this machine.
- **V** generates C, as deox does, and ships tcc in its release for
  development builds; its generated C is written for tcc. Release
  builds still want gcc or clang.
- **Nim** and **Crystal** need the system's C compiler or linker, as
  deox does today, and their script runners (`nim r`, `crystal run`)
  cache by content.
- **Swift** and **Haskell** (`swift file.swift`, `runghc`) interpret
  or JIT a script instead of linking it.

## The design

### An unchanged script is a hash and an exec

Two changes, each on its own.

**Run the cached executable where it lies.** The cache writes an
executable once, to a temporary name that is linked into place, and
never writes it again (`build`, cmd/deox/main.go). A second build of
the same program, which missed the entry too, leaves the first's file
where it is and drops its own (`target.PlaceCached`, which every cache
entry is placed by since #2415), so a running program's file stays as
it was and the copy guards against nothing. `deox run` then
execs `cache/bin/KEY` itself, with `argv[0]` named as now. A build
whose executable is not in the cache yet links it to a temporary name
in `bin/`, links it into place and execs that: the file run is the
file cached, and the next run finds it already assessed. This is
every `deox run`, not only scripts. It brings macOS's unchanged run
from 160 ms to about 55 and leaves Linux's as it is; an edited run on
macOS still pays 225 ms for the first exec of the new executable,
which no driver can avoid (macOS exempts the programs a terminal
starts once the terminal is listed under System Settings, Privacy &
Security, Developer Tools; docs/macos.md can say so).

On Windows a running executable cannot be replaced, and none is: a
build that finds one at its name runs that one. Where the file cannot
be placed at all, the build keeps the file it linked under its
temporary name and runs that, and leaves the cache as it was.

**Key a lone script's executable by its bytes.** This is step 4 of
docs/commands.md. A file built on its own imports the standard library
only (SPEC §8.1), and the standard library is embedded in `deox`, so
the executable is decided by the file's bytes, the compiler, and what
the build is told: the target, the mode, the backend, `$CC`,
`$DEOX_CLANG`, `$DEOX_CFLAGS`, `$DEOX_SYSROOT`. The compiler is the
hash of the `deox` executable itself, kept in the cache beside the
executable's size and time so that it is read once per install, or,
when `$DEOX_STD` points at a tree, the hash of that tree as well. With
the key, `deox run FILE` reads the file, hashes, looks for
`script/KEY`, and execs it, before anything is parsed. A miss builds
as today and records the key. That is an unchanged run of about 5 ms
on both systems: `deox` starting, a hash and a stat, and the program.

A directory, a module or a file that imports one of its own packages
keeps the front end, since what it reads is not one file; the full
front-end cache bench/RESULTS.md weighs ("What a front-end cache would
take") would serve those, and is not proposed here.

### An edited script stays with cc

*Dropped.* What follows was the proposal. It assumed `__int128` was
all that kept tcc from the runtime and the generated code. Tried with
the tcc that distributions ship, 0.9.27 (the last release; Debian
bookworm's, on arm64), it is only the first error. The runtime also
uses these, and that tcc has none of them:

- `<stdatomic.h>`, `_Atomic` (19 uses) and the `__atomic_*` builtins
  (some 35);
- `__thread` (11);
- `__builtin_mul_overflow`, `__builtin_add_overflow` and
  `__builtin_sub_overflow` (20 in the runtime's headers, 3 in the
  generator);
- `__auto_type` (3 in the generator);
- `__builtin_ctzll`, `__builtin_clzll` and `__builtin_bswap*`.

tcc's unreleased mob branch has some of these, not all. Making the
runtime compile under that tcc would mean a second implementation of
its atomics and thread-local storage, which tcc on arm64 cannot
express without inline assembly or library calls. That is a larger
and riskier change than the 100 ms it would save, on the case that
matters least: steps 1 and 2 already make the unchanged run, the one
a script is run with, a few milliseconds. So an edited script
compiles its unit with cc, and the fast path's tcc stays what it is
today: tried, and replaced by cc for what it cannot compile.

The proposal was:


The fast path exists and needs the runtime and the generated code to
compile with tcc. `__int128` is on nine lines of the runtime's
headers and twenty of the generator's: the 128-bit integer types of the
language (SPEC §4), the overflow checks of 64-bit multiplication, and
some hashing. Under `__TINYC__`, the runtime would define `dx_i128`
and `dx_u128` as a struct of two 64-bit halves with functions for the
operations, the generator would emit those calls instead of the C
operators when the unit is for tcc, and the overflow check of a
multiplication would use the halves too. Units compiled by tcc and by
cc link together already (the fallback relies on it), so a value of
those types must have the same layout either way, which two
little-endian halves do on amd64 and arm64. tcc compiles a unit in
about a tenth of gcc's `-O0` time, which would bring Linux's edited run from
176 ms to some 80, the front end then being most of it. tcc writes no
Mach-O, so macOS keeps cc.

That is the largest step here, and it keeps a dependency on a C
compiler: tcc's, if installed.

### The first run

The runtime is compiled once per version of deox, flags and compiler:
0.25 s on macOS, 0.54 in the container. That is the price of a first
run after installing or upgrading deox, and is not worth a second
format. A release could carry the runtime's object for its own target,
built by its own CI's compiler, but an object's cache key names the
compiler that built it, and one built by another compiler on another
system is a promise about ABI and C library versions that the cache
today never has to make. (With tcc working, the runtime would have
compiled in about 50 ms; tcc was dropped, above.)

### A build without the system's C compiler

What deox needs to build for this machine is a C compiler and linker,
and the target's C headers and startup files. "No C compiler" can mean
three things.

1. **No system compiler, but one download.** zig is a single tarball,
   installed without root, that carries everything a build needs for
   every target deox has. deox uses it already for other targets.
   Using it for this machine, when `$CC` is not set and `cc` is not on
   PATH, makes a server with zig and deox able to build, and a
   container image that adds two files instead of a compiler and its
   headers. The executable is built for this machine's triple, glibc's
   on a glibc system, so it is the program a system cc would have
   built, with the C library zig carries in place of the system's
   headers.
2. **No compiler at all, on the machines that run the script.** Build
   once, where a compiler is, and copy the executable: `deox build
   -target linux-musl/amd64` already writes one static executable that
   runs on every Linux of that architecture, and `-target` covers the
   others (SPEC §10). That is what Go programs are deployed as, and it
   needs nothing new; the website's line should say so.
3. **No compiler anywhere: deox generates machine code.** A code
   generator for amd64 and arm64, an assembler and a linker for ELF,
   Mach-O and PE, all in Go, with the runtime shipped as objects for
   each target. That is Go's design, and it is the only one that
   removes the C toolchain; an embedded linker alone does not, since
   the LLVM backend's IR and the C backend's units both still need a
   compiler. It is not proposed: SPEC §10 makes C the first backend so
   as to have every platform and a debugger at once, codegen quality is
   not yet a concern, and a third backend would have to keep up with
   the two the language already checks against each other.

So the proposal is the first, with the error for a machine that has
neither written as an instruction (SPEC §1, goal 5):

```
deox build: no C compiler: cc is not on PATH and $CC is not set. Install one (Debian and Ubuntu: apt install gcc libc6-dev; Fedora: dnf install gcc; Alpine: apk add build-base; macOS: xcode-select --install), or install zig (https://ziglang.org/download/), which deox uses when there is no cc; or build on another machine with deox build -target linux-musl/amd64 and copy the executable here
```

## Targets

On the machine above, for the script above:

| | macOS today | macOS after | Linux today | Linux after |
|---|---:|---:|---:|---:|
| unchanged | 160 ms | about 5 | 62 | about 5 |
| edited | 380 | 380 | 176 | 176 (step 4, tcc, dropped) |
| first run | 600 | 600 | 654 | 654 (step 4, tcc, dropped) |
| no cc, no zig | an error | an error with the fix | an error | an error with the fix |
| no cc, zig | an error | builds | an error | builds |

The unchanged row is the one a script is run with, and it would be
under Python's start-up on both systems.

## Alternatives not taken

- **An interpreter for scripts.** The checker already has one, for
  constant evaluation (docs/consteval.md), over pure functions. A
  second implementation of the whole language, with its runtime,
  tasks and C calls, would have to mean exactly what the two backends
  mean, and is a larger thing than the cache that makes an unchanged
  script as fast.
- **Shipping tcc with deox**, as V ships it. It is a C program and
  LGPL, so a release would carry another executable built per target,
  and it still needs the system's C headers and startup files, which a
  machine without a compiler usually lacks too. zig carries those.
- **The LLVM backend with an embedded linker.** It still needs clang
  for the IR and for the C unit beside it.
- **A server's cache of built executables** that machines fetch by
  the script's key, as Nix fetches by a derivation's hash. It moves
  the compiler to one machine without the user copying anything, but
  an executable fetched over the network and run needs to be signed
  and checked, which is a trust model deox does not have. Building
  with `-target` and copying is the same result with the user's own
  means of deployment.

## How it would be built

Each step is one pull request, with its own test.

1. **Run the cached executable in place.** In cmd/deox/runcmd.go and
   `build`: the executable of a `deox run` is the cached file, linked
   into `bin/` under a temporary name and renamed when it was not
   there, and exec'd where it lies; on Windows, when the rename fails
   because the cached file runs, the temporary file is run and then
   removed. Test: in cmd/deox, two runs of an unchanged program exec
   the same file, the cached one, and leave nothing in `run/`; two
   runs of one program side by side, each rebuilding, both succeed;
   the figures before and after in bench/RESULTS.md.

   *Done.* `build` (cmd/deox/main.go) takes `inPlace`, which `deox
   run` sets: a cached executable is returned as it is, and one that is
   not cached is linked to the run's own file in `run/` and renamed
   into `bin/`, then returned. Should the rename fail, as on Windows
   while another run executes that file, the run's own file is run and
   removed after. The cached executable carries the system's suffix
   for a program, `.exe` on Windows, since it is now run by that name.
   `TestRunInPlace` (cmd/deox/cli_test.go) runs one program twice at
   once into an empty cache, both succeeding and one file left in
   `bin/`, then checks that while the program runs again nothing of it
   is in `run/` and that its file in `bin/` was not written again.
   bench/RESULTS.md has the figures, measured on a loaded machine; the
   Windows half was not run on Windows by this change.
2. **The script's own key** (docs/commands.md step 4). The key above,
   recorded on a miss and looked up before parsing. Test: a second run
   of an unchanged script does not run the front end, and an edit,
   another `DEOX_CFLAGS`, another `-backend`, `-O`, or another
   `$DEOX_STD` tree does; a file that imports a package of its own
   never takes this path.

   *Done.* `deox run FILE` (cmd/deox/runcmd.go, scriptcache.go) makes
   the key before it parses: the hash of the `deox` executable, the
   target, the mode, the backend, `$CC`, `$DEOX_CFLAGS`, `$DEOX_CLANG`,
   `$DEOX_SYSROOT`, `$DEOX_TCC`, `$DEOX_OPENSSL_DIR`, `$PATH` (which
   decides the cc, tcc and clang found), `$CPATH` and
   `$C_INCLUDE_PATH` (#2426), macOS's `$SDKROOT`, `$DEVELOPER_DIR` and
   `$TOOLCHAINS` (which decide the SDK and the Xcode's clang),
   `$DEOX_PROVEN_GUARD` (#2473), `$DEOX_STD` and the hash of
   its tree, the file's absolute path (a panic names it) and its
   bytes. `script/KEY` in the cache names the executable in `bin/`;
   when both are there the run execs it, and otherwise builds as
   before and writes `script/KEY` if the program's packages, its own
   aside, are all under the standard library's root and it has no
   `@embed`. So a header import, a package of its module or a
   dependency keeps the front end. The compiler is the hash of the
   executable's bytes, the open question of this sketch settled as its
   design proposed, kept in `script/self-*` by the executable's path,
   size and time. `deox clean` removes
   `script/`. `TestScriptCache` (cmd/deox/cli_test.go) runs a script
   twice, then overwrites the unpacked prelude in the cache: the
   unchanged script still runs, and another `$DEOX_CFLAGS`,
   `-backend=llvm`, `-O`, an edit, and a file that imports a package of
   its own module each fail on the prelude; and with `$DEOX_STD` set to
   a copy of std, an edit of that copy reaches the front end.
   bench/RESULTS.md has the figures.
3. **zig for this machine when there is no cc**, and the error above
   when there is neither. In `selectToolchain` (cmd/deox/target.go)
   and `target.HostCC`. Test: `selectToolchain` with a `toolEnv` that
   has zig and no cc chooses `zig cc -target` this machine's triple,
   and with neither the build fails with that message; where zig is
   installed, a program built so runs (not in CI, as the other zig
   tests).

   *Done.* For this machine, `selectToolchain` (cmd/deox/target.go)
   takes `$CC`, else `target.HostCC`'s compiler when it is on PATH,
   else, with no sysroot, `zig cc -target` this machine's zig triple,
   for the IR unit as well; on Linux the triple is musl's when musl's
   loader is in `/lib`, since there is no compiler to ask which C
   library the system has. With none of them the preflight fails with
   the message above, which starts `cannot build:` as the Windows
   one does rather than naming `deox build`, since `deox run` and
   `deox test` print it too. Windows keeps its own message
   (`windowsCompiler`), which comes first. `TestHostWithoutCC`
   (cmd/deox/target_test.go) checks the choice and the preflight for
   cc, zig, zig on musl, `$CC`, a sysroot and nothing;
   `TestBuildWithoutCC` builds with an empty PATH and finds the
   message, then, where zig is installed, builds hello with zig alone
   on PATH and runs it. zig was not installed where this was written,
   so that half has not been run. A program that links a system
   library (OpenSSL) is not given the system's library directories
   under zig, which links against the C library it carries.
4. *Dropped* (see "An edited script stays with cc"). **128-bit
   integers under tcc.** The runtime's `dx_i128` and
   `dx_u128` for `__TINYC__`, and the generator's calls for a tcc unit.
   Test: the tests of 128-bit arithmetic, overflow and hashing run
   under tcc where it is installed, objects of tcc and cc link
   together and agree on those values, and a fast build on Linux with
   tcc compiles every unit with it, which `TestFastTCC` (fast_test.go)
   checks today only for what it can.

## Open questions

- **The website's line.** With steps 1 to 3 the sysadmin's "not yet
  a fit" would read: a build needs cc or zig, or a machine to build
  on. Whether that is a fit is the author's to say.
- **Remembering the glibc probe** (bench/RESULTS.md, 5 ms of every
  build on glibc) stays useful for directories and modules, which do
  not take step 2's path.
