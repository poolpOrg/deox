# deox on macOS

Programs build for macOS on Apple silicon (`darwin/arm64`), on the
machine itself. This page says what to install and what is different
there. What the port has been shown to do is in the table of SPEC §10.

## What to install

The Command Line Tools (`xcode-select --install`) are the C compiler,
the linker, `dsymutil` and lldb. Go builds the driver:

```
go build -o deox ./cmd/deox
./deox build examples/hello/hello.dx
./hello
```

A program that uses `tls`, `https`, `wss`, `pkey`, `rsa`, `ecdsa`,
`ecdh` or `x509` links OpenSSL 3. macOS ships none a program may link,
and Homebrew keeps its own off the default path: `brew install
openssl@3`, and the driver finds it (`brew --prefix openssl@3`, or
where Homebrew puts it when `brew` is not on `PATH`).
`DEOX_OPENSSL_DIR` names one elsewhere.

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
program only where they are. `deox build -g` runs `dsymutil`, which
gathers it into `PROGRAM.dSYM` beside the program: lldb reads it from
there, and so does a panic's trace, a profile and a task dump for
files and lines. Move the bundle with the program. Without it the
names are still there and the lines are not. With `-trimpath` the
program names its objects relative to the cache, and their times not
at all, so the program is the same wherever it is built; its bundle
is made at build time all the same.

**Debuggers.** lldb is the debugger; `docs/debugging.md` says what
the script adds. A breakpoint by a function's source name is
`deox-break main.parse`: the symbol of that name which lets gdb
take `break main.parse` is an ELF one, and lldb matches a name
against the C name when the debug information has both (`breakpoint
set -n dxe_main_f_parse` works, as does a file and a line).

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

- `darwin/amd64`: type-checks (`deox check -target darwin/amd64`)
  and its units compile to objects; nothing has linked or run one.
- Building for macOS from another system needs a macOS SDK
  (`-sysroot`, `$DEOX_SYSROOT`) or `zig cc`; the driver says what is
  missing.

## What is tested

For every push to `main` that changes code (not for a pull request,
unless the repository variable `CI_PLATFORMS` is on: macOS runner
minutes are scarce), the `macos` job of `.github/workflows/apple.yml`
runs on a macOS machine (Apple silicon), and fails its workflow when
it fails. It runs:

- the driver's build, hello built and run, and the library and the
  examples type-checked;
- the tests of the standard packages (`go test ./internal/testrun`,
  but for `TestCtMsan` and the frame tests);
- the library modes, in `go test ./cmd/deox`: `TestCShared*`,
  `TestCSharedUnload` among them, `TestCArchive*`,
  `TestLibInitCallsBack` and `TestExportHeaderName`, through
  `scripts/ci-test.sh`, which fails on a skip it does not allow;
- `std/gpu`'s tests and `TestPrograms`' integers and workgroups
  kernels on MoltenVK;
- the selftest of every example;
- `TestSDLMainThread` and `TestGrid` in Cocoa windows, with
  Homebrew's SDL3, and `examples/grid` checked against its headers.

Beside it, `macos-frames` runs the frame tests. The driver's other Go
tests and the rest of the backends' program suite do not run on a
Mac: `platforms.yml`'s weekly `macos-suite` is gated off, and its own
comment says it has never run on a GitHub macOS runner.
