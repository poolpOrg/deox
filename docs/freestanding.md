# Freestanding builds: a design sketch

Status: a sketch, not a decision. Nothing here is implemented. It is
written to find out what a kernel, a boot loader or firmware would need
from aljunalang, and how much of that is a new build mode rather than
new language.

## What stands in the way today

A program is a hosted program. Every build links the runtime in
`internal/cgen/runtime`, and the runtime is written against an
operating system:

- `aj.h` includes libc and POSIX (`stdio.h`, `pthread.h`, `spawn.h`,
  `dirent.h`, `unistd.h`, ...), and generated code includes `aj.h`.
- Allocation is `malloc`, `calloc`, `realloc` and `free` behind the
  memory profiler's wrappers (`aj_malloc` and the rest).
- A panic prints with `fprintf`, walks the stack with the unwinder, runs
  the destructors on the pad stack (`aj_pad_push`, `aj_unwind`), flushes
  coverage and profiles, and calls `abort`.
- Tasks are `mmap`'d stacks scheduled over a pool of pthreads, and a
  poller thread runs epoll or kqueue (§6.1, §6.2).
- The prologue check reads `aj_stack_mask` and assumes a stack aligned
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
build, a kernel written entirely in aljunalang (boot code and interrupt
entry stay in assembly), and any target other than x86-64 and arm64.

## The target

A freestanding build is a target, as `windows/amd64` is: `-target
none/amd64` and `-target none/arm64`. `none` joins the systems of §8.5,
so that a file can be selected by its name (`page_none_amd64.aj`) or by
`@build(os == "none")`, and every tool reads a package the same way for
it.

The C compiler is given `-ffreestanding -fno-builtin -nostdlib
-mno-red-zone` (and, on x86-64, `-mgeneral-regs-only` unless the host
saves vector state), and the result is an object, not an executable:
`aljuna build -target none/amd64 -o kernel_part.o`. The host links it.

Separate compilation (§8.7) and the LLVM backend need nothing new: the
IR has no libc in it, and its C unit is generated against the same
headers as the C backend's.

## The runtime, split in two

The runtime becomes a core and a hosted half:

- **core** (`aj_core.h`, `aj_core.c`): strings, string builders, lists,
  maps, boxes and their counts, slices, conversions, formatting into a
  builder, the checks' failure paths, the pad stack and destructors on
  unwind. It includes only what a freestanding C compiler provides:
  `stddef.h`, `stdint.h`, `stdbool.h`, `stdarg.h`, `limits.h`, and the
  compiler's own `__builtin_memcpy` and friends.
- **hosted** (`aj.h`, `aj.c` and the `aj_os_*` files as today): tasks,
  the scheduler, the poller, files, sockets, processes, signals, time,
  profiles, the unwinder walk for traces, `print`.

A hosted build includes both. A freestanding build includes the core
only, and generated code that needs the hosted half does not compile,
because the checker has refused it first (below).

Most of the work is here, and most of it is mechanical: separating what
`aj.c` mixes today. The rule is that the core may call only the hooks.

## The hooks

What a freestanding build asks of its host, as C functions the host
defines:

```c
void *aj_host_alloc(size_t size, size_t align);   /* NULL when out of memory */
void  aj_host_free(void *p, size_t size);         /* the size it was allocated with */
void *aj_host_realloc(void *p, size_t old, size_t size, size_t align);
_Noreturn void aj_host_panic(const char *msg, size_t len);
void  aj_host_write(const char *p, size_t len);   /* print and eprint; may drop */
void *aj_host_stack_low(void);                     /* the current stack's limit */
```

`free` and `realloc` take the size because a kernel allocator usually
wants it and the runtime always knows it. `memcpy`, `memmove`, `memset`
and `memcmp` are not hooks: the compiler may emit calls to them even
under `-ffreestanding`, so the core defines them, weakly, for a host
that has none.

Out of memory is a panic, as in a hosted build.

## What the checker refuses

The language does not change; what a freestanding target can reach
does. Under `os == "none"` the checker reports, as an error with its
fix, a use of:

- `spawn`, `chan`, `select`, receive and send. Concurrency is the
  host's: it runs its own scheduler, and calls into aljunalang code from
  whichever context it likes.
- Any standard package marked hosted. `os`, `net`, `process`, `time`
  (the clock half), `runtime`'s profiles and task dumps, `sync`'s
  parking types. A package says so with `@build(os != "none")` on its
  files, which §8.5 already supports, plus a check that a program does
  not import a package with no file for its target. The packages that
  are only computation (`strings`, `json`, `regex`, `zstd`, `sha256`,
  `aes`, ...) build unchanged. That is most of the library.
- `runtime.with_stack`, which needs the stack allocator.

`print` stays, and writes through `aj_host_write`.

## Panics

A failed check, an explicit `panic` or out of memory calls the core's
panic, which runs the destructors on the pad stack, as today, and then
`aj_host_panic` with the message. No trace: a stack walk needs unwind
tables, and their reader is libgcc's. A host that wants a trace walks
frame pointers itself; the build passes `-fno-omit-frame-pointer`.

Whether running destructors on a panic is right in a kernel is a real
question. They may take locks, or touch the state that has just been
found broken. The first version keeps them: §2.8 says cleanup is
deterministic and a panic is a scope exit. An `@build`-level switch to
skip them is a later decision.

## Stacks

The prologue check is kept, with its global mask and margin, but its
bound comes from the host. A freestanding build compiles the check as
"stack pointer below `aj_stack_limit` plus the margin", where
`aj_stack_limit` is a per-CPU variable the host sets when it switches
stacks. That is one load and one compare, as now. The host decides what
a stack is; the language decides only that overflow is a panic and not
a silent write into the next page.

Leaves stay unchecked under the same 8 KiB rule (§6.1). An interrupt
handler that runs on the interrupted stack needs that much room below
it, so the margin should be the host's to set too.

## Reference counts and cycles

Counts are not atomic until an object crosses a task (§6.3). With no
tasks the core treats every object as unshared, unless the host asks
otherwise: a kernel that hands an object to another CPU does so through
unsafe code, and marks it shared there.

The cycle collector of §2.4 runs per task. In a freestanding build it
runs at the points where the hosted one would, on the one context that
exists; a host that calls in from several CPUs must not call into the
same graph from two at once. That is the same contract as any data the
host shares, and is the host's to keep.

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
  lowering, for a small gain. It stays an open question (§11), not part
  of this.
- **No interrupt calling convention.** The entry stub is assembly that
  saves the frame and calls an aljunalang function with C's
  representation (§9's callbacks already require that representation).

## How it would be built

In order, each step shipping on its own:

1. **Split the runtime** into core and hosted with no change in
   behaviour: the hosted build includes both and every test passes. This
   is the bulk of the work, and it is worth doing even if nothing else
   follows, since the boundary is documented by the include graph.
2. **The `none` target** in the checker (§8.5's system list, the hosted
   packages' `@build`, the refusals above) and in the driver (flags,
   object output). Test: `aljuna check -target none/amd64` over the
   standard library sorts its packages into the ones that build and the
   ones that are refused, with nothing in between.
3. **The hooks and panic path.** Test: a C harness under `-ffreestanding
   -nostdlib`, linked statically against a freestanding object, run
   with `qemu-x86_64` user mode or as a static ELF. It exercises
   strings, maps, JSON and a deliberate overflow, and checks the
   message that reaches `aj_host_panic`.
4. **Volatile, atomics with orders, `@packed`/`@align`, `@section`,
   `@export`.** Each with a checker test and a backend test that reads
   the generated C or IR.
5. **A boot test**: a multiboot2 kernel for x86-64 under
   `qemu-system-x86_64` and an arm64 `virt` one, with a few hundred lines
   of assembly and C for entry, a bump allocator, a serial port written
   through `volatile.write`, and aljunalang code that parses a
   compressed initrd with `zstd` and prints its listing. If that boots
   and a panic in it reaches the serial port with its message, the
   design holds.

## Open questions

- Whether a panic in a freestanding build runs destructors, or is a
  per-build choice.
- Whether the margin under a checked frame, 64 KiB in a hosted build, is
  the host's to set, and how a leaf's 8 KiB rule scales with it.
- Whether tasks come back later in a freestanding build, scheduled by
  the host through hooks (`aj_host_switch`, `aj_host_park`) rather than
  pthreads. The runtime's context switch is already its own assembly
  and would carry over.
- Whether `none` is one target or two: a kernel (`-mno-red-zone`, no
  vector registers) and firmware or a unikernel that keeps them.
