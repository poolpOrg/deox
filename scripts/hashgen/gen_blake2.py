#!/usr/bin/env python3
"""Writes the generated parts of std/crypto/blake2/blake2.dx and std/crypto/argon2/argon2.dx.

The rounds of BLAKE2b and BLAKE2s, with the message schedule resolved
per round, and the permutation of Argon2's block function are written
out with the state in locals. Each lands between a line
`// generated: NAME (scripts/hashgen/gen_blake2.py)` and the next
`// end of generated`, and the rest of the file is left as it is.

  gen_blake2.py FILE...
"""
import math
import re
import sys

SIGMA = [
    [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15],
    [14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3],
    [11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4],
    [7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8],
    [9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13],
    [2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9],
    [12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11],
    [13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10],
    [6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5],
    [10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0],
]
for row in SIGMA:
    assert sorted(row) == list(range(16))

# The four words each G mixes: the columns, then the diagonals.
QUADS = [
    (0, 4, 8, 12), (1, 5, 9, 13), (2, 6, 10, 14), (3, 7, 11, 15),
    (0, 5, 10, 15), (1, 6, 11, 12), (2, 7, 8, 13), (3, 4, 9, 14),
]


def primes(n):
    out, c = [], 2
    while len(out) < n:
        if all(c % p for p in out):
            out.append(c)
        c += 1
    return out


def iv(bits):
    """The first `bits` bits of the fractional parts of the square roots
    of the first eight primes: the starting state of SHA-512 or SHA-256."""
    return [math.isqrt(p << (2 * bits)) & ((1 << bits) - 1) for p in primes(8)]


def rot(x, n, bits):
    return f"({x} >> {n}) | ({x} << {bits - n})"


def g(bits, rots, a, b, c, d, x, y):
    t = f"u{bits}"
    r1, r2, r3, r4 = rots
    out = []
    out.append(f"{a} = {t}.wrapping_add({t}.wrapping_add({a}, {b}), {x})" if x else f"{a} = {t}.wrapping_add({a}, {b})")
    out.append(f"{d} = {d} ^ {a}")
    out.append(f"{d} = {rot(d, r1, bits)}")
    out.append(f"{c} = {t}.wrapping_add({c}, {d})")
    out.append(f"{b} = {b} ^ {c}")
    out.append(f"{b} = {rot(b, r2, bits)}")
    out.append(f"{a} = {t}.wrapping_add({t}.wrapping_add({a}, {b}), {y})" if y else f"{a} = {t}.wrapping_add({a}, {b})")
    out.append(f"{d} = {d} ^ {a}")
    out.append(f"{d} = {rot(d, r3, bits)}")
    out.append(f"{c} = {t}.wrapping_add({c}, {d})")
    out.append(f"{b} = {b} ^ {c}")
    out.append(f"{b} = {rot(b, r4, bits)}")
    return out


def rounds(bits, n, rots):
    out = []
    for r in range(n):
        s = SIGMA[r % 10]
        out.append(f"// Round {r + 1}.")
        for i, (a, b, c, d) in enumerate(QUADS):
            out += g(bits, rots, f"v{a}", f"v{b}", f"v{c}", f"v{d}", f"m{s[2 * i]}", f"m{s[2 * i + 1]}")
    return out


def compress(bits, n, rots):
    t = f"u{bits}"
    width = 16 if bits == 64 else 8
    ivs = [f"0x{x:0{width}x}" for x in iv(bits)]
    out = [f"let mut v{i} = h[{i}]" for i in range(8)]
    out += [f"let mut v{8 + i}: {t} = {ivs[i]}" for i in range(4)]
    out.append(f"let mut v12 = {ivs[4]} ^ t0")
    out.append(f"let mut v13 = {ivs[5]} ^ t1")
    out.append(f"let mut v14: {t} = {ivs[6]}")
    out.append("if last { v14 = ~v14 }")
    out.append(f"let mut v15: {t} = {ivs[7]}")
    out += [f"let m{i} = m.words[{i}]" for i in range(16)]
    out += rounds(bits, n, rots)
    out += [f"h[{i}] = h[{i}] ^ v{i} ^ v{i + 8}" for i in range(8)]
    return out


def iv_rows(bits):
    width = 16 if bits == 64 else 8
    xs = [f"0x{x:0{width}x}" for x in iv(bits)]
    return [", ".join(xs[0:4]) + ",", ", ".join(xs[4:8]) + ","]


def le_words(bits, count):
    """The literal of `count` little-endian words read from the string p."""
    t = f"u{bits}"
    out = []
    for i in range(count):
        at = i * bits // 8
        parts = [f"p[{at}] as {t}"] + [f"(p[{at + k}] as {t} << {8 * k})" for k in range(1, bits // 8)]
        out.append(" | ".join(parts) + ",")
    return out


def bla(a, b, c, d):
    """Argon2's G: BLAKE2b's with the addition replaced by
    a + b + 2 * lo32(a) * lo32(b), and no message."""
    def mix(x, y):
        return (f"{x} = u64.wrapping_add(u64.wrapping_add({x}, {y}), "
                f"u64.wrapping_mul(({x} & 0xFFFF_FFFF) << 1, {y} & 0xFFFF_FFFF))")
    out = []
    for (r, first) in ((32, True), (24, False), (16, True), (63, False)):
        if first:
            out.append(mix(a, b))
            out.append(f"{d} = {d} ^ {a}")
            out.append(f"{d} = {rot(d, r, 64)}")
        else:
            out.append(mix(c, d))
            out.append(f"{b} = {b} ^ {c}")
            out.append(f"{b} = {rot(b, r, 64)}")
    return out


def argon2_p(names):
    """One application of the permutation P to sixteen words."""
    out = []
    for (a, b, c, d) in QUADS:
        out += bla(names[a], names[b], names[c], names[d])
    return out


def argon2_block():
    """The permutation of the block function over the locals r0..r127:
    P runs over the eight rows of sixteen words, then over the eight
    columns."""
    out = []
    for row in range(8):
        out.append(f"// Row {row}.")
        out += argon2_p([f"r{16 * row + i}" for i in range(16)])
    for col in range(8):
        out.append(f"// Column {col}.")
        names = []
        for i in range(8):
            names += [f"r{16 * i + 2 * col}", f"r{16 * i + 2 * col + 1}"]
        out += argon2_p(names)
    return out


PARTS = {
    "the rounds of BLAKE2b": lambda: compress(64, 12, (32, 24, 16, 63)),
    "the rounds of BLAKE2s": lambda: compress(32, 10, (16, 12, 8, 7)),
    "the starting state of BLAKE2b": lambda: iv_rows(64),
    "the starting state of BLAKE2s": lambda: iv_rows(32),
    "sixteen words of BLAKE2b": lambda: le_words(64, 16),
    "sixteen words of BLAKE2s": lambda: le_words(32, 16),
    "load the words": lambda: [f"let mut r{i} = b[{i}]" for i in range(128)],
    "the permutation of Argon2": argon2_block,
    "store the words": lambda: [f"b[{i}] = r{i}" for i in range(128)],
}

def rewrite(path, parts=None, script="gen_blake2.py"):
    """Replaces every generated part of the file at path: the lines from
    one that names a part of `parts` and this script to the next
    `// end of generated`."""
    parts = PARTS if parts is None else parts
    begin = re.compile(r"^(\s*)// generated: (.+) \(scripts/hashgen/" + re.escape(script) + r"\)$")
    lines = open(path).read().split("\n")
    out, i, done = [], 0, 0
    while i < len(lines):
        m = begin.match(lines[i])
        out.append(lines[i])
        i += 1
        if not m:
            continue
        indent, name = m.group(1), m.group(2)
        if name not in parts:
            sys.exit(f"{path}: no generator for {name!r}")
        out += [indent + l for l in parts[name]()]
        while not lines[i].strip() == "// end of generated":
            i += 1
        done += 1
    open(path, "w").write("\n".join(out))
    print(f"{path}: {done} generated parts")


if __name__ == "__main__":
    for path in sys.argv[1:]:
        rewrite(path)
