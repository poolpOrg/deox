# aljunalang on Windows

Programs build for Windows on x86-64 (`windows/amd64`), on Windows
itself or from another system. This page says what to install and
what is different there. The port is new: what it has been shown to
do is in the table of SPEC §10, and what it does not do yet is at the
end of this page.

## A C compiler

The compiler writes C and a C compiler makes the program. The C is
GNU C (statement expressions, `__auto_type`, `__int128`, inline
assembly), so the compiler has to be gcc or clang built for
**mingw-w64**. Microsoft's `cl.exe` does not read it, and neither does
`clang-cl`; the driver says so if `CC` names either. Any of these
provides one:

- **MSYS2** (msys2.org): in the UCRT64 shell, `pacman -S
  mingw-w64-ucrt-x86_64-gcc`. Add `C:\msys64\ucrt64\bin` to `PATH` to
  use it outside that shell.
- **WinLibs** (winlibs.com): unpack the archive and add its `bin`
  directory to `PATH`.
- **LLVM-MinGW** (github.com/mstorsjo/llvm-mingw): the same, with
  clang.

The driver runs `$CC` when it is set, else `gcc`, else `clang`,
whichever is on `PATH`. With none it says what to install. A clang
that targets Microsoft's toolchain (the one Visual Studio installs)
is not a mingw-w64 compiler; it might be made to work with lld and
its own `__int128` support, and nobody has tried.

```
go build -o aljuna.exe ./cmd/aljuna
aljuna build examples\hello\hello.aj
hello.exe
```

An executable is named with `.exe` when `-o` does not name it, and
when `-o` names it without an extension: `-o prog` writes `prog.exe`,
which is what the linker would call it anyway. It
needs no DLL but the system's: the threads library (winpthreads) and
the compiler's support library are linked in. A program that uses
`tls`, `https`, `wss`, `pkey`, `rsa`, `ecdsa`, `ecdh` or `x509` links
OpenSSL, which MSYS2 has as `mingw-w64-ucrt-x86_64-openssl` and which
then has to be found at run time (its DLLs on `PATH`, or beside the
program); `sql` will need `sqlite3` the same way.
`ALJUNA_OPENSSL_DIR` names an OpenSSL elsewhere (its `lib` is given
to the linker).

The cache of compiled objects is `%LocalAppData%\aljuna`, or
`ALJUNA_CACHE`.

## From Linux or macOS

`aljuna build -target windows/amd64 -o prog.exe prog.aj` uses the
mingw-w64 cross compiler when it is installed: `apt install
gcc-mingw-w64-x86-64` on Debian and Ubuntu, `brew install mingw-w64`
on macOS. Without it the driver tries `zig cc -target
x86_64-windows-gnu`, then `clang --target=x86_64-w64-mingw32`. This
is how the continuous integration builds what its Windows machine
then runs. `aljuna test` runs what it builds, so it takes only the
machine it is on.

## What is different

**Paths.** A path is UTF-8 in the program and UTF-16 for Windows; a
name that is not valid UTF-16 (half a surrogate pair) survives the
trip, written as WTF-8. Either separator works, and the library
itself joins with `/`. Paths longer than 260 characters work: the
runtime hands them over in the `\\?\` form. `path` is about
slash-separated paths on every system, which is what goes into an
archive or a URL; `winpath` knows drives, `\\host\share` and both
separators, follows Go's `path/filepath`, and works on any system.
`os.temp_dir()` is `%TEMP%`.

**Files.** Files are opened so that another handle may rename or
delete them meanwhile, as on POSIX, and `os.rename` replaces a file
that is open elsewhere (Windows 10 1607 and later). Nothing translates
line ends: bytes are bytes; a source file with CRLF line ends compiles,
and `aljuna fmt` writes LF. `os.remove` deletes a read-only file.

**Modes and owners.** Windows keeps one permission per file, whether
it may be written. `os.chmod` sets or clears it (the owner's write
bit) and ignores the rest of the mode, and directories; `os.stat`
reports 0666 or 0444 for files and 0777 for directories, whatever
mode they were made with. `os.mode_kept(mode, is_dir)` says what the
system will report for a mode, on every system: compare with that.
Files have no numeric owners: `uid` and `gid` read as -1, `os.chown`
with -1 (leave as it is) succeeds, and with any id it is refused as
it is to an ordinary user elsewhere. `os.mkfifo` is not supported.
The inode is the file's index on its volume and the device the
volume's serial number.

**Locks.** `File.lock` and its kin are whole-file locks, as flock's
are, but not advice: while one is held exclusively no other handle
reads or writes the file.

**Symbolic links.** Making one needs the right to: an administrator,
or Developer Mode (Settings, System, For developers). Without it
`os.symlink` fails with a permission error. A link remembers whether
it names a directory, decided when it is made from what is at the
target then. A relative target is kept with backslashes, the only
separator a link may hold, and `os.read_link` gives it back with
slashes, as it was written; an absolute one comes back as the
Windows path it is. Junctions are read as links. The module fetcher refuses
a repository whose links git could only write as files, because the
tree would hash differently than everywhere else (`aljuna.sum`).

**The console.** `print` writes Unicode to a console whatever its
code page, and the program's arguments are read from the UTF-16
command line, so non-ASCII arguments arrive whole.

**Processes.** `process` starts a program with a command line quoted
by the rules its C runtime reads arguments with, so arguments arrive
as given, spaces, quotes and backslashes included. The program is
looked for on `PATH` with the extensions of `PATHEXT`, and not in the
current directory. A batch file (`.bat`, `.cmd`) is refused: `cmd.exe`
reads a command line by other rules, under which no quoting is safe;
run `cmd.exe` with `/c` to say that is what is meant.

**Signals.** Windows has none. `os.notify(Interrupt)` receives
Ctrl-C and Ctrl-Break; `Terminate` receives the console being closed,
a log-off and a shutdown, after which Windows ends the process within
seconds. `Hangup`, `User1` and `User2` never arrive. `os.kill` of
another process ends it, whatever the signal: its exit status is 128
plus the signal's number. `os.kill(os.pid(), sig)` hands the signal
to the program's own `os.notify` channels, and ends the program when
it has none for it.

**Terminals.** A terminal is a console. `term.is_terminal`, `size`,
`make_raw`, `read_password` and the colours work on one; consoles
obey escape sequences (the runtime turns that on). There is no
signal for a window that changed size, `term.set_size` is not
supported, and `pty` is not either: opening a pseudo-terminal fails.

**Sockets.** A write is handed to Windows 64 KiB at a time, so that
a peer that reads nothing makes the writer wait, as it does elsewhere,
instead of the kernel taking everything. A connection the peer reset
reads as reset whether Windows calls it reset or aborted. A listener
does not set `SO_REUSEADDR`, which on Windows
would let another program bind the same port; an address just closed
can be bound again there without it. A listener on `[::]` takes IPv6
connections only, Windows' default.

**Time zones.** Local time is the zone Windows is set to, with its
rules for the year asked about. Named zones (`time.load_zone`) are
read from a directory of TZif files, and Windows has none: set
`ALJUNA_ZONEINFO` or `ZONEINFO` to one (MSYS2's `/usr/share/zoneinfo`,
or the `zoneinfo` of any tzdata package).

**TLS roots.** OpenSSL does not read the Windows certificate store,
so `tls` and `x509` read the system's roots from it (the store named
ROOT) and hand them over. A root Windows has not fetched yet is not
there; it fetches most on first use by any program.

**C's `long`** is 32 bits on Windows: `ffi.c_long` and `ffi.c_ulong`
are `i32` and `u32` there, and 64 bits elsewhere.

**Panics.** A trace names the functions, from the symbol table gcc
and clang leave in the executable, and in a `-g` build gives the
file and line of each, from the DWARF line table the build put
there; a stripped program's trace is empty. The process ends with
exit status 3. gdb reads the debug information of a `-g` build, and
loads the script that shows values and frames as the source reads
from the program itself, as on Linux, when the program is under its
`auto-load safe-path` (docs/debugging.md).

## Not there yet

- Profiling (`ALJUNA_CPUPROFILE`, `ALJUNA_MEMPROFILE`,
  `runtime.start_cpu_profile`) and the task dump: there is no
  `SIGPROF` to sample with. They answer "not supported" and the
  program carries on.
- The LLVM backend (`-backend=llvm`): its IR passes aggregates as
  the System V convention does. The driver refuses with that reason.
- `windows/arm64`: the context switch is written for x86-64 only, and
  there is no machine to run one on (the hosted arm64 Windows
  runners are for public repositories). `aljuna check -target
  windows/arm64` works.
- The poller asks `select` about every socket a task waits on, and
  looks at pipes every millisecond or so: correct, and slower than
  it will be with many connections.
- An embedded zone database, and the names Windows gives its zones.

## What is tested

When `main` is pushed to the branch `platforms` (not on every push:
runner minutes are billed), a Windows machine builds the driver with mingw-w64 gcc,
builds and runs hello with gcc and with clang, checks a panic's trace
with and without `-g`, type-checks the library and the examples, runs
the tests of every standard package (`go test ./internal/testrun`)
and the selftest of every example, and runs the examples a Linux
machine cross-built. Tests of what Windows does not have
(pseudo-terminals, the profiler, POSIX owners and modes, `sh`) are
built for the other systems only, and a `windows_test.aj` beside
them asserts what Windows does instead. That job fails the workflow
when it fails. The driver's own Go tests and the programs of the
backends' suite run on Windows weekly and on pushes to the `platforms`
branch, without failing anything yet: of the programs, all but three
passed when last run, and those three printed what Windows keeps of a
file's mode, or a sentence of OpenSSL's that its newer version words
differently; the halves of the driver's tests that build with the
LLVM backend are skipped there.

## Working on the port

The runtime is written against POSIX (`internal/cgen/runtime/aj.c`).
What Windows needs is in `aj_os_windows.h`, which gives `aj.c` the
POSIX calls it makes, and `aj_os_windows.c`, which implements them
and the rest of `aj_os.h`. The parts that are text and nothing else
(command-line quoting, UTF-16) are in `aj_os_wintext.h` and are
tested on every system. CONTRIBUTING.md says how to test a change
without a Windows machine.
