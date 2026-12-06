#!/usr/bin/env python3
"""Writes ok/wide128.dx, the test of 128-bit integer arithmetic, and
prints the output it must produce.

Every operation is run over every pair of edge values and its results
folded into a digest; the digests printed here are computed with
Python's integers, which have no width. Run it from this directory:

    python3 wide128.py > wide128.want

and paste the output into the wantOut of the test (internal/cgen)."""

U_MAX = 2**128 - 1
I_MIN, I_MAX = -(2**127), 2**127 - 1
U_EDGES = [0, 1, 2**63, 2**64 - 1, 2**64, 2**127 - 1, 2**127, 2**128 - 1]
I_EDGES = [0, 1, 2**63, 2**64 - 1, 2**64, 2**127 - 1, -1, -(2**63), -(2**64 - 1), -(2**64), -(2**127 - 1), -(2**127)]
SHIFTS = [0, 1, 63, 64, 65, 127]

FNV_OFFSET, FNV_PRIME, M64 = 14695981039346656037, 1099511628211, 2**64 - 1


def mix(h, x):
    return ((h ^ x) * FNV_PRIME) & M64


def fold(h, x):
    """Folds a 128-bit value, signed or not, by its two's complement halves."""
    x &= U_MAX
    return mix(mix(h, x & M64), x >> 64)


def wrap(x, signed):
    x &= U_MAX
    if signed and x > I_MAX:
        x -= 2**128
    return x


def tdiv(a, b):
    """Division truncated toward zero, as the language divides."""
    q = abs(a) // abs(b)
    return -q if (a < 0) != (b < 0) else q


def digests(edges, signed):
    lo, hi = (I_MIN, I_MAX) if signed else (0, U_MAX)
    out = []
    for name, f in (("add", lambda a, b: a + b), ("sub", lambda a, b: a - b), ("mul", lambda a, b: a * b)):
        w = s = c = p = FNV_OFFSET
        for a in edges:
            for b in edges:
                r = f(a, b)
                w = fold(w, wrap(r, signed))
                s = fold(s, min(max(r, lo), hi))
                if lo <= r <= hi:
                    c = fold(mix(c, 1), r)
                    p = fold(p, r)  # the plain operator, where it does not trap
                else:
                    c = mix(c, 0)
        out.append(f"{name} {w:016x} {s:016x} {c:016x} {p:016x}")
    d = m = FNV_OFFSET
    for a in edges:
        for b in edges:
            if b == 0 or (signed and a == I_MIN and b == -1):
                continue
            q = tdiv(a, b)
            d = fold(d, q)
            m = fold(m, a - q * b)
    out.append(f"div {d:016x} {m:016x}")
    l = r = FNV_OFFSET
    for a in edges:
        for n in SHIFTS:
            l = fold(l, wrap(a << n, signed))
            r = fold(r, a >> n)  # arithmetic for a negative value, as Python's is
    out.append(f"shift {l:016x} {r:016x}")
    if signed:
        n = FNV_OFFSET
        for a in edges:
            if a != I_MIN:
                n = fold(n, -a)
        out.append(f"neg {n:016x}")
    # The conversion to the other 128-bit type, of the values it holds.
    v = FNV_OFFSET
    for a in edges:
        if 0 <= a <= I_MAX:
            v = fold(v, a)
    out.append(f"conv {v:016x}")
    return out


def table(edges):
    return ",\n".join(f"    {e}" for e in edges)


PROGRAM = '''// 128-bit integers trap as every integer does (SPEC §4.3), and their
// wrapping, saturating and checked operations are right at the edges:
// every operation runs over every pair of edge values and its results
// are folded into a digest, which wide128.py computed with Python's
// integers. An argument names an operation that must trap instead.
//
// Written by wide128.py; change that, not this.
import "os"

let u_edges: [@NU@]u128 = [
@U@,
]

let i_edges: [@NI@]i128 = [
@I@,
]

let shifts: [6]uint = [0, 1, 63, 64, 65, 127]

let offset: u64 = 14695981039346656037

fn mix(h: u64, x: u64) -> u64 { return u64.wrapping_mul(h ^ x, 1099511628211) }

fn fold(h: u64, x: u128) -> u64 { return mix(mix(h, u64.truncate(x)), u64.truncate(x >> 64)) }

fn ifold(h: u64, x: i128) -> u64 { return fold(h, u128.truncate(x)) }

fn unsigned() {
    var w = [offset, offset, offset]
    var s = [offset, offset, offset]
    var c = [offset, offset, offset]
    var p = [offset, offset, offset]
    var d = offset
    var m = offset
    for a in u_edges {
        for b in u_edges {
            w[0] = fold(w[0], u128.wrapping_add(a, b))
            w[1] = fold(w[1], u128.wrapping_sub(a, b))
            w[2] = fold(w[2], u128.wrapping_mul(a, b))
            s[0] = fold(s[0], u128.saturating_add(a, b))
            s[1] = fold(s[1], u128.saturating_sub(a, b))
            s[2] = fold(s[2], u128.saturating_mul(a, b))
            match u128.checked_add(a, b) {
                Some(r) => {
                    c[0] = fold(mix(c[0], 1), r)
                    p[0] = fold(p[0], a + b)
                }
                None    => c[0] = mix(c[0], 0)
            }
            match u128.checked_sub(a, b) {
                Some(r) => {
                    c[1] = fold(mix(c[1], 1), r)
                    p[1] = fold(p[1], a - b)
                }
                None    => c[1] = mix(c[1], 0)
            }
            match u128.checked_mul(a, b) {
                Some(r) => {
                    c[2] = fold(mix(c[2], 1), r)
                    p[2] = fold(p[2], a * b)
                }
                None    => c[2] = mix(c[2], 0)
            }
            if b != 0 {
                d = fold(d, a / b)
                m = fold(m, a % b)
            }
        }
    }
    var l = offset
    var r = offset
    for a in u_edges {
        for n in shifts {
            l = fold(l, a << n)
            r = fold(r, a >> n)
        }
    }
    println(f"u128 add {w[0]:016x} {s[0]:016x} {c[0]:016x} {p[0]:016x}")
    println(f"u128 sub {w[1]:016x} {s[1]:016x} {c[1]:016x} {p[1]:016x}")
    println(f"u128 mul {w[2]:016x} {s[2]:016x} {c[2]:016x} {p[2]:016x}")
    var v = offset
    for a in u_edges {
        if a <= u_edges[5] { v = ifold(v, i128(a)) }
    }
    println(f"u128 div {d:016x} {m:016x}")
    println(f"u128 shift {l:016x} {r:016x}")
    println(f"u128 conv {v:016x}")
}

fn signed() {
    let min = i_edges[@NI@ - 1]
    var w = [offset, offset, offset]
    var s = [offset, offset, offset]
    var c = [offset, offset, offset]
    var p = [offset, offset, offset]
    var d = offset
    var m = offset
    for a in i_edges {
        for b in i_edges {
            w[0] = ifold(w[0], i128.wrapping_add(a, b))
            w[1] = ifold(w[1], i128.wrapping_sub(a, b))
            w[2] = ifold(w[2], i128.wrapping_mul(a, b))
            s[0] = ifold(s[0], i128.saturating_add(a, b))
            s[1] = ifold(s[1], i128.saturating_sub(a, b))
            s[2] = ifold(s[2], i128.saturating_mul(a, b))
            match i128.checked_add(a, b) {
                Some(r) => {
                    c[0] = ifold(mix(c[0], 1), r)
                    p[0] = ifold(p[0], a + b)
                }
                None    => c[0] = mix(c[0], 0)
            }
            match i128.checked_sub(a, b) {
                Some(r) => {
                    c[1] = ifold(mix(c[1], 1), r)
                    p[1] = ifold(p[1], a - b)
                }
                None    => c[1] = mix(c[1], 0)
            }
            match i128.checked_mul(a, b) {
                Some(r) => {
                    c[2] = ifold(mix(c[2], 1), r)
                    p[2] = ifold(p[2], a * b)
                }
                None    => c[2] = mix(c[2], 0)
            }
            if b != 0 && !(a == min && b == -1) {
                d = ifold(d, a / b)
                m = ifold(m, a % b)
            }
        }
    }
    var l = offset
    var r = offset
    var n = offset
    for a in i_edges {
        for k in shifts {
            l = ifold(l, a << k)
            r = ifold(r, a >> k)
        }
        if a != min { n = ifold(n, -a) }
    }
    println(f"i128 add {w[0]:016x} {s[0]:016x} {c[0]:016x} {p[0]:016x}")
    println(f"i128 sub {w[1]:016x} {s[1]:016x} {c[1]:016x} {p[1]:016x}")
    println(f"i128 mul {w[2]:016x} {s[2]:016x} {c[2]:016x} {p[2]:016x}")
    println(f"i128 div {d:016x} {m:016x}")
    var v = offset
    for a in i_edges {
        if a >= 0 { v = fold(v, u128(a)) }
    }
    println(f"i128 shift {l:016x} {r:016x}")
    println(f"i128 neg {n:016x}")
    println(f"i128 conv {v:016x}")
}

// trap runs one operation that must not return. The operands are read
// from the edge tables, so nothing is folded when the program is built.
fn trap(what: string) {
    let umax = u_edges[@NU@ - 1]
    let imax = i_edges[5]
    let imin = i_edges[@NI@ - 1]
    let zero = u_edges[0]
    println(what)
    match what {
        "umul"   => println(f"{u_edges[6] * 2}")
        "uadd"   => println(f"{umax + 1}")
        "usub"   => println(f"{zero - 1}")
        "iadd"   => println(f"{imax + 1}")
        "imul"   => println(f"{i_edges[4] * i_edges[4]}")
        "iminus" => println(f"{imin * -1}")
        "ineg"   => println(f"{-imin}")
        "idiv"   => println(f"{imin / -1}")
        "udiv0"  => println(f"{umax / zero}")
        "irem0"  => println(f"{imax % i_edges[0]}")
        "ushl"   => println(f"{umax << (uint(u_edges[1]) * 128)}")
        "ishr"   => println(f"{imin >> (uint(u_edges[1]) * 128)}")
        "uconv"  => println(f"{i128(u_edges[6])}")
        "iconv"  => println(f"{u128(imin)}")
        _        => println("unknown")
    }
    println("returned")
}

fn main() {
    let args = os.args()
    if args.len() > 1 {
        trap(args[1])
        return
    }
    unsigned()
    signed()
}
'''


def main():
    src = PROGRAM.replace("@NU@", str(len(U_EDGES))).replace("@NI@", str(len(I_EDGES)))
    src = src.replace("@U@", table(U_EDGES)).replace("@I@", table(I_EDGES))
    with open("ok/wide128.dx", "w") as f:
        f.write(src)
    for line in digests(U_EDGES, False):
        print("u128 " + line)
    for line in digests(I_EDGES, True):
        print("i128 " + line)


main()
