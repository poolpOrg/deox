# Symbolic maths: a design sketch

Status: built. Every step of "How it would be built" is done: this
page, std/math/sym's expressions, calculus, substitution, evaluation,
series and the rational-function operations, with std/math/poly's
MPoly, LaTeX in a notebook, and the site. It was written to find
out how small a symbolic core can be and still be useful to a
mathematician at the REPL or in a notebook. Its pieces are expressions
over exact numbers, a canonical form, differentiation, substitution,
evaluation, series, expansion and factoring, and printing as text and
as LaTeX. It also says, as plainly, what it does not do.

Issue: [#469](https://github.com/poolpOrg/deox/issues/469).

It builds on docs/polynomials.md
([#554](https://github.com/poolpOrg/deox/issues/554)) for expansion,
gcds and factoring, on docs/rational-complex.md for exact numbers, and
on docs/repl.md ([#82](https://github.com/poolpOrg/deox/issues/82)) for
the REPL and the Jupyter kernel.

## Why

The site says it outright (htdocs/for-you.html and
htdocs/personas.html, the maths sections): deox has no computer
algebra or symbolic maths. A mathematician who wants the derivative of
`x**2 * sin(x)`, the Taylor series of `exp(x) * cos(x)` to order 6, or
`(x + y)**5` expanded, opens SymPy. Every numeric library in std
answers in numbers, and none answers in formulas.

A full computer algebra system (Mathematica, Maple, SymPy as a whole)
is decades of work, and the hard parts are integration, equation
solving, limits and simplification heuristics. The core underneath
them is small and well understood: expression trees in a canonical
form, the rules of calculus, and polynomial algorithms. GiNaC and
SymEngine are each that core, in C++, and are used for real work. This
sketch is that core in deox.

## How others do it

- **SymPy.** Every expression is an immutable `Basic` tree, `Add`,
  `Mul`, `Pow`, `Symbol`, numbers and function applications, built in
  a canonical form by "automatic evaluation" at construction:
  `x + x` is `2*x`, `x*x` is `x**2`, `sqrt(8)` is `2*sqrt(2)`, and
  `(x + 1)**2` stays as written until `expand`. Assumptions on symbols
  (`positive=True`) unlock more rules. `simplify` is a set of
  heuristics tried in turn. It is the reference the tests compare
  with, so this sketch follows its automatic evaluation where the two
  have the same nodes.
- **SymEngine.** SymPy's core rewritten in C++ with the same canonical
  rules, reference-counted nodes and hashing, and ten to a hundred times
  faster. It has no `simplify` and no assumptions.
- **GiNaC.** A C++ library, "GiNaC is Not a CAS": expressions `ex`,
  reference-counted and canonical at construction, polynomial
  arithmetic, differentiation, series and LaTeX printing, embedded in
  C++ programs rather than run as a system. The closest model of
  scope.
- **Mathematica, Maple, Maxima.** Systems built on term rewriting and
  large rule bases, with integration, solving and simplification.
  Out of reach, and not the model.
- **Julia (Symbolics.jl).** Expressions over SymbolicUtils' term
  rewriting, polynomial forms through a separate package, and
  differentiation and code generation for numeric solvers.

What carries over: immutable shared trees in a canonical form built at
construction (SymPy, SymEngine, GiNaC agree on this); `simplify`
promising little, and `expand`, `factor` and `cancel` as explicit
operations that promise exactly what they say. What does not:
assumptions, rule bases, and pattern matching.

## The design

One package, `std/math/sym`, in deox, over `rational.Rational` and
#554's polynomials. No compiler change is foreseen.

### The expression type

```
pub struct Expr {
    h: u64            // the tree's hash, compared first by ==
    node: Node
}

enum Node {
    Num(Rational)                  // an exact rational
    Sym(string)                    // a symbol, by name
    Const(Constant)                // pi, e, i
    Add(List[Expr])                // two or more terms, canonical order
    Mul(List[Expr])                // two or more factors, canonical order
    Pow(List[Expr])                // [base, exponent]
    Fn(Func, List[Expr])           // an elementary function and [argument]
}
```

An expression is a value, as a `Rational` is, whose tree recurses
only through lists, the recursive value types of SPEC §11.7. Once
#608 puts a recursive field in a counted buffer (its step 9), a copy
is a count increment and subexpressions are shared. Until then a copy
copies the tree; step 2's *Done* paragraph records the cost. `Func` is `exp`, `log`, `sin`, `cos`, `tan`, `asin`,
`acos`, `atan`, `sinh`, `cosh`, `tanh`, and their inverses; `sqrt(x)`
is `Pow(x, 1/2)`, as in SymPy. `Constant` is `pi`, `e`, to which
`exp(1)` evaluates as SymPy's `E` does, and `i`, the imaginary unit,
with `i**2 == -1`. Numbers are
exact; a float in an expression is an open question.

Each node caches its hash, so `==` and `hash()` compare the hashes
first, then the trees. Structural equality on canonical forms is the
equality: `x + y == y + x`, and `(x + 1)**2 == x**2 + 2*x + 1` is false,
as in SymPy, since one is expanded and the other is not.

### The canonical form

Built by the constructors, so no expression exists in another form:

- **Sums** are flattened, their numbers added, and like terms collected
  by their coefficients: `2*x + 3*x` is `5*x`, a term of zero vanishes,
  and a sum of one term is that term.
- **Products** are flattened, their numbers multiplied, and the powers
  of one base collected: `x * x**2` is `x**3`, `x * x**-1` is `1`. A
  numeric coefficient is distributed over a sum, `2*(x + y)` is
  `2*x + 2*y`, as SymPy does; a product of sums is not expanded.
- **Powers**: `x**0` is 1, `x**1` is `x`, `(x**a)**n` is `x**(a*n)` for
  an integer `n`, and `(x*y)**n` is `x**n * y**n` for an integer `n`.
  A rational to a rational power is evaluated where exact, and
  otherwise its perfect powers are taken out: `8**(1/2)` is
  `2*2**(1/2)`, `4**(1/2)` is 2. `(x**2)**(1/2)` stays, as it is not
  `x` for a negative or complex `x`. `i**n` reduces modulo 4.
- **Functions** at exact special values evaluate: `sin(0)`, `sin(pi)`,
  `cos(pi/3)`, `exp(0)`, `log(1)`, `exp(log(x))` (which is `x`
  everywhere), and the parity rules `sin(-x) == -sin(x)`,
  `cos(-x) == cos(x)`. `log(exp(x))` stays, as it is not `x` for
  complex `x`.
- **Order.** The terms of a sum and the factors of a product are
  sorted by one total order on expressions (SymPy's `sort_key` in
  spirit: numbers, then symbols by name, then powers, products, sums
  and functions, each compared by its parts), so two canonical forms
  of one value are the same tree.

Every symbol is complex, with no assumptions, so a rule enters the
canonical form only when it holds for every complex value. This is
SymPy's automatic evaluation for the nodes above, and the tests hold
it to SymPy's (step 2). Where they differ, that step's *Done* paragraph
lists each case.

### What simplification promises

That two expressions which are equal as rational functions of their
symbols and their other atoms (`sin(x)`, `exp(y)`, `2**(1/2)`) become
equal, `==`, after `cancel(expand(a - b))` is zero. Nothing more.
Whether an expression with functions is zero is undecidable in general
(Richardson's theorem), and `sin(x)**2 + cos(x)**2` is not 1 in the
canonical form. The explicit operations, each promising what it says:

- `expand(e)`: products and integer powers of sums multiplied out, and
  `exp(a + b)` left alone (an open question).
- `factor(e)`: a rational function's numerator and denominator
  factored into irreducibles over the rationals. In one symbol that
  is #554's `factor`; in several, `math/poly`'s `mfactor`
  (docs/factoring.md), so `x**2*y**2 - 1` gives `(x*y - 1)*(x*y +
  1)`. A factor is signed so that its leading term in graded reverse
  lexicographic order is positive, which can differ from SymPy's sign
  for a factor in three symbols or more.
- `cancel(e)`: a rational function as `p/q`, both expanded, with
  their gcd divided out and `q`'s leading coefficient 1.
- `together(e)`: one fraction over a common denominator, not
  cancelled.
- `collect(e, x)`: a sum grouped by the powers of `x`.
- `simplify(e)`: `cancel`, then `factor` if it is shorter, by the
  count of nodes, which is SymPy's measure. It applies no
  trigonometric identity, so it promises no more than `cancel` does.

These go through polynomials. A univariate polynomial is #554's
`Poly[Rational]`. An expression in several symbols has as many
variables as it has symbols, a number known only when the program runs,
and `Poly[Poly[T]]` fixes it in the type. So this sketch adds
`poly.MPoly`, a sparse multivariate polynomial over `Rational`: a map
from exponent vectors to coefficients, terms in graded reverse
lexicographic order. Its gcd works by recursion on the first variable,
with primitive parts and subresultants. It is built in step 3 as part
of std/math/poly, which settles #554's open question about a sparse
multivariate type.

### Building, parsing and printing

- `sym.symbol("x")`, `sym.symbols("x y z") -> List[Expr]`, `sym.num(r:
  Rational)`, `sym.pi()`, `sym.e()`, `sym.i()`, and `sym.sin(e)` and
  the other functions.
- Operators in the shapes of SPEC §3.1: `+`, `-`, `*`, `/`, unary `-`,
  and `**` through `pow(n: u64)`, which is the shape SPEC §4.3 gives
  `**` on a user type. A symbolic or rational exponent is
  `sym.pow(base, exp)`, and `sym.sqrt(x)` is `pow(x, 1/2)`.
  `Expr.from_literal(lit: literal.Rational)`, so `x**2 + 1/3*x - 2`
  reads as written and `1/3` is a third exactly.
- `Expr` is a `ring` and a `field` to the bound, by `zero()`, `one()`
  and `div`. Its `/` is exact, as a symbolic quotient always is, so
  #556's `exact.Matrix[Expr]` gives symbolic determinants and
  inverses through Bareiss and Gauss–Jordan, and `Poly[Expr]` is
  well-defined. `/` by zero panics; `checked_div` returns `None`.
- `sym.parse(s: string) -> Result[Expr, Error]` reads deox's
  expression syntax: `**`, `*`, `/`, `+`, `-`, parentheses, names,
  calls of the functions above, and decimal numbers read exactly
  (`0.1` is `1/10`, as a deox literal is). `Error` gives the byte
  offset and what was expected.
- `format()` writes the same syntax back, `x**2 + 2*x*y + y**2`, so
  `parse(e.format()) == e` holds for every expression. That property is
  tested. In a sum, terms are printed by degree, highest first, then
  by name, which is SymPy's default printing order for polynomials.
- `latex()` writes LaTeX in SymPy's `latex()` style: `x^{2}`,
  `\frac{1}{3}`, `\sin{\left(x \right)}`, `\sqrt{2}`, `\pi`, `i` as
  `i`.

### Calculus and evaluation

- `diff(e, x: Expr, n: u32 = 1)`: the derivative by the rules for each
  node, the chain rule for functions, `d/dx x**y` by the general power
  rule, and the result canonical. `x` must be a symbol.
- `subs(e, m: Map[string, Expr])`: every symbol named in `m` replaced at
  once, then the result made canonical again. Substitution is
  structural, on symbols only. SymPy's `subs` also replaces
  subexpressions algebraically (`(x*y).subs(x*y, z)`), and that
  rewriting is left out.
- `eval_exact(e) -> Option[Rational]`: the value of an expression of
  numbers only, without functions or irrational powers, else `None`.
- `eval_f64(e, env: Map[string, float]) -> Result[float, Error]` and
  `eval_c64` over `Complex[float]`, the functions by std/math and
  std/math/complex. `lambdify(e, vars)` returns a closure for a hot
  loop, evaluating a tree flattened once into a stack program.
- `series(e, x, at: Expr, n: u32) -> Series`: the Taylor or Laurent
  expansion about `at` to order `n`, by arithmetic on truncated power
  series, composing the known series of each function rather than
  differentiating `n` times, whose expressions grow. `Series` holds the
  polynomial part and the order, and is written `1 + x + x**2/2 +
  O(x**3)`. Puiseux series (fractional powers) and expansions of `log`
  at 0 are out, and are refused with that said.

### The REPL and Jupyter

At the REPL an `Expr` is shown by its `format()`, as any value with a
text is (docs/repl.md):

```
deox> import "math/sym"
deox> let x = sym.symbol("x")
deox> sym.diff(x**2 * sym.sin(x), x)
sym.Expr = x**2*cos(x) + 2*x*sin(x)
```

In a notebook, `Expr` has `mime_bundle()` returning `text/latex` as
`$$...$$` beside the text, which Jupyter renders with MathJax, as a
`std/plot` chart shows as its SVG through the same method. `Series`
does the same. Nothing in the REPL or the kernel changes.

### Out of scope

- Integration, equation solving, limits and sums.
- Assumptions on symbols (real, positive, integer), and so the rules
  they unlock: `sqrt(x**2) == x` for a positive `x`.
- `simplify` beyond `cancel` and `factor`: trigonometric, power and
  logarithm heuristics.
- Pattern matching and rewriting rules, and SymPy's algebraic `subs`.
- Floats in expressions, and evaluation to more digits than `float`.
- Matrices of expressions beyond what `exact.Matrix[Expr]` gives.

Each is an extension that could build on this core.

## Errors

```
sym: diff needs a symbol to differentiate by, not 2*x
sym: division by zero; use checked_div to get None instead
sym: not an expression at byte 4: expected a name, a number or (
sym: eval_f64 needs a value for y
sym: series of log(x) about 0 needs a Puiseux series, which is not built
```

## Alternatives not taken

- **Binding SymEngine or GiNaC.** C++ libraries through an FFI that
  speaks C, with their own builds on every target, and GiNaC is GPL.
  std's numbers are deox, and this would be the one that is not.
- **Unevaluated trees, simplified on demand,** as Mathematica holds
  `HoldForm`. Equality would depend on when `simplify` ran; with a
  canonical form at construction it never does.
- **A term-rewriting engine** with rules as data (SymbolicUtils,
  Mathematica). The rules this core needs are few and fixed, and as
  code they are checked by the compiler; a rule engine is the next
  layer, if integration or simplification is taken on.
- **Expressions as a generic `Expr[T]`** over any ring of numbers.
  Exactness over `Rational` is the point; a float or modular
  coefficient type changes what the canonical form can promise.

## How it would be built

Each step stands alone, with its own test, under both backends.
Reference data comes from SymPy, pinned by a checked-in script that
prints its version, in a scratchpad venv.

1. **The sketch:** this document.

   *Done.* This page.

2. **Expressions.** std/math/sym with `Expr`, the canonical form, the
   constructors and operators, `from_literal`, `parse`, `format` and
   `latex`. Test: `scripts/sym_vectors.py` builds expressions from a
   grammar with SymPy's automatic evaluation and writes the input text
   and SymPy's `str` and `latex` of each. The test parses the input
   with `sym.parse`, and holds the canonical form to `parse` of
   SymPy's `str`, which is order-blind. It also holds `parse(format(e))
   == e` over all of them, and `latex` to SymPy's on the cases where
   the term order agrees.

   *Done.* std/math/sym holds `Expr` and these:
   - the constructors `symbol`, `symbols`, `number`, `integer`, `pi`,
     `e`, `i`, `pow`, `sqrt`, `apply` and one function per `Func`;
   - the operators, with `checked_div`, and `zero`, `one` and
     `from_literal`, so `Expr` is a field to the bound;
   - `parse`, `format`, `latex` and `hash`.

   `scripts/sym_vectors.py` draws 3,000 expressions from its grammar,
   and all 3,000 agree with SymPy 1.14.0 on every count:
   - the canonical form of the input is that of SymPy's `str`;
   - `format` writes SymPy's `str` exactly, the term order included;
   - `latex` writes SymPy's `latex` exactly;
   - `format` reads back as the same expression.

   So the test holds all four on every case, not only where the term
   order agrees. sym_test.dx holds the rules the grammar keeps out
   (powers of rationals, i, logarithms of negatives, compositions of a
   function with its inverse) to SymPy's `str` of each.

   It differs from this page in these places:
   - **The tree recurses through lists,** not a `ref Node`. That is
     #608's model, and nothing here changes when its step 9 lands.
     Until then a copy copies the tree. Measured with `deox test -bench`
     on x86-64 (bench_test.dx), on an expression of 890 nodes:
     - copying it takes 36 µs;
     - adding a symbol to it takes 0.36 ms, most of which is collecting
       and ordering its 100 terms again;
     - building it takes 1.8 ms.
   - **Powers of one base are collected as SymPy collects them:** when
     their exponents share a term. So `x*x**2` is `x**3`, `exp(x)*exp(2*x)`
     is `exp(3*x)`, and `x*x**y` stays. Powers of positive rationals
     to one exponent multiply: `2**x*3**x` is `6**x` and
     `sqrt(2)*sqrt(3)` is `sqrt(6)`. A positive coefficient leaves a
     product under a fractional power: `sqrt(2*x)` is
     `sqrt(2)*sqrt(x)`.
   - **More of SymPy's evaluation is in:**
     - `exp(c*log(x))` is `x**c`;
     - `log(exp(r))` is `r` for a rational `r`;
     - `log(1/n)` is `-log(n)`, and `log(-n)` is `log(n) + I*pi`;
     - the inverse functions take their special values;
     - `sin(acos(x))` and the other compositions of a trigonometric
       function with an inverse take their algebraic forms.
   - **Left out:**
     - `sin` and `cos` of `q*pi` for denominators other than 1, 2, 3,
       4 and 6, which SymPy writes with nested radicals;
     - multiples of `pi` peeled out of a sum, `cos(x + pi)` being
       `-cos(x)`;
     - `i` inside a function, `cos(I*x)` being `cosh(x)`;
     - a quotient by a Gaussian rational made real, `1/(2 + I)` being
       `(2 - I)/5`.

     Each stays as it is. `tan` at an odd multiple of `pi/2` and
     `log(0)`, SymPy's `zoo`, panic. A root of an integer has its
     perfect powers taken out by trial division up to 2^20, and what
     remains is taken as prime.
   - **The constants are written `pi`, `E` and `I`,** SymPy's names,
     and `symbol` refuses those names and the functions'.
   - **`parse` reads a product as one product, as SymPy prints it.**
     So `x/(2*(x + y))` is x times 1/2 times 1/(x + y), which is the
     product SymPy prints that way, and `parse(format(e)) == e`
     holds. Written as code, the operators apply one at a time, as
     sympify's do, and `x/(2*(x + y))` divides by `2*x + 2*y`. The
     grammar writes `(a)*((b)**-1)` and `(-1)*(a)` for its quotients
     and negations, which read the same either way.
   - **A number's hash comes from its limbs,** not its text, because a
     literal's conversion runs in the compiler, whose evaluator does
     not compare `bigint.Int` yet.
3. **Calculus and substitution.** `diff`, `subs`, `eval_exact`,
   `eval_f64`, `eval_c64`, `lambdify`, `series`, and `expand`,
   `factor`, `cancel`, `together`, `collect` and `simplify` through
   `Poly` and the new `poly.MPoly`. It waits for #554 step 4 for
   `factor`. Test: the same vectors with SymPy's `diff`, `subs`,
   `series`, `expand`, `factor`, `cancel` and `together` of each,
   compared as in step 2; `eval_f64` within 4 ulps of SymPy's `evalf`
   at drawn points; and the promise of "What simplification promises",
   checked by `cancel(expand(a - b))` being zero over pairs that SymPy
   says are equal as rational functions.

   *Done,* in three parts. The first: `diff`, `diff_n`, `subs`,
   `subs1`, `has`, `eval_exact`, `eval_f64`, `eval_c64` and
   `lambdify`. The second: `series`. The third: `expand`, `cancel`,
   `together`, `factor`, `collect` and `simplify`, with `poly.MPoly`.
   `scripts/sym_calculus_vectors.py` draws 2,000 expressions from step
   2's grammar, and on every one:
   - `diff` by x is SymPy's, form and text;
   - a second or third derivative is SymPy's `e.diff(x)` taken that
     many times;
   - `subs` of {x: y + 1, y: 2*x} is SymPy's `xreplace`;
   - the expression and its derivative are evaluated at x = 3/4,
     y = -5/4, z = 5/2.

   Of the 4,000 values:
   - **3,661 are real in float.** Each is within its own first-order
     rounding-error bound of SymPy's 30-digit value: the bound carries
     every operand's error through each operation, in the order
     `eval_f64` computes, as the test computes it. 3,638 are within 4
     ulps. The rest lose digits to cancellation, as any evaluation in
     float in that order does.
   - **333 are complex.** `eval_c64` gives them to 1e-12.
   - **6 are real through a complex value,** `acos(3/2)**2` for one.
     `eval_f64` gives NaN for them, and `eval_c64` the value.
   - **`lambdify`** gives `eval_f64`'s value bit for bit.

   It differs from this page in four places:
   - **`diff_n(e, x, n)` is n first derivatives.** That is
     SymPy's `e.diff(x).diff(x)...`, the same function as SymPy's
     `diff(e, x, n)`, but not its form. For n above 1, SymPy's applies
     `factor_terms(signsimp(...))` to the result. It also applies it to
     each factor of a product that it differentiates more than once,
     even with `simplify=False`. That comes with this step's
     `factor_terms`, among the rational-function operations.
   - **Each derivative is formed as SymPy forms it.** A product's
     derivative has each term as one product of all the factors, the
     product rule of `Mul._eval_derivative_n_times`, so
     `-(x - 1)*asinh(2*x)` keeps its sum where multiplying left to
     right would distribute the -1. A power's derivative is
     `self*(dexp*log(base) + dbase*exp/base)`, multiplied in that
     order, and each function's derivative is its `fdiff`.
   - **`eval_c64` takes SymPy's side of a branch cut** along the real
     axis: `asin`, `acos` and `atanh` of a real number above 1 from
     below, `asin(2)` being `pi/2 - 1.3169...*I`, where C's complex
     functions take it from above.
   - **`subs` is SymPy's `xreplace`:** every symbol of the map replaced
     at once, and each node with a replaced part formed again. Its
     `subs`, which also matches subexpressions algebraically, is out,
     as this page says.

   `series(e, x, at, n)` is the second part. It computes by truncated
   power series whose coefficients are expressions:
   - a sum, a product, a quotient (by the reciprocal's recurrence) and
     an integer power by their arithmetic;
   - a function, or a constant power, of a series by that function's
     Taylor coefficients at the series' constant term, computed with
     `diff`, composed with the rest;
   - a power with x in its exponent as `exp(e*log(b))`.

   Divisions by series that vanish at the point lose precision. The
   computation then runs again with as many more terms as were lost,
   so the result always reaches order n.
   `scripts/sym_series_vectors.py` draws 600 series to order 4 from
   step 2's grammar: 421 about 0 and 179 about 1, 43 of them Laurent
   series with negative powers. Each has SymPy's order and, at each
   power below it, a coefficient whose value at y = -5/4, z = 5/2 is
   SymPy's to 1e-9. The values are compared, not the texts, because
   two systems write a coefficient in y and z differently.

   It differs from this page in four places:
   - **`n` is an `int` and `Series` keeps its parts:** `coeff(k)`,
     `low()`, `order()` and `polynomial()`.
   - **A fractional power of a series that vanishes** is the zero
     series to order floor(v*e) when that reaches n, as SymPy's
     `O(x**4)` for `x**(9/2)`. Below n it is the Puiseux series this
     page leaves out, and an error. A power of x to a symbolic
     exponent, `x**y` at 0, is one too. SymPy expands it under
     assumptions on y that an unassumed complex y does not meet.
   - **A function of a series with a pole,** `exp(1/x)` at 0, is an
     error: it has no Laurent expansion.
   - **The text keeps each term a power of `x - at`:** `1/x` about 1
     is `1 - (x - 1) + (x - 1)**2 + O((x - 1)**3, (x, 1))`, where
     SymPy writes `2 + (x - 1)**2 - x`. About 0, and where SymPy
     writes its terms by powers too, the texts are the same.

   The third part, the rational-function operations:
   - **`expand` is SymPy's exactly.** It follows `_expand_hint`,
     `Pow._eval_expand_multinomial` and `Mul._eval_expand_mul`, so on
     2,000 drawn expressions the form and the text are SymPy's
     `expand` with its `mul` and `multinomial` hints. `exp(a + b)`,
     `(x*y)**z` and `log(x*y)` are left alone, as this page chose.
   - **The other operations go through `poly.MPoly`:** sparse
     polynomials in several variables over the rationals, in graded
     reverse lexicographic order. They are std/math/poly's, and settle
     docs/polynomials.md's question about a multivariate type. The gcd
     works by recursion on the variables, with contents and primitive
     remainder sequences. On 300 drawn pairs with a common factor it is
     SymPy's gcd, up to a rational factor.
   - **An expression becomes a quotient of two MPolys** in its
     generators: its symbols and the other atoms it is rational in,
     each power split as SymPy's `decompose_power` splits it, so
     `exp(2*x)` is `exp(x)**2`. The generators are sorted by the sort
     key, as SymPy sorts them. They are independent of one another:
     `sqrt(2)**2 == 2` and `i**2 == -1` are known to the canonical form,
     not to the polynomials.
   - **The normal forms are this package's own,** as this page
     describes them. They take SymPy's conventions where those cost
     nothing.
     - `cancel` gives p/q with their gcd divided out, integer
       coefficients with no common factor, and q's leading coefficient
       positive. That is SymPy's (2*x + 2)/(4*x) = (x + 1)/(2*x), not
       the monic q this page first said.
     - `together` uses the lcm of the denominators.
     - `factor` in one symbol is poly's factoring, written as SymPy's
       factor writes it: a rational coefficient beside a single sum
       keeps the sum, `2*(x + 1)`, as SymPy's `_keep_coeff` does, a
       form the canonical constructors would distribute. In several
       generators, `factor` takes out the content and the square-free
       part.
     - `collect` groups the terms by their powers of x without
       expanding first, and `simplify` is `cancel`, or its `factor`
       when that has fewer nodes.

   `scripts/sym_rational_vectors.py` draws 800 expressions. On every
   one:
   - each of the five operations keeps the value at a complex point;
   - `cancel`'s p and q have no common factor;
   - `cancel` and `together` are idempotent;
   - this page's promise holds: `cancel(expand(e - b))` is zero for
     each of SymPy's `cancel`, `together`, `factor` and `collect`
     results b in the same generators. 28 of SymPy's 3,200 results
     rewrite an atom instead (`exp(y - z)` as `exp(y)*exp(-z)`,
     `log(-2*x)` as `log(-x) + log(2)`), and fall outside it.

   The texts that are SymPy's, of the 800:

   | Operation | SymPy's text |
   |---|---|
   | `cancel` | 785 |
   | `together` | 605, since sym's denominators are expanded and SymPy's often factored |
   | `factor` | 681 |
   | `collect` | 797 |

   On 300 drawn rational functions in x alone, `factor` is SymPy's in
   form and text.

   `Series` also has `latex`, SymPy's, and step 4's `mime_bundle` over
   it, so a series shows in a notebook as an expression does.

4. **Notebook.** `mime_bundle` on `Expr` and `Series`, with `text/latex`.
   Test: `TestJupyter`'s client runs a cell that differentiates, and
   its `execute_result` holds the LaTeX beside the text; the REPL test
   shows the text.

   *Done* for `Expr`. Nothing changed in the REPL or the kernel:
   `Expr` has `mime_bundle()`, a map with one entry, `text/latex`, its
   `latex()` between `$$`. The REPL and the kernel already call that
   method on a shown value, as they do for a `std/plot` chart, so `deox
   repl -json` carries the LaTeX as `"data"` beside the text, and the
   kernel's `execute_result` holds it beside `text/plain`. `Series`
   gets the same method with step 3, which brings it.

   The tests:
   - `a_notebook_shows_latex` in std/math/sym checks the bundle.
   - `TestJSONSymbolic` in internal/repl shows a `let` of a symbol and
     the expression x * x + sin(x), each with its `text/latex`.
   - editors/jupyter/test_client.py runs a cell through
     `jupyter_client` whose `execute_result` is
     `$$x^{2} + \sin{\left(x \right)}$$` beside
     `sym.Expr = x**2 + sin(x)`. That runs in CI's driver job, under
     `TestJupyter`.
5. **The site.** The maths sections of htdocs/for-you.html and
   htdocs/personas.html: "Not yet: a computer algebra system or
   symbolic maths" becomes what is in, and what is still out.

   *Done.* personas.html has two claims, `#maths-symbolic-expressions`
   and `#maths-derivatives-series-rational`, the second with
   htdocs/snippets/symbolic.dx, and its "Not yet" line names what is
   still out: integration, equation solving and limits, assumptions,
   trigonometric simplification and full factoring in several
   variables. for-you.html's mathematician links to both.

## Open questions

- **Floats in expressions.** SymPy has `Float` nodes of any precision.
  A `float` node would make the canonical form depend on rounding:
  `0.1 + 0.2` and `0.3`. Leaving floats out keeps `==` exact; `eval_f64`
  is where floats enter.
- **`exp(a + b)` and `log(a*b)`.** Expanding them is right for `exp`
  and wrong for `log` over the complex numbers. Should `expand` take
  flags as SymPy's does (`power_exp`, `log`), or have separate
  functions?
- **Assumptions.** The smallest useful set (real, positive, integer
  on symbols) unlocks `sqrt(x**2) == x` and `log(exp(x)) == x`. It also
  means every rule asks a question, which is most of SymPy's
  complexity.
- **Arbitrary precision evaluation.** `evalf(50)` as SymPy's needs a
  multiprecision float, which std does not have; `decimal.Decimal`
  covers `+ - * /` and none of the functions.
- **Speed.** SymEngine is ten to a hundred times faster than SymPy, by
  hashing, sharing and no interpretation overhead. Whether deox's
  `ref` trees reach SymEngine's speed, and whether hash-consing (one
  node per distinct subtree) pays, is step 2's measurement.
