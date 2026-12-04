#!/usr/bin/env python3
"""Writes std/math/special/testdata/special.txt: what mpmath, at 50
digits, gives for the special functions at the points the tests of
std/math/special measure them at (docs/special.md, step 2).

    python3 scripts/special_vectors.py > std/math/special/testdata/special.txt

with mpmath 1.3.0, the version it checks. Each line is

    name arg... value

with the arguments, doubles as repr writes them, and the value
mpmath computes for those doubles, rounded to the nearest double. The
points are a grid and random points from a fixed seed, spread on a log
scale across each function's domain, with the hard regions added: the
poles of Γ, the zeros of log Γ and ψ, the tails of erfc and of the
incomplete functions, x near a for P and Q. A value below 1e−300 is
left out, since a subnormal has no relative accuracy to measure.
"""

import random
import sys

import mpmath as mp

MPMATH = "1.3.0"
mp.mp.dps = 50
R = random.Random(559)


def logu(lo, hi):
    return 10 ** R.uniform(mp.log10(lo), mp.log10(hi))


def text(x):
    return repr(float(x))


LINES = []


def gp(a, x):
    try:
        return mp.gammainc(a, 0, x, regularized=True)
    except ValueError:
        return mp.mpf(0)


def gq(a, x):
    try:
        return mp.gammainc(a, x, mp.inf, regularized=True)
    except ValueError:
        return mp.mpf(0)


def bi(a, b, x0, x1):
    """I between x0 and x1, or None where mpmath's series does not
    converge, which leaves the point out."""
    try:
        return mp.betainc(a, b, x0, x1, regularized=True)
    except ValueError:
        return None


def emit(name, args, value):
    if value is None:
        return
    v = mp.mpf(value) if not isinstance(value, mp.mpc) else value.real
    if mp.isnan(v) or mp.isinf(v) or abs(v) < mp.mpf("1e-300") or abs(v) > mp.mpf("1e300"):
        return
    LINES.append(f"{name} " + " ".join(text(a) for a in args) + " " + text(v))


def points_gamma():
    for _ in range(150):
        x = float(logu(1e-6, 171.6))
        emit("gamma", [x], mp.gamma(x))
    for _ in range(80):
        x = -float(logu(1e-3, 170))
        if x == int(x):
            continue
        emit("gamma", [x], mp.gamma(x))
    for k in range(1, 20):
        for d in (1e-3, 1e-8):
            x = -k + d
            emit("gamma", [x], mp.gamma(x))


def points_lgamma():
    for _ in range(150):
        x = float(logu(1e-300, 1e300))
        emit("lgamma", [x], mp.loggamma(x).real)
    for c in (1.0, 2.0):
        for k in range(1, 15):
            for s in (1, -1):
                x = c + s * 10.0 ** -k
                emit("lgamma", [x], mp.log(abs(mp.gamma(x))))
    for _ in range(60):
        x = -float(logu(1e-3, 1e3))
        if x == int(x):
            continue
        emit("lgamma", [x], mp.log(abs(mp.gamma(x))))


def points_digamma():
    for _ in range(150):
        x = float(logu(1e-10, 1e10))
        emit("digamma", [x], mp.digamma(x))
    x0 = mp.findroot(mp.digamma, 1.46)
    for k in range(1, 15):
        for s in (1, -1):
            x = float(x0 + s * mp.mpf(10) ** -k)
            emit("digamma", [x], mp.digamma(x))
    for _ in range(60):
        x = -float(logu(1e-3, 1e3))
        if x == int(x):
            continue
        emit("digamma", [x], mp.digamma(x))


def points_beta():
    for _ in range(150):
        a, b = float(logu(1e-3, 1e5)), float(logu(1e-3, 1e5))
        emit("lbeta", [a, b], mp.log(mp.beta(a, b)))
        emit("beta", [a, b], mp.beta(a, b))


def points_erf():
    for i in range(-120, 121):
        x = i / 20.0 + 0.0123
        emit("erf", [x], mp.erf(x))
    for _ in range(40):
        x = float(logu(1e-300, 1e-1))
        emit("erf", [x], mp.erf(x))
    for i in range(-60, 531):
        x = i / 20.0 + 0.0071
        emit("erfc", [x], mp.erfc(x))


def points_erfinv():
    for _ in range(150):
        y = R.uniform(-1, 1)
        emit("erfinv", [y], mp.erfinv(y))
    for k in range(1, 17):
        y = 1 - 10.0 ** -k
        emit("erfinv", [y], mp.erfinv(y))
    for _ in range(150):
        q = float(logu(1e-300, 2))
        emit("erfcinv", [q], erfcinv(q))


def points_bessel():
    for n in (0, 1, 2, 5, 13, 50):
        for _ in range(60):
            x = float(logu(1e-3, 1e3))
            emit("bessel_j", [n, x], mp.besselj(n, x))
            emit("bessel_y", [n, x], mp.bessely(n, x))
        for _ in range(30):
            x = float(logu(1e-3, 700))
            emit("bessel_i", [n, x], mp.besseli(n, x))
            emit("bessel_i_scaled", [n, x], mp.besseli(n, x) * mp.exp(-x))
            emit("bessel_k", [n, x], mp.besselk(n, x))
            emit("bessel_k_scaled", [n, x], mp.besselk(n, x) * mp.exp(x))
    # Near the first zeros of J0, J1, Y0 and Y1.
    for n in (0, 1):
        for k in (1, 2, 3, 10):
            for fn, zero, name in ((mp.besselj, mp.besseljzero, "bessel_j"), (mp.bessely, mp.besselyzero, "bessel_y")):
                z = zero(n, k)
                for d in (1e-3, 1e-7, 1e-12):
                    x = float(z + d)
                    emit(name, [n, x], fn(n, x))


def points_incomplete():
    for _ in range(200):
        a = float(logu(1e-2, 1e4))
        x = float(a * (1 + R.uniform(-0.9, 2.0) * R.choice([0.01, 0.1, 1.0])))
        emit("gamma_p", [a, x], gp(a, x))
        emit("gamma_q", [a, x], gq(a, x))
        emit("gamma_p_derivative", [a, x], mp.mpf(x) ** (a - 1) * mp.exp(-mp.mpf(x)) / mp.gamma(a))
    for _ in range(100):
        a = float(logu(1e-2, 1e3))
        x = float(logu(1e-3, 1e4))
        emit("gamma_p", [a, x], gp(a, x))
        emit("gamma_q", [a, x], gq(a, x))
        emit("gamma_p_derivative", [a, x], mp.mpf(x) ** (a - 1) * mp.exp(-mp.mpf(x)) / mp.gamma(a))
    for _ in range(100):
        a = float(logu(1e-2, 1e3))
        p = float(logu(1e-100, 1.0))
        # The x where P(a, x) = p, then where Q(a, x) = p.
        xp = gammainv(a, p, False)
        xq = gammainv(a, p, True)
        emit("gamma_p_inv", [a, p], xp)
        emit("gamma_q_inv", [a, p], xq)
    for _ in range(200):
        a, b = float(logu(1e-2, 1e4)), float(logu(1e-2, 1e4))
        mean = a / (a + b)
        x = float(min(max(mean * (1 + R.uniform(-0.9, 0.9) * R.choice([0.01, 0.1, 1.0])), 1e-300), 1 - 1e-16))
        if R.random() < 0.3:
            x = R.random()
        emit("beta_inc", [a, b, x], bi(a, b, 0, x))
        emit("beta_inc_derivative", [a, b, x], mp.mpf(x) ** (a - 1) * (1 - mp.mpf(x)) ** (b - 1) / mp.beta(a, b))
        # 1 − I_x(a, b) as I_(1−x)(b, a): mpmath's integral from x to 1
        # cancels when it is tiny.
        emit("beta_inc_c", [a, b, x], bi(b, a, 0, 1 - mp.mpf(x)))
    for _ in range(100):
        a, b = float(logu(1e-1, 1e3)), float(logu(1e-1, 1e3))
        p = float(logu(1e-30, 1.0))
        emit("beta_inc_inv", [a, b, p], betainv(a, b, p))


def erfcinv(q):
    """The t where erfc(t) = q, by bisection: mpmath's erfinv(1 − q) loses
    q's digits when q is far below 1e−50."""
    q = mp.mpf(q)
    if q == 1:
        return mp.mpf(0)
    if q > 1:
        return -erfcinv(2 - q)
    return bisect(lambda t: q - mp.erfc(t), mp.mpf(10) ** -300, mp.mpf(30))


def bisect(f, lo, hi):
    """The root of an increasing f in [lo, hi], to 45 digits: halving on a
    log scale while the bracket spans more than a factor of two."""
    for _ in range(2000):
        mid = mp.sqrt(lo * hi) if hi > 2 * lo else (lo + hi) / 2
        if f(mid) < 0:
            lo = mid
        else:
            hi = mid
        if hi - lo <= abs(mid) * mp.mpf(10) ** -45:
            break
    return (lo + hi) / 2


def gammainv(a, p, upper):
    a, p = mp.mpf(a), mp.mpf(p)
    if upper:
        f = lambda t: p - gq(a, t)
    else:
        f = lambda t: gp(a, t) - p
    hi = mp.mpf(1)
    while f(hi) < 0:
        hi *= 2
    lo = hi / 2
    while f(lo) > 0 and lo > mp.mpf(10) ** -300:
        lo /= 2
    return bisect(f, lo, hi)


def betainv(a, b, p):
    a, b, p = mp.mpf(a), mp.mpf(b), mp.mpf(p)
    def f(t):
        v = bi(a, b, 0, t)
        if v is None:
            raise ValueError("betainc")
        return v - p
    try:
        return bisect(f, mp.mpf(10) ** -300, mp.mpf(1))
    except ValueError:
        return None


def main():
    if mp.__version__ != MPMATH:
        sys.exit(f"special_vectors.py: wants mpmath {MPMATH}, has {mp.__version__}")
    points_gamma()
    points_lgamma()
    points_digamma()
    points_beta()
    points_erf()
    points_erfinv()
    points_bessel()
    points_incomplete()
    sys.stdout.write(f"# mpmath {MPMATH} at 50 digits: scripts/special_vectors.py\n")
    sys.stdout.write("\n".join(LINES) + "\n")


if __name__ == "__main__":
    main()
