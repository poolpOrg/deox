#!/usr/bin/env python3
"""Writes std/math/complex/testdata/cmath.txt: what Python's cmath, and
its complex division and power, answer for the cases the tests of
std/math/complex run.

    python3 scripts/cmath_vectors.py > std/math/complex/testdata/cmath.txt

The inputs are those of CPython's own test file, cmath_testcases.txt,
which comes with Python (test/mathdata): Annex G's infinities, NaNs and
signed zeros, the branch cuts, the extremes of the range. To them are
added a grid of small points, both signs of zero among them. Each
output is what this Python's cmath computes; where cmath raises instead
of answering (a pole, an overflow, an invalid input), the output is the
file's, the value C99 Annex G gives. Every input is kept as written, so
the f32 tests can take the ones that are exact in f32.

Each line is

    fn re im [re im] -> re im [flags]

with the floats as repr writes them; the flags are the file's
ignore-real-sign and ignore-imag-sign, where Annex G leaves the sign of
a part unspecified.
"""

import cmath
import math
import os
import sys
import test

UNARY = ["acos", "acosh", "asin", "asinh", "atan", "atanh", "cos", "cosh",
         "exp", "log", "log10", "sin", "sinh", "sqrt", "tan", "tanh"]
GRID = [-3.5, -1.0, -0.5, -0.0, 0.0, 0.5, 1.0, 3.5]
SIGNS = ("ignore-real-sign", "ignore-imag-sign")


def text(x):
    return repr(float(x))


def line(fn, ins, out, flags=()):
    parts = [fn] + [text(x) for x in ins] + ["->", text(out[0]), text(out[1])]
    parts += [f for f in flags if f in SIGNS]
    return " ".join(parts)


def call(fn, ins):
    if fn == "polar":
        return cmath.polar(complex(*ins))
    if fn == "rect":
        z = cmath.rect(*ins)
        return (z.real, z.imag)
    if fn == "div":
        z = complex(ins[0], ins[1]) / complex(ins[2], ins[3])
        return (z.real, z.imag)
    if fn == "pow":
        z = complex(ins[0], ins[1]) ** complex(ins[2], ins[3])
        return (z.real, z.imag)
    z = getattr(cmath, fn)(complex(*ins))
    return (z.real, z.imag)


def testcases():
    path = os.path.join(os.path.dirname(test.__file__), "mathdata", "cmath_testcases.txt")
    with open(path) as f:
        for raw in f:
            raw = raw.split("--")[0].strip()
            if not raw:
                continue
            lhs, rhs = raw.split("->")
            _, fn, re, im = lhs.split()
            out = rhs.split()
            if fn not in UNARY and fn not in ("polar", "rect"):
                continue
            yield fn, (float(re), float(im)), (float(out[0]), float(out[1])), out[2:]


def main():
    out = sys.stdout
    seen = set()
    n = 0
    for fn, ins, expected, flags in testcases():
        try:
            got = call(fn, ins)
        except (ValueError, OverflowError):
            got = expected
        out.write(line(fn, ins, got, flags) + "\n")
        seen.add((fn, ins))
        n += 1
    points = [(re, im) for re in GRID for im in GRID]
    for fn in UNARY + ["polar", "rect"]:
        for p in points:
            if (fn, p) in seen:
                continue
            try:
                got = call(fn, p)
            except (ValueError, OverflowError):
                continue
            out.write(line(fn, p, got) + "\n")
            n += 1
    # Division and the power over points away from the extremes, where
    # the textbook division agrees with Python's scaled one.
    small = [(1.0, 2.0), (-3.5, 0.5), (0.5, -1.0), (2.0, 0.0), (0.0, -3.5), (-1.0, -1.0),
             (1e-3, 4.0), (250.0, -0.125), (-0.0, 1.0), (3.0, 4.0)]
    for a in small:
        for b in small:
            out.write(line("div", a + b, call("div", a + b)) + "\n")
            n += 1
    exponents = [(0.5, 1.0), (-1.5, 0.25), (2.0, -0.5), (0.0, 1.0), (-0.25, -2.0)]
    for a in small:
        for w in exponents:
            out.write(line("pow", a + w, call("pow", a + w)) + "\n")
            n += 1
    print(f"wrote {n} cases", file=sys.stderr)


main()
