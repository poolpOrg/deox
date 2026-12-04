#!/usr/bin/env python3
"""Writes std/stats/testdata/describe.txt: the statistics of std/stats
over samples its tests make, as NumPy computes them and, for the sums
and moments, as mpmath computes them exactly (docs/special.md, step 4).

    python3 scripts/describe_vectors.py > std/stats/testdata/describe.txt

with NumPy 2.3.5 and mpmath 1.3.0, the versions it checks.

A sample is not written out: a line

    data NAME n lo w seed

makes it, n values lo + w·u, u the draws of MINSTD (Park and Miller's
x ← 48271·x mod 2³¹ − 1) from seed, divided by 2³¹ − 1. Every step is
one IEEE operation, so the test makes the same doubles. A lo of
"ties" makes floor(10·u) instead, a sample with ties, and a lo of
"scales" makes (2u − 1)·2^(i mod 64 − 32), values of every magnitude.
Then

    sum NAME exact numpy
    mean NAME exact numpy
    var NAME ddof exact numpy
    std NAME ddof exact numpy
    cov X Y ddof exact numpy
    corr X Y exact numpy
    min NAME numpy
    max NAME numpy
    median NAME numpy
    quantile NAME METHOD q numpy
    hist NAME BINS counts... edges...

exact being the value computed in mpmath at 60 digits, which is exact
for these samples before its rounding to the nearest double, numpy
what NumPy answers. A histogram's BINS is auto, fd, sturges, a count,
or edges:e0,e1,..., and its line is the counts, a "|", and the edges.
"""

import sys

import mpmath as mp
import numpy as np

NUMPY = "2.3.5"
MPMATH = "1.3.0"
mp.mp.dps = 60

M = 2147483647


def draws(seed, n):
    x = seed
    out = []
    for _ in range(n):
        x = 48271 * x % M
        out.append(x / float(M))
    return out


def sample(n, lo, w, seed):
    u = draws(seed, n)
    if lo == "scales":
        out = []
        for i, v in enumerate(u):
            p = 1.0
            k = i % 64 - 32
            while k > 0:
                p *= 2.0
                k -= 1
            while k < 0:
                p /= 2.0
                k += 1
            out.append((2.0 * v - 1.0) * p)
        return out
    if lo == "ties":
        return [float(np.floor(10.0 * v)) for v in u]
    return [lo + w * v for v in u]


DATA = [
    # name, n, lo, w, seed
    ("one", 1, 0.0, 1.0, 1),
    ("two", 2, 0.0, 1.0, 2),
    ("three", 3, 0.0, 1.0, 3),
    ("four", 4, -1.0, 2.0, 4),
    ("five", 5, "ties", 1.0, 5),
    ("seven", 7, "ties", 1.0, 6),
    ("ten", 10, 0.0, 1.0, 7),
    ("ties", 40, "ties", 1.0, 8),
    ("uniform", 1000, 0.0, 1.0, 9),
    ("uniform2", 1000, 0.0, 1.0, 10),
    ("wide", 1000, -1.0e8, 2.0e8, 11),
    ("scales", 1000, "scales", 1.0, 12),
    ("offset", 10000, 1.0e9, 1.0, 13),
    ("offset2", 10000, 1.0e9, 0.5, 14),
    ("million", 1000000, 1.0e6, 1.0e-3, 15),
    ("million2", 1000000, 1.0e6, 2.0e-3, 16),
    ("constant", 50, 3.25, 0.0, 17),
]

PAIRS = [("uniform", "uniform2"), ("offset", "offset2"), ("million", "million2"), ("ten", "ten"), ("wide", "scales")]

QS = [0.0, 0.001, 0.1, 0.2, 0.25, 1 / 3, 0.5, 0.6, 2 / 3, 0.75, 0.9, 0.999, 1.0]

METHODS = ["inverted_cdf", "averaged_inverted_cdf", "closest_observation", "interpolated_inverted_cdf",
           "hazen", "weibull", "linear", "median_unbiased", "normal_unbiased", "lower", "higher",
           "midpoint", "nearest"]

HISTS = [
    ("uniform", "auto"), ("uniform", "fd"), ("uniform", "sturges"), ("uniform", 7),
    ("ties", "auto"), ("ties", "fd"), ("ties", 4),
    ("wide", "auto"), ("scales", "auto"), ("scales", 13), ("offset", "auto"), ("offset", 10),
    ("million", "auto"), ("million", 50), ("constant", "auto"), ("constant", 3), ("one", "auto"),
    ("uniform", [0.0, 0.1, 0.5, 0.9]), ("ties", [-1.0, 2.0, 2.5, 9.0]),
]


def text(x):
    if isinstance(x, (int, np.integer)):
        return str(int(x))
    return repr(float(x))


def main():
    if np.__version__ != NUMPY or mp.__version__ != MPMATH:
        sys.exit(f"describe_vectors.py: wants NumPy {NUMPY} and mpmath {MPMATH}")
    out = [f"# numpy {NUMPY}, mpmath {MPMATH}: scripts/describe_vectors.py"]
    xs = {}
    for name, n, lo, w, seed in DATA:
        out.append(f"data {name} {n} {lo if isinstance(lo, str) else text(lo)} {text(w)} {seed}")
        xs[name] = sample(n, lo, w, seed)
    exact = {}
    for name, n, _, _, _ in DATA:
        a = np.array(xs[name])
        m = [mp.mpf(v) for v in xs[name]]
        s = mp.fsum(m)
        mean = s / n
        sq = mp.fsum((v - mean) ** 2 for v in m)
        exact[name] = (m, mean, sq)
        out.append(f"sum {name} {text(s)} {text(np.sum(a))}")
        out.append(f"mean {name} {text(mean)} {text(np.mean(a))}")
        for ddof in (0, 1):
            if n - ddof <= 0:
                continue
            out.append(f"var {name} {ddof} {text(sq / (n - ddof))} {text(np.var(a, ddof=ddof))}")
            out.append(f"std {name} {ddof} {text(mp.sqrt(sq / (n - ddof)))} {text(np.std(a, ddof=ddof))}")
        out.append(f"min {name} {text(np.min(a))}")
        out.append(f"max {name} {text(np.max(a))}")
        out.append(f"median {name} {text(np.median(a))}")
        if n <= 1000:
            for method in METHODS:
                for q in QS:
                    out.append(f"quantile {name} {method} {text(q)} {text(np.quantile(a, q, method=method))}")
    for x, y in PAIRS:
        mx_, ex, sxx = exact[x]
        my_, ey, syy = exact[y]
        sxy = mp.fsum((u - ex) * (v - ey) for u, v in zip(mx_, my_))
        n = len(mx_)
        a, b = np.array(xs[x]), np.array(xs[y])
        for ddof in (0, 1):
            out.append(f"cov {x} {y} {ddof} {text(sxy / (n - ddof))} {text(np.cov(a, b, ddof=ddof)[0, 1])}")
        out.append(f"corr {x} {y} {text(sxy / mp.sqrt(sxx * syy))} {text(np.corrcoef(a, b)[0, 1])}")
    for name, bins in HISTS:
        a = np.array(xs[name])
        if isinstance(bins, list):
            counts, edges = np.histogram(a, bins=np.array(bins))
            label = "edges:" + ",".join(text(e) for e in bins)
        else:
            counts, edges = np.histogram(a, bins=bins)
            label = str(bins)
        out.append(" ".join(["hist", name, label] + [text(c) for c in counts] + ["|"] + [text(e) for e in edges]))
    sys.stdout.write("\n".join(out) + "\n")


if __name__ == "__main__":
    main()
