# Inline assembly: a design sketch

Status: built. The five steps of "How it would be built" are done,
and their *Done* paragraphs say what was built and how it is tested;
the open questions at the end are not. It was written to find out
whether deoxlang can let unsafe code write a few instructions in
place, with every register it reads and writes named and typed, so
that the checker knows what the block touches, both backends lower
it, and `unsafe` still says where to look.

Issue: [#64](https://github.com/poolpOrg/deox/issues/64).

## Why

`volatile`, `atomic`, `@builtin` and the layout attributes
(docs/freestanding.md) reach most of what a kernel or firmware does
with memory. They do not reach what is not memory:

- **Special registers.** `cr3` and `msr`s on x86-64, `ttbr0_el1`,
  `vbar_el1` and `daif` on arm64, `satp` and `mstatus` on RISC-V: page
  tables, the vector table and the interrupt mask are set by an
  instruction that names a register, not by a store.
- **Port I/O.** x86-64's `in` and `out`. The boot test of
  docs/freestanding.md drives its 16550 through two functions of the
  host's assembly, `port_in8` and `port_out8`, declared `extern "c"`
  in `cmd/deox/testdata/freestanding/boot/kernel/boot_amd64.dx`.
- **Barriers and hints** that `atomic.fence` does not name: `dsb sy`,
  `isb`, `tlbi`, `invlpg`, `wfi`, `hlt`, `fence.i`.
- **Identification and time**: `cpuid`, `rdtsc`, `mrs cntvct_el0`,
  `rdtime`.
- **Crypto instructions** that the compilers expose as intrinsics,
  and deoxlang does not: issue #72 needs SHA-NI, AES-NI and the
  ARMv8 crypto extensions, and names this sketch as one way in.

Today each of these is a C or assembly file beside the program and an
`extern "c"` declaration, which costs a call where the instruction is
one, keeps the instruction out of the checker's sight, and needs a C
compiler in a build that may otherwise have none (`-backend=llvm`).

The ways other languages offer this:

- **GCC and Clang's extended asm** (`__asm__ volatile("..." : "=r"(x)
  : "r"(y) : "memory")`): the model every compiler follows, and easy
  to get wrong. Constraints are strings the compiler does not check
  against the template, an output that is written before the inputs
  are read needs a `&` that nobody remembers, and forgetting `"memory"`
  or `"cc"` is a bug that shows only at `-O2`.
- **Rust's `asm!`** (stable since 1.59): typed operands with register
  classes (`in(reg) x`, `out("eax") y`, `inout`, `lateout`), named
  placeholders in the template, `options(nomem, nostack, ...)`, Intel
  syntax on x86 by default, memory and flags assumed clobbered unless
  an option says not. `unsafe`. Lowered to LLVM's inline assembly.
- **Zig's `asm volatile`**: GCC's constraints with Zig's types,
  AT&T syntax.
- **Go** has none: assembly is whole functions in `.s` files, in
  Plan 9's syntax, called through an ABI wrapper. Swift and C# have
  none; MSVC has none on x64.
- **D's `asm { }`**: the compiler parses the instructions itself, for
  x86 alone.

deoxlang is placed for Rust's model. Both backends lower through
compilers that have extended asm (`__asm__` for the C backend, `asm`
calls in IR for the LLVM one, which is what Rust lowers to), and the
model's operands are exactly what the checker needs to know: which
values are read, which places are written, and what else is lost. Its
spelling is the one the agents of SPEC §1, goal 5, have read most of.

## The idea

An `asm` statement holds one block per architecture. Each block is a
template, the operands it reads and writes, what it clobbers, and
options:

```
/// The time-stamp counter, or the virtual count on arm64.
fn ticks() -> u64 {
    let mut t: u64
    unsafe {
        asm {
            amd64 {
                "rdtsc"
                "shl rdx, 32"
                "or rax, rdx"
                out("rax") t
                clobber("rdx")
                options(nomem, nostack)
            }
            arm64 {
                "mrs {t}, cntvct_el0"
                t = out(reg) t
                options(nomem, nostack, preserves_flags)
            }
            riscv64 {
                "rdtime {t}"
                t = out(reg) t
                options(nomem, nostack, preserves_flags)
            }
        }
    }
    return t
}
```

- **Where.** `asm` is a statement, and only inside `unsafe`, as a
  dereference is (SPEC §2.7). It is not an expression: what it
  produces is written to the places its outputs name.
- **The blocks.** One per architecture, `amd64`, `arm64` or `riscv64`,
  each at most once. Every block is checked, whatever the target; the
  target's is compiled. Built for a target whose architecture has no
  block, the statement is an error that says what to add (below,
  "Errors"). There is no `wasm32` block: WebAssembly has no registers
  to name.
- **The template** is one or more string literals, first in the block,
  joined with newlines. `{name}` is replaced by the register the
  compiler chose for the operand of that name, `{{` and `}}` are
  braces. Placeholders are names only, never positions.
- **Intel syntax on amd64**, as in Rust and in the manuals: the C unit
  is compiled with `-masm=intel`, and the IR's call is
  `inteldialect`. AArch64 and RISC-V have one syntax each.

## Operands

Each operand is one line:

| operand | reads | writes |
|---|---|---|
| `in(R) e` | `e`, evaluated before the block | |
| `out(R) p` | | the place `p`, after the block; its register is not an input's |
| `lateout(R) p` | | `p`; its register may be an input's, which the block must have read by then |
| `inout(R) p` | `p` | `p` |
| `inout(R) e => p` | `e` | `p` |
| `out(R) _` | | nothing: the register is lost, a clobber with a placeholder |

`R` is a register class, a bare word, or one register, a string:

| architecture | `reg` | floats | registers that may not be named |
|---|---|---|---|
| amd64 | `rax`..`r15` | `xmm_reg`: `xmm0`..`xmm15` | `rsp`, `rbp`, `rbx` |
| arm64 | `x0`..`x28` | `vreg`: `v0`..`v31` | `sp`, `x18` (Darwin's), `x19`, `x29`, `x30` as an input, `xzr` |
| riscv64 | `a0`..`a7`, `t0`..`t6`, `s1`..`s11` | `freg`: `f0`..`f31` | `zero`, `sp`, `gp`, `tp`, `s0`/`fp` |

An explicit register is spelled by its full-width name, `"rax"`,
`"x0"`, `"a0"`; the operand's type says how much of it is meant.

- **Types.** A `reg` operand is a fixed-width integer of at most 64
  bits, `int`, `uint`, `size` or `offset` (64 bits on all three
  architectures), an `ffi` integer type, a `@bits` struct of at most 64
  bits, a raw pointer, or a `Secret` of one of these. A float class
  takes `f32` or `f64`. A narrower value in a wider register has its
  upper bits unspecified going in, and taken from the low bits coming
  out, as in Rust. A `u128`, a string, a struct or a slice is refused
  with the edit that passes it in pieces or by pointer.
- **Places.** An output is a mutable local, a field of one, or `_`.
  Not `*p`: a write through a pointer is written after the block, so
  that every write through a raw pointer is a `*p =` that grep finds.
  A local declared `let mut x: T`, with no value, is assigned by the
  block (SPEC §11.3); after the statement it is assigned when every
  block writes it, so that definite assignment does not depend on the
  target.
- **Names.** `name = in(reg) e` gives the operand a name for the
  template. A class operand that the template uses has a name; an
  explicit register cannot be named, since its name is in the text
  already. A name the template does not use is an error.
- **Widths in the template.** `{x}` prints the register in the
  width of `x`'s type: `eax` for a `u32` on amd64, `w3` for a `u32` on
  arm64. Rust's modifiers override it: `{x:l}`, `{x:x}`, `{x:e}`,
  `{x:r}` on amd64, `{x:w}` and `{x:x}` on arm64; RISC-V has none.
- **Evaluation.** Inputs are evaluated in the order written, before
  the block; outputs are stored in the order written, after it.
  Inputs are copies, since every operand type is trivial: no borrow
  outlives the statement.

## What a block may change

The checker cannot read instructions, so the block says what it
leaves alone, and the default is the safe one:

- **Clobbers.** `clobber("rcx", "r11")` names registers the block
  changes and does not output. Every other register that is not an
  output is preserved, by the block's own instructions.
- **Memory** is assumed read and written: the compilers write back
  what they hold before the block and read it again after.
  `options(readonly)` says the block reads memory and writes none;
  `options(nomem)` that it does neither.
- **Flags** are assumed changed; `options(preserves_flags)` says not.
- **The stack.** A block may push and pop, so on amd64 the generator
  steps over the red zone around it, `lea rsp, [rsp - 128]` and back,
  as the runtime's own stack check does (`deox.h`).
  `options(nostack)` says the block does not touch the stack, and
  saves the two instructions.
- **Never removed, never moved** across another `asm`, a `volatile`
  access or an atomic: every block is `volatile` in C and
  `sideeffect` in IR. A block whose only effect is its outputs is no
  reason to have it at all; `pure` is an open question.
- **`options(noreturn)`**: the block does not end, as `hlt` in a loop
  or a jump to a kernel's entry. It has no outputs, every block of the
  statement says it, and the statement diverges as a `panic` does.

Labels in a template are numeric, `1:` and `jnz 1b`: a function is
inlined and a loop unrolled, and a named label would then be defined
twice. A named one is refused.

## Secrets, effects and capabilities

**Secrets** (docs/secrets.md). A `Secret` is a valid operand. The
checker cannot tell whether the instructions branch on it; that is
the author's, as it is for the C behind an `extern "c"` that takes a
`*Secret[u8]`. What it holds is the type: when any input is a
`Secret`, every output is one, or the block would declassify where
`grep declassify` does not look. The error says to write the output
into a `Secret[T]`, or to call `declassify` on the input before the
block. A register is not wiped after the block, any more than after
the arithmetic of a secret today; the locals the outputs land in are
wiped as any secret local is.

**Effects** (docs/effects.md). A block reaches nothing: it has no
operand that names a function (Rust's `sym`), so it cannot call the
runtime, and it keeps `@noalloc`, `@nopanic` and `@noblock`. A block
that makes a system call, `syscall`, `svc` or `ecall`, is a promise
its author makes to `@realtime`, as an annotated `extern "c"` is; the
sanitizer mode does not see it. Whether the checker should read the
template for those three is an open question.

**Capabilities** (docs/capabilities.md). A block is inside `unsafe`,
so its function already uses `unsafe` and its package needs that
grant. The checker records the block as a site of its own in
`Info.Caps`, `asm amd64 arm64`, so that `deox audit` lists each one
with its architectures beside the `unsafe` region around it. No new
capability: what a grant of `unsafe` says, that a person read the
code, covers the instructions as well.

## Lowering

**The C backend**, for the amd64 block of `ticks` above:

```
dx_u64 t;
{
    register dx_u64 a0 __asm__("rax");
    __asm__ volatile("rdtsc\n\tshl rdx, 32\n\tor rax, rdx"
                     : "=&r"(a0) : : "rdx", "cc");
    dx_u64 r1 = a0;
    t = r1;
}
```

An explicit register is a local register variable, which gcc and
clang both honour in an `__asm__` operand and which works for the
registers that have no constraint letter (`r8`, `x0`, `a0`). `out` is
`=&r`, `lateout` `=r`, `inout` `+r`; `{x}` is `%k[x]` for a 32-bit
operand on amd64, `%w[x]` on arm64; a `%` in the template is `%%`.
Without `nomem` or `readonly`, `"memory"` is clobbered; `readonly`
keeps it too, since C has nothing between; without
`preserves_flags`, `"cc"`; `noreturn` is followed by
`__builtin_unreachable()`. The unit is compiled with `-masm=intel`
on amd64: `.intel_syntax noprefix` around the template would not do,
since gcc and clang print an operand as `%rax` whatever the assembler
was told, and clang's Intel parser refuses the `%`. tcc, which a fast
build tries first (internal/target/fast.go), has no Intel syntax and
no arm64 inline assembly, and a unit with an `asm` goes to `cc`.

**The LLVM backend** emits `call i64 asm sideeffect
inteldialect "rdtsc\0Ashl rdx, 32\0Aor rax, rdx", "=&{rax},~{rdx},~{dirflag},~{fpsr},~{flags}"()`,
`${0:k}` for a modified placeholder, a `$` in the template as `$$`,
`memory(none)` or `memory(read)` on the call for `nomem` and
`readonly`, and `unreachable` after a `noreturn` one.

## Errors

Each says what to write:

```
error: asm is unsafe: put it inside unsafe { }
error: this asm has no block for arm64, which the build targets: add
       arm64 { ... } to it, or move the function into a file whose name
       ends in _amd64.dx and give arm64 one of its own (SPEC §8.5)
error: this asm is built for wasi/wasm32, which has no inline assembly:
       move the function into a file whose name ends in _amd64.dx or
       _arm64.dx and give wasi/wasm32 one without asm
error: wasm32 is not an asm architecture: WebAssembly has no registers
       to name; the blocks are amd64, arm64 and riscv64
error: amd64 has no register "eax" to name: name the whole register,
       "rax", and give the operand a type as wide as the part meant
error: "rsp" is the stack pointer, which the block may push to and pop
       from unless options(nostack) says not, and cannot be named in asm
error: "rbx" is the base pointer that LLVM keeps in a function that
       realigns its stack, and cannot be named in asm; save it by hand
       around the instruction that writes it: tmp = out(reg) v, then
       "mov {tmp}, rbx", "cpuid", "xchg {tmp}, rbx"
error: a u128 is two registers: pass x as u64 and (x >> 64) as u64
error: an asm output is a mutable local or its field; write the output
       to a local and store it after the block, *p = v
error: {count} is not an operand of this block; name one, count =
       in(reg) n
error: the operand named tmp is not in the template: remove the name,
       or use {tmp}
error: the input k is a Secret[u64], so the output into x would
       declassify it: declare x as a Secret[u64], or write
       declassify(k) as the input
error: a named label in asm, again:, is defined twice wherever the
       function is inlined or a loop unrolled; write a numeric label, 1:
       and jnz 1b
error: options(noreturn) on the amd64 block and not the arm64 one;
       a statement that ends on one target ends on all
```

## Alternatives not taken

- **GCC's syntax**, as Zig keeps it. The constraints are strings the
  checker would parse anyway, and the defaults are the unsafe ones:
  memory and flags kept unless the clobber list says otherwise.
- **Assembly files**, Go's way, `.s` beside `.dx` with a declaration
  per function. They are what a context switch or an interrupt entry
  needs, and an open question below; for one instruction they cost a
  call, and the operands are again a convention no checker reads.
- **Intrinsics**, a builtin per instruction (`arch.rdtsc()`): typed
  and safe for the few named, and a list without end. A block lets a
  package say what it needs; std may wrap the common ones in it.
- **One block for every architecture**, choosing by `@build` or the
  file's suffix alone. The suffix still works, and a file
  `cpu_amd64.dx` writes a statement with an `amd64` block only, but a
  function with three short variants reads better with all three
  side by side, and the error for a missing one can point at the
  statement.
- **An expression** that yields its outputs, `let t = asm { ... }`.
  Several outputs would be a tuple, and the per-architecture blocks
  would each have to agree on its type; places say the same with no
  new rule.
- **AT&T syntax** on amd64. It is what gcc prints and the Linux
  kernel writes, but Intel's manuals, Rust and most of what is read
  about x86 use Intel's order, and the operand of a `mov` is not a
  thing to guess.

## How it would be built

Each step stands alone, with its own test:

1. **Syntax and the checker.** `asm` becomes a reserved word
   (internal/token, SYNTAX.md §2), the statement is parsed into an
   `ast.AsmStmt` (internal/parser), printed by `deox fmt`
   (internal/format), and known to the tree-sitter grammar
   (editors/tree-sitter-deox). A new internal/checker/asm.go checks
   everything above that does not need a backend: `unsafe` around it,
   the architectures, each architecture's register table and classes,
   operand types and places, the template's placeholders, widths and
   labels, the clobbers and options, definite assignment over every
   block, a `noreturn` statement diverging, the rule for secrets, the
   error for a target with no block, and the block as a site in
   `Info.Caps`. Both backends refuse an `asm` with a message that
   names step 2. SYNTAX.md §12 gains the form. Tests: every error
   above in internal/checker/testdata/err/asm.dx; ok/asm.dx, checked
   for `linux/amd64`, `linux/arm64` and `none/amd64`; the formatter's
   round trip over it; parser cases for each operand; the site in
   `Info.Caps`.

   *Done.* `asm` is a reserved word (`token.ASM`), and `parseAsm`
   (internal/parser) reads the statement into an `ast.AsmStmt` of
   `ast.AsmBlock`s, each a list of `ast.AsmItem`s in the order
   written: template lines, operands, a clobber list and the options.
   `deox fmt` prints a line per item and a block per architecture
   (`asmStmt`, internal/format), and the tree-sitter grammar has
   `asm_statement`, `asm_block` and `asm_operand`; vim, emacs and
   VS Code highlight the word. internal/checker/asm.go holds each
   architecture's registers, by their whole names, with the other
   names of each (`eax`, `w0`, `x10`) refused for the whole one and
   the registers no block may name (`rsp`, `rbp`, `rip`; `sp`, `xzr`,
   `x18`, `x29`, and `x30` as an input; `zero`, `sp`, `gp`, `tp`,
   `s0`). `rbx` and `x19` are accepted until step 2 settles them. It
   checks what the sections above say, with one more rule found on the
   way: `in(R) 5`, an untyped number, is refused, since nothing says
   which width the register holds; `5 as u64` is written. A local is
   assigned after the statement when every block writes it, which
   caught this sketch's first `ticks`, whose amd64 block wrote halves
   and its arm64 block the whole. A statement whose blocks all say
   `noreturn` ends its path, as a `return` does. The statement is a
   site of its own in `Info.Caps`, `asm amd64 arm64`, after the
   `unsafe` around it, which is charged as before. Both backends
   refuse it with `inline assembly is checked but not compiled yet
   (docs/asm.md, step 2)`. SYNTAX.md §2 and §12 and SPEC §2.7 say
   so. Tested by internal/checker/testdata/err/asm.dx, every error; by
   ok/asm.dx, every operand kind, a float in each float class, a
   pointer, a `@bits` struct, a C integer, numeric labels, secrets in
   and out, and a `noreturn` function, checked by `TestAsmTargets` for
   `linux/amd64`, `linux/arm64`, `none/amd64`, `darwin/arm64` and
   `linux/riscv64`, which also checks the errors for a target with no block and for
   `wasi/wasm32`; by `TestAsmIsASite`; by `TestAsm` in
   internal/parser; by the golden pair asm.input and asm.dx of
   internal/format and its round trip over the tree; by the
   tree-sitter corpus and its parse of every accepted file; and by
   `TestAsmNotCompiledYet` in internal/cgen.
2. **The C backend, amd64 and arm64.** internal/cgen: the lowering
   above, explicit registers as local register variables, the red
   zone stepped over, tcc passed by. Settle `rbx` and `x19`, which
   LLVM keeps as a base pointer in a function that realigns its stack:
   a `cpuid`, which writes `rbx`, must work in both backends, or the
   checker refuses the register and says to save it by hand. Test: in
   `TestPrograms`, a program whose blocks compute what deoxlang can
   check (`bswap`, `popcnt`, `rev`, `clz`, an `add` of each width
   through each modifier, an `inout`, a `lateout` that shares a
   register, an explicit register beside a class one, a write to
   memory through a pointer operand, `cpuid` leaf 0's vendor as the
   one value from the machine), on amd64 and on arm64 under qemu, with
   gcc and clang; a `noreturn` block that traps, in `cmd/deox` beside
   the panic tests.

   *Done.* internal/cgen/asm.go lowers the block of the target's
   architecture as above. The inputs are evaluated into temporaries
   first, an explicit register's local register variable is set from
   its temporary only in the block around the `__asm__`, where no call
   can disturb it, and the outputs are copied out of their registers
   before any is stored, in the order written; a `@bits` struct travels
   as its word, a field of one is stored as its bits, and `out("r8") _`
   is a clobber. A placeholder is `%k[o_x]` and its kin, and `{{`, `}}`
   and `|` are `%{`, `%}` and `%|` on amd64, where C reads them as a
   choice of dialects. Intel syntax is `-masm=intel` on the unit
   (`cgen.AsmFlags`), which the driver, `deox test` and the tests pass
   to the units that hold an `asm` (`cgen.AsmMark`) and to no other,
   since the runtime's assembly is AT&T's; its one `asm` in a header,
   the gcc stack check of `deox.h`, is written in both dialects. Such a
   unit is never given to tcc. `rbx` and `x19` are settled by refusing
   them, as Rust does: LLVM reserves either as a base pointer in a
   function that realigns its stack, which a clobber cannot get back,
   and the error says how `cpuid` saves `rbx` by hand, which the test
   program's `machine` does. Under `-backend=llvm` a function with an
   `asm` stays in the C unit (`llKeepsInC`) until step 3. Tested by
   internal/cgen/testdata/inlineasm.dx, every case the step names, in
   `TestPrograms` with the host's cc and in `TestAsmCompilers` with
   each of gcc and clang that is installed; by `TestAsmLowering`, the C
   of each rule above for both architectures; by `TestAsmStaysInC`; by
   `TestCrossBuildRuns`, which runs the same program for the other
   Linux architecture under qemu, with both backends; by `TestAsmTrap`,
   a `noreturn` block that traps, `ud2` or `brk #0`; by `TestAsmFast`,
   a fast build that leaves tcc out; and by the `rbx` and `x19` cases
   of the checker's err/asm.dx.
3. **The LLVM backend.** internal/cgen/llvm*.go: the `asm` call, its
   constraints and the result struct; `llKeepsInC` no longer keeps
   a function for its `asm`. Test: step 2's program in
   `TestLLVMBackend`, with the same output.

   *Done.* internal/cgen/llvmasm.go lowers the block of the target's
   architecture to a call of an `asm sideeffect` value, `inteldialect`
   on amd64, from the same taking apart of the block as the C
   (`asmPlan`, internal/cgen/asm.go), so the two backends agree on the
   operands, the clobbers and the red zone by construction. The
   constraints are the outputs, `=&` for `out` and `=` for `lateout`
   and `inout`, then the inputs, then an input tied to each `inout` by
   its output's number; a class is `r`, `x` or `w`, an explicit
   register `{rax}`, and the type says how much of it is meant. A
   placeholder is `${N:k}` and its kin, by the operand's number, and a
   `$` in the text is `$$`. A block that may change the flags clobbers
   `~{dirflag},~{fpsr},~{flags}` on amd64, as clang does, and `~{cc}`
   on arm64; one that may write memory, `~{memory}`; `nomem` and
   `readonly` are the call's `memory(none)` and `memory(read)`, which C
   has no way to say. The outputs come back as one value or a struct,
   are taken out of it first and stored in their places in the order
   written, a `@bits` struct as its word and a field of one into its
   bits. `llKeepsInC` no longer keeps a function for its `asm`. Tested
   by internal/cgen/testdata/inlineasm.dx in `TestLLVMBackend`, the
   same output as the C backend's; by `TestAsmInIR`, the program's
   functions defined in the IR and no `asm` left in the C unit, for
   both architectures; by `TestAsmLLVMLowering`, the IR of each rule
   above for both; by `TestAsmTrap`, now built with each backend; and by `TestCrossBuildRuns`, which builds the
   program with `-backend=llvm` for the other Linux architecture and
   runs it under qemu.
4. **The boot test in deoxlang.** `port_in8` and `port_out8` leave
   boot_amd64.S for an `asm` with `in al, dx` and `out dx, al` in the
   kernel's deoxlang half, and the arm64 kernel's `isb` and `dsb sy`
   follow. Test: `TestBoot` boots both kernels as today, and the
   linked x86-64 kernel has no `port_out8` symbol.

   *Done.* The two functions were C in the host (host.c), not
   boot_amd64.S; they are now `port_out8` and `port_in8` in the
   kernel's boot_amd64.dx, each an `asm` with `out dx, al` or
   `in al, dx` over explicit registers, and the host's `quit` writes
   its exit port with an `outb` of its own. On arm64, the MMU's
   sequence, the table's two entries, `mair_el1`, `tcr_el1`,
   `ttbr0_el1`, `dsb sy`, `isb`, `tlbi vmalle1` and `sctlr_el1`,
   left boot_arm64.S for `mmu_on` in boot_arm64.dx, which the boot
   code calls before `host_main`. The `isb` after `cpacr_el1` stays
   in the boot code: deoxlang may use the vector registers that it
   turns on, as `mmu_on` does to fill the table. The step found that
   a freestanding build did not pass `-masm=intel` to the unit with an
   `asm` (cmd/deox/freecmd.go), which it now does. Tested by
   `TestBoot`, which boots both kernels as before and reads the linked
   kernels in `checkAsm`: no `port_out8` or `port_in8` in the x86-64
   one, and `mmu_on` in the arm64 one.
5. **riscv64**, once issue #63 makes it a target: its blocks compiled
   by both backends. Test: step 2's program with a riscv64 block,
   under qemu.

   *Done.* The lowering of steps 2 and 3 takes the riscv64 block as it
   takes the others: a float class is `f` in both C and the IR, an
   explicit register is its ABI name (`"a0"`, `"f10"`), a placeholder
   has no width to print, and nothing steps over a red zone, which the
   RISC-V psABI does not have. RISC-V has no flags, so the IR clobbers
   none whatever `preserves_flags` says; the C keeps `"cc"`, which gcc
   and clang take on every target. The step's program found that
   RV64GC, the targets' baseline (docs/targets.md), has no byte
   reversal, leading zeros or population count, which are Zbb's: its
   riscv64 blocks loop instead, through numeric labels, and `machine`
   reads `rdtime`. Tested by internal/cgen/testdata/inlineasm.dx, now
   with a riscv64 block in every function, in `TestCrossBuildRuns`,
   which builds it for linux/riscv64 with each backend and runs it
   under qemu, the same output as on the host; by `TestAsmLowering`,
   `TestAsmLLVMLowering` and `TestAsmInIR`, the C and the IR for
   riscv64; and by testdata/asmtrap.dx's `ebreak`, which `TestAsmTrap`
   runs where the host is riscv64.

## Open questions

- **Whole functions in assembly.** A context switch, an interrupt
  entry or a boot stub owns the stack and the frame, which a block
  inside a deoxlang function cannot. Rust's answer is
  `#[unsafe(naked)]`, a function whose body is one `asm` with no
  prologue; Go's is `.s` files; C's is a top-level `__asm__`. Which,
  if any, is a design of its own, and none of the steps above needs
  it.
- **`sym` and `const` operands**, Rust's names of a function or a
  constant in the template. `sym` would let a block call deoxlang
  code, which would cost the effects above their certainty.
- **`clobber_abi("C")`**, for a block that calls a C function, would
  come with `sym`.
- **Vectors in registers**: `Simd[T, N]` in `xmm_reg` and `vreg`,
  which #72's crypto instructions need. After docs/simd.md's step 5,
  when both backends lower a `Simd` to a vector type.
- **`options(pure)`**, which lets a block without memory effects be
  removed or merged when its outputs are unused. Rust has it; nothing
  here needs it.
- **Reading the template for system calls** under `@realtime`.
