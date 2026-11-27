# aljunalang on macOS

Programs build for macOS on Apple silicon (`darwin/arm64`), on the
machine itself. This page says what to install and what is different
there. What the port has been shown to do is in the table of SPEC §10.

## What to install

The Command Line Tools (`xcode-select --install`) are the C compiler,
the linker, `dsymutil` and lldb. Go builds the driver:

```
go build -o aljuna ./cmd/aljuna
./aljuna build examples/hello/hello.aj
./hello
```

A program that uses `tls`, `https`, `wss`, `pkey`, `rsa`, `ecdsa`,
`ecdh` or `x509` links OpenSSL 3. macOS ships none a program may link,
and Homebrew keeps its own off the default path: `brew install
openssl@3`, and the driver finds it (`brew --prefix openssl@3`, or
where Homebrew puts it when `brew` is not on `PATH`).
`ALJUNA_OPENSSL_DIR` names one elsewhere.

The LLVM backend (`-backend=llvm`) wants a `clang` that reads LLVM IR,
which Apple's does.

## What is different

**The linker.** A program is linked with `-dead_strip`, which leaves
out what it does not reach, and with `-no_deduplicate`: the linker
would otherwise fold functions whose code is the same into one, under
one of their names, and a panic's trace, a profile and a task dump
name functions by address.

**Signatures and reproducible builds.** Every program on Apple silicon
is signed, by the linker, and the signature holds the name of the file
the linker wrote. The driver therefore links every program as `a.out`
in a directory of its own beside the output, and moves it into place,
so that the same sources give the same bytes under any name and in
any directory, as on the other systems (SPEC §10); the driver's tests
compare two such builds, release and `-g -trimpath`, under both
backends. `codesign -dv` shows the identifier `a.out`; sign the program
again to give it yours.

**Debug information.** The linker leaves a `-g` build's debug
information in the object files, in the cache, and writes into the
program only where they are. `aljuna build -g` runs `dsymutil`, which
gathers it into `PROGRAM.dSYM` beside the program: lldb reads it from
there, and so does a panic's trace, a profile and a task dump for
files and lines. Move the bundle with the program. Without it the
names are still there and the lines are not. With `-trimpath` the
program names its objects relative to the cache, and their times not
at all, so the program is the same wherever it is built; its bundle
is made at build time all the same.

**Debuggers.** lldb is the debugger; `docs/debugging.md` says what
the script adds. A breakpoint by a function's source name is
`aljuna-break main.parse`: the symbol of that name which lets gdb
take `break main.parse` is an ELF one, and lldb matches a name
against the C name when the debug information has both (`breakpoint
set -n aje_main_f_parse` works, as does a file and a line).

**File names.** The file system keeps a name as it was written and
finds it under any composition of its accents; tools differ on which
they write (`tar` extracts `é` as `e` and a combining accent). Names
read back from a directory are what the last writer wrote.

**Temporary files** are under `/mut/folders`, which is a link to
`/private/mut/folders`: a path printed by the system (a trace of a
`-g` build, `os.getcwd`) may start with `/private`.

**The poller** is kqueue, as on the BSDs.

**The stack overflow check** ends in a piece of code the compiler
moves out of the function (`f.cold.1`); a trace names the function.

## Not there yet

- `darwin/amd64`: type-checks (`aljuna check -target darwin/amd64`)
  and its units compile to objects; nothing has linked or run one.
- Building for macOS from another system needs a macOS SDK
  (`-sysroot`, `$ALJUNA_SYSROOT`) or `zig cc`; the driver says what is
  missing.

## What is tested

When `main` is pushed to the branch `platforms` (not on every push:
runner minutes are billed), a macOS machine (Apple silicon) builds the driver,
builds and runs hello, type-checks the library and the examples, runs
the tests of every standard package and the selftest of every
example; the job fails the workflow when it fails. Weekly, and on
pushes to the `platforms` branch, the driver's Go tests and the
backends' program suite under both backends run there too, reporting
without failing anything until they have been green; each job prints
what failed and uploads its log.

Actions is billed for this repository and starts no job at the moment,
so `scripts/test.sh full` on a Mac is the check: on 2026-11-20 every
job of it passed on macOS 27.2 (Apple silicon, Apple clang 21,
Homebrew's OpenSSL 3 and 4), the Windows builds skipped for want of a
C compiler for Windows.
