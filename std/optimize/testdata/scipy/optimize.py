#!/usr/bin/env python3
"""Write optimize.txt: SciPy's roots and minima that std/optimize's
scipy_test.dx compares with.

Run with SciPy 1.16.3 and NumPy 2.3.5:

    /tmp/opt-ref/bin/python optimize.py > optimize.txt

Each function below is written as scipy_test.dx writes it, operation
for operation, so that both evaluate the same numbers. Each line gives
the problem, SciPy's outcome (ok, nobracket, notconv, or MINPACK's
status), the point, f there and SciPy's counts:

- brentq: root, iterations, function_calls (full_output, disp off);
- bounded: minimize_scalar(method="bounded"): x, fun, nfev;
- nm and bfgs: minimize(method="Nelder-Mead" or "BFGS"), with or
  without the gradient: fun, nit, nfev, njev, x;
- hybr: root(method="hybr"), with or without the Jacobian: nfev, njev,
  x. SciPy's nfev counts two calls at x0 that its wrapper makes before
  MINPACK starts, and MINPACK's own count is two fewer;
- newton: Newton's method of std/optimize, which SciPy has not, in
  NumPy below: iterations, evaluations of f and of the Jacobian, x.

Floats are printed by repr, which reads back to the same f64.
"""

import math
import sys

import numpy as np
import scipy
from scipy.optimize import brentq, minimize, minimize_scalar, root

R2 = math.sqrt(2.0)
R3 = math.sqrt(3.0)

SCALAR = {
    "cosx": lambda x: math.cos(x) - x,
    "cubic": lambda x: x * x * x - 2.0 * x - 5.0,
    "sinhalf": lambda x: math.sin(x) - x / 2.0,
    "exp2": lambda x: math.exp(x) - 2.0,
    "aps3": lambda x: x * x * (x * x / 3.0 + R2 * math.sin(x)) - R3 / 18.0,
    "pow11": lambda x: 11.0 * math.pow(x, 11.0) - 1.0,
    "xexp": lambda x: x * math.exp(-x) - 0.1,
    "log": lambda x: math.log(x),
    "triple": lambda x: (x - 1.0) * (x - 1.0) * (x - 1.0),
    "atan": lambda x: math.atan(x) - 1.0,
    "linear": lambda x: x - 0.25,
    "quartic": lambda x: x * x * x * x - 3.0 * x * x * x + 2.0,
    "poly4": lambda x: (x - 2.0) * x * (x + 2.0) * (x + 2.0),
    "cos": lambda x: math.cos(x),
    "expsq": lambda x: math.exp(-x) + x * x,
    "absx": lambda x: abs(x - 0.3),
    "sin": lambda x: math.sin(x),
}


def rosen(x):
    s = 0.0
    for i in range(len(x) - 1):
        t = x[i + 1] - x[i] * x[i]
        u = 1.0 - x[i]
        s = s + 100.0 * t * t + u * u
    return s


def rosen_grad(x):
    n = len(x)
    g = [0.0] * n
    for i in range(n - 1):
        t = x[i + 1] - x[i] * x[i]
        g[i] = g[i] - 400.0 * x[i] * t - 2.0 * (1.0 - x[i])
        g[i + 1] = g[i + 1] + 200.0 * t
    return np.array(g)


def beale(x):
    a = 1.5 - x[0] + x[0] * x[1]
    b = 2.25 - x[0] + x[0] * x[1] * x[1]
    c = 2.625 - x[0] + x[0] * x[1] * x[1] * x[1]
    return a * a + b * b + c * c


def beale_grad(x):
    a = 1.5 - x[0] + x[0] * x[1]
    b = 2.25 - x[0] + x[0] * x[1] * x[1]
    c = 2.625 - x[0] + x[0] * x[1] * x[1] * x[1]
    g0 = 2.0 * a * (x[1] - 1.0) + 2.0 * b * (x[1] * x[1] - 1.0) + 2.0 * c * (x[1] * x[1] * x[1] - 1.0)
    g1 = 2.0 * a * x[0] + 2.0 * b * 2.0 * x[0] * x[1] + 2.0 * c * 3.0 * x[0] * x[1] * x[1]
    return np.array([g0, g1])


def himmel(x):
    a = x[0] * x[0] + x[1] - 11.0
    b = x[0] + x[1] * x[1] - 7.0
    return a * a + b * b


def himmel_grad(x):
    a = x[0] * x[0] + x[1] - 11.0
    b = x[0] + x[1] * x[1] - 7.0
    return np.array([4.0 * a * x[0] + 2.0 * b, 2.0 * a + 4.0 * b * x[1]])


def bowl(x):
    s = 0.0
    for i in range(len(x)):
        t = x[i] - (i + 1.0)
        s = s + t * t
    return s


def bowl_grad(x):
    return np.array([2.0 * (x[i] - (i + 1.0)) for i in range(len(x))])


MULTI = {"rosen": (rosen, rosen_grad), "beale": (beale, beale_grad),
         "himmel": (himmel, himmel_grad), "bowl": (bowl, bowl_grad)}


def sys_rosen(x):
    return [10.0 * (x[1] - x[0] * x[0]), 1.0 - x[0]]


def sys_rosen_j(x):
    return [[-20.0 * x[0], 10.0], [-1.0, 0.0]]


def sys_powell(x):
    a = x[1] - 2.0 * x[2]
    b = x[0] - x[3]
    return [x[0] + 10.0 * x[1], math.sqrt(5.0) * (x[2] - x[3]), a * a, math.sqrt(10.0) * b * b]


def sys_helical(x):
    th = math.atan(x[1] / x[0]) / (2.0 * math.pi)
    if x[0] < 0.0:
        th = th + 0.5
    return [10.0 * (x[2] - 10.0 * th), 10.0 * (math.sqrt(x[0] * x[0] + x[1] * x[1]) - 1.0), x[2]]


def sys_broyden(x):
    n = len(x)
    out = []
    for i in range(n):
        left = x[i - 1] if i > 0 else 0.0
        right = x[i + 1] if i + 1 < n else 0.0
        out.append((3.0 - 2.0 * x[i]) * x[i] - left - 2.0 * right + 1.0)
    return out


def sys_broyden_j(x):
    n = len(x)
    j = [[0.0] * n for _ in range(n)]
    for i in range(n):
        j[i][i] = 3.0 - 4.0 * x[i]
        if i > 0:
            j[i][i - 1] = -1.0
        if i + 1 < n:
            j[i][i + 1] = -2.0
    return j


def sys_trig(x):
    n = len(x)
    s = 0.0
    for v in x:
        s = s + math.cos(v)
    return [n - s + (i + 1.0) * (1.0 - math.cos(x[i])) - math.sin(x[i]) for i in range(n)]


SYSTEMS = {"rosen": (sys_rosen, sys_rosen_j), "powell": (sys_powell, None),
           "helical": (sys_helical, None), "broyden": (sys_broyden, sys_broyden_j),
           "trig": (sys_trig, None)}


def num(x):
    return repr(float(x))


def nums(xs):
    return " ".join(num(v) for v in xs)


def do_brentq(name, a, b, xtol, maxiter):
    f = SCALAR[name]
    try:
        x, r = brentq(f, a, b, xtol=xtol, maxiter=maxiter, full_output=True, disp=False)
    except ValueError:
        print(f"brentq {name} {num(a)} {num(b)} {num(xtol)} {maxiter} nobracket 0 0 0 0")
        return
    status = "ok" if r.converged else "notconv"
    print(f"brentq {name} {num(a)} {num(b)} {num(xtol)} {maxiter} {status} {num(x)} {num(f(x))} {r.iterations} {r.function_calls}")


def do_bounded(name, a, b, xatol, maxfun):
    m = minimize_scalar(SCALAR[name], bounds=(a, b), method="bounded", options={"xatol": xatol, "maxiter": maxfun})
    status = {0: "ok", 1: "notconv"}[m.status]
    print(f"bounded {name} {num(a)} {num(b)} {num(xatol)} {maxfun} {status} {num(m.x)} {num(m.fun)} {m.nfev}")


def do_nm(name, x0, adaptive=False, maxfev=0):
    opts = {"adaptive": adaptive}
    if maxfev:
        opts["maxfev"] = maxfev
    m = minimize(MULTI[name][0], x0, method="Nelder-Mead", options=opts)
    status = {0: "ok", 1: "notconv", 2: "notconv"}[m.status]
    print(f"nm {name} {len(x0)} {int(adaptive)} {maxfev} {nums(x0)} {status} {num(m.fun)} {m.nit} {m.nfev} {nums(m.x)}")


def do_bfgs(name, x0, grad):
    f, g = MULTI[name]
    m = minimize(f, x0, jac=g if grad else None, method="BFGS")
    status = {0: "ok", 1: "notconv", 2: "noprogress"}[m.status]
    print(f"bfgs {name} {len(x0)} {int(grad)} {nums(x0)} {status} {num(m.fun)} {m.nit} {m.nfev} {m.njev} {nums(m.x)}")


def do_hybr(name, x0, jac, maxfev=0):
    f, j = SYSTEMS[name]
    opts = {"maxfev": maxfev} if maxfev else {}
    s = root(f, x0, jac=j if jac else None, method="hybr", options=opts)
    njev = s.get("njev", 0)
    print(f"hybr {name} {len(x0)} {int(jac)} {maxfev} {nums(x0)} {s.status} {s.nfev} {njev} {nums(s.x)}")


def enorm(v):
    return math.sqrt(sum(a * a for a in v))


def newton(f, j, x0, xtol=1.49012e-8, max_iter=100):
    # std/optimize's Newton, step for step: J dx = -F, the step halved
    # while ||F|| does not fall by 1e-4 t of it, at most 30 times.
    n = len(x0)
    eps = math.sqrt(np.finfo(float).eps)
    x = list(x0)
    fx = f(x)
    nfev, njev, it = 1, 0, 0
    fnorm = enorm(fx)
    while fnorm != 0.0:
        if it >= max_iter:
            return "notconv", it, nfev, njev, x
        it += 1
        if j is not None:
            jm = np.array(j(x), dtype=float)
            njev += 1
        else:
            jm = np.zeros((n, n))
            for c in range(n):
                temp = x[c]
                h = eps * abs(temp)
                if h == 0.0:
                    h = eps
                x[c] = temp + h
                ft = f(x)
                x[c] = temp
                for r in range(n):
                    jm[r, c] = (ft[r] - fx[r]) / h
            nfev += n
        dx = np.linalg.solve(jm, -np.array(fx))
        t = 1.0
        tries = 0
        while True:
            xt = [x[i] + t * dx[i] for i in range(n)]
            ft = f(xt)
            nfev += 1
            tnorm = enorm(ft)
            if all(math.isfinite(v) for v in ft) and tnorm <= (1.0 - 1e-4 * t) * fnorm:
                break
            tries += 1
            if tries > 30:
                return "noprogress", it, nfev, njev, x
            t = t * 0.5
        step = t * enorm(dx)
        x, fx, fnorm = xt, ft, tnorm
        if step <= xtol * (xtol + enorm(x)):
            break
    return "ok", it, nfev, njev, x


def do_newton(name, x0, jac):
    f, j = SYSTEMS[name]
    status, it, nfev, njev, x = newton(f, j if jac else None, x0)
    print(f"newton {name} {len(x0)} {int(jac)} {nums(x0)} {status} {it} {nfev} {njev} {nums(x)}")


def main():
    print(f"# scipy {scipy.__version__} numpy {np.__version__}, by optimize.py")
    for name, a, b in [("cosx", 0.0, 1.0), ("cubic", 2.0, 3.0), ("sinhalf", math.pi / 2.0, math.pi),
                       ("exp2", 0.0, 2.0), ("aps3", 0.1, 1.0), ("pow11", 0.1, 1.0), ("xexp", 0.0, 1.0),
                       ("log", 0.5, 5.0), ("triple", 0.0, 1.5), ("atan", 0.0, 5.0), ("linear", 0.0, 1.0)]:
        for xtol in (2e-12, 1e-6):
            do_brentq(name, a, b, xtol, 100)
    do_brentq("cosx", 2.0, 3.0, 2e-12, 100)
    do_brentq("triple", 0.0, 1.5, 2e-12, 3)
    for name, a, b in [("poly4", 0.0, 3.0), ("cos", 3.0, 4.0), ("quartic", 0.0, 4.0), ("expsq", -1.0, 1.0),
                       ("absx", 0.0, 1.0), ("sin", 0.0, 10.0)]:
        for xatol in (1e-5, 1e-10):
            do_bounded(name, a, b, xatol, 500)
    do_bounded("cos", 3.0, 4.0, 1e-10, 5)
    for name, x0 in [("rosen", [-1.2, 1.0]), ("rosen", [1.3, 0.7, 0.8, 1.9, 1.2]), ("beale", [1.0, 1.0]),
                     ("himmel", [0.0, 0.0]), ("bowl", [0.0, 0.0, 0.0])]:
        do_nm(name, x0)
        do_nm(name, x0, adaptive=True)
        do_bfgs(name, x0, True)
        do_bfgs(name, x0, False)
    do_nm("rosen", [-1.2, 1.0], maxfev=40)
    for name, x0 in [("rosen", [-1.2, 1.0]), ("powell", [3.0, -1.0, 0.0, 1.0]), ("helical", [-1.0, 0.0, 0.0]),
                     ("broyden", [-1.0] * 6), ("trig", [0.2] * 5)]:
        do_hybr(name, x0, False)
        if SYSTEMS[name][1] is not None:
            do_hybr(name, x0, True)
    do_hybr("rosen", [-1.2, 1.0], False, maxfev=10)
    for name, x0 in [("rosen", [-1.2, 1.0]), ("helical", [-1.0, 0.0, 0.0]), ("broyden", [-1.0] * 6),
                     ("trig", [0.2] * 5)]:
        do_newton(name, x0, False)
        if SYSTEMS[name][1] is not None:
            do_newton(name, x0, True)


if __name__ == "__main__":
    sys.exit(main())
