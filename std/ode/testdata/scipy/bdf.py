#!/usr/bin/env python3
"""Write bdf.txt: SciPy's BDF solutions of the problems std/ode's
bdf_test.dx compares with.

Run with SciPy 1.16.3 and NumPy 2.3.5, as make.py:

    /tmp/ode-ref/bin/python bdf.py > bdf.txt

Robertson and Van der Pol with their dense Jacobians, and the 1-D
Brusselator of Hairer and Wanner (II, section IV.10) on N = 500 points,
n = 1000 unknowns interleaved as u0, v0, u1, v1, ..., with its sparse
Jacobian given, and again with only its pattern, which SciPy fills by
differences in groups of columns. Each case prints the counts, the
state at the end and from the interpolant at ten times, of a large
state every 50th component. Floats are printed by repr.
"""

import sys

import numpy as np
import scipy
import scipy.sparse as sp
from scipy.integrate import solve_ivp


def robertson(t, y):
    a, b, c = y
    return [-0.04 * a + 1e4 * b * c, 0.04 * a - 1e4 * b * c - 3e7 * b * b, 3e7 * b * b]


def robertson_jac(t, y):
    a, b, c = y
    return [[-0.04, 1e4 * c, 1e4 * b], [0.04, -1e4 * c - 6e7 * b, -1e4 * b], [0.0, 6e7 * b, 0.0]]


def vdp(t, y):
    return [y[1], 1000.0 * (1 - y[0] ** 2) * y[1] - y[0]]


def vdp_jac(t, y):
    return [[0.0, 1.0], [-2000.0 * y[0] * y[1] - 1.0, 1000.0 * (1 - y[0] ** 2)]]


N = 500
ALPHA = 0.02
K = ALPHA * (N + 1) ** 2


def bruss(t, y):
    u, v = y[0::2], y[1::2]
    up = np.concatenate(([1.0], u, [1.0]))
    vp = np.concatenate(([3.0], v, [3.0]))
    du = 1.0 + u * u * v - 4.0 * u + K * (up[:-2] - 2.0 * u + up[2:])
    dv = 3.0 * u - u * u * v + K * (vp[:-2] - 2.0 * v + vp[2:])
    out = np.empty_like(y)
    out[0::2], out[1::2] = du, dv
    return out


def bruss_pattern():
    n = 2 * N
    rows, cols = [], []
    for i in range(N):
        for r, cs in ((2 * i, (2 * i - 2, 2 * i, 2 * i + 1, 2 * i + 2)), (2 * i + 1, (2 * i - 1, 2 * i, 2 * i + 1, 2 * i + 3))):
            for c in cs:
                if 0 <= c < n:
                    rows.append(r); cols.append(c)
    return sp.csr_matrix((np.ones(len(rows)), (rows, cols)), shape=(n, n))


def bruss_jac(t, y):
    n = 2 * N
    u, v = y[0::2], y[1::2]
    rows, cols, vals = [], [], []
    for i in range(N):
        ru, rv = 2 * i, 2 * i + 1
        for c, val in ((2 * i - 2, K), (2 * i, 2 * u[i] * v[i] - 4.0 - 2 * K), (2 * i + 1, u[i] * u[i]), (2 * i + 2, K)):
            if 0 <= c < n:
                rows.append(ru); cols.append(c); vals.append(val)
        for c, val in ((2 * i - 1, K), (2 * i, 3.0 - 2 * u[i] * v[i]), (2 * i + 1, -u[i] * u[i] - 2 * K), (2 * i + 3, K)):
            if 0 <= c < n:
                rows.append(rv); cols.append(c); vals.append(val)
    return sp.csc_matrix((vals, (rows, cols)), shape=(n, n))


def bruss_y0():
    x = np.arange(1, N + 1) / (N + 1)
    y = np.empty(2 * N)
    y[0::2] = 1.0 + np.sin(2 * np.pi * x)
    y[1::2] = 3.0
    return y


def floats(xs):
    return " ".join(repr(float(x)) for x in xs)


CASES = [
    ("robertson", robertson, {"jac": robertson_jac}, 1e5, [1.0, 0.0, 0.0], 1e-6, 1e-10, 1),
    ("vdp", vdp, {"jac": vdp_jac}, 3000.0, [2.0, 0.0], 1e-6, 1e-9, 1),
    ("bruss_jac", bruss, {"jac": bruss_jac}, 10.0, None, 1e-6, 1e-9, 50),
    ("bruss_pattern", bruss, {"jac_sparsity": bruss_pattern()}, 10.0, None, 1e-6, 1e-9, 50),
]


def main():
    out = sys.stdout
    out.write(f"# scipy {scipy.__version__} numpy {np.__version__}, by bdf.py\n")
    for name, fun, kw, t1, y0, rtol, atol, every in CASES:
        y0 = bruss_y0() if y0 is None else y0
        sol = solve_ivp(fun, (0.0, t1), y0, method="BDF", rtol=rtol, atol=atol, dense_output=True, **kw)
        assert sol.success, (name, sol.message)
        out.write(f"case {name} BDF {rtol!r} {atol!r} {t1!r} {len(y0)} {every}\n")
        out.write(f"steps {len(sol.t) - 1}\n")
        out.write(f"nfev {sol.nfev}\n")
        out.write(f"njev {sol.njev}\n")
        out.write(f"nlu {sol.nlu}\n")
        out.write(f"last {floats(sol.y[::every, -1])}\n")
        for k in range(1, 11):
            t = t1 * k / 10
            out.write(f"at {t!r} {floats(sol.sol(t)[::every])}\n")
        out.write("end\n")


if __name__ == "__main__":
    main()
