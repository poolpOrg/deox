# Portable SIMD: a design sketch

Status: built. Steps 1 to 9 of "How it would be built" are done; the
*Done* paragraphs say what was built and how it is tested. It is
written to find out whether deox can offer fixed-width vectors that
mean the same on every target and in both backends, keep every check of
SPEC §2.6, and still run at the speed of the instructions they stand
for.

Issue: [#13](https://github.com/poolpOrg/deox/issues/13).

## Why

A program that computes over many numbers at once has no way to say so.
The C compiler vectorises some loops on its own: `DX_UNROLL_FULL`
(internal/cgen/unroll.go) unrolls short loops so that n-body's pairs
stay in registers, and the runtime searches strings sixteen bytes at a
time with SSE2 and NEON (`dx_vec` in internal/cgen/runtime/deox_core.h).
Neither is something a program can ask for. What the compiler does not find, the
program does not get. `chacha20` and `blake3` are portable scalar
code, a block at a time (SPEC §8.2: "one thread and no SIMD"), though
both are designed to run four or eight blocks across the lanes of a
vector. A game's positions and colours are vectors of four `f32`; a
physics step, a filter over audio samples, a dot product in an ML
kernel and a database's scan of a column for matching rows are each the
same few operations over thousands of numbers.

The ways other languages offer this:

- **Intrinsics** (C's `<immintrin.h>`, Rust's `std::arch`): fast, one
  instruction set at a time, and `unsafe` in Rust.
- **Vector types in the compiler** (GCC and Clang's `vector_size`,
  Zig's `@Vector(N, T)`, Rust's `std::simd::Simd<T, N>`, Swift's
  `SIMD4<Float>`, C#'s `Vector128<T>`): portable, and the compiler
  picks the instructions. Rust's integer vectors wrap on overflow where
  its scalars panic in a debug build.
- **Auto-vectorisation** (Go, short of assembly): nothing to rely on.

deox is placed for the second: both backends lower through
compilers that have vector types, generics take an integer constant
(§3.1), and the rules that make floats mean the same everywhere (§4.3)
are written. A vector type must keep that promise for lanes.

## The idea

A vector is a value of the prelude type `Simd[T, N]`: `N` lanes of the
number type `T`, operated on together. It is declared as `List` is,
`@builtin`, and the checker knows its operations.

```
let a: Simd[f32, 4] = [1.0, 2.0, 3.0, 4.0]     // an array literal adapts
let b = Simd[f32, 4].splat(0.5)
let c = a * b + a                              // lane by lane, two roundings
let x = c[2]                                   // a lane, as an array's element
println(f"{c}")                                  // [1.5, 3, 4.5, 6]
```

- **Lanes.** `T` is a fixed-width number: `i8` to `i64`, `u8` to `u64`,
  `f32` or `f64`. Not `int`, which means "an ordinary number" (§4.1)
  and not a width a register is cut into; nor
  the 128-bit integers, which no target has lanes of. A lane may be a
  secret of an integer lane type, `Simd[Secret[u32], 4]`, which has
  only the operations that are straight-line code (docs/secrets.md,
  step 9).
- **Widths.** `N` is a power of two, and `N` lanes of `T` are at most 512
  bits: `Simd[u8, 64]`, `Simd[f32, 16]`, `Simd[f64, 8]` at the most.
  Any such vector compiles on every target; one wider than the target's
  registers is two or four of them (below, "Targets").
- **Values.** A `Simd` is trivial, shareable, equatable, hashable with
  integer lanes, and formattable, as above. `arr as Simd[f32, 4]`
  converts from a `[4]f32` and `v as [4]f32` back (§3.3).
- **In memory** it is aligned as its lane is, so a field, a `List`'s
  element or a box needs nothing new from the allocator, and every load
  is unaligned, which costs nothing on the cores of the last decade.

The spelling is Rust's `Simd<T, N>` with brackets. `Vec[f32, 4]` is
what a Rust reader takes for a growable list; `f32x4` would be a second
name for the same type, the kind of choice SYNTAX.md §1 avoids. With
one generic type, code generic in the width is written once, `fn
dot[N: int](a: Simd[f32, N], b: Simd[f32, N]) -> f32`.

## Operations

**Arithmetic** is lane by lane, through the operators, with both
operands of the one type, as everywhere (§3.1): `+ - * /` and unary `-`
on floats; `+ - *`, unary `-`, `& | ^ ~` and the shifts on integers. A
shift takes a count of any integer type, the same for every lane, or a
`Simd` of counts of the same width. Integers have no `/` and no `%`: no
target divides integer lanes, and lane by lane is a loop the program
can write.

**Comparisons** give a mask, through methods: `a.eq(b)`, `a.ne(b)`,
`a.lt(b)`, `a.le(b)`, `a.gt(b)`, `a.ge(b)`, each a `Mask[T, N]`. The
operators keep their meaning: `a == b` is a `bool`, true when every lane
is equal, so a `Simd` is a map key and an `assert` subject like any
value, and `a < b` is refused, because a vector has no order. A mask
has `&`, `|`, `^` and `!`, lane by lane, `m.any()`, `m.all()`,
`m.count()`, `m.first()` (an `Option[size]`, the lowest lane set) and
`m.bits()`, a `u64` with a bit per lane. `Mask[T, N]` converts to the
mask of another lane type of the same width, `m as Mask[u32, 4]` for a
`Mask[f32, 4]`, which costs nothing.

**Select** is the mask's: `m.choose(a, b)` takes each lane from `a`
where `m` is set and from `b` where it is not, so a clamp is
`v.lt(lo).choose(lo, v)`. This sketch first named it `select`, which
is a keyword; `choose` is the name std/crypto/subtle gives the same
operation.

**Shuffles** take the lanes as a constant: `v.shuffle([3, 2, 1, 0])` is
a `Simd[T, 4]` whatever the width of `v`, and `a.shuffle_with(b, [0,
4, 1, 5])` numbers the lanes of `a` and then those of `b`. A lane that
is not there is an error at the call, and an index that is not a
literal is refused, since the instruction is chosen at compile time.
`v.reverse()` is the common case with a name.

**Reductions** are `v.reduce_sum()`, `v.reduce_min()` and
`v.reduce_max()`, a `T`. A float sum's order is part of its result, so
it is fixed: a tree, `(v0 + v1) + (v2 + v3)` for four lanes, which is a
shuffle and an add a step on every target and under both backends.

**Loads and stores** are from and to slices, at an offset:
`Simd[f32, 8].load(xs, i)` reads `xs[i..i + 8]` and `v.store(&ys, i)`
writes it. Each is one bounds check, `i + N <= len`, not `N` of them,
and none where the source proves it (below). An array passed where the
slice is wanted is borrowed as for any `[]T` parameter (§3); a store
into an array takes a view of it, `v.store(&arr[..], i)`, as any `mut
[]T` parameter does.

**Lane functions**: `a.min(b)` and `a.max(b)`, `v.abs()`, `v.sqrt()`,
`v.floor()`, `v.ceil()`, `v.trunc()`, `v.round()`, all with the
meanings `math` gives them on one number, and `a.fma(b, c)` (below).
Conversions between lane types follow §4.4 per lane: `v as Simd[f64, 4]`
widens a `Simd[f32, 4]`, `f as Simd[i32, 4]` traps if any lane does not
fit, and `Simd[i32, 4].truncate(x)` and `Simd[u8, 16].saturate(x)` are
the named forms. `v.to_bits()` and `Simd[f32, 4].from_bits(u)` cross
between a float's lanes and their bits, and `Simd[T, N].from_bits(v)`
takes any `Simd` of the same width: the same bits under other lanes,
in the order a little-endian target's memory holds them, which is every
target's, so `Simd[u32, 4].from_bits(bytes)` reads a `Simd[u8, 16]` as
four little-endian words and costs no instruction. That is what
docs/hwcrypto.md's kernels need between a byte shuffle and the rounds;
it was settled there, in its step 3, over a method of its own.

## Integer lanes and overflow

§2.6 says integer arithmetic traps on overflow in every build, and that
no flag turns it off. A vector type is not a reason to make an
exception, so the operators trap: `a + b` on `Simd[i32, 4]` panics,
with the operator's usual message, if any lane overflows. The wrapping,
saturating and checked forms are named on the type, as for scalars
(§4.3): `Simd[u32, 4].wrapping_add(a, b)`,
`Simd[u8, 16].saturating_sub(a, b)`, and `Simd[i16, 8].checked_mul(a,
b)`, an `Option` that is `None` when any lane would differ.

The check costs more than a scalar's, which reads the flag the add
sets; a vector add sets none. An unsigned add compares the sum with an
operand, a signed one takes the sign of `(a ^ r) & (b ^ r)`, and the
lanes are joined into one test and one branch (`movemask` on SSE2,
`umaxv` on NEON, `v128.any_true` on WebAssembly): two to four
instructions an add, which step 7 measures. No target has an
overflowing multiply of lanes, so a checked product is the widened one
compared with its low half.

Code that wants arithmetic modulo 2^n says so, as today: the ciphers
already write `u32.wrapping_add` on every line (`std/crypto/chacha20`),
and their vector form is the same text, branch-free, with a wider type.
Bitwise operations, comparisons, selects and shuffles never trap. A
shift by a constant count at or past the lane's width is an error; by
a variable one, it traps, as for scalars.

Operators that wrap on vectors and trap on scalars, Rust's choice,
would make the type decide whether `a + b` is checked.

## Floats

Lanes follow §4.3 exactly. `+ - * /` and `sqrt` are correctly rounded
in each lane, and so give the scalar's bits: a lane of a vector
computation equals the same computation on that lane's numbers, which
is what lets a test compare a vector kernel with its scalar loop bit
for bit. Nothing is contracted. `a.fma(b, c)` is the one way to get a
fused multiply-add, rounded once, and it is exact on every target:
`llvm.fma` in IR, `__builtin_fma` per lane in C. Where the hardware has
no fused multiply-add, x86-64 below AVX2 and WebAssembly, that is a
call of the C library's exact `fma`, slow but the same bits. The
scalar form is `math.fma(x, y, z)`, which does not exist today and
comes with step 1.

`min` and `max` are `math.fmin` and `math.fmax` in each lane: when one
lane is NaN, the other. That is NEON's `fminnm` and LLVM's
`llvm.minnum`, but not SSE2's `minps` or WebAssembly's `f32x4.min`,
which treat NaN each in their own way; there a comparison and a select
make up the difference. A `min` whose result depended on the target
would break "one call has one result" (§4.3), and so would
WebAssembly's relaxed SIMD, which is not used.

Writing this found one thing to fix first. The LLVM backend marks
scalar `fadd`, `fsub` and `fmul` `contract` (`binary` in
internal/cgen/llvm.go), which lets the code generator fuse whatever
`-ffp-contract=off` says: clang compiles such a pair to `fmadd` for
arm64, and to `vfmadd213sd` under `-march=x86-64-v3`, with
`-ffp-contract=off` given. `MathFlags` (internal/target/cc.go) says nothing fuses in the IR
unit; on arm64 under `-backend=llvm` it does. Step 1 removes the flag.

## Bounds

A load is checked once, for its whole range, and the checker proves the
usual loop (internal/checker/bounds.go) with one more shape: a load or
store of `N` lanes at `v` where `v + N <= xs.len()` holds, under the
same rules as `v < xs.len()` for an index (§2.6). The sum traps if it
overflows, so the fact is sound.

```
/// The dot product of xs and ys over their common length.
fn dot(xs: []f32, ys: []f32) -> f32 {
    let mut acc = Simd[f32, 8].splat(0.0)
    let mut i: int = 0
    while i + 8 <= xs.len() && i + 8 <= ys.len() {
        acc = Simd[f32, 8].load(xs, i).fma(Simd[f32, 8].load(ys, i), acc)   // no check
        i += 8
    }
    let mut total = acc.reduce_sum()
    while i < xs.len() && i < ys.len() {
        total += xs[i] * ys[i]
        i += 1
    }
    return total
}
```

Its result is not the scalar loop's, since the program chose another
order and a fused product, but it is the same on every target.

## A worked example: mandelbrot

`bench/mandelbrot` counts escape iterations a pixel at a time; here,
four pixels, a lane each:

```
fn escape4(cr: Simd[f64, 4], ci: Simd[f64, 4]) -> Simd[i64, 4] {
    let two = Simd[f64, 4].splat(2.0)
    let four = Simd[f64, 4].splat(4.0)
    let one = Simd[i64, 4].splat(1)
    let zero = Simd[i64, 4].splat(0)
    let mut zr = Simd[f64, 4].splat(0.0)
    let mut zi = Simd[f64, 4].splat(0.0)
    let mut n = zero
    let mut live = Mask[f64, 4].splat(true)
    for _ in 0..50 {
        live = live & (zr * zr + zi * zi).le(four)
        if !live.any() { break }
        let t = zr * zr - zi * zi + cr
        zi = two * zr * zi + ci
        zr = t
        n += (live as Mask[i64, 4]).choose(one, zero)
    }
    return n
}
```

Each lane does the scalar program's operations in its order, so the
total is the scalar's, `2000x2000 iterations: 97631088`, which the
suite checks every language against (bench/RESULTS.md).

## Targets

What a width costs on each target. The driver passes no `-march`
today, so amd64 is plain x86-64; the second row is a level of step 6:

| target | registers | fused multiply-add | 256-bit vectors |
|---|---|---|---|
| amd64 | SSE2, 128 bits | library call | two registers |
| amd64, `-cpu=x86-64-v3` | AVX2, 256 bits | an instruction | one register |
| arm64 | NEON, 128 bits | an instruction | two registers |
| wasi/wasm32 | simd128, 128 bits | library call | two registers |

A program that wants the target's width names it in a file per
architecture (§8.5), `type Lanes = Simd[f32, 8]` in `kernel_amd64.dx`.
The compiler never chooses one: a sum over eight lanes is not a sum
over four.

- **x86-64 levels.** `-cpu=x86-64-v2`, `-v3` and `-v4` go to the C
  compiler as `-march` and to the IR as `target-cpu`, and into the
  cache key. The runtime reads `cpuid` before `main` and panics with
  the level it lacks, rather than die of an illegal instruction.
- **WebAssembly.** The build adds `-msimd128` (internal/wasmbuild),
  which wasmtime and the browsers have run since 2023. Today it is not
  given, and clang scalarises vector code.
- **Freestanding.** Under `-mgeneral-regs-only`, which a kernel adds
  through `$DEOX_CFLAGS` (docs/freestanding.md), gcc refuses to return
  a `vector_size` value ("SSE register return with SSE disabled"). The
  driver reads `$DEOX_CFLAGS` and asks for the fallback: integer lanes
  in general registers, and float lanes refused, as scalar floats are
  under that flag.
- **tcc**, which a fast build leaves out while its frames cannot be
  measured (#2358, internal/target/fast.go), has no vector extension,
  and would get the fallback too.

The **portable fallback** is a struct of `N` lanes and a loop per
operation, with the same checks and order of additions. It is also the
reference that every test compares the vector lowering with.

## Lowering

**The C backend** declares one type per `Simd` used:

```
typedef float dx_simd_f32x8 __attribute__((vector_size(32), aligned(4)));
```

As built (step 2), that vector is the member `a` of a struct, which
under the portable fallback holds an array of lanes instead. GNU C
(`-std=gnu11`, as today) gives these types operators, lane
subscripts and comparisons that yield 0 and -1. Integer arithmetic is
done unsigned, where wrapping is defined, with the overflow test beside
it; shuffles are `__builtin_shufflevector`, lane casts
`__builtin_convertvector`, loads `__builtin_memcpy`. gcc warns
(`-Wpsabi`) that a vector wider than the registers is passed in memory;
every unit is built with the same flags, so the warning is turned off.
A vector wider than 16 bytes shares its struct with an array of its
lanes, in a union: a struct of one such vector is passed in a register
where the function's target has them (AVX, AVX-512), and a `@clones`
copy calling a helper built for the baseline would disagree with it,
while the union is passed in memory under every target.

**The LLVM backend** uses `<8 x float>`, masks as `<8 x i1>`, `fadd`
with no flags, `select`, `shufflevector`, `llvm.fma`, `llvm.minnum`, and
`llvm.sadd.with.overflow.v4i32` with `llvm.vector.reduce.or` before the
branch to the panic. A sum is its tree of shuffles, not
`llvm.vector.reduce.fadd`, which adds lanes one at a time. A function
generic in `T` or `N` is compiled by the C generator, as every generic
function is (`llEligible`); one over a concrete `Simd` goes through IR.

## Errors

Each says what to write:

```
error: cannot apply * to Simd[f32, 4] and f32; both operands of * have
       one type: write v * Simd[f32, 4].splat(k)
error: Simd[f32, 4] has no order, and < gives a bool; compare the lanes
       with a.lt(b), a Mask, and use .any(), .all() or .choose()
error: a Mask[f32, 4] is not a bool; write m.any() or m.all()
error: Simd[f32, 3]: a Simd has a power of two lanes; write
       Simd[f32, 4] and leave a lane unused
error: int is not a lane type; write Simd[i64, 4]
error: Simd[u32, 4] has no /: no target divides integer lanes; divide
       lane by lane, q[i] = a[i] / b[i], or shift
error: the lanes of a shuffle are a literal, [3, 2, 1, 0]: the
       instruction is chosen when the program is compiled
```

## Alternatives not taken

- **Intrinsics.** Three sets of names for one program, and a CPU that
  lacks one is an illegal instruction. An instruction with no portable
  form is a call of C, which costs nothing (§9).
- **Arithmetic on `[N]T` arrays**, as in Odin and GLSL: no new type,
  but an array's layout is fixed by `@c` and the FFI, and every `a + b`
  on arrays would raise the question of whether it is a vector.
- **A width the compiler chooses**, C#'s `Vector<T>` or a `Simd[f32]`
  with no `N`: the same source would sum in a different order on
  another machine, and a float result would depend on it.
- **Auto-vectorisation only.** It stays, for scalar loops, but nothing
  tells the program whether it happened, and a hash's rounds across
  blocks are not what it finds.

## How it would be built

Each step stands alone, with its own test:

1. **No contraction, and `math.fma`.** Remove `contract` from the LLVM
   backend's scalar float operations (internal/cgen/llvm.go), and add
   `math.fma` as a builtin over C's `fma` (std/math/math.dx, both
   backends, and an exact one in `deox_float.c` for the freestanding
   runtime). Test: `mathsame.dx` gains products whose fused and
   unfused results differ, under both backends and arm64's qemu.

   *Done* with issue #2 (PR #24), before this sketch was merged. The
   LLVM backend's `fadd`, `fsub` and `fmul` carry no `contract`
   (`binary` in internal/cgen/llvm.go), and the comment on `target.MathFlags` says
   why they must not. `math.fma(x, y, z)` is a builtin over C's `fma`
   (std/math/math.dx), with an exact one on 128-bit integers in
   deox_free.c for the freestanding runtime. Tested by
   `TestNoFPContract`, which reads the IR for the flag and builds that
   IR for arm64, which must have no fused instruction; by mathsame.dx,
   whose fused and unfused cases differ, under both backends; and by
   `TestFreestandingMath`, which holds the freestanding `fma` bit for
   bit to the C library's.
2. **`Simd[T, N]` and `Mask[T, N]`** in the prelude, the checker
   (lanes, widths, operators, trapping and named integer forms,
   comparisons, select, conversions) and the C backend with the
   fallback. Test: every error above in
   internal/checker/testdata/err/simd.dx; in `TestPrograms`, each
   operation against its scalar loop, under gcc, clang and the fallback.

   *Done.* `Simd[T, N]` and `Mask[T, N]` are builtin types of the
   prelude (std/prelude/simd.dx), plain bits that copy as a number
   does (`types.Opaque.Trivial`), and every operation is a builtin
   method there: `+ - * /` and unary `-` reach `add`, `sub`, `mul`,
   `div` and `neg` through the operator methods of SPEC §3.1, and
   internal/checker/simd.go adds what a signature cannot say: the lane
   types and widths (`checkSimdShape`), the operators each lane type
   has, `& | ^ ~ << >>` and a mask's `!` as calls of `bitand` and its
   kin recorded in `OpCalls`, compound assignments written out, `==`
   through `equals`, a number beside a vector, an order and a mask
   where a bool is wanted refused with the messages above, a lane as
   `v[i]`, an array literal where a `Simd` is wanted, `arr as Simd[T, N]`
   and `v as [N]T`, a conversion of lanes, and the named integer forms
   held to integer lanes. A type argument may now be an integer,
   `Simd[f32, 4]` (`ast.ConstType`), and constant arguments compare
   and unify by value. The C backend (internal/cgen/simd.go) declares
   each instance as a struct whose member `a` is a GNU C vector
   aligned as its lane, or an array of lanes where `DX_SIMD_VECTORS`
   (deox_core.h) is 0, for tcc and for `-DDX_SIMD_PORTABLE`; each
   builtin's body is written both ways, the vector form adding in
   unsigned lanes and testing every lane for overflow with one branch,
   a product checked lane by lane, the loop the reference. The LLVM
   backend compiles a function that touches a vector in the C unit
   until step 5 (`llKeepsInC`), and `types.LayoutOf` lays one out. A
   shift by a `Simd` of counts, hashing a `Simd`, and the lane
   functions and reductions of step 4 are not built. Tested by
   ok/simd.dx, each operation against its scalar loop, in
   `TestPrograms` and `TestLLVMBackend`; by `TestSimdLowerings`, which
   builds it with every C compiler present as vector code and in the
   portable form and holds every build to the same output; by
   `TestSimdTraps` for overflow, negation, shift counts and lane
   indices in both forms; and by err/simd.dx.
3. **Loads and stores, and the bounds proof.** The new shape in
   internal/checker/bounds.go. Test: bounds_test cases for the shape
   and its failures; the generated C of `dot` has no `dx_bounds` in
   its loop.

   *Done.* `Simd[T, N].load(xs, i)` takes a `[]T` and
   `v.store(&ys, i)` a `mut []T` (std/prelude/simd.dx), and each is
   one check, `i <= len && len - i >= N`, which cannot wrap, with an
   index's message, `index out of range`. The bounds pass
   (`lanes` in internal/checker/bounds.go) reads a load or store as the
   indices `i` to `i + N - 1`: proven by a fact `i + k < xs.len()` with
   `k >= N - 1`, by `i + k < c` on a fixed array with room for the
   last lane, or by a constant `i`, and an error when a constant puts a
   lane past a fixed array's end. `i + k <= xs.len()` is now a fact,
   `i + k - 1 < xs.len()`, which is the test a loop of loads writes,
   and a store's `&ys` no longer drops what is known of `ys`'s length,
   since a store changes elements only. The slice may be `xs`, `&xs`,
   `xs[..]` or `&xs[..]`. A proven call is in `Info.LanesInBounds`,
   and the C backend writes it as the copy inline,
   `__builtin_memcpy`, rather than call the checked builtin
   (`simdLanesProven`); the LLVM backend compiles a function with
   vectors in C until step 5. A `mut` slice parameter keeps its checks,
   as it does for an index, since §2.6 gives it no facts. Tested by
   `TestLanesProofs`, the proven and checked shapes and their
   failures; by err/simd.dx for the constant errors; by ok/simd.dx,
   whose `dot` is the sketch's with `+` for `fma` against the same sum
   one element at a time, and whose stores go through an array and a
   slice variable, in every lowering of `TestSimdLowerings`; by
   `TestSimdLoadsProven`, which finds neither `dx_bounds` nor a call of
   the load in `dot`'s C; and by `TestSimdTraps` for a load past the
   end, one at an offset where `i + N` would wrap, and a store.
4. **Shuffles, reductions and the lane functions.** Test: step 2's
   comparison extended, NaN lanes and the tree order of a sum included.

   *Done.* `reverse`, the reductions and the lane functions are
   builtin methods of std/prelude/simd.dx; `shuffle`, `shuffle_with`,
   `to_bits` and `from_bits`, whose result type no signature can say,
   are typed by the checker (`simdLaneCall` in
   internal/checker/simd.go) and recorded as conversions of their
   operands, a shuffle's lanes in `CallInfo.Lanes`. A shuffle's lanes
   are an array literal of integer literals, any count that makes a
   `Simd`, each checked against the lanes there are; the C backend
   builds the result from the operands' lanes (`simdShuffle`), which
   the C compiler makes one shuffle. A float `reduce_sum` adds a tree
   of adjacent pairs; an integer one adds in 128 bits and traps when
   the sum does not fit the lane, so its order does not matter.
   `min` and `max` on floats are `math.fmin`'s and `math.fmax`'s with
   `-0.0` below `0.0`, so that they and `reduce_min` and `reduce_max`
   depend on neither the target nor the order. `sqrt` and the roundings
   go through `double`, which is exact for an `f32` lane; `fma` is
   `__builtin_fma` or `__builtin_fmaf` per lane. These bodies are loops
   over the lanes in both forms, left to the C compiler to vectorise;
   step 5 gives the IR its intrinsics, and step 6 an `fmaf` to the
   freestanding runtime. Tested by ok/simd.dx's `lane_functions`, each
   against its scalar code bit for bit: shuffles against indexing, a
   sum whose tree and sequential orders differ, NaN lanes in `min`,
   `max`, the reductions and `fma` against `math`, signed zeros, a
   product that only `fma` keeps, and the encodings against
   `f32.to_bits`, in `TestPrograms`, `TestLLVMBackend` and every
   lowering of `TestSimdLowerings`; by `TestSimdTraps` for an `abs` of
   the minimum and sums that do not fit; and by err/simd.dx. Since
   docs/hwcrypto.md's step 3, `from_bits` takes any `Simd` of the
   same width, which ok/simd.dx's line of words from bytes holds.
5. **The LLVM backend,** in internal/cgen/llvm*.go. Test: the programs
   of steps 2 to 4 in `TestLLVMBackend`, the same bits as the C backend.

   *Done.* A function that touches a vector is IR now: `llKeepsInC`
   no longer keeps it in C. A `Simd` or a `Mask` lives in memory as
   every aggregate of the IR does, laid out as the C unit's struct,
   and an operation loads it as an LLVM vector `<N x T>`, computes,
   and stores the result, which LLVM keeps in registers
   (internal/cgen/llvmsimd.go). The builtins are open-coded where the
   IR says them as simd.go's C does, bit for bit (`simdOp`): float
   `+ - * /` and negation with no flags; integer `+ - *` and negation
   through `llvm.sadd.with.overflow` and its kin, the lanes' overflow
   bits joined by `llvm.vector.reduce.or` before the one branch to
   the panic; the bit operations, the shifts with their count checked,
   the wrapping and saturating forms (`llvm.sadd.sat` and its kin),
   comparisons as `icmp` or `fcmp` widened to a mask's lanes, `==`
   through `llvm.vector.reduce.and`, `choose` as a `select`, `reverse`
   and the shuffles as `shufflevector`, a float `reduce_sum` as its
   tree of shuffles and adds, `sqrt`, the roundings, `abs` and `fma`
   as their intrinsics, and a mask's `any`, `all`, `count` and `bits`
   on its `<N x i1>`. A float `min` and `max` are `select`s, not
   `llvm.minnum`, which may order two zeros either way. A load or a
   store is the vector load or store at the slice's element, after
   step 3's one check unless the call is proven. An array literal, a
   lane, `as` between a `Simd` and an array or another `Simd`, are
   memory as an array's are. What stays the C builtin's, reached
   through its bridge: `format`, the Options of `checked_*` and
   `first`, an integer `reduce_sum`, `reduce_min` and `reduce_max`,
   and `truncate` and `saturate`. Tested by ok/simd.dx in
   `TestLLVMBackend`, the C backend's output bit for bit; by
   `TestSimdInIR`, which finds ok/simd.dx's functions in the IR and
   `dot`'s loads and products as `<8 x float>` with no check and no
   bridge; and by `TestSimdTraps`, each trap under the LLVM backend
   as well.
6. **Targets.** `-msimd128` for wasi/wasm32, the `-cpu` levels in
   internal/target with the start-up check, and the fallback under
   `-mgeneral-regs-only`. Test: step 2's program under wasmtime, arm64's
   qemu and `TestFreestanding`'s host; a v3 binary refused at start
   under qemu's `-cpu` for v2.

   *Done.* A wasi/wasm32 build is given `-msimd128`
   (`target.CFlags`), so a `Simd` is WebAssembly's 128-bit vectors;
   binaryen reads the feature from the module, and Asyncify runs as
   before. `deox build -cpu=x86-64-v2`, `-v3` or `-v4` (cmd/deox,
   `target.CPULevel`) passes `-march` to every C unit and the runtime
   and to the IR unit's clang, and writes `"target-cpu"` on the IR's
   functions, all in the cache keys; any other target is refused with
   the one to build for. The hosted runtime checks before `main`, in a
   constructor of the first priority built for the baseline with its
   own `cpuid`, what the compiler's macros say it may use (`__SSE4_2__`,
   `__AVX2__`, `__AVX512F__` and their kin, so a `-march` of
   `$DEOX_CFLAGS` is checked too), and panics with the level and the
   first feature the CPU lacks: `this program is built for x86-64-v3
   (deox build -cpu), and this CPU has no avx`. The fallback is the C
   compiler's to choose rather than the driver's: deox_core.h
   defines `DX_GENERAL_REGS_ONLY` where x86-64 has no `__SSE2__` or
   arm64 no `__ARM_FP`, which is what `-mgeneral-regs-only` does, and a
   `Simd` is then the struct of lanes. The freestanding runtime leaves
   out its float text and its math there, which gcc refused to compile
   under that flag before, so integer lanes build in a kernel and a
   float is refused where the program computes with one. Tested by
   `TestSimdWasm`, ok/simd.dx under wasmtime against the build for the
   machine; by `TestCrossBuildRuns`, ok/simd.dx for linux/arm64 and
   linux/riscv64 under qemu and both backends; by `TestFreestanding`'s
   `general-regs` case, testdata/freestanding/lanes.dx built with
   `-mgeneral-regs-only` and run on its host; by `TestCPULevel`, which
   refuses a level it does not know and one for arm64, and runs a v3
   build under qemu's `-cpu max`, where it prints, and `-cpu Nehalem`,
   where it panics, under both backends; and by `TestSimdFlags`.
7. **ChaCha20 over four blocks.** `std/crypto/chacha20` runs four
   blocks at once in `Simd[u32, 4]`, a block a lane, with
   `wrapping_add` as today, and keeps the scalar path for one. Test:
   its vectors and `chacha20poly1305`'s unchanged; a benchmark against
   the scalar path, and the same rounds with trapping `+`, to put a
   number on the overflow section. `blake3`'s four chunks follow.

   *Done.* `Cipher.xor` takes whole blocks four at a time while four
   are left (`blocks4`, since #535 in std/crypto/internal/chacha): sixteen
   `Simd[u32, 4]`, word i of the four states in one, their counters
   `next` to `next + 3`, and `quarter4`, the scalar quarter-round's
   text over a vector with `Simd[u32, 4].wrapping_add`, on the columns
   and the diagonals; word i of block k is lane k of the result. The
   rest goes one block at a time, as before. The fourth block's counter
   is never past the last, which `left()` checks, so no lane's counter
   wraps. Writing it found two costs in step 5's lowering, fixed
   here: a vector result, and a local vector or array of vectors, was
   a slot of the frame that the panic handler reaches, which LLVM
   could not keep in a register. A value of lanes alone has nothing to
   drop, and is a plain alloca now (`lanesOnly` in
   internal/cgen/llvmsimd.go), unless an `onexit` mentions it; under the
   LLVM backend the four-block path had been ten times slower than C.
   Tested by the vectors of chacha20 and chacha20poly1305, unchanged,
   under both backends, and by `four_blocks_at_once_are_four_blocks`,
   which holds the four-block path to the one-block one at every
   length around the step and from counters that put the fourth block
   on the last. Measured by the benchmarks of chacha20_test.dx, on an
   arm64 laptop with NEON, best of ten under load: 1 MiB XORed at 309
   MB/s one block at a time and 594 MB/s four at a time with the C
   backend, 324 and 511 MB/s with the LLVM backend. The overflow
   section's number, `rounds4_trapping_add` against
   `rounds4_wrapping_add`, the rounds (the first half of each
   quarter-round) with every add trapping or wrapping over the same
   operands masked to 31 bits: 338 against 275 ns with C
   (23% more), 342 against 248 ns with LLVM (38%), and in the C
   compiler's code five instructions an add, the branch among them,
   on both NEON and SSE2. `blake3` is not done.
8. **mandelbrot and nbody** as above, nbody's pairs in `Simd[f64, 2]`
   or `4`. Test: `bench/suite.py`, which checks their output, and a
   section of bench/RESULTS.md against C, Rust and Zig.

   *Done.* bench/mandelbrot/simd is `escape4` above, four pixels of a
   row a vector and the row's last pixels one at a time;
   bench/nbody/simd holds each body's position and velocity in a
   `Simd[f64, 4]`, x, y, z and a zero, whose `reduce_sum` adds x and
   y, then z and the zero, then the two, which is the scalar's
   `(x + y) + z`. bench/suite.py builds a `bench/<name>/simd`
   directory with each backend (`simd`, `simd-llvm`) and holds its
   output to the others'. bench/RESULTS.md's section, on an Apple M5
   with NEON: mandelbrot 2000 in 246 ms with the C backend and 277
   ms with the LLVM one, against 879 and 1375 ms for the scalar
   program and 1116 for C; nbody no faster than the scalar program,
   0.22 against 0.19 s, since three coordinates fill three of four
   lanes, which are two registers on NEON, and a distance is a sum
   across them. There is no Rust or Zig in the section: neither was
   on the machine.
9. **Choosing at run time.** `@clones("x86-64-v3")` on a function, an
   attribute added to SYNTAX.md §16, compiles it for the baseline and
   for each level named; a call goes through a pointer the runtime sets
   from `cpuid` before `main`, so no version runs on a CPU that lacks
   it. It is not an ifunc, which only ELF has. Test: each version run
   under qemu's `-cpu`, with the same result.

   *Done.* `@clones("x86-64-v2", "x86-64-v3", "x86-64-v4")`, any of
   them once each, is checked in internal/checker/clones.go (a level
   it does not know, one named twice, none, a non-literal, and
   `@inline`, `@cpu` or `@kernel` beside it, are errors) and recorded
   in `Info.Clones`. The C backend (internal/cgen/clones.go) writes
   the body once under `NAME__base` and once a level under
   `NAME__v3` and its kin, each with `target("arch=x86-64-v3")`, and
   `NAME` itself forwards its arguments through `NAME__ptr`, which a
   constructor sets before `main` to the copy of the highest level
   named that the CPU has; until then it holds the baseline's. The
   CPU's level is `dx_cpu_x86_level` (deox_core.c), its own `cpuid`
   and `xgetbv` built for the baseline, which step 6's start-up check
   now calls as well. All of it is under `DX_CPU_KERNELS` on x86-64:
   on arm64, under tcc and in the portable form the function is
   compiled once, as written, so the same source builds everywhere.
   A method is cloned as a function is, and so is every instance of a
   generic one. Under the LLVM backend a cloned function stays in the
   C unit (`llKeepsInC`), as a `@cpu` one does. A `@nopanic` function
   is compiled once: its entry is not the forwarder's. SYNTAX §16 has
   the attribute. Tested by err/clones.dx; by `TestClonesC`, which
   reads the copies, the pointer, the constructor's order and the
   forwarding in the C for linux/amd64; by testdata/clones.dx in
   `TestPrograms` and `TestLLVMBackend`, a cloned `mix` against the
   same function without the attribute, bit for bit, and a cloned
   method; and by `TestClones`, which runs it under qemu's `-cpu
   qemu64`, `Nehalem`, `Haswell` and `max`, with each backend, to the
   same output.

## Open questions

- **Iterating by chunks.** `for v in simd.chunks[8](xs)`, with the tail
  left over, would say once what every kernel writes by hand.
- **Gathers and scatters**: a vector of indices is a vector of bounds
  checks. Not needed by the first users.
- **`@build(cpu == "x86-64-v3")`** would let a file pick its width by
  level, and multiply the configurations to test.
- **Scalars beside vectors.** `v * Simd.splat(k)` is long.
  docs/operators.md proposes a scalar for a type, which `Simd[T, N]`
  would take as `T`, so that `v * k` is written.
- **SVE and RISC-V vectors**, whose width is the machine's, would be a
  type of their own, if a target came that needed one.
