#!/usr/bin/env python3
"""Writes std/math/bigint/vectors_test.dx: what Python's integers answer for
the cases the tests of std/math/bigint run.

    python3 scripts/bigint_vectors.py > std/math/bigint/vectors_test.dx

The operands are not stored. Both sides draw them from the same small
generator (xorshift64, limbs that are random or one of 0, 1, 2^63 and
2^64-1, sizes around the limb boundaries and the Karatsuba threshold),
and the file holds one checksum for each block of cases, over the text
of every result. The edge values and the divisions that take the rare
add-back branch of Knuth's algorithm D are written out, the latter
with their quotients and remainders: this script runs the algorithm
itself to find them and to count how often the drawn cases take it.
"""

import sys

M64 = (1 << 64) - 1
SIZES = [0, 1, 1, 1, 2, 2, 3, 4, 5, 8, 16, 31, 32, 33, 39, 40, 41, 64, 79, 80, 81, 120]
BLOCK = 50
RANDOM_CASES = 3000
SEED = 0x9E3779B97F4A7C15


class Rng:
    def __init__(self, seed):
        self.s = seed

    def next(self):
        s = self.s
        s ^= (s << 13) & M64
        s ^= s >> 7
        s ^= (s << 17) & M64
        self.s = s
        return s


def gen(r):
    n = SIZES[r.next() % len(SIZES)]
    v = 0
    for i in range(n):
        k = r.next() % 6
        if k == 0:
            limb = 0
        elif k == 1:
            limb = M64
        elif k == 2:
            limb = 1 << 63
        elif k == 3:
            limb = 1
        else:
            limb = r.next()
        v |= limb << (64 * i)
    if r.next() & 1:
        v = -v
    return v


def hx(x):
    return format(x, 'x')


def trunc_divmod(a, b):
    q = abs(a) // abs(b)
    if (a < 0) != (b < 0):
        q = -q
    return q, a - q * b


def euclid_divmod(a, b):
    q, r = trunc_divmod(a, b)
    if r < 0:
        if b < 0:
            return q + 1, r - b
        return q - 1, r + b
    return q, r


def iroot(x, n):
    if x < 0:
        return -iroot(-x, n)
    if x < 2:
        return x
    lo, hi = 0, 1 << ((x.bit_length() + n - 1) // n)
    while lo < hi:
        mid = (lo + hi + 1) // 2
        if mid ** n <= x:
            lo = mid
        else:
            hi = mid - 1
    return lo


def gcd(a, b):
    a, b = abs(a), abs(b)
    while b:
        a, b = b, a % b
    return a


def case_text(a, b, c, k):
    parts = [hx(a + b), hx(a - b), hx(a * b), str((a > b) - (a < b))]
    if b != 0:
        qt, rt = trunc_divmod(a, b)
        qf, rf = divmod(a, b)
        qe, re = euclid_divmod(a, b)
        parts += [hx(qt), hx(rt), hx(qf), hx(rf), hx(qe), hx(re), hx(-((-a) // b))]
    else:
        parts.append('div0')
    g = gcd(a, b)
    parts.append(hx(g))
    parts.append(hx(abs(a * b) // g if g else 0))
    parts += [hx(a & b), hx(a | b), hx(a ^ b), hx(~a)]
    parts += [hx(a << k), hx(a >> k), str(a.bit_length())]
    parts.append(hx(iroot(abs(a), 2)))
    parts.append(hx(iroot(a, 3)))
    parts.append(hx(a ** (k % 5)))
    if c > 0:
        parts.append(hx(pow(a, abs(b) & ((1 << 128) - 1), c)))
        try:
            parts.append(hx(pow(a, -1, c)))
        except ValueError:
            parts.append('none')
    else:
        parts.append('nomod')
    parts.append(str(a))
    return ' '.join(parts) + '\n'


def fnv(h, text):
    for x in text.encode():
        h = ((h ^ x) * 0x100000001b3) & M64
    return h


def limbs(x):
    out = []
    while x:
        out.append(x & M64)
        x >>= 64
    return out


def addbacks(a, b):
    """How many quotient limbs of a / b take step D6 of algorithm D."""
    u, v = limbs(a), limbs(b)
    n = len(v)
    if n < 2 or len(u) < n:
        return 0
    s = 64 - v[-1].bit_length()
    v = limbs(b << s)
    u = limbs(a << s)
    while len(u) < len(limbs(a)) + 1:
        u.append(0)
    m = len(u) - n - 1
    count = 0
    B = 1 << 64
    for j in range(m, -1, -1):
        num = u[j + n] * B + u[j + n - 1]
        qhat = min(num // v[n - 1], B - 1)
        rhat = num - qhat * v[n - 1]
        while rhat < B and qhat * v[n - 2] > rhat * B + u[j + n - 2]:
            qhat -= 1
            rhat += v[n - 1]
        window = 0
        for i in range(n + 1):
            window |= u[j + i] << (64 * i)
        window -= qhat * (b << s)
        if window < 0:
            count += 1
            window += b << s
        for i in range(n + 1):
            u[j + i] = (window >> (64 * i)) & M64
    return count


EDGES = [
    0, 1, -1, 2, -2, 10, (1 << 63) - 1, 1 << 63, M64, 1 << 64, (1 << 64) + 1, -(1 << 64), -M64,
    (1 << 127) - 1, 1 << 127, (1 << 128) - 1, 1 << 128, (1 << 128) + 1, -(1 << 128),
    10 ** 19, 10 ** 19 - 1, 10 ** 38, -(10 ** 38) - 1, (1 << 192) - (1 << 64), (1 << 2560) - 1, 1 << 2560,
    -(1 << 2496) + 1, 3 ** 1700,
]


def find_addbacks(want):
    """Divisions that take the add-back branch, found by drawing
    operands of two to four limbs from the same structured limbs."""
    r = Rng(0xADDBAC)
    found = []
    # The classic ones first (Hacker's Delight, divmnu64, widened to
    # limbs of 64 bits).
    classic = [
        ((1 << 191) | 3, (1 << 189) | 1),
        (((1 << 63) << 128) | (M64 - 1), ((1 << 63) << 64) | M64),
        ((0x8000 << 176) | 3, (0x2000 << 176) | 1),
    ]
    for a, b in classic:
        if addbacks(a, b):
            found.append((a, b))
    while len(found) < want:
        a, b = abs(gen(r)), abs(gen(r))
        if b and a.bit_length() < 64 * 9 and addbacks(a, b):
            found.append((a, b))
    return found


def main():
    out = sys.stdout
    out.write('// Generated by scripts/bigint_vectors.py from Python\'s integers; do not\n')
    out.write('// edit. To regenerate, from the root of the repository:\n//\n')
    out.write('//     python3 scripts/bigint_vectors.py > std/math/bigint/vectors_test.dx\n//\n')
    out.write('// bigint_test.dx draws the same operands and compares the checksum of\n')
    out.write('// each block of %d cases.\n\n' % BLOCK)

    out.write('// Edge values, in hex; every pair of them is a case.\n')
    out.write('let edge_values: [%d]string = [\n' % len(EDGES))
    for e in EDGES:
        out.write('    "%s",\n' % hx(e))
    out.write(']\n\n')

    sums = []
    h = 0xcbf29ce484222325
    count = 0
    taken = 0

    def case(a, b, c, k):
        nonlocal h, count, taken
        h = fnv(h, case_text(a, b, c, k))
        if b:
            taken += addbacks(abs(a), abs(b))
        count += 1
        if count % BLOCK == 0:
            sums.append(h)
            h = 0xcbf29ce484222325

    for i, a in enumerate(EDGES):
        for j, b in enumerate(EDGES):
            case(a, b, EDGES[(i + j) % len(EDGES)], (i * 7 + j) % 200)
    r = Rng(SEED)
    for _ in range(RANDOM_CASES):
        a, b, c = gen(r), gen(r), gen(r)
        case(a, b, c, r.next() % 200)
    if count % BLOCK:
        sums.append(h)
    if taken < 10:
        sys.exit('only %d add-backs among the cases' % taken)

    out.write('// The number of cases: %d pairs of edge values, then %d drawn ones, of\n' % (len(EDGES) ** 2, RANDOM_CASES))
    out.write('// which the divisions take the add-back branch of algorithm D %d times.\n' % taken)
    out.write('let case_count: size = %d\n\n' % count)
    out.write('// The checksum of each block of cases.\n')
    out.write('let block_sums: [%d]u64 = [\n' % len(sums))
    for s in sums:
        out.write('    0x%016x,\n' % s)
    out.write(']\n\n')

    found = find_addbacks(24)
    out.write('// Divisions whose quotient estimate is one too large, so that the\n')
    out.write('// divisor is added back: dividend, divisor, quotient, remainder.\n')
    out.write('let addback_cases: [%d]string = [\n' % (4 * len(found)))
    for a, b in found:
        q, rem = divmod(a, b)
        for x in (a, b, q, rem):
            out.write('    "%s",\n' % hx(x))
    out.write(']\n')


if __name__ == '__main__':
    main()
