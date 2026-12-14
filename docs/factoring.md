# Factoring in several variables: a design sketch

Status: being built. Steps 1 to 4 of "How it would be built" are
done: this page, `mfactor` in any number of variables, and `math/sym`'s
`factor` through it. It plans how `math/poly` factors a
polynomial in several variables into irreducibles over the integers
and the rationals, and how `math/sym`'s `factor` uses that.

Issue: [#1255](https://github.com/poolpOrg/deox/issues/1255).

## Why

`math/sym`'s `factor` factors a polynomial in one symbol completely,
through `math/poly`'s `factor`. That is Zassenhaus' algorithm:
factoring modulo a prime, Hensel lifting, and recombination
(docs/polynomials.md). In several symbols it takes out the content and
the square-free part and stops. So `x**2*y**2 - 1` comes back as it
was, where SymPy writes `(x*y - 1)*(x*y + 1)`. The mathematicians'
persona says so in its "Not yet" line, and the user asked for full
factoring.

## What exists

In std/math/poly:
- `factor` and `factor_q`: univariate factoring over the integers and
  the rationals, with `hensel` (lifting modulo p^k) and `recombine`;
- zp.dx: polynomials over GF(p), with gcd, Bezout coefficients
  (`zbezout`) and factoring (`zfactor`);
- `MPoly`: sparse polynomials in n variables over the rationals,
  kept in graded reverse lexicographic order, with `mul`, `pow`,
  `div_rem`, exact `divide`, `content`, `primitive`, `mgcd` (by
  primitive remainder sequences, variable by variable), and the
  helpers `in_var` and `from_var`, which see a polynomial as one in a
  variable with polynomial coefficients, and `content_in`.

In std/math/sym: `sqf_multi` (ratfunc.dx), the square-free
decomposition in several variables, and `factor`, which uses it.

## The method: Wang's algorithm

Two methods are known, and the plan is the second.

- **Kronecker's substitution.** Replace y by x^d for a large enough d,
  factor the univariate polynomial, and map each factor back.
  It is simple, but the univariate degree is the product of the
  degrees, and a factor that is not one of f's maps back to nothing,
  so the recombination is over many more pieces. It is the textbook
  method and not what a system uses past small cases.
- **Evaluation and Hensel lifting (Wang's EEZ).** This is what SymPy
  (`dmp_zz_wang`), Maple and Mathematica do. In outline, for f
  primitive and square-free in x and the other variables y1..yk:
  1. **Main variable.** Pick x, the variable of least positive degree,
     to keep the univariate step small.
  2. **Evaluation point.** Pick small integers a1..ak such that:
     - f(x, a) keeps f's degree in x and stays square-free;
     - the leading coefficient lc(f), a polynomial in y, does not
       vanish at a;
     - Wang's condition holds: lc(f)'s factors evaluated at a have
       prime divisors that tell them apart.

     Points are drawn from a fixed sequence, so that a run repeats.
  3. **Univariate factors.** Factor f(x, a) with the existing
     `factor`. Several points are tried, and the one with the fewest
     factors is kept: a bad point splits a factor into more.
  4. **Leading coefficients.** Factor lc(f) in y (this same function,
     one variable fewer), and give each univariate factor the part
     of lc(f) that belongs to it, found by Wang's test on the
     evaluated values. This is what makes the lifting exact, rather
     than needing a recombination in several variables.
  5. **Hensel lifting, one variable at a time,** from y1 = a1 up to
     the degree f has in each yi. Each step solves a multivariate
     diophantine equation. Its univariate base case is `zbezout` over
     GF(p), lifted modulo p^k as `hensel` lifts today.
  6. **Check.** The lifted factors' product must be f. If it is not
     (a bad point or a wrong leading-coefficient split), go back to
     step 2 with the next point. Each factor's primitive part is then
     an irreducible factor of f.

  Over the rationals, f is made primitive over the integers first: its
  rational content is the coefficient in front, as `factor_q` does in
  one variable.

## What it reuses, and what is new

- **Reused:** the univariate `factor`, the Hensel lifting modulo p^k,
  GF(p) arithmetic and Bezout, `MPoly`'s arithmetic and exact
  division, `mgcd`, the contents in a variable, and `sqf_multi`, moved
  from `math/sym` to `math/poly` since factoring needs it there.
- **New, in std/math/poly/mfactor.dx:**
  - the evaluation of an `MPoly` at integers for all variables but
    one;
  - the choice of points;
  - the leading-coefficient distribution;
  - the multivariate diophantine solver and the lifting;
  - `mfactor(p: MPoly) -> (rational.Rational, List[(MPoly, u32)])`:
    the content, and the irreducible primitive factors with positive
    leading coefficients and their multiplicities, in a fixed order
    (by total degree, then by the terms in graded reverse
    lexicographic order).

## Limits

- **Time.** Wang's algorithm is polynomial in practice, and in the
  worst case it is as exponential as the univariate recombination
  under it. Swinnerton-Dyer-like polynomials, with many factors
  modulo every prime, and an unlucky leading coefficient that needs
  many points, are the slow cases. The tests time a set of known hard
  cases, so that a slow one is seen.
- **Size.** There is no limit on the number of variables or the
  degree but time and memory. The coefficients are `bigint.Int`, so
  they do not overflow; their growth during the lifting is bounded by
  the prime power, which is chosen past a Mignotte-style bound on the
  factors' coefficients, as in one variable.
- **Fields.** It factors over the integers and the rationals. Over
  algebraic extensions, or modulo a prime in several variables, it
  does not; those are not asked for.
- **Points.** If no good evaluation point is found among the first
  few hundred, it says so with a panic naming the polynomial, rather
  than giving a wrong answer. A test holds that no known case gets
  there.

## How it is tested

- **Multiplying back.** Every result in every test is multiplied
  back: the content times the factors to their multiplicities must be
  f. This catches a wrong factor whatever produced it.
- **Irreducibility of the factors.** Each factor of a test case is
  checked irreducible by the univariate factorer at a few random
  points, which is necessary but not sufficient. The known
  factorisations below supply the rest.
- **Known factorisations.** Products of chosen irreducibles, given
  in a test: `x**2*y**2 - 1`, `x**4 - y**4`,
  `(x + y + z)*(x*y + z**2)` with multiplicities, and polynomials
  whose leading coefficient in x depends on the other variables.
- **Wang's own examples.** The ones from his 1978 paper, which SymPy's
  tests also use, written out in the test file from the paper's
  polynomials. Where they come from is the leader's call before step
  2, since reading SymPy's test file is a download.
- **Agreement with SymPy.** A vector file of drawn products of
  irreducibles in two and three variables with SymPy's `factor_list`
  for each, as mpoly_vectors_test.dx has for the gcd. It is made by a
  script with SymPy where SymPy is installed; the vectors are kept in
  the repository and the test reads them.
- **`math/sym`.** `factor` of expressions in several symbols against
  SymPy's output, through the vector file of sym's tests.

## How it would be built

1. **This page.**

   *Done.*
2. **Two variables over the integers:** `mfactor` for a polynomial in
   two variables, with the evaluation, the leading-coefficient
   distribution and the lifting in one variable. Tests: multiply
   back, the known factorisations in two variables, and Wang's
   bivariate cases.

   *Done.* std/math/poly/mfactor.dx has `mfactor` for one and two
   variables, and `msquare_free`, moved from `math/sym`. In two
   variables x is the one of lower degree:
   - f's content in x, a polynomial in y, is factored in one variable;
   - the primitive part is evaluated at y = 0, 1, -1, 2, ...: of the
     first three points where it keeps its degree in x and stays
     square-free, the image with the fewest factors over the
     rationals is kept;
   - the factors are lifted with Hensel's lemma in y around that
     point, two at a time, with f's leading coefficient in x imposed
     on both, so the lifting is exact. A product of the image's
     factors that does not lift is not a factor; the products are
     tried smallest first, so an image that splits more than f does
     costs a search, not a wrong answer;
   - `mfactor` multiplies its factors back and panics if they do not
     give f.

   This differs from the plan in one way. The lifting is done over
   the rationals with exact arithmetic, not modulo a prime power.
   Coefficient growth on large inputs will say whether step 3 needs
   the prime power.

   The tests build every polynomial by multiplying known factors:
   - `x**2*y**2 - 1`, `x**4 - y**4`, `x**6 - y**6`, and Sophie
     Germain's `x**4 + 4*y**4`;
   - multiplicities, integer and rational contents, and a factor in y
     alone;
   - leading coefficients that depend on y;
   - four irreducibles, one of which, `x**2 + y**2 - 1`, splits at
     y = 0;
   - 56 products of eight irreducibles with multiplicities.

   Wang's own examples are not written from memory, since they could
   not be recalled exactly. They wait for the user's answer on
   reading the published set.
3. **Any number of variables, and the rationals:** the lifting one
   variable after another, and the content over the rationals.
   Tests: three and four variables, the SymPy vectors, and the timed
   hard cases.

   *Done*, with two differences from the plan.

   - **Kronecker's substitution, not Wang's lifting.** Three
     variables and more are brought to two: each y_i becomes
     y^(d^i), with d above f's degree in each. The image is
     factored by step 2's code, and products of its factors,
     smallest first, are mapped back and kept when they divide f
     exactly. A factor of f maps to a product of the image's factors
     and back to itself, since its degrees are below d, so each is
     found. A spurious product does not divide, so the answer cannot
     be wrong; at worst the search is long. This reuses the tested
     two-variable core instead of a multivariate diophantine solver
     and Wang's leading-coefficient distribution. The cost is the
     image's degree in y, which grows as d^k: 52 for a product of
     three factors in four variables of degree 3 each. Wang's
     lifting remains the way to large inputs if they are asked for.

     *Measured where it stops* (main at d7c95e2b6). The inputs were
     products of 2, 3 and 4 random factors with coefficients from
     -5 to 5, whose degrees sum to D, the product's total degree.
     Dense factors hold every monomial up to their degree; sparse
     ones have one term per variable and a constant. Each case was
     capped at 30 s and 4 GB:

     | variables | under 1 s | 1 to 30 s | over 30 s |
     |---|---|---|---|
     | 3 | D ≤ 5 dense, D ≤ 6 sparse | D = 6 dense (5 to 10 s), D = 8 sparse (3.3 s) | D = 8 dense |
     | 4 | D ≤ 3 dense, D ≤ 6 sparse with 2 or 3 factors | D = 4 (1.3 to 1.7 s) | D ≥ 5 dense, D = 5 sparse with 4 factors |
     | 5 | D ≤ 3 (0.6 s), D ≤ 6 sparse with 2 factors | D = 8 sparse with 2 factors (3.3 s) | D ≥ 4 dense, D ≥ 4 sparse with 3 or 4 factors |
     | 6 | D = 2 (70 ms), D = 3 sparse with 2 factors (0.4 s) | D = 4 and 5 sparse with 2 factors (15 and 4 s), D = 3 with 3 factors (22 to 28 s) | D = 3 dense with 2 factors, D = 6 sparse with 2, D ≥ 4 with 3 or 4 |

     In every case the image split into exactly the factors f was
     built from, so the recombination never searched past its first
     subsets. The time is the factoring of the image in two
     variables, nearly all of it. Its degree in y was 20 in three
     variables, 100 in four, 192 in five and 580 to 768 in six, and
     the lift in y runs one step per degree. sym's 800 SymPy vectors
     are far from this: the slowest `factor` takes 1.3 ms, all 800
     take 157 ms.

     Wang's lifting would lift each variable in turn to its own
     degree, at most D, rather than one variable to d^(k-1). The
     cases past 30 s above would come down to the tens or hundreds
     of milliseconds SymPy takes on them. Building it means:
     - a multivariate diophantine solver;
     - distributing the leading coefficient by Wang's test, with
       evaluation points chosen so that the images of its factors
       have distinct prime divisors;
     - retrying at another point when a choice is unlucky.

     That is about 1,200 to 1,800 lines, two to three weeks. It
     should be checked against Wang's own examples. It becomes worth
     building when a program needs four variables or more past
     degree 4. None does today.
   - **No prime power.** Measured on that four-variable product, the
     two lifts ran 67 and 35 steps in y. The lifted factors'
     coefficients reached 49 bits (numerator and denominator
     together) against 65 in the polynomial lifted, so exact
     rational arithmetic does not blow up there, and step 3 does not
     need lifting modulo p^k.

   The measurement also found where the time went: 1 minute 47 of
   that test's 1 minute 48 was the square-free decomposition of the
   input, whose gcds by remainder sequences in four variables are
   slow, while the factoring took under half a second. So in three
   variables or more `mfactor` does not decompose the input: it
   decomposes the two-variable image (210 ms there), and the
   recombination finds a repeated factor of f by dividing by it
   again. The test now takes 0.3 s.

   Tests, all built from known factors:
   - in three variables: `(x + y + z)(x*y + z**2)`, a square, a
     difference of squares, `x**4 - y**2*z**2`, leading coefficients
     in y and z, contents in y and z, and an integer content;
   - three irreducibles, among them `x**3 + y**3 + z**3 - 3*x*y*z +
     1`; the same without the 1 factors as `(x + y + z)` times a
     quadratic;
   - 15 products `a * b**2` of six irreducibles in three variables;
   - a product of three factors in four variables, each found.
4. **`math/sym`:** `factor` uses `mfactor` for several generators, and
   docs/symbolic.md's `factor` entry says the factoring is complete.
   Tests: sym's vectors of `factor` in several symbols.

   *Done.* `factor` in several generators calls `mfactor` on the
   numerator and the denominator, where it took out their square-free
   parts only. On sym's 800 SymPy vectors, its text is SymPy's in 754,
   up from 681.

   The vectors also found a case Kronecker's substitution handles
   badly: a numerator in seven generators, each of degree one or
   two, whose image of degree 489 in y split into 28 factors, so the
   recombination's search did not end. That polynomial is linear in
   its main variable. A polynomial of degree one in x, primitive in
   x, is irreducible, since a factor would have degree zero in x and
   so divide the content. `mfactor` now says so without the
   substitution, and every vector takes under 200 ms.

   **The cost in three symbols and more.** It was `msquare_free`'s
   gcds, as feared. On main, `factor` of the four-variable product of
   step 3, expanded, took 1 minute 54 and returned it unfactored. It
   now takes 246 ms and factors it completely (262 ms over a
   denominator), since `mfactor` does not decompose its input in
   three variables or more (step 3).

   Each factor is then signed as SymPy's `factor` signs it. Its
   leading coefficient is made positive in lex order, over the
   generators in SymPy's order (polyutils' `_sort_gens`): x, y and z
   first, then the letters p to w, then a to o, then any other name,
   such as `pi`, `E` or `sqrt(2)`, by the name. Before that rule,
   34 of the 800 vectors differed from SymPy only in which factor
   carried the sign; with it, `factor`'s text is SymPy's in 788. The
   12 left are SymPy's conventions for its output rather than
   factoring: same-base powers merged (`3**x*y/3**z` as
   `3**(x - z)*y`), `exp` of a sum split, and factoring inside
   `sqrt` and `log`. They are left as they are, a design question.
5. **The site:** the mathematicians' "Not yet" line on factoring is
   removed.

## Open questions

- **The main variable.** The variable of least positive degree is
  SymPy's choice. A heuristic on the leading coefficient's size could
  do better; the first build takes SymPy's.
- **The order of factors.** `mfactor` orders them by total degree,
  then by terms. `math/sym` sorts products by SymPy's key in any case,
  so this order matters only for `math/poly`'s own callers.
