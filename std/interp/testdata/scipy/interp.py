#!/usr/bin/env python3
"""Write interp.txt: SciPy's interpolants that std/interp's
scipy_test.dx compares with.

Run with SciPy 1.16.3 and NumPy 2.3.5:

    /tmp/interp-ref/bin/python interp.py > interp.txt

Each dataset gives its points; for each interpolant (linear, the PPoly
of the secants; pchip, PchipInterpolator; and CubicSpline with
not-a-knot, natural, clamped and given-slope ends) the values, first
and second derivatives at points across and beyond the data, the
integrals over five ranges, one of them reversed and one beyond the
ends, and the roots inside the data (PPoly.roots, extrapolate off).
Floats are printed by repr, which reads back to the same f64.
"""

import sys

import numpy as np
import scipy
from scipy.interpolate import CubicSpline, PchipInterpolator, PPoly


def num(x):
    return repr(float(x))


def nums(xs):
    return " ".join(num(v) for v in xs)


def datasets():
    rng = np.random.default_rng(5604)
    x = np.sort(rng.uniform(0.0, 2.0 * np.pi, 12))
    yield "sin", x, np.sin(x)
    x = np.linspace(-1.0, 1.0, 11)
    yield "runge", x, 1.0 / (1.0 + 25.0 * x * x)
    yield "steps", np.arange(10.0), np.array([0.0, 0.0, 0.0, 1.0, 1.0, 1.0, 3.0, 3.0, 3.0, 10.0])
    yield "edge3", np.array([0.0, 1.0, 1.1, 2.0]), np.array([0.0, 1.0, 0.5, 0.7])
    yield "edge0", np.array([0.0, 1.0, 2.0, 3.0]), np.array([0.0, 1.0, 5.0, 4.0])
    yield "two", np.array([1.0, 3.0]), np.array([2.0, -1.0])
    yield "three", np.array([0.0, 0.7, 2.0]), np.array([1.0, -0.5, 0.25])
    yield "four", np.array([-1.0, 0.0, 0.5, 2.0]), np.array([0.5, -0.25, 1.0, -2.0])


def interpolants(x, y):
    slopes = np.diff(y) / np.diff(x)
    yield "linear", PPoly(np.vstack([slopes, y[:-1]]), x)
    yield "pchip", PchipInterpolator(x, y)
    yield "notaknot", CubicSpline(x, y)
    yield "natural", CubicSpline(x, y, bc_type="natural")
    yield "clamped", CubicSpline(x, y, bc_type="clamped")
    yield "slopes", CubicSpline(x, y, bc_type=((1, 1.5), (1, -2.0)))


def main():
    print(f"# scipy {scipy.__version__} numpy {np.__version__}, by interp.py")
    for name, x, y in datasets():
        print(f"data {name} {len(x)}")
        print("x " + nums(x))
        print("y " + nums(y))
        lo, hi = x[0], x[-1]
        at = np.concatenate([np.linspace(lo - 1.0, hi + 1.0, 29), x])
        ranges = [(lo, hi), (lo - 1.0, hi + 1.0), (hi, lo),
                  (lo + 0.3 * (hi - lo), lo + 0.8 * (hi - lo)),
                  (lo + 0.05 * (hi - lo), lo + 0.06 * (hi - lo))]
        for kind, p in interpolants(x, y):
            print(f"kind {kind}")
            print("at " + nums(at))
            print("v " + nums(p(at)))
            print("d1 " + nums(p(at, 1)))
            print("d2 " + nums(p(at, 2)))
            print("int " + " ".join(f"{num(a)} {num(b)} {num(p.integrate(a, b))}" for a, b in ranges))
            r = p.roots(extrapolate=False)
            r = r[np.isfinite(r)]
            print("roots " + nums(np.unique(r)))
        print("end")


if __name__ == "__main__":
    sys.exit(main())
