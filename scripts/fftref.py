#!/usr/bin/env python3
"""Writes std/fft/testdata/fft.txt: what NumPy's numpy.fft answers for
the inputs the tests of std/fft compute (docs/fft.md, step 2).

    python3 scripts/fftref.py > std/fft/testdata/fft.txt

with NumPy 2.3.5 and mpmath 1.3.0, the versions it checks:

    uv venv venv && VIRTUAL_ENV=venv uv pip install numpy==2.3.5 mpmath==1.3.0
    venv/bin/python scripts/fftref.py > std/fft/testdata/fft.txt

The inputs are numbers in [-1, 1) from a 64-bit LCG that the tests
compute too, seeded by the length and the kind of case, so that only
the answers are in the file. NumPy transforms them in long double, which
must have 64 bits of mantissa or more (x86's, or a quad's), so that its
answer rounded to double is the truth that the double transforms are
measured against; for lengths up to 48 that answer is checked against
mpmath's DFT at 40 digits. Each line is

    c n k re im ...    numpy.fft.fft of n complex inputs
    r n k re im ...    numpy.fft.rfft of n real inputs
    i n j x ...        numpy.fft.irfft of n/2 + 1 complex bins, to n values
    f n d k x ...      numpy.fft.fftfreq(n, d), and q for rfftfreq
    v na nb k x ...    numpy.convolve of na and nb real inputs
    n seed shape k re im ...        numpy.fft.fftn of complex inputs
    j seed shape k re im ...        numpy.fft.ifftn of complex inputs
    a seed shape axes k re im ...   numpy.fft.fftn(x, axes=axes)
    m seed shape k re im ...        numpy.fft.rfftn of real inputs
    k seed shape k x ...            numpy.fft.irfftn to shape, from
                                    complex bins of its spectrum's shape

with every bin for lengths up to 32 and a sample of them above (by the
flat index, for a tensor of more than 256 elements), a shape and axes
written as numbers joined by commas, and the n-dimensional inputs from
an LCG of their own seed, the
floats as repr writes them. A last line, "numpy", gives NumPy's own
error in double for each length of c, measured as the tests measure
std/fft's, for docs/fft.md.
"""

import sys

import mpmath
import numpy as np

NUMPY = "2.3.5"
MPMATH = "1.3.0"

MASK = (1 << 64) - 1
FULL = 32

LENGTHS = (list(range(1, 129))
           + [2 ** k for k in range(8, 21)]
           + [251, 509, 1009, 2003, 4099, 65537, 1000003,
              1000, 1536, 2187, 2401, 3125, 6000, 10007, 30030, 46656,
              2 * 65537, 3 * 1009])
REAL = (list(range(1, 129))
        + [2 ** k for k in range(8, 21)]
        + [251, 1009, 4099, 65537, 1000, 2187, 3125, 30030, 2 * 65537, 1000003])
INVERSE = list(range(1, 65)) + [127, 128, 251, 1000, 1009, 4096, 65537]
FREQS = [(1, 1.0), (2, 0.5), (7, 0.1), (8, 0.001), (30, 1 / 48000), (1001, 3.0)]
CONVOLVE = [(1, 1), (1, 5), (3, 4), (10, 33), (100, 7), (255, 256), (1000, 999)]

KINDS = {"c": 0, "r": 1, "i": 2, "v": 3}

# n-dimensional cases: kind, shape, axes (None for all).
TENSORS = [
    ("n", [4, 6, 5], None), ("n", [8, 9], None), ("n", [3, 1, 7, 2], None),
    ("n", [16, 16], None), ("n", [5], None), ("n", [97, 3], None),
    ("n", [2, 3, 4, 5], None), ("n", [64, 64, 32], None),
    ("j", [4, 6, 5], None), ("j", [97, 6], None),
    ("a", [6, 10, 7], [1]), ("a", [4, 5, 6], [2, 0]), ("a", [33, 40], [0]),
    ("m", [8, 6], None), ("m", [5, 7, 9], None), ("m", [4, 1, 10], None),
    ("m", [128, 96], None), ("m", [7], None),
    ("k", [6, 8], None), ("k", [5, 7, 9], None), ("k", [3, 4, 7], None),
    ("k", [64, 50], None),
]
TENSOR_SEED = 1 << 40


class Lcg:
    """The tests' generator: Knuth's MMIX LCG, each number the top 53
    bits of the state as a double in [-1, 1)."""

    def __init__(self, n, kind, seed=None):
        self.s = (n * 4 + KINDS[kind]) & MASK if seed is None else seed

    def next(self):
        self.s = (self.s * 6364136223846793005 + 1442695040888963407) & MASK
        return (self.s >> 11) / 2.0 ** 52 - 1.0


def reals(n, kind, g=None):
    g = g or Lcg(n, kind)
    return [g.next() for _ in range(n)]


def complexes(n, kind):
    g = Lcg(n, kind)
    out = []
    for _ in range(n):
        re = g.next()
        out.append(complex(re, g.next()))
    return out


def sample(n, count):
    """The bins checked of an output of count for a length n: all of them
    up to a length of 32, and above, the first two, the middle and the
    last, and others spread by a second LCG."""
    if n <= FULL:
        return list(range(count))
    ks = {0, 1, count // 2, count - 1}
    g = Lcg(n, "c")
    while len(ks) < 12:
        g.next()
        ks.add((g.s >> 33) % count)
    return sorted(ks)


def text(x):
    return repr(float(x))


def check_versions():
    if np.__version__ != NUMPY or mpmath.__version__ != MPMATH:
        sys.exit(f"fftref.py: wants NumPy {NUMPY} and mpmath {MPMATH}, "
                 f"has {np.__version__} and {mpmath.__version__}")
    if np.finfo(np.longdouble).nmant < 63:
        sys.exit("fftref.py: long double has fewer than 64 bits here")


def exact_dft(xs):
    mpmath.mp.dps = 40
    n = len(xs)
    out = []
    for k in range(n):
        s = mpmath.mpc(0)
        for j, x in enumerate(xs):
            s += mpmath.mpc(x.real, x.imag) * mpmath.expjpi(mpmath.mpf(-2 * j * k) / n)
        out.append(s)
    return out


def truth(xs):
    """NumPy's transform in long double; checked against mpmath when
    short."""
    y = np.fft.fft(np.array(xs, dtype=np.clongdouble))
    if len(xs) <= 48:
        for a, b in zip(y, exact_dft(xs)):
            re = mpmath.mpf(a.real.as_integer_ratio()[0]) / a.real.as_integer_ratio()[1]
            im = mpmath.mpf(a.imag.as_integer_ratio()[0]) / a.imag.as_integer_ratio()[1]
            d = abs(mpmath.mpc(re, im) - b)
            assert d <= 2.0 ** -60 * max(1.0, len(xs)), (len(xs), a, b)
    return y


def error(y, t, xs):
    """The largest error of a bin over ε·‖x‖₂·max(1, log₂ n), as the
    tests measure it."""
    n = len(xs)
    norm = float(np.sqrt(np.sum(np.abs(np.array(xs)) ** 2)))
    scale = 2.0 ** -53 * norm * max(1.0, np.log2(n))
    if norm == 0:
        return 0.0
    return float(np.max(np.abs(y.astype(np.complex128) - t.astype(np.complex128)))) / scale


def joined(xs):
    return ",".join(str(x) for x in xs)


def flat_sample(count):
    """The flat indices checked of a tensor of count elements."""
    if count <= 256:
        return list(range(count))
    return sample(count + 1000, count)


def tensor_case(w, kind, shape, axes, seed):
    g = Lcg(0, "c", seed)
    size = int(np.prod(shape))
    head = f"{kind} {seed} {joined(shape)}" + (f" {joined(axes)}" if axes else "")
    if kind in "nja":
        flat = []
        for _ in range(size):
            re = g.next()
            flat.append(complex(re, g.next()))
        x = np.array(flat, dtype=np.clongdouble).reshape(shape)
        if kind == "n":
            t = np.fft.fftn(x)
        elif kind == "j":
            t = np.fft.ifftn(x)
        else:
            t = np.fft.fftn(x, axes=axes)
        t = t.reshape(-1)
        parts = [head] + [f"{k} {text(t[k].real)} {text(t[k].imag)}" for k in flat_sample(t.size)]
    elif kind == "m":
        x = np.array([g.next() for _ in range(size)], dtype=np.longdouble).reshape(shape)
        t = np.fft.rfftn(x).reshape(-1)
        parts = [head] + [f"{k} {text(t[k].real)} {text(t[k].imag)}" for k in flat_sample(t.size)]
    else:
        bshape = shape[:-1] + [shape[-1] // 2 + 1]
        flat = []
        for _ in range(int(np.prod(bshape))):
            re = g.next()
            flat.append(complex(re, g.next()))
        x = np.array(flat, dtype=np.clongdouble).reshape(bshape)
        t = np.fft.irfftn(x, shape, axes=list(range(len(shape)))).reshape(-1)
        parts = [head] + [f"{k} {text(t[k])}" for k in flat_sample(t.size)]
    w(" ".join(parts) + "\n")


def main():
    check_versions()
    w = sys.stdout.write
    w(f"# numpy {NUMPY}, mpmath {MPMATH}: scripts/fftref.py\n")
    numpy_errors = []
    for n in LENGTHS:
        xs = complexes(n, "c")
        t = truth(xs)
        numpy_errors.append(f"{n}:{error(np.fft.fft(np.array(xs)), t, xs):.3f}")
        parts = [f"c {n}"]
        for k in sample(n, n):
            parts.append(f"{k} {text(t[k].real)} {text(t[k].imag)}")
        w(" ".join(parts) + "\n")
    for n in REAL:
        xs = reals(n, "r")
        t = np.fft.rfft(np.array(xs, dtype=np.longdouble))
        parts = [f"r {n}"]
        for k in sample(n, n // 2 + 1):
            parts.append(f"{k} {text(t[k].real)} {text(t[k].imag)}")
        w(" ".join(parts) + "\n")
    for n in INVERSE:
        bins = complexes(n // 2 + 1, "i")
        t = np.fft.irfft(np.array(bins, dtype=np.clongdouble), n)
        parts = [f"i {n}"]
        for j in sample(n, n):
            parts.append(f"{j} {text(t[j])}")
        w(" ".join(parts) + "\n")
    for n, d in FREQS:
        f = np.fft.fftfreq(n, d)
        w(f"f {n} {text(d)} " + " ".join(f"{k} {text(f[k])}" for k in sample(n, n)) + "\n")
        q = np.fft.rfftfreq(n, d)
        w(f"q {n} {text(d)} " + " ".join(f"{k} {text(q[k])}" for k in sample(n, n // 2 + 1)) + "\n")
    for na, nb in CONVOLVE:
        g = Lcg(na * 1000 + nb, "v")
        a = reals(na, "v", g)
        b = reals(nb, "v", g)
        t = np.convolve(np.array(a, dtype=np.longdouble), np.array(b, dtype=np.longdouble))
        parts = [f"v {na} {nb}"]
        for k in sample(na + nb - 1, na + nb - 1):
            parts.append(f"{k} {text(t[k])}")
        w(" ".join(parts) + "\n")
    for i, (kind, shape, axes) in enumerate(TENSORS):
        tensor_case(w, kind, shape, axes, TENSOR_SEED + i)
    w("numpy " + " ".join(numpy_errors) + "\n")


if __name__ == "__main__":
    main()
