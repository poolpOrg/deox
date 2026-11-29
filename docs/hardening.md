# Hardened builds: a design sketch

Status: a sketch, being built step by step. Steps 1 to 4 are done, 4
experimentally: a
program is built with stack canaries, landing pads for indirect
branches and, on the ELF systems, as a PIE with full RELRO, whatever
the C compiler defaults to, the runtime is checked for what OpenBSD
kills a process for, and `-sandbox` pledges a program's capabilities
there; their *Done* paragraphs say how each is
tested. The rest is not built. It is
written to find out which of the exploit mitigations OpenBSD built
into its compiler, linker and loader fit deox, what each costs, and
which are on by default, behind a flag, or not taken. Issue #146.

## Why

Safe deoxlang code cannot overrun a buffer or read freed memory (SPEC
§1, §2.6). The C under it can: the runtime (internal/cgen/runtime),
every C library reached through `extern "c"` and `link` (SPEC §9), and
the generated C itself where an `unsafe` block is. A memory error
there is where an attack on a deox program starts, and the mitigations
below are what turns it into a crash instead of a shell.

Three kinds of reader want this:

- **Security auditors** and **sysadmins**, who check a binary with
  `checksec` or `readelf` and expect what their distribution's own
  packages have: PIE, full RELRO, a non-executable stack, stack
  canaries.
- **Network** services, which parse what strangers send them, often
  through a C library (TLS, compression, SQLite).
- **Kernel** and firmware authors, for whom most of this does not
  apply (docs/freestanding.md), and who need it to stay out of their
  way.

Today a build depends on the machine. The same `deox build` on Ubuntu,
whose gcc turns on most of these by default, on Fedora or Arch, whose
gcc turns on few (their packages get theirs from the packaging flags,
not the compiler), with upstream clang, which on Linux defaults to PIE
alone, and with `zig cc` or a cross clang, gives four different
binaries. The cross build for OpenBSD is the exception: clang's
driver, given an OpenBSD triple, turns on PIE,
`-fstack-protector-strong` and, on amd64, `-fcf-protection=branch` by
itself (`clang --target=x86_64-unknown-openbsd -###` shows them). A
release that is reproducible (SPEC §8.3) should also be hardened the
same way wherever it is built.

## What OpenBSD does

Each of these was checked against OpenBSD's man pages and its
innovations page (openbsd.org/innovations.html); the release is the
one the page names.

- **W^X**, strictly enforced since 6.0: a mapping is writable or
  executable, never both, unless the program is linked
  `-z wxneeded` and the file system is mounted `wxallowed` (mmap(2)).
  deox maps nothing executable, so this costs it nothing.
- **PIE by default** since 5.3, **static PIE** since 5.7, and
  **RELRO** for every program and library since 6.1.
- **The stack protector** systemwide since 3.3; clang for OpenBSD
  defaults to the strong variant.
- **RETGUARD**, since 6.4 on amd64 and arm64: OpenBSD's own change to
  its clang, not in upstream LLVM. Each function's return address is
  xored with a per-function random cookie kept in the read-only
  `.openbsd.randomdata` section, and checked before the return. It
  replaces the stack protector where it is on.
- **MAP_STACK**: the kernel checks, at system calls and faults, that
  the stack pointer is in a mapping made with `MAP_STACK`. The runtime
  already maps task stacks so (`dx_stack_flags`,
  internal/cgen/runtime/deox_os_posix.c).
- **pledge(2)**, since 5.9: a process names the groups of system calls
  it will use (`stdio`, `rpath`, `wpath`, `cpath`, `inet`, `dns`,
  `proc`, `exec` and some thirty more). Promises can only be reduced.
  A call outside them kills the process with an uncatchable `SIGABRT`,
  or, under the `error` promise, fails with `ENOSYS`. A second
  argument, `execpromises`, binds a program the process executes.
- **unveil(2)**, since 6.4: a process names the paths it will see,
  each with some of `r`, `w`, `x`, `c`. Any other path is `ENOENT`; a
  path seen without the permission asked is `EACCES`. It is locked by
  `unveil(NULL, NULL)`, or by a pledge without the `unveil` promise.
- **Immutable memory**: since December 2022 the kernel and ld.so make
  most of a program's static address space immutable by themselves
  (the program, ld.so, the main stack, the shared libraries loaded at
  start-up). mimmutable(2), since 7.3, does the same for a mapping a
  program makes; afterwards `mprotect`, `munmap` and `mmap` over it
  fail with `EPERM`. Static data that must stay changeable goes in an
  `openbsd.mutable` section.
- **Execute-only text**: OpenBSD's lld marks code unreadable by
  default (`--execute-only`) on amd64, arm64, riscv64, powerpc and
  powerpc64, among others; clang for OpenBSD/amd64 adds
  `-fno-jump-tables` so that no data sits in the text.
- **pinsyscalls(2)**, since 7.5: ld.so tells the kernel where in
  libc.so each system call instruction is, and the kernel does the
  same by itself for ld.so and static executables. A system call made
  from anywhere else is a `SIGABRT`. 7.5 also removed `syscall(2)`.
  A program may not make its own system calls: it calls libc.
- **IBT and BTI**: indirect branches must land on an `endbr64` (amd64,
  enforced in userland since 7.4) or a `bti` (arm64), unless the
  program is linked `-z nobtcfi`. A branch elsewhere is a `SIGILL`.
- **Random relinking**: at boot, rc(8) relinks libc.so, libcrypto and
  ld.so with their objects in a random order (since 6.0 and 6.2), the
  kernel before every reboot, and sshd since 2023.

### Corrections to the list in issue #146

- **Item 5, `mimmutable`.** On OpenBSD the kernel and ld.so already
  make the program's text, read-only data and RELRO immutable; deox
  has nothing to emit for them. What is left is memory the runtime
  maps itself and does not change after start-up, of which there is
  little (see step 7).
- **Item 6, `pinsyscalls`.** It is not something a program opts into
  by listing its system calls: since 7.5 every system call on OpenBSD
  must come from libc, and a program that makes its own dies. The
  runtime already goes through libc everywhere on OpenBSD (its one
  `syscall(SYS_gettid)` is under `__linux__`), so there is nothing to
  build, only a guard to keep it so. The list of where system calls
  are made is still worth having for `deox audit`, which is a deox
  idea, not an OpenBSD one.
- **Item 4, return-address protection.** RETGUARD is OpenBSD's patch
  to its own clang and has no flag in upstream LLVM, so deox cannot
  ask for it except from OpenBSD's own compiler, which already applies
  it. The upstream equivalents are each a different mechanism: on
  arm64 `-mbranch-protection=pac-ret` signs the return address
  (`standard` is BTI and PAC together, so it belongs to item 3 as much
  as to 4); `-fsanitize=shadow-call-stack` exists for arm64 and RISC-V
  only (the x86-64 version was removed in LLVM 9), reserves `x18`, and
  needs a runtime that allocates a shadow stack for every thread, and
  for every deox task, since tasks switch stacks; on amd64 the only
  one is Intel CET's shadow stack (`-fcf-protection=return`), which
  the kernel and libc must enable and which a stack switch must switch
  too.
- **Item 2, the defaults,** leaves out `-D_FORTIFY_SOURCE` and
  `-fstack-clash-protection`, which every hardened Linux default has
  (GCC's `-fhardened` lists both), and which cost little.
- **Item 3, `-fcf-protection=full`,** is IBT and the CET shadow stack
  together; the shadow stack half breaks on the runtime's stack switch
  (`dx_ctx_switch` returns into another task's stack). Only `branch`
  can be a default.

### Linux and macOS

- **Linux** has the same compiler and linker flags (PIE, `-z relro -z
  now`, `-z noexecstack`, canaries, `_FORTIFY_SOURCE`, stack clash
  probes). On arm64 the loader turns BTI on for a binary whose GNU
  property note says every object has its landing pads; on amd64
  Linux enforces no IBT in userland, and has the CET shadow stack
  since 6.6, which glibc turns on for a binary so marked.
  For the sandbox: **Landlock** limits file system access since 5.13,
  TCP bind and connect from ABI 4, signals and abstract sockets from
  ABI 6, and files opened before it are unaffected; it needs
  `no_new_privs`. **seccomp** filters system calls by number, which
  the C library chooses and changes between versions. **mseal(2)**
  seals a mapping like mimmutable, 64-bit only.
- **macOS** is PIE and W^X by platform, Apple's clang defaults to
  `-fstack-protector` (the basic one, `-###` shows level 1), and
  arm64 code is signed. There is no supported sandbox a program can
  enter by itself: `sandbox_init` is deprecated.
- **FreeBSD** has **Capsicum**: `cap_enter` cuts the process off from
  every global name, so it fits a program that opens what it needs
  first. The flags are those of Linux.
- **Windows** (mingw-w64): ASLR, high-entropy ASLR and DEP are on by
  default in binutils since 2.36. Control Flow Guard needs clang's
  `-mguard=cf`; gcc has none.

## What the deox toolchain does with flags

A build has two compilers' worth of flags (cmd/deox/main.go, `build`):

- the C backend's `cflags`, from `-std=gnu11 -O2`,
  `target.ThreadFlags`, `target.CFlags`, the section flags and
  `$DEOX_CFLAGS`, given to the runtime, every unit and the link;
- the LLVM backend's IR, compiled by clang from a `.ll` file.

The second matters: **clang ignores most hardening flags on IR
input**. With clang 21, `-fstack-protector-strong`,
`-fcf-protection=branch` and `-mbranch-protection=standard` on a `.ll`
file produce no canary, no `endbr64` and no `bti`: they are function
attributes and module flags that clang's front end writes into the IR
it makes, and the IR deox writes has none. So the LLVM backend must
emit them itself, as it already does for `-fno-builtin-NAME`
(`builtinAttrs`, `cgen.FunctionAttrs`) and frame pointers
(`cgen.FramePointers`).

One consequence was a bug: on OpenBSD/amd64 with IBT hardware, and
OpenBSD/arm64 with BTI, a program built with `-backend=llvm` that
calls a function value or an interface method branched to a function
with no landing pad, and died with `SIGILL`. Step 2 fixed it.

## The design

Every item, its decision, and what it costs. The costs are measured
on the M4 Pro of bench/RESULTS.md under heavy load (other builds
running), with the flags given through `$DEOX_CFLAGS`, user time of
the best of five runs, stripped size; step 1 measures again on Linux
amd64, where most of these flags change something.

| bench program | as today | `-fstack-protector-strong` | and `-ftrivial-auto-var-init=zero` |
|---|---:|---:|---:|
| binarytrees 18 | 1.009 s | 1.125 s | 1.161 s |
| nbody 5000000 | 0.373 s | 0.375 s | 0.372 s |
| sieve 50000000 | 0.314 s | 0.307 s | 0.310 s |
| hashmap 2000000 | 0.364 s | 0.371 s | 0.362 s |
| strings 2000000 | 0.740 s | 0.737 s | 0.747 s |
| dispatch 1000000 | 0.145 s | 0.145 s | 0.148 s |
| lisp 25 | 0.347 s | 0.353 s | 0.351 s |
| mandelbrot 2000 | 0.341 s | 0.340 s | 0.340 s |

The stripped sizes did not move by more than one 16 KiB page of
Mach-O (105 KiB to 138 KiB, as today). Every program is within the
noise of a machine at load average 80 but binarytrees, 11% slower
with canaries. Step 1 found why, and what it costs on Linux, in its
*Done* paragraph: the strong variant also guards every function that
takes a local's address, which generated C does at nearly every call,
so the program's own units get the variant for arrays and the
runtime the strong one, and the cost is gone.

| Item | Decision |
|---|---|
| PIE | **on by default**, every hosted target |
| `-z relro -z now` | **on by default**, ELF targets |
| `-z noexecstack` | **on by default**, ELF targets |
| `-fstack-protector-strong` | **on by default** for the runtime, hosted targets but Windows; `-fstack-protector` for the program's units |
| `-D_FORTIFY_SOURCE=2` | **on by default**, Linux, in an optimised build |
| `-fstack-clash-protection` | **on by default**, Linux amd64 and arm64 |
| `-fcf-protection=branch`, `-mbranch-protection=standard` | **on by default**, ELF targets, amd64 and arm64 (step 2) |
| shadow stacks: CET, shadow call stack | **not now**: the runtime's stack switch would have to switch them (open question) |
| RETGUARD | **OpenBSD's compiler's**: nothing for deox to do |
| execute-only text | **nothing to emit**; a test that a program runs under it (step 3) |
| system calls through libc only | **already so**; a guard (step 3) |
| pledge from the capabilities | **behind a flag**, OpenBSD (steps 4, 5) |
| unveil | **a library call**, not derived (step 5) |
| Landlock | **behind the same flag**, Linux (step 6) |
| seccomp | **not taken**: tied to libc's choice of calls |
| mimmutable, mseal | **the runtime's own tables**, if any survive measurement (step 7) |
| warnings on dangerous C functions | **in `deox bind`** (step 8) |
| `-ftrivial-auto-var-init=zero` | **not by default**: deoxlang initialises everything; the runtime's C is what it would cover |
| random relinking | **not taken** |

### The default flags

What a release build adds, by target:

| Target | Compile | Link |
|---|---|---|
| linux, freebsd, netbsd, openbsd | `-fPIE -fstack-protector-strong`, `-fcf-protection=branch` on amd64, `-mbranch-protection=standard` on arm64; on Linux `-U_FORTIFY_SOURCE -D_FORTIFY_SOURCE=2`, and `-fstack-clash-protection` on amd64 and arm64 | `-pie -Wl,-z,relro,-z,now -Wl,-z,noexecstack` |
| darwin | `-fstack-protector-strong` | nothing: PIE is the platform's |
| windows | nothing | `-Wl,--dynamicbase,--high-entropy-va,--nxcompat`, defaults since binutils 2.36, written so an older one gets them |
| wasi, none | nothing | nothing |

- `_FORTIFY_SOURCE` on Linux alone: OpenBSD's libc has no checked
  variants, and musl ignores the macro. Stack clash probes on amd64
  and arm64 alone, where gcc and clang both have them; Apple's clang
  ignores the flag on arm64, with a warning.
- `-U` first, because a compiler that already defines
  `_FORTIFY_SOURCE` (Ubuntu's gcc does) warns of a redefinition.
  Level 2, not 3: 3 needs gcc 12 or clang 16 and costs more for checks
  the runtime's C does not need, its sizes being known.
- A debug build gets them too, but `_FORTIFY_SOURCE`, which glibc
  refuses without optimisation; so does a `-fast` one, which is never
  a release. What tcc compiles there gets none, tcc knowing none of
  them, and is linked without `-pie`, its objects not being
  position-independent.
- Windows has no stack protector by default because mingw-w64's needs
  libssp on some distributions, which deox would then have to find.
- The LLVM backend gets the same: `-fPIE` (which clang does honour on
  IR, since it is the relocation model), the stack protector's
  attribute on every function, and `"probe-stack"="inline-asm"` where
  the C has stack clash probes.
- A library (`-buildmode=c-archive`) gets the compile flags, with
  `-fPIC` for `-fPIE` since it may be linked into a shared library,
  and not the link ones: the program that links it decides. A shared
  library (`-buildmode=c-shared`) is linked here, so it gets the link
  ones as well, all but `-pie`, which is a program's.
- They lead the compiler's arguments, before `$DEOX_CFLAGS`, so that
  `-fno-stack-protector` there wins.
- The tests `internal/testrun` builds for the Go test suite get none:
  they are not shipped.
- **`-hardening=off`** builds without any of them, for measuring and
  for a host that cannot link them; it is in the cache key like every
  flag. No finer switch: a user who wants one has `$DEOX_CFLAGS`.

### Control flow

On by default where the target has it: `-fcf-protection=branch` on
amd64 (IBT), `-mbranch-protection=standard` on arm64 (BTI and PAC
return addresses). The landing pads are hint instructions, so the
binary runs on hardware that has neither. Three things must have them
first:

- the runtime's top-level assembly in deox_os_posix.c
  (`dx_ctx_switch`, `dx_call_on_stack`, `dx_stack_strip`): a
  `endbr64` or `bti c` at each entry reached indirectly, and the GNU
  property note on Linux, without which the linker marks the whole
  binary as not protected;
- the LLVM backend's IR: the module flags `cf-protection-branch`, or
  `branch-target-enforcement` and `sign-return-address`;
- the inline assembly of docs/asm.md, which is a block in a function
  and needs nothing, the function having its landing pad;
- the runtime's readers of frame records, the panic trace and the
  profiler: a return address signed by pac-ret carries the signature
  in its top bits, which `xpaclri` strips.

Not on macOS: Apple's arm64 processes are not arm64e unless built so,
and the platform enforces neither feature on them.

The shadow-stack half (`-fcf-protection=return`, CET's `SHSTK`,
`-fsanitize=shadow-call-stack`) is not taken now: a task's stack
switch would have to save and restore the shadow stack pointer, and
allocate a shadow stack per task, beside the task's own. That is an
open question below.

### pledge and unveil from the capabilities

docs/capabilities.md step 2 computes, for every function, the
capabilities it can exercise. The program's set is `main`'s and that
of every package's initialisers, which run before it. Under
`-sandbox` the runtime calls, on OpenBSD, before the program's first
line:

```
pledge("stdio" + promises(caps(program)), NULL)
```

| capability | promises |
|---|---|
| (always) | `stdio`: memory, threads, the poller, signals, the clock, `getentropy` |
| `fs` | `rpath wpath cpath dpath fattr chown flock` |
| `net` | `inet dns unix`; `dns` covers `/etc/resolv.conf` and `/etc/hosts` |
| `process` | `proc exec`, and `execpromises` left out: a child is not confined |
| `env`, `clock`, `random` | nothing: `getenv` reads memory, and the local zone is read before the pledge |
| `ffi` from outside std | **refused**: what C does is unknown |
| `os/term`, `os/pty` imported | `tty` |

What is read outside `main` and charged to no capability is opened
before the pledge, not promised `rpath` for. That is
little: the local time zone, which libc reads at the first
`localtime`, so the runtime calls `tzset` first; a named zone
(`time.load_zone`) and the CA bundle (`crypto/tls`) are charged `fs`
already and so get `rpath` honestly; the resolver's files are the
`dns` promise's; and a panic's trace on OpenBSD names functions with
`dladdr`, from memory, and opens no file.

What makes this safe enough to try is that the set is an
over-approximation: every root that the table lists is charged, and a
call through a function value is charged to whoever named the
function. What makes it risky is that a promise left out is a
`SIGABRT` in production, on OpenBSD alone, for a mistake in the
roots table. So it is behind a flag, experimental, and held to a
golden list of the promises of a program per capability until those
programs have been run under it on OpenBSD.

The mapping is coarse: `fs` is one capability, so a program that only
reads still gets `wpath cpath`. Splitting `fs` into reading and
writing is the capabilities sketch's business; this sketch takes what
it gives.

`unveil` cannot be derived: the paths a program opens are values, not
names the checker sees. It is a function of `os`,
`os.unveil(path, perms)` and `os.unveil_lock()`, a no-op on systems
that have none (or Landlock rules on Linux, step 6), which a program
calls itself.

### What is not taken

- **Random relinking.** Its point is that every machine's libc is laid
  out differently; a deox build's point is that every machine's binary
  is the same (SPEC §8.3, `-trimpath`). ASLR already moves the whole
  image. A per-installation relink would need the objects shipped
  beside the binary, as OpenBSD ships its link kits.
- **seccomp filters.** A filter lists system call numbers, and which
  numbers `open` or `getaddrinfo` uses is glibc's choice, changed
  between versions (`open` became `openat`, `stat` became `statx`).
  Landlock says what is meant, by path and port.
- **RETGUARD itself.** It is in OpenBSD's clang, which a native build
  there uses already.
- **`-ftrivial-auto-var-init=zero` by default.** deoxlang leaves no
  variable uninitialised (SPEC §2.6); the runtime's C is reviewed, and
  the flag stays one `$DEOX_CFLAGS` away.

## How it would be built

Each step stands alone, with its own test:

1. **The default flags.** `target.HardenFlags` and
   `target.HardenLDFlags` (internal/target/cc.go), beside `CFlags` and
   `LDFlags`, by the table above; added in `build` (cmd/deox/main.go)
   after `$DEOX_CFLAGS` moves; the LLVM backend's `sspstrong` and
   `probe-stack` attributes through `cgen.FunctionAttrs`;
   `-hardening=off` in cmd/deox/flags.go and help.go. Tests: a table
   test of the flags per target in internal/target; in cmd/deox, a
   Linux build checked with `readelf` for `DYN`, `GNU_RELRO`,
   `BIND_NOW` and a stack that is not executable, and with `nm` for
   `__stack_chk_fail`, under both backends; a cross build for each
   hosted target that links. bench/RESULTS.md gets the measurement on
   Linux amd64.

   *Done.* `target.HardenFlags` and `target.HardenLDFlags`
   (internal/target/cc.go) are the table above, and `build`
   (cmd/deox/main.go) puts them before `$DEOX_CFLAGS` and the rest, and
   the link's after the target's own; `-hardening=off` (or `=on`) is a
   flag of `deox build`. The measurement changed one line of the
   design: `-fstack-protector-strong` also guards every function that
   takes a local's address, and generated C takes one at nearly every
   call that passes an aggregate, so on Linux arm64 it made
   binarytrees 13% slower and strings and lisp 4 to 5%. The units of
   the program are compiled with `-fstack-protector` instead, the one
   for arrays (`unitProtector`), and the runtime keeps the strong one:
   deoxlang's own accesses are checked, and what canaries are left to
   catch is C writing past an array. Then every program of `bench/`
   is within 2% of `-hardening=off`, run interleaved ten times on
   Linux arm64 under Docker, and its stripped size is 800 bytes
   smaller (bench/RESULTS.md). The LLVM backend's functions get `ssp`
   and `probe-stack` through `cgen.FunctionAttrs` (`hardenAttrs`), and
   its IR is compiled `-fPIE`. `TestHardenFlags` holds the table per
   target; `TestHardenedELF` reads a Linux build under both backends
   with `debug/elf` for `ET_DYN`, `PT_GNU_RELRO`, `BIND_NOW`, a
   `PT_GNU_STACK` that is not executable and an import of
   `__stack_chk_fail`, and runs it and a `-hardening=off` build;
   `TestHardenAttrs` checks the attributes and that only
   `HardenFlags`' protector is the one for arrays. Not checked here:
   a link for every other hosted target, left to CI's cross jobs, and
   a measurement on amd64, which this machine runs only under
   emulation.
2. **Landing pads.** `endbr64` and `bti c` in the runtime's assembly,
   the property notes, the IR module flags, and the two flags on by
   default. Tests: `objdump` of an amd64 and an arm64 build, under
   both backends, finds a landing pad at every function whose address
   is taken; a Linux arm64 build has the BTI property note; on
   hardware with BTI (CI's arm64 runner, if it has it) a program that
   calls function values and interface methods runs.

   *Done.* `HardenFlags` adds `-fcf-protection=branch` on amd64 and
   `-mbranch-protection=standard` on arm64, on the ELF systems. The
   runtime's routines open with `DX_LANDING` (deox_os.h), `endbr64` or
   `bti c` when the compiler enforces them; they are called directly
   today, so this keeps them valid targets if one ever is not. The
   LLVM backend no longer names the attributes itself: `irHardening`
   (cmd/deox/irharden.go) compiles an empty function with the IR's
   clang and the C unit's mitigation flags, once per clang and flags,
   and copies the attributes and the module flags clang wrote that are
   mitigations onto every function and into the module
   (`cgen.FunctionAttrs`, `cgen.ModuleFlags`). That gives the IR what
   clang gives C on any target, OpenBSD's own defaults included, and
   it fixed a fault of step 1 that CI had not run: on Linux arm64 the
   IR's canary read glibc's `__stack_chk_guard` directly, which a PIE
   cannot link, until the `PIC Level` and `PIE Level` flags came with
   the rest. The panic trace and the profiler strip the signature of a
   return address they read from a frame record (`dx_ret_addr`,
   `xpaclri`). `TestLandingPads` builds a program that calls through
   function values, under both backends, in a cache of its own, and
   requires the IBT (amd64) or BTI (arm64) bit in the GNU property note
   of every object; `TestHardenAttrs` parses clang 21's probe for
   OpenBSD arm64; `TestModuleFlags` and `TestFunctionAttrs` the two
   rewrites. Run on Ubuntu 24.04 (gcc 13, clang 18) on arm64 with
   pointer authentication, where the panic-trace tests pass, and on
   amd64 under emulation. On the bench, interleaved on Linux arm64
   under heavy load, the programs moved by -12% to +6%, in no one
   direction: the landing pads and the signing cost less than that
   noise.
   Not checked: hardware that enforces IBT or BTI (OpenBSD, or a Linux
   arm64 binary whose start files carry the note too), which no CI
   runner has.
3. **OpenBSD guards.** A test that the runtime's C names no
   `syscall(` outside `__linux__`, and a cross build for OpenBSD amd64
   and arm64 checked for no `PT_OPENBSD_NOBTCFI` and no
   `PT_OPENBSD_WXNEEDED`. Running there waits on the open question of
   an OpenBSD runner.

   *Done,* from the source, for want of a sysroot as much as of a
   runner: no CI job has OpenBSD's headers and libraries, so the cross
   build cannot be linked and its segments read. What decides those
   segments is deox's own: `TestOpenBSDFlags` (internal/target) checks
   that nothing deox gives the compiler or the linker for OpenBSD amd64
   and arm64 is `nobtcfi`, `wxneeded`, `execstack` or turns the landing
   pads off; and `TestRuntimeOpenBSDGuards` (internal/cgen) reads the
   runtime and fails on a `syscall(` outside a preprocessor branch for
   Linux, where pinsyscalls would kill the process, and on any
   `PROT_EXEC`, which W^X refuses. Execute-only text needs nothing
   more: the runtime reads its executable from the file, not from its
   text, and the LLVM backend's IR gets clang's `"no-jump-tables"` for
   OpenBSD amd64 from the probe of step 2. Running a program there still
   waits on the open question of an OpenBSD runner.
4. **`-sandbox` on OpenBSD.** The table above in cmd/deox or
   internal/cgen, from `Info.Caps` of `main`; a refusal, with the
   chain, when `main` reaches `ffi` outside std. Tests: the promises
   for one program per capability (a golden list); and on OpenBSD,
   the same programs run under `-sandbox`.

   *Done,* experimental. `deox build -sandbox` (cmd/deox/sandbox.go)
   computes the program's set (`programCaps`: `main`'s and the
   package initialisers'), maps it by the table above (`pledgeOf`),
   and compiles the runtime with `DX_SANDBOX` set to the promises;
   `dx_init` then calls `dx_sandbox_enter`, which calls `tzset` and
   pledges, and exits 70 with pledge's error if it fails. It is
   refused, with the reason, for a target other than OpenBSD, for a
   program that declares C of its own (naming the first declaration),
   for a library, and with `-cover`, whose profile is written where
   the promises do not reach. `TestSandboxPromises` checks nine
   programs, one per capability and one that calls C, against
   cmd/deox/testdata/sandbox/promises.golden; `TestSandboxRefusals`
   the refusal for another system. Not done: running them on OpenBSD,
   and compiling the runtime for it, which needs OpenBSD's headers.
5. **`os.unveil`.** In std/os with the platform files, and its
   capability (`fs`). Test: on OpenBSD, a path outside the unveiled
   one is not found.
6. **Landlock.** `-sandbox` on Linux: file system rules from
   `os.unveil`, network from `net`, and `no_new_privs`; skipped, with a
   note, on a kernel without Landlock. Test: a program that opens a
   path it did not unveil gets `EACCES`, on CI's Linux.
7. **Immutable runtime tables.** What the runtime maps itself today
   is task stacks, which come and go, the random pool of each thread
   (`MADV_WIPEONFORK`, rewritten as it is used), the profiler's
   buffers, and the executable's own image, mapped read-only to
   symbolise a panic's trace. The last is the one candidate:
   `mimmutable` on OpenBSD, `mseal` on Linux 6.10 and later, once it
   is mapped. If measurement finds nothing else, the step is that
   and no more.
8. **Warnings in `deox bind`.** A table in internal/bind of C
   functions with a known safe replacement (`strcpy`, `strcat`,
   `sprintf`, `vsprintf`, `gets`, `rand`, `mktemp`, `tmpnam`), each
   bound with `@deprecated("use strlcpy")` and the like, so the
   warning at the call names the fix. Test: a header declaring them,
   bound, and a call that warns with the replacement.

## Open questions

- **Testing on OpenBSD.** Decided (#146): `-sandbox` is checked
  against a golden list of the promises per capability, and is
  experimental in its help and here until a program has been run
  under it on OpenBSD. No CI job runs there.
- **Shadow stacks for tasks.** CET's shadow stack and arm64's shadow
  call stack both need a second stack per task and a switch that moves
  both. Is return-address protection worth that in the runtime, given
  PAC already signs return addresses on arm64?
- **pledge's default.** Is `-sandbox` worth making the default on
  OpenBSD once step 4 has run there for a while, as OpenBSD's own
  programs pledge by default? A missed promise would then kill
  programs that ran before.
- **Who reads at start-up.** Decided (#146): what is read outside
  `main` is opened before the pledge, not promised `rpath`; see
  "pledge and unveil from the capabilities" for what that came to.
