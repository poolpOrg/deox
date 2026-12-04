#!/usr/bin/env python3
"""Write solve.txt: SciPy's sparse solutions of the systems
std/linalg/sparse's scipy_solve_test.dx compares with.

Run with SciPy 1.16.3 and NumPy 2.3.5, as make.py:

    /tmp/sparse-ref/bin/python solve.py > solve.txt

Each case gives a square matrix A by its CSR arrays and a right-hand
side b, and SciPy's results: x from splu, the fill of splu's L and U
under the MMD_AT_PLUS_A and the COLAMD orderings, and for each
iterative solver and preconditioner the iterations its callback
counted and the solution, at rtol 1e-10. Jacobi is b / diag(A); ILU(0)
is computed here, as SciPy has none, by the IKJ order on A's pattern.
Floats are printed by repr, which reads back to the same f64.
"""

import sys

import numpy as np
import scipy
import scipy.sparse as sp
import scipy.sparse.linalg as spla


def line(key, xs):
    print(key + "".join(" " + (repr(float(x)) if isinstance(x, (float, np.floating)) else str(int(x))) for x in xs))


def laplacian(m):
    rows, cols, vals = [], [], []
    for r in range(m):
        for c in range(m):
            k = r * m + c
            rows.append(k); cols.append(k); vals.append(4.0)
            for dr, dc in ((-1, 0), (1, 0), (0, -1), (0, 1)):
                rr, cc = r + dr, c + dc
                if 0 <= rr < m and 0 <= cc < m:
                    rows.append(k); cols.append(rr * m + cc); vals.append(-1.0)
    return sp.csr_matrix((vals, (rows, cols)), shape=(m * m, m * m))


def convection_diffusion(m, beta):
    # -Δu + beta u_x by upwind differences on an m by m grid, h = 1/(m+1).
    h = 1.0 / (m + 1)
    rows, cols, vals = [], [], []
    for r in range(m):
        for c in range(m):
            k = r * m + c
            rows.append(k); cols.append(k); vals.append(4.0 + beta * h)
            for dr, dc, w in ((-1, 0, -1.0), (1, 0, -1.0), (0, -1, -1.0 - beta * h), (0, 1, -1.0)):
                rr, cc = r + dr, c + dc
                if 0 <= rr < m and 0 <= cc < m:
                    rows.append(k); cols.append(rr * m + cc); vals.append(w)
    return sp.csr_matrix((vals, (rows, cols)), shape=(m * m, m * m))


def circuit(n, rng):
    # An unsymmetric pattern, a few couplings a row, strongly diagonal.
    a = sp.random(n, n, density=3.0 / n, random_state=rng, format="lil")
    a = a.tocsr()
    a.data = rng.standard_normal(a.nnz)
    d = np.abs(a).sum(axis=1).A1 + 1.0
    return (a + sp.diags(d)).tocsr()


def ilu0(a):
    a = a.tocsr().copy()
    a.sort_indices()
    n = a.shape[0]
    ptr, idx, val = a.indptr, a.indices, a.data
    diag = [ptr[i] + list(idx[ptr[i]:ptr[i + 1]]).index(i) for i in range(n)]
    for i in range(n):
        where = {idx[p]: p for p in range(ptr[i], ptr[i + 1])}
        for p in range(ptr[i], diag[i]):
            k = idx[p]
            val[p] = val[p] / val[diag[k]]
            for q in range(diag[k] + 1, ptr[k + 1]):
                w = where.get(idx[q])
                if w is not None:
                    val[w] -= val[p] * val[q]
    lower = sp.tril(a, -1, format="csr") + sp.identity(n, format="csr")
    upper = sp.triu(a, 0, format="csr")

    def solve(r):
        z = spla.spsolve_triangular(lower, r, lower=True)
        return spla.spsolve_triangular(upper, z, lower=False)

    return spla.LinearOperator(a.shape, matvec=solve)


def iterate(name, method, a, b, m):
    count = [0]

    def cb(_):
        count[0] += 1

    if method == "cg":
        x, info = spla.cg(a, b, rtol=1e-10, M=m, callback=cb)
    else:
        x, info = spla.gmres(a, b, rtol=1e-10, M=m, callback=cb, callback_type="pr_norm")
    assert info == 0, (name, method, info)
    line(f"{method}_{name}_it", [count[0]])
    line(f"{method}_{name}_x", x)


def case(name, a, rng, spd):
    a = a.tocsr()
    a.sort_indices()
    n = a.shape[0]
    b = rng.standard_normal(n)
    print(f"case {name} {n}")
    line("a_ptr", a.indptr)
    line("a_idx", a.indices)
    line("a_val", a.data)
    line("b", b)
    lu = spla.splu(a.tocsc(), permc_spec="MMD_AT_PLUS_A")
    line("x", lu.solve(b))
    line("nnz_mmd", [lu.L.nnz + lu.U.nnz])
    lc = spla.splu(a.tocsc(), permc_spec="COLAMD")
    line("nnz_colamd", [lc.L.nnz + lc.U.nnz])
    d = a.diagonal()
    jacobi = spla.LinearOperator(a.shape, matvec=lambda r: r / d)
    methods = ["cg", "gmres"] if spd else ["gmres"]
    for method in methods:
        iterate("none", method, a, b, None)
        iterate("jacobi", method, a, b, jacobi)
        iterate("ilu0", method, a, b, ilu0(a))
    print("end")


def main():
    print(f"# scipy {scipy.__version__} numpy {np.__version__}, by solve.py")
    rng = np.random.default_rng(5573)
    case("laplacian", laplacian(20), rng, True)
    case("convection", convection_diffusion(20, 40.0), rng, False)
    case("circuit", circuit(300, rng), rng, False)


if __name__ == "__main__":
    sys.exit(main())
