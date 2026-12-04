#!/usr/bin/env python3
"""Write quad.txt: SciPy's integrals that std/quad's scipy_test.dx
compares with.

Run with SciPy 1.16.3, NumPy 2.3.5 and mpmath 1.3.0:

    /tmp/quad-ref/bin/python quad.py > quad.txt

Each case names an integrand that scipy_test.dx defines the same way,
its interval, either end possibly infinite, and the tolerances and
limit; SciPy's QUADPACK gives the value, its error estimate, the
evaluations, the pieces and QUADPACK's ier, read from the wrappers
quad calls (_qagse on a finite interval, _qagie on an infinite one),
and mpmath the exact value to 30 digits where there is one.

The rules' nodes and weights are mpmath's, each node found by findroot
on mpmath.legendre from the asymptotic guess and its weight 2 / ((1 -
x^2) P_n'(x)^2), rounded to f64; SciPy's roots_legendre is not the
reference for them, as its weights are 1e-12 off at n = 50 and 1e-11
at 100. fixed_quad's sums are SciPy's, with those weights. Floats are
printed by repr, which reads back to the same f64.
"""

import math
import struct
import sys

import mpmath
import numpy as np
import scipy
from scipy.integrate import _quadpack, fixed_quad

mpmath.mp.dps = 30

# The integrands, as scipy_test.dx's integrand() writes them.
F = {
    "poly": lambda x: x * x * x * x - 2.0 * x,
    "exp": lambda x: math.exp(x),
    "osc": lambda x: math.cos(30.0 * x),
    "peak": lambda x: 1.0 / ((x - 0.3) * (x - 0.3) + 1e-4),
    "invsqrt": lambda x: 1.0 / math.sqrt(x),
    "log": lambda x: math.log(x),
    "pow09": lambda x: math.pow(x, -0.9),
    "pow099": lambda x: math.pow(x, -0.99),
    "pow15": lambda x: math.pow(x, -1.5),
    "gauss": lambda x: math.exp(-x * x),
    "lorentz": lambda x: 1.0 / (1.0 + x * x),
    "decay": lambda x: math.exp(-x),
    "square": lambda x: x * x,
    "inv": lambda x: 1.0 / x,
    "heavy": lambda x: 1.0 / abs(x - 1.0 / 3.0),
}

# The families of the sweep, as scipy_test.dx's family() writes them,
# each over its parameters, the interval [0, 1] unless IV says, at three
# tolerances and two limits: endpoint and interior singularities,
# oscillation, integrands symmetric about the middle, whose two halves
# tie in error, peaks, and infinite intervals, to reach QUADPACK's
# branches that the cases above do not.
def family(name, p):
    return {
        "pow": lambda x: math.pow(x, p),
        "logpow": lambda x: math.pow(x, p) * math.log(x),
        "osc": lambda x: math.cos(p * x),
        "sym": lambda x: math.cos(p * (x - 0.5)),
        "peak": lambda x: 1.0 / ((x - p) * (x - p) + 1e-4),
        "invabs": lambda x: 1.0 / math.sqrt(abs(x - p)),
        "decay": lambda x: math.exp(-p * x) / math.sqrt(x),
        "lorentz": lambda x: 1.0 / (1.0 + (p * x) * (p * x)),
        "sinc": lambda x: math.sin(p * x) / x,
    }[name]


SWEEP = {
    "pow": [-0.99, -0.95, -0.9, -0.75, -0.5, -0.25, 0.5, 1.5],
    "logpow": [-0.9, -0.5, 0.0, 0.5],
    "osc": [10.0, 50.0, 200.0],
    "sym": [10.0, 50.0, 200.0],
    "peak": [0.3, 1.0 / 3.0, 0.5, 0.7071],
    "invabs": [0.3, 1.0 / 3.0, 0.7071],
    "decay": [0.5, 1.0, 5.0],
    "lorentz": [1.0, 10.0],
    "sinc": [1.0, 3.0],
}
IV = {"decay": (0.0, math.inf), "lorentz": (-math.inf, math.inf), "sinc": (1.0, math.inf)}
# Two more, found by a wider sweep of 2,976 integrals: the only ones in
# it where the epsilon algorithm's test for an irregular table (sinc)
# and the count of rounding steps before ier 2 (peak) decide the
# result.
EXTRA = [("sinc", 3.608, 1e-14, 500), ("peak", 0.34327, 1e-14, 50)]

M = mpmath.mpf
EXACT = {
    "poly": lambda a, b: M(32) / 5 - 4,
    "exp": lambda a, b: mpmath.exp(M(b)) - mpmath.exp(M(a)) if a != -math.inf else mpmath.exp(M(b)),
    "osc": lambda a, b: mpmath.sin(30) / 30,
    "peak": lambda a, b: 100 * (mpmath.atan(70) + mpmath.atan(30)),
    "invsqrt": lambda a, b: M(2),
    "log": lambda a, b: M(-1),
    "pow09": lambda a, b: M(10),
    "gauss": lambda a, b: mpmath.sqrt(mpmath.pi) if a == -math.inf else mpmath.sqrt(mpmath.pi) / 2,
    "lorentz": lambda a, b: mpmath.pi,
    "decay": lambda a, b: M(1),
    "square": lambda a, b: (M(b) ** 3 - M(a) ** 3) / 3,
}

D = (1.49e-8, 1.49e-8)
T = (1e-12, 1e-12)
CASES = [
    # name, integrand, a, b, (epsabs, epsrel), limit
    ("poly", "poly", 0.0, 2.0, D, 50),
    ("exp", "exp", 0.0, 1.0, D, 50),
    ("osc", "osc", 0.0, 1.0, D, 50),
    ("osc_tight", "osc", 0.0, 1.0, T, 50),
    ("peak", "peak", 0.0, 1.0, D, 50),
    ("peak_tight", "peak", 0.0, 1.0, T, 50),
    ("invsqrt", "invsqrt", 0.0, 1.0, D, 50),
    ("invsqrt_tight", "invsqrt", 0.0, 1.0, T, 50),
    ("log", "log", 0.0, 1.0, D, 50),
    ("log_tight", "log", 0.0, 1.0, T, 50),
    ("pow09", "pow09", 0.0, 1.0, D, 50),
    ("pow09_tight", "pow09", 0.0, 1.0, T, 50),
    ("gauss", "gauss", -math.inf, math.inf, D, 50),
    ("gauss_tight", "gauss", -math.inf, math.inf, T, 50),
    ("halfgauss", "gauss", 0.0, math.inf, D, 50),
    ("lorentz", "lorentz", -math.inf, math.inf, D, 50),
    ("lorentz_tight", "lorentz", -math.inf, math.inf, T, 50),
    ("decay", "decay", 0.0, math.inf, D, 50),
    ("decay_tight", "decay", 0.0, math.inf, T, 50),
    ("left", "exp", -math.inf, 0.0, D, 50),
    ("flipped", "square", 3.0, 0.0, D, 50),
    # QUADPACK's errors, ier 1 to 5.
    ("limit", "inv", 0.0, 1.0, D, 50),
    ("roundoff", "exp", 0.0, 1.0, (1e-14, 1e-14), 50),
    ("bad", "heavy", 0.0, 1.0, D, 50),
    ("noconv", "pow099", 0.0, 1.0, (1e-14, 1e-14), 50),
    ("divergent", "pow15", 0.0, 1.0, D, 50),
]


def num(x):
    return repr(float(x))


M64 = (1 << 64) - 1


def mix(v):
    # splitmix64's finalizer of an f64's bits.
    z = (struct.unpack("<Q", struct.pack("<d", v))[0] + 0x9E3779B97F4A7C15) & M64
    z = ((z ^ (z >> 30)) * 0xBF58476D1CE4E5B9) & M64
    z = ((z ^ (z >> 27)) * 0x94D049BB133111EB) & M64
    return z ^ (z >> 31)


def quadpack(f, a, b, epsabs, epsrel, limit):
    # As scipy.integrate.quad: b < a flips, finite to _qagse, the rest
    # to _qagie with its bound and inf. Also the sum, mod 2^64, of
    # mix() of every value f returned: scipy_test.dx sums its own, and
    # where the two differ the platform's libm has given other bits.
    seen = [0]
    g0 = f

    def f(x):
        y = g0(x)
        seen[0] = (seen[0] + mix(y)) & M64
        return y

    flip = b < a
    a, b = min(a, b), max(a, b)
    if a != -math.inf and b != math.inf:
        r = _quadpack._qagse(f, a, b, (), 1, epsabs, epsrel, limit)
    else:
        if a == -math.inf and b == math.inf:
            bound, inf = 0.0, 2
        elif b == math.inf:
            bound, inf = a, 1
        else:
            bound, inf = b, -1
        r = _quadpack._qagie(f, bound, inf, (), 1, epsabs, epsrel, limit)
    value, err, info, ier = r
    if flip:
        value = -value
    # As a signed 64-bit integer, which the test reads with parse_int.
    h = seen[0] - (1 << 64) if seen[0] >= 1 << 63 else seen[0]
    return value, err, info["neval"], info["last"], ier, h


def exact_rule(n):
    with mpmath.workdps(40):
        xs, ws = [], []
        for i in range(n):
            guess = mpmath.cos(mpmath.pi * (i + mpmath.mpf(3) / 4) / (n + mpmath.mpf(1) / 2))
            if n % 2 == 1 and i == n // 2:
                z = mpmath.mpf(0)
            else:
                z = mpmath.findroot(lambda t: mpmath.legendre(n, t), guess, solver="newton",
                                    df=lambda t: n * (t * mpmath.legendre(n, t) - mpmath.legendre(n - 1, t)) / (t * t - 1))
            dp = n * (z * mpmath.legendre(n, z) - mpmath.legendre(n - 1, z)) / (z * z - 1)
            xs.append(z)
            ws.append(2 / ((1 - z * z) * dp * dp))
        xs, ws = xs[::-1], ws[::-1]
        # Each root once: ascending, and the weights summing to 2.
        assert all(xs[i] < xs[i + 1] for i in range(n - 1)), n
        assert abs(sum(ws) - 2) < mpmath.mpf(10) ** -35, n
        return xs, ws


def main():
    print(f"# scipy {scipy.__version__} numpy {np.__version__} mpmath {mpmath.__version__}, by quad.py")
    for name, fn, a, b, (epsabs, epsrel), limit in CASES:
        v, e, neval, last, ier, h = quadpack(F[fn], a, b, epsabs, epsrel, limit)
        print(f"case {name} {fn} {num(a)} {num(b)} {num(epsabs)} {num(epsrel)} {limit}")
        print(f"scipy {num(v)} {num(e)} {neval} {last} {ier} {h}")
        if fn in EXACT and ier == 0:
            x = EXACT[fn](a, b)
            if b < a:
                x = -EXACT[fn](b, a)
            print(f"exact {num(x)}")
        print("end")
    for name, ps in SWEEP.items():
        a, b = IV.get(name, (0.0, 1.0))
        for p in ps:
            for eps in (1.49e-8, 1e-10, 1e-13):
                for limit in (50, 200):
                    v, e, neval, last, ier, h = quadpack(family(name, p), a, b, eps, eps, limit)
                    print(f"sweep {name} {num(p)} {num(a)} {num(b)} {num(eps)} {limit} {num(v)} {num(e)} {neval} {last} {ier} {h}")
    for name, p, eps, limit in EXTRA:
        a, b = IV.get(name, (0.0, 1.0))
        v, e, neval, last, ier, h = quadpack(family(name, p), a, b, eps, eps, limit)
        print(f"sweep {name} {num(p)} {num(a)} {num(b)} {num(eps)} {limit} {num(v)} {num(e)} {neval} {last} {ier} {h}")
    for n in list(range(1, 21)) + [32, 50, 64, 100]:
        x, w = exact_rule(n)
        print(f"rule {n}")
        print("x " + " ".join(num(v) for v in x))
        print("w " + " ".join(num(v) for v in w))
        print("end")
    for fn, a, b in (("exp", 0.0, 1.0), ("osc", 0.0, 1.0), ("peak", 0.0, 1.0), ("poly", 0.0, 2.0)):
        f = F[fn]
        out = [num(fixed_quad(np.vectorize(f), a, b, n=n)[0]) for n in (1, 5, 10, 20, 50)]
        print(f"fixed {fn} {num(a)} {num(b)} " + " ".join(out))


if __name__ == "__main__":
    sys.exit(main())
