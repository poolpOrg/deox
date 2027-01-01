# Freestanding and WebAssembly builds: a design sketch

Status: built. Every step of "How it would be built" is done, and of
the WebAssembly steps all but stack switching in place of Asyncify,
which is left until it is wanted. The sketch was written to find out
what a kernel, a boot loader or firmware would need from deox, and
how much of that is a new build mode rather than new language; the
*Done* paragraphs say what was built and how it is tested.

Issue: [#6](https://github.com/poolpOrg/deox/issues/6).

## What stands in the way today

A program is a hosted program. Every build links the runtime in
`internal/cgen/runtime`, and the runtime is written against an
operating system:

- `deox.h` includes libc and POSIX (`stdio.h`, `pthread.h`, `spawn.h`,
  `dirent.h`, `unistd.h`, ...), and generated code includes `deox.h`.
- Allocation is `malloc`, `calloc`, `realloc` and `free` behind the
  memory profiler's wrappers (`dx_malloc` and the rest).
- A panic prints with `fprintf`, walks the stack with the unwinder, runs
  the destructors on the pad stack (`dx_pad_push`, `dx_unwind`), flushes
  coverage and profiles, and calls `abort`.
- Tasks are `mmap`'d stacks scheduled over a pool of pthreads, and a
  poller thread runs epoll or kqueue (§6.1, §6.2).
- The prologue check reads `dx_stack_mask` and assumes a stack aligned
  to its own size (§6.1).

None of this is wrong for a hosted program. A kernel has none of it
underneath. It *is* what the runtime asks for: memory, a place to print,
a scheduler.

## Goals

1. A program can be built with no operating system and no C library
   under it, as one object or a static archive that a kernel's own link
   takes in.
2. In that build, safe code stays safe: bounds and overflow checks,
   ownership, deterministic destruction, all of §2 unchanged. What
   changes is what a failed check ends in.
3. What the build needs from its host is a short, explicit list of C
   functions that the host supplies, nothing implicit.
4. The hosted build is unchanged, and pays nothing for any of this.

Non-goals, for the first version: tasks and channels in a freestanding
build, a kernel written entirely in deox (boot code and interrupt
entry stayed in assembly files then; they are functions written in
assembly in deox since docs/asm.md's #963), and any target other than x86-64, arm64, riscv64, a Cortex-M4 and rv32imac (docs/targets.md).

## The target

A freestanding build is a target, as `windows/amd64` is: `-target
none/amd64`, `-target none/arm64`, `-target none/riscv64`
(docs/targets.md, step 3), and the 32-bit microcontrollers
`-target none/arm` and `-target none/riscv32` (step 7). `none` joins the systems of §8.5,
so that a file can be selected by its name (`page_none_amd64.dx`) or by
`@build(os == "none")`, and every tool reads a package the same way for
it.

The C compiler is given `-ffreestanding -fno-builtin -nostdlib
-mno-red-zone` (and, on x86-64, `-mgeneral-regs-only` unless the host
saves vector state), and the result is an object, not an executable:
`deox build -target none/amd64 -o kernel_part.o`. The host links it.
As built (`target.FreestandingFlags`), `-mno-red-zone` is x86-64's
alone, and `-mgeneral-regs-only` is the host's to add through
`$DEOX_CFLAGS` (below, "Decided").
The LLVM backend's IR unit gets the same as function attributes,
since a flag of clang's does not reach IR: `nounwind` everywhere, and
`noredzone` on x86-64. Without it, a leaf function kept its locals
below the stack pointer, where an interrupt's frame is pushed (#2479;
TestFreeIRNoRedZone reads every IR file a none/amd64 build gives
clang, release and `-g`, and wants it on every function defined).

What a host links beside the object, by mode:
- **amd64, arm64 and riscv64:** the runtime calls no helper of the C
  compiler's library (compiler-rt or libgcc) in any mode, nor under a
  `$DEOX_CFLAGS` of `-Os`. The boot kernels link with `ld.lld
  -nostdlib` and nothing else, and TestBoot builds, links and boots
  each in release and `-g`, on both backends; `-fast` optimizes as
  release does. `TestCoreIsFreestanding` holds the core to this at
  `-O1`, at `-O0`, as `-g` compiles it, and at `-Os`. A 128-bit
  number's digits are divided by 10 in 32-bit limbs unless the compiler
  optimizes for speed: at `-O0` gcc, and clang for arm64, call
  `__udivti3` and `__umodti3` even for the constant (#2468), and at
  `-Os` both keep the division a call (`__udivmodti4`, `__udivti3`).
- **arm and riscv32:** the runtime divides 64 bits through libgcc
  (`__aeabi_uldivmod`, `__udivdi3`, ...) only in a float's digits,
  where the soft-float arithmetic beside them (`__aeabi_dadd`, ...) is
  libgcc's already, as below (docs/targets.md, step 7). Printing an
  integer, in any base and with any spec, a check's panic message,
  `strings.parse_int` and its base form, and a list's growth call none.
  A 64-bit division by a constant is done in 32-bit arithmetic there
  (16-bit limbs, `DX_DIGITS16`), and an overflow test is a checked
  multiplication, so the answer does not turn on the compiler. Whether
  a compiler expands a 64-bit division by 10 itself does turn on it:
  CI's clang 18 calls `__aeabi_uldivmod` at `-O2` on Thumb, clang 23
  does not. TestFreeRuntimeNoWideDivision reads every runtime function
  of a build for each 32-bit core and chip, both backends, release and
  `-g`, and fails on any that calls a 64-bit division helper but the
  float's. TestFreeAsm's `fmtwide` rows link a program that prints the
  widest integers, indexes and parses with no library, on every 32-bit
  core that divides in hardware. The M0+, which does not, links libgcc
  in every mode for its 32-bit divisions.
- **A program's own code** may call the helpers on any target. A
  `u128` or `i128` division or remainder by a value the compiler cannot
  see is `__udivmodti4` optimized, and `__udivti3` and `__umodti3` at
  `-g` (and their signed forms), on both backends. A host that links
  neither library provides those, or the program does not divide so.

On arm64, `-mno-outline-atomics` as well: the runtime's read-modify-writes,
a shared count's increment and decrement, the mark of a dead box and the
runtime's own counters (`dx_live_boxes`, `dx_drop_grew`), and a
program's `atomic` calls, are the ARMv8.0-A exclusives (`ldxr`/`stxr`
and their acquire and release forms, `ldaxrh`/`stlxrh` for the 16-bit
flags), inline; ordered loads and stores are `ldar` and `stlr`.
Every arm64 core has those, LSE or not, as the architecture makes
them part of ARMv8.0-A; the tests run them on qemu's cortex-a57, an
ARMv8.0 core without LSE (`TestBoot`), and on qemu-aarch64's default
CPU (`TestFreestanding`). Without the flag, gcc on an
arm64 Linux machine, and clang there when it finds the machine's
libgcc, call libgcc's outline helpers instead (`__aarch64_ldadd8_acq_rel`
and the rest), which pick LSE or the exclusives by asking the C library
for the CPU's features: a freestanding host has neither the helpers nor
the C library. Until #1930 a none/arm64 object built on an arm64 Linux
machine called them; one built on another machine, by clang for
`aarch64-unknown-none`, never did (noted 2026-12-21). The LLVM
backend's IR unit gets the flag with the other `-m` flags
(`target.ArchFlags`). Three things follow for a host:

- The exclusives need Normal, cacheable memory, and Inner Shareable
  where more than one core shares the count: before its MMU is on, an
  EL1 kernel's data accesses are Device memory, where an exclusive may
  fault or never succeed. A host calls deox code that shares a count
  only once its memory is that; the helpers' own fallback had the same
  need. This is the architecture's rule, which no test here shows:
  `TestBoot` boots with the MMU on.
- A host whose cores all have LSE (ARMv8.1-A) adds `-march=armv8.1-a`,
  or the `-mcpu` of such a core, through `$DEOX_CFLAGS`, which reaches
  the C units and the IR unit, and the same atomics are `ldadd` and
  `ldset`, with no exclusive left (`TestArm64LSEAtomics` reads both
  backends' objects for none/arm64, with the flag and without).
- The flag is gcc's since 10 and clang's since 12. An older compiler
  refuses it, and the build stops and says so
  (`TestOldCompilerOutlineAtomics`).

A hosted linux/arm64 build keeps the outline atomics, which libgcc and
the C library are there to answer.

Separate compilation (§8.7) and the LLVM backend need nothing new: the
IR has no libc in it, and its C unit is generated against the same
headers as the C backend's.

## The runtime, split in two

The runtime becomes a core and a hosted half:

- **core** (`deox_core.h`, `deox_core.c`): strings, string builders,
  lists, maps, boxes and their counts, slices, conversions, formatting into a
  builder, the checks' failure paths, the pad stack and destructors on
  unwind. It includes only what a freestanding C compiler provides:
  `stddef.h`, `stdint.h`, `stdbool.h`, `stdarg.h`, `limits.h`, and the
  compiler's own `__builtin_memcpy` and friends.
- **hosted** (`deox.h`, `deox.c` and the `deox_os_*` files as today): tasks,
  the scheduler, the poller, files, sockets, processes, signals, time,
  profiles, the unwinder walk for traces, `print`.

A hosted build includes both. A freestanding build includes the core
and, as built, a freestanding half of its own over the hooks
(`deox_free.h`, `deox_free.c`, `deox_float.c`), and generated code that
needs the hosted half does not compile, because the checker has
refused it first (below).

Most of the work is here, and most of it is mechanical: separating what
`deox.c` mixes today. The rule is that the core may call only the hooks.

## The hooks

What a freestanding build asks of its host, as C functions the host
defines:

```c
void *dx_host_alloc(size_t size, size_t align);   /* NULL when out of memory */
void  dx_host_free(void *p, size_t size);         /* the size it was allocated with */
void *dx_host_realloc(void *p, size_t old, size_t size, size_t align);
_Noreturn void dx_host_panic(const char *msg, size_t len);
void  dx_host_write(int fd, const char *p, size_t len); /* 1 for print, 2 for eprint; may drop */
extern uintptr_t dx_stack_limit;                  /* the current stack's limit, set by the host */
```

As built (`runtime/deox_free.h`), the stack's limit is a variable the
host sets rather than a function it defines, and the write takes the
stream, 1 or 2, so a host can tell print from eprint. On rv32 the
runtime's atomics also run in a critical section,
`uintptr_t dx_host_critical_enter(void)` and
`void dx_host_critical_exit(uintptr_t)`, which the runtime defines
weakly for one core in machine mode, and a host may define otherwise
(docs/microcontrollers.md, step 4). The host calls
`void dx_start(void)`, which runs the packages' initialisers and main.

`free` and `realloc` take the size because a kernel allocator usually
wants it and the runtime always knows it. `memcpy`, `memmove`, `memset`
and `memcmp` are not hooks: the compiler may emit calls to them even
under `-ffreestanding`, so the core defines them, weakly, for a host
that has none.

Out of memory is a panic, as in a hosted build (held on the M33 by
`TestCortexMBlink`'s allocfail, and on the micro:bit and riscv32's virt
by `TestBoardAllocFail`).

## What the checker refuses

The language does not change; what a freestanding target can reach
does. Under `os == "none"` the checker reports, as an error with its
fix, a use of:

- Starting a task, `chan`, `select`, receive and send. Concurrency is the
  host's: it runs its own scheduler, and calls into deox code from
  whichever context it likes.
- Any standard package marked hosted. `os`, `net`'s sockets (its IP
  addresses are plain code, built everywhere), `process`, `time`
  (the clock half), `runtime`'s profiles and task dumps, `sync`'s
  parking types (`sync.Frozen`, an immutable counted box, is not one:
  it builds everywhere, below). A package says so with `@build(os != "none")` on its
  files, which §8.5 already supports, plus a check that a program does
  not import a package with no file for its target. The packages that
  are only computation (`strings`, `json`, `regex`, `zstd`, `sha256`,
  `aes`, ...) build unchanged. That is most of the library.
- `runtime.with_stack`, which needs the stack allocator.

`sync.Frozen` is in a file of its own, std/sync/frozen.dx, with no
`@build`, since the crypto packages keep their key schedules in one
and build here (#608 step 12, part 9). On a freestanding target it is
what it is hosted: a cell from the allocator (`dx_xmalloc`, the host's
`dx_host_alloc`), a count that `sync.frozen` marks shared
(`dx_share`), and decrements that are atomic once it is (`dx_dec`).
Where the core has no atomic instruction, the Cortex-M0+'s ARMv6-M
and an rv32 without the A extension, the compiler calls `__atomic_*_N`,
which the runtime defines as a load and a store inside the host's
critical section (`dx_host_critical_enter`), atomic on a single core
(deox_free.c). testdata/freestanding/prog.dx makes, copies, reads and
drops one on every target TestFreestanding runs, the Cortex-M0+ among
them, under qemu's user mode (`-cpu cortex-m0`, and
`rv32,a=false,zawrs=false` for the ESP32-C3), and atomics.dx runs on
the micro:bit's machine, where the bare-metal gcc's libgcc is there
(it skips without it), and on riscv32's virt machine. No chip has run
it: not a micro:bit, and no ESP32-C3.

`print` stays, and writes through `dx_host_write`.

## Panics

A failed check, an explicit `panic` or out of memory calls the core's
panic, which runs the destructors on the pad stack, as today, and then
`dx_host_panic` with the message. No trace: a stack walk needs unwind
tables, and their reader is libgcc's. A host that wants a trace walks
frame pointers itself; the build passes `-fno-omit-frame-pointer`.

Whether running destructors on a panic is right in a kernel is a real
question. They may take locks, or touch the state that has just been
found broken. They run by default: §2.8 says cleanup is deterministic
and a panic is a scope exit. A host for which that is wrong builds with
`DEOX_CFLAGS=-DDX_PANIC_NO_CLEANUP`, and `dx_host_panic` is then called
at once, every frame left as the panic found it, the other members of a
cycle collection whose member's drop panicked included (#2121;
`TestFreestanding` holds it on the host's architecture, and
`TestFreestandingQemuUser` on arm64 and riscv64 under qemu). It is the
host's choice, made once for the build like `-mgeneral-regs-only`, and
not
the program's: the same code runs either way.

**A host that goes on after a panic on the stack that panicked** (a
longjmp out of `dx_host_panic`) calls `dx_panic_scrub()` first thing
where control comes back, from that frame. The functions the panic left
never returned: neither their stack scrub (docs/secrets.md, step 11)
nor the wipe of a secret local at the end of its scope ran, so their
frames, now dead stack below the host's, keep what they held.
`dx_panic_scrub` zeroes the stack from the caller's frame down to where
the panic was (the panic records it), less the scrub's slack, and the
registers, with cleanups run or not. A cleanup that holds a secret
scrubs its own frames as it returns, so the depth the panic recorded is
enough. panicscan.dx holds this on the host's architecture
(`TestFreestanding`) and on arm64 and riscv64 under qemu
(`TestFreestandingQemuUser`), with cleanups and without.

On `none/arm` and `none/riscv32` the panic masked interrupts and does
not unmask them (see "Masked: a cycle collection and a panic" below):
such a host comes back with them masked (`TestBoardPanicReturn`, on the
M33 and riscv32's virt). The mask
they had before the panic is not kept, so a host that goes on unmasks
them itself, once it
is back on a sound state: PRIMASK on a Cortex-M, mstatus.MIE on a
RISC-V core.

It knows the stack by its limit: `dx_stack_limit` must be set and be the
one the panic began on, so a context switch first makes it refuse. It
returns 1 when it zeroed, 0 when no panic was pending, and -1, having
written nothing, when the limit names another stack or none; the
record is kept for a call from the right one. **A host that resumes on
another stack** (a scheduler on a stack of its own) cannot reach the
panicked one from there, and wipes or discards that stack itself.

A host that does not call it is left with the panic's frames: on
2026-12-14, before the call existed, a holder that panicked with a
32-word key in its frame left all 32 words below the host, on both
backends, with cleanups or without (#1792). `TestFreestanding` holds it:
testdata/freestanding/panicscan.dx panics under such a holder, with a
value whose drop holds a key of its own; its host calls
`dx_panic_scrub` first with another stack's limit (-1, the key still
there), then on its own stack, and finds none of either key below its
frame, and the control it plants deeper than the key lay.

## Stacks

The prologue check is kept, with its global mask and margin, but its
bound comes from the host. A freestanding build compiles the check as
"stack pointer below `dx_stack_limit` plus the margin", where
`dx_stack_limit` is a per-CPU variable the host sets when it switches
stacks. That is one load and one compare, as now. The host decides what
a stack is; the language decides only that overflow is a panic and not
a silent write into the next page. The check reads the stack pointer
once the frame is made, and a function whose frame is larger than half
the margin is split by the build into a wrapper and a body: the
wrapper checks that the body's whole frame fits above the limit and
the margin before the body exists (#2358, SPEC §6.1). So a frame
larger than the stack, the micro:bit's 12 KiB included, ends in the
panic before it writes below the limit, on both backends
(`TestCortexMBlink` and `TestRV32VirtBlink`'s stackbig.dx). An
overflow lowers the limit by half the margin once, so that the panic's
way to the host may call checked code; a second goes to
`dx_host_panic` with no check left. A host that goes on after the
panic sets `dx_stack_limit` again, as it does when it switches stacks:
no code of the runtime runs after `dx_host_panic` to do it, and until
the host does, the limit stays lowered and its next overflow takes the
straight path (`TestFreestanding`'s stackagain.dx).
A host that switches between contexts of compiled code does not set
it by hand:
`runtime.dx_context_switch` loads the limit of the context it switches
to, with the rest of what follows a stack ("Contexts: what follows a
stack", below), and a context's limit is the bottom of the stack that
`runtime.stack_context` was given.

Leaves stay unchecked under §6.1's rule, with a budget of 7,936 bytes on
a freestanding target, 256 under the hosted 8 KiB for what an
interrupt's entry saves on the stack it interrupts ("The interrupt's
stack", below). An interrupt handler that runs on the interrupted stack
needs room below it, so the margin is the host's to set:
`DEOX_CFLAGS=-DDX_STACK_MARGIN=65536` gives 64 KiB. The default is
8 KiB, and less is refused when the runtime is compiled, as a leaf's
frames and those saves may use that much unchecked; the leaf rule itself
stays the compiler's, since what is a leaf is decided when the program
is compiled and the host's margin only adds to it.

## Reference counts and cycles

Counts are not atomic until an object crosses a task (§6.3). With no
tasks the core treats every object as unshared, unless the host asks
otherwise: a kernel that hands an object to another CPU does so through
unsafe code, and marks it shared there.

The cycle collector of §2.4 runs per task. In a freestanding build it
runs at the points where the hosted one would, on the one context that
exists: main's end among them, before `dx_start` returns to the host,
collecting until no cycle is left (#2047). A WebAssembly build's tasks
each have roots of their own, as a hosted build's do: a task's end
collects its own, and its group or scope counts it out only after. A
host that calls in from several CPUs must not call into the same graph
from two at once. That is the same contract as any data the host shares, and
is the host's to keep.

## Language additions

These are small, live in `unsafe`, and are useful to hosted programs
too (drivers over `/dev/mem`, shared memory, lock-free structures):

- **Volatile access**: `volatile.read(p)` and `volatile.write(p, v)` on a
  `*T` / `*mut T` of a number type, which the compiler neither merges,
  removes nor reorders against each other. This is the one thing device
  registers cannot do without.
- **Memory ordering**: `atomic.load(p, order)`, `store`, `swap`,
  `compare_swap`, `fetch_add`, with `Relaxed`, `Acquire`, `Release`,
  `AcqRel` and `SeqCst`, and `atomic.fence(order)`. Today's `AtomicInt`
  is built on these and keeps its meaning.
- **Layout**: `@c @packed` and `@c @align(n)` on structs, and
  `@align(n)` on a package-level variable. Page tables and descriptor
  tables need both.
- **Placement**: `@section(".text.boot")` on a function or a
  package-level variable, and `@export("name")` to give a function a
  C name of the host's choosing (the C-ABI library of §9 needs this
  anyway).
- **No inline assembly.** Control registers, port I/O, `cli`/`sti`,
  barriers beyond the fences: these are a handful of instructions per
  architecture, written as assembly or C in the host and called as
  foreign functions, which are already zero-cost. Inline assembly is a
  large feature, with constraint strings, clobbers and per-backend
  lowering, for a small gain. It stays an open question (§12), not part
  of this. docs/asm.md has since added it, and the boot test below
  uses it.
- **No interrupt calling convention.** The entry stub is assembly that
  saves the frame and calls a deox function with C's
  representation (§9's callbacks already require that representation).
  That stub is now written in deox: `extern "interrupt" fn f() asm
  { ... }` is a whole function in assembly that the CPU enters, and the
  boot test below has no assembly file; its kernels start, and take
  timer interrupts, through functions written that way (docs/asm.md,
  "A whole function in assembly", #963). The compiler still saves
  nothing for it: the entry's template pushes and pops what it must.

## How it would be built

In order, each step shipping on its own:

1. **Split the runtime** into core and hosted with no change in
   behaviour: the hosted build includes both and every test passes. This
   is the bulk of the work, and it is worth doing even if nothing else
   follows, since the boundary is documented by the include graph.

   *Done,* with step 3. The core is `deox_core.h` and `deox_core.c`:
   the scalar types, the counted header and its borrow checks, the inline half of
   boxes, the bound and overflow checks, strings, builders and lists,
   the keyed hashes that maps and sets are generated over (their keys
   are the core's; the host seeds them), and format specs, with
   integers in every base written by the core itself.
   It includes only `stddef.h`, `stdint.h` and `stdbool.h`; allocation
   and `dx_panic_cstr` are its hooks, which `deox.h` defines as before,
   so a hosted build is the same code. `TestCoreIsFreestanding` compiles
   it alone with `-ffreestanding -nostdinc` under gcc and clang, and
   clang for bare x86-64 and arm64, and allows no undefined symbol but
   the hooks and what the compiler calls itself (`memcpy` and the rest;
   128-bit division too, until #2468 held the core to none at `-O0` as
   well as `-O1`). Each build has its architecture's none-target
   machine flags, and clang for arm64 Linux with `-moutline-atomics`
   checks on any machine that `-mno-outline-atomics` keeps libgcc's
   helpers out (#1930). Left out of the core at first: floats, formatted
   and parsed by the C library, and what is per task, the cycle
   collector's roots, the pad stack and the panic path, and `print`.
   Step 3 gave each a freestanding form in `deox_free.c` and
   `deox_float.c`, where the one context a freestanding build has
   stands in for the task, while the hosted half keeps its own; the
   collector itself is the core's, over the roots each half gives it.
2. **The `none` target** in the checker (§8.5's system list, the hosted
   packages' `@build`, the refusals above) and in the driver (flags,
   object output). Test: `deox check -target none/amd64` over the
   standard library sorts its packages into the ones that build and the
   ones that are refused, with nothing in between.

   *Done,* the driver's half with step 3. `none` is a system: files
   and `@build` select for it, `spawn`, channels made, sends, receives and `select` are
   refused, and twenty-five standard packages are the system's, or bind
   a C library (OpenSSL's, for pkey and what is built on it), and have
   no file for it (context, ecdh, ecdsa, flag, http, http2, https, log,
   net, os, pkey, process, pty, rand, rsa, runtime, sql,
   sqlite, sync, task, term, tls, websocket, wss, x509; `task` came
   later, with its scopes in #60; `sync` has had one file for it, its
   Frozen, since #608 step 12, part 9). Others had a corner that asks the
   system, now in a file of its own: time's clock and local zone, the random half of
   bcrypt, bigint, ed25519, x25519, random and password, argon2's lanes as tasks, the disk half of
   archive, tar and zip. `TestStdSortsForNone` holds the sort for both
   architectures. The target's flags (`target.FreestandingFlags`:
   `-ffreestanding -fno-builtin -nostdlib`, frame pointers, no stack
   protector, and `-mno-red-zone` on x86-64) are the driver's, which
   step 3 completed: `deox build -target none/...` writes the object.
   What is checked and not refused: a call of a builtin that only the
   hosted runtime defined then, the C library's `math` and a float's
   text. Step 3 gave the freestanding runtime a float's text and the
   exact half of `math`, and leaves the rest of `math` undefined in the
   object, for the host.
3. **The hooks and panic path.** Test: a C harness under `-ffreestanding
   -nostdlib`, linked statically against a freestanding object, run
   with `qemu-x86_64` user mode or as a static ELF. It exercises
   strings, maps, JSON and a deliberate overflow, and checks the
   message that reaches `dx_host_panic`.

   *Done.* `deox build -target none/amd64 -o prog.o` (or `none/arm64`)
   compiles the program and the freestanding runtime (`deox_free.h`,
   `deox_free.c`, over the core) with the target's flags and only the
   compiler's own headers, and joins them into one relocatable object
   that defines `dx_start` and leaves undefined only the five hooks.
   The runtime has the pad stack and the panic path (every frame's
   cleanup, then `dx_host_panic`), allocation over the hooks (each
   block carries its size, for the host's free), the cycle collector on
   one buffer of roots, `print`, weak `memcpy` and the rest, the exact
   half of `math` (sqrt, the roundings, fabs, fmin, fmax, fmod, fma), and
   floats to text and back (`deox_float.c`) as glibc's printf and
   strtod do them: the exact decimal expansion of a double, rounded half
   to even for `%e`, `%f` and `%g`, and decimal or hexadecimal text read
   to the nearest double, on big numbers rather than by any shortcut.
   `TestFreestanding` links the object with a host that has no C
   library either (`cmd/deox/testdata/freestanding/host.c`: system
   calls by hand and a bump allocator) into a static executable and
   runs it, natively and for arm64 under qemu: strings, a map, a list,
   JSON read and written, the destructor a panic runs, and the
   overflow's message at the host. `TestFreestandingMath` compares the
   runtime's own math, and its floats written and read, with the C
   library's, character for character and bit for bit, over random
   doubles of every kind at every precision and random text of every
   length.

   `math`'s other functions,
   sin, exp, log, pow and the rest, are the host's: the object leaves
   them undefined, for a C math library or the host's own. Vector
   registers are used for floats as the ABI says; a kernel that does
   not save them adds `-mgeneral-regs-only` through `$DEOX_CFLAGS`,
   and the runtime then leaves out its floats' text and math
   (`DX_GENERAL_REGS_ONLY`, docs/simd.md step 6; held on the host's
   architecture by `TestFreestanding`, and on arm64 under qemu by
   `TestFreestandingQemuUser`).
4. **Volatile, atomics with orders, `@packed`/`@align`, `@section`,
   `@export`.** Each with a checker test and a backend test that reads
   the generated C or IR.

   *Done.* `volatile` and `atomic` are standard packages that build
   everywhere, `none` and `wasi` included. `volatile.read(p)` and
   `volatile.write(p, v)` take a `*T` or `*mut T` of a number of at
   most 64 bits; `atomic.load`, `store`, `swap`, `compare_swap` and
   `fetch_add` take one of an integer, with an `atomic.Order`, and
   `atomic.fence(order)` takes the order alone. Every call but a
   fence's is in `unsafe`. Both backends open-code each call (no C
   instance is called): C's `*(volatile T *)p` and `__atomic_*`
   builtins, and LLVM's `load volatile`, `load atomic`, `atomicrmw`,
   `cmpxchg` and `fence`, each with the order written at the call. The
   checker asks that the order be a variant written there, since it
   decides the instruction, and one the operation can have: a load
   that releases, a store that acquires and a Relaxed fence are
   refused with the order to write instead; `compare_swap`'s failure
   order is its success order less the release. An atomic's pointee
   is an integer; a float, a 128-bit number or a type parameter is
   refused. `fetch_add` wraps, as the instruction does.
   `sync.AtomicInt` is built on them: its cell's integer is reached by
   one builtin, and `load`, `store`, `add` and `compare_swap` are
   deox over `atomic` with `SeqCst`, as before. `&x` passed to a
   generic raw pointer parameter now infers its type, and a `*mut T`
   is taken where a `*T` is asked. `ffi.ptr_at[T](addr)` and
   `ffi.address(p)` go between an address and a pointer, for a
   register's address from a datasheet or memory a boot loader hands
   over; both are called in `unsafe` (SPEC §11.19, #2269).

   `@c @packed` places every field at the next byte and the struct at
   any; `@c @align(n)` raises a struct's alignment (and is refused
   below the natural one, which only `@packed` lowers); both together
   give a packed struct an alignment. A field of a packed struct is a
   number, a bool, a raw pointer, or something of alignment 1 (a
   packed struct, an array of bytes), and `&s.f` of a wider one is
   refused: the pointer would be misaligned. An assignment to one goes
   through a pointer of alignment 1, a typedef being where C lets an
   attribute lower one. `@align(n)` on a package-level value, a power
   of two up to 64 KiB, aligns it. `@section("name")` puts a function
   or a package-level value in that section, kept even when nothing
   in the program uses it; `@export("name")` gives a top-level
   function, with C's representation throughout as a callback has, or
   a package-level value, a C symbol of that name: the function is a
   wrapper that runs the generated one as a callback runs, and the
   value is defined under the name. A placed or exported value is in
   the object with its value, which must be a constant: the host may
   read it before `dx_start`. The names the runtime uses (`dx...`,
   `main`) are refused, and so is one name exported twice. Under the
   LLVM backend a function that reaches into a packed struct, or is
   placed or exported, stays in the C unit, whose compiler knows
   which accesses are misaligned; the IR lays the structs out as C
   does, which the C unit asserts. `deox bind` now writes a C struct
   that C lays out byte by byte (`__attribute__((packed))`, `#pragma
   pack(1)`) as `@c @packed`, where its fields allow it, and leaves
   the rest opaque as before. The freestanding runtime had no
   `dx_foreign_call` or `dx_callback_call`, so a freestanding program
   could not call C; on its one stack both are now plain calls.

   `internal/checker/testdata/err/memops.dx` and `layout.dx` hold the
   refusals; `testdata/ok/memops.dx` and `layout.dx` run under both
   backends and print the same. `TestMemOpsCode` reads the C and the IR
   for each operation and order, and builds the IR for x86-64 and
   arm64 at `-O2`, where two volatile stores to one place stay two
   stores and two loads two loads. `TestLayoutCode` reads the
   attributes in the C, the aligned typedef behind an assignment to a
   packed field, and the LLVM backend's layout assertions.
   `TestBindPacked` holds `deox bind`'s choices.
5. **A boot test**: a multiboot2 kernel for x86-64 under
   `qemu-system-x86_64` and an arm64 `virt` one, with a few hundred lines
   of assembly and C for entry, a bump allocator, a serial port written
   through `volatile.write`, and deox code that parses a
   compressed initrd with `zstd` and prints its listing. If that boots
   and a panic in it reaches the serial port with its message, the
   design holds.

   *Done; the design holds.* `TestBoot` (`cmd/deox/boot_test.go`,
   `cmd/deox/testdata/freestanding/boot`) boots both. The x86-64
   kernel carries a multiboot2 header for GRUB and a multiboot one,
   which is what qemu's `-kernel` loads (and only as a 32-bit ELF, so
   the 64-bit link is copied into one); its 32-bit entry identity-maps
   the first GiB and enters long mode. The arm64 one starts at EL1 on
   `virt` and calls the deox half's `mmu_on`, which turns the MMU
   on with inline assembly (docs/asm.md), without which RAM is device
   memory and an unaligned access faults. That is the architecture's
   rule, and `TestBootWithoutMMU` holds it only on an emulator that
   models it. It asks the emulator first, by what it does: a probe's
   8-byte load from RAM not aligned to 8, with the MMU off. Where that
   faults, the kernel with the MMU left off must take the alignment
   fault too (its first access of 16 bytes at an address aligned to 8),
   on both backends; where it runs on and exits, the test asks no more
   and logs the qemu it saw. qemu 11.1.4 models the rule; Ubuntu
   24.04's qemu 8.2.2, which CI runs, does not, so CI holds the probe
   alone (#2374). No release between them was tried. Both map
   memory over tables the deox half declares with `@align(4096)
   @export`, and the
   deox half drives the serial port: arm64's PL011 through
   `volatile.read` and `volatile.write` at its address from
   `ffi.ptr_at`, x86-64's 16550 through `in` and `out` in inline
   assembly, since port I/O is what no load or store reaches. Its `uart_init` is `@section(".text.boot")`, and the test
   reads the linked kernel for it there, for the tables on a page, and
   for the exported symbols. The host is under a hundred lines of C:
   the hooks over a bump allocator, the initrd found where the boot
   loader put it (multiboot's first module; on arm64, qemu's generic
   loader at a fixed address), and an exit from qemu with a status
   (`isa-debug-exit`, semihosting). The deox half decompresses the
   initrd, a tar archive made by the test and compressed by
   `compress/zstd` itself, prints its listing and a count of the bytes
   sent that an atomic kept, then overflows a u8: `panic: integer
   overflow in +` reaches the serial port, and qemu ends with the
   host's status for a panic. Each kernel boots and ends in a second
   or two under TCG, by hand; the test bounds each run at two minutes
   (boot_test.go) and measures no time.

## WebAssembly

WebAssembly is the other target this split opens, with WASI as the
host. The C backend's output is C, which clang compiles for
`wasm32-wasi`; what does not carry over is the runtime, and the same
core/hosted split decides which part needs replacing.

What stands in the way, hardest first:

- **Tasks.** The context switch is assembly for x86-64 and arm64, and
  WebAssembly has no access to its own stack, so a task cannot be
  switched to by any code written in it. There are three ways round
  that: Binaryen's Asyncify, which rewrites functions to unwind and
  rewind and works everywhere today at a cost in size and speed; the
  stack-switching proposal (JSPI in browsers), the clean answer once it
  is everywhere; or no tasks, as in a freestanding build. The first
  version is the third.
- **Threads.** wasi-threads and Web Workers exist, but unevenly between
  runtimes. The first version runs on one thread, and `sync`'s types
  need no atomics there.
- **I/O.** No epoll and no kqueue. WASI preview 1 has files, clocks,
  randomness and `poll_oneoff`; sockets need preview 2. In a browser,
  everything is an import from JavaScript, declared as a foreign
  function whose import module and name an attribute gives.
- **The size type.** C's `size_t` is 32 bits on `wasm32`, which would be
  the first 32-bit target: wherever the checker, the backends or the
  library take a length to be 64 bits shows up there. (A length was a
  `size` when this was written; it is an `int` since #608.) `wasm64`
  (memory64) avoids the question, in fewer runtimes.
- **The LLVM backend.** Its IR assumes the System V conventions of
  x86-64 and arm64. WebAssembly is the C backend's alone at first.
- **Traces.** A panic still runs the destructors on the pad stack, but
  the trace is read by the C unwinder, which is not there: a panic
  reports its message without one.

One thing gets better: linear memory has no guard pages, so an overflow
silently writes over whatever lies below the stack. The prologue check
turns that into a panic on a task's stack, which is linear memory
beside the heap, a frame over half the margin split and checked whole
before it exists (#2358). The main stack is the first thing in linear
memory, with no limit to check: a frame past its bottom wraps below
address 0, and the engine traps on the access before anything else is
written.

As a target, `wasm32-wasi` is a host of the hooks above: allocation on
the module's own heap, `dx_host_write` on `fd_write`, `dx_host_panic` on
`proc_exit` after the message. The packages that are only computation
(`json`, `regex`, `zstd`, the hashes and ciphers) work as soon as the
core does; `os`'s files and `time` follow WASI; `net`'s sockets,
`process`, `pty` and `term` come last in WASI and never in a browser.

The steps, after the first three of the freestanding build:

1. **`wasm32-wasi` with no tasks.** The core, the hooks over WASI, the
   driver's flags for clang's wasm target and a wasi-libc sysroot. Test:
   the standard library's computation packages run their tests under
   wasmtime.

   *Done.* The target is `wasi/wasm32`. It is built on the freestanding
   runtime, so the checker treats it as `none` (no tasks, no channels,
   the system's packages have no file), and on a host of its own,
   `runtime/deox_wasi.c`: the five hooks over wasi-libc, hash keys from
   WASI's entropy, the stack's limit from wasm-ld's `__stack_low`, and
   `main`. `deox build -target wasi/wasm32` writes a `.wasm` module
   (`internal/wasmbuild`: clang for `wasm32-wasip1`, `$DEOX_WASM_CLANG`
   when a sysroot wants another than the LLVM backend's, against the
   sysroot of `-sysroot`, `$WASI_SYSROOT`, a system's wasi-libc package
   or the wasi-sdk), with an 8 MiB stack below the data. `deox test -target
   wasi/wasm32` runs each test in a wasmtime of its own (`$DEOX_WASMTIME`
   else wasmtime): over the standard library, at that step, 42 packages
   run 371 tests and pass, 25 are the system's and have no file
   there, and 15 build
   but have tests that need what WebAssembly has not been given yet (a
   file, a task, a random key), which are skipped and say so.
   `TestWasm` and `TestWasmTests` hold it.

   The size question was answered by not asking it: a length stays 64
   bits on wasm32, wider than C's `size_t` (it was a `size` then, a
   `uint64_t`, and is an `int` since #608), so a program
   means the same there as everywhere, and pointers are 32 bits
   (`target.PointerBits`, `SizeBits`). Calling C is refused for now,
   since ffi's C types are the 64-bit systems'. The LLVM backend was
   not used then; it builds for wasm32 since docs/microcontrollers.md,
   step 1. A recursion that exhausts the engine's own call stack ends in
   wasmtime's trap for it, which is safe; the shadow stack in linear
   memory is what the prologue check guards. SPEC §6.1 states it: the
   engine's stack is its own setting, which a program cannot read
   (wasmtime's `-W max-wasm-stack`, 512 KiB by default), and a
   recursion's frames are much of them WebAssembly locals, so under
   wasmtime that stack runs out first, on both backends, and no
   cleanup runs (#2254).
   `TestWasiStackEngine` holds it on both backends.
2. **Files, clocks and randomness** through WASI, so that `os` and
   `time` build there. Test: the examples that only read and write
   files (`gz`, `tar`, `csv`, `diff`, `md`) run unchanged.

   *Done.* `os`, `flag`, `log`, `rand`, `time`'s clock and zones, and
   the halves of `archive`, `tar`, `zip`, `bcrypt`, `bigint`,
   `ed25519`, `x25519`, `random` and `password` that use them build for
   wasi; `time`'s timers, which are tasks, are `timers.dx` and stay
   hosted. The builtins' declarations are `runtime/deox_sys.h`, shared
   by both runtimes; `deox_wasi.c` defines them over wasi-libc, most of
   them the hosted runtime's own code copied by name, reading, writing
   and sleeping as plain blocking calls, and what WASI has no notion of
   answered as it is: no permissions, so chmod changes nothing and
   `os.mode_kept` is 0 there; owners, locks, FIFOs, signals and other
   processes say ENOTSUP or ENOSYS; a standard stream is the stream,
   since there is no dup. WASI's errno numbers are its own, and the
   tests that wrote POSIX's (22, 17) now ask the target.
   `TestWasmExamples` runs the selftests of diff, md, csv and gz under
   wasmtime and natively and compares them, and tar's archive made under
   WASI extracts to its tree; tar's own selftest sets permissions and
   an absolute link, which WASI's sandbox refuses, and is left to the
   systems that have them. `TestWasmSystem` checks the arguments, the
   environment, the clock, sleeping, randomness and the exit status.
   `deox test -target wasi/wasm32 std/...` gives each test the package's
   directory as `.` and a fresh `/tmp`: at that step, 58 packages pass
   527 tests,
   the system's 21 have no file, and three (ffi, which calls C, and
   json and regex, whose tests use tasks) are skipped, saying so. The
   tests of what WASI does not keep (owners, modes, directory times,
   absolute links) moved to files for the systems that keep them.
3. **Tasks through Asyncify**, single-threaded: the scheduler keeps its
   queue and parks where the hosted one would, and Asyncify does the
   switch. Test: `wordcount` and `pipe` under wasmtime, and the price in
   code size and time measured against step 1.

   *Done.* `runtime/deox_tasks.c` is a scheduler on one thread: a task
   is a 256 KiB stack of its own in linear memory, the hosted default,
   and a 64 KiB buffer for Asyncify (`DX_WASM_STACK` and
   `DX_WASM_FRAMES` in `deox_tasks.c`), binaryen's pass that lets a
   function return with its frame saved and be called again to go on.
   Parking unwinds the task's frames to the scheduler, which Asyncify
   leaves alone; running it again rewinds them. The park is an import,
   `dx.park`, that a module of four instructions (`deox_park.wat`)
   provides once `wasm-merge` has joined it to the program: called, it
   starts the unwind; called again by the rewind, as Asyncify calls an
   import that unwound, it stops it. The stack pointer, a global the
   unwind does not save, the chain of cleanups and the stack's limit
   are switched with the task. Channels, select and wait groups are the
   hosted runtime's own code, copied, with locks that are nothing on one
   thread; the mutex is a queue; a sleeper waits on a deadline list and
   the scheduler sleeps the thread until the first. A call that would
   block in a hosted build (opening, reading, writing) lets the other
   tasks run first, as a hosted one hands its processor on: a task that
   loops on reads would otherwise starve the one that writes
   (`TestWasmReadsLetWritersRun`, under wasmtime). When every
   task waits and none sleeps, the program panics with a deadlock where
   a hosted one would wait for ever: nothing outside can wake one here.
   The build links a program first without the scheduler; only one that
   has tasks needs binaryen, and goes through `wasm-opt --asyncify`,
   `wasm-merge` and `wasm-opt -O2`.

   `pipe`'s selftest prints under wasmtime what it prints natively, and
   `wordcount` counts the same files, in the order its tasks finish. The
   price, measured once as the step landed, for `pipe` without the
   names: 105.6 KB of module without
   Asyncify, which cannot run, against 157.8 KB with it, half again,
   since what can reach a park includes every indirect call. In time,
   `pipe -limit 300000` takes 0.3 s under wasmtime and 1.5 s natively:
   it is handoffs between stages, which one thread does without waking
   another, and a program that computes in parallel would go the other
   way, as WebAssembly here has one thread. Over the standard library,
   at that step, 62 packages pass 561 tests under wasmtime, the 19
   that are sockets,
   processes, terminals and OpenSSL have no file there, and ffi, which
   calls C, is skipped. `TestWasmTasks` holds it; the `wasi` job runs
   the standard library's tests there and pins no count.
4. **A browser host**: imports for output and fetch, and a page that
   runs a program. Stack switching replaces Asyncify wherever it is
   available.

   *Done, but for the last sentence.* `runtime/deox_host.js` is WASI
   preview 1 in JavaScript, for a page or node: files in a tree in
   memory under `/`, which the page may fill (`files`) and gets back
   when the program ends; standard output and error to callbacks,
   decoded as UTF-8 across writes; the clocks, `crypto` for randomness,
   arguments and environment from the page; ENOSYS for anything else a
   module imports. `std/web` (`os == "wasi"`) is the page's fetch:
   `get`, `post` and `request`, a status and a whole body, an
   `io.Error` for what the page refuses. A sleep with nothing else to
   run (`poll_oneoff`) and a fetch suspend the module through
   JavaScript Promise Integration (`WebAssembly.Suspending`, `_start`
   wrapped in `WebAssembly.promising`), so the page goes on meanwhile;
   without JSPI a sleep spun and a fetch failed then. (Since then
   JSPI is
   gone: in a page the scheduler's idle is the event loop, a fetch
   parks its task alone, and a program that sleeps gets the scheduler
   from `deox web` even without tasks, whether or not the browser
   has JSPI:
   docs/web-event-loop.md.) A module imports
   `deox_web` only when its program fetches, so the others still run
   under wasmtime. (Since #1116 a fetch is std/web's `extern "js"`
   module, imported only by a program that fetches, and `deox_web` is
   gone.) `deox web PATH` writes `app.wasm`, the host and an
   `index.html` that runs the program with `?arg=` for arguments.
   `TestWeb` runs `diff`'s selftest under node, where it prints what it
   prints under wasmtime, and a program that sleeps in tasks, reads and
   writes the page's files and fetches from a server; the same in
   Chrome, by hand, then (`TestWebBrowser` now loads `examples/web` in
   a headless Chromium in CI). `pipe`, `md` and `tar` print the same
   as well, tar
   but for the size of one compressed archive, which carries the
   owner's ids.

   Tasks still switch through Asyncify. JSPI can carry them too: a task
   would be an export wrapped in `promising`, and a park an import that
   waits on a promise the scheduler resolves, with no instrumentation
   and no binaryen; but that switches through JavaScript on every park,
   and only where JSPI is (not wasmtime), so it would be a second
   scheduler beside the first. Left until one is wanted.

## Contexts: what follows a stack (#1057)

Status: built (#1057). Every step of "How it would be built" below is
done: the runtime's operation, std's declaration, the tests of a
compiled second context and of a panic's cleanups with two contexts,
two compiled contexts switched by a timer's interrupt ("Preemption",
below), a secret's scrub across a switch ("The scrub's mark"), the
floating-point registers in an entry (docs/asm.md), and these docs, on
the Cortex-M33 and riscv32 boards. What followed is #1455, closed: the
ready-made switch for those two is std/runtime/switch (below, "A
ready-made switch", #1528), and a package-level `let` is frozen when it
is initialised, so contexts that copy one move no count (#1575, #1580;
"Values two contexts both hold", below). Preemption on the 64-bit boot
kernels (amd64, arm64, riscv64) was set aside by the user on
2026-12-13: their entries exist, and none switches two compiled
contexts.

docs/asm.md's "A whole function in assembly" (#963) lets a program
switch stacks: a context switch is an `extern "c"` function written in
assembly, an interrupt entry an `extern "interrupt"` one, and its tests
switch two contexts by a call (asmswitch.dx: `TestAsmFuncSwitch` on the
host's architecture, its `linux/386` and `linux/arm` builds, and the
M33 in `TestCortexMBlink`), and by a timer's interrupt on three boards,
qemu's mps2-an505 and micro:bit and riscv32's virt machine (irqswitch,
`TestCortexMBlink` and `TestRV32VirtBlink`). In every one of those
tests the second context is itself
written in assembly. This section is about why, and about what a
kernel's tasks, compiled deox code on stacks of their own, need from
the runtime.

### What went wrong

cmd/deox/testdata/freestanding/switch.dx has a second context that is
compiled deox code, on an array of the program's. It ran in
`TestFreestanding`, whose host leaves `dx_stack_limit` at 0, which
turns the prologue's check off. Built as firmware for a board, whose
host sets the limit to the bottom of the board's stack, it stopped at
its first switch with "stack overflow": the second context's stack
pointer is in the array, below the limit, and the check is right to
refuse what it is told is the stack. With step 1 it switches the
runtime's words with its registers and runs on the boards
(`TestCortexMBlink`, `TestRV32VirtBlink`).

"Stacks", above, already says whose job this is: the limit is "a
per-CPU variable the host sets when it switches stacks". With #963 the
code that switches is the program's own, in deox, and it has no way to
name the variable.

### What a stack carries, in the freestanding runtime

Three words of internal/cgen/runtime/deox_free.c belong to the stack
that is running, and a switch that leaves one of them behind is wrong
in a different way for each:

- **`dx_stack_limit`**, the bound of the prologue's check. Left
  behind: a false "stack overflow", or, worse, a real overflow of the
  new stack that is checked against the old one's bound and not seen.
- **`dx_pads`**, the innermost frame's cleanup: the chain a panic
  walks to run every frame's cleanup (SPEC §2.8). A frame with
  something to clean up pushes itself on entry and pops on exit. Two
  contexts that share the chain push and pop in each other's middle: a
  frame's pop takes off the other context's frame, and a panic in one
  context runs the other's cleanups, on frames that are still live.
  The WebAssembly build's tasks save it at each switch
  (deox_tasks.c), for this reason.
- **`dx_scrub_low`**, how far down the stack a secret has been, which
  the scrub at a function's end wipes to (docs/secrets.md). Left
  behind: a scrub that wipes from one stack's address into another's,
  or not far enough.

A program that switches only where it calls a switch could keep one
list of the cycle collector's roots, and one of the cells a release is
freeing, for all its contexts. One whose switch an interrupt makes
cannot: below, "Preemption".

### The experiment

A copy of switch.dx whose `arm` switch also saves `dx_stack_limit`
into the context it leaves and loads the one of the context it enters
(five instructions, the symbol written as text in the template), and
whose main stores the bottom of the second stack in the second
context before the first switch. Built as firmware for the Cortex-M33
and run on qemu's machine for it, under both backends, it prints what
it prints under the test host: a thousand switches each way, the sums
right. So the mechanism is there. What is missing is a way to say it
that the checker can hold, and the other two words: the program of
the experiment keeps no frame with a cleanup across a switch and
holds no secret, so it did not show their absence.

Two more programs do, each the same copy with one thing added, run
the same way under both backends. They are not in the tree: they are
what steps 2 and 4 below turn into tests.

- **The cleanups.** main and the second context each hold a value
  whose destructor prints; main switches to the other, which takes its
  value and switches back; main then overflows a `u8`. Before step 2
  the panic printed the other context's cleanup first, then main's: it
  ran the cleanup of a frame that is live on the other stack. Right is
  main's alone.
- **The scrub's mark.** main calls a function that holds a secret,
  which goes 18 KiB down through nine frames that each hold one, leaves
  a pattern of 32 words in a dead frame at the bottom, and switches to
  the other context and back before it returns; main then counts the
  pattern's words under it. With a second context that only switches
  back, none is left. With one that first calls a function holding a
  secret, all 32 are: that function's leave gives back the lower of
  two marks, the second stack's is the lower, and main's wipe, finding
  a mark that is not on its stack, falls back to 16 KiB and stops
  short. Frames that held secrets lie in what it did not reach, so in
  a program with real secrets there it is a leak, of up to 32 words in
  this one.

### The design

The runtime gives the three words one name and one operation, and std
declares them, so that deox code calls the operation and an interrupt
entry names it by `sym`.

```
// std/runtime, in a file built for os == "none"

/// What the runtime keeps for the stack that is running: the bound
/// its functions check their stack against, the cleanups a panic would
/// run, and how far down a secret has been.
@c pub struct Context {
    limit: u64
    pads: u64
    scrub: u64
}

/// A context for a stack whose lowest address is low: nothing to
/// clean up, no secret yet.
pub fn context(low: int) -> Context

/// Saves the running context's words into save and makes load's the
/// running ones. Called just before or just after the registers are
/// switched, with interrupts masked where an interrupt could switch.
pub extern "c" fn dx_context_switch(save: *mut Context, load: *Context)
```

As built (std/runtime/context_none.dx, deox_free.c), `low` is an
address as `ffi.address` gives one, and the operation's deox name is
its C symbol: an `extern "c"` declaration's name is the symbol it
calls, and a bare `context_switch` would take that name from every C
file of a kernel it links with. The runtime's `dx_` is its namespace.

- **A function of the runtime and not three symbols.** `sym` names a
  function declared `extern "c"`, which this is, so an entry written
  in assembly calls it between saving the registers and loading the
  others, and compiled code calls it as any function. The words stay
  the runtime's: it may add a fourth without a program changing. The
  fields are `u64` on every target, the C struct's too: deox has no
  integer of a pointer's width on the 32-bit `none` targets
  (`ffi.c_uintptr_t` is 64 bits there), and one layout keeps the
  declaration and the runtime in step.
- **It does not switch the registers.** The convention's registers,
  the stack pointer among them, are the program's assembly, as in
  #963: what a context holds of them differs between a cooperative
  switch, a preemptive one and an entry that returns to user mode, and
  std does not choose. A ready-made switch per architecture could come
  later, on top of this.
- **Only for freestanding builds.** A hosted program's stacks are its
  tasks', which the scheduler switches; the file is built for `none`
  alone, and `runtime.dx_context_switch` in a hosted program is an
  undefined name.
- **Unsafe to call.** Loading a context whose stack is not the one
  about to run makes every check after it wrong. It is an `extern "c"`
  function, so the call is in `unsafe` already.

With it, a kernel's task is its registers and a `runtime.Context`, and
the tests' second contexts can be compiled code.

### Preemption

A switch that an interrupt makes can come between any two instructions
of the context it interrupts, the runtime's own included. Step 3 gives
each context what it may be in the middle of, and keeps the rest out
of its way:

- **Per context, in `Context`: the collector's roots and a release's
  list of cells.** A box released with a count left is pushed on the
  roots, and a cell freed while another is being freed is listed, in
  a few instructions each; the other context, switched to in the
  middle, pushes and lists on its own. Each context's are made when
  `runtime.stack_context` makes its `Context`, so that the switch, an
  interrupt entry's, allocates nothing (one made by `context` gets them
  at its first switch instead), and its `Context` keeps them. A
  `Context` is five words: the count of its words, the three above,
  and these.
- **Masked: a cycle collection and a panic.** A collection's working
  list is one for the program, and its drops run code: on the cores
  whose interrupts the runtime knows how to mask, the Cortex-Ms
  (`none/arm`, by PRIMASK) and the 32-bit RISC-V ones (`none/riscv32`,
  by mstatus.MIE), it runs with them masked. Preemption is supported
  on those two alone for now: on the 64-bit `none` targets the runtime
  masks nothing and has no critical section of its own (deox_free.c
  defines the mask for `riscv32` and `arm` alone), and a kernel there
  that switches from an interrupt masks around these itself; no test
  preempts a 64-bit `none` program.
  With interrupts masked, a collection's drops, a panic's cleanups and
  the host's `dx_host_panic` run: none of them may wait for an
  interrupt. A panic masks them from its
  start and never unmasks them: the program ends in the host's
  `dx_host_panic`, and the other context does not run, nor panic,
  meanwhile (held by panicmask on the M33, in `TestCortexMBlink`, and
  on riscv32's virt, in `TestRV32VirtPanicMask`). Its message
  is written into a buffer of the runtime's before the mask (a failed
  check's, an assertion's): one interrupted
  there may be garbled by the other context's, which is a message and
  not a memory fault; no test makes it happen.
- **The host's: its allocator.** `dx_host_alloc`, `dx_host_free` and
  `dx_host_realloc` may be called from two contexts at once in a
  program whose stacks an interrupt switches, and must be safe for it;
  the board hosts take the runtime's critical section
  (`dx_host_critical_enter`) around their bump allocator.
- **The counters.** The count of live boxes is updated with atomics,
  which on these cores are the critical section already.
- **Not inside a drop, nor a panic's cleanup.** A switch made from a
  drop, or from a cleanup a panic runs, leaves the release or the
  unwinding half done in the context it leaves; a preemptive one
  cannot happen there, since a panic masks interrupts, and a program
  that switches cooperatively does not do it there.
- **Values two contexts both hold.** A box's count is plain, not
  atomic, unless the value crossed a task, which a freestanding
  program has none of: two contexts that both hold one and both drop
  handles to it can lose a count, which no test shows. A package-level
  `let` is the
  exception: what it holds is frozen when it is initialised, before
  any second context runs, so contexts copying one never move its
  count (#1575; `testdata/freestanding/sharedglobal`, on the M33 and
  riscv32, both backends). Otherwise each context's values are its
  own, as in the tests; what two contexts share they share through
  `unsafe` and the `atomic` package, which stays the programmer's.
- **The stack's bounds.** `runtime.stack_context(low, size)` makes a
  stack's `Context` and refuses one at 0, one not 16-aligned, and one
  no larger than the runtime's margin (`runtime.stack_margin()`); what
  it cannot check is that the stack that runs is that one.
  `TestFreestanding` holds the refusals on the host's architecture, and
  `TestFreestandingQemuUser` under qemu on arm64, riscv64, the
  Cortex-M4 and rv32imac.
  `runtime.context(low)` checks nothing, for a context only saved
  into.
- **A `Context` of another layout** is refused at the switch with a
  panic that says its count of words, not read past. It is a check of
  the layout and nothing more: a stale copy, or five words forged
  through `unsafe`, pass it.
- **One `Context` per context, kept for as long as it runs.** A
  context's roots and cell list are made the first time it is switched
  to, and its `Context` names them from then on: a copy of it made
  after that shares them, and two contexts switched with copies of one
  `Context` share one list, the state step 3 exists to keep apart (a
  mutation of the test faulted; it is not in the tree). And a context
  that is given up keeps
  them: its block, its roots and any cycles on them are never freed nor
  collected, as nothing collects them but that context; no test gives
  one up.

The entry that calls `runtime.dx_context_switch` saves the interrupted
context's registers first, those a function may change included (a
Cortex-M's core has pushed r0 to r3, r12 and lr; an rv32's entry saves
ra, t0 to t6 and a0 to a7 itself), and calls with the stack aligned as
the convention asks: 8 bytes on a Cortex-M, where the core's frame
leaves it so and nine pushed words would not, 16 on RISC-V
(docs/asm.md, "Calling compiled code from an entry").

The test, cmd/deox/testdata/freestanding/irqswitchdx, has two contexts
of compiled code, each pushing roots (two boxes that hold each other,
which only the collector frees) and releasing chains of cells, and
checking every answer, switched by a timer's interrupt 600 times. The
entry records where it interrupted and moves its next interrupt a tick
further each time, under qemu's -icount with sleep=off, so that the
places are the same on every run of one build and step across the
code. A run's places are one sample, which a change of the program's
layout moves (#2060), so the test runs the program three times, its
timer a tick later each time, and judges the union of their places:
on the M33 and on riscv32's virt machine (a build for the ESP32-C3,
rv32imc, on qemu's virt board: `TestRV32VirtBlink`; no C3, C6 or H2
chip has run it), under both backends, 28 to
42 distinct places of `dx_cbox_release`, where the push is, and more
of `dx_cell_release` (`TestCortexMBlink`, `TestRV32VirtBlink`, which
hold each to at least 16). A build that masks interrupts across
`dx_cbox_release` lands them at 4 to 10 places, its edges, and fails.
With one state for both contexts, every one of the four runs fails (a
fault, or a hang); with only the cells shared, all four; with only the
roots, three of four. Those three are runs of mutations made once,
while step 3 was written, and are not in the tree; the test holds the
unmutated program alone.

### Floating-point and vector registers in an entry

The second half of #1057. A function written in assembly is emitted as
written, so an interrupt entry saves what its template saves. Where
the handler is compiled code it may use the floating-point and vector
registers, and the entry saves those the convention lets a function
change: the boot test's three entries do (`fxsave` on amd64, `q0` to
`q7` and `q16` to `q31` on arm64, `ft0` to `ft11` and `fa0` to `fa7`
on riscv64; `TestBoot`'s kernel computes in floats across twenty
timer interrupts, and its handler does too, which is wrong without
them). A switch between
contexts saves the ones a function keeps as well: irqswitchfp's PendSV
on the M33 does (step 5);
riscv32's targets are soft float, with no such registers.

Recommended: this stays the author's, and the compiler adds nothing,
which is what a function written in assembly is. What is owed is the
recipe, written once per architecture in docs/asm.md, with a test that
would fail without it: a handler and two contexts that compute with
floats, checked after many interrupts. The part that is not obvious is
the Cortex-M's lazy saving: the core leaves room for the registers on
exception entry and saves them only if the handler touches one, so a
switch in PendSV must save `s16` to `s31` itself when the word it
returns with says the context had used the unit. The alternative, an
option on the function that has the compiler emit the saving, makes
the compiler write instructions into a function whose point is that it
does not.

### How it would be built

1. **The runtime's operation and std's declaration.** *Done.*
   `dx_context_switch` in deox_free.c, its struct there and not in the
   header (the generated code has std's declaration, of std's type);
   std/runtime/context_none.dx. switch.dx's second context is compiled
   code and calls it around each switch; it runs as firmware on the
   M33 (`TestCortexMBlink`) and on riscv32's virt machine
   (`TestRV32VirtBlink`), under both backends, where it stopped with
   "stack overflow" before; `TestFreestanding` runs it as before. Not on
   the M0+: the micro:bit's 16 KiB of RAM has no room for a second stack
   above the runtime's 8 KiB margin (its board host gives main a 12 KiB
   stack, docs/microcontrollers.md).
2. **The cleanups.** *Done.* switchpads.dx: main and the second context
   each hold a value whose drop prints across a switch, and main
   panics; only main's cleanup runs. On the same boards. With the
   operation not switching `dx_pads`, the board printed the second
   context's cleanup first, as the notes' program did: a mutation run
   once, not in the tree.
3. **Preemption.** *Done.* irqswitchdx: two compiled contexts switched
   by a timer's interrupt, whose entries call
   `runtime.dx_context_switch` by `sym`, on the M33 and riscv32, under
   both backends ("Preemption", above). Not on the M0+, where a second
   compiled context does not fit; irqswitch keeps its assembly worker
   there.
4. **Secrets.** *Done.* switchscrub: a context that holds a `Secret`
   across a switch, on the M33 and riscv32, under both backends.
   main's chain goes nine 2 KiB frames down, past the 16 KiB a wipe
   falls back to, and leaves a pattern about 600 bytes under its
   deepest secret, written from that frame so that it is there
   whatever the compiler makes of the frames, within the slack the
   scrub reaches; main's wipe leaves none of it whether or not the
   worker held a secret. With `dx_scrub_low` left out of
   `runtime.dx_context_switch`, all 32 words were left when the worker
   held one ("The scrub's mark", above): a mutation run once, not in
   the tree.
5. **The float recipe**, per architecture, and its test. *Done.*
   docs/asm.md, "Floating point in an entry": the M33's PendSV keeps
   `s16` to `s31` where the return word says the context used the
   unit; riscv32's targets are soft float, with nothing more to save;
   the boot kernels' entries already save theirs. irqswitchfp: two
   contexts computing in floats, switched by the timer, on the M33
   under both backends, wrong without the saving.
6. **The docs**: this section's status, "Stacks" above, docs/asm.md's
   limits, and the systems persona's "not yet" line. *Done.* The
   persona's line named what was left, #1455, since closed.

### Choices for the user

1. **How a program reaches the runtime's words.** (A, recommended) a
   function of the runtime that std declares, as above. (B) The three
   symbols documented, written as text in a template, as the
   experiment did: nothing to build, nothing the checker holds, and a
   fourth word breaks every program. (C) `extern` values in the
   language, so that `sym` and deox code name a C variable: new
   syntax, for this one use so far.
2. **Where it lives.** (A, recommended) std/runtime, in a file built
   for `none`: `runtime.Context`, `runtime.dx_context_switch`. (B) A
   package of its own, std/runtime/context, if more is expected there
   (a ready-made switch per architecture).
3. **The registers.** (A, recommended) They stay the program's
   assembly. (B) std also offers a cooperative switch per
   architecture now, so that a program writes no assembly for the
   common case; it is #963's test programs moved into std, and six
   architectures to keep right.
4. **Floats in an entry.** (A, recommended) A recipe per architecture
   and a test. (B) An option that has the compiler emit the saving.
5. **The first user.** (A, recommended) The tests above, and nothing
   else. (B) A small cooperative scheduler in the boot test's kernel,
   two tasks printing in turn, as the thing #1057 exists for; larger,
   and it shows whether the pieces are enough.

## A ready-made switch (#1455)

Status: built for the Cortex-M33 and riscv32 (#1455, the second of its
three gaps). std/runtime/switch switches contexts of compiled deox code
round-robin by a timer's interrupt, with no code of the program's in
the interrupt:

```
import "ffi"
import "runtime/switch"

@align(16) let mut stack: [4096]u32 = [4096]u32{}

fn worker() { ... }

fn main() {
    unsafe { discard switch.start(ffi.address(&stack[0]), 4096 * 4, worker) }
    switch.run(1000, 0)
    ...
    switch.stop()
}
```

**What it gives.** Each function says where it may be called from.

| function | does | callable from |
|---|---|---|
| `start(low, size, entry)` | makes a context on a stack of the program's, ready, and returns its number | the program's own context, before `run` or with the timer stopped |
| `release(i)` | gives back the stack of context `i`, whose entry returned: zeroed, and the program's again | the program's own context |
| `ready(i, on)` | makes context `i` ready to run, or not | any context, the timer running or not: one word, stored atomically |
| `current()`, `interrupts()` | the context running, the interrupts taken | any context |
| `trace(at, n)` | records where each interrupt landed, its pc, into `n` words | the program's own context, before `run` |
| `run(ticks, jitter)` | starts the timer: an interrupt every `ticks`, each later by the count's low bits under `jitter` | the program's own context, once the contexts are made |
| `stop()` | stops the timer and the interrupts | any context |

Context 0 is the program's own. A context whose entry returns is ready
no more and never runs again (`TestSwitchReturnAndEmptyMask`, on the
M33 and riscv32's virt). Its stack stays the runtime's, one an
interrupt-time panic zeroes (below), until `release` gives it back,
zeroed; `release` refuses a context whose entry has not returned, and
one released already, whose memory may hold the program's data. The package defines
the entries itself: `PendSV_Handler` and `SysTick_Handler` on the M33,
which the board's
vector table names, and the machine timer's trap on riscv32, which
`run` points `mtvec` at. A program that imports it defines neither.

**The interrupt.** The entry saves the interrupted context's registers
on its stack, the M33's s16 to s31 for code that used the FPU, and calls
`pick`, a deox function of the package that is `@nopanic` and
`@noalloc` and reads only the package's own words. It picks the next
ready context after the running one, in order. An empty mask, or one
with only the running context, keeps the running one
(`TestSwitchReturnAndEmptyMask`): there is no
number out of range to handle, since the package chooses. For another
context, the entry calls `runtime.dx_context_switch` (the stack's
limit, the cleanups, the cell and drop lists, the secret scrub's mark
follow the stack), takes the other's stack pointer, and returns into
it.

**The interrupt's stack.** What the core and the entry save for an
interrupt stays on the interrupted context's stack, since it is that
context's state: 208 bytes on the M33 (the core's frame with the FPU's
registers, and the entry's saves), 128 on riscv32. That is what an
interrupt costs each context's stack, and all it costs: the rest runs
on a stack of the package's own (#2447). `TestSwitchLeafInterrupt`
interrupts a leaf deep in its budget, inside the margin of a context
gone down to under 512 bytes above it, and finds, beyond what the leaf
writes there with no interrupt, 188 bytes written under it on the M33,
the FPU's registers among them (52 when the code it interrupts uses no
float), and 120 on riscv32, both backends, and nothing below them. On the M33 the contexts run in
thread mode on the process stack (PSP) and the interrupt on the main
one (MSP); on riscv32 the entry moves its stack pointer there once the
registers are saved. It calls `pick` there through
`sym(pick.unchecked)`, the entry that does not check its bound: a check
there would hold the interrupt stack's frame to the interrupted
context's limit, another stack's. What vouches for the room instead is
the sum of the frames the compilers report (`TestSwitchIrqSum`, in
every mode a none build is made in, both backends): what runs on the
interrupt stack, `pick`, `runtime.dx_context_switch_irq` and an
interrupt-time panic, is at most 176 bytes on the M33 and 192 on
riscv32 in a release build, 392 and 400 in a `-g` one, and the deepest
an interrupt was seen to write is 40 and 56 (`TestSwitchDeepContext`).

**A panic in the interrupt** does not unwind the context it
interrupted (#2447): the overrun's, and `runtime.dx_context_switch_irq`'s
for a `runtime.Context` of another layout or no memory for a context's
first state, are told to the host at once
(`runtime.dx_panic_interrupt`), as `-DDX_PANIC_NO_CLEANUP` tells it.
The interrupted context's cleanups and drops are its own, on its own
stack, and do not run on the interrupt's; nor does a collection
(`TestSwitchPanicInInterrupt`, a context holding a cleanup that would
print, a secret whose wipe would, and a chain 2,000 links deep). So a
heap-held secret a drop would have wiped is not. The stacks are
zeroed instead, before the host is told: the message is copied to a
buffer of the runtime's, 256 bytes at most (a longer one is told cut
to them), and `dx_panic_interrupt` zeroes every stack in the runtime's
table, the interrupt stack below its own pointer and each other whole,
then the program's own stack, from `_stack_bottom` to `_stack_top`,
when the host's
`dx_host_stack_wipeable` answers true. That answer says the host's
`dx_host_panic` never returns into the program's frames; the board
hosts answer true, and the runtime's own, weak, definition false, for
a host that goes on in the program's stack. The table holds 16 stacks:
`switch.start` registers each context's (`runtime.dx_stack_register`),
`switch.run` the interrupt stack, and `switch.release` takes a stack
out (`runtime.dx_stack_unregister`). Either panics should the table be
full, which `start`'s eight contexts and the interrupt stack never
fill. A slot is published by its top, written after its low and
cleared to empty it, and a slot whose bounds are out of order, a low
of 0 or not below its top, is not zeroed and the message says so
(`TestWipeSlotStoreOrder` reads the order of the stores in the
objects). What stays: the frames above the stack pointer on the stack
the panic runs on, the panicking handler's and what the interrupt's
entry saved there, on the interrupt stack, or on main's when an
interrupt was taken there with no `switch.run`; and a heap-held
secret. A context `release` gave back is never run again, nor one
whose entry returned: `pick` skips them, and `ready` ignores them. The
zeroing is stores in a loop, with no call, inside the chain the build
measures (above). On the M33, before it, the panic cancels the lazy
FP save an interrupt from a context with live FP state leaves pending
(FPCCR.LSPACT cleared), which the host's first FP instruction would
otherwise write into that context's stack after the zeroing, and
zeroes s0 to s31 and FPSCR, which still hold that context's values. `TestSwitchPanicWipe` holds it,
on the M33 and riscv32's virt, both backends: two contexts and main
plant a marker, which a host that scans the stacks finds in each, and
after the panic finds in none; with the hook answering false, main's
stay; a context's stack released, filled with the program's data and
the context made ready again keeps the data whole through the panic;
and each odd slot is skipped, and a long message told cut. As of 31
December 2026 the boot kernels (TestBoot's) register no stack, and
their hosts do not answer the hook: their interrupt-time panic zeroes
none (#2447). A host that goes on after it finds the
runtime's lists let go, as after `-DDX_PANIC_NO_CLEANUP`'s panic, and
its next panic told with no cleanup of the abandoned frames run
(`TestFreestanding`'s irqpanicpads.dx). What the interrupt cut in the
middle is not mended, though: a panic at a call leaves no root's push,
no reference count's update and no block of the allocator half done,
and an interrupt can. A host that goes on after an interrupt's panic
starts its program afresh rather than going on in the interrupted
context. `pick`'s bound, which the build prints, is
7,376 bytes (`TestSwitchPickBound`): an estimate from the source, which
no longer has to fit any margin.

The package's interrupt stack is 2 KiB (`switch.interrupt_stack_bytes`):
its own use within 1 KiB, and 1 KiB for the host's own handlers. On the
M33 those run on the main stack too and may nest over PendSV, which has
the lowest priority; a level costs the core's frame, 32 bytes, 104 with
the FPU, and the handler's own use, and the host budgets its nesting
against the interrupt stack. A program short of RAM, or with deeper
handlers, gives another with `switch.interrupt_stack(low, size)` before
`run`, of 1 KiB at the least; `switch.interrupt_stack_used()` is the
deepest any interrupt wrote, from its paint. Its lowest word is a
canary that every switch checks: gone, the switch panics, naming the
interrupt stack (`TestSwitchCanary`). It catches an overrun that writes
that word; a frame that steps past it, a large local below the stack's
end, writes under it unseen. The stack is given once, before the first
`run`: after it `switch.interrupt_stack` panics, since the M33's main
stack is moved to it when `run` first splits the stacks. The build holds
the package's share (#2447). Every none build compiles each function
into a section of its own, so that every call, a static function's
too, has a relocation. A build whose objects define `pick`'s unchecked
entry reads how deep the interrupt runs on its stack, from the frames
its compiler reported (`-fstack-usage`, and on clang the object's own
`.stack_sizes`, `-fstack-size-section`, for a function the report
leaves out) along the calls its objects make: `pick`'s unchecked entry, `runtime.dx_context_switch_irq` and
`runtime.dx_panic_interrupt`. It says so (`deox: runtime/switch's
interrupt runs at most N bytes deep on its interrupt stack, of the 1024
it keeps for itself, room R`), and refuses a build over that 1 KiB,
naming the chain and each frame on it (`TestSwitchIrqRefused`). Every
mode a none build is made in, release, `-g` and `-fast`, is within it
(`TestSwitchIrqSum`). A cycle among the runtime's own functions counts
once; a recursion of the program's on that chain is refused, its depth
not being in the object. A call through a function pointer held in a
variable is not seen, its relocation naming the variable: the one on
the chain is the panic's walk of held mutexes, which nothing sets on a
none target, and a test holds that nothing does. A host's handlers are not in the program's
objects, and are the host's to budget; the canary reports their overrun
at the next switch (`TestSwitchHostHandlerOverrun`: a host's IRQ0
handler on the M33, filling a local of 2,560 bytes on the 2 KiB stack,
and the next switch's panic). On riscv32 the trap leaves MIE
off and the entry never sets it, so nothing nests on the interrupt
stack, and `mtvec` points at the package's entry while it runs: a
program that wants traps of its own writes its own entry. A fault taken
inside the handler, in `pick` or the runtime's switch, comes into the
same entry with the stack pointer already on the interrupt stack; it
saves the registers there and moves to the stack's top, over the frame
of the handler it interrupted: fatal, as a fault in the handler was
before.

So a tick that lands deep in a context takes none of that context's
room (`TestSwitchDeepContext`, a context under 4 KiB above the margin).
The margin under a checked frame holds what may run below it there: on
a freestanding target the leaf budget, 7,936 bytes, 256 under the
hosted one for the saves above, or the runtime's deepest C chain,
3,552 bytes, with the saves: 8,144 bytes on the M33, of 8,192.

**An interrupt's stack, for a host's own handler.** Two shapes, on
purpose. A handler of compiled deox code, checked as any is, runs on an
interrupt stack with `dx_stack_limit` set to that stack's for the call
and set back after it, so that its prologues' checks are real checks:
the stack needs the margin and the handler's use (the boot kernels'
timer, #2447). `runtime/switch` instead runs `pick` unchecked with the
limit left the context's: the runtime's switch loads the next context's
limit in the middle of the handler, and `pick`'s checked entry would
want its bound, 7,376 bytes, above the margin on the interrupt stack, a
15 KiB stack for some 200 bytes of use. Its room is what the build
measures, below. A host writing a handler in deox takes the first; assembly over
`@nopanic` code whose measured chain it holds takes the second.

The first is the boot kernels' (TestBoot's kernel, #2447). Each
`timer_entry` puts on the interrupted stack only what it needs to
move off it: x0 and x1 on arm64, 16 bytes; t0 to t2 on riscv64, 32;
rax and rcx on amd64, 16, after the CPU's 40. Everything else goes on
the kernel's 16 KiB `irq_stack`. Around `on_timer`, the entry calls
`runtime.dx_interrupt_enter(low)`, which makes the interrupt stack's
lowest address the limit and returns the one it replaced, and then
`runtime.dx_interrupt_leave(limit)`, which puts it back. Between the
two a panic, a failed check's or the stack overflow's, goes to
`dx_panic_interrupt`: the host is told at once and the interrupted
code is not unwound. Its cleanups, drops, cells and held mutexes are
its own, on its own stack, and are left as they are, as for the
switch's panics. TestBoot ticks with main's stack all but used, under
900 bytes left above the margin, under the handler's own 1 KiB, and
its last tick's handler panics while main holds a cleanup that does not
run. The interrupts wrote 1,432 to 1,680 bytes of the 16,384 on the
three kernels, both backends, release and `-fast`, and 2,768 to 3,120
at `-g` (TestBoot's `-g` rows, #2468), leaving the margin
unwritten under them. TestBootIrqSum holds the sums from each kernel's
object, every mode, `-g` included, with the graph read from the
object's relocations (llvm-readelf), an address taken counted as a
call: the entry's saves, the handler's deepest chain and the margin
within the 16 KiB (10,384 to 10,544 bytes in release and `-fast`,
12,032 to 12,336 at `-g`, read from clang 23's frames, its
`-fstack-size-section`; another clang or version reads other figures,
which the test prints), and the leaf budget with what the entry
leaves on the interrupted stack within that stack's margin (7,952 to
7,992 of 8,192). The deepest chains are a static bound: they run
through a panic's unwinding (`dx_panic_cstr` to `dx_unwind`), which a
handler's panic never reaches, since it goes to `dx_panic_interrupt`
first. The stack was 12 KiB until the relocations showed arm64's `-g`
chain 48 bytes over it, where a reader of llvm-objdump's call
relocations had missed that path and the float formatting's
`dx_fmt_f` (#2470's review). A handler that
lets interrupts in again nests, each level calling the pair, and its
stack holds the margin and every level's use at once; TestFreestanding's
interruptnest.dx holds the limits coming back innermost first, and a
host that goes on after a handler's panic being out of every interrupt.

**What it does not do.**
- **A policy of the program's own.** Priorities, or a task that sleeps
  until an event, mean writing an entry of the program's own, as
  irqswitchdx did before (#1057) and as entry_none_arm.dx and
  entry_none_riscv32.dx are, the worked example (docs/asm.md, "A whole
  function in assembly").
- **A hook in the interrupt.** A function of the program's that the
  entry calls, `@export("runtime_switch_next") @nopanic @noalloc fn
  next(cur: int) -> int`, was considered (A in #1455) and is not built:
  the checker holds the export's body to the effects it writes, but
  nothing makes a program write them, and a missing one is an error of
  the link, not of the check. It stays a possible later step.
- **Other architectures.** The package has no file for them, as a std
  package builds on a target or is refused there whole
  (TestStdSortsForNone): a program that imports it there stops at the
  check, `cannot import "runtime/switch": no .dx files in ... for
  none/riscv64` (TestSwitchOtherArch), not at the link. The
  Cortex-M0+, also `arm`, is not served: the entry is Thumb-2 with the
  FPU's registers, and its assembler refuses it. Being `arm`, a program
  for it checks, and its build fails at the assembler
  (`TestSwitchCortexM0p`).
  riscv32's entry is for an integer core, rv32imac; one with F or D
  would have floating-point registers it does not save, and no target
  builds for one (the riscv32 targets are rv32imc and rv32imac,
  internal/target/cc.go).
- **The scrub's reach, across an interrupt.** An interrupt that lands
  in a function holding no secret, called by one that does and deeper
  than the 1 KiB slack under that one's mark, saves the registers it
  finds there, secret ones included, on that stack and out of the
  scrub's reach. It is the scrub's known gap of reach (docs/secrets.md,
  step 11; docs/threat-model.md), met by an interrupt instead of a
  call; no test lands an interrupt there.

**Tests.** irqswitchdx and irqswitchfp are rewritten on the package,
their own entries deleted: on the M33 and riscv32 under both backends,
the boxes' and cells' releases cut by 600 interrupts at 26 to 52
places each in the runs of that step (the test logs the count and
holds it to at least 16), with every answer right (checkPreempted),
and on the M33
the float sums right, and wrong in a copy of std whose entry has the
saving cut. switchscrub, which switches by a call, still passes.

**What the language does not say yet**, found building it, on file in
the PR: a package-level `let mut` holds only scalars, so a package
cannot keep a program's interface value or a `shared` handle for an
interrupt; a method call through a `shared` handle is not `@nopanic`, its
borrow count panics on a conflict; an assembly function cannot be
`@nopanic`; and the checker proves no index of a package-level array
in range, its suggested guards included, so `pick` stores through an
address.

## Decided

What this sketch left open, and how it was settled:

- **A panic runs destructors**, unless the host builds with
  `-DDX_PANIC_NO_CLEANUP` (Panics, above). `TestFreestanding` runs the
  program both ways.
- **The margin under a checked frame is the host's**, 8 KiB at the
  least (Stacks, above). `TestFreestanding` builds with 64 KiB, and
  checks that 4 KiB is refused.
- **No tasks in a freestanding build.** Concurrency is the host's: a
  kernel has its own scheduler, its own notion of a CPU and its own
  locks, and calls into deox code from whichever context it likes.
  Hooks for switching and parking (`dx_host_switch`, `dx_host_park`)
  would make the runtime's channels and select depend on how the host
  sleeps and wakes, which is exactly what differs from one kernel to
  the next; the WebAssembly build's tasks show the cost of a scheduler
  over a host that has none to lend (Asyncify, half again in code
  size). What a freestanding program shares across CPUs it shares
  through unsafe code and the `atomic` package, which builds there; a host
  that wants deox tasks is better served by the hosted runtime over
  its own system interface.
- **`none` is one target.** A kernel and a piece of firmware differ in
  one flag, whether floating point may use the vector registers, and
  the kernel adds `-mgeneral-regs-only` through `$DEOX_CFLAGS`. The red
  zone is off for both, as either may take an interrupt on the stack it
  runs on. Two targets would double the target matrix for that one
  flag.
