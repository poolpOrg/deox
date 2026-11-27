// 128-bit integers trap as every integer does (SPEC §4.3), and their
// wrapping, saturating and checked operations are right at the edges:
// every operation runs over every pair of edge values and its results
// are folded into a digest, which wide128.py computed with Python's
// integers. An argument names an operation that must trap instead.
//
// Written by wide128.py; change that, not this.
import "os"

let u_edges: [8]u128 = [
    0,
    1,
    9223372036854775808,
    18446744073709551615,
    18446744073709551616,
    170141183460469231731687303715884105727,
    170141183460469231731687303715884105728,
    340282366920938463463374607431768211455,
]

let i_edges: [12]i128 = [
    0,
    1,
    9223372036854775808,
    18446744073709551615,
    18446744073709551616,
    170141183460469231731687303715884105727,
    -1,
    -9223372036854775808,
    -18446744073709551615,
    -18446744073709551616,
    -170141183460469231731687303715884105727,
    -170141183460469231731687303715884105728,
]

let shifts: [6]uint = [0, 1, 63, 64, 65, 127]

let offset: u64 = 14695981039346656037

fn mix(h: u64, x: u64) -> u64 { return u64.wrapping_mul(h ^ x, 1099511628211) }

fn fold(h: u64, x: u128) -> u64 { return mix(mix(h, u64.truncate(x)), u64.truncate(x >> 64)) }

fn ifold(h: u64, x: i128) -> u64 { return fold(h, u128.truncate(x)) }

fn unsigned() {
    mut w = [offset, offset, offset]
    mut s = [offset, offset, offset]
    mut c = [offset, offset, offset]
    mut p = [offset, offset, offset]
    mut d = offset
    mut m = offset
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
    mut l = offset
    mut r = offset
    for a in u_edges {
        for n in shifts {
            l = fold(l, a << n)
            r = fold(r, a >> n)
        }
    }
    print(f"u128 add {w[0]:016x} {s[0]:016x} {c[0]:016x} {p[0]:016x}")
    print(f"u128 sub {w[1]:016x} {s[1]:016x} {c[1]:016x} {p[1]:016x}")
    print(f"u128 mul {w[2]:016x} {s[2]:016x} {c[2]:016x} {p[2]:016x}")
    mut v = offset
    for a in u_edges {
        if a <= u_edges[5] { v = ifold(v, i128(a)) }
    }
    print(f"u128 div {d:016x} {m:016x}")
    print(f"u128 shift {l:016x} {r:016x}")
    print(f"u128 conv {v:016x}")
}

fn signed() {
    let min = i_edges[12 - 1]
    mut w = [offset, offset, offset]
    mut s = [offset, offset, offset]
    mut c = [offset, offset, offset]
    mut p = [offset, offset, offset]
    mut d = offset
    mut m = offset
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
    mut l = offset
    mut r = offset
    mut n = offset
    for a in i_edges {
        for k in shifts {
            l = ifold(l, a << k)
            r = ifold(r, a >> k)
        }
        if a != min { n = ifold(n, -a) }
    }
    print(f"i128 add {w[0]:016x} {s[0]:016x} {c[0]:016x} {p[0]:016x}")
    print(f"i128 sub {w[1]:016x} {s[1]:016x} {c[1]:016x} {p[1]:016x}")
    print(f"i128 mul {w[2]:016x} {s[2]:016x} {c[2]:016x} {p[2]:016x}")
    print(f"i128 div {d:016x} {m:016x}")
    mut v = offset
    for a in i_edges {
        if a >= 0 { v = fold(v, u128(a)) }
    }
    print(f"i128 shift {l:016x} {r:016x}")
    print(f"i128 neg {n:016x}")
    print(f"i128 conv {v:016x}")
}

// trap runs one operation that must not return. The operands are read
// from the edge tables, so nothing is folded when the program is built.
fn trap(what: string) {
    let umax = u_edges[8 - 1]
    let imax = i_edges[5]
    let imin = i_edges[12 - 1]
    let zero = u_edges[0]
    print(what)
    match what {
        "umul"   => print(f"{u_edges[6] * 2}")
        "uadd"   => print(f"{umax + 1}")
        "usub"   => print(f"{zero - 1}")
        "iadd"   => print(f"{imax + 1}")
        "imul"   => print(f"{i_edges[4] * i_edges[4]}")
        "iminus" => print(f"{imin * -1}")
        "ineg"   => print(f"{-imin}")
        "idiv"   => print(f"{imin / -1}")
        "udiv0"  => print(f"{umax / zero}")
        "irem0"  => print(f"{imax % i_edges[0]}")
        "ushl"   => print(f"{umax << (uint(u_edges[1]) * 128)}")
        "ishr"   => print(f"{imin >> (uint(u_edges[1]) * 128)}")
        "uconv"  => print(f"{i128(u_edges[6])}")
        "iconv"  => print(f"{u128(imin)}")
        _        => print("unknown")
    }
    print("returned")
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
