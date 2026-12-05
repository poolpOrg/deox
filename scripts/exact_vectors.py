#!/usr/bin/env python3
"""Writes std/linalg/exact/vectors_test.dx: what SymPy's DomainMatrix
answers for the matrices the tests of std/linalg/exact draw.

    python3 -m venv v && v/bin/pip install sympy==1.14.0
    v/bin/python scripts/exact_vectors.py > std/linalg/exact/vectors_test.dx

The matrices are not stored. Both sides draw them from the same small
generator (xorshift64), and the file holds one checksum for each block
of cases of each kind, over the text of every result, written as
exact's format writes it: [[1, -1/3], [0, 2]], a residue as its value
from 0 up to p, and a characteristic polynomial as poly's format,
x**2 - 5*x - 2.
"""

import sys
from fractions import Fraction

import sympy
from sympy import GF, QQ
from sympy.polys.matrices import DomainMatrix
from sympy.polys.matrices.exceptions import DMNonInvertibleMatrixError
from sympy.polys.matrices.normalforms import hermite_normal_form, invariant_factors

SYMPY = '1.14.0'

# SymPy 1.14's lll rounds mu to the nearest integer with math.floor,
# which takes a PythonMPQ through a float: past 2^53 the integer is
# wrong, the basis is not reduced, and lll fails its own assertion.
# Its algorithm is kept, with the floor exact.
import sympy.polys.matrices.lll as _lll
_lll.mfloor = lambda q: q.numerator // q.denominator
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

    def below(self, n):
        return self.next() % n

    def int(self, bits):
        """A signed integer of up to bits bits, zero one time in four."""
        if self.below(4) == 0:
            return 0
        x = 0
        for _ in range((bits + 63) // 64):
            x = (x << 64) | self.next()
        x &= (1 << bits) - 1
        return -x if self.next() & 1 else x


def fnv(h, text):
    for x in text.encode():
        h = ((h ^ x) * 0x100000001b3) & M64
    return h


QQ_BITS = [1, 2, 4, 8]


def qq_entry(r):
    num = r.int(QQ_BITS[r.below(len(QQ_BITS))])
    den = 1 + r.below(12)
    return Fraction(num, den)


def draw(r, entry, combine, maxn):
    """Rows of a matrix: 1 to maxn rows, square one time in two, else 1
    to maxn columns; one time in three with two rows or more, the last
    row a combination of two others, so the rank falls short."""
    nr = 1 + r.below(maxn)
    nc = nr if r.below(2) == 0 else 1 + r.below(maxn)
    rows = [[entry(r) for _ in range(nc)] for _ in range(nr)]
    if nr >= 2 and r.below(3) == 0:
        a = entry(r)
        b = entry(r)
        i = r.below(nr - 1)
        j = r.below(nr - 1)
        rows[nr - 1] = [combine(a, rows[i][k], b, rows[j][k]) for k in range(nc)]
    return rows


def frac_text(q):
    q = Fraction(q)
    return str(q.numerator) if q.denominator == 1 else '%d/%d' % (q.numerator, q.denominator)


def poly_text(cs, coeff_text):
    """poly's format of the coefficients, the highest first."""
    cs = list(cs)
    while cs and cs[0] == 0:
        cs.pop(0)
    if not cs:
        return '0'
    n = len(cs) - 1
    out = []
    first = True
    for k, c in enumerate(cs):
        i = n - k
        if c == 0:
            continue
        t = coeff_text(c)
        neg = False
        if len(t) > 1 and t[0] == '-':
            neg = True
            t = t[1:]
        if first:
            if neg:
                out.append('-')
        else:
            out.append(' - ' if neg else ' + ')
        first = False
        if i == 0:
            out.append(t)
            continue
        if t != '1':
            out.append(t + '*')
        out.append('x')
        if i > 1:
            out.append('**%d' % i)
    return ''.join(out)


def mat_text(rows, entry_text):
    return '[' + ', '.join('[' + ', '.join(entry_text(e) for e in row) + ']' for row in rows) + ']'


def case_text(rows, K, entry, value, entry_text):
    """The results agrees_test.dx writes: the matrix, then for a square
    one det and charpoly, then rank, rref, the pivot columns and the
    nullspace, and for a square one the inverse, or None. entry makes
    an element of K of a drawn entry, value a drawn entry of an element
    of K."""
    nr, nc = len(rows), len(rows[0])
    dm = DomainMatrix([[entry(e) for e in row] for row in rows], (nr, nc), K)
    lift = lambda m: [[value(e) for e in row] for row in m.to_list()]
    parts = [mat_text(rows, entry_text)]
    if nr == nc:
        parts.append(entry_text(value(dm.det())))
        parts.append(poly_text([value(c) for c in dm.charpoly()], entry_text))
    rr, pivots = dm.rref()
    # divide_last scales each nullspace vector so its last entry that is
    # not zero is one: the free column's own, as exact's are. Without
    # it, SymPy 1.14 leaves some of those over GF(p) at -1.
    parts.append(str(dm.rank()))
    parts.append(mat_text(lift(rr), entry_text))
    parts.append(' '.join(str(p) for p in pivots))
    ns = dm.nullspace(divide_last=True).to_list() if len(pivots) < nc else []
    parts.append(' '.join(mat_text([[value(e)] for e in v], entry_text) for v in ns))
    if nr == nc:
        try:
            parts.append(mat_text(lift(dm.inv()), entry_text))
        except DMNonInvertibleMatrixError:
            parts.append('None')
    return ' | '.join(parts)


def qq_case(r):
    rows = draw(r, qq_entry, lambda a, x, b, y: a * x + b * y, 5)
    return case_text(rows, QQ, lambda e: QQ(e.numerator, e.denominator),
                     lambda e: Fraction(int(e.numerator), int(e.denominator)), frac_text)


def gf_case(p, maxn):
    def case(r):
        rows = draw(r, lambda r: r.next() % p, lambda a, x, b, y: (a * x + b * y) % p, maxn)
        K = GF(p)
        return case_text(rows, K, K, lambda e: int(e) % p, str)
    return case


ZZ_BITS = [1, 2, 4, 8, 16, 64]


def zz_dm(rows):
    from sympy import ZZ
    return DomainMatrix([[ZZ(e) for e in row] for row in rows], (len(rows), len(rows[0])), ZZ)


def zz_text(rows):
    """The results agrees_test.dx writes for a matrix of integers: the
    matrix, its determinant for a square one, its Hermite normal form,
    its invariant factors, and the LLL basis of its rows where they are
    no more than its columns, or None where they are dependent."""
    nr, nc = len(rows), len(rows[0])
    dm = zz_dm(rows)
    lift = lambda m: [[int(e) for e in row] for row in m.to_list()]
    parts = [mat_text(rows, str)]
    if nr == nc:
        parts.append(str(int(dm.det())))
    h = hermite_normal_form(dm)
    parts.append(mat_text(lift(h), str) if h.shape[1] > 0 else '[]')
    parts.append(' '.join(str(int(d)) for d in invariant_factors(dm)))
    if nr <= nc:
        # Dependent rows are decided by the rank: SymPy 1.14's lll
        # notices them only where it divides by a zero length, and
        # fails its own assertion on a dependent last row.
        if dm.convert_to(QQ).rank() < nr:
            parts.append('None')
        else:
            parts.append(mat_text(lift(dm.lll()), str))
    return ' | '.join(parts)


def zz_case(maxn):
    def case(r):
        entry = lambda r: r.int(ZZ_BITS[r.below(len(ZZ_BITS))])
        return zz_text(draw(r, entry, lambda a, x, b, y: a * x + b * y, maxn))
    return case


def zzdet_case(r):
    """A square matrix of 12 to 16 rows, past det_int's switch to the
    multimodular determinant, entries of up to 64 bits: its
    determinant alone."""
    n = 12 + r.below(5)
    bits = ZZ_BITS[r.below(len(ZZ_BITS))]
    rows = [[r.int(bits) for _ in range(n)] for _ in range(n)]
    return mat_text(rows, str) + ' | ' + str(int(zz_dm(rows).det()))


KINDS = [
    ('qq', 0x5561, 400, qq_case),
    ('gf2', 0x5562, 300, gf_case(2, 6)),
    ('gf7', 0x5563, 300, gf_case(7, 6)),
    ('gfbig', 0x5564, 200, gf_case(1000000007, 6)),
    ('gf61', 0x5565, 200, gf_case((1 << 61) - 1, 6)),
    ('zz', 0x5566, 400, zz_case(5)),
    ('zzdet', 0x5567, 40, zzdet_case),
]


def main():
    out = sys.stdout
    if sympy.__version__ != SYMPY:
        sys.exit('this script is pinned to SymPy %s, not %s' % (SYMPY, sympy.__version__))
    out.write('// Generated by scripts/exact_vectors.py from SymPy %s; do not edit.\n' % SYMPY)
    out.write('// To regenerate, from the root of the repository, in a venv with\n')
    out.write('// sympy==%s:\n//\n' % SYMPY)
    out.write('//     python scripts/exact_vectors.py > std/linalg/exact/vectors_test.dx\n//\n')
    out.write('// agrees_test.dx draws the same matrices and compares the checksum\n')
    out.write('// of each block of %d cases of each kind.\n' % BLOCK)
    for name, seed, count, case in KINDS:
        r = Rng(seed)
        sums = []
        h = FNV0
        for i in range(count):
            h = fnv(h, case(r) + '\n')
            if (i + 1) % BLOCK == 0 or i + 1 == count:
                sums.append(h)
                h = FNV0
        out.write('\n// %d drawn %s cases, seeded with 0x%x.\n' % (count, name, seed))
        out.write('let %s_count: size = %d\n' % (name, count))
        out.write('let %s_sums: [%d]u64 = [\n' % (name, len(sums)))
        for s in sums:
            out.write('    0x%016x,\n' % s)
        out.write(']\n')


if __name__ == '__main__':
    main()
