#!/usr/bin/env python3
"""Writes std/crypto/curve25519/tables.dx: the constants of the field and of
the group of scalars, and the multiples of the base point that signing
and verification look up.

Nothing in the output is typed by hand. Every number is computed here,
with Python's integers, from the definitions of RFC 7748 and RFC 8032:
p = 2^255 - 19, d = -121665/121666, the base point with y = 4/5 and an
even x, and the group order L = 2^252 + 27742317777372353535851937790883648493.
Run it from the root of the repository:

    python3 -I scripts/curve25519_tables.py
"""
import os

P = 2**255 - 19
L = 2**252 + 27742317777372353535851937790883648493
D = (-121665 * pow(121666, P - 2, P)) % P
SQRT_M1 = pow(2, (P - 1) // 4, P)


def recover_x(y, sign):
    u = (y * y - 1) % P
    v = (D * y * y + 1) % P
    x = (u * pow(v, 3, P) * pow(u * pow(v, 7, P), (P - 5) // 8, P)) % P
    if (v * x * x - u) % P != 0:
        x = x * SQRT_M1 % P
    assert (v * x * x - u) % P == 0
    if x & 1 != sign:
        x = P - x
    return x


BY = 4 * pow(5, P - 2, P) % P
BX = recover_x(BY, 0)
B = (BX, BY)


def add(p, q):
    """Affine addition on the twisted Edwards curve; it is complete."""
    x1, y1 = p
    x2, y2 = q
    t = D * x1 * x2 * y1 * y2 % P
    x3 = (x1 * y2 + x2 * y1) * pow(1 + t, P - 2, P) % P
    y3 = (y1 * y2 + x1 * x2) * pow(1 - t, P - 2, P) % P
    return (x3, y3)


def mul(k, p):
    q = (0, 1)
    while k:
        if k & 1:
            q = add(q, p)
        p = add(p, p)
        k >>= 1
    return q


def limbs(x, bits, n):
    return [(x >> (bits * i)) & ((1 << bits) - 1) for i in range(n)]


def fe(x):
    return limbs(x % P, 51, 5)


def niels(p):
    """A point as the addition formulas want a fixed operand:
    y + x, y - x and 2dxy."""
    x, y = p
    return fe(y + x) + fe(y - x) + fe(2 * D * x * y)


def array(name, doc, rows, width):
    n = sum(len(r) for r in rows)
    out = [f"// {line}".rstrip() for line in doc]
    out.append(f"let {name}: [{n}]u64 = [")
    for r in rows:
        out.append("    " + ", ".join(f"0x{v:0{width}x}" for v in r) + ",")
    out.append("]")
    return "\n".join(out) + "\n"


def main():
    assert mul(L, B) == (0, 1)
    out = [
        "// The constants of curve25519, written by scripts/curve25519_tables.py",
        "// from the definitions of RFC 7748 and RFC 8032: do not edit. A field",
        "// element is five limbs of 51 bits, least significant first; a scalar",
        "// is five limbs of 52 bits.",
        "",
        array("const_d", ["d = -121665/121666, the constant of the curve -x^2 + y^2 = 1 + d x^2 y^2."], [fe(D)], 13),
        array("const_2d", ["2d."], [fe(2 * D)], 13),
        array("const_sqrt_m1", ["A square root of -1: 2^((p - 1)/4)."], [fe(SQRT_M1)], 13),
        array("const_l", ["L, the order of the base point."], [limbs(L, 52, 5)], 13),
        array("const_r", ["R = 2^260 mod L, the Montgomery radix."], [limbs(2**260 % L, 52, 5)], 13),
        array("const_rr", ["R^2 mod L."], [limbs(2**520 % L, 52, 5)], 13),
        f"// -1/L modulo 2^52.\nlet const_lfactor: u64 = 0x{(-pow(L, -1, 2**52)) % 2**52:013x}\n",
    ]
    # base[i][j] = (j + 1) * 256^i * B, for the 32 bytes of a scalar.
    rows = []
    for i in range(32):
        g = mul(256**i, B)
        q = g
        for j in range(8):
            n = niels(q)
            rows += [n[0:5], n[5:10], n[10:15]]
            q = add(q, g)
    out.append(array("base_table", [
        "(j + 1) * 256^i * B for i in 0..32 and j in 0..8, entry 8i + j, each",
        "as the fifteen limbs of y + x, y - x and 2dxy.",
    ], rows, 13))
    rows = []
    for j in range(8):
        n = niels(mul(2 * j + 1, B))
        rows += [n[0:5], n[5:10], n[10:15]]
    out.append(array("base_odd", [
        "(2j + 1) * B for j in 0..8, in the same form.",
    ], rows, 13))
    # The eight points of small order, as their canonical encodings,
    # are not needed: a point is of small order when 8 times it is the
    # identity, which the package computes.
    path = os.path.join("std", "crypto", "curve25519", "tables.dx")
    text = "\n".join(out)
    open(path, "w", encoding="utf-8").write(text)
    print(f"{path}: {len(text)} bytes")


if __name__ == "__main__":
    main()
