# riscv64 and 32-bit targets: a design sketch

Status: built. Steps 1 to 9 of "How it would be built" are done;
their *Done* paragraphs say what was built and how it is tested. It is written to find out what it
takes for deox to run on riscv64 and on 32-bit machines (arm32,
rv32, i386, wasm32 natively), and whether SPEC §4.1's "`int`, `size`
and `offset` are 64 bits" survives a target whose pointers are 32.
Issue #63.

Issue: [#63](https://github.com/poolpOrg/deox/issues/63).

This sketch was written when a length was a `size`, a position an
`offset`, and the everyday unsigned integer a `uint`. #608 has since
removed the three names: a length, an index, a count or a position is
an `int`, and bits are a `u64`. Where the text below says `size` or
`offset`, read `int`: what it decided, 64 bits on every target, holds
for `int`. The text is kept as it was written, as the record of that
decision.

## Why

Every target today is `amd64` or `arm64`, but for `wasm32` (SPEC §8.5,
internal/target). The embedded and kernel readers of the website are
the ones this leaves out: a RISC-V board, a Cortex-M microcontroller,
a 32-bit Linux SoC. Two kinds of work stand between them and deox, and
they are not the same size.

- **riscv64** is a 64-bit, little-endian machine with `__int128` and
  64-bit atomics. Nothing in the language changes; it is a port of the
  runtime's assembly and of the driver's table of triples.
- **32-bit machines** meet a language decision. SPEC §4.1 fixes `int`,
  `uint`, `size` and `offset` at 64 bits on the ground that "all
  supported targets are 64-bit". wasm32 already broke that ground and
  kept the rule: `size` is a `uint64_t` there, wider than C's
  `size_t` (docs/freestanding.md, step 1), and calling C is refused
  because ffi's C types are the 64-bit systems'. A target with an
  operating system and a C library to call cannot be refused that way.

## What is 64-bit today

What a new target meets, from what the tree does now:

- **The runtime's assembly.** `dx_ctx` and `dx_ctx_init`
  (runtime/deox_os.h), `dx_ctx_switch`, `dx_call_on_stack` and
  `dx_stack_strip` (deox_os_posix.c) are written for x86-64 and
  aarch64, and anything else is `#error "unsupported architecture"`.
  So are `dx_cpu_relax`, the profiler's reading of a signal's
  `ucontext` (`DX_UC`), `dx_prof_entry_caller`, the walk of a parked
  task's stack, Valgrind's client request, `dx_vec`'s string search
  (deox_core.h, scalar elsewhere) and the freestanding `sqrt`
  (deox_free.c).
- **Frame records.** A release trace on arm64 follows the frame-pointer
  chain (`DX_BT_FP`), where a record is the saved frame pointer and the
  return address at the frame pointer. RISC-V's record is the same two
  words below it, at `fp - 16`, so the walk needs to know which.
- **The driver.** `target.knownArch`, `cArch`, `Triple`, `ZigTriple`,
  `PointerBits`, the cross toolchain's hints (`howTo`), and
  `needsFramePointers`.
- **128-bit integers.** `i128` and `u128` are `__int128` in C and
  `i128` in the IR. Beyond the types themselves, SPEC §4.3 compares two
  integer types by widening both to 128 bits, §4.4 checks a conversion
  in 128-bit arithmetic, and the hash of deox_core.h multiplies into
  128 bits. GCC has no `__int128` on any 32-bit target; clang has it on
  wasm32 alone.
- **Layout.** `types.LayoutOf` gives every pointer, handle and `size`
  eight bytes, and the LLVM backend passes scalars across to C "as
  int64, double or pointer". `newGen` refuses a target whose
  `SizeBits` is not 64, and deox_core.h asserts that a pointer fits a
  `uint64_t`.
- **Counts.** A box's header counts in an `int64_t` with
  `__atomic_fetch_add`. arm32 has 64-bit atomics (`ldrexd`), i386 has
  them (`cmpxchg8b`); rv32 and Cortex-M0 do not, and libatomic would
  take a lock for each.
- **FFI.** `ffi.c_size_t` is `size` and `c_ssize_t` is `offset`, which
  is C's only where `size_t` is 64 bits. `c_long` is already per
  system (32 bits on Windows and wasm32).
- **The library.** `os.FileInfo.size` is a `size`, and `File.seek`
  takes an `offset`: file lengths and positions are the size types, as
  SPEC §4.1 says (`off_t`). `std` writes `as size` some 660 times
  outside its tests.

## riscv64

The target is `linux/riscv64`: Go's name, `riscv64-linux-gnu` to a C
toolchain, `rv64gc` with the `lp64d` calling convention, which is what
Debian, Fedora and Ubuntu ship for. Under it:

- **Context switch.** `dx_ctx` keeps `ra`, `sp`, `s0` to `s11` and
  `fs0` to `fs11`, the registers the convention says a call preserves,
  and `dx_ctx_switch` is `sd`/`fsd` of one and `ld`/`fld` of the other
  and `ret`. A fresh context has `ra` at the entry and `sp` at the top,
  as arm64's has `x30`.
- **The stack check.** `dx_call_on_stack` is the four instructions of
  arm64's. `dx_stack_strip` takes the plain-call path of deox.h until
  clang's `preserve_most` is known to hold for RISC-V, which the
  prologue check costs a few saved registers for.
- **Traces and the profiler.** Release builds keep frame pointers,
  as on arm64 (`-fno-omit-frame-pointer`; `needsFramePointers` and the
  LLVM backend's `FrameRecords`). The walk reads a record at `fp - 16`.
  `DX_UC` reads `__gregs[REG_PC]`, `REG_SP` and `REG_S0`, and
  `dx_prof_entry_caller` returns 0, so a sample taken in a prologue may
  skip its caller, until the prologue's instructions are matched there
  as they are for the other two.
- **The rest.** `dx_cpu_relax` is Zihintpause's `pause`, which is a
  `fence` hint older cores run as a no-op. Valgrind's client request is
  left out (`DX_OS_NO_VALGRIND`). `dx_vec` takes the scalar loop;
  the vector extension is the open question of docs/simd.md, a width
  that is the machine's. The freestanding `sqrt` is `fsqrt.d`.
- **Atomics and syscalls** need nothing: the runtime uses `__atomic`
  builtins and the C library's calls, and RISC-V's A extension has
  every width the runtime asks for.

The LLVM backend reproduces no calling convention (llvm.go: C does it,
the IR sees aggregates by pointer), so riscv64 is a triple for clang
and a frame-pointer attribute. The freestanding target `none/riscv64`
boots under `qemu-system-riscv64 -M virt` through OpenSBI, beside the
two kernels of `TestBoot`.

CI runs it as it runs arm64 from x86-64: Debian's cross packages
(`gcc-riscv64-linux-gnu`, `libc6-dev-riscv64-cross`) and
`qemu-user-static`, which CI already installs and which carries
`qemu-riscv64-static`.

## 32-bit: what `size` and `offset` are

Three answers, with what each costs.

**A. Everything stays 64 bits.** What wasm32 does now. A program means
the same on every target: an overflow that traps on one traps on all,
a constant that fits fits everywhere, and `FileInfo.size` holds a
file of any length. The costs:

- *Arithmetic.* Every length, index and loop counter of type `size` is
  two registers. On arm32 a 64-bit add is `adds` and `adc`, a bounds
  check `cmp` and `sbcs`; on rv32, which has no flags, an add is four
  instructions and a comparison three and a branch. With 13 general
  registers on Cortex-M, the pressure matters more than the count.
- *Representation.* None is forced: the length of anything in memory
  fits a pointer, so a slice or a string may keep its length in a word
  and widen it when read, as an implementation detail. A C compiler
  that sees the high word is zero can then narrow `i < xs.len()`; how
  often it does is something to measure, not to assume.
- *Allocation.* A `size` above the address space is an allocation that
  fails, as one of 2^60 bytes fails on a 64-bit machine today.
- *FFI.* `c_size_t`, `c_ssize_t`, `c_ptrdiff_t`, `c_intptr_t` and
  `c_uintptr_t` become types of their own, 32 bits where C's are, as
  `c_long` is on Windows. `strlen(p) as size` widens and cannot trap;
  passing a `size` to C narrows and traps where it does not fit. A
  binding written on a 64-bit system against `c_size_t` keeps
  compiling where the program wrote the conversion, and is refused
  with the conversion to write where it did not.
- *`int`.* An untyped literal with no context is an `int`, so
  `for i in 0..10` counts in 64 bits. Embedded code that cares writes
  `i32`, as Java's does with `int` against `long`.

**B. `size` and `offset` follow the pointer; `int` stays 64.** Rust's
`usize` and Zig's, beside a fixed `int`. Arithmetic on lengths is one
register. The costs:

- *A program's meaning is the target's.* `n * m` of two sizes passes
  on the desk and traps on the board, `1 << 33 as size` is a constant
  on one and an error on the other, and `u64 as size` is a conversion
  that cannot fail on one and can on the other. SPEC §4.3's traps make
  this visible where Rust's release builds and Go wrap in silence, but
  the program was tested on a machine where it did not happen.
- *`offset` splits in two.* It is a file position (`off_t`, 64 bits on
  32-bit Linux with `_FILE_OFFSET_BITS=64` and on every BSD) and a
  pointer difference (`ptrdiff_t`). Under B, file lengths and
  positions change to `u64` and `i64` (`FileInfo.size`, `seek`), as
  Go's `int64` and Rust's `u64` are, and every `as size` of a file's
  numbers in std is audited.
- *The checker learns the target* for typing, not only for choosing
  files, and a package's constants are checked once per pointer width.

**C. Everything follows the pointer.** Go's `int`. It puts the cost of
B on every number and undoes the reason SPEC §4.1 gives for `int`, an
ordinary number with no platform in it. Not taken.

### What others did

- **Go**: `int`, `uint` and `uintptr` are the pointer's width; `len`
  is an `int`, so a slice on 386 holds at most 2^31 elements; file
  offsets and sizes are `int64`. Arithmetic wraps, so a 32-bit build
  differs in silence.
- **Rust**: `usize` and `isize` are the pointer's; the default integer
  is `i32`, file positions and lengths `u64`. Overflow panics in debug
  builds only, and `as` truncates; `u64 as usize` is common and
  compiles everywhere. Code that assumes 64 bits is the usual bug of
  its 32-bit targets.
- **Zig**: `usize` is the pointer's; `@intCast` checks in the safe
  modes. File offsets are `u64`.
- **Swift** has one `Int`, the pointer's width, and Apple chose
  `arm64_32` for watchOS, a 64-bit machine with 32-bit pointers, to
  keep it small: the same split as wasm32's.
- **Java and C#** fix `int` at 32 and index arrays with it on every
  machine; C# added `nint` later, for interop.

Every one of them that follows the pointer moved file offsets to a
fixed 64 bits. The question here is the other half: whether an
in-memory length is worth a second meaning of `size`.

### Proposed

A. It is what SPEC §1 asks first, a program that means the same
everywhere, it is what wasm32 already does, and its cost falls on
arithmetic that can be measured and shrunk by the representation,
not on programs that change meaning. The author chose A (Open
questions).

Whatever the answer, a 32-bit target needs 128-bit integers without
`__int128`, a layout that knows a pointer is four bytes, and counts
it can increment atomically. The first is step 5 and does not wait.

## Chips

A chip is a qualifier of `none`, written as a C library is a
qualifier of `linux`: `none-esp32c3/riscv32`, `none-esp32c6/riscv32`
and `none-esp32h2/riscv32` (`target.Boards`). The program and its
files are `none/riscv32`'s, `@build` and file selection included; the
chip picks the ISA (`rv32imc` for the C3, which has no A extension,
`rv32imac` for the C6 and the H2) and keeps its objects apart in the
cache. A Cortex-M core is a qualifier of `none/arm` the same way:
`none-cortexm0p/arm` is the Cortex-M0+ (`thumbv6m-unknown-none-eabi`:
ARMv6-M, no floating-point unit, no exclusive access) and
`none-cortexm33/arm` the Cortex-M33 (`thumbv8m.main-unknown-none-eabihf`,
single-precision FPv5); `none/arm` alone stays the Cortex-M4. A chip
or core is known only on the architecture it is built on, so
`none-esp32c3/arm` is refused, as `linux-musl` is on systems other
than Linux. docs/microcontrollers.md, step 4, adds what each chip's
memory map and boot image need.

## Errors

The checker gains nothing under A: no type changes width. Under B, a
constant that does not fit `size` on one target of the build is an
error that names the target and the type to write, and `-target` is
part of what `deox check` reads.

The driver's errors are the existing ones with the new names:
`-target linux/riscv32` is refused with the list of known targets, and
a cross build without a toolchain says which Debian packages carry
one, as `howTo` does for arm64.

## Alternatives not taken

- **Waiting for wasm64 and rv64 to make 32 bits rare.** The board
  that runs Cortex-M is not going away, and the kernel reader writes
  the code that runs on it.
- **A `-m32` mode where `size` is chosen per build.** Two languages
  under one name; a package would have to be tested twice.
- **Raising the targets to 64-bit `size` by refusing allocations above
  2^32 and narrowing in the backend.** That is option A's
  representation, and an implementation detail of it, not a third
  option.

## How it would be built

Each step stands alone, with its own test:

1. **`linux/riscv64` under the C backend.** `riscv64` in
   internal/target (`knownArch`, `cArch`, `Triple`, `ZigTriple`,
   `PointerBits`), the driver's hints and frame pointers, and the
   runtime of the riscv64 section: `dx_ctx`, the switch, the call on a
   stack, the plain-call stack check, the frame walk at `fp - 16`,
   `DX_UC`, `dx_cpu_relax`. Test: `TestCrossBuildRuns` runs `sum`,
   `pipe`, `sim` and `debug`'s panic trace for linux/riscv64 under
   `qemu-riscv64` with the C backend, against the native output;
   target_test's parsing and triple tables; CI's cross job installs
   the riscv64 cross packages.

   *Done.* `linux/riscv64` is a target (internal/target; `Pairs`
   refuses riscv64 with any other system, saying so), with the triple
   `riscv64-linux-gnu`. The runtime has the riscv64 section's pieces:
   `dx_ctx` keeps `ra`, `sp`, `s0` to `s11` and, under lp64d, `fs0` to
   `fs11` (deox_os.h); `dx_ctx_switch`, `dx_call_on_stack`, which
   makes a frame record as the compiler does, and `dx_stack_strip`, a
   tail call of `dx_stack_strip_c` with the caller's `sp`, are in
   deox_os_posix.c; `DX_FP_RECORD` (deox.c) puts the record two words
   below the frame pointer for the panic trace, the profiler's chain and
   a parked task's dump; `DX_UC` reads `__gregs`; `dx_cpu_relax` is
   `pause`. A release build keeps frame pointers there
   (`needsFramePointers`), without `-mno-omit-leaf-frame-pointer`,
   which GCC 12 does not know for RISC-V, so a profile's sample in a
   leaf is given to its caller's caller. `-backend=llvm` is refused
   for riscv64 with the fix: the C unit's bitcode linked into the IR
   loses `main` there, which is step 2's. Tested by
   `TestCrossBuildRuns/linux/riscv64`, under qemu-riscv64 in CI's
   driver job, which now installs the riscv64 cross packages: sum's,
   pipe's and sim's selftests against the native output, debug's panic
   trace, and the LLVM backend's refusal; by `TestTriples` and the
   parse failures for `darwin/riscv64`, `none/riscv64` and
   `linux/riscv32`; and by `TestCrossObjects/linux_riscv64`. By hand,
   under qemu with clang and with `riscv64-linux-gnu-gcc`: the checker's
   ok/basics, generics, tasks and collections as the native build
   prints them, release and `-g`, wordcount, and a CPU profile of
   pingpong.
2. **The LLVM backend and musl on riscv64.** Frame records in the IR,
   and `linux-musl/riscv64` through zig. Test: step 1's programs with
   `-backend=llvm`, and the musl build, under qemu.

   *Done.* The LLVM backend builds for riscv64, and the refusal of
   step 1 is gone. What step 1 took for a riscv64 failure was clang
   16's: given an IR file, it drops the bitcode `-mlink-bitcode-file`
   names, on every architecture, so the C unit and its `main` never
   reach the object. Clang 18, CI's, and 19 link it. The IR needed
   nothing new: riscv64 builds keep frame pointers in release, so
   `cgen.FramePointers` marks every function `"frame-pointer"="all"`,
   which is the record the runtime walks at `fp - 16`.
   `linux-musl/riscv64` needed nothing either: `zig cc -target
   riscv64-linux-musl` builds it, and musl's `mcontext_t` has the
   `__gregs` that `DX_UC` reads. Tested by `TestCrossBuildRuns`, now
   for `linux/riscv64` and `linux-musl/riscv64`: sum's, pipe's and
   sim's selftests against the native output and debug's panic trace,
   each under both backends. CI has no zig, so the musl one is an
   allowed skip there, as linux-musl/arm64's is. By hand, under qemu
   with clang 19 and with zig 0.14.1 (last recorded 2026-11-28, #151,
   for linux-musl/riscv64; linux-musl/arm64 is not tested on main or in
   CI: until #1964 (2026-12-21) a build with musl-gcc on an arm64 host
   did not link, #1960; with it, it links and TestPanicTraceMusl passes,
   on both backends, in a probe run on an arm64 host only): `-g` panic
   traces under both backends, and a CPU profile of an LLVM build that
   walks up to `dx_task_entry`, with glibc and with musl.
   `TestTargetErrors` now names `linux/riscv32` as the unknown
   architecture, since riscv64 is known.
3. **`none/riscv64`.** The freestanding runtime's `sqrt`, a boot stub
   for qemu's `virt` machine under OpenSBI. Test: `TestBoot` gains the
   riscv64 kernel; `TestFreestanding`'s program linked into a host
   under `qemu-riscv64`.

   *Done.* `none/riscv64` is a target (`Pairs` lets riscv64 pair with
   `none`), with the triple `riscv64-unknown-none`. Its code is
   compiled for `rv64gc` and `lp64d`, the hosted target's, where a
   bare-metal clang would pick `rv64imac` and soft floats, and with the
   `medany` code model, since a kernel links above the 2 GiB the default
   one reaches (`target.RiscvFreeFlags`); a host is compiled the same
   way, which lld checks object by object. The freestanding `sqrt` is
   `fsqrt.d`. Tested by `TestBoot/riscv64`: the kernel boots under
   `qemu-system-riscv64 -M virt` through OpenSBI, in supervisor mode,
   turns the floating-point unit and Sv39 paging on over the root table
   the deox half exports (two gigapages, the devices and RAM),
   drives the 16550 at `0x1000_0000` through volatile, and ends qemu
   through the SiFive test device with the host's status for a panic;
   OpenSBI's banner, on the same port, is left out of the comparison.
   And by `TestFreestanding/riscv64`: the program linked with a host of
   Linux system calls under `qemu-riscv64`. CI's driver job installs
   `qemu-system-misc` and `opensbi`.
4. **The BSDs on riscv64**, if asked for: FreeBSD's `ucontext` for the
   profiler and the cross sysroot. Test: the cross build of
   `TestCrossObjects`.

   *Done.* `freebsd/riscv64`, `openbsd/riscv64` and `netbsd/riscv64`
   are targets (`Pairs`; `darwin/riscv64` and `windows/riscv64` are
   still refused, saying which systems riscv64 has), with the triples
   `riscv64-unknown-freebsd`, `-openbsd` and `-netbsd`. The runtime
   needed nothing per system for the switch, the stack check and the
   frame walk, which are riscv64's; on FreeBSD the signal context is
   read from `mc_gpregs` (`gp_sepc`, `gp_sp`, `gp_s[0]`, `gp_ra`) for
   the profiler and the task dump, and a dump's `pthread_kill`, which
   FreeBSD reports as `SI_LWP`, is not counted as a profiling tick.
   Tested by `TestTriples` and the parse failures for `darwin/riscv64`
   and `windows/riscv64`, by `TestFileSelectionMatrix` and the
   checker's other tests over every target, and by
   `TestCrossObjects`, which compiles the runtime and four programs
   for each where clang has the system's headers: CI has no BSD
   sysroot, so those are skips there, and no BSD sysroot for riscv64
   has been tried by hand either. OpenBSD and NetBSD keep reading no
   signal context, as on their other architectures.
5. **128-bit integers without `__int128`.** The mixed comparisons and
   the conversion checks written in 64-bit arithmetic where both sides
   fit it (a sign test and an unsigned compare), and `i128`/`u128` as
   two words with the runtime's helpers where the C compiler has no
   `__int128` (`DX_NO_INT128`). The hash's product becomes two 64-bit
   halves. Test: mixedints.dx, negindex.dx and the 128-bit programs
   of `TestPrograms` built on the host with `-DDX_NO_INT128`, the same
   output and the same traps.

   *Done.* Without `__int128`, a compiler that has none or
   `-DDX_NO_INT128`, the runtime and the generated code build, and
   `i128` and `u128` are two words laid out and aligned as `__int128`
   is on a 64-bit target. The generated code never applies a C
   operator or cast to a 128-bit value: constants are `DX_I128_LIT`
   and `DX_U128_LIT`, which a static initializer holds, and the
   comparisons, bit operations, wrapping and checked arithmetic,
   division, shifts, conversions, hashing, `@bits` words, patterns,
   range loops and formatting are `dx_i128_` and `dx_u128_` functions
   (deox_core.h), which with `__int128` are its operators. A shift's
   count of any type goes through `DX_COUNT`. Mixed comparisons,
   checked conversions, saturation and the bounds the non-trapping
   operations clamp to are 64-bit arithmetic when neither side is a
   128-bit type, with a sign test for a signed side against `u64`,
   `uint` or `size`. The hash's product is `dx_mul_fold`, and the
   runtime's own wide arithmetic, the float parser's rounding and the
   freestanding `fma`'s exact product, is `dx_w128`, two words with or
   without the compiler's type. A conversion to a float rounds the top
   64 bits with the rest as a sticky bit, then scales exactly. Two
   things still need `__int128`: secrets of 128 bits (the barrier and
   the constant-time comparisons) and the LLVM backend's C side, which
   no 32-bit target uses before step 6.
   Tested by `TestProgramsWithoutInt128`: wide128.dx, mixedints.dx,
   negindex.dx, powers.dx, convert.dx, limits.dx, intops.dx,
   corners.dx, exactconst.dx, bits.dx, boolint.dx, ordinals.dx,
   backendsagree.dx, clayout.dx, bignum.dx and ciphers.dx, built with
   `DX_NO_INT128` and `__int128` defined to a name nothing declares,
   print what the build with `__int128` prints, with the same exits and
   traps, for each argument TestPrograms runs them with. Also by
   `TestWideOpsWithoutInt128`, a program of the operations those do
   not reach, a sticky bit's rounding to the floats among them; by
   `TestNarrowNeedsNo128`, whose program of mixed integers and float
   parsing names no 128-bit type; by `TestMulFold` against Go's
   `bits.Mul64`; and by `TestCoreIsFreestanding` and
   `TestFreestandingMath` built once more without `__int128`.
6. **Layout by pointer width,** once the open question is answered.
   `types.LayoutOf` takes the target's `PointerBits`; `newGen`'s
   refusal becomes the LLVM backend's alone until it learns 32-bit
   pointers; counts in a header are a pointer's width, since no more
   references than addresses can exist; ffi's size types per width.
   wasm32 is the first user: calling C is allowed there. Test: ffi's
   tests under wasmtime, `strlen` and a callback included;
   `TestLayoutCode` for a 32-bit target, held against clang's
   `_Static_assert`s.

   *Done.* Under A (Open questions) nothing of `size`, `offset` or
   `int` changes, and `newGen`'s refusal of a `SizeBits` other than 64
   stays as the guard it is. `types.LayoutFor(t, bits)` lays a type out
   for a target's pointer width: a pointer, a handle, a channel, a
   closure's words and a C function pointer are four bytes on wasm32,
   and the checker holds `@size`, `@offset` and `@align` to the
   target's figures (`LayoutOf` stays the 64-bit targets'). A box's
   count is `dx_count`, `int64_t` where a pointer is 64 bits and
   `int32_t` where it is 32. ffi's `c_size_t`, `c_ssize_t`, and the new
   `c_ptrdiff_t`, `c_intptr_t` and `c_uintptr_t` are `size` and
   `offset` on the 64-bit targets (ffi/size64.dx) and `u32` and `i32`
   on wasm32 (ffi_wasi.dx), and a C function may be declared and
   called from wasi/wasm32: its arguments are the C types, and the
   call goes through a function pointer of the declared signature, as
   on every target. Tested by ffi's tests under wasmtime, strlen,
   memcpy and a callback from qsort among them, with `c_long` 32 bits
   there; and by `TestLayout32`, three `@c` structs of pointers, a
   `c_size_t` and a C function pointer whose `@size` and `@offset`
   are wasm32's: the checker takes them for wasi/wasm32 and refuses
   them for linux/amd64 with the 64-bit figures, and clang, compiling
   for wasm32 the C the backend writes, agrees with each through a
   `_Static_assert`. Steps 7 to 9 left ffi's C types the 64-bit
   systems' on their targets, `c_long` and `c_size_t` 64 bits where
   C's are 32: since #2278 the 32-bit types are size32.dx's and
   long32.dx's, by architecture, for every 32-bit target, `c_char`
   takes the target's sign (char_unsigned.dx), and
   `TestFfiTypesMatchC` holds every one of ffi's C types to clang's
   predefined macros on every target the tree names.
7. **`none/arm` and `none/riscv32`,** freestanding: Cortex-M4
   (`thumbv7em`, hard float) and `rv32imac`, no tasks, the 64-bit
   division helpers where the C compiler's library does not carry them.
   Test: `TestFreestanding`'s program under `qemu-system-arm -M
   mps2-an386` and `qemu-system-riscv32 -M virt`; a benchmark of a loop
   over a slice under the size model of step 6, against the same loop
   written over `u32`, to put a number on the choice.

   *Done.* `none/arm` and `none/riscv32` are targets, 32-bit pointers
   and 64-bit `size` (step 6), with the triples
   `thumbv7em-unknown-none-eabihf` and `riscv32-unknown-none`: a
   Cortex-M4 with its single-precision FPU and the hard-float
   convention (`-mcpu=cortex-m4 -mfpu=fpv4-sp-d16 -mfloat-abi=hard`),
   and `rv32imac` with `ilp32`, soft floats (`target.FreeArchFlags`,
   which a host's code is compiled with too). The runtime needed: a
   `sqrt` without a double-precision unit, integer and correctly
   rounded (`dx_sqrt_bits`; `DX_SOFT_SQRT` forces it, for its test);
   the EABI's `__aeabi_memcpy` and the rest over the runtime's own,
   weak, since clang calls them on arm and libgcc does not have them;
   the box counter `dx_live_boxes` of a pointer's width, and the CPU's
   feature word read and written plainly where 64-bit atomics are a
   library's, so that the object calls no `__atomic_*_8`. Its 64-bit
   floats and divisions are the compiler's calls (`__aeabi_dadd`,
   `__udivdi3`, ...), which the host links from libgcc, as a bare-metal
   program does; a 128-bit integer is two words there (step 5), the
   C compiler having no `__int128` for 32 bits. Tested by
   `TestFreestanding/arm` and `/riscv32`: the program, linked with a
   host of Linux system calls and the bare-metal gcc's libgcc of the
   same convention, under qemu's user-mode emulation (`qemu-arm`,
   whose CPU runs a Cortex-M4's Thumb-2 and VFPv4, and
   `qemu-riscv32`), prints what a hosted build prints, its panic
   included, and leaves undefined nothing but the hooks and libgcc's
   calls; the system emulators of the step's text would test the
   same code under a boot stub of their own, which `TestBoot` is for
   riscv64. By `TestFreestandingMath` with `DX_SOFT_SQRT`, the soft
   `sqrt` bit for bit against the C library's on 4096 values. And by
   `TestLoop32`, which builds cmd/deox/testdata/freestanding/loop32.dx
   for both and logs the size of its two functions. The number, read
   from clang 23's code at -O2: the loop over a slice indexed by a
   `size` is 15 instructions for four elements on the Cortex-M4 (its
   index and its bound two words, compared by `eor` and `orrs`)
   against 11 for the loop counted in `u32`, and 13 instructions an
   element on rv32imac (a carry out of the low word, two branches)
   against 4. That is the cost of A where an index is a `size`; how
   much of it a narrower representation of lengths would take back is
   still to measure.
8. **`linux/arm`,** hosted: armv7 hard float, the switch over `r4` to
   `r11`, `sp`, `lr` and `d8` to `d15`, 64-bit atomics where the
   program asks for them. Test: `TestCrossBuildRuns` under `qemu-arm`.

   *Done.* `linux/arm` is a target, armv7 with VFPv3 and the hard-float
   convention, as Thumb-2 (`-march=armv7-a -mfpu=vfpv3-d16
   -mfloat-abi=hard -mthumb`), with the triple `arm-linux-gnueabihf`,
   Debian's armhf; `none/arm` stays the Cortex-M4 of step 7, the system
   telling the two apart. A 32-bit glibc is asked for 64-bit files and
   times (`_FILE_OFFSET_BITS=64`, `_TIME_BITS=64`), since a file's size
   and position are a `size` and an `offset`. The runtime: `dx_ctx`
   keeps `r4` to `r11`, `sp`, `lr` and `d8` to `d15`, which
   `dx_ctx_switch` saves and loads in Thumb-2 (deox_os_posix.c);
   `dx_call_on_stack` makes the frame record clang makes, `r7` at the
   saved `r7` and the return address above it; `dx_stack_strip` is a
   plain call, as on RISC-V; `DX_UC` reads `arm_pc`, `arm_sp`, `arm_r7`
   and `arm_lr`; `dx_cpu_relax` is `yield`. A release build keeps frame
   pointers (`needsFramePointers`), which a trace walks, since glibc's
   unwinder found no frames there; the trace's symbols and lines come
   from the executable read as ELF32 as well as ELF64 now (`ElfW`).
   64-bit atomics are armv7's `ldrexd` and `strexd`, which the C
   compiler emits by itself. The LLVM backend refuses a 32-bit target,
   saying to build with the C backend: its IR lays memory out for
   64-bit pointers. Tested by `TestCrossBuildRuns/linux/arm`, under
   qemu-arm in CI's driver job, which installs the armhf cross
   packages: sum's, pipe's, sim's, floatstructs', tensorkernels' and
   simd's selftests and half's and simdhalf's output against the
   native build's, debug's panic trace, and the LLVM backend's refusal;
   inlineasm.dx is left out, arm having no asm architecture yet
   (docs/asm.md). By hand, under qemu: a `-g` build's trace with its
   files and lines. A build with the cross gcc as `$CC` has not been
   tried: its Thumb frames may not chain as clang's do.
9. **`linux/386`,** if asked for. Test: the same, natively on an
   x86-64 runner.

   *Done.* `linux/386` is a target, i686 with SSE2's floats rather than
   the x87's wider ones, so that a double rounds as on every other
   target (`-march=i686 -msse2 -mfpmath=sse`, and 64-bit files and
   times), with the triple `i686-linux-gnu`. The layout is the i386
   System V ABI's: the 8-byte numbers are aligned to 4 in a struct
   (`target.MaxScalarAlign`, `types.LayoutForABI`), which the checker
   holds `@size` and `@offset` to; `i128` keeps the 16 of its
   two-word struct. The runtime: `dx_ctx` keeps `ebx`, `esi`, `edi`,
   `ebp` and `esp`, which `dx_ctx_switch` saves and loads; a fresh
   context's stack holds the entry under a return address of 0, 16-byte
   aligned as after a call; `dx_call_on_stack` makes an `ebp` record and
   aligns the new stack for cdecl; `dx_stack_strip` is a plain call,
   the caller's stack pointer its argument; `DX_UC` reads `REG_EIP`,
   `REG_ESP` and `REG_EBP`; `dx_cpu_relax` is `pause`. A release build
   keeps frame pointers, the `ebp` chain the trace walks. An 8-byte
   atomic on a number a struct aligns to 4 is libatomic's call there,
   so linux/386 links `-latomic`, and the runtime's own two 8-byte
   atomics are on words it declares 8-aligned (`dx_u64_aligned`), which
   the compiler then makes `cmpxchg8b`. Tested by
   `TestCrossBuildRuns/linux/386`, natively on CI's x86-64 runner
   through the cross C library's dynamic linker (`ld-linux.so.2
   --library-path`), and under `qemu-i386` elsewhere: sum's, pipe's,
   sim's and simd's selftests, half's and simdhalf's output, debug's
   panic trace and the LLVM backend's refusal. floatstructs.dx is left
   out, since i386 returns C's `float _Complex` in `edx:eax` and a
   struct of two floats through memory, so the one does not stand for
   the other there; tensorkernels.dx too, since i386's libm has an
   `exp` of its own, within an ulp of the others' and not their bits.
   And by `TestLayout386`: the checker takes i386's figures for
   linux/386 and refuses them for linux/amd64, and clang for i686 lays
   the C struct out so. CI's driver job installs the i686 cross
   packages.

## Open questions

- **The size model of 32-bit targets**: settled, A (#63, 2026-11-29):
  `int`, `uint`, `size` and `offset` stay 64 bits on every target, and
  `c_size_t` and its kin are types of their own, 32 bits where C's are.
  SPEC §4.1 says so.
- **Which 32-bit targets, and in which order**: taken as proposed
  (#63): Cortex-M and rv32 freestanding first (step 7), a 32-bit Linux
  second (step 8), i386 last and if asked for (step 9).
- **Names**: taken as proposed (#63): `arm`, Go's, and `riscv32`.
  `none/arm` is a Cortex-M4 (`thumbv7em`, hard float) and
  `linux/arm` will be an armv7 Linux: the system tells them apart,
  and a `-cpu` level (docs/simd.md, step 6) may name another Cortex-M
  later.
- **riscv64's baseline.** `rv64gc` is what distributions build for;
  `rv64imac` boards without floats would need the `lp64` convention
  and a soft-float library, a second target.

The LLVM backend emits layout assertions for enum payloads in variant-name
order. Repeated generation of the same checked package produces the same C
text, including these assertions; their order is covered alongside the C
backend by `TestLayoutOutputStable`.
