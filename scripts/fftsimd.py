#!/usr/bin/env python3
"""Writes std/fft/simd_f32.dx from std/fft/simd_f64.dx: the same passes
over f32, eight lanes where f64 has four.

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
    body = body.replace("let lanes_f32: size = 4", "let lanes_f32: size = 8")
    body = body.replace("four sequences at a time", "eight sequences at a time")
    body = body.replace("stride is below four", "stride is below eight")
    body = body.replace("//\n// simd_f32.dx is this file with f32 for f32 and eight lanes for four,\n"
                        "// written by scripts/fftsimd.py; edit this one and run it.\n", "")
    return head + body


def main():
    with open(os.path.join(FFT, "simd_f64.dx")) as f:
        out = f32(f.read())
    path = os.path.join(FFT, "simd_f32.dx")
    if sys.argv[1:] == ["-check"]:
        with open(path) as f:
            if f.read() != out:
                sys.exit("std/fft/simd_f32.dx is not what scripts/fftsimd.py writes")
        return
    with open(path, "w") as f:
        f.write(out)


if __name__ == "__main__":
    main()
