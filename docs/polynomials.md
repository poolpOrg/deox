# Polynomials and number theory: a design sketch

Status: built. Steps 1 to 5 of "How it would be built" are done:
this page, std/math/ntheory, std/math/poly with its factoring and
roots, and the site's lines on them. It is written to find
out what a mathematician needs beyond the exact numbers std already
has, `bigint.Int`, `rational.Rational` and `complex.Complex[T]`, to do
algebra and number theory: integers modulo n as a ring that generic
code takes, the number theory around them, and polynomials over any
ring of the operator bounds.

Issue: [#554](https://github.com/poolpOrg/deox/issues/554).

Two later sketches build on this one: exact linear algebra
([#556](https://github.com/poolpOrg/deox/issues/556)), whose matrices
have entries in `Mod[M]` and `Poly[T]` as well as `Rational`, and the
symbolic core ([#469](https://github.com/poolpOrg/deox/issues/469)),
which expands and factors through `Poly`.

## Why

The site's mathematician (htdocs/for-you.html, htdocs/personas.html,
the maths sections) gets big integers, rationals, complex numbers, `**`
and the `ring` and `field` bounds that let one Gaussian elimination
solve over rationals and floats alike. What that reader reaches for next
is missing:

- **Arithmetic modulo n.** A finite field GF(p), a hash modulo a prime,
  a combinatorial count modulo 10^9 + 7, a lattice-based scheme's
  coefficients modulo q. Today `bigint.Int` has `mod_pow` and `mod_inv`
  as functions, and a program over GF(p) reduces after every `+` and
  `*` by hand. Generic code, the Gaussian elimination above, cannot run
  over GF(p) at all, as there is no type for it to be generic over.
- **Number theory.** bigint has `gcd`, `ext_gcd`, the integer square
  and n-th roots, and a Miller–Rabin `is_prime` with bases drawn by the
  operating system. There is no factoring, no Chinese remaindering, no
  Jacobi symbol, no square root modulo p, no sieve and no prime
  generation beyond drawing until `is_prime` says yes.
- **Polynomials.** Arithmetic, division with remainder, gcds,
  factoring and roots are the core of every computer algebra system,
  the base of coding theory (Reed–Solomon over GF(2^8)) and of
  lattice cryptography (rings Z_q[x]/(x^n + 1)), and what the symbolic
  core of #469 rests on.

## How others do it

- **PARI/GP.** `Mod(a, n)` is a value that carries its modulus;
  `Mod(3, 7) * Mod(5, 7)` is `Mod(1, 7)`, and mixing moduli is an error.
  `Pol` is dense and univariate, and a polynomial in two variables is a
  polynomial whose coefficients are polynomials, ordered by variable
  priority. `factor` factors integers (Pollard–Brent rho, Shanks'
  SQUFOF, Lenstra's ECM, MPQS) and polynomials over Z, Q and finite
  fields; `ispseudoprime` is BPSW and `isprime` proves.
  `polsturm`, `polrootsreal` and `polroots` find roots. One of the two
  references the tests compare with.
- **SymPy.** `Poly(expr, x, domain=...)` over `ZZ`, `QQ`, `GF(p)` and
  others, dense recursive lists underneath (`dup_` for one variable,
  `dmp_` for several) and a sparse `PolyElement` beside them. `gcd` is
  the heuristic gcd over the integers, or subresultants, or Euclid over
  a field; `factor_list` is Zassenhaus over the integers and
  Cantor–Zassenhaus over GF(p); `intervals` isolates the real roots by
  continued fractions. `sympy.ntheory` has `isprime` (Miller–Rabin
  with fixed bases below 2^64, BPSW above), `factorint` (trial
  division, rho, p − 1, ECM, a quadratic sieve), `crt`, `jacobi_symbol`
  and `sqrt_mod`. The other reference, and the one written in a
  language its readers can read.
- **FLINT.** `fmpz_poly` over the integers, `fmpq_poly` over the
  rationals, `nmod_poly` over Z/nZ with n below 2^64, all dense, each
  `nmod` value carrying its modulus and a precomputed inverse for fast
  reduction. Factoring over the integers is van Hoeij's, Zassenhaus
  with the recombination done by lattice reduction.
- **NTL.** `ZZ_p` has one modulus at a time for the whole program, set
  by `ZZ_p::init(p)` and saved and restored around code that uses
  another: fast and simple, and a global that a library cannot share
  with its caller.
- **Julia (Nemo, AbstractAlgebra).** Every element points to a parent
  object: `R = residue_ring(ZZ, 7)`, `R(3)`, `S, x = polynomial_ring(R,
  "x")`. The zero of a ring is `zero(R)`, never `zero(T)`, as the type
  alone does not say which ring.
- **Rust.** Nothing in std. Crates give `const`-generic moduli
  (`ark-ff`'s `Fp<P>`, `num-modular`'s Montgomery integers) or a modulus
  per value; primes and factoring are crates (`primal`, `num-prime`).
- **Go.** `math/big.Int` has `ModInverse`, `Exp`, `Jacobi`, `ModSqrt`
  and `ProbablyPrime(n)`, which is n Miller–Rabin rounds plus BPSW. No
  polynomials.

What carries over: dense univariate polynomials, with several
variables as polynomials of polynomials, as PARI and SymPy's `dmp_` do;
BPSW as the primality test whose answer is the same on every machine;
SymPy's and PARI's results as the references. What does not: a
modulus that lives in a global (NTL) or only in values (PARI, Nemo),
since deox's `ring` asks for `T.zero()` and `T.one()`, which have
no value to read a modulus from.

## The design

Two new packages, written in deox over bigint, with no compiler
change foreseen:

- `std/math/ntheory`: the integers modulo n, `Mod[M]`, and the number
  theory over `bigint.Int` and `u64`.
- `std/math/poly`: `Poly[T]`, one variable, dense, over any ring.

### Integers modulo n: `ntheory.Mod[M]`

```
pub struct Mod[M: u64] {
    v: u64            // from 0 up to M, M excluded
}
```

The modulus is a constant parameter of the type (SPEC §11.1's `N:
size`, of type `u64` here), so `Mod[7]` and `Mod[1000000007]` are two
types, and adding one to the other is a type error, not a run-time
check. `Mod[M].zero()` and `Mod[M].one()` know `M`, which is what makes
`Mod[M]` a `ring` and generic code run over it. A trial of this shape
builds and runs under both backends today: `+`, `*` and `/` through the
operator methods, and a Horner over `[T: field]` instantiated at
`Mod[17]`.

- Construction: `ntheory.of[M](x: u64)`, `from_int[M](x: int)` (a
  negative `x` reduced to its residue, as Python's `%`) and
  `from_bigint[M](x: bigint.Int)`; `value() -> u64`; `format()` writes
  the residue, `"3"`. Each checks once that `M` is at least 2, which
  the compiler folds per instance; `Mod[0]` and `Mod[1]` panic with the
  message below at their first use.
- Arithmetic in the shapes of SPEC §3.1: `add`, `sub`, `mul`, `neg`,
  `pow(e: u64)` for `**`, and `div`, by the inverse from the extended
  Euclidean algorithm, not Fermat's little theorem, so it is right for
  a composite `M` whenever the divisor is a unit. A divisor that is not
  a unit panics, as `/` by zero traps; `inv() -> Option[Mod[M]]` and
  `checked_div` return `None` instead.
- `==` and `hash` are the derived ones, as the residue is canonical.
  There is no `<`: residues have no order that the ring respects.
- `Mod[M].from_literal(lit: literal.Integer)`, so `let a: Mod[7] = 10`
  is 3 and `a * 2 + 1` reads as written. The evaluator binds a type's
  type parameters for `from_literal` since docs/rational-complex.md's
  step 6; whether it binds a constant parameter too is step 2's to
  find out, and to teach it if not.

The product of two residues is taken in `u128` and reduced. Whether a
Montgomery or Barrett form, with its constants computed per `M` when
the program is built, is worth its complexity is step 2's measurement.

`Mod[M]` keeps `div` for every `M`, so it is a `field` to the marker,
prime `M` or not. Over a composite `M` a field algorithm that reaches a
non-unit panics with the message below, which is the honest answer:
Z/nZ is no field. `bigint.Int` is no field, as it has no `/` (SPEC
§11.1); the first open question says how that was settled.

A modulus beyond 64 bits (an RSA modulus, a 255-bit prime field) is
not a constant parameter, which has a fixed-width integer type. The
functions below take such a modulus as a `bigint.Int` argument, as
bigint's `mod_pow` does; a ring over it is an open question.

### Number theory: `std/math/ntheory`

Functions over `bigint.Int`, with `u64` forms where the fixed width is
the common case and much faster:

- `crt(residues: []bigint.Int, moduli: []bigint.Int) ->
  Option[(bigint.Int, bigint.Int)]`: the solution and the lcm of the
  moduli, moduli not necessarily coprime, `None` when the congruences
  disagree, as SymPy's `crt` and PARI's `chinese`.
- `jacobi(a: bigint.Int, n: bigint.Int) -> int` for an odd positive
  `n`, and `kronecker` for any `n`.
- `sqrt_mod(a: bigint.Int, p: bigint.Int) -> Option[bigint.Int]`, by
  Tonelli–Shanks, for a prime `p`; the smaller of the two roots, as
  SymPy's `sqrt_mod`. The integer square root is bigint's `sqrt`.
- `is_prime(n: bigint.Int) -> bool`: exact below 2^64 by Miller–Rabin
  with the seven bases known to suffice there, then BPSW above: a
  strong probable-prime test to base 2 and a strong Lucas test with
  Selfridge's parameters. No composite passing BPSW is known, and none
  exists below 2^64. It draws nothing, so its answer is the same on
  every run and every machine, which is what a mathematician comparing
  with PARI or SymPy needs. `is_prime_u64(n: u64)` is the fixed-width
  path. bigint's `is_prime` stays for its own use: an adversary who
  chooses the number cannot predict its bases, where BPSW's are public.
  Each says when to use the other.
- `next_prime(n)`, `prev_prime(n)`; `primes_below(n: u64) -> List[u64]`
  by a segmented sieve of Eratosthenes; `random_prime(bits: int) ->
  bigint.Int`, drawn by bigint's `random_bits` from the operating
  system's generator and tested by `is_prime`.
- `factor(n: bigint.Int) -> List[(bigint.Int, u32)]`: the prime
  factors of `|n|` in increasing order with their multiplicities, for
  `n` not zero; 1 and -1 give an empty list. Trial division by the
  primes below 2^16, then Pollard's rho in Brent's form, then Lenstra's
  ECM on Montgomery curves, with stages 1 and 2, the bounds rising with
  each curve as GMP-ECM's table does. Each factor found is tested by
  `is_prime` and factored again if composite. ECM rather than a
  quadratic sieve: it finds a factor in time that grows with the
  factor's size and not the number's, which is what a mathematician's
  numbers, rarely balanced semiprimes, need, and it is half the code. A
  sieve for balanced numbers of 40 digits and more is an open question.
  `factor_u64(n: u64)` is the fixed-width path.
- What follows from `factor` is small and comes with it: `divisors`,
  `totient`, `moebius`.

Errors are panics where the arguments break the function's stated
domain (an even `n` for `jacobi`, a zero for `factor`), as bigint's
are, with the message saying which `Option` form to call instead.

### Polynomials: `poly.Poly[T]`

```
pub struct Poly[T: ring + equatable + copyable] {
    cs: List[T]       // cs[i] is the coefficient of x^i; no trailing zero
}
```

Dense, one variable, coefficients from the constant term up. The zero
polynomial is the empty list, and the last coefficient is never zero,
so `==` and `hash` are the derived ones and the degree is the length
less one. Every ring of this sketch meets the bound: the built-in
numbers, `bigint.Int`, `Rational`, `Complex[T]`, `Mod[M]`, and
`Poly[T]` itself.

`Poly[T]` is itself a ring, by `add`, `sub`, `mul`, `neg`,
`Poly[T].zero()` and `Poly[T].one()`. So `Poly[Poly[T]]` is a
polynomial in two variables in PARI's and SymPy's recursive dense
form, with no second type, and #556's matrices can have polynomial
entries. A trial of this shape builds and runs today: `(x + 1)(x - 1)`
over `bigint.Int`, `x^3` over `Rational`, and `x^2` over `Poly[int]`.

- Construction: `poly.of[T](cs: []T)` (trailing zeros dropped),
  `poly.x[T]()`, `constant(c: T)`, `monomial(c: T, n: int)`,
  `from_roots(rs: []T)`.
- Reading: `degree() -> int`, -1 for the zero polynomial, as PARI's
  and FLINT's are, so that `deg(p * q) == deg(p) + deg(q)` holds when
  neither is zero and loops bound by the degree need no `Option`;
  `coeff(i: int) -> T`, zero past the degree; `lead() -> T`;
  `is_zero()`, `is_monic()`.
- Arithmetic: `+`, `-`, `*`, unary `-`, `pow(n: u64)` for `**`, and
  `scale(c: T)` for a coefficient beside a polynomial. Multiplication
  is the schoolbook product, Karatsuba above a degree that step 3
  measures.
- `eval(x: T) -> T` by Horner, `compose(q: Poly[T])`, `derivative()`,
  and `map[U](f)` to change the coefficient ring, reducing a
  polynomial over the integers modulo p, or evaluating one over the
  rationals in `float`. A ring has no conversion from `int`, so the
  derivative's `i * c` is `c` added to itself by doubling.
- Division by functions bounded by `field`, not by methods:
  `div_rem[T: field](a, b) -> (Poly[T], Poly[T])`, Euclid's division by
  the leading coefficient. Over any ring, `pseudo_div_rem(a, b)`
  multiplies `a` by a power of `b`'s leading coefficient first, which
  needs no division, and `div_rem_monic(a, b)` takes a monic `b`.
- gcds: `gcd[T: field](a, b)`, monic, by Euclid, and `ext_gcd`, the
  Bézout coefficients with it. Over the integers, `content`,
  `primitive_part` and `gcd_int(a, b: Poly[bigint.Int])` by the
  subresultant remainder sequence, whose divisions are exact; a modular
  gcd if step 3 finds the subresultants too slow. `resultant` and
  `discriminant` from the same sequence.
- `format()` writes `x**3 - 2*x + 1`: deox's `**`, as SymPy's `str`
  writes it, so a printed polynomial pastes back into a program.
  `format_in(var: string)` names the variable. The coefficients are
  written with their own `format`. One whose text starts with `-` gives
  a ` - ` in place of the ` + `, which needs no order on `T` (`Mod[M]`
  has none), and one whose text has a sign past its first character, a
  `Complex` or a `Poly`, is put in parentheses: `(1+2i)*x`. LaTeX is
  #469's.

Division has no operator. A method is declared for every `T` (SPEC
§11.8), and a `div` on `Poly[T]` would also make every `Poly[T]` a
`field` to the marker, so that a Gaussian elimination would accept
`Poly[Rational]` and silently truncate; the function bounded by `field`
says what it needs.

### Factoring and roots

Over a finite field, `Poly[Mod[M]]` with `M` prime:

- `square_free(f)`: Yun's algorithm in characteristic zero; over GF(p)
  the p-th roots that a zero derivative needs, as Musser's form does.
- `factor_mod[M](f: Poly[Mod[M]]) -> List[(Poly[Mod[M]], u32)]`:
  square-free factorization, distinct-degree factorization, then
  Cantor–Zassenhaus to split each equal-degree part, with the trace map
  in place of the exponent (p − 1)/2 for p = 2. Cantor–Zassenhaus
  draws random polynomials. It draws them from a generator seeded from
  `f`, so the run is the same each time. The result is unique once the
  factors are made monic and sorted, so the draw changes the time and
  never the answer. Berlekamp's algorithm is the alternative for small
  p; one is enough.

Over the integers and the rationals:

- `factor(f: Poly[bigint.Int]) -> (bigint.Int, List[(Poly[bigint.Int],
  u32)])`: the content and the irreducible primitive factors, by
  Zassenhaus. Choose a prime p for which `f` stays square-free, factor
  modulo p, lift the factors by Hensel's lemma to p^k past Mignotte's
  bound on the factors' coefficients, then try products of the lifted
  factors in increasing size. The recombination is exponential in the
  number of factors modulo p, Swinnerton-Dyer polynomials being the
  worst case; van Hoeij's recombination by lattice reduction removes
  that and waits for LLL in #556's step 3. `factor_q` on
  `Poly[Rational]` clears the denominators and calls it.
- `rational_roots(f)`: the factors of degree one.
- `real_roots(f) -> List[(Rational, Rational)]`: an isolating interval
  for each distinct real root, by Descartes' rule of signs with the
  Vincent–Collins–Akritas bisection; `refine(f, iv, eps: Rational)`
  narrows one to any width, so a root is known to as many digits as
  asked, exactly. Descartes rather than Sturm sequences: no sequence of
  remainders to compute, and SymPy's choice. The complex
  roots, numerically, are an open question.

## Errors

The library's, each with what to do:

```
ntheory: the modulus 1 is below 2
ntheory: 6 has no inverse modulo 9; use inv or checked_div to get None
ntheory: jacobi needs an odd positive n, not 10
ntheory: factor of zero
poly: division by the zero polynomial
poly: factor_mod needs a prime modulus, and 15 is not one
```

## Alternatives not taken

- **The modulus in each value**, as PARI and Nemo do. `T.zero()` and
  `T.one()` have no value to take it from, so `Mod` would be no `ring`,
  and generic code, the reason for the type, would not run over it.
- **A global modulus**, NTL's `ZZ_p::init`. Hidden state that two
  libraries in one program cannot both set, and that tasks share.
- **Binding PARI or FLINT through the FFI.** PARI is GPL and FLINT
  LGPL, both assume a C toolchain and GMP on every target, and the
  results would not be the same bits under both backends and on every
  target. std's other numbers are deox; these are too.
- **A sparse univariate type.** It wins for `x^1000000 + 1`, which is
  rare outside cryptography, whose rings Z_q[x]/(x^n + 1) are dense
  anyway. Several variables are `Poly[Poly[T]]`, or `MPoly`, the
  sparse multivariate type #469's step 3 added for symbolic rational
  functions.
- **`/` and `%` on `Poly`.** See the end of "Polynomials".
- **A quadratic sieve in step 2.** ECM first; see the open questions.

## How it would be built

Each step stands alone, with its own test. The reference data comes
from SymPy, and from PARI/GP where SymPy lacks a function, by checked-in
scripts that print the versions they ran with, in a scratchpad venv
cleared before it is made. Every test runs under both backends.

1. **The sketch:** this document.

   *Done.* This page.

2. **Integers mod n and number theory.** std/math/ntheory with `Mod[M]`
   and every function above. Test: the ring and field laws over
   `Mod[2]`, `Mod[7]`, `Mod[2^61 - 1]` and `Mod[2^64 - 59]` on drawn
   triples, inverses over a composite modulus with the non-units
   refused, and a generic Gaussian elimination over `Mod[p]` from the
   operators sketch's test. `scripts/ntheory_vectors.py` writes the
   results of `crt`, `jacobi`, `kronecker`, `sqrt_mod`, `is_prime`,
   `next_prime`, `factor` and `totient` over drawn and edge inputs
   (Carmichael numbers, strong pseudoprimes to many bases, prime
   squares, products of two 30-digit primes), and the test compares
   them by block as bigint's vectors do. `primes_below(10^7)` is
   checked by its count and checksum.

   *Done.* std/math/ntheory holds `Mod[M]` and every function above,
   with three differences from this page:
   - **The modulus was below 2^63 at first, not 2^64.** The compiler
     held a constant argument in an `int64` whatever the parameter's
     type, so `Mod[18446744073709551557]` was refused, and
     `Mod[2^63 - 25]` stood in for it in the tests. #594 made a
     constant argument take its type's whole range, and the tests now
     have `Mod[2^64 - 59]` and `Mod[2^64 - 1]` beside it.
   - **`crt`'s second value is the lcm of the moduli,** as SymPy's
     `solve_congruence` gives it. SymPy's `crt` gives their product
     where they are not coprime, so the vectors come from
     `solve_congruence`.
   - **No sieve to 10^7.** `primes_below(10^6)` is checked by its
     count, 78498, and its sum.

   Two changes to the compiler came with it:
   - The evaluator binds a constant parameter used as a value, so
     `Mod[M].from_literal` reads `M`: `let a: Mod[7] = 10` is 3, and
     `a * 2 + 1` converts its literals.
   - A use-after-free in the C backend, found here and fixed in its own
     PR (fix/while-cond-temps): a `while` condition's temporaries were
     dropped before the condition was tested, so `while
     !is_prime(c.copy())` read freed limbs.

   `Mod[M]` multiplies in `u128` and reduces with `%`, which is fast
   enough that Montgomery's form is left for when a profile asks.
   `is_prime` is Miller–Rabin with Sinclair's seven bases below 2^64,
   and BPSW above. Its strong Lucas test uses Selfridge's parameters,
   doubling and adding by the bits of n + 1. It refuses a perfect
   square first, as Selfridge's search for D needs.

   `factor` works in stages:
   - trial division by the 564 primes below 4096, which the compiler
     sieves into a `const`;
   - Brent's rho, over `u128` products below 2^64;
   - above 2^64, 8192 rho steps, then ECM on Montgomery curves from
     Suyama's parametrisation. ECM's stage 1 bound rises through
     GMP-ECM's levels for 15 to 45 digits, and stage 2 runs to 50 times
     it, by baby and giant steps of 210. Every draw is seeded from the
     number, so a run repeats.

   A perfect power is taken apart by `nth_root` before ECM, which
   cannot split one. `random_prime` is in a file built only for
   targets with an operating system, as bigint's random functions are.

   The tests:
   - std/math/ntheory/mod_test.dx holds the laws over `Mod[2]`,
     `Mod[7]`, `Mod[2^61 - 1]`, `Mod[2^63 - 25]`, `Mod[2^64 - 59]`,
     `Mod[9]`, `Mod[10^6]`, `Mod[2^63 - 1]` and `Mod[2^64 - 1]`, Fermat's little theorem for the
     primes, the non-units of a composite refused, the literals, and
     the generic elimination over `Mod[10^9 + 7]`.
   - ntheory_test.dx holds known answers: pseudoprimes to the
     Miller–Rabin bases, 2^127 - 1, F6 by rho and F7 by ECM, Jacobi and
     Kronecker symbols, roots modulo 2^64 - 2^32 + 1, CRT with moduli
     that are not coprime, and random primes of 2 to 256 bits.
   - agrees_test.dx compares with SymPy 1.14.0 through vectors_test.dx,
     which scripts/ntheory_vectors.py writes. It holds 50 edge numbers,
     with their primality and factors: Carmichael numbers, eight
     Chernick numbers above 2^64, strong Lucas pseudoprimes, strong
     pseudoprimes to base 2, prime powers past 2^64, Mersenne and Fermat
     numbers, and a 15-digit factor beside a 25-digit one. It also holds
     checksums of 600 drawn cases of `is_prime`, `next_prime` and
     `prev_prime`, 1000 of `kronecker` and `jacobi`, 400 of `sqrt_mod`,
     500 of `crt`, and 300 of `factor`, `totient`, `moebius` and
     `divisors`.

   All pass under both backends, in about 10 seconds under LLVM.
   Products of two 30-digit primes are left out: ECM takes minutes on
   them. That cost is this page's open question about a quadratic
   sieve.
3. **Polynomials.** std/math/poly with `Poly[T]`, arithmetic,
   division, gcds, resultants, evaluation, composition, the derivative
   and printing. Test: the ring laws over `Poly[int]`, `Poly[Mod[7]]`,
   `Poly[Rational]` and `Poly[Poly[int]]`; `div_rem`'s identity `a == q
   * b + r` with the degree of `r` below that of `b`; `gcd` and
   `gcd_int` against SymPy's `gcd` over drawn pairs with a planted
   common factor; `resultant` and `discriminant` against SymPy's; the
   text against SymPy's `str` with `^` written `**`.

   *Done.* std/math/poly holds `Poly[T]` with the functions above and
   `monic`. It differs from this page in five places:
   - **The bound adds `formattable`:** `Poly[T: ring + equatable +
     copyable + formattable]`, since `format` is a method and a method
     is for every `T`. Every ring here has a text.
   - **There is no `hash`,** for the same reason, so a `Poly` is no
     `Map` key. A method that exists only where `T` is `hashable`
     needs the conditional methods the issue's Complex question asks
     for.
   - **`resultant_int` and `discriminant_int` work through the
     rationals,** where every quotient is exact, rather than through
     the subresultants. `gcd_int` does use the subresultant sequence.
   - **Karatsuba starts at 32 coefficients,** where it is already 12%
     faster than the schoolbook product over 64-bit `bigint.Int`
     coefficients, and twice as fast at 128.
   - **No literals beside a `Poly`:** `x**3 - 2*x + 1` is written
     `x.pow(3) - x.scale(2) + poly.constant(1)`. The open question
     stays open.

   SymPy 1.14's `resultant` gives the wrong sign when the first
   polynomial has the lower degree and both degrees are odd: it
   disagrees with its own Sylvester determinant. So the vectors take it
   the other way round, with the sign the definition gives, and
   `poly.resultant` matches the determinant.

   The tests:
   - std/math/poly/poly_test.dx holds the ring laws, the Leibniz and
     chain rules over `Poly[int]`, `Poly[Mod[7]]`, `Poly[Rational]` and
     `Poly[Poly[int]]`; Karatsuba against the schoolbook product; the
     identities of `div_rem`, `pseudo_div_rem`, `div_rem_monic` and
     `ext_gcd`, with planted common factors; the derivative of x^7
     over GF(7); and the text, signs and parentheses included.
   - agrees_test.dx compares with SymPy through vectors_test.dx, which
     scripts/poly_vectors.py writes. It holds checksums of 400 cases
     over ZZ (product, difference, derivative, composition,
     evaluation, `pseudo_div_rem`, `gcd_int`, `content`,
     `resultant_int`, `discriminant_int`), 400 over QQ (product,
     `div_rem`, `gcd`, `ext_gcd`, `resultant`, `discriminant`), and 200
     each over GF(2), GF(7) and GF(10^9 + 7). Coefficients run to 130
     bits.

   All pass under both backends.
4. **Factoring and roots.** Square-free factorization, `factor_mod`,
   `factor` and `factor_q`, `rational_roots`, `real_roots` and
   `refine`. Test: SymPy's `factor_list` over drawn products of known
   factors modulo several primes (2 and 3 among them) and over the
   integers, Swinnerton-Dyer polynomials of 3 and 4 square roots for
   recombination, Wilkinson's polynomial and Mignotte's polynomial for
   the real roots, each interval holding exactly one root by SymPy's
   `count_roots`, and refined intervals that hold SymPy's `nroots` to
   the asked width.

   *Done.* std/math/poly gains `square_free`, `square_free_mod`,
   `factor_mod`, `square_free_int`, `factor`, `factor_q`,
   `rational_roots`, `real_roots` and `refine`. How they work:
   - **GF(p).** Factoring modulo a prime runs on a small internal
     arithmetic over GF(p) with p a value below 2^63 (zp.dx). Zassenhaus
     needs a prime it picks while it runs, which `Mod[M]` cannot be, so
     `factor_mod[M]` converts its polynomial to that form and back.
     The equal-degree splitting draws from a generator seeded from the
     polynomial, so a run repeats. Over GF(2) it splits by the trace
     map.
   - **The integers.** Zassenhaus' algorithm tries the first five of
     the primes below 100 that keep the square-free part square-free,
     and keeps the one with the fewest factors. It lifts them by
     quadratic Hensel steps along a binary tree (von zur Gathen and
     Gerhard, 15.10 and 15.17) past twice a Mignotte-style bound times
     the leading coefficient. It then tries products in increasing
     size, a candidate dividing when it does over the rationals, since
     it is primitive. A factor x is taken out first.
   - **The factors' order.** Factors come by degree, then by their
     coefficients from the highest down, an order of this package's.
     The tests sort SymPy's lists the same way.
   - **Real roots.** A Descartes test, on any rational interval
     through the Möbius map, isolates them (bisection from Cauchy's
     bound). Refinement needs less: an isolating interval of the
     square-free part holds one simple root, so the half whose ends
     differ in sign holds it, and the sign of h(p/q) is that of
     q^n h(p/q), Horner's rule in integers. An end that is another
     root, a midpoint met earlier, has sign zero, and the other end is
     compared then. The Descartes test, at each step, made refining
     Wilkinson's ten roots to 10^-25 take 47 s; the sign takes 47 ms,
     with the same intervals. `real_roots` gives the distinct roots,
     without multiplicities.

   The tests:
   - std/math/poly/factor_test.dx holds known answers: the
     Swinnerton-Dyer polynomials of 2, 3, 5 and of 2, 3, 5, 7 (8
     factors modulo every prime) irreducible, and beside a factor;
     multiplicities; factors whose leading coefficient is not one;
     x^7 + 1 = (x + 1)^7 over GF(7) and the p-th roots of Musser's
     algorithm; x^16 - x over GF(2) and x^9 - x over GF(3); and roots,
     √2 to 30 digits among them.
   - agrees_test.dx compares with SymPy's `factor_list` over 200 drawn
     products of factors with multiplicities and a signed content, and
     200 polynomials each over GF(2), GF(3) and GF(7), 100 over
     GF(10^9 + 7). It also compares `roots(f, filter='Q')` and the
     number of real roots over 200 more.
   - `hard_real_roots` isolates the real roots of six polynomials:
     Wilkinson's of degree 10, Mignotte's x^7 - 2(50x - 1)^2 (two roots
     3·10^-8 apart), Chebyshev's T8, x^5 - x - 1, (x^2 - 2)(x^2 - 3),
     and a double root beside a simple one 10^-4 away. It refines each
     interval to 10^-25 and checks that it holds SymPy's root to 30
     digits.

   All 24 tests pass under both backends.
5. **The site.** The maths sections of htdocs/for-you.html and
   htdocs/personas.html: what is in, with its sources, and what still
   is not.

   *Done.* personas.html's mathematicians have a claim for
   std/math/ntheory and one for std/math/poly, the complex numbers'
   `/` only over a field, and a "Not yet a fit" that names what is
   still out: symbolic expressions (#469), exact matrices and lattice
   reduction (#556), and polynomials in several variables factored.
   for-you.html's mathematician links to the two claims.

## Open questions

- **`field` and an inexact `/`.** The marker is satisfied by `div`
  alone, and `bigint.Int`'s truncated, so algorithms over `field` that
  assume exact division would have given wrong answers over it instead
  of failing. *Settled* by the user, for this sketch and #556's: a
  `div` promises an exact division. `bigint.Int` has none, and so no
  `/`, and is a ring as `int` is, its quotients named by how they round
  (`div_trunc`, `div_floor`, `div_euclid`, `div_ceil`; SPEC §11.1).
  `Mod[M]` keeps `/` and panics on a divisor with no inverse, which
  only a composite `M` has. So `div_rem` and `gcd`, bounded by `field`,
  need no exactness check of their own, and the integer paths are
  `pseudo_div_rem` and `gcd_int`. `Complex[T]`'s `div` over an integer
  `T` still truncates (docs/operators.md, the open questions).
- **A ring over a modulus beyond 64 bits.** A `Mod128[M: u128]` with a
  256-bit product, or a value type carrying a `bigint.Int` modulus that
  is no `ring` and so no input to generic code. Elliptic curves and RSA
  want the second; finite-field generic code wants the first.
- **A quadratic sieve.** SymPy and PARI factor balanced numbers of 40
  to 100 digits by a sieve; ECM is slow there. A self-initialising
  quadratic sieve is a step of its own if asked for.
- **Writing a polynomial as the maths does.** `x**3 - 2*x + 1` needs
  the literals `2` and `1` to adapt beside a `Poly[T]`. docs/literals.md
  gives that to a `Poly[T].from_literal` taking the constant into
  `T`'s own `from_literal`, which `int`, `Mod[M]` and `Rational` have
  and a ring of the program's own may not. Step 3 adds it where the
  evaluator allows, and `scale` and `constant` otherwise.
- **Complex roots.** All roots of a polynomial over the floats, by
  Aberth's iteration over `Complex[float]`, as NumPy's `roots` gives (by
  eigenvalues). Small, numeric, and unlike the rest of this page not
  exact.
- **`bigint.Int.is_prime` and `ntheory.is_prime`.** Two primality tests
  with different guarantees. Moving bigint's to BPSW plus its random
  bases, as Go's `ProbablyPrime` does, would leave one test with both
  guarantees, at the cost of a slower `is_prime` for those who wanted
  the cheaper one.
