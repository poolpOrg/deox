# Special functions, distributions and statistics: a design sketch

Status: built. Steps 1 to 5 of "How it would be built" are
done: `std/math/special` has the functions of the table below, each
measured against mpmath, with its largest error in the table under
"Accuracy", and `std/stats` has the ten distributions, measured
against mpmath and SciPy, and the statistics, measured against NumPy
and mpmath. Each step's *Done* paragraph says how it is tested. It is
written to find out what deox needs so that a physicist, an
engineer or a data scientist can evaluate a gamma function or a Bessel
function, ask a distribution for its quantile or draw from it, and
summarise a column of measurements, in the language and with an
accuracy that is written down and tested.

Issue: [#559](https://github.com/poolpOrg/deox/issues/559).

## Why

std/math has what C's `<math.h>` has, and nothing past it: no gamma
function, no error function, no Bessel functions. std/math/random draws
uniform and normal numbers, and nothing else. std/tensor has a sum and
a mean, and std/frame aggregates a column into a count, a sum, a mean,
a minimum or a maximum. There is no variance and no quantile.

That is where the work of the personas on the site starts:

- A physicist needs the Bessel functions for a drum or a waveguide,
  the gamma and error functions in any normalisation, and the
  incomplete gamma function in a partition function.
- An engineer needs a confidence interval, which is a quantile of
  Student's t, and the false alarm rate of a detector, which is the
  tail of a chi-squared.
- A data scientist needs the variance and the quantiles of a column,
  the correlation of two, a histogram, and samples from a gamma or a
  Poisson to simulate.

Each of these is a call in SciPy. In deox today, each is a translation
from Numerical Recipes, done again by every program and tested by none.

## How others do it

- **SciPy.** `scipy.special` is a few hundred functions, most of them
  from Cephes (Moshier's C library, 1984 to 2000), AMOS (the Bessel
  functions of complex argument) and Boost.Math, behind a ufunc for
  each. `scipy.stats` has a hundred continuous distributions and a
  dozen discrete ones, each an object frozen with its parameters, with
  `pdf`, `cdf`, `sf`, `ppf` (the quantile), `isf`, `rvs` (samples),
  `mean` and `var`, all derived from a few that each distribution
  defines. Statistics are NumPy's: `mean`, `var(ddof=...)`,
  `quantile(method=...)`, `corrcoef`, `histogram`.
- **Boost.Math** (C++): special functions with a documented peak error
  in ulps for each, measured against high-precision values and
  published in tables per platform. Distributions are classes, and
  the free functions `pdf(d, x)`, `cdf(d, x)` and `quantile(d, p)`
  take them. Its errors are policies: a domain error throws, returns a
  NaN, or calls the user's handler.
- **Julia.** SpecialFunctions.jl wraps openlibm, AMOS and Cephes
  translations. Distributions.jl has a type per distribution, with
  `pdf(d, x)`, `cdf(d, x)`, `quantile(d, p)` and `rand(rng, d, n)`.
  Statistics is in the standard library: `mean`, `var`, `quantile`,
  `cor`. The parameters are checked when the distribution is made.
- **Rust.** `statrs` has distributions as structs whose constructors
  return a `Result`, with traits `Continuous` (`pdf`) and
  `ContinuousCDF` (`cdf`, `inverse_cdf`). Sampling goes through
  `rand_distr`'s `Distribution::sample(&mut rng)`.
- **Go.** `gonum/mathext` has the special functions, and
  `gonum/stat/distuv` the distributions, as structs with exported
  fields, an optional `Src` for sampling, and `Prob`, `CDF`,
  `Quantile` and `Rand`. `gonum/stat` has `Mean`, `Variance`,
  `Quantile` and `Correlation` over slices with optional weights.

What deox takes from them:

- **From Boost,** an accuracy written down per function, in ulps,
  against high-precision values, and kept by a test.
- **From Julia and statrs,** a distribution that is a value whose
  parameters are checked when it is made, with methods. SciPy's
  frozen objects are the same idea.
- **From Cephes,** most of the algorithms. They are in the public
  domain, documented, and what SciPy's results come from, so a result
  can be compared with Python's.
- **From NumPy,** the conventions of the statistics: `ddof`, the
  methods of a quantile, and what `histogram` returns.

Boost's error policies are left out (below, "Errors").

## Where it lives

Two packages:

- **`std/math/special`,** imported as `import "math/special"`: the
  functions. It imports `std/math` and nothing else, and builds for
  every target, `none` included.
- **`std/stats`,** imported as `import "stats"`: the distributions and
  the statistics. It imports `std/math`, `std/math/special`,
  `std/math/random` and `std/tensor`, and builds for every target.
  std/frame imports it for the aggregates of a column (below), and it
  knows nothing of frames.

The distributions and the statistics are one package because the
statistics need the distributions: a confidence interval for a mean is
a quantile of Student's t. NumPy and SciPy split them along their
history, not along a line a reader finds. `stats` is top level, beside
`tensor` and `frame`, the packages a data scientist imports.

## The special functions

```
import "math/special"

let g = special.gamma(4.5)              // 11.631728396567448, to the nearest double
let l = special.lgamma(1000.0)          // 5905.220423209181
let e = special.erfc(6.0)               // 2.1519736712498913e-17
let j = special.bessel_j(2, 3.7)        // J₂(3.7)
let p = special.gamma_p(2.5, 1.0)       // the regularised lower incomplete gamma
```

The functions, each over `float`, with what they follow:

| function | what it is |
|---|---|
| `gamma(x)`, `lgamma(x)`, `lgamma_sign(x)` | Γ(x); log\|Γ(x)\|; and its sign, as C's `lgamma` sets `signgam` |
| `digamma(x)` | ψ(x) = Γ′(x)/Γ(x) |
| `beta(a, b)`, `lbeta(a, b)` | B(a, b) and log B(a, b) |
| `erf(x)`, `erfc(x)` | the error function and its complement, without cancellation in the tail |
| `erfinv(y)`, `erfcinv(y)` | their inverses |
| `bessel_j(n, x)`, `bessel_y(n, x)` | Bessel functions of the first and second kind, of integer order n |
| `bessel_i(n, x)`, `bessel_k(n, x)` | modified Bessel functions of integer order, and `bessel_i_scaled`, `bessel_k_scaled` (times e^−x and e^x) that do not overflow |
| `gamma_p(a, x)`, `gamma_q(a, x)` | the regularised incomplete gamma functions, P and Q = 1 − P |
| `gamma_p_inv(a, p)`, `gamma_q_inv(a, q)` | their inverses in x |
| `gamma_p_derivative(a, x)` | ∂P/∂x = x^(a−1)·e^(−x)/Γ(a), the gamma distribution's density (step 3) |
| `beta_inc(a, b, x)`, `beta_inc_c(a, b, x)`, `beta_inc_inv(a, b, p)` | the regularised incomplete beta function I_x(a, b), 1 − I_x(a, b) computed as itself, and the inverse |
| `beta_inc_derivative(a, b, x)` | ∂I_x/∂x = x^(a−1)·(1 − x)^(b−1)/B(a, b), the beta distribution's density (step 3) |

- **The approximations follow Cephes's splits, with expansions of
  their own.** Each smooth part is a Chebyshev expansion that
  scripts/special_coeffs.py fits to mpmath's values at 50 digits
  (std/math/special/coeffs.dx). The part is a function made smooth on
  its interval, as Cephes makes it:
  - log Γ divided by (x − 1)(x − 2);
  - ψ divided by (x − x₀);
  - J0 and J1 divided by their first zero, which is held as two
    doubles;
  - Y0, Y1, K0 and K1 with their logarithm taken out;
  - x·e^(x²)·erfc(x);
  - past 5, the amplitudes of Hankel's form for J and Y;
  - e^(∓x)·√x times I and K.

  The rest is classical:
  - the series of I;
  - recurrences for the higher orders: Miller's backward recurrence
    for J and I;
  - Legendre's continued fractions for Q and for I_x, by Lentz's
    method;
  - Halley's iterations for the inverses, kept in a bracket.
- **Built on `math.exp`, `math.log` and `math.pow`.** These are the
  target C library's (SPEC §4.3: "one call has one result on a
  target"), so a special function has one result on a target, under
  either backend and at any optimisation level, and may differ in its
  last bit between two targets, as `math.sin` does. Bit-identical
  results everywhere would need std's own `exp` and `log`. That is an
  open question (below).
- **`f32`** would be the `f64` function rounded once, through
  `[T: floating]` forms, as std/math/complex's cmath does. Step 2 built
  `f64` only (its *Done* paragraph).
- **Integer orders only** for the Bessel functions. A real order ν is
  AMOS's work, a recurrence on top of a uniform asymptotic expansion,
  and waits for a user who needs it (below).

### Accuracy

Each function's promise is its largest error in ulps over a domain
that is written down, measured against mpmath at 50 digits at many
points: a grid, random points spread on a logarithmic scale, and the
hard ones (the poles of Γ, the zeros of the Bessel functions, the
transition region of the incomplete gamma, where a ≈ x). Step 2
records each measured maximum in this page, and its test fails if a
change makes it worse.

The promise is relative where the function's value is well
conditioned in its argument. Near a zero of J or Y, or of ψ, a
relative error is not what any algorithm can bound: an error of an
ulp in x moves the value by more than its own size. There the promise
is absolute, in ulps of the function's scale, and the table says so.
This is how Boost publishes its errors, and why its tables have two
columns.

Three kinds of error are measured, each in ulps against mpmath's value
rounded to the nearest double:

- **Relative**, the default: |got − want| in ulps of the value.
- **Absolute near zeros**: in ulps of 1 for log Γ and ψ, and of the
  envelope √(2/(πx)) for J and Y past their order, where they
  oscillate. Elsewhere it is relative.
- **Per unit of |log v|** for B and the incomplete functions and their
  inverses. Each of these is e^E for a sum E of logarithms, and E's
  own rounding is |E|·ε. A function of value v is then within the
  bound times max(1, |ln v|) ulps. A tail value of 1e−100 can be off
  by 230 times the bound, as Boost's can.

Step 2 measured on 4,946 points (testdata/special.txt, made by
scripts/special_vectors.py with mpmath 1.3.0), on x86-64 with glibc:

| function | domain measured | kind | largest error | bound |
|---|---|---|---:|---:|
| `gamma` | [−170, 171.6], with the poles' neighbourhoods | relative | 3 | 4 |
| `lgamma` | [−1000, 1e300], with 1 ± 1e−14 and 2 ± 1e−14 | absolute near zeros | 1 | 2 |
| `digamma` | [−1000, 1e10], with x₀ ± 1e−14 | absolute near zeros | 6.4 | 8 |
| `beta` | a, b in [1e−3, 1e5] | per log | 3.5 | 5 |
| `lbeta` | a, b in [1e−3, 1e5] | relative | 3 | 4 |
| `erf` | [−6, 6], and to 1e−300 | relative | 1 | 2 |
| `erfc` | [−3, 26.5] | relative | 3 | 4 |
| `erfinv` | (−1, 1), and to 1 − 1e−16 | relative | 2 | 3 |
| `erfcinv` | [1e−300, 2] | relative | 0 | 1 |
| `bessel_j` | n of 0, 1, 2, 5, 13 and 50, x in [1e−3, 1e3], and near zeros | absolute near zeros | 17 | 24 |
| `bessel_y` | the same | absolute near zeros | 15 | 20 |
| `bessel_i`, `bessel_i_scaled` | the same n, x in [1e−3, 700] | relative | 15 | 20 |
| `bessel_k`, `bessel_k_scaled` | the same | relative | 10 | 14 |
| `gamma_p` | a in [1e−2, 1e4], x near a and on a log scale | per log | 8 | 12 |
| `gamma_q` | the same | per log | 15.8 | 24 |
| `gamma_p_inv`, `gamma_q_inv` | a in [1e−2, 1e3], p in [1e−100, 1] | per log | 0.24 | 1 |
| `gamma_p_derivative` | as `gamma_p` | per log | 3 | 5 |
| `beta_inc` | a, b in [1e−2, 1e4], x near the mean and uniform | per log | 54 | 80 |
| `beta_inc_c` | the same | per log | 39 | 60 |
| `beta_inc_inv` | a, b in [0.1, 1e3], p in [1e−30, 1] | per log | 12 | 18 |
| `beta_inc_derivative` | as `beta_inc` | per log | 7.9 | 12 |

The largest errors of the Bessel functions are at order 50 and small
x, after fifty steps of a recurrence. Those of `gamma_q`, `beta_inc`
and `beta_inc_c` are at a parameter near 0.01, where the continued
fraction gives the complement and 1 − it cancels. Boost has series of
their own for those corners; they are the next thing to make better.

## Distributions

```
import "math/random"
import "stats"

let t = stats.student_t(9.0)?                   // Result: the parameters are checked
let half_width = t.quantile(0.975) * s / math.sqrt(10.0)
let mut rng = random.seed(7)
let g = stats.gamma(2.0, 0.5)?                   // shape and scale
let xs = g.samples(&rng, 1000)
let p = stats.poisson(3.2)?.cdf(5)
```

- **A distribution is a value,** a struct made by a function that
  checks its parameters and returns `Result[_, stats.Error]`: a
  deviation of zero, a negative rate or a probability past 1 is
  `Error.Parameter` with the name and value in its message. After
  that no method fails on account of the parameters.
- **The continuous ones** are `normal(mu, sigma)`,
  `log_normal(mu, sigma)`, `uniform(lo, hi)`, `exponential(rate)`,
  `gamma(shape, scale)`, `beta(a, b)`, `chi_squared(k)` and
  `student_t(nu)`. Each has `pdf(x)`, `log_pdf(x)`, `cdf(x)`, `sf(x)`
  (1 − cdf, computed without cancellation), `quantile(p)`,
  `quantile_sf(q)` (the quantile of the upper tail), `mean()`,
  `variance()`, `sample(&rng)` and `samples(&rng, n)`.
- **The discrete ones** are `binomial(n, p)` and `poisson(lambda)`,
  with `pmf(k)`, `log_pmf(k)`, `cdf(k)`, `sf(k)`, `quantile(p)` (the
  smallest k whose cdf reaches p) and the rest, over `int`.
- **Two interfaces,** `stats.Continuous` and `stats.Discrete`, name
  those methods, so that a function that takes any distribution
  (a Q–Q plot, a goodness-of-fit test) is written once.
- **The cdf and the quantile** go through the incomplete gamma and
  beta functions, as in SciPy: the chi-squared's cdf is
  `gamma_p(k/2, x/2)`, Student's t's is `beta_inc`, the binomial's
  and the Poisson's are the incomplete beta and gamma functions of
  their parameters. The quantiles of the normal and the log-normal
  are `erfcinv`'s.
- **Sampling** takes a `random.Rng`, so a seed fixes the sample. The
  algorithms are those of NumPy's `Generator`, where it has the
  standard one:
  - normal by the generator's `gaussian`, or a ziggurat if step 3's
    benchmark asks for one;
  - gamma by Marsaglia and Tsang;
  - beta from two gammas;
  - the binomial by inversion for small n·p and BTPE above;
  - the Poisson by inversion for small λ and PTRS above.

  The samples are not NumPy's own numbers: its generator and its
  streams are not std/math/random's. They are tested as samples are
  (below), not against a file.

## Statistics

```
let xs = column.f64s()
let m = stats.mean(xs)
let v = stats.variance(xs, 1)          // ddof 1, the sample variance
let q = stats.quantile(xs, 0.9)        // NumPy's default method, linear
let r = stats.correlation(xs, ys)
let h = stats.histogram(xs, stats.Bins.Count(20))?
```

- **Over slices of `float`** first: `sum` (Neumaier's compensated sum),
  `mean`, `variance(xs, ddof)` and `std_dev(xs, ddof)` (two passes,
  below), `min`, `max`, `median`, `quantile(xs, q)` and
  `quantiles(xs, qs)`, `covariance(xs, ys, ddof)` and `correlation`
  (Pearson's), and `histogram`.
- **A quantile has a method.** `quantile_with(xs, q, stats.Method.Linear)`
  offers the methods NumPy offers. The default is NumPy's default,
  `linear` (Hyndman and Fan's type 7), so the numbers are those of
  `numpy.quantile`.
- **A histogram** returns its counts and the edges of its bins, as
  `numpy.histogram` does. Its bins are `Count(n)`, `Width(w)`,
  `Edges(...)`, `Auto`, `FreedmanDiaconis` or `Sturges`. std/plot's
  binning moves here, and std/plot calls it.
- **Over tensors:** `stats.mean_along(t, axis)`, `variance_along`,
  `quantile_along` and the others, a tensor with that axis removed.
  std/tensor keeps its own `sum` and `mean`.
- **Over a frame's columns:** std/frame gains the aggregates
  `std_dev`, `variance`, `median` and `quantile(q)` beside `sum` and
  `mean`, computed
  by `stats` over the column's values. A frame's nulls are skipped, as
  Polars skips them.
- **A NaN propagates** over a slice or a tensor: the mean of a slice
  with a NaN is NaN, as in NumPy. `nan_mean` and the other `nan_`
  forms skip them, as NumPy's `nanmean` does.
- **Numerically stable**, with no promise of exact bits: Neumaier's
  sum, and a variance and a covariance in two passes whose second is
  corrected by the sum of the deviations. Against the exact values,
  computed by mpmath, they are within the bounds step 4 writes down.
  The order statistics are NumPy's bits.

## Errors

- **A special function outside its domain returns what C's `<math.h>`
  returns,** and does not panic or fail: `gamma(-2.0)` is NaN,
  `gamma(0.0)` is +∞ with the sign of the zero, `lgamma` at a pole is
  +∞, and `erfinv(1.0)` is +∞. These are total functions over the
  floats, as `math.log` is, so that a tensor can be mapped through one
  without a `Result` per element.
- **A distribution's parameters** are checked once, when it is made,
  and are a `Result`.
- **A method's argument outside the support** has the value the
  definition gives: `pdf` of a negative number under a gamma is 0, and
  `cdf` is 0 or 1. `quantile(p)` for p outside [0, 1] is NaN, as in
  SciPy.
- **A statistic of an empty slice** is NaN, as NumPy's is with a
  warning. A `ddof` at least the length is NaN too.

## Alternatives not taken

- **Binding Cephes, Boost or GSL.** The algorithms are taken, the
  libraries are not. A binding would need the library on every target,
  none of the freestanding ones has one, and GSL is GPL. Cephes's
  algorithms are short and old enough to translate once and test.
- **One package, `std/math`,** for all of it. math is what `<math.h>`
  is, a page a reader holds in their head; the special functions are a
  second page with sources and accuracy tables of their own.
- **Errors as `Result`** from each special function, Boost's
  `throw_on_error` policy. A domain error is a NaN in every other
  language and in IEEE 754, and a `Result` per element of a tensor
  costs more than the function.
- **Distributions as a type parameter** of the statistics, or as an
  enum of every kind. An enum makes every method a `match` over all of
  them, and a new distribution a change to each. An interface over
  structs is what Julia and statrs settled on.
- **NumPy's streams.** Matching NumPy's samples bit for bit would mean
  PCG64 and NumPy's exact algorithms in std/math/random, for a test
  that statistics do better.

## How it would be built

Each step stands alone, with its own test, and is one pull request:

1. **This sketch.** `docs/special.md`.

   *Done.* This page.
2. **Special functions.** `std/math/special`: the table above. Tests:
   each function against mpmath at 50 digits, at many points across
   its domain (grids, random points on a log scale, and the hard
   regions), with the reference data made by a checked-in script,
   scripts/special_vectors.py, which names its mpmath version. The
   largest error of each, in ulps, is written in this page. Its test
   holds it there. Under both backends.

   *Done.* `std/math/special` has every function of the table, and
   `beta_inc_c` beside `beta_inc`. They are in special.dx (the shared
   helpers), gamma.dx, erf.dx, bessel.dx and incomplete.dx.

   Two things differ from the sketch:

   - The expansions are fitted by scripts/special_coeffs.py, not
     Cephes's coefficients. The script checks each fit against mpmath
     at 400 points, and regenerates coeffs.dx byte for byte.
   - There are no `f32` forms yet.

   The tests (std/math/special/special_test.dx):

   - Every function at the 4,946 points of testdata/special.txt,
     against its bound in the table under "Accuracy". The test prints
     each function's largest error and where it is.
   - The values outside each domain, at the poles and at the ends,
     against what `<math.h>` returns: NaN, ±∞, and exact values such
     as Γ(5) = 24 and I_x(1, 1) = x.

   They run under both backends and with -O.

   The measurement found a wrong reference in mpmath's own answers:
   `erfinv(q − 1)` at 50 digits loses q when q is far below 1e−50, and
   1 − I_x from mpmath's integral cancels. So the script takes erfcinv
   by bisection on erfc, and 1 − I_x as I_(1−x)(b, a).
3. **Distributions.** `std/stats`'s ten distributions and the two
   interfaces. Tests against SciPy's `scipy.stats` at many points
   (pdf or pmf, cdf, sf and quantile, by a checked-in script naming
   SciPy's version), each within a bound in ulps written in this page.
   The samples are tested by their moments and by a Kolmogorov–Smirnov
   test against the cdf, at fixed seeds, so that a test does not fail
   at random.
   *Done.* `std/stats` has the ten distributions, each a struct made
   by a function that returns `Result[_, stats.Error]`. Each has the
   methods above, `samples(&rng, n)` among them, and they come under
   the interfaces `Continuous` and `Discrete`
   (std/stats/stats.dx, discrete.dx). std/math/special gained
   `gamma_p_derivative` and `beta_inc_derivative` for the gamma's and
   the beta's densities. Without them, e^((k − 1)·log y − y − log Γ(k))
   lost up to 300 ulps to its large terms.

   The binomial and the Poisson probabilities are Loader's
   saddle-point forms. Their quantiles are a search on the cdf, as
   SciPy's are: −1 for p = 0, and −1 for a p outside [0, 1], where
   SciPy's is NaN, which an int has not.

   Three things differ from the sketch:

   - The binomial's samples above n·p = 30 use Devroye's recursion on
     the order statistics, a beta variate and a halving of n at each
     step, rather than BTPE.
   - Student's t mean for ν ≤ 1 is +∞, as SciPy's is, not NaN.
   - The reference is mpmath's, not SciPy's. SciPy's sf is 1 − cdf
     for the uniform and the beta, and loses up to 75,000 ulps in
     their tails, so scripts/stats_vectors.py computes each value from
     its definition in mpmath at 50 digits and keeps SciPy's beside
     it. A quantile there is a bisection on mpmath's cdf.

   The tests (std/stats/stats_test.dx):

   - Every distribution, at two or three parameter sets each, at its
     quantiles from 1e−12 to 1 − 1e−6 (3,300 values), within a bound
     of mpmath and within 1e−9 of SciPy. A discrete distribution's
     quantile, an integer, is SciPy's.
   - The samples at fixed seeds: the sample mean within five
     deviations of the mean, and the Kolmogorov–Smirnov statistic under
     2.2/√n for the continuous ones. For the discrete ones, every
     count expected five times or more within five deviations.
   - The parameters each constructor refuses, the values outside the
     support, and the two interfaces.

   They run under both backends and with -O.

   The measured errors, in ulps, against mpmath:

   | | pdf, pmf | log pdf | cdf | sf | quantile | quantile of sf |
   |---|---:|---:|---:|---:|---:|---:|
   | normal | 1 | 2 | 1.5 | 1.3 | 5 | 2 |
   | log-normal | 3 | 2 | 2 | 1.7 | 3 | 1.5 |
   | uniform | 0 | 0 | 0 | 1 | 5.2 | 7 |
   | exponential | 0.2 | 1 | 0 | 0.2 | 0.7 | 0.4 |
   | gamma | 2 | 1.3 | 1.7 | 3.9 | 13 | 13 |
   | beta | 4 | 3 | 7 | 13 | 5.7 | 6.3 |
   | chi-squared | 1 | 1 | 4 | 5.8 | 13 | 13 |
   | Student's t | 1.4 | 1 | 7.8 | 7 | 4.5 | 4.5 |
   | binomial | 10 | 6 | 75 | 38 | exact | exact |
   | Poisson | 6.7 | 6 | 7 | 4.9 | exact | exact |

   Each is per unit of |log v|, except the log density, which is in
   ulps of the larger of it and 1. The bounds are 6, 4, 100, 56, 18
   and 18, and 14 for a pmf. The binomial's cdf near its mean at
   n = 1000 is the largest: I_x(a, b) for a and b of several hundred,
   through a continued fraction of that many terms. Measuring it
   showed that step 2's fallback to the fraction in x past the mean
   is less accurate than the fraction in 1 − x for a large a. That
   fallback is now kept to a < 10, and step 2's table is unchanged
   by it.
4. **Statistics.** The functions over slices, their `_along` forms
   over tensors and the aggregates of std/frame, against NumPy's
   `mean`, `var`, `quantile` (each method), `corrcoef` and `histogram`,
   with inputs built to break a naive algorithm: a large offset with a
   small spread, and a million values.

   *Done.* std/stats/describe.dx has the functions over slices, their
   `nan_` forms, the `_along` forms over a `Tensor[float]`, the thirteen
   methods of `numpy.quantile` as `Method`, and `histogram`.
   std/frame's `agg` takes `variance(ddof)`, `std_dev(ddof)`,
   `median()` and `quantile(q)`, and std/plot's histogram bins through
   `stats.histogram`.

   Four things differ from the sketch:

   - The variance and the covariance take two passes, not Welford's
     one. The slice is in memory, and the second pass, with Neumaier's
     sums and the sum of the deviations taken out, is within an ulp of
     the exact value.
   - std/frame's aggregates are `variance` and `std_dev`, since `var`
     is a keyword. Their ddof is 1 by default, as Polars's is; the
     functions of std/stats take it with no default.
   - `Bins.Auto` is NumPy 2.3's "auto": the narrower of the
     Freedman–Diaconis and Sturges widths, the first kept to half the
     range over √n at least. std/plot's own rule, Freedman–Diaconis
     falling back to Sturges', is gone. Its golden histogram did not
     change.
   - A histogram leaves out a NaN or an infinity and counts it in
     `dropped`, where NumPy refuses the sample.

   The tests (std/stats/describe_test.dx), against
   testdata/describe.txt from scripts/describe_vectors.py:

   - 17 samples, made in the test and in the script from one generator,
     MINSTD, so that a million values need not be written out. Among
     them are 1e9 + u, a large offset with a small spread; 10⁶ values
     of 1e6 + 10⁻³·u; values of every magnitude from 2⁻³² to 2³¹;
     samples with ties; and samples of one to ten values.
   - The minimum, the maximum, the median, each of the thirteen
     quantile methods at 13 values of q, and 19 histograms
     (`auto`, `fd`, `sturges`, counts and edges) are NumPy's bits.
   - The sum, the mean, the variance and the standard deviation
     (ddof 0 and 1), the covariance and the correlation, in ulps of the
     exact value from mpmath at 60 digits. The largest errors are 0,
     1, 1, 1, 1 and 2 ulps; the bounds are 1, 1, 2, 2, 2 and 3. NumPy's
     covariance of the offset samples is 270,000 ulps from the exact
     value, and its correlation of the million values 58,000, since
     its covariance is not corrected.
   - The empty slice, a ddof at least the length, a q outside [0, 1],
     NaN and ±∞, the `nan_` forms, each `_along` form against the
     slice form on each line of a 3×4×5 tensor, and what `histogram`
     refuses.

   std/frame's group_test.dx checks the four aggregates against the
   functions of std/stats on each group. All of it runs under both
   backends and with -O.
5. **The site.** The physics and data sections of for-you.html and
   personas.html.

   *Done.* for-you.html's physicist and data scientist have a line
   each on the special functions' worst errors, the distributions and
   the statistics, and the data scientist one on std/frame's
   aggregates; personas.html's physics section has claims for all
   three, and its fintech section's note on dataframes names the new
   aggregates.

## Open questions

- **std's own `exp` and `log`.** With them, the special functions and
  the distributions would give the same bits on every target, as
  std/fft does. The cost is two functions within an ulp, a page each,
  and they would serve `math` too.
- **Real orders of the Bessel functions,** and complex arguments. AMOS
  is the reference, and it is long. They wait for a user who needs
  them.
- **More distributions:** Cauchy, Weibull, F, the negative binomial,
  the multivariate normal. Each is small once the incomplete functions
  are in. The multivariate normal wants std/linalg's Cholesky.
- **Units of measure.** A normal over metres has a pdf in 1/m. The
  distributions are over plain `float` until a form generic in units is
  asked for, as `ode.solve_in` was.
- **Weights,** as gonum's statistics take them, for a weighted mean,
  variance and quantile.
