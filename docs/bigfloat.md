# Arbitrary-precision floats: a design sketch

Status: built, in four steps: this page, the arithmetic, the
functions and the site. Each *Done* paragraph says what was built and
how it is tested. It was written to find out what deoxlang needs so
that a mathematician can compute with floats at any precision and know
what each result means, as MPFR users do: which bits are right, and
how the last one was rounded. It needed one change to the compiler, a
size parameter read when the program is built.

Issue: [#555](https://github.com/poolpOrg/deox/issues/555).

It adds no syntax and no checker rule. `std/math/bigfloat` is library
code over `bigint.Int`, and it meets the operators through the shapes
SPEC §3.1 already gives a user type, the `field` marker of
docs/operators.md and the literals of docs/literals.md.

## Why

deoxlang has exact integers, rationals and decimals, which the site's
pages for mathematicians list, and floats of 16 to 64 bits. That
leaves out the computation in between: more digits than a double, of
numbers that are not rational.

- **Checking a double.** An algorithm in `f64` is tested by running it
  again at 200 bits and comparing. Today that needs a second
  implementation in Python with mpmath.
- **Constants and series.** A thousand digits of π, ζ(3) or a
  continued fraction's limit, a minimax polynomial for a new `f32`
  function, an identity found by PSLQ: each wants hundreds of bits and
  the guarantee that they are right.
- **Rounding that is said.** Interval arithmetic and a proof that a
  bound holds both need each operation rounded down or up on demand,
  with the result's error known to be under one unit in the last place.
- **The double's own functions.** A correctly rounded `f64` `exp`
  is found by evaluating at about 120 bits and rounding once. That is
  what CORE-MATH and CRlibm do.

## How other languages do it

- **MPFR** (C), the reference. Each `mpfr_t` has its own precision in
  bits, set when it is initialised. Each operation names a destination,
  whose precision the result is rounded to, and a rounding mode, one of
  five. It returns a ternary value: the sign of the rounded result
  minus the exact one. Every function is correctly rounded in every
  mode, by Ziv's strategy. The exponent range is set per program,
  ±(2⁶² − 1) at most. There are no subnormals unless asked for.
- **Python.** mpmath keeps a precision in a global context,
  `mp.prec = 200` or `mp.dps = 60`, and every `mpf` operation rounds to
  it. Functions are accurate but not all correctly rounded. The
  `decimal` module is the same design in base 10: a thread-local
  context of precision and rounding. gmpy2 wraps MPFR behind a context
  like `decimal`'s.
- **Go.** `math/big.Float` has a precision and a rounding mode in each
  value. `z.Add(x, y)` rounds to `z`'s precision, or to the larger of
  `x`'s and `y`'s when `z` has none. Arithmetic and `Sqrt` are correctly
  rounded. There is no `Exp` or `Log`.
- **Julia.** `BigFloat` wraps MPFR, with the precision in a global
  setting, `setprecision(256)`, and `setprecision(256) do ... end` for
  a block. Values keep the precision they were made at.
- **Rust.** `rug::Float` wraps MPFR with a precision per value, and
  `astro-float` is pure Rust with a precision passed to each
  operation.
- **Mathematica and PARI/GP** track precision through each operation,
  as significance arithmetic. That is a different promise: an estimate
  of what is right, not a correct rounding.

What carries over: MPFR's promise, since it is the one a reference can
check bit for bit, and its rounding modes, its ternary result and its
special values. What does not: a global or thread-local context. That
is state no signature shows, so a function's result would depend on
more than its arguments. Go's precision per value, with the larger of
two taken, is left out as well: see "Precision" below.

## The design

One package, `std/math/bigfloat`, written in deoxlang over
`bigint.Int`, with no compiler change.

### Precision

The precision is a type parameter, a number of bits:

```
pub struct Float[P: size] {
    kind: Kind           // Zero, Finite, Inf or NaN
    neg: bool            // the sign, of a zero and an infinity too
    exp: i64             // the value is 0.m × 2^exp, for a Finite one
    mant: bigint.Int     // exactly P bits, the top one set
}
```

`Float[53]` has the significand of an `f64`, `Float[113]` that of a
binary128, and `Float[256]` is what most mathematicians mean by "more
digits". P counts the bits of the significand, as MPFR's precision
does, from 1 to 2³¹ − 1. Its exponent range is MPFR's largest,
±(2⁶² − 1), so that overflow is a matter of very large numbers and not
of a format.

Three designs were weighed: a precision per type, per value, or per
context. A precision per type is the one that suits the operators:

- **`a + b` has one precision.** Two operands of one type round to it,
  and a `Float[256]` and a `Float[512]` added are mismatched types, as
  an `f32` and an `f64` are. With a precision per value, Go's rule,
  the result takes the larger. Then a value computed at 53 bits and
  used beside one at 1000 gives a 1000-bit result of which 53 bits are
  right, and nothing says so.
- **A literal knows its precision.** `x * 0.1` converts `0.1` through
  `Float[P].from_literal`, generic over `P` (docs/rational-complex.md,
  step 6), so it is the nearest `Float[P]` to a tenth. With a
  precision per value, a literal has no value to take its precision
  from, and a fixed literal precision is wrong for any value past it.
- **No hidden state.** A precision per context makes `f(x)` depend
  on a setting made elsewhere, often in another module. It is also the
  bug mpmath's users meet most: a function that raises `mp.dps` and
  returns without lowering it.

What a precision per type costs is a precision chosen at run time:
"print π to the number of digits on the command line". The
functions in step 3 need one too, since Ziv's strategy raises the
precision until the rounding is decided. The package keeps a core whose
precision is an argument, which `Float[P]` calls with `P`. Whether that
core is public is an open question.

A change of precision is a call:

- `bigfloat.at[Q](x: Float[P]) -> Float[Q]` rounds to nearest, ties to
  even. It is exact when Q ≥ P.
- `bigfloat.at_round[Q](x, mode) -> (Float[Q], int)` rounds in a mode
  and returns the ternary value.

### Rounding

```
pub enum Rounding {
    HalfEven    // to nearest, a tie to the even significand (MPFR_RNDN)
    HalfUp      // to nearest, a tie away from zero (MPFR_RNDNA)
    Down        // towards zero (MPFR_RNDZ)
    Up          // away from zero (MPFR_RNDA)
    Ceiling     // towards +∞ (MPFR_RNDU)
    Floor       // towards −∞ (MPFR_RNDD)
}
```

The names and meanings are those of `decimal.Rounding`, so code moves
from one package to the other unchanged. The type is the package's own,
so that bigfloat does not import decimal.

The operators round to nearest, ties to even, the default of IEEE 754
and of every float in deoxlang. Each operation also has a method that
takes a mode and returns the ternary value, the sign of the rounded
result minus the exact one:

```
let (lo, _) = a.div_round(b, Rounding.Floor)
let (hi, _) = a.div_round(b, Rounding.Ceiling)   // a / b is in [lo, hi]
let (q, t) = a.div_round(b, Rounding.HalfEven)   // t == 0: q is exact
```

### Values

`Float[P]` has the values of MPFR: signed zeros, signed infinities,
NaN, and the finite numbers. There are no subnormals: a value too
small for the exponent range rounds to zero or to the smallest
magnitude, as the mode says. Special values follow IEEE 754's rules
as MPFR applies them, so that the vectors in step 2 can be compared
bit for bit:

- `1 / 0` is `+∞`, and `0 / 0`, `∞ − ∞` and `sqrt(−1)` are NaN;
- `x − x` is `+0`, or `−0` when rounding to `Floor`;
- `sqrt(−0)` is `−0`.

NaN carries no sign or payload that a program can see. Nothing panics
on any input but the conversions that say they do.

### Operators and bounds

In the shapes of SPEC §3.1, so the operators work as they do for
`rational.Rational`:

- `add`, `sub`, `mul`, `div` and `neg` give `+`, `-`, `*`, `/` and
  unary `-`. Each is correctly rounded to nearest at P bits.
- `fn Float[P].zero()` and `fn Float[P].one()`, so `Float[P]` is a
  `field` (docs/operators.md, step 6). A Gaussian elimination written
  once over `field` runs over it unchanged.
- `pow(n: u64)` gives `**`, correctly rounded as one operation, not as
  the rounded product of rounded products.
- `equals()` gives `==` as IEEE's: NaN is not equal to itself, and
  `−0 == +0`.
- `compare()` gives `<` and its kin. A comparison involving NaN is an
  open question.
- `hash()`, equal for `−0` and `+0`.

`Float[P]` is not `numeric` or `float`. Those markers are the
built-in types and types declared over them (SPEC §11.1), and the
generic functions of std/math, which are written for `f64`, would be
wrong at any other precision. There is no `scale`: as for
`Rational`, a literal beside a value is converted by `from_literal`,
and `x * 2` is `mul`. A variable of another number type is refused,
the implicit conversion SPEC §3 refuses. `x * bigfloat.from_int(n)`
says what happens.

### Literals and conversions

- `fn Float[P].from_literal(lit: literal.Rational) -> Result[Float[P],
  Error]`. A literal is any numeric constant, rounded once to nearest
  at P bits when the program is built. So `let t: Float[256] = 1/3` is
  the correctly rounded third, `0.1` the nearest `Float[256]` to a
  tenth, and through docs/literals.md's step 5 `x * 0.1`, `1 - x` and
  `x == 0` convert the literal at the precision of `x`. It cannot
  fail: a constant is finite and within the exponent range.
- `from_f64(x: f64) -> Float[P]`, exact when P ≥ 53, NaN, infinities
  and `−0` included; `from_f64_round(x, mode)` for a smaller P.
- `to_f64()`, correctly rounded, ties to even, a subnormal rounded once
  at its own precision and not twice. `to_f64_round(mode)` returns the
  ternary value.
- `from_int`, `from_bigint(n: bigint.Int)` and
  `from_rational(r: rational.Rational)`, each rounded once.
- `to_bigint(mode) -> Option[bigint.Int]` and `to_rational() ->
  Option[rational.Rational]`, the second exact. Both give `None` for a
  NaN or an infinity.
- `parse(s: string) -> Result[Float[P], Error]`, correctly rounded to
  nearest, and `parse_round(s, mode)`. It reads decimal, `"1.25e-7"`,
  hexadecimal, `"0x1.8p3"`, which is exact, and `"inf"`, `"-inf"` and
  `"nan"`, as `strings.parse_float` does.
- `format()` writes the shortest decimal text that `parse` reads back
  to the same `Float[P]`, as `{x}` does for an `f64`. So `format` and
  `parse` round-trip at every precision.
- `format_sci(digits: u32, mode)` and `format_fixed(digits: u32,
  mode)`, correctly rounded in the mode. `format_hex()` is exact.
- `bits()` returns P, and `exponent()`, `is_nan()`, `is_inf()`,
  `is_zero()`, `is_finite()`, `sign()` and `signbit()` the parts.

### What "correctly rounded" promises

For a function `f` and a `Float[P]` argument `x`, the result is the
value of `f(x)` computed exactly, then rounded once to P bits in the
mode asked for: the operators to nearest, ties to even, and the
`_round` methods in the mode they take. The ternary value is exact.
Precisely, function by function:

| Function | Step | Promise |
|---|---|---|
| `+ - * /`, `fma`, `sqrt`, `pow(n: u64)` | 2 | correctly rounded in every mode; exact when the result fits |
| `parse`, `from_*`, `at`, `to_f64` | 2 | correctly rounded in every mode |
| `format` | 2 | the shortest text that `parse` reads back exactly |
| `format_sci`, `format_fixed` | 2 | the decimal digits correctly rounded in the mode |
| `exp`, `log`, `pow(x, y)` | 3 | correctly rounded in every mode, the exact cases detected first |
| `sin`, `cos`, `tan`, `atan` | 3 | correctly rounded in every mode, at any argument, with the reduction done at the argument's size |
| `pi`, `e`, `ln2` | 3 | correctly rounded in every mode |

Ziv's strategy computes `f(x)` at P plus some guard bits with an error
bound, checks that every value within the bound rounds to the same
result, and if not, computes again at twice the guard bits. It ends for
every argument. The exact cases end it first: `exp(0)`, `log(1)`,
`sin(0)` and an exact `pow` such as `pow(4, 0.5)`. Every other value of
these functions at a nonzero dyadic number is transcendental, by
Lindemann–Weierstrass, so it is never a tie and never on a rounding
boundary. What has no bound is the time, as in MPFR: an argument whose
value lies very near a boundary needs many guard bits. That is rare,
and the test vectors seek such arguments out.

The constants are associated functions, `Float[256].pi()`. Whether
to keep them once computed, per precision, is an open question.

## Errors

```
bigfloat: not a number at byte 3; write 1.25, -7e-3, 0x1.8p3, inf or nan
bigfloat: the precision is 0 bits; a Float[P] has P from 1 to 2147483647
bigfloat: NaN has no integer value
```

`Error` has `Syntax(at)` and `NotFinite`, with `message()`.

## Alternatives not taken

- **A precision per value**, Go's and MPFR's. It is the most flexible,
  but an operator has no destination to name a precision. Go takes the
  larger of the two operands' precisions, which hides a value that is
  less precise than its type looks. A literal has no precision to
  take.
- **A context**, mpmath's, Python `decimal`'s and Julia's. It is short
  to write, but it is hidden state that every function reads, and the
  library has no task-local storage to keep it in.
- **Wrapping MPFR.** It would give step 3 for free and be fast. But it
  would put GMP and MPFR, both LGPL, under every program that uses the
  package, and they are not available on a freestanding or Wasm
  target. A pure deoxlang package is also what tests the language: the
  same bigint routines, generics over a size, and literals at compile
  time. MPFR stays the reference the tests compare against.
- **Base 10**, as Python's `decimal`. `decimal.Decimal` already covers
  exact decimal arithmetic. A float in base 2 is the one that agrees
  with `f64` and that the literature on correct rounding is about.

## How it would be built

Each step stands alone, with its own test, run under both backends.

1. **The sketch:** this document.

   *Done.* This page.

2. **Arithmetic.** `std/math/bigfloat` with `Float[P]`, `Rounding`,
   `Error`, the special values, `add`, `sub`, `mul`, `div`, `neg`,
   `fma`, `sqrt`, `pow(n: u64)` and their `_round` forms, `zero` and
   `one`, `at` and `at_round`, the conversions, `from_literal`,
   `parse`, `format`, `format_sci`, `format_fixed` and `format_hex`.
   Reference data comes from `scripts/mpfr_vectors.c`, a checked-in C
   program built against the system's MPFR, which prints the MPFR and
   GMP versions it ran with at the top of what it writes:
   std/math/bigfloat/testdata/arith.txt. Each line holds an operation,
   a precision, a mode, operands in hexadecimal and the result and
   ternary value. Operands are drawn from xorshift64 with a fixed seed,
   at precisions 1, 2, 24, 53, 64, 113, 128, 256, 1000 and 4096 and
   some drawn between, in all six modes (`HalfUp` through MPFR's
   `mpfr_round_nearest_away`). They include ties, cancellations, the
   special values, and the exponent range's ends. The test compares
   each result bit for bit, and the ternary value. `format` and
   `parse` round-trip over the same operands. `from_literal` is tested
   by literals written in a test against `parse` of their text, and a
   Gaussian elimination over `field` runs over `Float[256]`.

   *Done.* std/math/bigfloat holds `Float[P]` (bigfloat.dx), a core
   whose precision is an argument (core.dx: a value as an integer and
   a power of two, rounded once by `round_bits`, then put in the
   exponent range by `finish`), and the text (text.dx). Where it
   differs from the design above:

   - *Names.* The conversions in are associated functions,
     `Float[256].from_f64(x)`, `from_int`, `from_bigint`,
     `from_rational`, `parse` and their `_round` forms, since `P`
     cannot be inferred from their arguments; the change of precision
     is a method, `x.at[512]()` and `x.at_round[512](mode)`. `nan()`,
     `inf()`, `significand()` and `to_bigint(mode)` were added.
   - *The exponent range* is from 2 − 2⁶² to 2⁶² − 1, not ±(2⁶² − 1):
     MPFR's round to nearest away needs `emin` above its least, and the
     tests compare all six modes with MPFR at the same range.
   - *`format()`* writes what Python's `repr` writes for the same
     value at 53 bits (`0.1`, `100.0`, `1e+16`), not what `{x}` writes
     for an `f64`, which is C's `%g` and not shortest. `format_sci` and
     `format_fixed` take the digits after the point, as C's `%.*e` and
     `%.*f` do.
   - *A comparison with a NaN*, the first open question, panics in
     `compare`, with `total_compare` for sorting. `==` is IEEE's.
   - *The compile-time evaluator* now reads a size parameter as the
     number the instance binds it to (`TestEvalSizeParam`,
     internal/checker), which `from_literal` needs to round at `P`. A
     literal of a `Float[P]` in a body that is itself generic over `P`
     is still refused, as it is for `Complex[T]`: that body writes
     `Float[P].from_int(n)`.

   Every operation is exact arithmetic on `bigint.Int` and one
   rounding. A sum whose smaller operand is below the larger's last
   bit by more than the precision becomes the larger and a sticky bit,
   so its cost does not depend on the exponents. A quotient and a
   square root are computed to P + 2 bits, the remainder as the sticky
   bit. `pow(n)` is exact when the odd part of the base to the n has
   at most 2²⁰ bits, else Ziv's strategy over bounds rounded down and
   up. A decimal exponent up to 65536 is read exactly, a larger one
   the same way. The digits of a value at a position up to 10⁶⁵⁵³⁶
   and 2²⁰ are found exactly, beyond by bounds again, so that
   `format_sci` of a number near 2⁶² is correct and quick.

   Tests: std/math/bigfloat/vectors_test.dx draws the operands of
   scripts/mpfr_vectors.c from the same xorshift64. Its 1131 blocks
   are each one operation, precision and mode: `add`, `sub`, `mul`,
   `div`, `sqrt`, `fma`, `pow`, `at`, `from_f64`, `to_f64`,
   `to_bigint`, `parse` of decimal and of hexadecimal text,
   `format_sci` and `format_fixed`; at 1, 2, 3, 24, 53, 64, 65, 113,
   128, 200, 256, 1000 and 4096 bits; in all six modes, but for
   `to_f64` and the two formats in `HalfUp`, which MPFR does not have.
   That is 30 to 150 cases a block, with ties, cancellations, the
   special values and both ends of the exponent range. Each block's
   results agree with MPFR 4.2.2's, ternary values included, by
   checksum. std/math/bigfloat/bigfloat_test.dx holds:

   - literals, rounded once at the type's precision and beside a
     value;
   - IEEE 754's special values, one by one;
   - `format` against Python's `repr` at 53 bits, and over drawn values
     at seven precisions, read back exactly, with neither neighbour at
     one digit fewer read back as the value;
   - `format_hex` read back;
   - the nearest-away ties of the text, which MPFR's printf lacks;
   - the comparisons and the hash;
   - the conversions;
   - a Gaussian elimination written over `field`, solving a system
     over `Float[256]` to within 10⁻⁷⁰ of its exact solution.

   All of it passes under both backends: 24 s under C and 6.5 s under
   LLVM on one desktop.

   The speed, the fourth open question, against MPFR on an AMD Ryzen
   AI Max+ 395, C backend at `-O`: `mul` takes 8, 3.1 and 3.8 times
   MPFR's time at 256, 4096 and 65536 bits, and `div` 10.5, 3.8 and
   6.5 times. The causes were not profiled. At 65536 bits,
   `bigint.Int` multiplies by Karatsuba and GMP by Toom–Cook.
3. **Functions.** `exp`, `log`, `pow(x, y)`, `sin`, `cos`, `tan` and
   `atan`, with their `_round` forms, by Ziv's strategy over the core
   whose precision is an argument, and `pi`, `e` and `ln2`. The same
   generator writes std/math/bigfloat/testdata/functions.txt: drawn
   arguments, arguments of every size for the trigonometric reduction
   (up to 2¹⁰⁰⁰), the exact cases of `pow`, and the hard cases of
   CRlibm's and CORE-MATH's tables for `f64` evaluated at 53 bits. The
   test compares bit for bit. The constants are compared with MPFR's
   at each precision up to 10⁵ bits.

   *Done.* std/math/bigfloat/fns.dx and interval.dx: `exp`, `log`,
   `sin`, `cos`, `tan`, `atan` and `power(y)`, each with its `_round`
   form, and `Float[P].pi()`, `e()` and `ln2()` with theirs. Where it
   differs from the design above:

   - *Names.* The general power is `x.power(y)`, since `pow(n: u64)`
     is `**`'s. The constants are associated functions, as the
     conversions are.
   - *The constants are not kept.* Each call computes them again.
   - *The tests reach 10⁴ bits for the constants, not 10⁵.* Machin's
     series at 10⁵ bits takes minutes here.
   - *No hard-case tables.* CRlibm's and CORE-MATH's lists of the
     hardest arguments for `f64` were not fetched, since that is data
     from outside the repository. The drawn arguments reach the ends of
     the range and the exact cases instead, and the tables are an open
     question.

   Each function computes an interval that holds the exact value, at
   w bits with every operation rounded down or up, and doubles w until
   both ends round alike (`ziv`, `iv_decide`). An end is rounded as a
   value just inside it, since the exact value is strictly inside:
   without that, an end that is itself representable, 1 below 1 +
   2^-2000, never decides a rounding up.

   - `exp` takes x = k ln 2 + r, halves r about √w / 2 times, sums its
     Taylor series and squares back.
   - `log` takes the 2^s-th root of x scaled near 1 and sums the series
     of 2 atanh((y − 1)/(y + 1)), plus k ln 2.
   - `sin`, `cos` and `tan` reduce by π/2 with π to the bits x's
     exponent asks for, then sum the two series.
   - `atan` takes 1/x above 1, halves the angle √w / 2 times by atan a
     = 2 atan(a/(1 + √(1 + a²))), and sums its series.
   - π is Machin's, ln 2 is 2 atanh(1/3), and e is `exp(1)`.

   An argument whose square is below 2^-w gets a bracket on its known
   side instead of a series widened on both: 1 + x < eˣ < 1 + x + x²,
   x − x³ < sin x < x < tan x < x + x³, 1 − x² < cos x < 1 and
   x − x³ < atan x < x, mirrored below zero. A sum widened on both
   sides of the 1 or the x it is a hair from never decides.

   `power` follows C99's pow, as MPFR has it, at the special values:
   x^±0 and 1^y are 1, NaN among them; (−1)^±∞ is 1; a negative x to a
   y that is not an integer is NaN; and the zeros and infinities go by
   whether y is an odd integer. An integer y goes by `pow(n)`, or for a
   negative n by bounds of 1/xⁿ, and exactly for a power of two. A
   y = n/2^k with k ≥ 1 is exact when x is a 2^k-th power of a dyadic
   number, found by k exact square roots. Every other power is
   e^(y log x), by Ziv, with 2^±62 as the limit beyond which the
   result is out of the range.

   Tests: the generator, scripts/mpfr_vectors.c, gains `exp`, `log`,
   `power`, `sin`, `cos`, `tan`, `atan`, `pi`, `e` and `ln2`, in
   std/math/bigfloat/testdata/mpfr.txt beside step 2's operations,
   1931 blocks in all.

   - The functions are drawn as step 2's operands are, with the ends of
     the exponent range. The trigonometric arguments are kept below
     2¹¹⁰⁰, since above it MPFR's reduction too wants that many bits
     of π.
   - `power` draws x and y, or a small integer y, or x a fourth power
     with y a quarter, or a half-integer y, so the exact cases come up.
   - The constants are drawn at 1 to 4096 bits and at 10000.

   All blocks agree with MPFR 4.2.2, ternary values included. On one
   desktop that takes 11 s under the LLVM backend and 1 min 48 s under
   C, whose tests build without optimisation.

   std/math/bigfloat/fns_test.dx holds:

   - Python's `math` at 53 bits, `sin(1e22)` among them;
   - the special arguments;
   - pow's special values and its exact powers, with a ternary value
     of 0;
   - e^(2^-2000), sin, tan and atan of it, rounded on the side the
     brackets give;
   - sin² + cos² = 1, log(exp x) = x and tan = sin/cos, at 256 bits.
4. **The site.** The maths sections of htdocs/for-you.html and
   htdocs/personas.html say what the package gives, and what it
   leaves out: special functions are #559.

   *Done.* The line on `Float[P]` in the Mathematician section of
   htdocs/for-you.html, and the claim "Floats of any precision" of the
   Mathematicians in htdocs/personas.html, now name the functions and
   the constants, and the "Not yet" line no longer lists them. The
   claim shows e^π − π to 200 bits rounded down; its code is in
   htdocs/snippets/maths.dx, which htdocs/check.py checks. #559 came
   first: the special functions are in `std/math/special`, over `f64`.

## Open questions

- **A comparison with NaN.** Settled by step 2: `compare()` panics
  on a NaN, and `total_compare()` sorts.
- **A public run-time precision.** The core under `Float[P]` takes the
  precision as an argument. Exposing it as a second type, with methods
  only and no operators, would serve a precision read at run time. It
  is left private until a program asks.
- **A precision out of range.** `Float[0]` should be refused when the
  program is built. The checker has no assertion on a size parameter,
  so until it has one, the first operation panics with the message
  above.
- **Speed.** Step 2 measured 3 to 10 times MPFR's time for `mul` and
  `div` (its *Done* paragraph). Whether to close the gap with a faster
  `bigint` multiplication, or with limbs of its own in the core, is
  open.
- **Hard cases.** CRlibm's and CORE-MATH's tables of the hardest
  arguments for `f64` would test the functions where Ziv's loop works
  hardest. Fetching them needs a decision about outside data.
- **Constants kept.** π, e and ln 2 are computed on each call. A cache
  per precision would need package state that tasks share.
- **Units.** `Float[P]` carries no unit. Whether a user type may take
  one, as `f64[U]` does, is a question for docs/units.md.
