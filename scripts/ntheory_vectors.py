#!/usr/bin/env python3
"""Writes std/math/ntheory/vectors_test.dx: what SymPy answers for the
cases the tests of std/math/ntheory run.

    python3 -m venv v && v/bin/pip install sympy==1.14.0
    v/bin/python scripts/ntheory_vectors.py > std/math/ntheory/vectors_test.dx

The drawn inputs are not stored. Both sides draw them from the same
small generator (xorshift64), and the file holds one checksum for each
block of cases of each kind, over the text of every result. The edge
cases are written out with their answers: Carmichael numbers, strong
pseudoprimes to base 2 above 2^64 that BPSW must refuse, Lucas
pseudoprimes, prime powers, and numbers whose factors only ECM finds.
"""

import sys

import sympy
from sympy import factorint, isprime, nextprime, prevprime, totient, mobius, divisor_count
from sympy.ntheory import sqrt_mod
from sympy.ntheory.modular import solve_congruence
from sympy.functions.combinatorial.numbers import jacobi_symbol, kronecker_symbol

SYMPY = '1.14.0'
M64 = (1 << 64) - 1
BLOCK = 50
FNV0 = 0xcbf29ce484222325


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

    def bits(self, b):
        """A number of exactly b bits, b at least 1: its top bit set."""
        x = 0
        for _ in range((b + 63) // 64):
            x = (x << 64) | self.next()
        x &= (1 << b) - 1
        return x | (1 << (b - 1))

    def pick(self, xs):
        return xs[self.next() % len(xs)]


def fnv(h, text):
    for x in text.encode():
        h = ((h ^ x) * 0x100000001b3) & M64
    return h


PRIME_BITS = [2, 3, 5, 8, 13, 16, 17, 31, 32, 33, 48, 63, 64, 65, 66, 80, 96, 127, 128, 129, 160, 200]
SYMBOL_BITS = [1, 2, 3, 8, 32, 63, 64, 65, 100, 128, 200]
SQRT_BITS = [2, 3, 4, 8, 16, 31, 32, 33, 61, 64, 65, 96, 128]
CRT_BITS = [1, 2, 3, 8, 16, 32, 63, 64, 65, 80]
FACTOR_BITS = [1, 2, 8, 16, 24, 32, 40, 48, 56, 63, 64, 65, 72, 80, 90]


def flag(b):
    return 'true' if b else 'false'


def signed(r, x):
    return -x if r.next() & 1 else x


# Each kind: (name, seed, count, draw(r) -> text).

def prime_case(r):
    b = r.pick(PRIME_BITS)
    k = r.next() % 4
    if k == 0:
        n = nextprime(r.bits(b))
    elif k == 1 and b >= 4:
        n = nextprime(r.bits(b // 2)) * nextprime(r.bits(b - b // 2))
    else:
        n = r.bits(b)
    p = prevprime(n) if n > 2 else None
    return '%d %s %d %s' % (n, flag(isprime(n)), nextprime(n), 'none' if p is None else str(p))


def symbol_case(r):
    a = signed(r, r.bits(r.pick(SYMBOL_BITS)) - (r.next() & 1))
    n = signed(r, r.bits(r.pick(SYMBOL_BITS)) - (r.next() & 1))
    text = '%d %d %d' % (a, n, kronecker_symbol(a, n))
    if n > 0 and n % 2 == 1:
        text += ' %d' % jacobi_symbol(a, n)
    return text


def sqrt_case(r):
    p = nextprime(r.bits(r.pick(SQRT_BITS)))
    a = signed(r, r.bits(r.pick(SQRT_BITS)))
    if r.next() % 2 == 0:
        # A square, so a root exists.
        a = (a * a) % (3 * p)
    x = sqrt_mod(a, p)
    return '%d %d %s' % (a, p, 'none' if x is None else str(x))


def crt_case(r):
    k = 1 + r.next() % 4
    common = r.bits(1 + r.next() % 8) if r.next() % 3 == 0 else 1
    ms = [r.bits(r.pick(CRT_BITS)) * common for _ in range(k)]
    rs = [signed(r, r.bits(r.pick(CRT_BITS))) for _ in range(k)]
    if r.next() % 2 == 0:
        # Consistent by construction: residues of one x.
        x = r.bits(80)
        rs = [x % m for m in ms]
    # solve_congruence gives the lcm of the moduli, as ntheory.crt does;
    # SymPy's crt gives their product when they are not coprime.
    got = solve_congruence(*zip(rs, ms))
    res = 'none' if got is None else '%d %d' % (got[0] % got[1], got[1])
    return '%s / %s %s' % (' '.join(map(str, rs)), ' '.join(map(str, ms)), res)


def factor_text(n):
    fs = factorint(abs(n))
    return ' '.join('%d^%d' % (p, e) for p, e in sorted(fs.items()))


def factor_case(r):
    b = r.pick(FACTOR_BITS)
    k = r.next() % 4
    if k == 0:
        n = nextprime(r.bits(max(2, b // 3))) ** (1 + r.next() % 3)
    elif k == 1:
        n = r.bits(min(b, 32)) * r.bits(min(b, 32))
    else:
        n = r.bits(b)
    n = signed(r, n)
    m = abs(n)
    return '%d %s %d %d %d' % (n, factor_text(n), totient(m), mobius(m), divisor_count(m))


KINDS = [
    ('prime', 0x5554, 600, prime_case),
    ('symbol', 0x5555, 1000, symbol_case),
    ('sqrt', 0x5556, 400, sqrt_case),
    ('crt', 0x5557, 500, crt_case),
    ('factor', 0x5558, 300, factor_case),
]


def chernick(k):
    a, b, c = 6 * k + 1, 12 * k + 1, 18 * k + 1
    return a * b * c if isprime(a) and isprime(b) and isprime(c) else None


def edges():
    """Numbers whose primality and factors are written out."""
    out = []
    # Carmichael numbers, and Chernick's (6k+1)(12k+1)(18k+1) above
    # 2^64, Carmichael numbers that are strong pseudoprimes to base 2
    # for many k: the Lucas half of BPSW must refuse them.
    out += [561, 1105, 1729, 2465, 2821, 6601, 8911, 41041, 825265, 321197185]
    k = 1 << 21
    found = 0
    while found < 8:
        n = chernick(k)
        if n is not None:
            out.append(n)
            found += 1
        k += 1
    # Strong Lucas pseudoprimes, and strong pseudoprimes to base 2.
    out += [5459, 5777, 10877, 16109, 18971, 22499, 24569, 25199, 40309, 58519]
    out += [2047, 3277, 4033, 4681, 8321, 3215031751, 2152302898747, 3474749660383, 341550071728321, 3825123056546413051]
    # Around 2^64 and powers of primes past it.
    p64 = nextprime(1 << 64)
    out += [(1 << 64) - 59, (1 << 64) + 1, p64, p64 * p64, p64 ** 3]
    # Mersenne and Fermat numbers.
    out += [(1 << 61) - 1, (1 << 67) - 1, (1 << 89) - 1, (1 << 101) - 1, (1 << 127) - 1, (1 << 128) + 1]
    # A factor of 15 digits beside one of 25, for ECM's first level.
    out.append(nextprime(10 ** 14 + 12345) * nextprime(10 ** 24 + 6789))
    return out


def main():
    out = sys.stdout
    if sympy.__version__ != SYMPY:
        sys.exit('this script is pinned to SymPy %s, not %s' % (SYMPY, sympy.__version__))
    out.write('// Generated by scripts/ntheory_vectors.py from SymPy %s; do not edit.\n' % SYMPY)
    out.write('// To regenerate, from the root of the repository, in a venv with\n')
    out.write('// sympy==%s:\n//\n' % SYMPY)
    out.write('//     python scripts/ntheory_vectors.py > std/math/ntheory/vectors_test.dx\n//\n')
    out.write('// ntheory_vectors.dx\'s tests draw the same inputs and compare the\n')
    out.write('// checksum of each block of %d cases of each kind.\n\n' % BLOCK)

    es = edges()
    out.write('// Edge numbers: n, whether it is prime, and its factors.\n')
    out.write('let edge_cases: [%d]string = [\n' % len(es))
    for n in es:
        out.write('    "%d %s %s",\n' % (n, flag(isprime(n)), factor_text(n)))
    out.write(']\n\n')

    for i, (name, seed, count, draw) in enumerate(KINDS):
        if i > 0:
            out.write('\n')
        r = Rng(seed)
        sums = []
        h = FNV0
        for i in range(count):
            h = fnv(h, draw(r) + '\n')
            if (i + 1) % BLOCK == 0 or i + 1 == count:
                sums.append(h)
                h = FNV0
        out.write('// %d drawn %s cases, seeded with 0x%x.\n' % (count, name, seed))
        out.write('let %s_count: size = %d\n' % (name, count))
        out.write('let %s_sums: [%d]u64 = [\n' % (name, len(sums)))
        for s in sums:
            out.write('    0x%016x,\n' % s)
        out.write(']\n')


if __name__ == '__main__':
    main()
