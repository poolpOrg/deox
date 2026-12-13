#!/usr/bin/env python3
"""Writes std/fft/simd_f32.dx from std/fft/simd_f64.dx, and
std/fft/rsimd_f32.dx from std/fft/rsimd_f64.dx: the same passes over
f32, eight lanes where f64 has four.

    python3 scripts/fftsimd.py          # writes it
    python3 scripts/fftsimd.py -check   # fails if it is not what it would write
"""

import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
FFT = os.path.join(os.path.dirname(HERE), "std", "fft")


def f32(src):
    head = ("// Written by scripts/fftsimd.py from simd_f64.dx: edit that file and\n"
            "// run the script.\n\n")
    body = src.replace("Simd[f64, 4]", "Simd[f32, 8]").replace("f64", "f32")
    for old, new in (
        ("let lanes_f32: int = 4", "let lanes_f32: int = 8"),
        ("four sequences at a time", "eight sequences at a time"),
        ("a stride of four or more", "a stride of eight or more"),
        ("//\n// The data and the twiddles are []f32: a Plan[f32]'s as they are, and\n"
         "// a Plan[float]'s viewed (SPEC §4.4), so both take these passes.\n", ""),
        ("//\n// simd_f32.dx is this file with f32 for f32 and eight lanes for four,\n"
         "// written by scripts/fftsimd.py; edit this one and run it.\n", ""),
    ):
        if old not in body:
            sys.exit("scripts/fftsimd.py: simd_f64.dx no longer has: " + old)
        body = body.replace(old, new)
    return head + body


def rf32(src):
    """The real passes' lanes (rsimd_f64.dx) over f32."""
    head = ("// Written by scripts/fftsimd.py from rsimd_f64.dx: edit that file and\n"
            "// run the script.\n\n")
    body = src.replace("Simd[f64, 4]", "Simd[f32, 8]").replace("f64", "f32")
    for old, new in (
        ("//\n// rsimd_f32.dx is this file with f32 for f32 and eight lanes for\n"
         "// four, written by scripts/fftsimd.py; edit this one and run it.\n", ""),
    ):
        if old not in body:
            sys.exit("scripts/fftsimd.py: rsimd_f64.dx no longer has: " + old)
        body = body.replace(old, new)
    return head + body


def main():
    for src, dst, conv in (("simd_f64.dx", "simd_f32.dx", f32), ("rsimd_f64.dx", "rsimd_f32.dx", rf32)):
        with open(os.path.join(FFT, src)) as f:
            out = conv(f.read())
        path = os.path.join(FFT, dst)
        if sys.argv[1:] == ["-check"]:
            with open(path) as f:
                if f.read() != out:
                    sys.exit(f"std/fft/{dst} is not what scripts/fftsimd.py writes")
            continue
        with open(path, "w") as f:
            f.write(out)


if __name__ == "__main__":
    main()
