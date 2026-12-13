#!/usr/bin/env python3
"""Write scipy.txt: SciPy's sparse formats and products of the matrices
std/linalg/sparse's scipy_test.dx compares with.

Run with SciPy 1.16.3 and NumPy 2.3.5, the versions scipy.txt was
written with:

    uv venv /tmp/sparse-ref && uv pip install -p /tmp/sparse-ref scipy==1.16.3 numpy==2.3.5
    /tmp/sparse-ref/bin/python make.py > scipy.txt

Each case gives a matrix A as triplets, in the order they are pushed,
a matrix B as triplets, a vector x and a dense D, and SciPy's results:
A as CSR and as CSC, A x, A B, A D and the transpose of A, each sparse
one as its three arrays with sorted indices. Repeated triplets have
values that are small integers, so that their sum is the same in any
order. Floats are printed by repr, which reads back to the same f64.
"""

import sys

import numpy as np
import scipy
import scipy.sparse as sp


def line(key, xs):
    print(key + "".join(" " + repr(float(x)) if isinstance(x, (float, np.floating)) else " " + str(int(x)) for x in xs))


def sparse_lines(key, m):
    m = m.tocsr() if key[-3:] != "csc" else m.tocsc()
    m.sort_indices()
    line(key + "_ptr", m.indptr)
    line(key + "_idx", m.indices)
    line(key + "_val", m.data)


def random_triplets(rng, rows, cols, density):
    n = int(rows * cols * density)
    i = rng.integers(0, rows, n)
    j = rng.integers(0, cols, n)
    v = rng.standard_normal(n)
    # Repeats of distinct positions with integer values are added below;
    # a random repeat of a float position is moved off it.
    seen = set()
    keep = []
    for k in range(n):
        if (i[k], j[k]) not in seen:
            seen.add((i[k], j[k]))
            keep.append(k)
    return list(i[keep]), list(j[keep]), list(v[keep])


def with_repeats(rng, rows, cols, i, j, v, count):
    # Integer-valued repeats at integer-valued places, pushed after.
    for _ in range(count):
        a, b = int(rng.integers(0, rows)), int(rng.integers(0, cols))
        if (a, b) in set(zip(i, j)):
            continue
        for _ in range(3):
            i.append(a)
            j.append(b)
            v.append(float(rng.integers(-4, 5)))
    return i, j, v


def laplacian(m):
    i, j, v = [], [], []
    for r in range(m):
        for c in range(m):
            k = r * m + c
            i.append(k); j.append(k); v.append(4.0)
            for dr, dc in ((-1, 0), (1, 0), (0, -1), (0, 1)):
                rr, cc = r + dr, c + dc
                if 0 <= rr < m and 0 <= cc < m:
                    i.append(k); j.append(rr * m + cc); v.append(-1.0)
    return i, j, v


def case(name, rows, cols, a, bcols, b, rng):
    ai, aj, av = a
    bi, bj, bv = b
    A = sp.coo_matrix((av, (ai, aj)), shape=(rows, cols))
    B = sp.coo_matrix((bv, (bi, bj)), shape=(cols, bcols))
    x = rng.standard_normal(cols)
    D = rng.standard_normal((cols, 3))
    print(f"case {name} {rows} {cols} {bcols}")
    line("a_i", ai)
    line("a_j", aj)
    line("a_v", av)
    line("b_i", bi)
    line("b_j", bj)
    line("b_v", bv)
    line("x", x)
    line("d", D.ravel())
    Ar = A.tocsr()
    sparse_lines("csr", Ar)
    sparse_lines("csc", A.tocsc())
    line("ax", Ar @ x)
    sparse_lines("ab", Ar @ B.tocsr())
    line("ad", (Ar @ D).ravel())
    sparse_lines("at", Ar.T.tocsr())
    print("end")


def main():
    print(f"# scipy {scipy.__version__} numpy {np.__version__}, by make.py")
    rng = np.random.default_rng(557)
    # By hand: unsorted, repeated, an explicit zero, an empty row and an
    # empty column.
    case("hand", 4, 5,
         ([2, 0, 2, 3, 0, 2, 3], [4, 1, 0, 2, 1, 4, 0], [1.5, 2.0, -3.0, 0.0, 5.0, 2.0, 0.25]),
         2,
         ([1, 0, 4, 2, 1], [0, 1, 1, 0, 0], [2.0, -1.0, 0.5, 3.0, 4.0]),
         rng)
    for name, rows, cols, bcols, da, db in (("small", 40, 30, 25, 0.1, 0.15),
                                             ("square", 200, 200, 200, 0.02, 0.02),
                                             ("wide", 50, 300, 40, 0.01, 0.05)):
        a = with_repeats(rng, rows, cols, *random_triplets(rng, rows, cols, da), 5)
        b = random_triplets(rng, cols, bcols, db)
        case(name, rows, cols, a, bcols, b, rng)
    lap = laplacian(12)
    case("laplacian", 144, 144, lap, 144, laplacian(12), rng)
    # A product that cancels to an exact zero, which SciPy does not store.
    case("cancel", 2, 2, ([0, 0, 1], [0, 1, 1], [1.0, 1.0, 1.0]), 2,
         ([0, 1, 1], [0, 0, 1], [1.0, -1.0, 2.0]), rng)


if __name__ == "__main__":
    sys.exit(main())
