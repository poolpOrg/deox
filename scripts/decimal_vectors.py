#!/usr/bin/env python3
"""What Python's decimal module answers for the operations of
std/math/decimal.

    python3 scripts/decimal_vectors.py > std/math/decimal/vectors_test.dx
    python3 scripts/decimal_vectors.py answer FILE

Without arguments it writes the checksums the tests of std/math/decimal
compare: both sides draw the same operands from the same small
generator, and the file holds one checksum for each block of cases
over the text of every result. With `answer` it answers a file of
requests, one a line, `OP MODE SCALE A B`, as internal/cgen's
testdata/numbers.dx does for the test that compares the two
(TestDecimalInterop).

Everything is computed by the decimal module, at a precision no
operand here can exhaust, and then held to the rules of the library: a
coefficient of at most 38 digits, a scale from 0 to 38, zeros dropped
from the end of a fraction only when the result would not fit
otherwise, and no negative zero.
"""

import re
import sys
from decimal import (Context, Decimal, DivisionByZero, InvalidOperation, Overflow, ROUND_CEILING, ROUND_DOWN,
                     ROUND_FLOOR, ROUND_HALF_EVEN, ROUND_HALF_UP, ROUND_UP)

M64 = (1 << 64) - 1
LIMIT = 10 ** 38
CTX = Context(prec=400, rounding=ROUND_HALF_EVEN, Emax=999999, Emin=-999999,
              traps=[InvalidOperation, DivisionByZero, Overflow])
MODES = ['half_even', 'half_up', 'down', 'up', 'ceiling', 'floor']
ROUNDING = dict(zip(MODES, [ROUND_HALF_EVEN, ROUND_HALF_UP, ROUND_DOWN, ROUND_UP, ROUND_CEILING, ROUND_FLOOR]))
BLOCK = 50
CASES = 4000
SEED = 0xD1B54A32D192ED03
NUMBER = re.compile(r'[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?\Z', re.ASCII)


class Problem(Exception):
    pass


def parts(d):
    sign, digits, exp = d.as_tuple()
    return bool(sign), int(''.join(map(str, digits))), -exp


def fit(d):
    """The library's (neg, coefficient, scale) for an exact result."""
    neg, coeff, scale = parts(d)
    if coeff == 0:
        return False, 0, min(max(scale, 0), 38)
    if scale < 0:
        if -scale > 40:
            raise Problem('overflow')
        coeff *= 10 ** -scale
        scale = 0
    while scale > 0 and (scale > 38 or coeff >= LIMIT) and coeff % 10 == 0:
        coeff //= 10
        scale -= 1
    if scale > 38 or coeff >= LIMIT:
        raise Problem('overflow')
    return neg, coeff, scale


def exact(d):
    """The same for a result whose scale was asked for."""
    neg, coeff, scale = parts(d)
    if coeff >= LIMIT:
        raise Problem('overflow')
    return neg and coeff != 0, coeff, scale


def dec(v):
    neg, coeff, scale = v
    return Decimal((int(neg), tuple(map(int, str(coeff))), -scale))


def text(v):
    neg, coeff, scale = v
    digits = str(coeff)
    if scale:
        digits = digits.rjust(scale + 1, '0')
        digits = digits[:-scale] + '.' + digits[-scale:]
    return ('-' if neg and coeff else '') + digits


def parse(s):
    m = NUMBER.match(s)
    if not m:
        raise Problem('syntax')
    if m.group(2) and len(m.group(2)) > 8:
        # An exponent beyond what the module itself reads: zero stays
        # zero, anything else is out of reach.
        if m.group(1).strip('0.'):
            raise Problem('overflow')
        return False, 0, 38 if '-' in m.group(2) else 0
    d = Decimal(s)
    if d != 0 and abs(d.adjusted()) > 5000:
        raise Problem('overflow')
    return fit(d)


def unit(scale):
    return Decimal((0, (1,), -scale))


def answer(op, mode, scale, a, b):
    rounding = ROUNDING[mode]
    if op == 'parse':
        return text(parse(a))
    if op == 'fromf':
        x = float(a)
        if x != x or x in (float('inf'), float('-inf')):
            raise Problem('notfinite')
        # A float with no fraction has scale 0: repr's ".0" is not a digit.
        d = Decimal(repr(x).removesuffix('.0'))
        if -d.as_tuple().exponent > 38:
            d = d.quantize(unit(38), rounding=ROUND_HALF_EVEN, context=CTX)
        return text(fit(d))
    x = parse(a)
    da = dec(x)
    if op == 'round':
        return text(exact(da.quantize(unit(scale), rounding=rounding, context=CTX)) if scale < x[2] else x)
    if op == 'quant':
        if scale > 38:
            raise Problem('overflow')
        return text(exact(da.quantize(unit(scale), rounding=rounding, context=CTX)))
    if op == 'norm':
        neg, coeff, s = x
        while s > 0 and coeff % 10 == 0:
            coeff //= 10
            s -= 1
        return text((neg, coeff, 0 if coeff == 0 else s))
    if op == 'sci':
        return format(da, 'E')
    if op == 'f64':
        return '%.16e' % float(da)
    if op == 'int':
        if da != da.to_integral_value():
            raise Problem('inexact')
        if not -2 ** 63 <= int(da) < 2 ** 63:
            raise Problem('overflow')
        return str(int(da))
    y = parse(b)
    db = dec(y)
    if op == 'add':
        return text(fit(CTX.add(da, db)))
    if op == 'sub':
        return text(fit(CTX.subtract(da, db)))
    if op == 'mul':
        return text(fit(CTX.multiply(da, db)))
    if op == 'addr':
        r = fit(CTX.add(da, db))
        return text(exact(dec(r).quantize(unit(scale), rounding=rounding, context=CTX)) if scale < r[2] else r)
    if op == 'subr':
        r = fit(CTX.subtract(da, db))
        return text(exact(dec(r).quantize(unit(scale), rounding=rounding, context=CTX)) if scale < r[2] else r)
    if op == 'mulr':
        if scale > 38:
            raise Problem('overflow')
        return text(exact(CTX.multiply(da, db).quantize(unit(scale), rounding=rounding, context=CTX)))
    if op == 'cmp':
        return str(int(CTX.compare(da, db)))
    if db == 0:
        raise Problem('div0')
    if op == 'div':
        if scale > 38:
            raise Problem('overflow')
        return text(exact(CTX.divide(da, db).quantize(unit(scale), rounding=rounding, context=CTX)))
    if op == 'divrem':
        q, r = CTX.divmod(da, db)
        return text(exact(q)) + ' ' + text(fit(r))
    raise Problem('unknown operation ' + op)


def reply(op, mode, scale, a, b):
    try:
        return answer(op, mode, scale, a, b)
    except Problem as p:
        return 'error: ' + str(p)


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


def draw(r):
    kind = r.next() % 6
    n = 1 + r.next() % 38
    x = r.next()
    y = r.next()
    if kind == 0:
        coeff = (x | y << 64) % 10 ** n
    elif kind == 1:
        coeff = x % 10 ** 7
    elif kind == 2:
        coeff = 10 ** n - 1
    elif kind == 3:
        coeff = 10 ** (n - 1)
    elif kind == 4:
        coeff = (x % 10 ** 6) * 10 + 5
    else:
        coeff = x % 10 ** (1 + n % 18)
    s = r.next() % 39
    if kind == 1:
        scale = 2
    elif s % 2 == 0:
        scale = s % 7
    else:
        scale = s
    neg = r.next() & 1 == 1
    return neg and coeff != 0, coeff, scale


def case_text(a, b, mode, scale):
    ta, tb = text(a), text(b)
    ops = ['add', 'sub', 'mul', 'mulr', 'div', 'divrem', 'cmp', 'round', 'quant', 'norm', 'sci', 'f64', 'int']
    return ' '.join(reply(op, mode, scale, ta, tb) for op in ops) + '\n'


def fnv(h, s):
    for x in s.encode():
        h = ((h ^ x) * 0x100000001b3) & M64
    return h


def vectors(out):
    r = Rng(SEED)
    sums = []
    h = 0xcbf29ce484222325
    for i in range(CASES):
        a, b = draw(r), draw(r)
        mode = MODES[r.next() % 6]
        scale = r.next() % 39
        if scale % 3:
            scale %= 5
        h = fnv(h, case_text(a, b, mode, scale))
        if (i + 1) % BLOCK == 0:
            sums.append(h)
            h = 0xcbf29ce484222325
    out.write('// Generated by scripts/decimal_vectors.py from Python\'s decimal module;\n')
    out.write('// do not edit. To regenerate, from the root of the repository:\n//\n')
    out.write('//     python3 scripts/decimal_vectors.py > std/math/decimal/vectors_test.dx\n//\n')
    out.write('// decimal_test.dx draws the same operands and compares the checksum of\n')
    out.write('// each block of %d cases.\n\n' % BLOCK)
    out.write('let case_count: size = %d\n\n' % CASES)
    out.write('// The checksum of each block of cases.\n')
    out.write('let block_sums: [%d]u64 = [\n' % len(sums))
    for s in sums:
        out.write('    0x%016x,\n' % s)
    out.write(']\n')


def main():
    if len(sys.argv) == 3 and sys.argv[1] == 'answer':
        for line in open(sys.argv[2]):
            f = line.rstrip('\n').split(' ')
            if len(f) == 5:
                print(reply(f[0], f[1], int(f[2]), f[3], f[4]))
        return
    vectors(sys.stdout)


if __name__ == '__main__':
    main()
