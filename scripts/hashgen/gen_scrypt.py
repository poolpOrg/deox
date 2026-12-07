#!/usr/bin/env python3
"""Writes the generated parts of std/crypto/scrypt/scrypt.dx and std/crypto/bcrypt/bcrypt.dx.

For scrypt, the eight rounds of the Salsa20 core over sixteen locals.
For bcrypt, the tables Blowfish starts from, which are the hexadecimal
digits of pi: they are computed here, not copied, and the first words
are checked against the ones every description of Blowfish prints. Each
part lands between a line
`// generated: NAME (scripts/hashgen/gen_scrypt.py)` and the next
`// end of generated`.

  gen_scrypt.py FILE...
"""
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from gen_blake2 import rewrite

# The four words of each quarter-round: down the columns, then along
# the rows, each started on the diagonal.
COLUMNS = [(0, 4, 8, 12), (5, 9, 13, 1), (10, 14, 2, 6), (15, 3, 7, 11)]
ROWS = [(0, 1, 2, 3), (5, 6, 7, 4), (10, 11, 8, 9), (15, 12, 13, 14)]


def quarter(a, b, c, d):
    out = []
    for (dst, x, y, n) in ((b, a, d, 7), (c, b, a, 9), (d, c, b, 13), (a, d, c, 18)):
        out.append(f"t = u32.wrapping_add(x{x}, x{y})")
        out.append(f"x{dst} = x{dst} ^ ((t << {n}) | (t >> {32 - n}))")
    return out


def salsa():
    out = [f"let mut x{i} = b[{i}]" for i in range(16)]
    out.append("let mut t: u32 = 0")
    for r in range(4):
        out.append(f"// Rounds {2 * r + 1} and {2 * r + 2}.")
        for q in COLUMNS + ROWS:
            out += quarter(*q)
    out += [f"b[{i}] = u32.wrapping_add(b[{i}], x{i})" for i in range(16)]
    return out


def pi_hex(words):
    """The first `words` 32-bit words of the fractional part of pi, by
    Machin's formula in integers."""
    bits = 32 * words + 64
    one = 1 << bits

    def arctan_inv(x):
        total, term, n, sign = 0, one // x, 1, 1
        while term:
            total += sign * (term // n)
            term //= x * x
            n += 2
            sign = -sign
        return total

    pi = 4 * (4 * arctan_inv(5) - arctan_inv(239))
    frac = pi - 3 * one
    return [(frac >> (bits - 32 * (i + 1))) & 0xFFFFFFFF for i in range(words)]


def blowfish_tables():
    w = pi_hex(18 + 4 * 256)
    # The P-array and the corners of the S-boxes, as Schneier's paper
    # and every implementation print them.
    assert w[0] == 0x243F6A88 and w[1] == 0x85A308D3 and w[17] == 0x8979FB1B
    assert w[18] == 0xD1310BA6 and w[18 + 255] == 0x6E85076A
    assert w[18 + 256] == 0x4B7A70E9 and w[18 + 1023] == 0x3AC372E6
    return w


def rows(ws, per=6):
    return [", ".join(f"0x{x:08x}" for x in ws[i:i + per]) + "," for i in range(0, len(ws), per)]


PARTS = {
    "the rounds of Salsa20/8": salsa,
    "the P-array of Blowfish": lambda: rows(blowfish_tables()[:18]),
    "the S-boxes of Blowfish": lambda: rows(blowfish_tables()[18:]),
}

if __name__ == "__main__":
    for path in sys.argv[1:]:
        rewrite(path, PARTS, "gen_scrypt.py")
