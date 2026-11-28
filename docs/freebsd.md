# deoxlang on FreeBSD

Programs build for FreeBSD on x86-64 (`freebsd/amd64`), on the machine
itself. The port is the newest and the least proven: this page says
what it needs, what is known of it, and what is not. The table of
SPEC §10 says what has been shown.

## What to install

The base system has the C compiler (`cc`, which is clang), OpenSSL and
lldb. Go builds the driver:

```
pkg install go git
go build -o deox ./cmd/deox
./deox build examples/hello/hello.dx
./hello
```

## What is different

**Task stacks** are plain anonymous mappings. FreeBSD's `MAP_STACK`
is not OpenBSD's: it asks for a region that grows down on demand, of
which only the top exists at first, and a slab of task stacks cut to
its alignment is not that. The runtime passed the flag until it was
seen to kill about every other run of a test binary there; it no
longer does.

**The poller** is kqueue. **Random bytes** come from `arc4random_buf`.

**Traces.** A release build keeps frame pointers on x86-64 here, as on
every system but Linux with glibc, because they are the only record of
a function's callers that the runtime can read. A panic's trace names
the functions the dynamic linker can name (`dladdr`), which has not
been looked at on FreeBSD, and has no files and lines yet, with or
without `-g`.

**Profiles and the task dump** have no machine state to start from on
FreeBSD for x86-64 and arm64 (the signal context is read there on Linux
and macOS only): a CPU profile is empty and a running task's stack is
not shown. On riscv64 the runtime reads FreeBSD's `mc_gpregs`
(docs/targets.md, step 4).

## Not there yet

- Files and lines in a trace; CPU profiles.
- `freebsd/arm64` and `freebsd/riscv64`: type-check only.
- Building for FreeBSD from another system needs its headers and
  libraries (`-sysroot`); the driver says what is missing.

## What is tested

Weekly, and on pushes to the `platforms` branch, a FreeBSD 15 virtual
machine on a Linux runner builds the driver, builds and runs hello,
type-checks the library and the examples, runs hello and a program of
a hundred tasks twenty times each with 1, 2, 8 and the default number
of workers, and runs the tests of every standard package (`go test
./internal/testrun`). The job reports without failing the workflow: it
has not been green yet. When a run stops it prints every thread's
stack from lldb.
