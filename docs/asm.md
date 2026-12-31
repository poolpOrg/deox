# Inline assembly: a design sketch

Status: done. It is built for the 64-bit CPUs and for the 32-bit
ones, `linux/386`, `linux/arm`, the Cortex-Ms and `none/riscv32`,
under both backends. The ten steps of "How it would be built" are
done, and their *Done* paragraphs say what was built and how it is
tested. The open questions at the end are not part of any step. A
further design, "A whole function in assembly" (#963), is at the end:
the user took its recommendations, and its six steps are done too. It
was written to find out whether deox can let unsafe code write a few
instructions in place, with every register it reads and writes named
and typed, so that the checker knows what the block touches, both
backends lower it, and `unsafe` still says where to look.

Issue: [#64](https://github.com/poolpOrg/deox/issues/64).

The 32-bit CPUs are [#736](https://github.com/poolpOrg/deox/issues/736).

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
  and deox does not: issue #72 needs SHA-NI, AES-NI and the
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

deox is placed for Rust's model. Both backends lower through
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
  bits, `int` (64 bits on all three architectures), an `ffi` integer type, a `@bits` struct of at most 64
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
`memory(inaccessiblemem: readwrite)` on the call for `nomem`, and
`unreachable` after a `noreturn` one. `nomem` is not `memory(none)`:
LLVM merges two such calls into one, and a block that reads a
register is not a function of its inputs (step 10).

**Labels.** A numeric label, `1:` with `1b` and `1f`, is what a block
may define, since it may be copied wherever it is inlined or unrolled.
In an amd64 or `386` block the lowering renames each to a local label
of its own, `.Ldx1_0_` and a number unique to the copy (`%=` in C,
`${:uid}` in the IR): LLVM's Intel parser, and so clang's assembler,
reads `1b` as the binary number 1 (#823). A backward reference goes to
the last definition before it and a forward one to the next after it,
as the assembler's own would, and what is no label, `0x1b` or a
reference with no definition, is left as written. Tested by
inlineasm.dx's `countdown`, which jumps back and forward and defines
`1:` twice, called three times, under both backends, gcc and clang,
and by `TestAsmLocalLabels`.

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
       to name; the blocks are amd64, arm64, riscv64, 386, arm and
       riscv32
error: amd64 has no register "eax" to name: name the whole register,
       "rax", and give the operand a type as wide as the part meant
error: "rsp" is the stack pointer, which the block may push to and pop
       from unless options(nostack) says not, and cannot be named in asm
error: "rbx" is the base pointer that LLVM keeps in a function that
       realigns its stack, and cannot be named in asm; save it by hand
       around the instruction that writes it: tmp = out(reg) v, then
       "mov {tmp}, rbx", "cpuid", "xchg {tmp}, rbx"
error: a u128 is two registers: pass x as u64 and (x >> 64) as u64
error: an int is 64 bits, and a register of 386 is 32: pass it as two
       u32 halves, u32.truncate(x) and (x >> 32) as u32, and join an output's
       after the block; int is 64 bits on every target, so a block
       written for amd64 passes it in one register where a 386 block
       needs two
error: dreg: the floating-point unit of the Cortex-M4 (none/arm) is
       single-precision, with no d registers; use sreg for an f32, or
       pass an f64's bits in two u32 halves
error: "ip" is another name of arm's "r12": name it "r12"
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
   `TestPrograms`, a program whose blocks compute what deox can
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
   has no way to say (step 10 found these wrong, and changed them:
   `nomem` is `memory(inaccessiblemem: readwrite)` and `readonly` says
   nothing). The outputs come back as one value or a struct,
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
4. **The boot test in deox.** `port_in8` and `port_out8` leave
   boot_amd64.S for an `asm` with `in al, dx` and `out dx, al` in the
   kernel's deox half, and the arm64 kernel's `isb` and `dsb sy`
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
   in the boot code: deox may use the vector registers that it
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

Steps 6 to 10 bring the 32-bit CPUs that docs/targets.md and
docs/microcontrollers.md build for: `linux/386` (i686 with SSE2),
`linux/arm` (ARMv7-A with VFPv3-D16, in Thumb-2), `none/arm` (the
Cortex-M4, and the boards `cortexm33` and `cortexm0p`) and
`none/riscv32` (`rv32imac`, and the ESP32 chips). Every 32-bit target
builds with both backends already (docs/microcontrollers.md, steps 1
to 3), and the lowering of steps 2, 3 and 5 is written once for both
(`asmPlan`), so each step below takes an architecture through both
backends at once.

**Decided for the 32-bit CPUs** (issue #736), which each step below
names where it depends on one:

- **1. The block names.** `386`, `arm` and `riscv32`: the words of the
   file suffixes and of `@build` (SPEC §8.5), so that a file
   `cpu_386.dx` holds a `386` block. The parser takes the number `386`
   as a block's name. Not taken: `x86` or `i386`, which reads as a word and
   is what Rust and LLVM call it.
- **2. One `arm` block for every 32-bit Arm.** `linux/arm` is ARMv7-A
   in Thumb-2, the M4 and the M33 are Thumb-2, and the M0+ is ARMv6-M,
   a subset of Thumb. `@build` cannot tell the cores apart (a board's
   program is `none/arm`'s), so one `arm` block is written for all of
   them, in Thumb's unified syntax, and an instruction the core lacks
   is the assembler's error, which the driver passes on with the core
   named. Not taken: a block per core inside the `arm` one, which would also
   need `@build` to see the board.
- **3. `riscv32` apart from `riscv64`.** Separate blocks, as the
   suffixes are: the registers have the same names, and the
   instructions that load and store a register (`lw`, `ld`) do not.
   Not taken: one `riscv` block for both, which would need a placeholder
   for the word's width.
- **4. 64-bit operands on a 32-bit CPU.** A `u64`, an `i64` or an `int`
   does not fit a 32-bit `reg`, and is refused
   with the edit that passes two `u32` halves, as a `u128` is refused
   on a 64-bit CPU. Not taken: a register pair, which gcc and LLVM have on
   both (x86's `edx:eax`, Arm's `%Q` and `%R` of a 64-bit operand)
   and which would need a rule for which half a placeholder names.
- **5. Registers no block may name.** LLVM's reservations, settled in
   the step that compiles each architecture with a test, as step 2
   settled `rbx` and `x19`. On `386`: `esp`, `ebp`, `esi`, which LLVM
   keeps as a base pointer, and `ebx`, which position-independent
   code keeps for the global offset table; `cpuid` saves `ebx` by
   hand, as it saves `rbx` on amd64. On `arm`: `sp`, `pc`, `lr` as an input, `r7`,
   Thumb's frame pointer, `r6`, LLVM's base pointer, and `r9`, the
   platform's register. On `riscv32`: those of `riscv64`.
- **6. Float classes where the core has a floating-point unit.**
   `xmm_reg` on `386` (SSE2, `xmm0` to `xmm7`); `dreg` for an `f64`
   and `sreg` for an `f32` on `linux/arm` (VFPv3-D16); `sreg` alone on
   the M4 and the M33, whose units are single-precision; none on the
   M0+ or on `rv32imac`, which have soft floats.
- **7. How the steps are tested.** As the steps below say:
   `TestCrossBuildRuns` for the two Linux targets, under qemu-i386 and
   qemu-arm; the user-mode runs of `TestArmAtomics` for each Cortex-M
   core and qemu-riscv32 for `none/riscv32`; and, in step 10, the
   firmware on qemu-system's machines that `TestCortexMBlink` and
   `TestRV32VirtBlink` use. The M0+ runs that need the bare-metal
   libgcc are CI's. Nothing new to install.

The steps:

6. **The checker for the 32-bit CPUs.** internal/checker/asm.go gains
   the blocks `386`, `arm` and `riscv32` (decisions 1 to 3), each
   with its register table, the registers no block may name
   (decision 5), its float classes where the target has a
   floating-point unit (decision 6), and a `reg` of 32 bits. A 64-bit
   operand in a 32-bit `reg` is refused with the edit that splits it,
   and the error names `int` in particular, since it is
   64 bits on every target and a block written for amd64 passes it
   (decision 4). `{x}` prints a register in the width of `x`'s type
   on `386`, `eax`, `ax` or `al`, through `{x:e}`, `{x:x}` and
   `{x:l}`; `arm` and `riscv32` have no width to print. Both backends
   refuse a 32-bit block with a message that names step 7, 8 or 9.
   Tests: err/asm.dx gains each new error (a named register, a 64-bit
   operand, a float class on a core with no floating-point unit, an
   `arm` register alias); ok/asm.dx gains a block for each new
   architecture; `TestAsmTargets` checks it for `linux/386`,
   `linux/arm`, `none/arm`, `none-cortexm33/arm`, `none-cortexm0p/arm`
   and `none/riscv32`, and that a target with no block of its own
   still gets the error that says what to add; the formatter's golden
   pair and the tree-sitter corpus take the new block names.

   *Done.* internal/checker/asm.go has three more tables:
   - **`386`:** `eax`, `ecx`, `edx` and `edi`, `xmm0` to `xmm7`
     under `xmm_reg`, and the modifiers `x` and `e` (step 7 dropped
     `l` and `h`).
     `esp`, `ebp`, `eip`, `esi` and `ebx` are refused, the last two
     with what to write instead. A 64-bit name, `rax`, is told the
     32-bit ones.
   - **`arm`:** `r0` to `r12` but for `r6`, `r7` and `r9`, `lr` as
     an output or a clobber only, `s0` to `s31` under `sreg` for an
     `f32` and `d0` to `d15` under `dreg` for an `f64`. Another name
     of a register, `ip` or `fp` or `r13`, is refused with its own.
     The float classes and registers depend on the target's core
     (decision 6): both on `linux/arm`, `sreg` alone on the M4 and
     the M33, none on the M0+. A target that is not an Arm takes
     both, since the block is not its own.
   - **`riscv32`:** `riscv64`'s registers at 32 bits, and no float
     class or register, with why.

   A register of the three holds 32 bits: a 64-bit integer, a
   `@bits` struct over one or a `u128` is refused with the halves to
   pass instead, and an `int`'s error says that a block written for
   amd64 passes it whole. The parser takes `386` as a block's name.
   The lowering that both backends share refuses a 32-bit target's
   block with the step that compiles it, 7, 8 or 9.

   Tested by:
   - err/asm.dx's `thirty_two_bits`, with each new error;
   - ok/asm.dx, whose every statement has the three new blocks,
     with its `u64` values in two halves and a new `word()` that six
     blocks assign;
   - `TestAsmTargets`, which checks ok/asm.dx for `linux/386`,
     `linux/arm`, `none/arm`, `none-cortexm33/arm`,
     `none-cortexm0p/arm` and `none/riscv32`, and the error that
     says what to add on three of them;
   - `TestAsmArmFloat`, the float classes and registers on each
     Arm core;
   - `TestAsm32Refused`, both backends' refusal for each 32-bit
     target;
   - the formatter's golden pair and the tree-sitter corpus, with
     the new block names.
7. **`linux/386`, both backends.** The lowering takes the `386` block
   as it takes the `amd64` one: Intel syntax (`-masm=intel` on the
   unit, `inteldialect` in the IR), the flags clobbered as on amd64,
   and no red zone, which the i386 psABI does not have. Test:
   internal/cgen/testdata/inlineasm.dx gains a `386` block in every
   function, in 32-bit registers: a `u64` passes as two halves where
   the function takes one (`swap64`, `add64`, `mulhi`), and `machine`
   reads `cpuid`'s vendor, saving `ebx` by hand since decision 5 refuses
   it. `TestCrossBuildRuns` already builds and runs the program for
   `linux/386` with both backends; the output must equal the host's.
   `TestAsmLowering`, `TestAsmLLVMLowering` and `TestAsmInIR` gain the
   C and the IR for `386`, `TestAsmCompilers` builds it with each of
   gcc and clang that is installed, and testdata/asmtrap.dx's `ud2`
   runs in `TestAsmTrap` for `linux/386`.

   *Done.* The lowering takes the `386` block as it takes the `amd64`
   one:
   - Intel syntax: `-masm=intel` on the C unit and `inteldialect` in
     the IR;
   - the flags clobbered, `"cc"` in C and `~{dirflag},~{fpsr},~{flags}`
     in the IR;
   - no step over a red zone;
   - a placeholder in 32 bits by default (`%k`, `${n:k}`), in 16 with
     `x`, and `_` in a register of 32 bits.

   **Decided while the user was away**, for review:
   - **No byte in `reg` on `386`, and no `l` or `h`.** Only `eax` to
     `edx` have a byte register, and `reg` may hand a block `esi` or
     `edi`, whose `%b` names nothing in 32-bit code, where gcc and
     LLVM would put a `u8` (GCC's `q` class is the one that avoids
     them). So the checker refuses a `u8` or an `i8` in `reg` on `386`,
     and the `l` and `h` modifiers there, with the fix: a `u32`, or a
     register named, `in("eax") x`, with `al` in the text. A `reg`
     class of the byte registers, Rust's `reg_byte`, is an open
     question.
   - **Backward numeric labels in an Intel-syntax block.** LLVM's
     Intel parser, which clang's assembler shares, reads `1b` as the
     binary number 1, so `jnz 1b` did not assemble under the LLVM
     backend, nor under the C one with clang, on `386` and on amd64
     alike. The `386` blocks of the test program were written to loop
     by arithmetic and `cmov`. #823 then fixed it for every block, as
     "Labels" below says.

   Tested by:
   - internal/cgen/testdata/inlineasm.dx, which gains a `386` block in
     every function. A `u64` goes in as two halves and comes out into
     two `u32` locals. The 64-bit blocks leave those at 0 and the `386`
     block leaves the `u64` at 0, so the function returns the two ORed. `add64` is an add and
     an add with carry, `swap64` swaps its halves, `clz` takes two
     `bsr` and a `cmov`, `popcount` adds bits by halves, and `mulhi`
     sums four products of halves that a new `mul32` takes in `edx`
     and `eax`. `machine` reads `cpuid`'s vendor, saving `ebx` by
     hand.
   - `TestCrossBuildRuns`, which now builds it for `linux/386` under
     both backends, runs it, and holds it to the host's output (CI).
   - `TestAsm386Lowering`, the C and the IR of a `386` block.
   - `TestAsmCompilers386`, the C unit of inlineasm.dx for
     `linux/386` compiled by `i686-linux-gnu-gcc` and by clang, where
     installed with the target's C library (CI).
   - `TestAsmTrap386`, asmtrap.dx's new `386` block, `ud2`, ending the
     program by a signal under both backends (CI).
   - `TestAsm32Refused`, which still refuses `arm` and `riscv32`.

   Locally, with no i686 C library, the IR unit of inlineasm.dx for
   `linux/386` was assembled by clang for i686 at -O0 and -O2.
8. **`linux/arm`, both backends.** The `arm` block is written in the
   unified syntax, which assembles as Thumb or as Arm. The C unit for
   `linux/arm` is Thumb-2 (`-mthumb`), and the step checks that the
   LLVM backend's code is in the same state, so that a block means
   the same under both. Explicit registers by their names `r0` to
   `r12`, `s0` to `s31` and `d0` to `d15`; the flags are `~{cpsr}`
   in the IR and `"cc"` in C. Test: inlineasm.dx gains an `arm`
   block in every function (`rev`, `clz`, the `adds`/`adc` pair for a
   `u64`, `umull` for `mulhi`, `vadd.f64` and `vadd.f32`). `machine`
   has no identification register to read from user mode on armv7,
   and returns true. `TestCrossBuildRuns` runs it under
   qemu-arm with both backends, against the host's output; the
   lowering tests and `TestAsmCompilers` gain `arm`, and asmtrap.dx's
   `udf #0` runs in `TestAsmTrap`.

   *Done.* The lowering takes the `arm` block for `linux/arm`:
   - a placeholder has no width to print, but for a d register, which
     is printed by its own name (`%P` in C, `${n:P}` in the IR):
     without it gcc and LLVM print the s register it begins with;
   - `sreg` is the constraint `t` and `dreg` is `w`, in C and in the
     IR, and an explicit `s` or `d` register is a float's;
   - `_` is held in a word of 32 bits, or in a `float` or a `double`
     for `out(sreg) _` and `out(dreg) _`;
   - the flags are `"cc"` in C and `~{cpsr}` in the IR;
   - no dialect and no step over a red zone.

   **The state.** The C unit is compiled with `-mthumb`
   (internal/target/cc.go). The IR names no triple and no features of
   its own: the driver's clang compiles it with the same flags, so its
   functions are Thumb too.

   Tested by:
   - internal/cgen/testdata/inlineasm.dx, which gains an `arm` block in
     every function, as the `386` ones are laid out: a `u64` in two
     halves, `rev` on each for `swap64`, `clz` on the high half and
     under `itt eq` on the low one, a loop that clears the lowest bit
     for `popcount`, `adds` and `adc` for a `u64`'s sum, `umull` in
     `mul32`, which `mulhi` sums, `vadd.f64` and `vadd.f32` in `dreg`
     and `sreg`, `d1` and `d2` named, and numeric labels. `machine`
     writes 1 through `lr`, which a block may write and not read.
   - `TestCrossBuildRuns`, which no longer leaves the program out for
     `linux/arm`: it builds it under both backends, runs it under
     qemu-arm and holds it to the host's output (CI).
   - `TestAsmArmLowering`, the C and the IR of an `arm` block.
   - `TestAsmInIR`, now for `386` and `arm` too.
   - `TestAsmCompilersArm`, the C unit of inlineasm.dx for `linux/arm`
     compiled by `arm-linux-gnueabihf-gcc` and by clang, where
     installed with the target's C library (CI).
   - `TestAsmTrapArm`, asmtrap.dx's new `arm` block, `udf #0`, ending
     the program by a signal under both backends (CI).
   - `TestAsmArmThumb`, cmd/deox/testdata/asmthumb.dx, whose `cbz` Arm
     state has not: it builds and runs under both backends (CI).
   - `TestAsm32Refused`, which still refuses `none/arm` and `riscv32`.

   Locally, with no armhf C library: the IR unit of inlineasm.dx for
   `linux/arm` was assembled by clang for armv7 in Thumb at -O0 and
   -O2; the program without its two `dreg` functions was built for a
   Cortex-M4 with step 9's refusal lifted by hand, and printed the
   host's lines under `qemu-arm -cpu cortex-m4` with both backends;
   and the C of the two `dreg` blocks was compiled by clang for armv7
   and gave the host's sums under qemu-arm.
9. **The Cortex-Ms and `none/riscv32`, both backends.** `none/arm`
   takes the `arm` block of step 8 for each core (decision 2), and the
   float classes the core has: `s0` to `s31` for f32 on the M4 and the
   M33, none on the M0+, where a block in the classes refused by step
   6 never reaches the backend. ARMv6-M has no `clz`, no `umull` and
   only the registers `r0` to `r7` for most instructions, so the
   program's blocks for the M0+ loop instead, as the riscv64 ones do
   for Zbb. `none/riscv32` takes a `riscv32` block: the riscv64 rules
   on 32-bit registers, and no `freg`, since `rv32imac` has soft
   floats. Test: inlineasm.dx, with its `arm` and `riscv32` blocks,
   built by both backends for each core and for `none/riscv32`, prints
   what the host prints, under `qemu-arm -cpu cortex-m4`, `cortex-m33`
   and `cortex-m0` and under `qemu-riscv32`, as `TestArmAtomics` runs
   atomics.dx; the M0+'s run needs libgcc's division, so it is CI's.
   `TestFreestanding` gains the program for each `none` case.

   *Done.* The lowering takes a Cortex-M's `arm` block as it takes
   `linux/arm`'s, and a `riscv32` block as a riscv64 one, with `_` in
   a word of 32 bits and no float register. Neither backend refuses a
   block any more.

   **The test program is not inlineasm.dx**, as the step first said,
   since the checker holds every block of a file to the core it is
   built for:
   - its `arm` blocks for `fadd` and `twice` are in `dreg`, which the
     M4 and the M33 do not have (decision 6), so the file does not
     check for a Cortex-M;
   - one `arm` block serves every core (decision 2), and the M0+'s
     ARMv6-M lacks what step 8's blocks use: `clz`, `umull`, `it`, and
     the instructions that leave the flags alone.

   So cmd/deox/testdata/freestanding/asm.dx holds the program's
   functions without the two float ones, with `arm` blocks written in
   what ARMv6-M has, which the M4 and the M33 assemble too, and
   `riscv32` blocks in rv32imc. `clz` and `popcount` loop, `mul32`
   shifts and adds on arm and uses `mulhu` on rv32, and a carry on rv32
   is `sltu`'s. asmfpu.dx holds a float in `sreg` and in named s
   registers, for the M4 and the M33.

   Tested by:
   - `TestFreeAsm`, which builds asm.dx under both backends for the
     M4, the M33, the M0+, `none/riscv32` and the three ESP32 chips,
     runs each under qemu's CPU of it, and holds it to inlineasm.dx's
     lines; and asmfpu.dx on the M4 and the M33. The M0+'s link needs
     the bare-metal libgcc, so its run is CI's.
   - `TestAsm32Compiled`, the C and the IR of an `arm` and a `riscv32`
     block for each `none` target, in place of `TestAsm32Refused`.

   `TestFreestanding` is left as it was: `TestFreeAsm` covers each
   `none` case it would have added.
10. **A firmware block, and the persona page.** The Cortex-M and
    RISC-V firmware of docs/microcontrollers.md, step 4, reads a
    register that no store reaches: blink.dx gains a function that
    reads `PRIMASK` with `mrs` on the Cortex-Ms and `mstatus` with
    `csrr` on the C3, and masks interrupts around its count with
    `cpsid i` and `cpsie i`, or `csrci` and `csrsi`. Test:
    `TestCortexMBlink` and `TestRV32VirtBlink` run it on
    `qemu-system-arm` (`mps2-an505`, `microbit`) and
    `qemu-system-riscv32 -M virt`, under both backends, and it must
    print the mask it set. This step sets the status above to built
    and updates the system persona's "not yet a fit if" line in
    htdocs/personas.html (`#system-not-yet`), which names this gap.

    *Done.* cmd/deox/testdata/freestanding/blink.dx has three
    functions in inline assembly, each with an `arm` and a `riscv32`
    block: `masked` reads the interrupt mask, `PRIMASK` by `mrs` or
    `mstatus`'s MIE bit by `csrr`; `mask` is `cpsid i` or
    `csrci mstatus, 8`; `unmask` is `cpsie i` or `csrsi mstatus, 8`.
    Its main masks interrupts around the count, reads the mask while
    it is set and after it is lifted, puts the mask back as reset left
    it, and prints the two readings as `masked true false`. Tested by
    `TestCortexMBlink`, on `mps2-an505` for the M33 and on `microbit`
    for the M0+, and by `TestRV32VirtBlink`, on qemu's riscv32 `virt`
    machine in machine mode, each under both backends: the line must
    be among what the firmware prints.

    **A bug of step 3, found here.** Under the LLVM backend the
    firmware first printed `masked false false` on the M33 and
    `masked true true` on rv32: `nomem` was the call's `memory(none)`,
    under which LLVM takes two identical calls for one, `sideeffect`
    or not, so the three reads of the mask were a single one. `nomem`
    is now `memory(inaccessiblemem: readwrite)`, and `readonly`, which
    was `memory(read)` and merged the same way, says nothing in the
    IR, as in C. Held by
    `TestAsmLLVMLowering` and by the firmware's line on every CPU.

## A whole function in assembly

Issue: [#963](https://github.com/poolpOrg/deox/issues/963). Designed
here first, for the user's review. The user took every recommendation
of "Choices for the user" at its end (2026-12-06), so what this section
proposes is what is being built, in the steps of its "How it would be
built".

### Why a block is not enough

An `asm` block sits inside a function the compiler wrote: there is a
frame around it, registers it saved on the way in, a return it will
make on the way out. Three things cannot be written that way, because
they are about the frame itself:

- **A context switch.** It saves the registers the calling convention
  says a function keeps, into one context, loads another's, and
  returns on a different stack to a different caller. A compiler's
  prologue would save some of them first, to a frame that is about to
  be left.
- **An interrupt entry.** The CPU jumps there with whatever the
  interrupted code had in every register, on whatever stack. It must
  save all of them before one is touched, call the handler, restore
  them, and leave with `iretq`, `eret` or `mret`, not `ret`.
- **A boot stub**, which runs before there is a stack.

The standard library's runtime has all three kinds, in C's top-level
`__asm__` (`dx_ctx_switch` in internal/cgen/runtime), and the boot
test has them in `.S` files beside its deox
(cmd/deox/testdata/freestanding/boot: 95 lines for amd64, 27 for
arm64, 38 for riscv64). docs/freestanding.md lists it under what is
missing: "No interrupt calling convention. The entry stub is assembly
that saves the frame and calls a deox function". A program in deox
that needs one of these today writes a `.S` file, in AT&T syntax on
amd64 where its `asm` blocks are Intel's, declares the function
`extern "c"`, and nothing checks the two against each other.

### The idea

A function declared with a calling convention and no deox body, whose
body is `asm` blocks:

```
/// What a C function keeps, on amd64. The offsets are asserted: the
/// compiler refuses the struct if its layout is another.
@c @size(56) struct Ctx {
    @offset(0) rsp: u64
    @offset(8) rbx: u64
    @offset(16) rbp: u64
    @offset(24) r12: u64
    @offset(32) r13: u64
    @offset(40) r14: u64
    @offset(48) r15: u64
}

/// Saves the registers a C function keeps into from, loads to's, and
/// returns on to's stack.
extern "c" fn ctx_switch(from: *mut Ctx, to: *Ctx) asm {
    amd64 {
        "mov [rdi + 0], rsp"
        "mov [rdi + 8], rbx"
        "mov [rdi + 16], rbp"
        "mov [rdi + 24], r12"
        "mov [rdi + 32], r13"
        "mov [rdi + 40], r14"
        "mov [rdi + 48], r15"
        "mov r15, [rsi + 48]"
        "mov r14, [rsi + 40]"
        "mov r13, [rsi + 32]"
        "mov r12, [rsi + 24]"
        "mov rbp, [rsi + 16]"
        "mov rbx, [rsi + 8]"
        "mov rsp, [rsi + 0]"
        "ret"
        options(switches)
    }
    arm64 { ... }
}

/// The timer's entry: every register saved, the handler called, every
/// register restored.
extern "interrupt" fn timer_entry() asm {
    amd64 {
        "push rax"
        ...
        "call {handler}"
        ...
        "pop rax"
        "iretq"
        handler = sym(on_timer)
    }
}

@export("on_timer") fn on_timer() { ticks += 1 }
```

- **The spelling is `extern "CONVENTION" fn ... asm { blocks }`.**
  `extern "c" fn` already declares a function whose body is elsewhere
  and whose convention is C's; this is the same declaration with the
  body given, in assembly. A deox body after `extern` stays refused, as
  it is. The convention is the first thing the declaration says, which
  is what #963 asks ("its own calling convention stated").
- **Two conventions.** `"c"`: the target's C ABI, so the function is
  called from deox as any `extern "c"` function is, inside `unsafe`,
  and from C. `"interrupt"`: entered by the CPU, with no parameters
  and no result; it is not called, only named (below), and it ends as
  the architecture ends an interrupt.
- **The blocks** are an `asm` statement's: one per architecture, each
  at most once, every block checked whatever the target and the
  target's compiled, the same error for a target with no block.
  Templates are Intel syntax on amd64, as in a block.
- **No operands.** `in(reg) x` and `out(reg) y` ask the compiler to
  move values in and out around the block, and here there is nothing
  around it. The parameters are where the convention puts them, and
  the template names registers itself.
- **Two kinds of placeholder,** both resolved when the program is
  built, neither a register: `name = sym(f)` is the symbol of a
  function or a package-level value that has a C symbol (`@export`),
  and `name = const(e)` a constant expression of an integer type: a
  `const` of the package, a size of a table. An entry cannot do
  without the first: it must call its handler. (Both are open
  questions for blocks, above; this would settle them for whole
  functions only.)
- **Offsets.** A switch must agree with a struct on where each
  register is kept. deox has no expression for a field's offset today;
  what it has is the assertion, `@offset(n)` on a field of a `@c`
  struct, which the compiler checks against the layout it computes
  (docs/layout.md). So the struct states its offsets, the template
  writes the same numbers, and a field that moves is an error at the
  struct. An expression for a field's offset, usable in `const`, would
  let the template take them from the struct instead; it is choice 3's
  second half.

### What the compiler emits, and what it does not

For such a function the compiler emits its symbol, with what the
attributes on it say (`@export("name")`, `@section(".text.boot")`,
`@align(n)`), and the template. Nothing else:

- no prologue and no epilogue, no frame, no saved register;
- no `ret`: the template ends the function, or does not;
- no stack check, and no step over the red zone;
- no landing pad for control-flow enforcement (`endbr64`, `bti c`):
  a function that is reached by an indirect call writes its own;
- no copy of a parameter and no drop: its parameters are of types
  with C's representation, which own nothing.

It is never inlined and never removed, and both backends emit the same
bytes for it.

### What the checker checks

It cannot read instructions. It checks what the declaration says:

- **The signature**, under `"c"`: every parameter and the result have
  C's representation, as `extern "c"` and `@export` already ask.
  Under `"interrupt"`: no parameters, no result.
- **The blocks**: an architecture named twice, an unknown one, a
  target with none, as for a block.
- **`sym`**: the name is a function or a package-level value with a C
  symbol; a function named so is one with C's representation.
  `sym(f.unchecked)` names a second entry of an `@export @nopanic`
  function, `NAME_unchecked`, that calls its body without the check
  that its bound is there below the stack pointer: for assembly that
  runs it on a stack it accounts for itself, as an interrupt's own
  stack is (#2447). It is for a freestanding target: on one with tasks
  a call from assembly is entered as a C callback is, which may move it
  onto a task's stack, the one stack whose check it would skip, so it
  is refused there. Any other function, or another name after the dot,
  is refused too (internal/checker's and cmd/deox's
  `TestAsmUnchecked`).
  **`const`**: the expression is a constant of an integer type.
  Every placeholder in a template is one of them, and each is used.
- **Clobbers against the convention.** A block may state
  `clobber("rax", "rcx", "r11")`, as an `asm` block does. Under `"c"`
  each must be a register the C ABI lets a function change; one it
  must keep (`rbx`, `x19`, `s1`) is refused, with the registers it may
  change listed. Under `"interrupt"` there is none: an entry keeps
  every register. A context switch changes the kept registers on
  purpose, to those of another context; it states so with
  `options(switches)`, and the checker then refuses a `clobber` of a
  kept register no more than it can check the rest. The list is a
  statement of intent that the author can be wrong about; it is what a
  reader, and a reviewer, has to hold the template to.
- **Options**: `noreturn` for a function that does not come back (a
  boot stub's jump to the kernel), `switches` as above. The options of
  a block that are about the code around it (`nomem`, `readonly`,
  `nostack`, `preserves_flags`) mean nothing here and are refused.
- **Effects** are what is written on the declaration, as for any
  `extern "c"` function: a promise, kept by the author. One effect
  needs more than a promise: a `@nopanic` function has a bound on its
  stack, summed over what it calls, and the stack a function with no
  frame uses is not known to the compiler. Until it is stated
  (choice 7) such a function is refused under `@nopanic`.
- **Registers.** The checker's tables of each architecture's
  registers, with their other names and the float classes each core
  has, serve for a clobber list as they do for a block. What a block
  may not name does not carry over: `rbx`, `x19`, `r7` and the stack
  pointer are refused in a block because the compiled function around
  it keeps them, and a function with no frame names all of them, the
  stack pointer first.
- **Use.** A `"c"` function is called inside `unsafe`. An
  `"interrupt"` function cannot be called; `sym` names it, a table of
  vectors holds its address as a C function pointer, and `@export`
  gives it a name the linker script can use.

Labels in such a template may be named: the function is never
inlined or duplicated, which is what made a named label unsafe in a
block. A named label is local, printed with the assembler's local
prefix (`.L`) so that it stays out of the symbol table. A numeric one,
`1:` and `jnz 1b`, is renamed as in a block, since LLVM's Intel reader
takes `1b` for a binary number (#823); a block's copies are told apart
by a number the compilers supply, which a top-level assembly has no
way to print, so here the name comes from the function's symbol.

### What is refused

A generic function, a method, a closure; a deox body beside the
blocks; operands; a parameter or a result without C's representation;
`@inline`; a call of an `"interrupt"` function; a convention other
than the two; and, as for blocks, a build for WebAssembly, which has
no registers to name.

### Calling compiled code from an entry

An interrupt entry that calls compiled code, a handler written in deox
by its `@export` symbol or the runtime's `runtime.dx_context_switch`
(docs/freestanding.md, "Preemption"), calls it as C calls a function,
in the middle of code that did not expect the call. So the entry:

- **saves first what a function may change**, which the interrupted
  code still needs: on a Cortex-M the core has pushed r0 to r3, r12,
  lr, pc and the status word; on RISC-V the entry saves ra, t0 to t6
  and a0 to a7 itself, with mepc;
- **calls with the stack aligned** as the convention asks: 8 bytes on
  a Cortex-M (AAPCS), which the core's frame leaves it, so that an
  entry that pushes an odd count of words pushes one more; 16 on
  RISC-V, which a frame of a multiple of 16 bytes keeps;
- and, where the handler may use the floating-point registers, saves
  those (docs/freestanding.md, "Floating-point and vector registers in
  an entry").

cmd/deox/testdata/freestanding/irqswitchdx's two entries are the
examples: PendSV on the M33, which pushes r4 to r11, the return word
and one word more before its call, and the machine timer's entry on
riscv32.

### Floating point in an entry

What an entry saves of the floating-point registers, per architecture
(#1057 step 5). The compiler adds nothing: the entry is written as it
runs.

- **Cortex-M33** (and any Cortex-M with a unit: `-mfloat-abi=hard`).
  The core saves `s0` to `s15` and FPSCR itself, lazily: on entry it
  leaves room for them where the interrupted code had used the unit,
  and fills it only when the handler first touches one. Bit 4 of the
  return word in `lr`, clear, says it had. A switch keeps `s16` to
  `s31`, which a function keeps, with the other registers it saves:

  ```
  "tst lr, #0x10"
  "it eq"
  "vpusheq {{s16-s31}}"
  "push {{r4-r11, lr}}"
  ...  the switch: the other context's stack
  "pop {{r4-r11, lr}}"
  "tst lr, #0x10"
  "it eq"
  "vpopeq {{s16-s31}}"
  "bx lr"
  ```

  Each context keeps its own return word, so a context that never
  used the unit is resumed with no `vpop`. A context's first frame
  gives `0xFFFFFFF9`, bit 4 set. The `vpush` of the first context that
  used the unit is the handler's first touch, which makes the core
  fill the room it left first. All of this rests on FPCCR.ASPEN being
  1, its value at reset, which the boards leave: with it 0 the core
  never stacks the unit's registers and bit 4 is always set, and the
  entry would have to save `s0` to `s15` and FPSCR itself.
- **riscv32** (the ESP32-C3's and qemu's virt targets): built with
  `-march=rv32imc` or `rv32imac`, soft float. A float lives in the
  integer registers, which the entry saves already, so there is
  nothing more to save. A hard-float riscv32 (`F` or `D`, which no
  target here has) would save `ft0` to `ft11`, `fa0` to `fa7` and
  `fcsr` in the entry and `fs0` to `fs11` in a switch, testing
  `mstatus.FS` (not off, not clean) where the M33 tests bit 4.
- **amd64, arm64, riscv64** (the boot kernels): the boot test's three
  entries save what a handler may change, with `fxsave` on amd64, `q0`
  to `q7` and `q16` to `q31` on arm64, and `ft0` to `ft11` and `fa0` to
  `fa7` on riscv64. A switch between contexts there would also keep
  what a function keeps (`d8` to `d15` on arm64, `fs0` to `fs11` on
  riscv64), as the M33's does.

cmd/deox/testdata/freestanding/irqswitchfp is the M33's: two contexts
each keep eight `f32` sums live across a call, in `s16` to `s31`, and
check them every round while the timer switches them about 600
times. With the `vpush` and `vpop` taken out of its PendSV, 281 to 283
rounds come out wrong; with them, none (`TestCortexMBlink`, both
backends).

### Targets

Each architecture inline assembly has: `amd64`, `arm64`, `riscv64`,
`386`, `arm` (on `linux/arm`, and in Thumb on the Cortex-Ms) and
`riscv32`. `"interrupt"` means, on each, what the architecture's own
entry is: an `iretq` frame on amd64 and an `iretd` one on 386,
`eret` on arm64, `mret` or `sret` on RISC-V, and on 32-bit Arm the
banked-register entry of the A profile. A Cortex-M needs none: its
CPU stacks the registers itself and a handler there is an ordinary C
function, so on `none/arm` `"interrupt"` is refused with that
sentence, and the example is the context switch a PendSV handler
makes, under `"c"`.

### Lowering

As the asm lane, which built both backends' blocks, would write it:

- **The C backend** writes a top-level `__asm__` in the package's
  unit, as the runtime does for its own switch: the symbol's
  directives, the template, and a C prototype for callers. Not
  `__attribute__((naked))`: clang has it on all seven targets, gcc on
  x86, arm and riscv and, to verify, not on aarch64, where it is
  ignored with a warning; and a naked function may still be given
  code by the compiler when it does not optimise. A top-level
  assembly holds with both compilers on every target, and the function
  is exactly what was written.
- **The LLVM backend** writes module-level assembly and a declaration.
  (As built in step 2, it did not need to: an LLVM build has a C unit
  beside its IR, and the function is emitted there, the same text as
  under the C backend.)
- **`sym`** prints the C symbol, and only an exported one has a symbol
  the assembler can see: a deox function is otherwise a `static` C
  function under a name of the compiler's making, with a suffix per
  instance, and another name again in the IR. So `sym` takes what
  `@export` names. **`const`** prints the number.

What the lowering has to get right, each a trap met in #736 or in the
runtime:

- **Intel syntax.** `-masm=intel` is a flag on the whole C unit, set
  when the unit holds an `asm` block, and it changes how a top-level
  assembly is read too: a unit with a whole function gets the flag.
  LLVM's module assembly is AT&T unless the text switches with
  `.intel_syntax noprefix` and back, which is safe there since no
  operand is printed into it.
- **Thumb.** The units for `linux/arm` and the Cortex-Ms are compiled
  with `-mthumb`, and the IR names no triple. The emitted text states
  `.syntax unified`, `.thumb`, `.thumb_func` and the symbol's
  `%function` type itself: without them the symbol's low bit is clear,
  and a vector-table entry, or a `bx` to it, faults. One `arm` body
  for every core stays in the subset the M0+ assembles (ARMv6-M: the
  flag-setting forms, no `cbz`, no `it`), as the blocks' test does.
- **The stack check.** The generator puts its check first in every
  function it cannot prove needs none. A function with no frame gets
  none.
- **The red zone.** A function called normally owns the zone below
  its own stack pointer. An interrupt entry needs the code it
  interrupts to have been built without one, which is the
  freestanding targets' doing, not this function's: `-mno-red-zone`
  for the C units, and `noredzone` on every function of the LLVM
  backend's IR, which a flag of clang's does not reach (#2479).
- **No debug information.** No `#line`, `.loc` or `.cfi` reaches a
  top-level assembly; a debugger sees the symbol and no source lines
  unless the template writes the directives.
- **Wide vector registers.** gcc clears the upper halves of `ymm`
  registers for the code it compiles only when it optimises (#974); a
  template that uses them clears them itself.

### Alternatives not taken

- **An attribute on an ordinary function**, Rust's
  `#[unsafe(naked)]`: `@naked fn f(...) { unsafe { asm { ... } } }`.
  It reuses the statement, and it leaves a deox function body in
  which exactly one statement is allowed and its operands are not,
  with the calling convention implied rather than stated.
- **Assembly files only**, Go's way and today's. They work. They are a
  second language in a second syntax, their symbols and offsets are
  kept in step by hand, and they are the persona's gap as #963 words
  it.
- **An `"interrupt"` convention for deox functions**, as Rust's
  `extern "x86-interrupt"` is: the compiler would write the entry.
  It asks both backends for a per-target frame and LLVM for an ABI
  the C backend has no word for; the stub in assembly calling an
  ordinary function is twenty lines and is what kernels do.

### How it would be built

Each step is one pull request, with its tests.

1. **Syntax and the checker**, in both front ends and the editors'
   grammar: `extern "c" fn ... asm { }` and `extern "interrupt" fn`,
   the checks above but `sym` and `const`. Tests: an err file with
   each refusal; the two front ends agree; `deox fmt` prints it.

   *Done.* `FuncDecl.Asm` holds the blocks of a function written
   `fn ... asm { }`, read by both parsers and printed by both
   formatters as an `asm` statement's are; the tree-sitter grammar
   takes it. internal/checker/asmfunc.go holds the declaration to what
   this section says: the convention stated, `"c"` or `"interrupt"`
   (an entry has no parameters and no result, and a call of one is
   refused); a top-level function, not generic, not variadic, without
   `@inline`, and without `@nopanic` or `@realtime`; one block per
   architecture and one for the target; no operands; options
   `noreturn` and `switches` only; a `clobber` of a register C's
   convention keeps refused unless the block says `switches`, any
   clobber refused in an entry, and a register the compiled code
   around a block keeps for itself (`rbx`, `x19`, the stack pointer)
   nameable here. A `{name}` in a template is refused until step 3
   gives it `sym` and `const`. In this step neither backend emitted
   such a function: a program that declared one checked, and a build
   of it was refused by name, saying to keep the `.S` file for now,
   rather than built without it; step 2 emits it. Tested by internal/checker/testdata/err/asmfunc.dx,
   every refusal above; `TestAsmFunc` in internal/parser; the golden
   pair asmfunc of internal/format, which the comparison of the two
   formatters reads too; and a case of the grammar's corpus.
2. **Both backends, amd64 and arm64, `"c"`.** Test: a program that
   runs two contexts on two stacks, each switching to the other a
   thousand times, with every kept register holding a value it checks
   after each switch; natively on amd64, and on arm64 where the
   suite already runs it. The C compilers for `386` and 32-bit Arm
   exist only in CI, so those two are tested there (step 5).

   *Done*, with one finding that changes where the test runs. A
   function written in assembly under `"c"` is emitted for amd64 and
   arm64 (internal/cgen/asmfunc.go): a top-level `__asm__` in the C
   unit of its package, the symbol's directives, its label and the
   target block's template line for line, and nothing else. The unit
   carries the mark that makes the build pass `-masm=intel` on x86,
   without which the assembler refuses the template. A build with the
   LLVM backend has a C unit beside its IR, and the function goes
   there too, so both backends emit the same text and no module-level
   assembly was needed. Callers reach it by the prototype an
   `extern "c"` declaration gives. An interrupt entry, and a `"c"`
   function built for another architecture, are still refused by
   name. (riscv64 and the interrupt entry were added in step 4's
   first part.)

   **The finding: a context switch belongs to a freestanding
   program.** Under the hosted runtime deox code runs on tasks'
   stacks that the scheduler manages, and a call of any `extern "c"`
   function is made through the runtime, on the system stack, as a
   call into C is. A function that swaps stacks underneath that is
   swapping the wrong one: the first version of the test, hosted,
   stopped after one switch. In a freestanding build
   (docs/freestanding.md) the call is a plain call and the stack is
   the program's own, which is the setting #963 is about, a kernel's
   switch. So the test is freestanding, built for `none/amd64` and
   `none/arm64`. Whether a function written in assembly should be
   called directly under the hosted runtime too, as the program's own
   leaf code and not as C, was put to the user, whose answer is
   below.

   Tested by cmd/deox/testdata/freestanding/switch.dx in
   `TestFreestanding`, under both backends, natively on amd64 and
   under user-mode QEMU on arm64: main and a worker on a stack of its
   own switch to each other a thousand times, the worker summing as
   it goes and main checking after every switch that the worker ran
   once more and that what it kept in its own locals is what it left;
   it prints the counts and the sums. The registers are not set and
   read one by one, as the plan said: the program's own locals, which
   the compilers keep in those registers and on the two stacks, are
   what would be wrong if the switch lost one. A subtest holds the two
   refusals.

   **Decided: direct calls** (the user, 2026-12-06: "Direct calls").
   A call of a function written in assembly is a plain call under the
   hosted runtime too, made where the caller runs, on its task's
   stack: the function is the program's own code and not C. Its
   author answers for the stack it uses, which is a task's and not
   the thread's, and for not blocking the thread, as for everything
   else an `unsafe` block claims. A leaf that reads a register no
   longer pays for a change of stacks, and a context switch leaves
   from the stack it will come back to. A call through a pointer, the
   function used as a value of its `extern "c" fn` type, is still a
   call through a C pointer, on the thread's stack: the pointer does
   not say what it points at.

   *Done*, in both backends, which share the C that makes the call
   (`asmDirectCall` in internal/cgen/asmfunc.go). Tested by
   cmd/deox/testdata/asmswitch.dx in `TestAsmFuncSwitch`, the hosted
   version of the program above, natively on amd64 and arm64 under
   both backends: main, on its task's stack, and a second context on
   a stack of its own switch to each other a thousand times, main
   checking after every switch a counter the other context adds to
   and its own locals. The second context is written in assembly as
   well, and calls the switch through a register: compiled deox code
   checks its stack against its task's, and that stack is no task's.
   Two contexts in assembly would switch correctly from the thread's
   stack as well, so the program also asks a function written in
   assembly for the stack pointer and asserts that it is beside
   main's locals: with the call made as a call into C that assertion
   fails.

   **A session of `deox repl` refuses a function written in
   assembly**, by name, where it is declared, and goes on without it:
   each input is a unit of its own, and each would define the
   function again. `TestRepl` holds it.
3. **`sym` and `const`.** Test: an entry that calls its handler by
   `sym`; a `sym` of a function without a C symbol refused; a `const`
   that is not a constant refused. If choice 3's second half is
   taken, the switch's offsets come from its struct here, tested by
   moving a field.

   *Done*, without the offsets, which the user's answer left out of
   #963. A block of a function written in assembly may end with
   `name = sym(f)` and `name = const(e)` lines, and its template names
   them as `{name}`; the build prints the symbol or the number in its
   place. Both parsers, both formatters and the grammar read the two
   lines; `const` is a keyword and is taken here as `in` is.
   - **`sym`** takes a name, of the package or of an imported one: a
     function or a package-level value that `@export` names, whose
     symbol is the exported name and not the deox one; or an
     `extern "c"` or `extern "interrupt"` function, whose symbol is
     its own name, a function written in assembly among them. Anything
     else is refused, saying that a deox function is compiled under a
     name of the compiler's making and that `@export` gives it one.
     The symbol is printed as the C compiler spells it, with the
     leading underscore of Apple's systems.
   - **`const`** takes an integer the build knows: an expression of
     numbers, folded exactly, or the name of a `const` of a package,
     computed as an array's length is. An expression that mixes the
     two is not taken; a `const` of the package says it. The number is
     printed in decimal.
   - **Checked:** each line has a name, a name is given once in a
     block, every `{name}` of the template is one of them and each is
     used, and a `{name:w}` is refused, a modifier being a register's
     width. A block inside a function still takes neither, and says
     where they belong.

   Tested by cmd/deox/testdata/freestanding/symconst.dx in
   `TestFreestanding`, under both backends, natively on amd64 and
   under user-mode QEMU on arm64: a function in assembly that calls a
   handler written in deox by its exported name, one that reads an
   exported value, and one that jumps to another function written in
   assembly, with a number from a `const` and one from an expression.
   internal/checker/testdata/err/asmfunc.dx holds each refusal,
   `TestAsmFunc` the parse, and the formatter's golden pair and the
   grammar's corpus the two lines. The program is freestanding, the
   setting #963 is about and where the suite runs arm64.

   **In a hosted program**, an exported function is entered as a
   callback is (SPEC §9): its C face asks the runtime to run it on the
   task's stack, which a call from C, on the thread's stack, needs. A
   function written in assembly is called where its caller runs, so
   its `call {handler}` reaches that entry on the task's stack
   already, and the entry runs the function in place. It told the two
   apart by whether the task had a call into C open, which was wrong
   in one case: a callback from C that calls a function in assembly
   that calls an exported one. A call into C is open underneath, the
   entry took the call for one from C, and ran the function from where
   the task's stack stood when it left for C, over the callback's own
   frames. Found by the test below, where `qsort` then left its array
   unsorted. The entry now asks which stack it is on
   (`dx_callback_enter` in the runtime): on the task's own, it runs
   the function in place, whatever is open underneath.

   Tested by cmd/deox/testdata/asmsym.dx in `TestAsmFuncSym`, natively
   on amd64 and arm64 under both backends: `tick` calls its handler
   from main, and from a comparison function that `qsort` calls, which
   checks its own locals after each call; the array is sorted and the
   handler ran once a comparison.
4. **`"interrupt"`, and the boot test without its `.S` files.** The
   boot test's entry and its early stack are written in deox; the
   three `.S` files go. It gains a timer and an entry for it, which no
   test has today (the firmware tests only mask interrupts): the
   machines it boots have a LAPIC, the generic timer and a CLINT, and
   nothing sets them up yet, so this step writes that too. Test: the
   kernel boots under QEMU on amd64, arm64 and riscv64 as it does
   today, takes timer interrupts through an entry written in deox, and
   counts them. No download is needed for any of it, to verify for the
   timers.

   *In parts. The first is done:* what the boot test needs of the
   compiler before its files can go.
   - **riscv64**, brought forward from step 5 since the third `.S`
     file is its: a function written in assembly is emitted there as
     on the other two. The step-2 and step-3 programs have riscv64
     blocks and run under user-mode QEMU in `TestFreestanding`, under
     both backends: the switch saves `ra`, `sp`, `s0` to `s11` and
     `fs0` to `fs11`.
   - **An interrupt entry is emitted**, as a function under C's
     convention is: both are the symbol and the text that was written,
     and what differs is what the checker holds each to (no
     parameters, no clobbers, never called). Nothing runs one yet;
     the boot test's timer will.
   - **`@section` on a function written in assembly** places it:
     `.pushsection NAME, "ax"` in place of `.text`. A kernel's entry
     goes where its linker script wants it.

   Tested by `TestAsmFuncEmitted` in internal/cgen, which holds the
   emitted text on the three architectures (the section, the label, a
   `sym`, a `const`), and by the two programs above. 32-bit targets
   are still refused by name.

   *The second part is done:* the boot test has no `.S` file. Each
   kernel's entry is `_start` in its boot_ARCH.dx, an `extern "c"`
   function written in assembly, placed in `.text.boot` by `@section`,
   with `options(noreturn)`; the linker script's `ENTRY(_start)` finds
   it by its name, which is its symbol. What the three files held
   besides instructions is deox too:
   - **The early stack** is an exported array of a megabyte, aligned
     to 16, which lands in `.bss`; the entry names it by `sym` and
     adds its size.
   - **The multiboot headers** of the amd64 kernel are an array of
     nine `u32` in `@section(".multiboot")`, their checksums written
     as the numbers they are; the GDT is an array of three `u64`, and
     the six bytes `lgdt` reads are written by the entry, since a
     value's address is not a constant an initialiser can hold.
   - **The 32-bit start of the amd64 kernel** is in the same function:
     the template says `.code32`, and `.code64` after the far jump,
     which is written as its bytes (`.byte 0xea`, `.long 2f`,
     `.word 8`), which every assembler reads the same; whether gas
     and clang agree on an Intel-syntax spelling of a far jump to a
     label was not tried. Absolute addresses are `offset {name}`.
   - **The host's `host_main`**, in C, is declared `extern "c"` and
     named by `sym`; the arm64 entry calls the deox half's `mmu_on`
     the same way.

   Tested by `TestBoot`: the three kernels boot under QEMU and print
   what they printed, with no assembly file compiled or linked.

   *The last part is done:* each kernel takes timer interrupts through
   an entry written in deox. `timer_entry` in each boot_ARCH.dx is an
   `extern "interrupt"` function: it moves to a stack of its own, the
   kernel's `irq_stack`, leaving on the interrupted one only the two or
   three registers it needs for the move. There it saves the registers a
   function under C's convention may change, the vector and
   floating-point ones among them since the handler is compiled code that
   may use them. It calls the handler by `sym` between
   `runtime.dx_interrupt_enter` and `runtime.dx_interrupt_leave`, which
   give the handler's checks that stack's limit (docs/freestanding.md,
   "An interrupt's stack", #2447). Then it restores them, takes the
   interrupted stack back and returns as the architecture returns from
   an interrupt. The handler, `on_timer` in
   kernel.dx, is an exported deox function: it counts the interrupt
   and has the machine raise the next. main takes three and goes on.
   - **riscv64**: `stvec` points at the entry, and the firmware raises
     the supervisor timer interrupt when asked through SBI's
     `set_timer`, which the handler asks again.
   - **arm64**: `VBAR_EL1` points at a table of sixteen vectors, laid
     out in the function that sets it, whose sixth branches to the
     entry; the EL1 physical timer is interrupt 30 of the machine's
     GICv2, which the deox half turns on, and the handler takes the
     interrupt from the GIC, sets the timer again and tells the GIC it
     is done.
   - **amd64**: gate 32 of an interrupt table names the entry; the
     interval timer raises it through the two interrupt controllers,
     which the deox half sets up over its port I/O. The entry saves
     the vector state with `fxsave`. The plan named the LAPIC's timer.
     The interval timer was taken because this is a boot test, there
     to show that an interrupt entry written in deox runs, and not a
     kernel's choice of timer: the LAPIC's registers are at 4 GiB less
     18 MiB and the boot code maps the first GiB. Nothing in the
     language stands in the way; the LAPIC's timer needs one more
     page-table entry and the same entry.
   The functions that touch a control register, set the vector, arm
   the timer, mask interrupts or wait for one are functions written
   in assembly too, of two or three instructions each.

   Tested by `TestBoot`, which now builds each kernel under both
   backends and boots both: the serial port must say "3 timer
   interrupts taken" between the listing and the panic, and main only
   gets there once the handler has run three times. No other
   interrupt or exception has an entry: one that arrived would stop
   the kernel, which the test's timeout would report.
5. **riscv64, `386`, `arm` and `riscv32`**, and the Cortex-Ms'
   switch. The step-2 program on each: `linux/386` and `linux/arm`
   under the user-mode QEMU the 32-bit steps use. A PendSV switch,
   driven by SysTick, on the two Cortex-M machines the firmware tests
   boot (`mps2-an505`, an M33, and `microbit`, an M0+), and a
   timer-driven one on `qemu-system-riscv32 -M virt`. The M4 and
   `none/riscv32` run only under user-mode QEMU in the suite, where
   there are no interrupts: there the step-2 program alone.
   *In parts. The first is done, as far as this machine can show:*
   a function written in assembly is emitted on `386`, `arm` and
   `riscv32` as well, so on every architecture that has inline
   assembly. Every `arm` target is Thumb, a Cortex-M's only code: the
   emitted text says `.syntax unified` and `.thumb`, and marks the
   symbol a Thumb function, so that its address has the bit a branch
   to it needs. Nothing is refused by name any more but what the
   checker refuses, wasm.

   The step-2 and step-3 programs have `arm` and `riscv32` blocks, and
   `TestFreestanding` builds and runs both on each of its 32-bit
   cases: the Cortex-M4, the M0+ and the M33 under qemu-arm, and
   `none/riscv32` and the ESP32-C3's under qemu-riscv32. The `arm`
   blocks are written in the instructions a Cortex-M0+ has, so one
   block serves the three cores; the switch does not save `d8` to
   `d15`, which a function keeps where there is a floating-point
   unit, since a block cannot ask which core it is built for and the
   program computes with no float. A switch for a core with a unit
   saves them, in a file of its own.

   `TestAsmFuncEmitted` holds the emitted text on the six
   architectures. Where this was written the bare-metal compilers
   whose libgcc those cases link are not installed, so the objects
   were assembled for each board and read, and CI is where the
   programs first ran.

   *The second part:* the hosted switch of step 2,
   cmd/deox/testdata/asmswitch.dx, has `386` and `arm` blocks, and
   `TestAsmFuncSwitch386` and `TestAsmFuncSwitchArm` build it for
   `linux/386` and `linux/arm` under both backends and run it, where
   a toolchain for the target is installed: in CI, as the plan said.
   On `386` the arguments are on the stack and a `u64` comes back in
   `edx:eax`; on `arm` the switch is Thumb-2 and saves `d8` to `d15`
   with the general registers. One thing the assembling found: under
   `-masm=intel` clang reads `1b` in a top-level assembly as a number
   in binary and refuses a `jmp 1b`. The numeric labels of an x86
   function's template are therefore emitted under names of the
   function's own, as a block's already were (#823). Written where neither target can be built: the
   emitted assembly of both was assembled with clang and read, and CI
   is where the program first ran on them.

   The `arm` blocks did run where they were written, on a core and
   not under an emulated Linux: `TestCortexMBlink` builds the same
   program as firmware for the Cortex-M33 and runs it on qemu's
   machine for it, under both backends, with the step-3 program
   beside it; `TestRV32VirtBlink` runs the step-3 program in machine
   mode on the riscv32 machine. The step-2 program of
   `TestFreestanding` is not run as firmware: its second context is
   compiled deox code on a stack of the program's, and a board's
   host sets the limit the prologue checks, so it stops with "stack
   overflow", as it should; the hosted program's second context is
   written in assembly for that reason.

   *The last part is done:* two contexts switched by a timer's
   interrupt, with nothing asking for the switch, in
   cmd/deox/testdata/freestanding/irqswitch: main waits, a worker
   written in assembly counts for ever, and after twenty switches
   main says that they happened, that the worker counted meanwhile
   and that its own locals are what they were.
   - **On a Cortex-M** (switch_arm.dx) the system timer's exception
     pends PendSV, and PendSV's handler is the switch. The core has
     pushed eight words of what it interrupted; the handler pushes the
     rest, leaves the stack pointer in the context's slot, takes the
     other's, and returns into it. Both handlers are
     `extern "interrupt"` functions under the names C gives them,
     `PendSV_Handler` and `SysTick_Handler`, which the board's vector
     table now names when a program defines them
     (internal/board/files/cortexm_host.c: two weak functions that end
     in the board's fault when it does not). In the instructions an
     M0+ has, so one file serves both boards.
   - **On RISC-V** (switch_riscv32.dx), in machine mode on qemu's virt
     machine, `mtvec` points at an interrupt entry that saves every
     register on the stack of what it interrupted, switches the stack
     pointer, sets the machine timer again and returns with `mret`.
   - The worker is written in assembly for the reason the hosted
     program's is: compiled deox code checks its stack against the
     board's, and the worker's stack is the program's own. A switch
     between two contexts of compiled code needs the limit switched
     with the stack, which is the runtime's to offer and is not built.
   - It does not save the floating-point registers: neither context
     computes with a float. A switch between contexts that do saves
     them, and on a Cortex-M with a unit has the core's lazy saving
     of them to mind, which this does not show.

   Tested by `TestCortexMBlink`, on the M33 (mps2-an505) and the M0+
   (microbit) under both backends, and by `TestRV32VirtBlink` on
   riscv32 under both. All of these run where this was written, the
   M0+ among them, since the program prints no integer and so links
   without libgcc. Not done of the plan's list: `linux/386` and
   `linux/arm` have the hosted program and no interrupt-driven one,
   which a process under Linux cannot have; the Cortex-M4 and
   `none/riscv32` run the step-2 and step-3 programs under user-mode
   QEMU, as the plan said.
6. **The persona page and the docs.** SPEC §9 and §12, SYNTAX §12,
   docs/freestanding.md's "No interrupt calling convention", the
   systems persona's "not yet a fit if" line, and #963 closed.

   *Done.* SPEC §2.7 says what a whole function in assembly is and
   what the checker holds it to, beside inline assembly, where the
   reference already had it; SYNTAX §12 has the form, an example of
   each convention, `sym` and `const`, and the options.
   docs/freestanding.md's "No interrupt calling convention" says the
   stub is written in deox now. The systems persona's line no longer
   says that such a routine is an assembly file; it says what a
   kernel's author would meet next, the two limits found while
   building this, which #1057 is about:
   - **Two contexts of compiled deox code are not switched by this
     alone.** *Since #1057, they are:* `runtime.dx_context_switch`
     switches the stack's limit, the cleanups, the cell and drop lists
     and the secret scrub's mark with the stack (docs/freestanding.md,
     "Contexts: what follows a stack"), and irqswitchdx switches two
     compiled contexts by a timer's interrupt on the M33 and riscv32.
   - **An entry saves what its template saves.** It still does, and the
     floating-point registers are the author's to save where the
     handler is compiled code: "Floating point in an entry", above,
     says what per architecture, and irqswitchfp tests the M33's.
   What a kernel's author met next was #1455, closed. The switch for
   the M33 and riscv32 is std/runtime/switch (docs/freestanding.md, "A
   ready-made switch"), its entries the floating-point recipe above
   built in; a package-level `let` is frozen when it is initialised, so
   contexts that copy one move no count (#1580), and what a program
   hands another context through `unsafe` is its own to mark.
   Preemption on the 64-bit boot kernels was set aside by the user on
   2026-12-13.

### Choices for the user

The user's answer (2026-12-06): "Yes, all seven", the recommendation of
each.

1. **The spelling.** (A, recommended) `extern "c" fn f(...) asm
   { blocks }`: the convention is stated first, and it is `extern`'s
   own meaning, a function whose body is not deox. (B) an attribute,
   `@naked`, on a function whose body is one `asm` statement. (C)
   nothing new: assembly files stay the way.
2. **The conventions.** (A, recommended) `"c"` and `"interrupt"`.
   (B) `"c"` only, an entry being a `"c"` function of no parameters
   that the author ends with `iretq`: one word fewer, and nothing then
   refuses a call of it or a clobber in it.
3. **`sym` and `const` in a whole function** (recommended): without
   `sym` a template writes its handler's name as text and nothing ties
   it to the program. And, separately: **an expression for a field's
   offset** (`Ctx.rbx.offset`, or a builtin), so that a template takes
   its offsets from the struct. It is new surface that the language
   does not have; without it the struct asserts its offsets with
   `@offset` and the template repeats the numbers. Recommended: not in
   #963, and an issue of its own if the repeated numbers prove a
   nuisance.
4. **Clobbers checked against the convention** (recommended), with
   `options(switches)` for a context switch. The alternative trusts
   the template entirely, as a `.S` file is trusted.
5. **The boot test loses its `.S` files** (recommended) as the proof
   that the feature is enough for a kernel's first instructions, or
   keeps them and a smaller test is written.
6. **Nothing emitted but the symbol and the template** (recommended),
   landing pads included; or the compiler writes the landing pad when
   the build enforces control flow, which is one instruction that is
   easy to forget and wrong to add to an interrupt entry.
7. **Under `@nopanic`.** A function with no frame is refused there
   (recommended), since the bound on a `@nopanic` function's stack
   cannot include what the compiler cannot see. Or it states its stack
   use, with a new attribute such as `@stack(64)`, which the author
   can get wrong and nothing checks.

## Open questions

- **A class of byte registers on `386`**, Rust's `reg_byte` (`eax` to
  `edx`), for a `u8` with a placeholder; step 7 refuses a byte in
  `reg` there instead.

- **Whole functions in assembly.** A context switch, an interrupt
  entry or a boot stub owns the stack and the frame, which a block
  inside a deox function cannot. Rust's answer is
  `#[unsafe(naked)]`, a function whose body is one `asm` with no
  prologue; Go's is `.s` files; C's is a top-level `__asm__`. The
  section above, "A whole function in assembly", proposes one.
- **`sym` and `const` operands**, Rust's names of a function or a
  constant in the template. `sym` would let a block call deox
  code, which would cost the effects above their certainty. A whole
  function in assembly has both (the section above, step 3); a block
  inside a function does not.
- **`clobber_abi("C")`**, for a block that calls a C function, would
  come with `sym`.
- **Vectors in registers**: `Simd[T, N]` in `xmm_reg` and `vreg`,
  which #72's crypto instructions need. After docs/simd.md's step 5,
  when both backends lower a `Simd` to a vector type.
- **`options(pure)`**, which lets a block without memory effects be
  removed or merged when its outputs are unused. Rust has it; nothing
  here needs it.
- **Reading the template for system calls** under `@realtime`.
