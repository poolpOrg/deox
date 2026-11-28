#!/usr/bin/env python3
"""Writes std/crypto/sha3/sha3.dx: the permutation is generated, the rest is a template."""
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import keccak_model as km

km.check()


def rotl(e, n):
    n %= 64
    if n == 0:
        return e
    return f"(({e} << {n}) | ({e} >> {64 - n}))"


def permutation():
    out = []
    for x in range(5):
        out.append(f"let c{x} = " + " ^ ".join(f"a{x + 5 * y}" for y in range(5)))
    for x in range(5):
        out.append(f"let d{x} = c{(x - 1) % 5} ^ {rotl(f'c{(x + 1) % 5}', 1)}")
    # Theta's xor, rho's rotation and pi's move, one lane at a time.
    moved = {}
    for x in range(5):
        for y in range(5):
            src = x + 5 * y
            dst = y + 5 * ((2 * x + 3 * y) % 5)
            moved[dst] = (src, x)
    for dst in range(25):
        src, x = moved[dst]
        n = km.RHO[src]
        if n == 0:
            out.append(f"let b{dst} = a{src} ^ d{x}")
        else:
            out.append(f"let t{dst} = a{src} ^ d{x}")
            out.append(f"let b{dst} = {rotl(f't{dst}', n)}")
    for y in range(5):
        for x in range(5):
            i = x + 5 * y
            out.append(f"a{i} = b{i} ^ (~b{(x + 1) % 5 + 5 * y} & b{(x + 2) % 5 + 5 * y})")
    out.append("a0 = a0 ^ round_constants[r]")
    return "\n".join("        " + l for l in out)


def constants():
    rows = []
    for i in range(0, 24, 4):
        rows.append("    " + ", ".join("0x%016x" % v for v in km.RC[i:i + 4]) + ",")
    return "\n".join(rows)


body = open(sys.argv[1]).read()
body = body.replace("@@RC@@", constants())
body = body.replace("@@LOAD@@", "\n".join(f"    var a{i} = a[{i}]" for i in range(25)))
body = body.replace("@@ROUND@@", permutation())
body = body.replace("@@STORE@@", "\n".join(f"    a[{i}] = a{i}" for i in range(25)))
open(sys.argv[2], "w").write(body)
