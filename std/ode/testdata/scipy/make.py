#!/usr/bin/env python3
"""Write scipy.txt: SciPy's solutions of the problems std/ode's
scipy_test.dx compares with.

Run with SciPy 1.16.3 and NumPy 2.3.5, the versions scipy.txt was
written with:

    uv venv /tmp/ode-ref && uv pip install -p /tmp/ode-ref scipy==1.16.3 numpy==2.3.5
    /tmp/ode-ref/bin/python make.py > scipy.txt

Each case solves one problem with solve_ivp and dense_output, a
Jacobian given for Radau so that the same algorithm runs on both sides,
and prints the counts, the number of steps, the state at the end, and
the state from the interpolant at ten times in the span. Floats are
printed by repr, which reads back to the same f64.
"""

import sys

import numpy as np
import scipy
from scipy.integrate import solve_ivp

MU = 0.012277471


def arenstorf(t, y):
    x, yy, vx, vy = y
    d1 = ((x + MU) ** 2 + yy ** 2) ** 1.5
    d2 = ((x - 1 + MU) ** 2 + yy ** 2) ** 1.5
    return [
        vx,
        vy,
        x + 2 * vy - (1 - MU) * (x + MU) / d1 - MU * (x - 1 + MU) / d2,
        yy - 2 * vx - (1 - MU) * yy / d1 - MU * yy / d2,
    ]


def lorenz(t, y):
    return [10.0 * (y[1] - y[0]), y[0] * (28.0 - y[2]) - y[1], y[0] * y[1] - 8.0 / 3.0 * y[2]]


def robertson(t, y):
    a, b, c = y
    return [-0.04 * a + 1e4 * b * c, 0.04 * a - 1e4 * b * c - 3e7 * b * b, 3e7 * b * b]


def robertson_jac(t, y):
    a, b, c = y
    return [
        [-0.04, 1e4 * c, 1e4 * b],
        [0.04, -1e4 * c - 6e7 * b, -1e4 * b],
        [0.0, 6e7 * b, 0.0],
    ]


def vdp(t, y):
    return [y[1], 1000.0 * (1 - y[0] ** 2) * y[1] - y[0]]


def vdp_jac(t, y):
    return [[0.0, 1.0], [-2000.0 * y[0] * y[1] - 1.0, 1000.0 * (1 - y[0] ** 2)]]


ARENSTORF_T = 17.0652165601579625588917206249
ARENSTORF_Y0 = [0.994, 0.0, 0.0, -2.00158510637908252240537862224]

CASES = [
    ("arenstorf", "RK45", arenstorf, None, ARENSTORF_T, ARENSTORF_Y0, 1e-6, 1e-9),
    ("arenstorf", "RK45", arenstorf, None, ARENSTORF_T, ARENSTORF_Y0, 1e-10, 1e-12),
    ("lorenz", "RK45", lorenz, None, 5.0, [1.0, 1.0, 1.0], 1e-8, 1e-10),
    ("robertson", "Radau", robertson, robertson_jac, 1e5, [1.0, 0.0, 0.0], 1e-6, 1e-10),
    ("vdp", "Radau", vdp, vdp_jac, 3000.0, [2.0, 0.0], 1e-6, 1e-9),
]


def floats(xs):
    return " ".join(repr(float(x)) for x in xs)


def main():
    out = sys.stdout
    out.write(f"# scipy {scipy.__version__} numpy {np.__version__}, by make.py\n")
    for name, method, fun, jac, t1, y0, rtol, atol in CASES:
        kw = {"jac": jac} if jac is not None else {}
        sol = solve_ivp(fun, (0.0, t1), y0, method=method, rtol=rtol, atol=atol, dense_output=True, **kw)
        assert sol.success, (name, method, sol.message)
        out.write(f"case {name} {method} {rtol!r} {atol!r} {t1!r}\n")
        out.write(f"y0 {floats(y0)}\n")
        out.write(f"steps {len(sol.t) - 1}\n")
        out.write(f"nfev {sol.nfev}\n")
        out.write(f"njev {sol.njev}\n")
        out.write(f"nlu {sol.nlu}\n")
        out.write(f"last {floats(sol.y[:, -1])}\n")
        for k in range(1, 11):
            t = t1 * k / 10
            out.write(f"at {t!r} {floats(sol.sol(t))}\n")
        out.write("end\n")


if __name__ == "__main__":
    main()
