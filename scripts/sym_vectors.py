#!/usr/bin/env python3
"""Writes std/math/sym/vectors_test.dx: expressions drawn from a
grammar, each with SymPy's automatic evaluation of it, its str and its
latex.

    python3 -m venv v && v/bin/pip install sympy==1.14.0
    v/bin/python scripts/sym_vectors.py > std/math/sym/vectors_test.dx

Each case is the input text, in the syntax sym.parse and SymPy's
sympify both read, and in the one form where they read it alike: every
operation parenthesized, a quotient written (a)*((b)**-1) and a
negation (-1)*(a). sym.parse reads a product as one product, as SymPy
prints it, so x/(2*(x + y)) is x times a half times 1/(x + y), which
is what SymPy's str of that product says; sympify evaluates 2*(x + y)
first and distributes it. then SymPy's str and latex of the result, separated
by tabs. agrees_test.dx parses the input and SymPy's str and holds the
two canonical forms equal, which is blind to the order of terms.

The grammar keeps to what docs/symbolic.md's canonical form claims:
sums, products, quotients by what is not zero, integer powers of
anything, fractional and
symbolic powers of symbols, square roots of small integers, and the
functions at a symbol, a multiple of one, a difference of two, or the
special values the canonical form evaluates. There is no i among the
leaves: SymPy divides by a Gaussian rational, 1/(2 + I) being
(2 - I)/5, and std/math/sym does not; logarithms of negative numbers
bring i in. A case whose result holds
an infinity or a node std/math/sym has not is drawn again.
"""

import random
import sys

import sympy
from sympy import latex, sympify

SYMPY = '1.14.0'
COUNT = 3000
SEED = 469

SYMS = ['x', 'y', 'z']
TRIG_PI = ['0', 'pi', '-pi', 'pi/2', 'pi/3', 'pi/4', 'pi/6', '2*pi/3', '3*pi/4', '5*pi/6',
           '7*pi/6', '-pi/3', '-pi/4', '3*pi/2', '2*pi', '-5*pi/6', '4*pi/3', '11*pi/6']
TAN_PI = ['0', 'pi', 'pi/3', 'pi/4', 'pi/6', '2*pi/3', '3*pi/4', '5*pi/6', '-pi/3', '-pi/6', '7*pi/4']
INV_VALUES = ['0', '1', '-1', '1/2', '-1/2', 'sqrt(2)/2', 'sqrt(3)/2', '-sqrt(3)/2']
ATAN_VALUES = ['0', '1', '-1', 'sqrt(3)', '-sqrt(3)', 'sqrt(3)/3']
FUNCS = ['sin', 'cos', 'tan', 'exp', 'log', 'sinh', 'cosh', 'tanh',
         'asin', 'acos', 'atan', 'asinh', 'acosh', 'atanh']
ALLOWED = {'Integer', 'Rational', 'Half', 'One', 'Zero', 'NegativeOne', 'Symbol', 'Pi', 'Exp1',
           'ImaginaryUnit', 'Add', 'Mul', 'Pow', 'exp', 'log', 'sin', 'cos', 'tan', 'asin', 'acos',
           'atan', 'sinh', 'cosh', 'tanh', 'asinh', 'acosh', 'atanh'}


def sym(r):
    return r.choice(SYMS)


def leaf(r):
    k = r.random()
    if k < 0.45:
        return sym(r)
    if k < 0.65:
        return str(r.randint(-3, 6))
    if k < 0.73:
        return '%d/%d' % (r.choice([-3, -1, 1, 2, 5]), r.choice([2, 3, 4, 7]))
    if k < 0.78:
        return 'pi'
    if k < 0.85:
        return 'E'
    if k < 0.93:
        return 'sqrt(%d)' % r.choice([2, 3, 5, 6, 8, 12, 18, 50])
    return '%d**%s' % (r.choice([2, 3]), sym(r))


def fn_arg(r, f):
    """An argument the canonical form treats as SymPy does for f."""
    s = sym(r)
    k = r.random()
    if f in ('sin', 'cos') and k < 0.35:
        return r.choice(TRIG_PI)
    if f == 'tan' and k < 0.35:
        return r.choice(TAN_PI)
    if f in ('asin', 'acos') and k < 0.35:
        return r.choice(INV_VALUES)
    if f == 'atan' and k < 0.35:
        return r.choice(ATAN_VALUES)
    if f == 'exp' and k < 0.3:
        return r.choice(['0', '1', '2', '-1', 'log(%s)' % s, '2*log(%s)' % s, '-log(%s)' % s, '1/2*log(%s)' % s])
    if f == 'log' and k < 0.3:
        return r.choice(['1', 'E', '2', '1/2', '1/3', '-1', '-2', '2/3', 'exp(2)', 'exp(%s)' % s])
    if f in ('sin', 'cos', 'tan') and k < 0.45:
        g = {'sin': 'asin', 'cos': 'acos', 'tan': 'atan'}[f]
        return '%s(%s)' % (r.choice(['asin', 'acos', 'atan', g]), s)
    if f in ('sinh', 'cosh', 'tanh', 'asinh', 'atanh') and k < 0.4:
        return r.choice(['0', '-%s' % s, '2*%s' % s])
    if f == 'acosh' and k < 0.3:
        return '1'
    if k < 0.6:
        return s
    if k < 0.75:
        return '%d*%s' % (r.choice([-3, -2, -1, 2, 3]), s)
    if k < 0.85 and f not in ('acos', 'acosh'):
        return '-%s' % s
    if k < 0.93:
        a, b = r.sample(SYMS, 2)
        return '%s - %s' % (a, b)
    return '%s**2' % s


def gen(r, depth):
    if depth == 0 or r.random() < 0.25:
        return leaf(r)
    k = r.random()
    a = lambda: gen(r, depth - 1)
    if k < 0.22:
        return '(%s) + (%s)' % (a(), a())
    if k < 0.34:
        return '(%s) - (%s)' % (a(), a())
    if k < 0.56:
        return '(%s)*(%s)' % (a(), a())
    if k < 0.66:
        return '(%s)*((%s)**-1)' % (a(), nonzero(r, depth - 1))
    if k < 0.76:
        n = r.choice([-2, -1, 2, 2, 3])
        return '(%s)**%d' % (nonzero(r, depth - 1) if n < 0 else a(), n)
    if k < 0.82:
        return '%s**(%s)' % (sym(r), r.choice(['1/2', '3/2', '-1/2', '1/3', '2/3', 'y', '2*y', '-y', 'x']))
    if k < 0.85:
        return 'sqrt(%s)' % sym(r)
    if k < 0.88:
        return '(-1)*(%s)' % a()
    f = r.choice(FUNCS)
    return '%s(%s)' % (f, fn_arg(r, f))


def nonzero(r, depth):
    """An expression that is not zero, to divide by."""
    while True:
        b = gen(r, depth)
        if sympify(b) != 0:
            return b


def ok(e):
    for n in sympy.preorder_traversal(e):
        if type(n).__name__ not in ALLOWED:
            return False
    return True


def escape(s):
    return s.replace('\\', '\\\\').replace('"', '\\"')


def main():
    if sympy.__version__ != SYMPY:
        sys.exit('this script is pinned to SymPy %s, not %s' % (SYMPY, sympy.__version__))
    r = random.Random(SEED)
    cases = []
    seen = set()
    while len(cases) < COUNT:
        text = gen(r, r.randint(1, 4))
        if text in seen:
            continue
        seen.add(text)
        e = sympify(text)
        if not ok(e):
            continue
        cases.append('%s\t%s\t%s' % (text, str(e), latex(e)))
    out = sys.stdout
    out.write('// Generated by scripts/sym_vectors.py from SymPy %s; do not edit.\n' % SYMPY)
    out.write('// To regenerate, from the root of the repository, in a venv with\n')
    out.write('// sympy==%s:\n//\n' % SYMPY)
    out.write('//     python scripts/sym_vectors.py > std/math/sym/vectors_test.dx\n//\n')
    out.write('// Each case: the input, SymPy\'s str of it, and its latex, by tabs.\n\n')
    out.write('let sym_cases: [%d]string = [\n' % len(cases))
    for c in cases:
        out.write('    "%s",\n' % escape(c).replace('\t', '\\t'))
    out.write(']\n')


if __name__ == '__main__':
    main()
