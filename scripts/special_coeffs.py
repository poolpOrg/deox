#!/usr/bin/env python3
"""Writes std/math/special/coeffs.dx: the Chebyshev expansions that
std/math/special evaluates, fitted to mpmath's values (docs/special.md,
step 2).

    python3 scripts/special_coeffs.py > std/math/special/coeffs.dx

with mpmath 1.3.0, the version it checks. Each expansion is of a
function made smooth on its interval: a function divided by the
factors of its zeros, or with its logarithmic or exponential part taken
out, as Cephes's approximations are, so that a few dozen terms reach a
double's precision. Each is fitted at 4n Chebyshev nodes at 50 digits,
cut where its terms fall below 2^-64 of the function's largest value on
the interval, and checked at 400 other points: the script fails if the
expansion, summed in mpmath, is off anywhere by more than 2^-60 of that
largest value.
"""

import sys

import mpmath as mp

MPMATH = "1.3.0"
mp.mp.dps = 50

ERFC_RANGES = [(1, 2), (2, 4), (4, 8), (8, 27)]
J01 = mp.besseljzero(0, 1)
J11 = mp.besseljzero(1, 1)
X0 = mp.findroot(mp.digamma, 1.46)


def coeffs(f, a, b, n=96):
    """The Chebyshev coefficients of f on [a, b], in t = (2x - a - b)/(b - a)."""
    a, b = mp.mpf(a), mp.mpf(b)
    nodes = [mp.cos(mp.pi * (j + mp.mpf(1) / 2) / n) for j in range(n)]
    vals = [f((b - a) / 2 * t + (a + b) / 2) for t in nodes]
    cs = []
    for k in range(n):
        s = mp.fsum(v * mp.cos(mp.pi * k * (j + mp.mpf(1) / 2) / n) for j, v in enumerate(vals))
        cs.append(2 * s / n)
    cs[0] /= 2
    scale = max(abs(v) for v in vals)
    while len(cs) > 1 and abs(cs[-1]) < scale * mp.mpf(2) ** -64:
        cs.pop()
    return cs, scale


def clenshaw(cs, t):
    b1, b2 = mp.mpf(0), mp.mpf(0)
    for c in reversed(cs[1:]):
        b1, b2 = 2 * t * b1 - b2 + c, b1
    return t * b1 - b2 + cs[0]


def check(name, f, a, b, cs, scale):
    a, b = mp.mpf(a), mp.mpf(b)
    worst = 0
    for i in range(400):
        x = a + (b - a) * (mp.mpf(i) + mp.mpf(1) / 3) / 400
        t = (2 * x - a - b) / (b - a)
        want = f(x)
        err = abs(clenshaw(cs, t) - want) / scale
        worst = max(worst, err)
    if worst > mp.mpf(2) ** -60:
        sys.exit(f"special_coeffs.py: {name} is off by {mp.nstr(worst, 3)}")


def hi_lo(x):
    hi = float(x)
    return hi, float(x - hi)


FITS = []


def fit(name, doc, a, b, f):
    cs, scale = coeffs(f, a, b)
    check(name, f, a, b, cs, scale)
    FITS.append((name, doc, a, b, cs))


def main():
    if mp.__version__ != MPMATH:
        sys.exit(f"special_coeffs.py: wants mpmath {MPMATH}, has {mp.__version__}")
    # Γ on [1, 2], and log Γ near its zeros, divided by them.
    fit("gamma_12", "Γ(x) on [1, 2]", 1, 2, mp.gamma)
    fit("lgamma_mid", "log Γ(x) / ((x − 1)(x − 2)) on [0.5, 3]", mp.mpf("0.5"), 3,
        lambda x: mp.loggamma(x) / ((x - 1) * (x - 2)) if abs(x - 1) > 1e-30 and abs(x - 2) > 1e-30 else mp.diff(mp.loggamma, x) / (x - 2 if abs(x - 1) <= 1e-30 else x - 1))
    # ψ on [1, 2], divided by its zero x0.
    fit("digamma_12", "ψ(x) / (x − x0) on [1, 2], x0 ψ's positive zero", 1, 2,
        lambda x: mp.digamma(x) / (x - X0))
    # erf(x)/x in t = x² on [0, 1]; x·e^(x²)·erfc(x) on four ranges.
    fit("erf_small", "erf(x)/x in t = x² on [0, 1]", 0, 1,
        lambda t: mp.erf(mp.sqrt(t)) / mp.sqrt(t) if t > 0 else 2 / mp.sqrt(mp.pi))
    for lo, hi in ERFC_RANGES:
        fit(f"erfc_{lo}_{hi}", f"x·e^(x²)·erfc(x) on [{lo}, {hi}]", lo, hi,
            lambda x: x * mp.exp(x * x) * mp.erfc(x))
    # J0, J1, Y0, Y1 to 5, in z = x², with J's first zero divided out and
    # Y's logarithm taken out.
    fit("j0_small", "J0(x) / ((x − j₀₁)(x + j₀₁)) in z = x² on [0, 25]", 0, 25,
        lambda z: mp.besselj(0, mp.sqrt(z)) / (z - J01 ** 2))
    fit("j1_small", "J1(x) / (x·(x − j₁₁)(x + j₁₁)) in z = x² on [0, 25]", 0, 25,
        lambda z: (mp.besselj(1, mp.sqrt(z)) / mp.sqrt(z) if z > 0 else mp.mpf(1) / 2) / (z - J11 ** 2))
    fit("y0_small", "Y0(x) − (2/π)·log(x)·J0(x) in z = x² on [0, 25]", 0, 25,
        lambda z: mp.bessely(0, mp.sqrt(z)) - 2 / mp.pi * mp.log(mp.sqrt(z)) * mp.besselj(0, mp.sqrt(z))
        if z > 0 else 2 / mp.pi * (mp.euler - mp.log(2)))
    fit("y1_small", "(Y1(x) − (2/π)·(log(x)·J1(x) − 1/x)) / x in z = x² on [0, 25]", 0, 25,
        lambda z: (mp.bessely(1, mp.sqrt(z)) - 2 / mp.pi * (mp.log(mp.sqrt(z)) * mp.besselj(1, mp.sqrt(z)) - 1 / mp.sqrt(z))) / mp.sqrt(z)
        if z > 0 else mp.limit(lambda s: (mp.bessely(1, s) - 2 / mp.pi * (mp.log(s) * mp.besselj(1, s) - 1 / s)) / s, 0))
    # Past 5, the amplitudes P and Q of Hankel's form, in u = 25/x².
    for n in (0, 1):
        def pq(u, n=n, which=0):
            x = 5 / mp.sqrt(u)
            chi = x - (2 * n + 1) * mp.pi / 4
            a = mp.sqrt(2 / (mp.pi * x))
            j, y = mp.besselj(n, x), mp.bessely(n, x)
            if which == 0:
                return (j * mp.cos(chi) + y * mp.sin(chi)) / a
            return (-j * mp.sin(chi) + y * mp.cos(chi)) / a
        fit(f"p{n}_large", f"P{n}(x) of J{n} and Y{n} in u = 25/x² on (0, 1]", mp.mpf(10) ** -40, 1, lambda u, pq=pq: pq(u, which=0))
        fit(f"q{n}_large", f"Q{n}(x)·x of J{n} and Y{n} in u = 25/x² on (0, 1]", mp.mpf(10) ** -40, 1,
            lambda u, pq=pq: pq(u, which=1) * 5 / mp.sqrt(u))
    # I0, I1 past 15 and K0, K1 past 2, scaled, in u = 15/x and u = 2/x;
    # K0 and K1 to 2 with their logarithm taken out, in z = x².
    for n in (0, 1):
        fit(f"i{n}_large", f"√x·e^(−x)·I{n}(x) in u = 15/x on (0, 1]", mp.mpf(10) ** -40, 1,
            lambda u, n=n: mp.sqrt(15 / u) * mp.exp(-15 / u) * mp.besseli(n, 15 / u))
        fit(f"k{n}_large", f"√x·e^x·K{n}(x) in u = 2/x on (0, 1]", mp.mpf(10) ** -40, 1,
            lambda u, n=n: mp.sqrt(2 / u) * mp.exp(2 / u) * mp.besselk(n, 2 / u))
    fit("k0_small", "K0(x) + log(x/2)·I0(x) in z = x² on [0, 4]", 0, 4,
        lambda z: mp.besselk(0, mp.sqrt(z)) + mp.log(mp.sqrt(z) / 2) * mp.besseli(0, mp.sqrt(z)) if z > 0 else -mp.euler)
    fit("k1_small", "x·K1(x) − x·log(x/2)·I1(x) in z = x² on [0, 4]", 0, 4,
        lambda z: mp.sqrt(z) * (mp.besselk(1, mp.sqrt(z)) - mp.log(mp.sqrt(z) / 2) * mp.besseli(1, mp.sqrt(z))) if z > 0 else mp.mpf(1))

    out = []
    w = out.append
    w("// Written by scripts/special_coeffs.py with mpmath " + MPMATH + ": the Chebyshev\n")
    w("// expansions the functions sum by cheb(), each of a function made smooth\n")
    w("// on its interval. Run the script to change them.\n\n")
    x0hi, x0lo = hi_lo(X0)
    j01hi, j01lo = hi_lo(J01)
    j11hi, j11lo = hi_lo(J11)
    w("// ψ's positive zero, and the first zeros of J0 and J1, each as the\n")
    w("// sum of two doubles.\n")
    for name, val in [("x0_hi", x0hi), ("x0_lo", x0lo), ("j01_hi", j01hi), ("j01_lo", j01lo),
                      ("j11_hi", j11hi), ("j11_lo", j11lo)]:
        w(f"let {name}: f64 = {val!r}\n")
    w("\n")
    w("// B(2k)/(2k(2k − 1)) for k from 1, the terms of Stirling's series for\n")
    w("// log Γ, and B(2k)/(2k), those of ψ's asymptotic series.\n")
    w("let stirling: [11]f64 = [\n")
    for k in range(1, 12):
        w(f"    {float(mp.bernoulli(2 * k) / (2 * k * (2 * k - 1)))!r},\n")
    w("]\n\n")
    w("let psi_asym: [11]f64 = [\n")
    for k in range(1, 12):
        w(f"    {float(mp.bernoulli(2 * k) / (2 * k))!r},\n")
    w("]\n\n")
    for name, doc, a, b, cs in FITS:
        w(f"// {doc}: {len(cs)} terms.\n")
        w(f"let {name}_c: [{len(cs)}]f64 = [\n")
        for c in cs:
            w(f"    {float(c)!r},\n")
        w("]\n\n")
    # deox fmt's form: one newline at the end.
    sys.stdout.write("".join(out).rstrip("\n") + "\n")


if __name__ == "__main__":
    main()
