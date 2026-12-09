# Operators with a scalar: a design sketch

Status: built. Steps 1 to 7 of "How it would be built" are done; the
*Done* paragraphs say what was built and how it is tested. It is written to find out how far
the arithmetic operators of user types can reach, for vectors, matrices
and exact numbers, while a reader still knows what `*` means from one
declaration and the language still has no overloading.

Issue: [#12](https://github.com/poolpOrg/deox/issues/12).

## Why

SPEC §3.1 gives a user type its operators through methods of one shape:
`a + b` is `a.add(b)` when the type declares `fn (a: T) add(b: T) ->
T`, both operands borrowed and of the type. Everything else is refused,
and the rule says why: with no overloading a type has one `mul`, and a
`mul` free to take a `float` would make `*` a product in one library and
a scaling in the next.

That rule leaves out the four things the people who most want operators
write most often:

- **Games and physics** scale vectors by numbers on every line:
  `p.vel += p.acc * dt`. Before step 1 that was `p.vel +=
  p.acc.scale(dt)`, and `p.acc * dt` was refused with `mismatched types
  Vec3 and f32; there are no implicit conversions, convert one side
  explicitly`, advice that cannot be followed.
- **ML and numerical code** index matrices and tensors, `m[i, j]`.
  Before step 2, `m[i]` on a user type was `cannot index M; use its
  get() method if it has one`: indexing stayed built in because a
  method cannot return a mutable borrow (§3.1, §8.2), and that is also
  why `OrderedMap` has no `m[k]`.
- **Mathematicians** write powers, and there is no exponent operator:
  `2 ** 3` parses today as `2 * *3`, a dereference.
- **Generic algorithms** over exact numbers: a polynomial evaluated, a
  system solved, the same code over `float`, `bigint.Int` and a rational.
  `numeric` admits the built-in numbers only (`types.IsNumeric`), and a
  type parameter has no operators but those of its bounds, so `T: Ring[T]`
  with an interface of `add` and `mul` methods works and `a + b` in it
  is `cannot add values of type T`.

Other languages answer with overloading. C++ lets any operator take any
operands, so `a * b` is read by overload resolution. Rust's `Mul<Rhs>`
takes any right operand and `impl Mul<Vec3> for f32` writes `k * v`;
`Index` and `IndexMut` return references; generic numerics live in the
`num-traits` crate. Kotlin and Swift declare operator functions of any
shape; Python has `__rmul__`, `**` and `__getitem__` with a tuple key,
which is what NumPy's `a[i, j]` is. Go has none of it: `z.Add(x, y)`.

Each of these trades reading for writing. deox can do better
because it already has the half that matters: an operator is one
method of one fixed shape, found from the type. This sketch adds a few
more fixed shapes, and no choice among several.

## The idea: one scalar for a type

A type that declares a method of the shape

```
fn (v: T) scale(k: S) -> T
```

where `S` is a number type (a built-in number, or a type declared over
one), has `S` as its **scalar**, and with it:

- `v * k` and `k * v`, both `v.scale(k)`;
- `v / k`, which is `v.unscale(k)` when the type also declares
  `fn (v: T) unscale(k: S) -> T`, with the same `S`;
- `v *= k` and `v /= k`, the assignments written out, as `+=` is today.

Because there is no overloading, a type has one `scale`, and so one
scalar. Reading `v * k`, the operand that is not a number is the type,
and its one `scale` is what the operator means: one declaration, as
for `add`. `T * T` stays `mul` and `T * S` is `scale`; which applies is
decided by the operands' types, which a reader of the line already
needs for every operator.

```
pub struct Vec3 { pub x: f32, pub y: f32, pub z: f32 }

pub fn (a: Vec3) add(b: Vec3) -> Vec3 { return Vec3{ x: a.x + b.x, y: a.y + b.y, z: a.z + b.z } }
pub fn (a: Vec3) neg() -> Vec3 { return Vec3{ x: -a.x, y: -a.y, z: -a.z } }
pub fn (v: Vec3) scale(k: f32) -> Vec3 { return Vec3{ x: v.x * k, y: v.y * k, z: v.z * k } }
pub fn (v: Vec3) unscale(k: f32) -> Vec3 { return Vec3{ x: v.x / k, y: v.y / k, z: v.z / k } }

fn step(p: mut Particle, dt: f32) {
    p.vel += p.acc * dt                  // p.vel = p.vel.add(p.acc.scale(dt))
    p.pos += dt * p.vel                  // the same scale, from the left
    p.vel *= 0.99                        // a literal takes the scalar's type
    p.mid = (p.pos + p.prev) / 2.0       // unscale, a division in each field
}
```

The rules that make it narrow:

- **`k * v` is `v.scale(k)`.** A built-in number commutes with
  everything it scales in the algebras this serves: vectors, matrices,
  quaternions, polynomials. A type for which it does not is not scaled
  by a number. Operands are still evaluated as written, `k` before `v`
  (SYNTAX.md §14): the call `OpCalls` records for the backends carries
  that order, since `v.scale(k)` written out would evaluate `v` first.
- **`k / v` is refused,** and so is `v % k`: neither has one meaning.
- **`/` is its own method.** `v / k` is not `v.scale(1 / k)`, which
  rounds twice and may differ in the last bit; `unscale` is what the type
  says division by its scalar is.
- **No conversion.** A value of another number type is refused, with
  the conversion to write; a literal takes the scalar's type, as it
  takes any type wanted of it (§4.2).
- **The shape is fixed** as for `add`: the receiver and `k` borrowed,
  no type parameter, a new `T` returned. A `scale` of another shape,
  `fn (p: mut Point) scale(k: float)` as in SYNTAX.md §6, is a method and
  no operator, and `p * 2.0` on its type says so.
- **What was there is unchanged.** Unary `-` is `neg`, `==` is
  `equals` or the derived equality, `v == k` is refused, and there is no
  unary `+`.

The hint the checker printed before step 1 already told users to
write `v.scale(k)`. Code that followed it gets the operator without a
change.

## Powers

`a ** b` is the exponent, for the three cases that have one meaning:

- **Integers.** `x ** n` with `x` of an integer type and `n` a `u64`:
  repeated multiplication, which traps on overflow as `*` does (§4.3).
  A signed exponent is converted, `x ** n as u64`, and the conversion
  traps on a negative one (§4.4). The named forms are on the type, as
  for the other arithmetic: `i64.pow(x, n)`, `i64.checked_pow`,
  `wrapping_pow` and `saturating_pow`; `math.ipow` becomes a call of
  `int.pow`.
- **Floats.** `x ** y` with both of one float type is `math.pow(x, y)`,
  a call of the library at run time, inexact as §4.3 says. `x ** 2` is
  that call too, and not `x * x`, which rounds once and may differ;
  code that wants the square writes `x * x`. `f32` calls the library's
  `powf`, which joins the functions the C compiler is told nothing of
  (`libmCalls`, internal/target/cc.go).
- **User types**, through `fn (x: T) pow(n: u64) -> T`. `bigint.Int`
  has exactly that method today, so `x ** 100` works on it unchanged;
  a matrix's power is the same shape.

`**` binds tighter than `*` and looser than the postfix forms, and its
two readings are refused instead of chosen: `-x ** 2` is an error that
asks for `-(x ** 2)` or `(-x) ** 2`, and `a ** b ** c` one that asks for
the parentheses. Associativity then never matters, and nobody has to
remember Python's rule. There is no `**=`.

The case against is SYNTAX.md §1: Rust, Go and Swift have no `**`, and
the rule is to avoid syntax that diverges from them for the sake of
brevity. The answer is that `**` is not a shorthand for something those
languages spell another way; `.pow()` stays, and a programmer from them
never writes `**` by mistake. A programmer from Python, Fortran or
JavaScript reads it with the meaning it has here. What it costs is the
lexer: `a**p` inside `unsafe` means `a * *p` today. The formatter
writes that as `a * *p`, no `.dx` file in the repository has `**`
outside a string or a comment, and the error for `a**p` says to write
`a * *p`.

## Indexing

A user type gets `a[i]`, and `a[i, j]` with any number of indices,
through two methods of fixed shapes:

```
fn (m: T) index(i: I, j: J) -> borrow E
fn (m: mut T) index_mut(i: I, j: J) -> mut E
```

`index` is a returned borrow of today (§2.9), derived from the
receiver: `m[i, j]` reads, and a `let e = m[i, j]` borrows from `m` as
`let v = xs[i]` borrows from a list. `index_mut` is the one new thing:
a **returned mutable borrow**, derived from its `mut` receiver. It is
what lets `m[i, j]` be assigned, changed with a compound assignment,
passed as `&m[i, j]` and used as the receiver of a `mut` method.

```
pub struct Matrix { rows: int, cols: int, data: List[float] }

pub fn (m: Matrix) index(i: int, j: int) -> borrow float {
    assert(i < m.rows && j < m.cols, "matrix index out of range")
    return m.data[i * m.cols + j]
}

pub fn (m: mut Matrix) index_mut(i: int, j: int) -> mut float {
    assert(i < m.rows && j < m.cols, "matrix index out of range")
    return m.data[i * m.cols + j]
}

fn trace(m: Matrix) -> float {
    let mut t = 0.0
    for i in 0..m.rows { t += m[i, i] }
    return t
}

m[0, 1] = 2.5
m[1, 1] += m[0, 1]                       // the right side first, then one index_mut
```

Why this is safe without new lifetimes:

- A `mut E` result is never bound to a name. It is used where a
  place is wanted, in the one statement that indexes, and is gone at
  the end of it, as the place `m[k]` of a built-in `Map` is (§8.2).
  `let e = m[i, j]` calls `index`, not `index_mut`.
- While it lives, the receiver is mutably borrowed, under the
  exclusivity rule of §2.9. `m[0, 0] = m.rows` is accepted, since an
  assignment evaluates its right side first and `m.rows` is a copy;
  `swap(&m[0, 0], &m[1, 1])` is refused, as two mutable borrows of `m`.
- Inside, the result must be reached from the receiver itself through
  fields and built-in indexing, as a returned slice must be from its
  parameter (§2.9): `return m.data[k]`, not a local.
- Through a `ref mut` handle, `h[i, j] = x` is a `mut` call through the
  handle and takes its exclusivity flag, as any `mut` method does.

The checks are the method's. §2.6's proofs leave out a check of the
built-in collections only; a user index is a call, and the `assert` in
it stays unless the C compiler, after `@inline`, finds it proven. Both
methods take the same index types and give the same `E`, and a type
with `index_mut` must have `index`. `index` may return any borrow,
`-> borrow []float` among them, so `m[i]` can be a row and `m[i][j]` an
element of it.

## Generic code over numbers

A type parameter has no operators of a user type's (§3.1). This sketch
adds two markers that give it some:

- **`ring`**: `+`, `-`, `*`, unary `-`, `+=` and the like, and the
  functions `T.zero()` and `T.one()`.
- **`field`**: a `ring`, and `/`.

The built-in integers are rings and the built-in floats fields, with
`zero` and `one` defined by the language as the limits are (§4.1). The
integers are not fields: `/` on them truncates, which is not the
inverse of `*`, and an algorithm correct over a field gives wrong
answers over `int` without a word. A user type is a ring when it has
`add`, `sub`, `mul` and `neg` in the operator's shape and the functions
`fn T.zero() -> T` and `fn T.one() -> T`, and a field when it also has
`div`. `numeric` implies `ring`, so a numeric parameter passes on to a
ring-bounded one. A ring-bounded body uses no literals, since no method
gives a user type one: `T.zero()` is written where `0` would be.

```
fn horner[T: ring](coeffs: []T, x: T) -> T {
    let mut acc = T.zero()
    for c in coeffs { acc = acc * x + c }
    return acc
}

/// a x + b y = e and c x + d y = f, by Cramer's rule.
fn solve2[T: field](a: T, b: T, c: T, d: T, e: T, f: T) -> (T, T) {
    let det = a * d - b * c
    return ((e * d - b * f) / det, (a * f - e * c) / det)
}
```

`horner` runs over `int`, where `*` traps on overflow, over `float`, and
over `bigint.Int`, which needs only `fn Int.zero()` and `fn Int.one()`
beside the package's `zero()` and `one()`. `solve2` runs over `float`
with its roundings and over a rational exactly.

`decimal.Decimal` stays out. Its `add` returns a `Result` because a sum
may need more than 38 digits; `a + b` on it is arithmetic that panics
then (its `add` is `@trap`, see "Operators that trap"), but a ring's
`add` returns the type itself, and generic code over a ring keeps that
promise. The error says so and names the method to call.

Generic functions are compiled by the C generator only (`llEligible`,
internal/cgen/llvm.go). In each instance it emits the built-in
operator where `T` is a number and the method call where it is a user
type, as it binds a field's type for each round of a fields loop
(internal/cgen/reflect.go). The LLVM backend sees neither.

## Errors

Each says what to write:

```
error: Vec3 has no scale(k: f32), which v * k calls; a method
       fn (v: Vec3) scale(k: f32) -> Vec3 defines v * k and k * v on it
error: Vec3 is scaled by f32, its scale's parameter, not float; convert
       the number: v * k as f32
error: k / v: unscale divides a Vec3 by a number, v / k, and nothing
       divides a number by a Vec3; call the method k / v stands for
error: -x ** 2 reads two ways; write -(x ** 2) or (-x) ** 2
error: a ** b ** c reads two ways; write a ** (b ** c) or (a ** b) ** c
error: the exponent of ** on i64 is a u64; convert it, x ** n as u64,
       which traps on a negative n
error: a**p is now a power; for a product with a dereference write a * *p
error: cannot index Matrix; a method fn (m: Matrix) index(i: int) ->
       borrow E defines m[i] on it
error: Matrix has index but no index_mut, so m[i, j] is read and not
       assigned; declare fn (m: mut Matrix) index_mut(i: int, j: int)
       -> mut float
error: decimal.Decimal is not a ring: its add returns
       Result[decimal.Decimal, decimal.Error], and an operator returns
       the type itself; call the method and handle the result, a.add(b)?
```

## Alternatives not taken

- **Overloading by the right operand**, Rust's `Mul<Rhs>`: a type
  would have a `mul` for each right operand, and `m * v` with two user
  types would need both declarations read. One scalar keeps one meaning
  per type.
- **`@scalar(f32) struct Vec3`**, an attribute: it says what `scale`'s
  parameter already says, in a second place to keep in agreement.
- **An associated type, `interface Scaled { type Scalar ... }`**: an
  interface method cannot name its implementer's type, since deox
  has no `Self`, so `scale`'s result cannot be written there; and
  associated types are inferred from methods structurally, so it would
  come back to the method.
- **`v * k` as `v.mul(T.splat(k))`**: a conversion of the scalar into
  the type, which is the implicit conversion §3 refuses.
- **`set(i, j, x)` for assignment**, with no returned mutable borrow:
  `m[i, j] += x` would locate the element twice, which is exactly why
  `+=` on a user type's element is refused today.
- **Literals in ring code**, `0` and `1` turned into `T.zero()` and
  `T.one()`: a literal would then be a call of a user's function, where
  everywhere else it is a constant.

## How it would be built

Each step stands alone, with its own test:

1. **`scale` and `unscale` as operators.** `v * k`, `k * v`, `v / k`,
   `*=` and `/=`, in the checker (`operatorMethod` and `userOperator` in
   internal/checker/expr.go, where `mismatched types` is reported
   today; compound assignment in stmt.go), with the order of `k * v`
   recorded beside its call in `OpCalls` (info.go) and read by both
   backends (internal/cgen/body.go, llvm.go). SPEC §3.1 and SYNTAX.md
   §14 rewritten. Test: internal/checker/testdata/ok/operators.dx with
   a `k` whose evaluation prints, run in `TestPrograms` and
   `TestLLVMBackend`; every error above in err/operators.dx.

   *Done.* `scalarOperator` in internal/checker/expr.go reads `v * k`,
   `k * v` and `v / k`, with `v` of a named type that is no number and
   `k` a number or a constant, as the call of the type's `scale` or
   `unscale`, found by `scalarMethod` in the shape above; the call is
   recorded in `OpCalls` as `add`'s is, and for `k * v` its `CallInfo`
   carries `ArgsFirst`, which both backends read to evaluate `k`
   before `v` (`callArgs` in internal/cgen/body.go, the call in
   internal/cgen/llvm.go). `v *= k` and `v /= k` go through the
   compound assignment's rewrite in stmt.go. `k / v`, `v % k`, a
   number of another type, a `scale` of another shape and an
   `unscale` whose parameter differs from `scale`'s are each refused
   with the message above. Tested by ok/operators.dx, run under both
   backends by `TestPrograms` and `TestLLVMBackend`, where a `k` and a
   `v` that print show the order, and by err/operators.dx. SPEC §3.1
   and SYNTAX.md §14 say the rule.
2. **`index` for reading, with any number of indices.** The checker's
   index expression (`ast.IndexExpr.Index` is already a list) and both
   backends, as calls. Test: `trace` above; `m[i]` as a row slice; a
   borrow of `m[i, j]` held while `m` is moved, refused.

   *Done.* `userIndex` in internal/checker/expr.go reads `m[i, j]`,
   with `m` of a named type that the language does not index (no
   array, slice, string, `List`, `Map` or `Simd` beneath it), as the
   call `m.index(i, j)` of a method in the shape above, found by
   `indexMethod`: the receiver and the indices borrowed, no type
   parameter, and a returned borrow. The call is recorded in `OpCalls`
   as `add`'s is, and both backends compile it where they meet the
   index (`genIndex` in internal/cgen/body.go, which also keeps it out
   of the places and the handle paths; `expr`, `place` and `exprBase`
   in internal/cgen/llvm.go). A range among the indices, a count that
   differs from the method's, an `index` of another shape, and an
   assignment to `m[i, j]` (the index_mut message above, which the
   checker knows from the assignment's target) are each refused, and
   `cannot index` on a type with no `index` names the method to
   declare. Tested by ok/operators.dx under both backends, with
   `trace`, a `Grid` whose `index` returns a row `-> borrow []float`
   indexed again, an element that owns its bytes, and indices that
   print to show the order; and by err/operators.dx, where a borrow of
   `names[0]` held while `names` is moved is refused. SPEC §3.1 and
   §8.2 and SYNTAX.md §14 say the rule.
3. **`index_mut` and the returned mutable borrow.** `-> borrow mut E`
   on a `mut` receiver, in the checker (borrow.go and the returned
   borrows of §2.9), a pointer in both backends. Test: assignment,
   compound assignment, `&m[i, j]` and a `mut` method through it; a
   `let` of it, two at once and a result not reached from the receiver
   refused; through a `ref mut` handle. The prelude's `OrderedMap`
   gains `m[k]`, and SPEC §8.2 loses the sentence that says it cannot.

   *Done.* The parser reads `-> borrow mut E` (`ResultMut` in ast and
   types), and the checker allows it on a method `index_mut` from a
   `mut` receiver only (`checkBorrowResult`); `checkIndexMutMethod`
   holds the method to the shape above and to an `index` beside it
   with the same indices and element. An `m[i, j]` is checked as the
   read, `index`, and where its place is then changed (an assignment's
   target, `&`, the receiver of a `mut` method, a `match mut`
   subject), `changeIndex` in internal/checker/expr.go walks the place
   down through fields and built-in indexing and records the index in
   `IndexMuts` as the call of `index_mut`, typed as the raw pointer
   `*mut E` it is to the backends, with the arguments the read was
   checked with, so nothing is evaluated or moved twice. The
   borrows are the read's, a place derived from the receiver, so two
   at once are refused as two mutable borrows of it. In the body,
   `placeReturn` asks that the result be reached from the receiver by
   fields and built-in indexing (or another type's `index_mut`), and
   records it in `PlaceReturns`; a call of `index_mut` by name is
   refused. Both backends see an `index_mut` instance as returning
   `*mut E` (`methodInstance` in internal/cgen/gen.go), return the
   place's address, and take the pointed-to place where the index is
   changed (`genPlace` in body.go; `place` in llvm.go), so `m[i, j] +=
   x` evaluates `x`, calls `index_mut` once and changes the place, and
   through a `ref mut` handle the change takes the handle's
   exclusivity flag. The prelude's `OrderedMap` gains `index` and
   `index_mut`: `m[k]` reads and changes the value of a key that is
   there, and panics on one that is not (`m[k] = v` does not insert,
   as a `Map`'s does). Tested by ok/operators.dx under both backends
   (assignment, a compound assignment whose right side prints before
   its indices, `&w[1, 0]`, a `List` element pushed to and replaced,
   and a `ref mut` handle), err/operators.dx (a call by name, two at
   once, a local returned, `-> borrow mut` elsewhere, `index_mut`
   without `index` or disagreeing with it, a change through `ref`),
   `TestContextualKeywords` in internal/parser, and
   `ordered_map_index` in std/prelude. SPEC §2.9, §3.1 and §8.2 and
   SYNTAX.md §5 and §14 say the rule. The tree-sitter grammar reads
   `-> borrow mut`.

   Since #608 step 11's part 6 the result is written `-> mut E`, as
   SYNTAX.md §5 has it: the place in the receiver, not a borrow.
   `-> borrow mut E` is an error whose fix, `deox fix`, takes `borrow`
   out (err/borrowmut.dx); the checker, the backends and the grammar
   read `-> mut E`.
4. **The named powers.** `T.pow`, `checked_pow`, `wrapping_pow` and
   `saturating_pow` on every integer type, in the checker and both
   backends; `math.ipow` kept as a call of `int.pow`. Test: every width,
   overflow trapping at its boundary, in both backends.

   *Done.* `IntOp` in internal/checker/expr.go names `pow` beside
   `add`, `sub` and `mul`, with no mode for the one that traps, and
   `intOp` checks the call: the base of the type named, the exponent a
   `u64`, and the result a `T`, or an `Option[T]` for `checked_pow`. A
   signed exponent is refused with the conversion to write, and so are
   a number with a unit, whose power would have another unit, and a
   secret, as the power is a loop over the exponent's bits. The power
   is by squaring, squaring only while bits are left, so an overflow is
   exact: once a square overflows the power does too. The C backend
   calls `dx_pow_S` and `dx_pow_overflow_S` of each width
   (internal/cgen/runtime/deox_core.h, `genPow` in body.go), the LLVM
   backend writes the loop in line (`pow` in llvm.go), and the
   compiler's evaluator computes it modulo 2^bits for the wrapping
   form (`intKind.pow` in eval.go). `math.ipow` is `int.pow(base, exp
   as u64)`. Tested by ok/powers.dx under both backends, in
   `TestPrograms` and `TestLLVMBackend`: every width at its boundary,
   (-2)^(w-1) fitting and 2^(w-1) or 2^w not, each form past it, the
   exponents 0 and `u64.max` against Python, values the compiler
   computed equal to the run time's (and held static data by
   `TestStaticData`), and a trap at each width; by err/intops.dx and
   `TestSecrets` for the refusals. SPEC §4.3 and §4.6 and SYNTAX.md §14
   say the rule.
5. **`**`.** The token (internal/lexer, internal/token), its precedence
   and the two refusals (internal/parser), the formatter, and the
   checker's three cases. Test: lexer and parser tests, `deox fmt`
   idempotent on it, `a**p` refused with its fix, `math.pow` called
   for floats under `mathsame.dx`, `x ** 100` on `bigint.Int` equal to
   `x.pow(100)`.

   *Done.* The lexer reads `**` as one token, `token.POW`, and the
   parser makes it the two stars it was where a type or an operand
   begins (`splitPow` in internal/parser), so `**T`, `**mut T` and
   `**pp` read as before; a unit's `s**2` takes the token. In an
   expression `**` binds tighter than `*` and looser than `as` and the
   prefix operators, and `parsePow` refuses `-x ** 2` (and `~x ** 2`)
   and `a ** b ** c` with the parentheses to write, quoting the source.
   `power` in internal/checker/power.go checks `x ** y` as a call
   recorded in `OpCalls`: on an integer `T.pow(x, y)`, checked by
   `intOp`, so it traps and is computed as step 4 built it; on two
   floats of one type a `CallBuiltin` "pow", which both backends
   compile as a call of the library's `pow` or `powf` (`powf` joins
   `libmCalls`); on a type with `fn (x: T) pow(n: u64) -> T` the call
   `x.pow(n)`. A constant base takes the type wanted of it. A signed
   exponent, floats of two types, an `f16`, a unit, a secret, a `pow`
   of another shape or none, and `x ** p` with a pointer `p` (which
   asks for `x * *p`) are each refused. Tested by `TestOperators` in
   internal/lexer, `TestPower` and `TestMessages` in internal/parser,
   `TestTreeIsFormatted` over the new files, ok/powop.dx under both
   backends (integers, floats, a `Mod7` with `pow`, the order of the
   operands, a trap), `mathsame.dx` with `**` beside `math.pow`,
   `powers_and_roots` in std/math/bigint (`x ** 100 == x.pow(100)`),
   err/powop.dx, and the tree-sitter corpus. SPEC §4.3 and SYNTAX.md
   §14 say the rule.
6. **`ring` and `field`.** The markers in internal/types/types.go and
   `implements` in internal/checker/checker.go, `zero` and `one` on the
   built-in numbers, and the C generator's choice per instance.
   `bigint.Int` gains `Int.zero()` and `Int.one()`. Test: `horner` over
   `int`, `float` and `bigint.Int`; `Decimal` refused with its message; a
   `numeric` parameter passed to a `ring` one.

   *Done.* `ring` and `field` are markers of the universe
   (internal/checker/checker.go), `MarkerImplies` makes `numeric` a
   `ring` and `float` a `field`, and `notRing` in
   internal/checker/ring.go is what `implements` asks of a type
   argument: a number without a unit or a secret (a field only if it
   is a float), or a type with `add`, `sub`, `mul`, `neg` (and `div`)
   in the operator's shape and `fn T.zero() -> T` and `fn T.one() ->
   T`, each missing piece named, and a fallible `add` with the message
   above. In a body bounded by `ring` and not `numeric`, `ringBinary`
   checks `a + b`, `a - b`, `a * b` and `a / b` (for a field) on two
   `T`, the unary `-` and the compound assignments, which stmt.go
   writes out, and records the call `a.add(b)` in `RingCalls`, with no
   method yet; a literal, `/` on a ring and `%` are refused. `T.zero()`
   and `T.one()` are a `StaticRef` (static.go), and on a number type
   `int.zero()` is the constant (`numberUnit`, through `Erased`). The C
   generator compiles each instance: the built-in operator and the
   constant where `T` is a number, and where it is a type of the
   program's own the call, whose method `methodInstance` finds on the
   type (`ringCall` and `numberStatic` in internal/cgen/reflect.go).
   `bigint.Int` gains `Int.zero()` and `Int.one()`; `rational.Rational`
   had them. Tested by ok/rings.dx under both backends, `horner` over
   `int`, `float` and `bigint.Int`, `solve2` over `float` and exactly over
   rationals, a `numeric` parameter passed on to a `ring` one, and a
   trap of `i64`'s `*` inside the ring body; and by err/rings.dx
   (`Decimal`, `int` as a field, a type without `add` or without
   `zero`, a string, a unit, a literal, `/` on a ring, `%`, an unbounded
   parameter passed on). SPEC §3.1 and §11.1 and SYNTAX.md say the
   rule. A type's `div` is taken as a field's division whatever it
   rounds to, so `bigint.Int`, whose `div` truncated, was a `field` by
   this rule until it lost `div`; see the open questions.
7. **`std/math/rational` and `std/math/complex`**, a field over
   `bigint.Int` and a field over `float` with `scale` by `float`. Test: a
   generic Gaussian elimination solving the same systems exactly over
   rationals and to a tolerance over `float` and complex numbers, with
   vectors drawn by a Python script against `fractions`, as `bigint`'s
   are (`scripts/bigint_vectors.py`).

   *Done.* The two packages were built under docs/rational-complex.md
   (#81): std/math/rational, a `Rational` over `bigint.Int` with the
   operator methods and `Rational.zero()` and `Rational.one()`, and
   std/math/complex, a `Complex[T: numeric]` with them too, `scale` by
   `T` and `/`. Both are fields by step 6. std/math/rational/gauss_test.dx
   holds one `solve[T: field + equatable + copyable]`, elimination with
   the first pivot that is not zero and back substitution, and runs it
   over the 60 systems of gauss_vectors_test.dx, drawn by
   `scripts/gauss_vectors.py` with their exact solutions from Python's
   `fractions`, 13 of them singular: exactly over `Rational`, to a
   relative 1e-9 over `float`, and over `Complex[float]` for the same
   systems multiplied by 2 - 3i, plus a system whose solution is
   complex. `r ** 3` on a `Rational` is its `pow`.

## Operators that trap (#471)

A method that can fail, `fn (a: Decimal) add(b: Decimal) ->
Result[Decimal, Error]`, is behind no operator: `a + b` is refused and
`a.add(b)?` is written. Money code reads better as arithmetic, and a
result past a Decimal's 38 digits is as much a mistake in the program
as an `i64` that overflows, which traps. `@trap` before the method
says the same of it:

```
@trap pub fn (a: Decimal) add(b: Decimal) -> Result[Decimal, Error] { ... }

let total = price * 3 + shipping     // panics past 38 digits, naming the operation
let exact = price.mul(3)?            // the Result, as before
```

`a + b` is then `trapped(a.add(b), "decimal.Decimal +")`, a function of
the prelude no program names: what `Ok` holds, or a panic with the type,
the operator and the error's message. It is checked and compiled as
that call, so both backends and the build-time evaluator have it with
nothing of their own, `+=` and unary `-` included. `@trap` goes before
`add`, `sub`, `mul`, `div`, `rem` or `neg` of the operator's shape but
for its result, a `Result[T, E]` whose `E` is an `Error`, with
`message() -> string`; anywhere else, and before a method of another
result, it is an error. A `@nopanic` function that uses the operator is
told so, and a `const` whose evaluation traps is a compile error. The
markers `ring` and `field` still ask for the shape without a `Result`.

*Done.* internal/checker/trap.go checks the attribute and writes the
call, `trapped` is in std/prelude/prelude.dx, and the evaluator calls a
method of a type parameter's bound, `e.message()` with `E: Error`, as
the method of the type the parameter is bound to. The checker's
testdata/err/trap.dx holds the misuses, and `TestTrapOperators` in
cmd/deox runs the operators under both backends, in a const, and to a
panic.

## Open questions

- **A matrix times a vector.** `m * v` with two user types is the next
  thing games and physics ask for. A second fixed shape, `fn (m: M)
  apply(v: V) -> V`, would give it, at the price of a reader needing
  both types' declarations for one `*`.
- **A user type as the scalar**: a polynomial over rationals is scaled
  by a rational. It works if `k * v` looks for `scale` on the other
  operand only when the first has no `mul` of the shape; whether that
  stays easy to read is unclear.
- **`+=` on any element.** With a place located once, `xs[i] += v` on a
  `List[Vec3]` could be allowed too, where today it is refused for
  reading its target twice.
- **Returned mutable borrows beyond `index_mut`.** The rule is general;
  a `get_mut` that returns `mut Option[V]` is the next candidate.
- **A user type's `div` as a field's.** By the rule of step 6 a type
  with `div` is a field, and `bigint.Int` had one, which truncated: an
  algorithm correct over a field gave wrong answers over it, as over
  `int`, which the markers refuse. *Settled* for bigint (issues #554
  and #556): `bigint.Int` has no `div` and so no `/`, and is a ring as
  `int` is, its quotients named by how they round (`div_trunc`,
  `div_floor`, `div_euclid`, `div_ceil`). A `div` stays the promise of
  an exact division: `ntheory.Mod[M]` keeps one and panics on a divisor
  that has no inverse, which only a composite `M` has
  (docs/polynomials.md). *Settled* for `Complex[T]` too: its `div` and
  `unscale` are declared `where T: field`, a method of some instances
  only (SPEC §11.8), so `Complex[float]` is a field and `Complex[int]`,
  the Gaussian integers, a ring, whose Euclidean division is
  `div_round` and `%` (`rem`).
- **Small integers in ring code.** `T.one() + T.one()` is how `2` is
  written; a `T.from_int(n)` would be shorter and is one more function
  every ring must have.
- **Units.** docs/units.md gives numbers a unit, and a `Vec3` of
  metres scaled by a time is a vector of another unit, which the fixed
  result of `scale`, the type itself, cannot say.
- **A vector-space bound,** `T: scales[float]`, for generic code over
  types with a scalar, such as an integrator written once for `Vec2`,
  `Vec3` and docs/simd.md's `Simd[f64, 4]`.
