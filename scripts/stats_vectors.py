#!/usr/bin/env python3
"""Writes std/stats/testdata/stats.txt: the values of the distributions
of std/stats at the points its tests measure them at, from mpmath at 50
digits and from SciPy's scipy.stats (docs/special.md, step 3).

    python3 scripts/stats_vectors.py > std/stats/testdata/stats.txt

with SciPy 1.16.3, NumPy 2.3.5 and mpmath 1.3.0, the versions it
checks. Each line is

    dist param... fn arg value scipy

value being the definition's, computed by mpmath at 50 digits and
rounded to the nearest double, and scipy what scipy.stats answers, which
the tests hold std/stats to within 1e−9: SciPy's sf is 1 − cdf for some
distributions, and off by ten thousand ulps in their tails, so the
truth is mpmath's. A quantile is found by bisection on mpmath's cdf;
those of a discrete distribution are SciPy's integers in both columns.

with fn one of pdf, logpdf, cdf, sf, ppf, isf, mean and var, and pmf
and logpmf for the discrete ones (whose ppf and isf are integers), the
floats as repr writes them. The points of a continuous distribution
are its quantiles at probabilities from 1e−12 to 1 − 1e−6, those of a
discrete one every k from its 1e−9 quantile to its 1 − 1e−9 one, at
most 200 of them.
"""

import sys

import mpmath as mp
import numpy as np
import scipy
from scipy import stats

SCIPY = "1.16.3"
NUMPY = "2.3.5"
MPMATH = "1.3.0"
mp.mp.dps = 50


def m_cont(name, params):
    """pdf, cdf, mean and var of a continuous distribution, in mpmath."""
    P = [mp.mpf(p) for p in params]
    if name == "normal":
        m, s = P
        return (lambda x: mp.npdf(x, m, s), lambda x: mp.ncdf(x, m, s), m, s * s)
    if name == "log_normal":
        m, s = P
        return (lambda x: mp.npdf(mp.log(x), m, s) / x if x > 0 else mp.mpf(0),
                lambda x: mp.ncdf(mp.log(x), m, s) if x > 0 else mp.mpf(0),
                mp.exp(m + s * s / 2), mp.expm1(s * s) * mp.exp(2 * m + s * s))
    if name == "uniform":
        lo, hi = P
        return (lambda x: 1 / (hi - lo) if lo <= x <= hi else mp.mpf(0),
                lambda x: min(max((x - lo) / (hi - lo), mp.mpf(0)), mp.mpf(1)),
                (lo + hi) / 2, (hi - lo) ** 2 / 12)
    if name == "exponential":
        r, = P
        return (lambda x: r * mp.exp(-r * x) if x >= 0 else mp.mpf(0),
                lambda x: -mp.expm1(-r * x) if x > 0 else mp.mpf(0), 1 / r, 1 / r ** 2)
    if name in ("gamma", "chi_squared"):
        k, t = (P[0], P[1]) if name == "gamma" else (P[0] / 2, mp.mpf(2))
        return (lambda x: (x / t) ** (k - 1) * mp.exp(-x / t) / (mp.gamma(k) * t) if x > 0 else mp.mpf(0),
                lambda x: mp.gammainc(k, 0, x / t, regularized=True) if x > 0 else mp.mpf(0), k * t, k * t * t)
    if name == "beta":
        a, b = P
        return (lambda x: x ** (a - 1) * (1 - x) ** (b - 1) / mp.beta(a, b) if 0 < x < 1 else mp.mpf(0),
                lambda x: mp.betainc(a, b, 0, x, regularized=True) if 0 < x < 1 else mp.mpf(0 if x <= 0 else 1),
                a / (a + b), a * b / ((a + b) ** 2 * (a + b + 1)))
    n, = P
    c = mp.gamma((n + 1) / 2) / (mp.sqrt(n * mp.pi) * mp.gamma(n / 2))

    def tcdf(x):
        tail = mp.betainc(n / 2, mp.mpf(1) / 2, 0, n / (n + x * x), regularized=True) / 2
        return 1 - tail if x > 0 else tail
    mean = mp.mpf(0) if n > 1 else mp.inf
    var = n / (n - 2) if n > 2 else (mp.inf if n > 1 else mp.nan)
    return (lambda x: c * (1 + x * x / n) ** (-(n + 1) / 2), tcdf, mean, var)


def root(f, x0):
    """The x where the increasing f is 0, near x0, to 45 digits."""
    x0 = mp.mpf(x0)
    w = (abs(x0) + mp.mpf("1e-300")) * mp.mpf("1e-6")
    lo, hi = x0 - w, x0 + w
    while f(lo) > 0:
        lo -= (hi - lo) * 4
    while f(hi) < 0:
        hi += (hi - lo) * 4
    for _ in range(400):
        mid = (lo + hi) / 2
        if f(mid) < 0:
            lo = mid
        else:
            hi = mid
        if hi - lo <= abs(mid) * mp.mpf(10) ** -45 or hi - lo < mp.mpf(10) ** -40:
            break
    r = (lo + hi) / 2
    # A median of 0 that the bisection leaves at 1e−26 or so is 0.
    return mp.mpf(0) if abs(r) < mp.mpf(10) ** -20 else r

PROBS = [1e-12, 1e-6, 1e-3, 0.01, 0.1, 0.25, 0.3, 0.5, 0.7, 0.9, 0.99, 0.999, 1 - 1e-6]

CONTINUOUS = [
    ("normal", (0.0, 1.0), lambda m, s: stats.norm(m, s)),
    ("normal", (3.0, 0.5), lambda m, s: stats.norm(m, s)),
    ("normal", (-100.0, 20.0), lambda m, s: stats.norm(m, s)),
    ("log_normal", (0.0, 1.0), lambda m, s: stats.lognorm(s, scale=np.exp(m))),
    ("log_normal", (1.0, 0.25), lambda m, s: stats.lognorm(s, scale=np.exp(m))),
    ("uniform", (0.0, 1.0), lambda lo, hi: stats.uniform(lo, hi - lo)),
    ("uniform", (-2.0, 5.0), lambda lo, hi: stats.uniform(lo, hi - lo)),
    ("exponential", (1.0,), lambda r: stats.expon(scale=1 / r)),
    ("exponential", (0.01,), lambda r: stats.expon(scale=1 / r)),
    ("gamma", (0.5, 1.0), lambda k, t: stats.gamma(k, scale=t)),
    ("gamma", (2.0, 0.5), lambda k, t: stats.gamma(k, scale=t)),
    ("gamma", (50.0, 3.0), lambda k, t: stats.gamma(k, scale=t)),
    ("beta", (2.0, 3.0), lambda a, b: stats.beta(a, b)),
    ("beta", (0.5, 0.5), lambda a, b: stats.beta(a, b)),
    ("beta", (20.0, 80.0), lambda a, b: stats.beta(a, b)),
    ("chi_squared", (1.0,), lambda k: stats.chi2(k)),
    ("chi_squared", (5.0,), lambda k: stats.chi2(k)),
    ("chi_squared", (100.0,), lambda k: stats.chi2(k)),
    ("student_t", (1.0,), lambda n: stats.t(n)),
    ("student_t", (3.5,), lambda n: stats.t(n)),
    ("student_t", (30.0,), lambda n: stats.t(n)),
]

DISCRETE = [
    ("binomial", (20, 0.3), lambda n, p: stats.binom(n, p)),
    ("binomial", (1000, 0.4), lambda n, p: stats.binom(n, p)),
    ("binomial", (5, 0.99), lambda n, p: stats.binom(n, p)),
    ("poisson", (3.2,), lambda lam: stats.poisson(lam)),
    ("poisson", (100.0,), lambda lam: stats.poisson(lam)),
    ("poisson", (0.01,), lambda lam: stats.poisson(lam)),
]


def text(x):
    if isinstance(x, (int, np.integer)):
        return str(int(x))
    return repr(float(x))


def main():
    if scipy.__version__ != SCIPY or np.__version__ != NUMPY or mp.__version__ != MPMATH:
        sys.exit(f"stats_vectors.py: wants SciPy {SCIPY}, NumPy {NUMPY} and mpmath {MPMATH}")
    out = [f"# scipy {SCIPY}, numpy {NUMPY}, mpmath {MPMATH}: scripts/stats_vectors.py"]

    def emit(name, params, fn, arg, value, sp):
        out.append(" ".join([name] + [text(p) for p in params] + [fn, text(arg), text(value), text(sp)]))

    for name, params, make in CONTINUOUS:
        d = make(*params)
        pdf, cdf, mean, var = m_cont(name, params)
        emit(name, params, "mean", 0, mean, d.mean())
        emit(name, params, "var", 0, var, d.var())
        for p in PROBS:
            x = float(d.ppf(p))
            xm = mp.mpf(x)
            emit(name, params, "pdf", x, pdf(xm), d.pdf(x))
            emit(name, params, "logpdf", x, mp.log(pdf(xm)), d.logpdf(x))
            emit(name, params, "cdf", x, cdf(xm), d.cdf(x))
            emit(name, params, "sf", x, 1 - cdf(xm), d.sf(x))
            pm = mp.mpf(p)
            emit(name, params, "ppf", p, root(lambda t: cdf(t) - pm, d.ppf(p)), d.ppf(p))
            emit(name, params, "isf", p, root(lambda t: cdf(t) - (1 - pm), d.isf(p)), d.isf(p))
    for name, params, make in DISCRETE:
        d = make(*params)
        P = [mp.mpf(v) for v in params]
        if name == "binomial":
            n, pp = int(params[0]), P[1]
            pmf = lambda k: mp.binomial(n, k) * pp ** k * (1 - pp) ** (n - k) if 0 <= k <= n else mp.mpf(0)
            cdf = lambda k: mp.fsum(pmf(j) for j in range(0, min(k, n) + 1)) if k >= 0 else mp.mpf(0)
            sf = lambda k: mp.fsum(pmf(j) for j in range(max(k + 1, 0), n + 1))
            mean, var = n * pp, n * pp * (1 - pp)
        else:
            lam = P[0]
            pmf = lambda k: lam ** k * mp.exp(-lam) / mp.factorial(k) if k >= 0 else mp.mpf(0)
            cdf = lambda k: mp.gammainc(k + 1, lam, mp.inf, regularized=True) if k >= 0 else mp.mpf(0)
            sf = lambda k: mp.gammainc(k + 1, 0, lam, regularized=True) if k >= 0 else mp.mpf(1)
            mean, var = lam, lam
        emit(name, params, "mean", 0, mean, d.mean())
        emit(name, params, "var", 0, var, d.var())
        lo, hi = int(d.ppf(1e-9)), int(d.ppf(1 - 1e-9))
        step = max(1, (hi - lo) // 200)
        for k in range(max(lo - 1, 0), hi + 2, step):
            emit(name, params, "pmf", k, pmf(k), d.pmf(k))
            emit(name, params, "logpmf", k, mp.log(pmf(k)), d.logpmf(k))
            emit(name, params, "cdf", k, cdf(k), d.cdf(k))
            emit(name, params, "sf", k, sf(k), d.sf(k))
        for p in PROBS:
            emit(name, params, "ppf", p, int(d.ppf(p)), int(d.ppf(p)))
            emit(name, params, "isf", p, int(d.isf(p)), int(d.isf(p)))
    sys.stdout.write("\n".join(out) + "\n")


if __name__ == "__main__":
    main()
