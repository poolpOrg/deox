#!/usr/bin/env python3
"""Writes std/fft/testdata/dct.txt: what scipy.fft answers for the
discrete cosine and sine transforms of the inputs the tests of std/fft
compute (docs/fft.md, steps 5 and 6): types I to IV.

    python3 scripts/dctref.py > std/fft/testdata/dct.txt

with NumPy 2.3.5, mpmath 1.3.0 and scipy 1.16.3, the versions it checks:

    uv venv venv && VIRTUAL_ENV=venv uv pip install numpy==2.3.5 mpmath==1.3.0 scipy==1.16.3
    venv/bin/python scripts/dctref.py > std/fft/testdata/dct.txt

The inputs are real numbers in [-1, 1) from fftref.py's LCG, seeded by
the case (seed below), so that only the answers are in the file. scipy
transforms them in long double, which must have 64 bits of mantissa or
more, so that its answer rounded to double is the truth; for lengths up
to 48 that answer is checked against each type's definition summed by
mpmath at 40 digits. Each line is

    F T N n k y ...

F the function (dct, idct, dst or idst), T its type, N the norm (b for
"backward", o for "ortho", f for "forward"), n the length, then each
value checked and its truth: every one up to a length of 32, and
fftref.py's sample of them above. Then the transforms along the axes
of tensors (step 7):

    T F T N seed shape axes k y ...

scipy.fft's dctn, idctn, dstn or idstn of a tensor of the given shape
from an LCG of the given seed, along the axes given, the shape and the
axes written as numbers joined by commas, with every element up to 256
and fftref.py's sample of the flat indices above. A last line, "scipy", gives scipy's
own error in double for each case of norm b, measured as the tests
measure std/fft's, for docs/fft.md.
"""

import sys

import mpmath
import numpy as np
import scipy
import scipy.fft

from fftref import Lcg, flat_sample, joined, sample, text, MPMATH, NUMPY

SCIPY = "1.16.3"

FUNCS = ["dct", "idct", "dst", "idst"]
NORMS = {"b": "backward", "o": "ortho", "f": "forward"}
TYPES = [1, 2, 3, 4]

# The forward transforms, unscaled, of every length here.
LENGTHS = (list(range(1, 129))
           + [2 ** k for k in range(8, 21)]
           + [251, 1009, 4099, 65537, 1000, 2187, 3125, 30030, 2 * 65537])
# Every function and norm, on these.
NORM_LENGTHS = list(range(1, 34)) + [127, 128, 1000, 4099]

SEED = 1 << 42

# Transforms along axes: function, type, norm, shape, axes.
TENSORS = [
    ("dct", 2, "b", [8, 6], [0, 1]), ("dct", 2, "o", [5, 7, 9], [0, 1, 2]),
    ("dct", 3, "b", [4, 1, 10], [2, 0]), ("dct", 1, "f", [6, 8], [1]),
    ("dct", 4, "o", [7, 5], [0, 1]), ("idct", 2, "b", [8, 6], [0, 1]),
    ("idct", 4, "f", [3, 4, 7], [1, 2]), ("dst", 2, "b", [9, 4], [0, 1]),
    ("dst", 1, "o", [5, 6, 3], [2, 1, 0]), ("dst", 4, "b", [64, 50], [1]),
    ("idst", 3, "o", [6, 5], [0]), ("idst", 1, "b", [33, 40], [0, 1]),
]
TENSOR_SEED = 1 << 43


def seed(func, typ, norm, n):
    """The case's seed: the tests compute it too."""
    code = (FUNCS.index(func) * 4 + typ) * 3 + "bof".index(norm)
    return SEED + n * 64 + code


def check_versions():
    if (np.__version__ != NUMPY or mpmath.__version__ != MPMATH
            or scipy.__version__ != SCIPY):
        sys.exit(f"dctref.py: wants NumPy {NUMPY}, mpmath {MPMATH} and scipy {SCIPY}, "
                 f"has {np.__version__}, {mpmath.__version__} and {scipy.__version__}")
    if np.finfo(np.longdouble).nmant < 63:
        sys.exit("dctref.py: long double has fewer than 64 bits here")


def exact(func, typ, xs):
    """The unscaled forward transform of xs by its definition, as
    scipy.fft's documentation writes it, at 40 digits."""
    mpmath.mp.dps = 40
    n = len(xs)
    x = [mpmath.mpf(v) for v in xs]
    pi = mpmath.pi
    out = []
    for k in range(n):
        s = mpmath.mpf(0)
        if func == "dct" and typ == 1:
            s = x[0] + (-1) ** k * x[n - 1]
            for j in range(1, n - 1):
                s += 2 * x[j] * mpmath.cos(pi * k * j / (n - 1))
        elif func == "dst" and typ == 1:
            for j in range(n):
                s += 2 * x[j] * mpmath.sin(pi * (k + 1) * (j + 1) / (n + 1))
        elif typ == 4:
            f = mpmath.cos if func == "dct" else mpmath.sin
            for j in range(n):
                s += 2 * x[j] * f(pi * (2 * j + 1) * (2 * k + 1) / (4 * n))
        elif func == "dct" and typ == 2:
            for j in range(n):
                s += 2 * x[j] * mpmath.cos(pi * k * (2 * j + 1) / (2 * n))
        elif func == "dct" and typ == 3:
            s = x[0]
            for j in range(1, n):
                s += 2 * x[j] * mpmath.cos(pi * j * (2 * k + 1) / (2 * n))
        elif func == "dst" and typ == 2:
            for j in range(n):
                s += 2 * x[j] * mpmath.sin(pi * (k + 1) * (2 * j + 1) / (2 * n))
        else:
            s = (-1) ** k * x[n - 1]
            for j in range(n - 1):
                s += 2 * x[j] * mpmath.sin(pi * (2 * k + 1) * (j + 1) / (2 * n))
        out.append(s)
    return out


def transform(func, typ, norm, xs, dtype):
    f = getattr(scipy.fft, func)
    return f(np.array(xs, dtype=dtype), type=typ, norm=NORMS[norm])


def truth(func, typ, norm, xs):
    t = transform(func, typ, norm, xs, np.longdouble)
    if norm == "b" and func in ("dct", "dst") and len(xs) <= 48:
        for a, b in zip(t, exact(func, typ, xs)):
            p, q = a.as_integer_ratio()
            d = abs(mpmath.mpf(p) / q - b)
            assert d <= 2.0 ** -60 * max(1.0, len(xs)), (func, typ, len(xs), a, b)
    return t


def error(y, t):
    """The largest error of a value over ε·rms(t)·max(1, log₂ n), as the
    tests measure it: rms(t) is to these what ‖x‖₂ is to the FFT."""
    n = len(t)
    t = t.astype(np.float64)
    rms = float(np.sqrt(np.sum(t * t) / n))
    if rms == 0:
        return 0.0
    return float(np.max(np.abs(y.astype(np.float64) - t))) / (2.0 ** -53 * rms * max(1.0, np.log2(n)))


def case(w, func, typ, norm, n, errors):
    if typ == 1 and func in ("dct", "idct") and n < 2:
        return  # the DCT-I is defined from n = 2, and scipy refuses 1
    g = Lcg(0, "c", seed(func, typ, norm, n))
    xs = [g.next() for _ in range(n)]
    t = truth(func, typ, norm, xs)
    if norm == "b":
        errors.append(f"{func}{typ}:{n}:{error(transform(func, typ, norm, xs, np.float64), t):.3f}")
    parts = [f"{func} {typ} {norm} {n}"]
    for k in sample(n, n):
        parts.append(f"{k} {text(t[k])}")
    w(" ".join(parts) + "\n")


def main():
    check_versions()
    w = sys.stdout.write
    w(f"# numpy {NUMPY}, mpmath {MPMATH}, scipy {SCIPY}: scripts/dctref.py\n")
    errors = []
    for func in ("dct", "dst"):
        for typ in TYPES:
            for n in LENGTHS:
                case(w, func, typ, "b", n, errors)
    for func in FUNCS:
        for typ in TYPES:
            for norm in "bof":
                for n in NORM_LENGTHS:
                    if norm == "b" and func in ("dct", "dst"):
                        continue
                    case(w, func, typ, norm, n, errors)
    for i, (func, typ, norm, shape, axes) in enumerate(TENSORS):
        g = Lcg(0, "c", TENSOR_SEED + i)
        count = int(np.prod(shape))
        x = np.array([g.next() for _ in range(count)], dtype=np.longdouble).reshape(shape)
        f = getattr(scipy.fft, func + "n")
        t = f(x, type=typ, axes=axes, norm=NORMS[norm]).reshape(-1)
        parts = [f"T {func} {typ} {norm} {TENSOR_SEED + i} {joined(shape)} {joined(axes)}"]
        parts += [f"{k} {text(t[k])}" for k in flat_sample(t.size)]
        w(" ".join(parts) + "\n")
    w("scipy " + " ".join(errors) + "\n")


if __name__ == "__main__":
    main()
