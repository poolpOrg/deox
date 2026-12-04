# Compile-time evaluation: a design sketch

Status: built but for step 7. Steps 1 to 6 of "How it would be built"
are done, and their *Done* paragraphs say what was built and how it is
tested. Step 7, the Unicode tables computed at build time, is deferred
(#9): the evaluator is too slow to inflate and parse the UCD files on
every build, and `internal/unicodegen` still writes them. What it builds on was in
before: a package-level value whose initialiser is a constant
expression is emitted as static data (below, "What exists today"). It
is written to find out whether the generated tables
of the standard library can be computed by the compiler from ordinary
deoxlang functions, with one answer on every target, and what that
would cost the checker.

Issue: [#9](https://github.com/poolpOrg/deox/issues/9).

This is step 5 of docs/reflection.md, "constant evaluation of pure
calls, as an optimization first, then where constants are required",
and the rule 3 it rests on. It keeps everything that section says and
makes three things precise: what pure means, what a declaration does
to ask for a constant, and what the evaluator does with floats.

## Why

A table that a program only reads was built in one of three ways, and
none of them is right. Step 1 has since moved the first kind into
static data, as long as the evaluation succeeds; the other two remain:

- **At start-up.** `std/hash` declares `let crc32_of: [256]u32 =
  crc32_table()` and `let crc32_wide: [2048]u32 = crc32_by8()`;
  `std/compress/bzip2` has its own `crc_of`, and `std/compress/flate`
  its `len_sym` and `dist_sym`. Each was computed by the package
  initialiser in every process that links the package, and lived in
  writable memory. In a freestanding build (docs/freestanding.md) that
  is RAM, which firmware has least of, filled at every boot by code
  that also has to be in the image.
- **By a script in another language.** `scripts/curve25519_tables.py`
  writes `std/crypto/curve25519/tables.dx`, 838 lines of hex, from
  Python's integers. The numbers are right, but they are checked by
  nobody who reads deoxlang, and the script rots apart from the
  package: it wrote `std/curve25519/tables.dx`, a path the package left
  when it moved under `std/crypto`, until #24 fixed the path.
- **By a Go program.** `internal/unicodegen` writes
  `std/unicode/tables.dx`, 6000 lines, from Go's `unicode` package and
  the Unicode Character Database files pinned in
  `internal/unicodegen/ucd`. The Unicode version is that of the Go
  toolchain that happens to run it.

This serves the people who write tables: the authors of hashes,
ciphers, compressors and codecs, of parsers with lookup tables, and of
firmware, where a table in ROM is free and a table in RAM is not.

Zig's `comptime` and D's CTFE run nearly anything. C++'s `constexpr`
and Rust's `const fn` ask that each function be marked, so a library
decides in advance what may run at build time, and marking one later
changes its API. All four evaluate floats on the build machine, which
is where cross-compilation and SPEC §4.3 part ways.

deoxlang is placed to do better for three reasons. Integers are 64
bits on every target, `size` included, also on wasm32
(docs/freestanding.md), so the host and the target agree on every
integer result without the evaluator modelling a target. Safe code
cannot observe the target's byte order or pointer width, since those
are reached only through `unsafe` and `ffi`, which a pure function does
not use. And the checker already knows each ingredient of purity:
where `unsafe` is, which calls are foreign, what spawns, what reads a
package-level `let mut`. Nothing has to be marked.

## What exists today

Before step 2 there was no `const` keyword. A package-level `let` is immutable, must
be shareable (SYNTAX.md §3), and is initialised in import order. A
literal takes its type from context (SPEC §4.2), and the checker
replaces `T.max`, `T.min` and `T.epsilon` with the literal each stands
for (`SelConst`, `internal/checker/expr.go`).

`internal/cgen/static.go` evaluates the initialiser of a package-level
value when it is a constant expression: literals, integer arithmetic
that provably does not trap, conversions, variants, tuple, array and
struct literals, and other package-level constants. An aggregate is an
initialised C object, `const` for a `let`; a scalar is a `static
const` copy in each unit that names it, an immediate in the LLVM
backend (`llGen.scalarConst`), whose globals live in its C unit.
`TestStaticData` and `TestScalarConstants` hold it. A call other than
a conversion or a variant was not a constant and went to the
initialiser: that is the line this sketch moves, and step 1 moved it
for a `let` whose initialiser calls functions with a body. An array
length is an integer literal or a constant type parameter
(`internal/checker/checker.go`), never a package-level value.

## The idea

A call of a **pure** function is evaluated by the compiler when all of
its arguments are constants, and replaced by its value. Where the value
is only an optimization, a call that cannot be evaluated is left for
run time and nothing changes. Where the program asks for a constant, it
is an error that says why and what to write instead.

The program asks with a declaration:

```dx fragment
// The CRC-32 table for the reflected polynomial 0xEDB88320: entry n is
// the CRC of the single byte n.
fn crc32_table() -> [256]u32 {
    let mut table = [256]u32{}
    for n in 0..256 as size {
        let mut c = n as u32
        for _ in 0..8 { c = if c & 1 == 1 { 0xEDB8_8320 ^ (c >> 1) } else { c >> 1 } }
        table[n] = c
    }
    return table
}

const crc32_of: [256]u32 = crc32_table()
```

`crc32_table` is `std/hash`'s function, unchanged; the `const` is new.

- `const` opens a package-level declaration, as `let` does, with or
  without `pub`. It is a contextual keyword, like `type` (SYNTAX.md
  §2), and stays a name everywhere else.
- A `const` is a `let` whose value the compiler must find. It has the
  same type rules (shareable, an optional type), may be used wherever a
  `let` may, including as a pattern constant (SYNTAX.md §20), and is
  emitted as static data: read-only memory, ROM in a freestanding
  build.
- A package-level `let` with a pure initialiser is evaluated the same
  way, as an optimization. If the evaluation fails for any reason, the
  `let` is initialised at start-up as it is today, and traps there if
  it traps. So no existing program changes meaning.

Why a keyword and not only the inference: a table that silently goes
back to the initialiser after a change to a function it calls is the
failure that matters, and only a declaration can make it an error. The
keyword is the one C, C++, Go, Rust, Zig and Swift readers expect.

## What pure means

Purity is inferred over the call graph, never declared. A function is
pure when nothing it can reach, through calls, methods, closures it is
given and destructors that run:

- performs I/O, or calls a builtin that only the hosted runtime
  defines (`print`, `os`, `net`, `time`'s clock);
- calls a foreign function, or contains an `unsafe` block;
- starts a task, or makes, sends on or receives from a channel;
- reads or assigns a package-level `let mut`, or reads a package-level
  `let` that is not itself a constant;
- reads process state: the hash key (`hash.of`, SPEC §8.2), randomness,
  the environment, the arguments;
- calls an inexact function of `math` (below).

A builtin is pure only when the evaluator has a Go implementation of
it. Of the 352 `@builtin` declarations in the standard library, most
are strings, builders, lists, `binary`, `bytes` and the exact half of
`math`, and those come first; a builtin with no implementation yet is
refused with its own message, not as impure, so that the fix is known
to be the compiler's.

Allocation is allowed. Strings, builders, lists, maps, boxes and
`ref mut` handles made during an evaluation live in a compile-time
heap that the evaluator owns, and whatever is not in the result is
discarded with it. The checks of §2.6 and §2.9 run as they would at
run time: an index out of bounds, an overflow, a borrow through a
`ref mut` handle that the exclusivity flag refuses. Destructors run
where §2.8 says, since a pure destructor may still write through a
handle that the result can see.

`assert` and `panic` are pure. A panic during an evaluation is a
compile error for a `const` and leaves a `let` to run time. That makes
a table its own test:

```dx fragment
fn make_sqrt_m1() -> [5]u64 {
    let r = fe_pow_p14(Fe{ v: [2, 0, 0, 0, 0] })   // 2^((p - 1)/4), a helper to write
    assert(fe_eq(fe_sq(r), fe_neg(fe_one())) == 1, "sqrt(-1) squared is not -1")
    return r.v
}

const const_sqrt_m1: [5]u64 = make_sqrt_m1()
```

## What the result may be

The result is frozen into static data, so its type must be one that
static data can hold without code running at start-up:

- numbers, `bool`, `rune`, and arrays, tuples, structs and payload
  enums of them, which `static.go` lays out today, but for a 128-bit
  number, which it leaves to the initialiser and which is emitted from
  its two halves, since C has no literal for one;
- strings, emitted as a string literal's buffer is (`DX_IMMORTAL`, so
  `dx_inc`, `dx_dec` and `dx_share` never write to its header) and
  `const` as well, so that it lands in read-only data;
- `List[T]` and `ref T` of those, frozen the same way: an immortal
  object in read-only data whose items are static. This comes after
  the rest (step 5).

A `Map` or a `Set` may be used during the evaluation but is refused in
the result: its layout depends on the hash key, which is new in every
process (SPEC §8.2), so it cannot be written out once. For the same
reason iterating over one during an evaluation is refused, since its
order is not fixed (SYNTAX.md §8). The fix in the message is the one
`std/unicode` already uses: a sorted array and a binary search.

## The evaluator

The evaluator is an interpreter over the checked program: the AST with
the checker's `Info` (types, calls, selections, variants, iterations),
walked as the C generator walks it.

- It lives in the checker (`internal/checker/eval.go` and the files
  beside it): `const` needs it to report errors and, later, array
  lengths need it to type a declaration. A package of its own would
  import the checker for `Info` and be imported by it.
- A generic function is evaluated with its type arguments bound, as a
  C instance is generated: each frame carries the bindings, so
  `T.max`, a `fields[T]` loop and a `match type` resolve as they do in
  `internal/cgen/unroll.go`.
- Values are Go values that carry their deoxlang type: integers of
  each width with the trapping, wrapping, saturating and checked forms
  of §4.3, IEEE floats, byte strings, arrays, structs, enums and boxes.
  Moves are copies, since the checker has proven a moved value is not
  read again.
- Results are recorded in `Info.Values` (step 1 kept them apart from
  `Info.Consts`, which holds the scalars folded under SPEC §4.2),
  where `Gen.constGlobal` takes them as a literal initialiser: nothing
  new to emit.
- As docs/reflection.md says, results are part of the unit's hash
  (SPEC §8.7). A unit's hash already covers its sources and the hashes
  of its imports, so a change to an evaluated function anywhere
  rebuilds what used its value, with no new key.

**Limits.** Each evaluation has a budget of steps, one per expression
evaluated, and of memory in its heap. The starting guess is 10^8 steps
and the bound `@embed` uses for a file, 256 MiB (`maxEmbed`), to be set
from step 1's measurements. Step 1 set 10^7 for a `let`, which only
asks for an optimization, and leaves 10^8 for `const`. A declaration
that needs more says so in its source, `@steps(1_000_000_000) const ...`, so that the build stays
a function of the sources and no flag changes what a package means.
When the budget runs out, the error names the declaration and the call
chain at that moment, innermost last.

## Floats

SPEC §4.3 divides `math` in two, and the evaluator follows the line:

- **Exact, evaluated.** `+ - * /`, the conversions and `math.sqrt` are
  correctly rounded, and `floor`, `ceil`, `trunc`, `round`, `abs`,
  `fmin`, `fmax` and `fmod` are exact. Go gives the same bits for each
  on every host, provided the evaluator rounds after every operation:
  Go may fuse `x*y + z` into one multiply-add, and an explicit
  `float64(...)` around each product is what forbids it. `f32` is
  rounded to `float32` after each operation, as both targets' float
  units do. `fmin` and `fmax` follow
  `runtime/deox_free.c`, where -0 is the smaller zero.
- **Inexact, refused.** `sin`, `cos`, `tan`, their inverses and
  hyperbolic forms, `exp`, `exp2`, `log`, `log2`, `log10`, `pow`,
  `cbrt` and `hypot` are the target's C library, and §4.3 requires
  that one call have one result on a target, whether its argument is
  a constant or not. The compiler never evaluates one, as it never
  lets the C compiler fold one (`target.MathFlags`). A `let` that
  calls one stays a start-up computation; a `const` that calls one is
  an error.
- **Text.** A float formatted at build time (`f"{x}"`, `{x:.3e}`) must
  be the text the program would print. The freestanding runtime
  already reproduces the C library's formatting exactly
  (`deox_float.c`, held by `TestFreestandingMath`); the evaluator does
  the same in Go and joins that test. Until it does, formatting a
  float is refused at build time.

**Across host and target**, then, an evaluation gives one value, with
one exception that is the program's choice: a function in a file
selected by `@build` or by its name (SPEC §8.5) is the one checked for
the target, so `-target none/arm64` evaluates the `_none` file. What
would differ otherwise (pointer width, byte order, the C library) is
outside what a pure function reaches.

## Errors

Each error names the declaration, what stopped the evaluation, the
chain of calls that led there, and the fix. For a `let` none of these
is printed; the value is computed at start-up as before. As
proposed:

```
std/crypto/curve25519/tables.dx:41:31: base_table is not a constant: evaluating make_base_table() took more than 100000000 steps; write @steps(N) before the const with a larger N, or compute less at build time
    in fe_sq at std/crypto/curve25519/curve25519.dx:176:5
    in fe_invert at std/crypto/curve25519/curve25519.dx:242:13
    in put_niels at std/crypto/curve25519/tables.dx:58:14
    in make_base_table at std/crypto/curve25519/tables.dx:47:13
```

```
app/words.dx:3:23: words is not a constant: load_words() reaches os.read_file, which reads a file when the program runs; give the file to the build with @embed("words.txt") let text: string, and compute words from text
    os.read_file is called in load_words at app/words.dx:9:16
```

```
synth/wave.dx:4:27: sine is not a constant: math.sin is computed by the target's C library and never at build time, so that one call has one result on a target (SPEC §4.3); declare sine with let to compute it at start-up
    math.sin is called in make_sine at synth/wave.dx:12:22
```

A `Map` in a result, a builtin with no compile-time implementation and
a panic are reported the same way, the panic with its message, as a
trace is at run time.

## Alternatives not taken

- **Marking pure functions** (`const fn`, `constexpr`). It makes the
  set of build-time functions an API decision, taken before anyone
  needs it, and every library pays for it. The checker can find the
  answer, so it does.
- **Running anything at build time** (Zig, D). A build that reads
  files, the clock or the network is not a function of its sources,
  and the cache of §8.7 would be wrong. `@embed` is the one way a file
  reaches the build, and it is already in the hash.
- **Compiling the function for the host and running it.** Fast, but
  it computes the host's answer, needs a host C compiler in a cross
  build, and runs a dependency's native code during the build.
- **Folding inexact math with correct rounding.** It would give a
  better answer at build time than the library gives at run time, and
  `cbrt(27.0)` would differ between a constant and a value read from a
  file. That is the bug §4.3 records and the flags exist to prevent.
- **A `deox generate` command.** It keeps generated text in the tree,
  reviewed by nobody, and a second language in the build.

## How it would be built

In order, each step shipping on its own:

1. **The evaluator, integers only, as an optimization.** Integers of
   every width with §4.3's traps and named forms, `bool`, `rune`,
   arrays, tuples, structs and enums, loops, `match`, calls and
   generic instances; purity inferred over the call graph; the step
   budget; results in `Info.Consts`, read by `Gen.constGlobal`.
   Files: `internal/checker/eval.go` (new), `internal/checker/info.go`,
   `internal/cgen/static.go`. Test: `TestStaticData` grows a case per
   table of the standard library that becomes static data
   (`std/hash`'s four, `bzip2`'s `crc_of`, `flate`'s `len_sym` and
   `dist_sym`), each absent from the package initialiser and the same
   bytes when built for `linux/amd64`, `none/arm64` and `wasi/wasm32`;
   an impure initialiser, one that traps and one that runs out of
   steps, each left in the initialiser and behaving as before.

   *Done.* `internal/checker/eval.go` is an interpreter over the
   checked program. After a check with no error, every package-level
   `let` whose initialiser calls a function with a body is evaluated,
   and what it computes is recorded in `Info.Values`, keyed by the
   initialiser (a map of its own rather than `Info.Consts`, which
   holds the scalars folded under SPEC §4.2). `Gen.constGlobal` lays
   it out when its own constant folding cannot, so it is static data
   in both backends exactly as a literal table is, and the package
   initialiser no longer mentions it. The values are integers of up to
   64 bits with §4.3's traps, its mixed comparisons, `size ± offset`,
   `as`, `truncate`, `saturate` and the wrapping, saturating and
   checked forms, `bool`, `rune`, and arrays, tuples, structs and
   payload enums of them; the code is blocks, `let` with tuple
   patterns, assignments and compound assignments to locals, elements
   and fields, `if`, `if let`, `while`, `while let`, `loop`, `for` over
   ranges and arrays with labels, `match` with guards and every
   pattern but a struct's, calls of functions and of methods by value,
   by `mut` (the caller's storage, changed in place) and by `own`,
   generic instances with their bindings, operators a type defines,
   and units erased. Reading another package-level value evaluates it
   on its own budget, once. A struct's default is its fields'; an
   enum's is left alone, since the backends still emit it as zeroed
   memory (SPEC §11.2).

   Purity is not computed ahead: the interpreter implements only pure
   operations, and anything else ends the evaluation, which is sound
   because with constant arguments the path taken is the one the
   program would take at start-up. A builtin, a foreign function, a
   package-level `mut`, a value that is not a constant, a float, a
   string, a closure, `onexit`, a call through an interface, a trap, a
   call nested more than 1000 deep, more than 256 MiB of aggregates or
   more than 10^7 steps leaves the value to the initialiser, as
   before. The budget is set from the measurement this step asked for:
   the interpreter runs some ten million steps a second on a busy
   machine, a third of its time in Go's collector, and the tables take
   4128 (`len_sym`), about 28000 (`crc32_of`, `crc64_of`, `crc_of`),
   66835 (each `_wide`) and 687127 (`dist_sym`) steps. So the sketch's
   10^8 would be ten seconds spent on every build of a program with a
   `let` that is too slow to compute, before it is computed at
   start-up anyway; 10^7 is a second. Step 2's `const` asks for its
   value, and is where 10^8 and `@steps(n)` went; whether the speed
   calls for a compiled form is left to the measurements of steps 4
   and 7.

   Tests: `TestStaticData` builds a program that imports `std/hash`,
   `bzip2` and `flate` for `linux/amd64`, `none/arm64` and
   `wasi/wasm32`, and checks that each of the seven tables is read-only
   static data, initialised by nothing, and the same text for the
   three targets; it checks that every value of `evalsame.dx` is
   static, and that `evaltrap.dx`'s value with an effect and its value
   that traps stay in the initialiser, in order. `TestPrograms` runs
   both: `evalsame.dx` prints each value computed by the compiler next
   to the same call made at run time, under both backends
   (`TestLLVMBackend` too), and `evaltrap.dx` prints what its
   initialiser printed and traps with the multiplication's message.
   In the checker, `TestEvalTables` compares the tables with Go's
   `hash/crc32` and `hash/crc64` and with their definitions,
   `TestEvalLeftToStartup` the reason given for a trap, an effect, a
   spent budget (lowered for the test), a `mut` read, an index out of
   bounds and a recursion too deep, with the chain of calls, and
   `TestEvalRecorded` that only a value that calls a function is
   recorded. `TestScalarConstants` now counts its `twice(21)` among the
   constants.
2. **`const`.** The declaration in `internal/parser` and
   `internal/ast` (`ValueDecl` gains `Const`), the errors above, and
   `@steps(n)` in the attribute set of `internal/checker/checker.go`
   and SYNTAX.md §16. `std/hash`, `bzip2` and `flate` change their
   tables to `const`. Test: `internal/checker/testdata` cases for
   each error, with the call chain; a `const` used as a pattern
   constant; `deox fmt` on the new declaration.

   *Done.* `const` is a contextual keyword (`token.CONST`, read where
   a declaration opens, as `unit` is) and `ast.ValueDecl` has `Const`.
   `const mut` is refused by the parser with the `let mut` that
   replaces it, and a `const` with no value, `@embed` before a
   `const`, and `@steps` before a `let`, a `let mut`, a function or
   written wrong are refused by the checker. After a check with no
   error, `evalGlobals` evaluates every `const`, whatever its
   initialiser, and records its value in `Info.Values` as step 1 does
   for a `let`; one it cannot compute is an error at the initialiser.
   The error is chosen by what stopped the evaluation, now an
   `EvalKind` of the `EvalError`: a spent budget says to write
   `@steps(N)`; a trap (an overflow, an index out of bounds, a
   conversion that does not fit, including in a value it reads) says
   to correct the computation; what only the running program can do
   (a package-level `let mut`, a foreign function, a builtin of `os`,
   `io`, `net`, `time`, `task`, `sync` and the other hosted packages,
   `print`) and what the evaluator does not do yet (floats, strings,
   the other builtins) say to declare it with `let`, with that edit
   as the fix. The chain of calls follows, a line each, innermost
   last, each with its file: `EvalCall` gained `File`. A builtin's
   receiver and arguments that are calls are evaluated before the
   builtin is refused, as the program would, so `os.args().len()` is
   refused for `os.args` and not for `len`. A `const`'s budget is
   10^8 steps (`evalConstSteps`), or the `n` of its `@steps(n)`; a
   `let` it reads is evaluated once, on a `let`'s 10^7, so its value
   does not depend on who read it first. The `const` is
   read-only static data through `Gen.constGlobal`, unchanged, and a
   pattern constant as a `let` is. `std/hash`'s four tables,
   `bzip2`'s `crc_of` and `flate`'s `len_sym` and `dist_sym` are
   `const`, so a change that keeps one from being computed no longer
   moves it to start-up in silence. The language server checks with
   `Partial` and evaluates nothing, as before; the open question
   below stays open. The tree-sitter grammar has a
   `const_declaration`, and the vim, emacs and VS Code syntaxes the
   word.

   Tests: `testdata/err/consteval.dx` has a `const` for each error
   (a trap with its two calls, a spent `@steps`, a `let mut` read, a
   call of `os.args`, a recursion too deep, an index out of bounds, a
   `const` reading one that traps, a float), each with its chain and
   file, and a `let` that cannot be computed and is no error;
   `testdata/err/constdecl.dx` the declaration's errors.
   `TestConstBudget` holds a `const` to its own budget, `@steps` to
   raising and lowering it, and a `let` read by a `const` to a
   `let`'s; `TestEvalLeftToStartup` checks the kind of each reason.
   `evalsame.dx` declares a `const` and a `pub const` that reads it,
   uses the first as a pattern constant, and prints both next to the
   same computation at run time, under both backends;
   `TestStaticData` checks both are read-only static data, and its
   `tables` case that the seven `const` tables still are, the same
   bytes for the three targets. The parser's `TestConstDecl`, the
   formatter's golden `const.dx`, and a tree-sitter corpus case hold
   the declaration's spelling.
3. **Floats.** The exact operations, rounded per operation, and the
   refusal of the inexact ones. Test: `mathsame.dx` extended so that
   each exact operation computed by a `const` equals the same
   operation at run time, bit for bit, under both backends;
   `TestFreestandingMath` compares the evaluator's `fmin`, `fmax`,
   `fmod` and `sqrt` with the runtime's on its random doubles; a
   `const` that calls `math.sin` fails with the message above.

   *Done.* The evaluator holds `f32` and `f64` (`internal/checker/evalfloat.go`):
   a float is the bits of the double equal to it, literals and
   folded constants are rounded once to their type, and `+ - * /`,
   negation, the compound assignments, the comparisons (a NaN
   unordered), the defaults and every conversion between floats and
   integers are computed as the backends compute them. An `f32` is
   rounded to `float32` after each operation, which a double's 53
   bits make the `f32` result; each operation is a Go statement of its
   own, which Go never fuses. A conversion to an integer traps unless
   the value lies in `[min, max + 1)`, as the backends test it, and
   `saturate` gives zero for a NaN and the bounds past them. Of `math`,
   `sqrt`, `floor`, `ceil`, `trunc`, `round`, `abs`, `fmin`, `fmax`
   (as `deox_free.c`: a NaN gives way, -0 is the smaller zero), `fmod`,
   `fma`, `nan` and `inf` are computed, `checker.EvalMath`; the
   inexact ones are refused with the message above, an `EvalImpure`
   whose fix is `let`. Every NaN computed becomes the one quiet NaN,
   so no host's NaN reaches a result, and `Gen.constValue` spells it
   `NAN` and the infinities `INFINITY`, which both backends read. The
   16-bit floats, `to_bits` and `from_bits` and formatting a float are
   left for later and say so; a `let` that reaches them is computed at
   start-up as before.

   Tests: `mathsame.dx` computes `exact`, 28 results of every exact
   operation, the `f32` forms, the conversions and the comparisons, in
   ten `const`s over awkward arguments (signed zeros, a subnormal, an
   overflow, the infinities, a NaN, the pair where a fused
   multiply-add would differ) and compares each with the same call at
   run time, bit for bit, under both backends (`TestPrograms`,
   `TestLLVMBackend`), with a `math.sqrt` and an `f32` division as
   scalar `const`s. `TestStaticData` checks that they are static data,
   with the NaN and the infinity spelled. `TestFreestandingMath` has
   the runtime dump `sqrt`, `floor`, `ceil`, `trunc`, `round`, `fabs`,
   `fmin`, `fmax`, `fmod` and `fma` over its random doubles and holds
   `EvalMath` to every result. `testdata/err/consteval.dx` refuses a
   table of `math.sin`, a conversion that does not fit, from a value
   and from a NaN, and an `f16` operation, each with its chain.
4. **The proof: curve25519's tables.** `std/crypto/curve25519/tables.dx`
   becomes a page of `const` declarations computed by the package's
   own field and group arithmetic, with compile-time checks of the
   kind shown above (sqrt(-1) squared is -1, L times the base point is the
   identity). `scripts/curve25519_tables.py` is deleted; the curve
   model that `scripts/pubkey_vectors.py` imports from it (`P`, `L`,
   `D`, `B`, `add`, `mul`, `recover_x`) moves into that script. Test:
   before the deletion, the new constants equal the old file's,
   compared value for value; after it, the package's vectors and the
   RFC 8032 tests of `ed25519` pass unchanged under both backends and
   wasmtime; the build time of the package, measured.

   *Done.* `std/crypto/curve25519/tables.dx` is a page of `const`s
   computed by the package's arithmetic: `d` from -121665 and the
   inverse of 121666, `sqrt(-1)` as `2^((p - 5)/8)` squared and doubled,
   `L` from its definition in a `u128`, `R` and `R^2` by doublings
   modulo `L` with `sc_add`, the Montgomery factor by Newton's
   iteration, and the 264 points of both tables by additions and
   doublings of the base point that `decode` makes of `y = 4/5`, put
   at `Z = 1` with one inversion for all of them (Montgomery's trick).
   Each checks itself as it is made with `assert`: `d * 121666` is
   -121665, `sqrt(-1)` squared is -1, `R^2 / R` is `R`, `L` times the
   factor is -1 modulo 2^52, and `L` times the base point is the
   identity, so a constant that is wrong fails the build with the
   assertion's message. `fe_to_bytes` gave its arithmetic to a new
   `fe_canonical`, the limbs of an element's value below `p`, which
   both the encoding and the tables use.

   The evaluator grew what this took. The 128-bit integers
   (`internal/checker/evalwide.go`) are two words, `Value.Hi` above
   `Bits`; an operation with a 128-bit operand is exact in `big.Int`
   and checked against the kind as the narrower ones are, with the
   wrapping arithmetic, the shifts, the masks and the conversions to
   and from a word, which are what a field multiplication is made of,
   on the two words directly. `assert` and `panic` are computed: one
   that fires is a trap, with its message when it is a literal.

   Before the old file was deleted, every constant was compared with
   it value for value, by a test of the package reading both: all 3999
   limbs are the same. `scripts/curve25519_tables.py` is gone, and the
   curve model `scripts/pubkey_vectors.py` read from it (`P`, `L`,
   `D`, `B`, `add`, `mul`, `recover_x`) is that script's own.

   The measurement the speed question waited on: the package's
   constants take 4.37 million steps, 3.98 million of them the tables
   and 1.1 million of those the check of `L * B`. The interpreter runs
   them at some 3.5 million steps a second, slower than step 1's ten
   million: a field multiplication is twenty-five 128-bit products,
   and most of the time is allocation and the lookups of the checker's
   side tables. So a program that imports `ed25519` or `x25519` takes
   about a second more to check, 1.25 s of processor time instead of
   0.17 s, on every build. That is the cost of a tree-walking
   interpreter, and the case for the compiled form the open question
   below asks about.

   Tests: the package's vectors and `ed25519`'s RFC 8032 and
   Wycheproof tests pass unchanged under both backends, and built for
   `wasi/wasm32` and run by wasmtime, a program signing RFC 8032's
   first vector gives its key and its signature (checked by hand: `deox
   test` builds for the host only). `TestStaticData`
   checks that the eight constants are read-only static data, the same
   bytes for `linux/amd64`, `none/arm64` and `wasi/wasm32`, and that
   `d`'s low limb is RFC 8032's. `evalsame.dx` computes twelve 128-bit
   results, products, shifts both ways, the saturating and checked
   forms, mixed comparisons and conversions, as a `const` and at run
   time, under both backends. `testdata/err/consteval.dx` has an
   `assert` that fails, with its message and its chain, a `panic` with
   its message, and a 128-bit addition that overflows.
5. **The compile-time heap, and frozen strings and lists.** Strings,
   builders, lists, maps and boxes during an evaluation; strings,
   `List[T]` and `ref T` in a result, as immortal read-only objects.
   Files: `internal/checker/eval.go`, `internal/cgen/static.go`,
   `internal/cgen/body.go` (the literal's emission, shared). Test: a
   `const` list read, copied and iterated at run time under the leak
   checker; a `Map` in a result refused; a map iterated during an
   evaluation refused.

   *Done.* The evaluator holds strings, `strbuf`, `List[T]`, `Map[K, V]`
   and `ref T` (`internal/checker/evalheap.go`). A string or a builder
   is its bytes; a list its items, as an array is; a map its entries,
   keyed by an encoding of the key's value; a `ref x` a box that the
   copies of the handle share. They are made by literals, f-strings
   (strings, integers, bools and runes, without a spec), `+`, the
   defaults, `List.with_capacity` and `List.filled`, and read and
   changed by indexing (a string's byte or its slice, a list's item,
   `m[k]` as a place, `m[k] = v`), the comparisons of strings, `len`
   and `copy`, a loop over a list, fields and methods through a `ref`,
   and the builtin methods of the three: `push`, `pop`, `get`,
   `remove`, `swap`, `extend`, `clear`, `contains` and `index_of` on a
   list of plain values; `insert`, `get`, `contains`, `remove`, `len`
   and `clear` on a map keyed by one; `push`, `push_byte`,
   `push_rune`, `push_repeat`, `get`, `truncate`, `substring`,
   `copy_within`, `remove_front` and `into_string` on a builder. A
   loop over a `Map` or a `Set`, and `keys()` and `values()`, are
   refused, as their order is the table's, and so is a result that
   holds a `Map`, with the sorted array as the fix. What takes a
   closure (`sort`, `map`, `update`), a `ref mut` and a format spec are
   left for later and say so.

   A result is frozen into static data by `Gen.constValue`: a string
   as a literal's immortal buffer, a list as an array of its items in
   read-only data with the list `{ items, len, len }` over it, which
   nothing frees since a package-level value is never dropped and a
   copy of one copies, and a `ref T` as an immortal box, writable so
   that a weak handle can count itself in its header. A box whose type
   may be part of a cycle is left to the initialiser, since the
   collector would visit it. `staticGlobal` takes a string, a `List`
   and a `ref` as it takes an aggregate, so a `let` of a string
   literal is static data too.

   Tests: `evalheap.dx` computes a list of strings with a builder, a
   list of structs from a map it builds, changes in place and reads,
   a list of numbers made with `with_capacity`, `filled`, `extend` and
   `swap`, an f-string, and a box of a struct, and prints each next to
   the same computation at run time, under both backends; it copies a
   frozen list and grows the copy. `TestConstHeap` runs it under
   AddressSanitizer's leak checker. `TestStaticData` checks that each
   is read-only static data, the list over an array of its own and the
   box immortal. `testdata/err/consteval.dx` refuses a `Map` in a
   result, a loop over a map, `keys()`, and a key that is not there.
6. **Constants where they are required.** An array length may name a
   `const` of an integer type, `[block_size]u8`, which means
   evaluating while declarations are typed and refusing a cycle with a
   message that lists it. `deox expand PATH NAME` prints a `const`'s
   value as a literal that `deox check` accepts. Files:
   `internal/checker/checker.go`, `cmd/deox/expandcmd.go`. Test: a
   length from a `const`, a cycle refused, `deox expand` on
   `crc32_of`.

   *Done.* An array length may name a `const` of an integer type, of
   its package or of an import (`internal/checker/evallen.go`). Where
   the package's own types and signatures are still being resolved,
   the array is made with a pending length (`types.Array.Pending`,
   which `Subst` carries to its copies), and once they are, before
   any struct is laid out, each pending const is computed and every
   array of it given its length. Anywhere else the const is computed
   where it is met. The evaluation checks on demand what it reaches:
   the const's own declaration, the bodies it calls and the values
   they read, which their passes then skip (`funcDecl.checked`,
   `valueDecl.checked`); a body that is being checked when the
   evaluation calls it, or a length met while its own const is being
   computed, is a cycle, refused at the length with the chain (`n
   needs make needs [n]`). A const that is not an integer, a value out
   of 0 to 2^40 and a `let` are refused with what to write.

   `deox expand PATH NAME` of a const prints `const NAME: T = ...`, the
   value the compiler computed as source (`internal/expand/constlit.go`):
   numbers of every width, bools, runes, strings byte by byte with the
   lexer's escapes, arrays eight to a line, tuples, structs, enums and
   boxes. A list, a NaN and an infinity have no literal and say so; a
   `let` is refused with the `const` that would have a value to print.

   Tests: `constlen.dx` sizes a struct's fields, a parameter, a local
   and a literal by consts, one of which calls a function that reads a
   `let` declared after it, under both backends;
   `testdata/err/constlen.dx` refuses a cycle through a struct and a
   function, one through a function's own body, a string, a `let` and
   a negative value. `TestExpandConst` expands a tuple of a struct with
   a string to escape, an enum and an array, writes it back and expands
   it again to the same text, refuses a `let`, and expands `std/hash`'s
   `crc32_of`, whose text, put in a program, gives the table's last
   entry.
7. **Unicode tables.** `std/unicode` computes its tables at build time
   from the pinned UCD files, moved beside it, read with `@embed` and
   gunzipped by `std/compress/gzip`; it needs step 5, and UCD files for
   what Go's `unicode` supplies today. `internal/unicodegen` goes. Test:
   `ucd_test.dx` and `unicode_test.dx` unchanged; the build time.

   *Deferred.* The evaluator is too slow to inflate and parse the UCD
   files on every build, so `internal/unicodegen` still writes the
   tables (#9).

## Open questions

- **Speed.** A tree-walking interpreter in Go may run a few tens of
  millions of steps a second. curve25519's table is about 520 group
  operations and 264 inversions, a few million steps; UnicodeData is
  2 MB of text to inflate and parse, which may be a few hundred
  million. Whether that needs a compiled form of the checked program
  (closures over the AST, or a small IR) is step 1's measurement.
- **The language server.** A `const` is checked when it is evaluated:
  on every edit, or only on save, and with which cache.
- **Local and generic constants.** Folding a pure call on constants
  inside a function is what reflection's per-field constants need, and
  the same evaluator does it. Whether a `const` inside a function, or
  one per instance of a type parameter, earns a declaration is unclear.
- **The trust question.** A table computed by the code that uses it
  is wrong in the same way as that code when it is wrong. curve25519
  keeps an independent model in `scripts/pubkey_vectors.py`, and
  that is what tests the arithmetic; whether each table should keep
  one is a policy for the library, not for the compiler.
