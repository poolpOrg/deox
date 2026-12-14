# Rational and complex numbers: a design sketch

Status: built. Steps 1 to 6 of "How it would be built" are done; each
*Done* paragraph says
what was built and how it is tested. It is written to find out what a mathematician
needs from deox's numbers beyond the built-in ones and the two
exact types std already has, `bigint.Int` and `decimal.Decimal`, and
how much of that the operators and literals sketches already give.

Issue: [#81](https://github.com/poolpOrg/deox/issues/81).

This sketch takes over step 7 of [docs/operators.md](operators.md)
("`std/math/rational` and `std/math/complex`") and the rational type
that [docs/literals.md](literals.md) assumes ("The standard library has
no rational type. One, over `bigint.Int`, would take
`literal.Rational`"). It adds no syntax and no checker rule of its own:
everything below is library code over what those two sketches build,
and each step says which of their steps it waits for.

## Why

The website's personas page says of mathematicians: not yet a fit if
you need complex numbers or rationals. Both are a few hundred lines of
library in every language that has them, and both are where a language
shows whether its numbers compose:

- **Exact arithmetic.** Solving a linear system over the rationals, a
  continued fraction, a probability that must sum to exactly one,
  Bernoulli numbers: each wants `1/3 + 1/6 == 1/2` to be true, which
  no float gives. Today the program carries a numerator and a
  denominator in two `bigint.Int`s and reduces them by hand.
- **Complex arithmetic.** An FFT, a filter's transfer function, a
  quantum state, the roots of a polynomial, a Mandelbrot set. Today
  each program declares its own `struct C { re: float, im: float }` with
  its own `mul`, and gets `exp` and `sqrt` with the branch cuts wrong.
- **Generic code.** The same Gaussian elimination over `float`, over
  rationals exactly and over complex numbers, which is what
  docs/operators.md's `ring` and `field` are for, and which needs these
  two types to exist to be tested at all.

## How other languages do it

- **Python.** `fractions.Fraction` is always in lowest terms over
  unbounded integers, with the denominator positive; `Fraction(0.1)` is
  the exact value of the double, `Fraction("0.1")` one tenth, and
  `float(f)` is correctly rounded. `limit_denominator` finds the
  closest fraction with a bounded denominator. `complex` is built in,
  over doubles, written `1+2j`; `cmath` gives the elementary functions
  with C99 Annex G's special values and branch cuts, signed zeros
  deciding the side of a cut. Both are the references this sketch tests
  against.
- **Go.** `math/big.Rat` is a mutable rational over `big.Int`, with
  `z.Add(x, y)`. `complex64` and `complex128` are built in, with
  `real`, `imag` and `complex`, and `math/cmplx` has the functions.
  There is no complex over integers or over rationals.
- **Rust.** `num-rational`'s `Ratio<T>` and `num-complex`'s
  `Complex<T>` are crates, generic over `T` through `num-traits`:
  `Complex<T: Clone + Num>` has the ring operations, and the
  elementary functions exist for `T: Float` only, by a second `impl`
  block. `Ratio<i64>` overflows; `BigRational` is `Ratio<BigInt>`.
- **C and C++.** C99's `double _Complex` with `<complex.h>`, and Annex
  G for the infinities and the cuts. C++'s `std::complex<T>` is
  specified for the three float types only; any other `T` is
  unspecified behaviour.
- **Julia.** `Rational{T}` and `Complex{T}` are parametric, written
  `1//3` and `1 + 2im`, and promotion rules mix them with everything
  else. `Complex{Rational{BigInt}}` works.
- **Haskell and Lisp** have rationals in the numeric tower,
  `Data.Ratio` and `1/3` as a literal of Common Lisp.

What carries over: a rational is always reduced and has one
representation for each value, so equality is field by field and a
hash is cheap; a complex number over floats follows Annex G, since
that is what Python, C and Go agree on and what users test against.
What does not: Julia's promotions and Python's mixing of `Fraction`
with `int` and `float` in one `+`, which are the implicit conversions
SPEC §3 refuses.

## The design

Two packages, `std/math/rational` and `std/math/complex`, written in
deox, with no compiler support beyond what the operators and
literals sketches add for every user type.

### `rational.Rational`

```
pub struct Rational {
    num: bigint.Int      // the sign is here
    den: bigint.Int      // at least 1; gcd(num, den) is 1; zero is 0/1
}
```

The fields are private and the invariant holds after every operation,
so `==` is the derived field-by-field equality, `hash()` is derived
too, and `compare()` gives `<` (SPEC §11.6). A fixed-width rational,
Rust's `Ratio<i64>`, is left out: its operations would trap on
overflow in the middle of an addition whose result fits, and the
programs that want speed over exactness use floats.

Construction and conversion:

- `rational.from_int(n: int)`, `from_bigint(n: bigint.Int)`,
  `from_ratio(num: bigint.Int, den: bigint.Int) -> Option[Rational]`,
  `None` for a zero denominator, the result reduced.
- `from_f64(x: float) -> Option[Rational]`: the exact value of the double,
  as `Fraction(0.1)` is; `None` for a NaN or an infinity.
- `parse(s: string) -> Result[Rational, Error]`: the forms Python's
  `Fraction(str)` takes, `"3/4"`, `"-7"`, `"1.25"`, `"1e-3"`, without
  its whitespace and underscores; `Error` has `Syntax(at)` and
  `ZeroDenominator`, and `message()`.
- `(r: Rational) format() -> string`: `"3/4"`, and `"3"` for an
  integer, as `str(Fraction)`.
- `num()` and `den()` return borrows of the two integers;
  `is_integer()`, `is_zero()`, `sign()`.
- `to_f64()`: correctly rounded, ties to even, as `float(Fraction)`.
- `floor()`, `ceil()`, `trunc()` and `round()` to a `bigint.Int`,
  `round` with ties to even as Python's `round()`.
- `limit_denominator(max: bigint.Int) -> Rational`: the closest
  rational with a denominator at most `max`, Python's algorithm.

Arithmetic, in the shapes of SPEC §3.1, so the operators work today:

- `add`, `sub`, `mul`, `neg` give `+`, `-`, `*` and unary `-`.
- `div` gives `/`, and panics on a zero divisor with
  `rational: division by zero`, as `/` on an integer traps: an operator
  returns the type itself (§3.1), so it has nowhere to put an error.
  `checked_div` returns an `Option`. `recip()` and `checked_recip()`
  likewise.
- `abs()`; `pow(n: u64)`, the shape docs/operators.md's `**` calls;
  `powi(n: i64)`, which takes a negative exponent through `recip`.

And for the two other sketches:

- `fn Rational.from_literal(lit: literal.Rational) -> Result[Rational,
  Error]`, so that with docs/literals.md's step 3 `let x: Rational =
  1/3` is a third, and with its step 5 `r * 2` and `r + 1/3` are exact.
  Declaring it today is allowed (literals step 2); a literal is refused
  with the message that says the conversion waits.
- `fn Rational.zero()` and `fn Rational.one()`, the functions
  docs/operators.md's `ring` asks of a user type. With its step 6,
  `Rational` is a `field`.

No `scale`: a rational scaled by an `int` would make `r * 2` call
`scale` and `r * (1/3)` call `mul` from a literal, two meanings of `*`
for one type. With literals beside values both are `mul`.

### `complex.Complex[T]`

```
pub struct Complex[T: numeric] {
    pub re: T
    pub im: T
}
```

The fields are public, as Python's `.real` and `.imag` are: a complex
number has no invariant to keep. `==` is the derived equality, IEEE's
over floats, so a complex number holding a NaN is not equal to itself.

Over any number type, the ring:

- `complex.of(re, im)`, and `add`, `sub`, `mul`, `neg`: `+`, `-`, `*`
  and unary `-` on `Complex[int]` (the Gaussian integers), on
  `Complex[f32]` and on `Complex[f64]`.
- `conj()`, and `norm()`, `re² + im²` (C++'s `std::norm`), which needs
  no square root.
- `scale(k: T)` and `unscale(k: T)`, so `z * 2.0` and `z / 2.0` work
  through docs/operators.md's step 1.
- `fn Complex.zero()` and `fn Complex.one()`, for `ring`.

Over the floats, what Python's `cmath` has: `/`, `abs` (by `hypot`),
`arg` (by `atan2`), `polar` and `rect`, `exp`, `log`, `log10`, `sqrt`,
`pow`, the six trigonometric and six hyperbolic functions and their
inverses, `is_nan`, `is_inf`, `is_finite`, with Annex G's values at
the infinities and on the branch cuts, the sign of a zero deciding the
side. `format()` writes `1+2i`, and `-0` and `nan` as Python does.

How "over the floats" is expressed was the first open question, and
is settled (on issue #81): `Complex` is bounded by `numeric`, so
Gaussian integers and `Complex[Rational]` stay in; the elementary
functions are package functions over `Complex[T: floating]`, a new
marker beside `numeric` (§11.1), `complex.exp(z)` as Go's
`cmplx.Exp(z)`; and `/`, a method, is on `Complex[T]` for every `T`,
by the textbook `a * conj(b) / norm(b)`: exact for rationals,
truncating for Gaussian integers, and over the floats scaled as
Python's is where the checker lets a `float`-only branch be written
in the generic body, else the textbook formula with its overflow
beyond `|b|` of 1e154 said in its comment. SPEC §11.8 allows no
method for one instantiation, which is why `/` cannot be for floats
only.

`f32` has no functions in std/math, which is all `float`. A `floating`
generic body computes in `float` and converts the result back,
`math.exp(x as float) as T`, which is how many C libraries compute `expf` and is
within an ulp of the correctly rounded `f32`.

## Errors

The library's, each with what to do:

```
rational: division by zero; use checked_div to get None instead
rational: zero denominator
rational: not a rational at byte 2; write 3/4, -7, 1.25 or 1e-3
rational: the exponent is beyond 65536
```

The checker's messages for these types are those of the sketches they
come from: `+` on a `Complex[bool]` is the bound's error, `x: Rational
= 0.1` before literals step 3 is that step's.

## Alternatives not taken

- **Complex numbers built in**, as in Go and Python, with an `i` or `j`
  suffix. SPEC §1's goal is that the library's types have the powers
  of the built-in ones, and docs/literals.md rejects typed suffixes.
  A built-in `complex128` would be the one number type that is a
  struct.
- **`Complex64` and `Complex128`, two concrete types.** They duplicate
  every function and leave `Complex[Rational]`, exact complex numbers,
  out. With generics over `numeric` and `float` they are not needed.
- **A mutable rational**, Go's `z.Add(x, y)`, to reuse buffers. Every
  other number type in deox is a value, and operators need the
  value form. A hot loop over rationals is a case for a later
  `add_assign` with a `mut` receiver, if profiles ask.
- **Mixing in one operator**, `r + 1` with `r` a `Rational` and `1` an
  `int` variable. That is the implicit conversion §3 refuses;
  `r + rational.from_int(n)` says what happens, and a literal adapts
  through docs/literals.md.

## How it would be built

Each step stands alone, with its own test:

1. **`std/math/rational`.** The type and every function of
   `rational.Rational` above, `from_literal`, `zero` and `one` included, written over
   `bigint.Int`. No compiler change. `scripts/fractions_vectors.py`
   writes `std/math/rational/vectors_test.dx` as
   `scripts/bigint_vectors.py` writes bigint's: both sides draw the
   same operands from xorshift64, and the file holds one checksum per
   block of cases over the text of the results of `+ - * /`, `compare`,
   `floor`, `round`, `to_f64`, `from_f64`, `parse`, `format` and
   `limit_denominator`, plus the edge cases written out. Test:
   std/math/rational's tests under `TestStdPackages`, with the
   operators `+ - * /` and `<` used in them; a zero denominator refused
   by `from_ratio` and `parse`.

   *Done.* std/math/rational holds `Rational` as above, with `hash()`
   written out (a struct's fields give it `==` but no `hash` method)
   and `max_exponent`, 65536, bounding the exponent of a decimal text
   as docs/literals.md bounds constants, so that `"1e999999999"` is
   `Range` and not an allocation without end. Sums and products take
   the common factors out first, as Python's `Fraction` does; `to_f64`
   divides at the precision of the result, 53 bits or fewer for a
   subnormal, and rounds once, ties to even. Tested by
   std/math/rational/rational_test.dx: known answers for each
   function, and `agrees_with_python`, 441 pairs of edge values (the
   largest double, the halfway point above it, the least subnormal and
   a tie below it among them) and 2000 drawn cases, checked by block
   against std/math/rational/vectors_test.dx, which
   scripts/fractions_vectors.py writes from `fractions`.
2. **`complex.Complex[T]`, the ring.** The struct, `of`, `add`, `sub`,
   `mul`, `neg`, `conj`, `norm`, `scale`, `unscale`, `zero`, `one`,
   `format`, over `numeric`. Test: the ring laws on `Complex[int]`,
   `Complex[f32]` and `Complex[f64]`, `z * 2.0` through `scale`.
   Division is the next step's.

   *Done.* std/math/complex holds `Complex[T: numeric]` with those
   functions. `format` writes the parts as an f-string does, the
   imaginary one's sign standing for the `+`, so `1-0i` keeps a
   negative zero and a NaN is `nan`, as Python's `str(complex)` but
   with both parts always written and without the parentheses. It
   needs no compiler change: that a type parameter bounded by
   `numeric` is formattable (SPEC §3.1) came with std/tensor. The negation
   of a `Complex` over an unsigned type traps unless it is zero, as
   unary `-` on the part does. Tested by
   std/math/complex/complex_test.dx: commutativity, associativity,
   distributivity, the identities, negation, conjugation and the
   norm's multiplicativity over 500 drawn triples in each of
   `Complex[int]`, `Complex[f32]` and `Complex[f64]`, with parts small
   enough that every float result is exact; `z * 2.0`, `2.0 * z`, `z /
   2.0` and the compound assignments; and the text.
3. **The float functions and division.** `/`, `abs`, `arg`, `polar`,
   `rect`, and the elementary functions over `Complex[T: floating]`, which
   adds the `floating` marker to internal/types and the checker, with a
   test of its own. Test:
   `scripts/cmath_vectors.py` writes the values `cmath` gives over a
   grid of finite points, the axes, the branch cuts with both signs of
   zero and the infinities and NaNs of Annex G; the test compares each
   within 2 ulps for `f64`, and to the correctly rounded `f32` within
   one, and exactly where Annex G gives an exact value.

   *Done.* `float` is a marker beside `numeric` (SPEC §11.1): f16,
   bf16, f32, f64 and the types declared over them, without a unit.
   It implies `numeric`, and an integer is refused with the conversion
   to write; internal/checker/float_test.go tests both. `/` is `div` by
   the textbook formula. The checker has no float-only branch in a
   generic body (`match type` takes a field handle only), so over the
   floats `/` overflows once a part of `b` is beyond about 1e154, as
   its comment says, and a zero divisor gives NaN parts. std/math
   gained `log1p`, `expm1`, `asinh`, `acosh`, `atanh` and `copysign`,
   which the algorithms need. The functions are CPython's
   cmathmodule.c ported over f64, with its Annex G tables. A generic
   one widens to f64 and rounds the result once to `T`. The port has
   two differences. The sum near the unit circle in `log` is an
   explicit `fma`, as the C compilers CPython is built with contract
   it. The imaginary part of `exp`, `cosh` and `sinh` of a real number
   past overflow is a signed zero, Annex G's value, where CPython
   raises OverflowError. `pow` is the general formula of Python's
   `z ** w`; a zero base with an exponent whose real part is not
   positive, or which has an imaginary part, gives NaN parts where
   Python raises. Tested by std/math/complex/cmath_test.dx against
   std/math/complex/testdata/cmath.txt, which scripts/cmath_vectors.py
   writes: 3267 cases, the inputs of CPython's cmath_testcases.txt and
   a grid, with Python's outputs, and the file's Annex G value where
   Python raises. Each is within 2 ulps in f64, 3 for `tan` and
   `tanh`, whose last bits follow the C library's `tanh`, `tan` and
   `cosh` (glibc's and Apple's differ by 3), and exact at a zero,
   an infinity or a NaN. The 1718 cases exact in f32 are within one
   ulp of Python's value rounded to f32. Division and `pow` are within
   4ε of the result's size. f16 and bf16 have spot checks.
4. **Literals.** With docs/literals.md's steps 3 to 5: `let x: Rational
   = 1/3`, `r * 2`, `r == 0`. Test: the literals of std/math/rational's
   doc examples, and the value of a literal equal to `parse` of its text
   over the vectors. Waits for those steps. `Complex.from_literal` moved
   to step 6 (decided on issue #81).

   *Done.* `Rational.from_literal` was declared since step 1, but the
   compile-time evaluator could not run it: it had no `x or fallback`,
   and bigint's `gcd`, which `reduce` calls, reaches `math.leading_zeros`.
   The evaluator now computes `or` (internal/checker/evallit.go,
   `orExpr`: the payload of an `Ok` or a `Some`, else the fallback, a
   value or a `return`, `break` or `continue`) and math's `popcount`,
   `leading_zeros` and `trailing_zeros` (evalfloat.go). So `let x:
   Rational = 1/3` is a third and `0.1` a tenth, exactly, and through
   docs/literals.md's step 5 `r * 2`, `1 - r` and `r == 0` convert the
   literal when the program is built. The package's doc example is
   written with literals.

   Tests: std/math/rational/rational_test.dx's `literals_are_parse`
   holds each edge value of the vectors that a constant holds (512
   bits), and the decimal forms `parse` reads, written as a literal,
   to `parse` of its text; `literals_beside_values` has a literal on
   either side of each operator and in comparisons, and a sum of tenths
   that is exact; `doc_examples` runs the package comment's example.
   `TestEvalOr` and `TestEvalBits` (internal/checker/eval_test.go)
   evaluate `or` with each fallback and the three bit counts.
5. **Generic code.** With docs/operators.md's steps 5 and 6: `r ** 3`,
   `Rational` a `field`, `Complex[T]` a `ring`. Test, the one
   docs/operators.md's step 7 named: a generic Gaussian elimination
   solving the same systems exactly over `Rational`, to a tolerance
   over `f64` and `Complex[f64]`, with the systems and their exact
   solutions drawn by `fractions_vectors.py`. Waits for those steps.

   *Done.* The elimination is std/math/rational/gauss_test.dx, built
   with docs/operators.md's step 7: one `solve[T: field + equatable +
   copyable]` over the systems `scripts/gauss_vectors.py` draws with
   their solutions from `fractions`, exactly over `Rational`, to a
   relative 1e-9 over `f64` and `Complex[f64]`; `r ** 3` there is
   `Rational.pow`. `Complex[T]` is a ring by its `add`, `sub`, `mul`,
   `neg`, `Complex[T].zero()` and `Complex[T].one()`, and a field by its
   `div`. The Gaussian integers were a field too then, by a `div` that
   truncated. Since methods may be for some instances only (SPEC
   §11.8), `div` and `unscale` are declared `where T: field`, so
   `Complex[int]` is a ring, with `div_round` and `rem` (`%`) for the
   Euclidean division of the Gaussian integers (docs/operators.md, the
   open questions). It gains `pow(n:
   u64)`, by squaring, so `z ** n` is exact over the integers.
   std/math/complex/rings_test.dx runs a ring-bounded Horner over
   `Complex[int]` and `Complex[f64]`, Cramer's rule bounded by `field`
   over `Complex[f64]` and `Complex[f32]`, and `z ** n` against the
   repeated product. `Complex[Rational]` is not built: `Rational` is a
   field but not `numeric`, the bound of `Complex`; see the open
   questions.
6. **Generic `from_literal`.** `Complex.from_literal` taking a real
   constant, so `let z: Complex[f64] = 2.5`, `z + 1` and `z == 0` read
   as written. The checker already accepts a `from_literal` on
   `Complex[T]`; the evaluator does not run a body generic over `T`
   yet (`T()`, a constant of type `T`, `as T`). This step teaches it
   the type arguments of the instance it converts to, and declares
   `fn Complex[T].from_literal(lit: literal.Decimal)`: exact for an
   integer `T`, where a fraction is refused, and correctly rounded for
   `f64`. Test: a literal of each `Complex` instance equal to
   `complex.of` of the same constant, the refusals for `Complex[int]`,
   and the evaluator's generic arithmetic.

   *Done.* The evaluator binds the parameters an associated function
   declares for its type, `T` in `fn Complex[T].from_literal`, to the
   arguments of the instance a literal converts to (`literal1`,
   internal/checker/evallit.go), so `T()`, a constant of type `T` and
   `as T` compute in that instance's arithmetic; it also computes
   `strings.parse_float` of a decimal text, by Go's `strconv`, which
   rounds once to nearest as the runtime's parser does (evalfloat.go),
   and leaves hexadecimal floats, `inf` and `nan` to the running
   program. `Complex[T].from_literal` takes a `literal.Decimal`: over a
   float part type the nearest double of the constant, then `as T`, so
   over f32 the double rounded to f32; over an integer type the digits
   read exactly in `i128`, a fraction refused with `Fraction` and more
   than 38 digits with `Range`. A constant beyond a narrower integer
   type traps in the conversion to `T`, which the compiler reports at
   the literal: a generic body has no `T.saturate` to test the fit
   with. `Complex[f16]` and `Complex[bf16]` literals are refused, as
   the evaluator does not compute 16-bit floats yet. The package's
   example writes `z * z + 1`.

   Tests: std/math/complex/complex_test.dx's `literals` compares the
   literals of `Complex[f64]`, `Complex[f32]`, `Complex[int]`,
   `Complex[i64]` and `Complex[u8]` with `complex.of` of the same
   constant, and puts literals on either side of `+`, `-`, `*`, `/` and
   in comparisons; `TestComplexLiterals` (internal/checker) refuses a
   fraction over `int`, 42 digits over `i64`, 300 and -1 over `u8` and
   `1 / 3` over f64; `TestEvalParseFloat` holds the evaluator's
   `parse_float` to Go's bits, a None for a text that is no number and
   a hexadecimal float refused.

## Open questions

- **The imaginary unit in a literal.** With no suffix, `3 + 4i` is
  written `complex.of(3.0, 4.0)`. A `complex.i[T]()` would let `3.0 +
  4.0 * i` read like the maths once literals adapt beside values.
- **Decimal formatting of a rational**, Python 3.12's `f"{r:.10f}"`.
  `format_fixed(digits: u32)` is enough for now; whether the f-string's
  format spec reaches user types is a question for SYNTAX §19.
- **A rational over a fixed-width integer**, generic `Ratio[T: ring]`
  once `ring` exists, for the cases that want neither floats nor
  allocation.
- **`Complex[Rational]`.** The settled bound is `numeric`, which the
  built-in numbers meet and `Rational` does not, so exact complex
  numbers are out despite what that bound was taken for. Bounding the
  struct by `ring` would let them in, at the cost of what `numeric`
  gives the body and a ring does not, the default `T()` among them.

## Complex vectors

`complex.dotc(a, b)` is the Hermitian inner product: it conjugates the
first vector, multiplies corresponding entries, and sums in index
order in the part type. Inputs must have equal lengths; empty inputs
produce zero. Floating-point products or sums can overflow, and no
compensated summation is promised.

`complex.vector_norm(a)` computes the Euclidean norm in `float`, even
for smaller floating-point parts. Successive `math.hypot` calls avoid
squaring very large or very small parts. An empty vector has norm zero;
an infinite part takes precedence over NaN. Neither operation allocates
an intermediate vector. These reuse `Complex[T]` for the quantum
foundations tracked in [#1526](https://github.com/poolpOrg/deox/issues/1526).
