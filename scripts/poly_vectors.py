#!/usr/bin/env python3
"""Writes std/math/poly/vectors_test.dx: what SymPy answers for the
polynomial cases the tests of std/math/poly run.

    python3 -m venv v && v/bin/pip install sympy==1.14.0
    v/bin/python scripts/poly_vectors.py > std/math/poly/vectors_test.dx

The polynomials are not stored. Both sides draw them from the same
small generator (xorshift64), and the file holds one checksum for each
block of cases of each kind, over the text of every result, written as
poly's format writes it: x**3 - 2*x + 1, a rational coefficient as
-1/3*x, a residue as its value from 0 up to p.
"""

import sys
from fractions import Fraction

import sympy
from sympy import Poly, symbols, ZZ, QQ

SYMPY = '1.14.0'
M64 = (1 << 64) - 1
BLOCK = 50
FNV0 = 0xcbf29ce484222325
X = symbols('x')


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


COEFF_BITS = [1, 2, 4, 8, 32, 64, 70, 130]


def draw_coeffs(r, maxdeg, coeff):
    """Coefficients from the constant term up; the degree from -1 up to
    maxdeg."""
    n = r.below(maxdeg + 2)
    return [coeff(r) for _ in range(n)]


def zz_coeff(r):
    return r.int(COEFF_BITS[r.below(len(COEFF_BITS))])


def qq_coeff(r):
    num = r.int(COEFF_BITS[r.below(4)])
    den = 1 + r.below(12)
    return Fraction(num, den)


def gf_coeff(p):
    return lambda r: r.next() % p


def trim(cs):
    cs = list(cs)
    while cs and cs[-1] == 0:
        cs.pop()
    return cs


def text(cs, coeff_text):
    """poly's format_in("x") of the coefficients, constant term first."""
    cs = trim(cs)
    if not cs:
        return '0'
    out = []
    first = True
    for i in range(len(cs) - 1, -1, -1):
        c = cs[i]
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


def frac_text(q):
    q = Fraction(q)
    return str(q.numerator) if q.denominator == 1 else '%d/%d' % (q.numerator, q.denominator)


def low_first(p):
    """The coefficients of a SymPy Poly, constant term first."""
    if p.is_zero:
        return []
    return list(reversed(p.all_coeffs()))


def res(a, b):
    """The resultant of a and b. SymPy 1.14's resultant has the wrong
    sign when a's degree is below b's and both are odd: res(x, x**3 + 1)
    is -1 there, where its own Sylvester determinant, and the
    definition lc(a)^deg b times b at a's roots, give 1. So it is taken
    the other way round, with the sign (-1)^(deg a deg b) the
    definition gives."""
    if a.degree() < b.degree():
        sign = -1 if (a.degree() * b.degree()) % 2 else 1
        return sign * b.resultant(a)
    return a.resultant(b)


def zz(cs):
    return Poly(list(reversed(cs)) or [0], X, domain=ZZ)


def qq(cs):
    return Poly([sympy.Rational(c.numerator, c.denominator) for c in reversed(cs)] or [0], X, domain=QQ)


def zz_case(r):
    a = draw_coeffs(r, 8, zz_coeff)
    b = draw_coeffs(r, 6, zz_coeff)
    v = r.int(16)
    A, B = zz(a), zz(b)
    t = lambda p: text([int(c) for c in low_first(p)], str)
    parts = [t(A), t(B), t(A * B), t(A - B), t(A.diff(X)), t(A.compose(B)), str(A.eval(v))]
    if not B.is_zero:
        q, rem = A.pdiv(B)
        parts += [t(q), t(rem)]
    g = A.gcd(B)
    if not g.is_zero and g.LC() < 0:
        g = -g
    parts.append(t(g))
    parts.append(str(A.content()) if not A.is_zero else '0')
    parts.append(str(res(A, B)))
    parts.append(str(A.discriminant()) if A.degree() > 0 else '0')
    return ' | '.join(parts)


def qq_case(r):
    a = draw_coeffs(r, 7, qq_coeff)
    b = draw_coeffs(r, 5, qq_coeff)
    A, B = qq(a), qq(b)
    t = lambda p: text([Fraction(int(c.p), int(c.q)) for c in low_first(p)], frac_text)
    parts = [t(A), t(B), t(A * B)]
    if not B.is_zero:
        q, rem = A.div(B)
        parts += [t(q), t(rem)]
    if A.is_zero and B.is_zero:
        parts += ['0', '0', '0', '0']
    elif B.is_zero:
        # SymPy's gcdex refuses a zero; the answer is a's monic form.
        parts += [t(A.monic()), t(A.monic()), t(Poly(1 / A.LC(), X, domain=QQ)), '0']
    elif A.is_zero:
        parts += [t(B.monic()), t(B.monic()), '0', t(Poly(1 / B.LC(), X, domain=QQ))]
    else:
        s, tt, h = A.gcdex(B)
        parts += [t(A.gcd(B)), t(h), t(s), t(tt)]
    parts.append(frac_text(Fraction(int(res(A, B).p), int(res(A, B).q))) if not (A.is_zero or B.is_zero) else '0')
    d = A.discriminant() if A.degree() > 0 else 0
    parts.append(frac_text(Fraction(int(sympy.Rational(d).p), int(sympy.Rational(d).q))))
    return ' | '.join(parts)


def gf_case(p):
    def case(r):
        a = draw_coeffs(r, 8, gf_coeff(p))
        b = draw_coeffs(r, 6, gf_coeff(p))
        A = Poly(list(reversed(a)) or [0], X, modulus=p)
        B = Poly(list(reversed(b)) or [0], X, modulus=p)
        t = lambda q: text([int(c) % p for c in low_first(q)], str)
        parts = [t(A * B), t(A.diff(X))]
        if not B.is_zero:
            q, rem = A.div(B)
            parts += [t(q), t(rem)]
        parts.append(t(A.gcd(B)))
        parts.append(str(int(res(A, B)) % p) if not (A.is_zero or B.is_zero) else '0')
        return ' | '.join(parts)
    return case


def small_poly(r, maxdeg):
    """A polynomial of degree 1 to maxdeg with coefficients from -9 to 9
    and a nonzero leading one, its coefficients from the constant term
    up."""
    n = 1 + r.below(maxdeg)
    cs = [int(r.below(19)) - 9 for _ in range(n)]
    cs.append(1 + r.below(5))
    return cs


def by_order(fs):
    """Factors in poly's order: by degree, then by the coefficients from
    the highest down."""
    return sorted(fs, key=lambda fe: (len(fe[0]), list(reversed(fe[0]))))


def fzz_case(r):
    """A product of one to three small factors, with multiplicities, times
    a content: SymPy's factor_list."""
    f = Poly(1, X, domain=ZZ)
    for _ in range(1 + r.below(3)):
        f = f * zz(small_poly(r, 4)) ** (1 + r.below(2))
    c = int(r.below(7)) - 3
    if c == 0:
        c = 1
    f = f * c
    cont, fs = f.factor_list()
    fs = by_order([([int(c) for c in low_first(g)], k) for g, k in fs])
    t = lambda cs: text(cs, str)
    return '%s | %d | %s' % (t([int(c) for c in low_first(f)]), int(cont), ' '.join('(%s)^%d' % (t(g), k) for g, k in fs))


def fgf_case(p):
    def case(r):
        cs = draw_coeffs(r, 10, gf_coeff(p))
        f = Poly(list(reversed(cs)) or [0], X, modulus=p)
        t = lambda c: text(c, str)
        if f.degree() < 1:
            return '%s | %s |' % (t([int(c) % p for c in low_first(f)]), str(int(f.LC()) % p if not f.is_zero else 0))
        lc, fs = f.factor_list()
        fs = by_order([([int(c) % p for c in low_first(g)], k) for g, k in fs])
        return '%s | %d | %s' % (t([int(c) % p for c in low_first(f)]), int(lc) % p, ' '.join('(%s)^%d' % (t(g), k) for g, k in fs))
    return case


def roots_case(r):
    """The rational roots of a product of small factors, and how many
    distinct real roots it has."""
    f = Poly(1, X, domain=ZZ)
    for _ in range(1 + r.below(3)):
        f = f * zz(small_poly(r, 3)) ** (1 + r.below(2))
    rs = sorted(sympy.roots(f, filter='Q').keys())
    count = len(set(f.real_roots()))
    return '%s | %s | %d' % (text([int(c) for c in low_first(f)], str), ' '.join(frac_text(Fraction(int(q.p), int(q.q))) for q in rs), count)


KINDS = [
    ('zz', 0x5541, 400, zz_case),
    ('qq', 0x5542, 400, qq_case),
    ('gf2', 0x5543, 200, gf_case(2)),
    ('gf7', 0x5544, 200, gf_case(7)),
    ('gfbig', 0x5545, 200, gf_case(1000000007)),
    ('fzz', 0x5546, 200, fzz_case),
    ('fgf2', 0x5547, 200, fgf_case(2)),
    ('fgf3', 0x5548, 200, fgf_case(3)),
    ('fgf7', 0x5549, 200, fgf_case(7)),
    ('fgfbig', 0x554a, 100, fgf_case(1000000007)),
    ('roots', 0x554b, 200, roots_case),
]

# Polynomials whose real roots are hard to tell apart or many, written
# out with SymPy's real roots to 30 digits.
def hard_roots():
    out = []
    w = Poly(sympy.prod([X - i for i in range(1, 11)]), X)
    out.append(('Wilkinson of degree 10', w))
    out.append(('Mignotte, two roots 3e-8 apart', Poly(X**7 - 2 * (50 * X - 1)**2, X)))
    out.append(('Chebyshev T8', Poly(sympy.chebyshevt(8, X), X)))
    out.append(('x^5 - x - 1', Poly(X**5 - X - 1, X)))
    out.append(('(x^2 - 2)(x^2 - 3)', Poly((X**2 - 2) * (X**2 - 3), X)))
    out.append(('a double root and its neighbour', Poly((X - 1)**2 * (X - Rational_(10001, 10000)), X)))
    return out


def Rational_(a, b):
    return sympy.Rational(a, b)


def main():
    out = sys.stdout
    if sympy.__version__ != SYMPY:
        sys.exit('this script is pinned to SymPy %s, not %s' % (SYMPY, sympy.__version__))
    out.write('// Generated by scripts/poly_vectors.py from SymPy %s; do not edit.\n' % SYMPY)
    out.write('// To regenerate, from the root of the repository, in a venv with\n')
    out.write('// sympy==%s:\n//\n' % SYMPY)
    out.write('//     python scripts/poly_vectors.py > std/math/poly/vectors_test.dx\n//\n')
    out.write('// agrees_test.dx draws the same polynomials and compares the checksum\n')
    out.write('// of each block of %d cases of each kind.\n' % BLOCK)
    out.write('\n// Polynomials with hard real roots: a name, the coefficients from the\n')
    out.write('// constant term up, and SymPy\'s real roots to 30 digits.\n')
    hs = hard_roots()
    out.write('let hard_roots: [%d]string = [\n' % len(hs))
    for name, f in hs:
        cs = [Fraction(int(c.p), int(c.q)) for c in low_first(f)]
        rs = sorted(set(sympy.re(z) for z in f.nroots(n=30, maxsteps=200) if abs(sympy.im(z)) < 1e-20))
        texts = []
        for v in rs:
            t = sympy.Float(v, 30).__format__('.28e')
            # A multiple root comes once per copy, equal to 25 digits.
            if not texts or texts[-1][:22] != t[:22]:
                texts.append(t)
        out.write('    "%s | %s | %s",\n' % (name, ' '.join(frac_text(c) for c in cs), ' '.join(texts)))
    out.write(']\n')
    for name, seed, count, draw in KINDS:
        r = Rng(seed)
        sums = []
        h = FNV0
        for i in range(count):
            h = fnv(h, draw(r) + '\n')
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
