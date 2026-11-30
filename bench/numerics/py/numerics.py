#!/usr/bin/env python3
"""The numerics benchmark in NumPy and SciPy (docs/numerics.md, step 4):
the cases of bench/numerics/deox/numerics.dx on the same inputs.

    numerics.py check            the results
    numerics.py bench MS         each case's seconds an operation
    numerics.py info             the versions, and the BLAS NumPy calls

The linear algebra is NumPy's: a @ b, a @ x, numpy.linalg.solve and
numpy.linalg.eigh. The ODE cases are scipy.integrate.solve_ivp with
RK45 and, given the Jacobian, Radau. SciPy has no fixed-step RK4, so
that case has no line here.
"""

import sys
import time

import numpy as np
import scipy
from scipy.integrate import solve_ivp


def matrix(n, kind=""):
    i = np.arange(n).reshape(-1, 1)
    j = np.arange(n).reshape(1, -1)
    e = ((i * 37 + j * 11 + 5) % 101) / 101.0 - 0.5
    et = ((j * 37 + i * 11 + 5) % 101) / 101.0 - 0.5
    if kind == "sym":
        return e + et
    if kind == "t":
        return np.ascontiguousarray(et)
    if kind == "dom":
        return e + n * np.eye(n)
    return e


def vector(n):
    return ((np.arange(n) * 37 + 3 * 11 + 5) % 101) / 101.0 - 0.5


MU = 0.012277471
ARENSTORF_T = 17.0652165601579625588917206249
ARENSTORF_Y0 = [0.994, 0.0, 0.0, -2.00158510637908252240537862224]


def arenstorf(t, y):
    x, yy, vx, vy = y
    a, b = x + MU, x - 1.0 + MU
    d1 = (a * a + yy * yy) ** 1.5
    d2 = (b * b + yy * yy) ** 1.5
    return [vx, vy, x + 2.0 * vy - (1.0 - MU) * a / d1 - MU * b / d2, yy - 2.0 * vx - (1.0 - MU) * yy / d1 - MU * yy / d2]


def lorenz(t, y):
    return [10.0 * (y[1] - y[0]), y[0] * (28.0 - y[2]) - y[1], y[0] * y[1] - 8.0 / 3.0 * y[2]]


def robertson(t, y):
    a, b, c = y
    return [-0.04 * a + 1e4 * b * c, 0.04 * a - 1e4 * b * c - 3e7 * b * b, 3e7 * b * b]


def robertson_jac(t, y):
    a, b, c = y
    return [[-0.04, 1e4 * c, 1e4 * b], [0.04, -1e4 * c - 6e7 * b, -1e4 * b], [0.0, 6e7 * b, 0.0]]


def vdp(t, y):
    return [y[1], 1000.0 * (1.0 - y[0] ** 2) * y[1] - y[0]]


def vdp_jac(t, y):
    return [[0.0, 1.0], [-2000.0 * y[0] * y[1] - 1.0, 1000.0 * (1.0 - y[0] ** 2)]]


ODE = {
    "arenstorf-6": (arenstorf, None, "RK45", ARENSTORF_T, ARENSTORF_Y0, 1e-6, 1e-9),
    "arenstorf-10": (arenstorf, None, "RK45", ARENSTORF_T, ARENSTORF_Y0, 1e-10, 1e-12),
    "lorenz": (lorenz, None, "RK45", 20.0, [1.0, 1.0, 1.0], 1e-8, 1e-10),
    "robertson": (robertson, robertson_jac, "Radau", 1e11, [1.0, 0.0, 0.0], 1e-6, 1e-10),
    "vdp": (vdp, vdp_jac, "Radau", 3000.0, [2.0, 0.0], 1e-6, 1e-9),
}

CASES = [("gemm", 64), ("gemm", 256), ("gemm", 1024), ("gemv", 1024), ("gemv", 4096),
         ("solve", 256), ("solve", 1024), ("eigh", 128), ("eigh", 512)] + [(k, 0) for k in ODE]


def inputs(name, n):
    """A linear algebra case's inputs, built before its clock starts."""
    return {
        "gemm": lambda: (matrix(n), matrix(n, "t")),
        "gemv": lambda: (matrix(n), vector(n)),
        "solve": lambda: (matrix(n, "dom"), np.ones(n)),
        "eigh": lambda: (matrix(n, "sym"), None),
    }.get(name, lambda: (None, None))()


def once(name, n, inp):
    """The numbers check prints, the steps and the evaluations."""
    a, b = inp
    if name == "gemm":
        c = a @ b
        return [c.sum(), c[0, 0], c[-1, -1]], 0, 0
    if name == "gemv":
        y = a @ b
        return [y.sum(), y[0], y[-1]], 0, 0
    if name == "solve":
        x = np.linalg.solve(a, b)
        return [x.sum(), x[0], x[-1]], 0, 0
    if name == "eigh":
        w = np.linalg.eigh(a)[0]
        return [w.sum(), w[0], w[-1]], 0, 0
    fun, jac, method, t1, y0, rtol, atol = ODE[name]
    kw = {"jac": jac} if jac else {}
    s = solve_ivp(fun, (0.0, t1), y0, method=method, rtol=rtol, atol=atol, **kw)
    assert s.success, s.message
    return list(s.y[:, -1]), len(s.t) - 1, s.nfev


def main():
    mode = sys.argv[1] if len(sys.argv) > 1 else "check"
    if mode == "info":
        cfg = np.show_config(mode="dicts")
        blas = cfg["Build Dependencies"]["blas"]
        print(f"numpy {np.__version__} scipy {scipy.__version__} python {sys.version.split()[0]}")
        print(f"blas {blas.get('name')} {blas.get('version')}")
        return
    budget = float(sys.argv[2]) / 1000.0 if len(sys.argv) > 2 else 0.3
    for name, n in CASES:
        if mode == "check":
            out, steps, evals = once(name, n, inputs(name, n))
            print(f"{name} {n} " + " ".join(f"{float(v)!r}" for v in out) + f" {steps} {evals}")
            continue
        inp = inputs(name, n)
        best, start, iters = float("inf"), time.perf_counter(), 0
        while iters == 0 or time.perf_counter() - start < budget:
            t0 = time.perf_counter()
            _, steps, evals = once(name, n, inp)
            best = min(best, time.perf_counter() - t0)
            iters += 1
        print(f"{name} {n} {best:.6g} {steps} {evals}")


if __name__ == "__main__":
    main()
