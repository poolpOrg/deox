# 32-bit targets under LLVM, and more microcontrollers: a design sketch

Status: being built. Steps 1 to 3 of "How it would be built" are
done: the LLVM backend builds for every 32-bit target the C backend
builds for, and for every `none/ARCH`. Each step's *Done* paragraph
says what was built and how it is tested. It is written to find out
what deox needs to be a fit for more microcontrollers than the
Cortex-M4 and the `rv32imac` it builds for today, and for the LLVM
backend to build for every 32-bit target the C backend builds for.

Issue: [#462](https://github.com/poolpOrg/deox/issues/462).

## Why

Two kinds of 32-bit target are built and tested today, all under the
C backend alone (docs/targets.md):

- **Hosted:** `linux/arm` and `linux/386`.
- **Freestanding:** `none/arm` (a Cortex-M4) and `none/riscv32`
  (`rv32imac`), each run under qemu, not on a board; and
  `wasi/wasm32`.

The LLVM backend refused all of them, because its IR laid memory out
with 64-bit pointers. That leaves out:

- embedded readers, who want the backend whose IR LLVM optimises
  across the whole unit;
- the system and command-line readers of 32-bit Linux.

The microcontrollers readers ask for most are not on the list either:
the ESP32 family, the Cortex-M0+ and the M33.

## What is 64-bit in the LLVM backend

The backend keeps the C convention out of the IR (internal/cgen/llvm.go):

- every C function the IR calls is reached through a bridge that takes
  aggregates by pointer and scalars as `int64_t`, `double` or a
  pointer;
- an aggregate lives in memory, laid out as the C compiler lays out its
  C type;
- the C unit checks each such layout with `_Static_assert`.

What assumed 64-bit pointers sat beside that convention:

- **Layouts.** Each type's layout was taken from `types.LayoutOf`,
  which is the 64-bit targets'. A pointer was 8 bytes as a scalar.
- **Fixed offsets.** Some offsets were written as numbers:
  - the length of a slice, a string or a list, after its pointer;
  - the words of a closure, an interface value and a map;
  - the slots of an interface's table;
  - `dx_hdr`'s exclusivity field, and the header's size before a boxed
    value;
  - `dx_pad`'s frame, and `dx_sel_case`.
- **The stack check.** The prologue's check was the hosted runtime's,
  `dx_stack_mask` and `dx_stack_strip`, in `i64`.
  - A freestanding runtime (`deox_free.h`) checks against
    `dx_stack_limit`, which the host sets, instead.
  - A `@nopanic` call's check had the same two forms.
- **The allocator.** A closure's environment came from
  `dx_malloc_ext(i64)`, which only the hosted runtime defines.

`int` is 64 bits on every target (docs/targets.md, "32-bit: what `size`
and `offset` are", the names lengths and positions had then), so every
`i64` that is one stays as it is. Only what is a pointer's width changes.

## How it would be built

1. **The LLVM backend for `wasi/wasm32`.** Each layout is taken at the
   target's pointer width and struct alignment. The fixed offsets
   become the target's, and the stack checks become the freestanding
   runtime's on `wasi` and `none`.
   - **The build:** `deox build`, `deox test` and `deox web` take
     `-backend=llvm` for `wasi/wasm32`. The IR unit is compiled by the
     same clang as the C unit and linked into the module.
   - **The test:** every wasm test of cmd/deox under both backends.

   *Done.* The changes, by part:

   - **Layouts.** `llGen.layoutOf` takes `types.LayoutForABI` at the
     target's `PointerBits` and `MaxScalarAlign`, and a pointer is
     `ptrBytes()` wide as a scalar. The C unit's `_Static_assert`s,
     which hold the IR's layouts to the C compiler's, now check
     wasm32's figures.
   - **Records.** The words of the builtin records are found by two
     helpers:
     - `lenOff()` is the first length after a pointer: 8 on wasm32,
       where an `i64` is aligned to 8, and 4 on i386.
     - `ptrBytes()` strides the closure's words, an interface value's
       table, a map's second pointer, an interface's slots and
       `dx_sel_case`.
   - **Headers.** `dx_hdr` is `hdrSize()`: a `dx_count` of a pointer's
     width, then 8 bytes. Its `xl` sits one pointer in.
   - **The stack check.** `stackCheck` writes the prologue's check for
     a function, a closure and a leaf.
     - **Freestanding runtime** (`deox_free.h`, `target.FreeRuntime`):
       the check is `dx_stack_limit` plus its margin, 8 KiB until
       step 3 read the runtime's own, and `noPanicCall` uses the same
       check with the bound added.
     - **Hosted:** the check is the mask and the strip, in a pointer's
       integer type.
   - **The allocator.** A closure's environment comes from `dx_malloc`
     and `dx_free`, which are functions in the freestanding runtime,
     and from their `_ext` twins in the hosted one.
   - **JavaScript.** An `extern "js"` function is called directly from
     its bridge, as the C backend calls it, not through the foreign
     call's wrapper.
   - **Debug builds.** A `-g` build's IR carries its debug metadata,
     without ELF's `.type` aliases, which wasm has no use for.

   `internal/wasmbuild` compiles the IR unit (`Options.LL`) and links it
   beside the program's C unit. `deox web` takes `-backend`.

   Tested by `TestWasm` (release and `-g`), `TestWasmTests`,
   `TestWasmExamples`, `TestWasmSystem`, `TestWasmTasks`, `TestWeb` and
   `TestSimdWasm`. Each now runs under both backends:
   - the freestanding program and its panic;
   - a package's tests, with std/stats and std/encoding/json;
   - the selftests of diff, md, csv and gz against the native build's,
     and tar's archive;
   - WASI's arguments, clock, randomness and exit status;
   - pipe, wordcount, and a program of tasks, channels, a select and a
     panic;
   - every case of the page and the JavaScript calls under node;
   - Simd and its half floats.

   By hand: `deox test -backend=llvm -target wasi/wasm32` over every
   package of std/ that has tests.
   - 130 of 131 pass.
   - std/js fails to list its tests under either backend, since its
     tests need the page's JavaScript, which wasmtime does not give.
   - The sweep found the table's slot stride, which only an interface
     call reaches; the std/stats case of `TestWasmTests` holds it.
2. **`linux/386` and `linux/arm`.** The refusal in cmd/deox goes.
   - **i386:** an `i64` is aligned to 4 in a struct, which `lenOff()`
     already follows. The bridges' `int64_t` arguments are passed on
     the stack there, as the C compiler passes them.
   - **The test:** `TestCrossBuildRuns` builds each program with both
     backends for those targets, where it now holds the refusal. CI's
     driver job has the cross C libraries and qemu-arm.

   *Done.* The refusal is gone, and with it the last 32-bit target the
   driver refused: `none/*` and `wasi/wasm32` take their own paths
   before it. The changes, by part:

   - **Member alignment.** A scalar member of a closure's environment
     or of a box is aligned as i386 aligns it in a struct, to 4 for an
     `i64` or a `double` (`memberAlign`), as the layouts of step 1
     already were.
   - **The strip call.** `dx_stack_strip` is called with LLVM's
     `preserve_most` convention only where deox.h declares it so, on
     x86-64 and arm64. Elsewhere it is an ordinary C function, which a
     `preserve_most` call would have trusted to keep registers it does
     not. That held for riscv64 too, which the IR built for before.
   - **Machine flags.** The IR unit is compiled with the target's `-m`
     flags (`target.ArchFlags`): i686's SSE2 floats, so that a
     `double` is not the x87's, and armv7's VFP, hard floats and
     Thumb-2. The C unit has them; wasm32's IR now gets
     `-msimd128` as its C does.
   - **A string's bytes.** They start where `dx_strbuf` puts them:
     after the header and the length, which i386 aligns to 4, so at 20
     there and 24 elsewhere (`strDataOff`, asserted in the C unit).
     The IR had 24 written in. CI's first run caught it: sum's
     digests on i386 were read 4 bytes off.
   - **16-bit floats across a thunk.** The C thunk of an IR function
     now passes and returns a 16-bit float as its `uint16_t` bits.
     C's `dx_f16` is a struct, which i386 Linux returns through
     memory where the IR returned an `i16` in a register. An IR
     function that returns a byte or a half word extends it
     (`zeroext`, `signext`), as C callers on x86 expect.
   - **128-bit integers.** A 32-bit C compiler has no `__int128`, and
     `dx_i128` is a struct there, so an `i128` cannot cross a bridge as
     one.
     - Printing one, and rounding one to a 16-bit float, now pass it by
       address on those targets.
     - Any other bridge, or a C thunk, that would pass one is refused
       when the program is built, saying to use the C backend (Open
       questions).

   Tested by `TestCrossBuildRuns/linux/386` and `/linux/arm`, which now
   build sum, pipe, sim, debug, simd, floatstructs, tensorkernels, half
   and simdhalf with both backends. Each is held to the native build's
   output, under qemu-arm, or natively through the i686 C library, in
   CI's driver job.

   CI's first run failed on i386 for the two reasons above, and
   passed on arm.

   By hand, without the cross C libraries, for both targets: the IR of
   those programs and of csv, md, gz and diff compiles, and calls
   nothing but the runtime, libgcc's 64-bit division and conversions,
   and libm. For i686, the C unit of each, read against the system's
   headers, passes every `_Static_assert` that holds the IR's layouts
   to the C compiler's.
3. **`none/arm` and `none/riscv32`.** The refusal of
   `buildFreestanding` goes, and the IR unit is compiled with the
   target's `FreeArchFlags`, then joined into the relocatable object
   with the C units.
   - **The test:** `TestFreestanding/arm` and `/riscv32` under both
     backends, in CI, which has the bare-metal gcc's libgcc.

   *Done.* `buildFreestanding` generates the IR unit beside the C one
   (with its debug metadata for `-g`). `freestandingIR` compiles it
   for every `none/ARCH`, the 64-bit ones too, and the joined object
   holds it:
   - clang compiles it for the target's triple, with the machine's
     flags (`target.ArchFlags`: the Cortex-M4's FPU and hard floats,
     `rv32imac` and `ilp32`) and the `-m` flags of `$DEOX_CFLAGS`, so
     that a kernel's `-mgeneral-regs-only` holds for the IR too;
   - every function keeps a frame pointer, as the C units do with
     `-fno-omit-frame-pointer`;
   - every function is `nounwind`. A panic unwinds by the pad stack,
     and arm's EHABI would otherwise make the object name
     `__aeabi_unwind_cpp_pr1`, which no host links.

   The freestanding runtime exports its margin as `dx_stack_margin`,
   and the IR's checks, the prologue's and a `@nopanic` call's, load
   it. A host that raises `DX_STACK_MARGIN` through `$DEOX_CFLAGS`
   raises it for the IR as well, which settles the open question of
   step 1.

   Tested by `TestFreestanding`, whose every case now runs under both
   backends: the program, its panic through `dx_host_panic`, pte.dx
   and the object's undefined symbols. Locally that is amd64, arm64
   and riscv64, the two last under qemu, plus `no-cleanup`, `margin`
   and `general-regs`. CI, which has the bare-metal gcc's libgcc, also
   runs `arm` and `riscv32` under qemu-arm and qemu-riscv32.

   By hand: the `-g` build's object for amd64, arm and riscv32 leaves
   undefined only the hooks and the compiler's helpers.
4. **More microcontrollers, the RISC-V ESP32s first.** In five parts,
   one pull request each:
   1. **Atomics without the instructions.** The runtime defines
      `__atomic_*_N` on rv32, in a critical section of the host's.
   2. **The chips as targets.** `none-esp32c3/riscv32`,
      `none-esp32c6/riscv32` and `none-esp32h2/riscv32`: a chip is a
      qualifier of `none`, as `musl` is of `linux`, which SPEC's list of
      targets and docs/targets.md will say. The C6 and H2 are
      `rv32imac`, as `none/riscv32` is. The C3 is `rv32imc`, without
      the A extension.
   3. **A linker script per chip,** for its memory map, and a board
      host, behind `deox build -buildmode=firmware`, which writes the
      linked ELF. A test holds the ELF's sections to the chip's regions.
   4. **The ESP-IDF app image** that the second-stage bootloader loads,
      written by internal/espimage and held byte for byte to esptool's
      `elf2image` on the same ELF. esptool runs from a pinned version in
      a scratch environment, to make the known answer.
   5. **The Cortex-M0+ (`thumbv6m`) and the M33 (`thumbv8m.main`),**
      under `qemu-arm -cpu`.

   Upstream qemu has no ESP32 machine, so nothing here shows that the
   bootloader accepts an image or that a chip runs it: that waits for
   a board (step 5). Espressif's qemu fork would show it, and is not
   used. The memory maps, the chip ids and the image's fields will
   name the Espressif document and version they come from. The Xtensa
   ESP32s (the original, the S2 and the S3) wait for LLVM's Xtensa
   backend, under an issue of their own if wanted.

   Part 1 is built. On rv32 the runtime (deox_free.c) defines what a
   C compiler and LLVM call where the machine has no instruction:
   `__atomic_load`, `store`, `exchange`, `compare_exchange` and the
   six `fetch_` operations, at 8 bytes everywhere, since rv32 has no
   64-bit AMO, and at 1, 2 and 4 bytes too without the A extension.
   Each is a plain load and store between `dx_host_critical_enter()`
   and `dx_host_critical_exit()`. The runtime's own are weak, and
   clear and restore `mstatus.MIE`, which is right on a single core in
   machine mode; a host elsewhere defines its own. A program's 8-byte
   atomics on `none/riscv32` no longer leave `__atomic_*_8` undefined
   for a libatomic that the host would have had to find.

   Tested by `TestRV32Atomics`: atomics.dx, every width of std/atomic,
   built by both backends for rv32imac and for rv32imc, prints what a
   hosted build prints under `qemu-riscv32`. The rv32imc build runs on
   a CPU without A (`-cpu rv32,a=false,zawrs=false`), where an AMO
   would end it with SIGILL, and its object must hold no AMO, LR or SC.
   The test needs no bare-metal libgcc, so it runs on a developer's
   machine. `TestFreestanding` adds a case for the C3's rv32imc, prog.dx and
   atomics.dx on that CPU, and atomics.dx on every rv32 case, in CI.

   Part 2 is built. `target.Target` has a `Board`, a chip of
   `target.Boards`. `Parse` reads `none-esp32c3/riscv32` as it reads
   `linux-musl/arm64`, and `String` writes it back, and an unknown chip
   or one on another architecture is refused with the known ones.
   `FreeArchFlags` gives the C3 `-march=rv32imc` and the C6 and H2
   `rv32imac`, which the C units and, through `ArchFlags`, the IR are
   compiled with. File selection and `@build` see `none/riscv32`, and
   the cache key holds the chip. SPEC §10, docs/targets.md ("Chips")
   and `deox help` say how a chip qualifies `none`.

   Tested by `TestTriples`, whose table holds the three chips with
   `none/riscv32`'s triples and whose list of refusals holds a chip
   on another architecture and on another system. `TestChipFlags`
   checks each chip's ISA, in the C units' flags and in the IR's, and
   checks that its objects do not share none/riscv32's cache key.
   `TestRV32Atomics` now builds for each chip, under both backends:
   the C3's object holds no AMO, LR or SC and runs on a CPU without A,
   and the C6's and H2's run on one with it. `TestFreestanding`'s C3
   case builds for `none-esp32c3/riscv32`, prog.dx and pte.dx included,
   in CI.

   Part 3 is built for the ESP32-C3. internal/board holds each chip's
   memory map, its UART, and the document they come from. From them it
   writes a linker script (files/esp.ld under the chip's `MEMORY`) and a
   board host (files/esp_host.c under the chip's UART figures). `deox
   build -buildmode=firmware -target none-esp32c3/riscv32` builds the
   program's object with a section per function and datum, compiles the
   host, and links the two with ld.lld under the script into an ELF,
   with the bare-metal gcc's libgcc when it is installed.

   The C3's figures, from the ESP32-C3 Technical Reference Manual,
   version 1.4:

   | What | Where | The manual |
   |---|---|---|
   | Internal SRAM 1, 384 KB | `0x3FC8_0000`–`0x3FCD_FFFF` on the data bus, `0x4038_0000`–`0x403D_FFFF` on the instruction bus, the same memory in the same order | Table 3.3-1, section 3.3.2 |
   | Flash through the cache, 8 MB a bus, 64 KB blocks | `0x4200_0000`–`0x427F_FFFF` (instructions), `0x3C00_0000`–`0x3C7F_FFFF` (data, read-only) | Table 3.3-2, section 3.3.3.1 |
   | UART Controller 0 | `0x6000_0000` | Table 3.3-3 |
   | `UART_FIFO_REG`, `UART_STATUS_REG` | offsets `0x0000`, `0x001C` | section 26.6 |
   | `UART_TXFIFO_CNT` | bits 25:16 of `UART_STATUS_REG` | Register 26.19 |
   | Writing the TX FIFO | through APB, at `UART_FIFO_REG` | Register 26.20 |
   | The TX FIFO | 128 bytes by default | `UART_TX_SIZE`, Register 26.2 |

   The script puts the entry (`.iram.text`) in the first 64 KB of
   SRAM 1 through the instruction bus. Code goes to flash on the
   instruction bus and read-only data to flash on the data bus. Data,
   bss, the heap and a 32 KB stack go to the 256 KB of SRAM 1 after
   those 64 KB, through the data bus, so the two never use the same
   SRAM. The last 64 KB of SRAM 1 are left to the second-stage
   bootloader, which runs from SRAM while it loads the app (Open
   questions). The host's entry sets the stack, zeroes bss, gives the
   runtime the stack's limit and calls `dx_start`. `dx_host_write`
   waits for room in the TX FIFO and writes to it. Allocation is a
   bump over the heap, and a panic prints and waits for an interrupt.

   Tested by `TestESP32Link`, which builds atomics.dx as the C3's
   firmware under both backends and holds the ELF to the manual's
   regions, written into the test and not read from internal/board.
   Every allocated section must lie in the region where it may be:
   code on the instruction bus, read-only data in flash on the data
   bus, and the rest in SRAM. The entry must be in SRAM on the
   instruction bus, the stack's top in SRAM on the data bus, and the
   SRAM that iram uses apart from the SRAM that dram uses: moving dram
   onto iram's SRAM fails the test. `-buildmode=firmware` for
   `none/riscv32`, which names no chip, is refused. Nothing here runs
   the firmware: upstream qemu has no ESP32 machine, so that waits for
   a board (step 5).

   The C6 and H2 have chip targets (part 2) but no board yet: their
   memory maps and UARTs wait for their technical reference manuals to
   be read, so `-buildmode=firmware` refuses them until then.

   Part 4 is built for the ESP32-C3. internal/espimage writes the app
   image that the second-stage bootloader loads from flash, as
   esptool's `elf2image` writes it with its defaults, and reads one
   back. `-buildmode=firmware` writes it beside the ELF, as NAME.bin.
   The format and its figures are esptool 5.7.0's (bin_image.py,
   cmds.py, loader.py and targets/esp32c3.py):

   | What | The image |
   |---|---|
   | The header | the magic `0xE9`, the number of segments, flash mode QIO, a 1 MB flash at the default frequency, the entry |
   | The extended header | WP pin `0xEE` (unused), the chip's id (5 for the C3), any revision of the chip (0 to `0xFFFF`), a SHA-256 to follow |
   | The segments | each section with contents, padded to 4 bytes, merged with the one before it where they touch in the same memory; a flash segment's data at a file offset equal to its address modulo 64 KB, the gap filled with pieces of the RAM segments, or zeros |
   | The end | zeros to the last byte of a 16-byte block, the XOR of the segments' data seeded with `0xEF`, then the SHA-256 of all of it |

   To match it, the board's script starts irom and drom 0x20 into
   their first 64 KB block, after the image's 24-byte header and the
   first segment's 8, as ESP-IDF's do. The board host puts the app
   descriptor (`esp_app_desc_t`, magic `0xABCD5432`, 256 bytes) first
   in drom, with no time or date so that a build is the same each
   time. The image writer puts the ELF's SHA-256 into its
   `app_elf_sha256`, at the image's offset `0xB0`, as esptool does.

   Tested by `TestEsptool`, which holds the image to esptool's byte for
   byte: for atomics.dx's firmware under each backend, and for an ELF
   (testdata/synth.S) that takes the paths a firmware does not, with no
   descriptor and a RAM segment split around a flash one.
   testdata/esptool.txt holds the SHA-256 and length of esptool's
   images. testdata/gen.sh writes it and refuses an esptool other than
   5.7.0, which is installed with pip into a scratch environment and
   never committed. Removing the merge, the RAM pieces, the ELF's hash
   or the split's new address each fails the test. `TestRoundTrip`
   reads each image back and holds every byte of its segments to the
   ELF, `TestParseRefuses` changes a byte of a segment, of the hash
   and of the magic, and `TestESP32Link` reads the image of each build.
   That the bootloader accepts the image, and that the app it loads
   runs, waits for a board (step 5).

   The C3's firmware path on an emulated machine. Upstream qemu has no
   ESP32, but its riscv32 `virt` machine runs the same ISA, so
   `board.Virt` puts virt's figures under the C3's own script and host:
   the script's four regions carved out of virt's RAM in the C3's
   order, a 16550 for the UART (`UART_16550`), and SiFive's test device
   to end the machine (`EXIT_BASE`), which the host writes the program's
   status to where a chip would wait for an interrupt. The figures are
   virt's own device tree (`-M virt,dumpdtb=`, qemu 11.1.1): RAM at
   `0x8000_0000`, the ns16550a at `0x1000_0000`, the test device at
   `0x10_0000`. No target names virt: it is the C3's board with
   another machine's addresses, for the test.

   Tested by `TestRV32VirtBlink`: blink.dx and atomics.dx, built by both
   backends for `none-esp32c3/riscv32`, linked with that board and run
   by `qemu-system-riscv32 -M virt -bios none` on a CPU without the A
   extension. The C3's entry sets the stack in machine mode and its
   host zeroes `.bss` and calls `dx_start`. atomics.dx takes the
   runtime's own critical section, `mstatus.MIE`, which the user-mode
   tests replace, and must end the machine with status 0. blink.dx's
   panic must reach the UART and end it with 1. Making every exit a
   pass fails it, and so does leaving the stack unset, by the test's
   timeout. What virt cannot show is the ESP32's own memory map and
   UART, and its bootloader: those wait for a board.

   Part 5 is built. `none-cortexm0p/arm` is the Cortex-M0+: ARMv6-M
   (`thumbv6m-unknown-none-eabi`, `-mcpu=cortex-m0plus`), with no
   floating-point unit, so soft floats, and no exclusive access.
   `none-cortexm33/arm` is the Cortex-M33: ARMv8-M Mainline
   (`thumbv8m.main-unknown-none-eabihf`, `-mcpu=cortex-m33`) with
   single-precision FPv5. `none/arm` stays the Cortex-M4. The runtime's
   atomics of part 1 now cover the Cortex-Ms too: the 8-byte ones on
   every core, which has no `ldrexd`, and every size on ARMv6-M, which
   has no `ldrex`. Their weak critical section saves PRIMASK and masks
   interrupts with `cpsid i`, then puts PRIMASK back. A program's 8-byte
   atomics on `none/arm` no longer leave `__atomic_*_8` undefined.

   Tested by `TestArmAtomics`: atomics.dx, built by both backends for
   the M4, the M33 and the M0+, prints what a hosted build prints under
   `qemu-arm -cpu cortex-m4`, `cortex-m33` and `cortex-m0`, through the
   runtime's own PRIMASK section, which qemu's Linux emulation lets a
   program run. The M0+'s object must hold no exclusive access, and
   qemu's Cortex-M0 ends a program that has one with SIGILL. The M4's
   and M33's runs need no bare-metal libgcc and run on a developer's
   machine; the M0+, which has no divide instruction, calls libgcc's,
   so its run is CI's. `TestFreestanding` adds the `cortexm0p` and
   `cortexm33` cases, prog.dx and atomics.dx on each core's qemu CPU,
   and runs the M4's case on `-cpu cortex-m4`, in CI.

   The Cortex-M blink. Each core has a board, the qemu machine its test
   runs on, and `-buildmode=firmware` builds for it: the M33 on
   `mps2-an505`, Arm's MPS2 with the AN505 image, and the M0+ on
   `microbit`, whose nRF51822 is a Cortex-M0 and runs ARMv6-M. The
   memory maps are qemu 11.1.1's model of each machine (`info mtree`,
   `info qtree`), which is what the test runs on:

   | Machine | Code, and the vector table | RAM |
   |---|---|---|
   | `mps2-an505` | 4 MB at `0x1000_0000`, the secure alias of SSRAM 0, where the core resets in the secure state (`INITSVTOR0_RST`) | 2 MB of SSRAM 1 at its secure alias `0x3800_0000`; a 64 KB stack |
   | `microbit` | 256 KB of flash at 0 | 16 KB of SRAM at `0x2000_0000`; a 12 KB stack, the 8 KB margin under a frame |

   The board's script puts the vector table first, then code, read-only
   data and `.data`'s image, and `.data`, `.bss`, a bump heap and the
   stack in RAM. Its host (files/cortexm_host.c) holds the table: the
   stack's top, the reset handler, and a handler for every fault, which
   says so and exits with an error. At reset it turns on the
   floating-point unit where the code uses one (CPACR), copies `.data`
   and zeroes `.bss`, gives the runtime the stack's limit and calls
   `dx_start`. It writes through Arm semihosting (`SYS_WRITE0`, and
   `SYS_WRITEC` for a NUL), and ends with `SYS_EXIT`: an application's
   exit when the program returns, a run-time error when it panics,
   which qemu reports as status 0 and 1. A board on a real chip would
   write to a UART instead, as the C3's does.

   Tested by `TestCortexMBlink`, which builds each program as each
   core's firmware under both backends, checks that the vector table
   is where the machine resets to (its stack pointer the top of RAM,
   its reset vector the entry, in Thumb), and runs it under
   `qemu-system-arm -M MACHINE -semihosting-config enable=on`:
   - blink.dx prints three lines and overflows a `u8`: the panic's
     message must reach the console and qemu must exit 1;
   - atomics.dx, through the runtime's PRIMASK section, must exit 0;
   - fpu.dx sums floats from a volatile read, which the compiler
     cannot fold, on the M33's floating-point unit.

   blink.dx prints no integer, whose digits ARMv6-M divides by libgcc's
   call, so both cores run it on a developer's machine. The M0+'s
   atomics.dx and fpu.dx need the bare-metal gcc's libgcc, so they run
   in CI. The checks fail without the table's KEEP, without the copy of
   `.data`, with a panic's exit made 0, or with the floating-point unit
   left off.
5. **A real board.** One cheap board (an RP2040, or an STM32 Nucleo),
   with the steps to flash it, run and written down by hand. CI keeps
   qemu.

## Open questions

- **The second-stage bootloader's SRAM.** The bootloader runs from
  SRAM while it loads the app's segments, so the app must not load
  into what it uses. The C3's script leaves the last 64 KB of SRAM 1
  to it, which the manual does not give: how much the bootloader needs
  is open until a board (step 5) shows it.
- **Watchdogs.** Whether the bootloader leaves a watchdog running that
  the program must feed or turn off, which the manual's watchdog
  chapters would say, is open until a board shows a reset.
- **What the bootloader reads of the app descriptor.** The board's
  descriptor gives version "1", project "deox", eFuse block revisions
  0 to `0xFFFF` and a 64 KB MMU page. Which of these the bootloader
  checks, and against what, is open until a board loads one.
- **The flash header.** The image says QIO, 1 MB, at the default
  frequency, esptool's defaults. Whether a bootloader set for another
  flash minds is open until a board.

- **A 128-bit integer through a bridge on 386 and arm.** It is
  refused there, but for printing and for the 16-bit floats (step 2).
  - Passing it by address everywhere a bridge takes or returns a
    scalar would lift the refusal. That is 23 places in the backend,
    for a type few programs pass to C.
  - Whether to do that, or to give the 32-bit C units a `__int128` of
    their own, is open until a program asks.

- **The site.** htdocs/targets.html lists what each target is built
  with. It says nothing of the backends yet.
