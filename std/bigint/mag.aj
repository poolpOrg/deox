// Magnitudes: the arithmetic of natural numbers under Int. A magnitude
// is its limbs of 64 bits, least significant first, with no zero limb
// at the top, so zero is the empty list and the length says the size.
// Products of two limbs are formed in 128 bits.

import "math"

@inline fn lo(x: u128) -> u64 {
    return u64.truncate(x)
}

@inline fn hi(x: u128) -> u64 {
    return u64.truncate(x >> 64)
}

// a * b + c + d, which always fits: (2^64-1)^2 + 2(2^64-1) = 2^128-1.
@inline fn muladd(a: u64, b: u64, c: u64, d: u64) -> u128 {
    return u128.wrapping_add(u128.wrapping_add(u128.wrapping_mul(u128(a), u128(b)), u128(c)), u128(d))
}

// a + b + carry.
@inline fn adc(a: u64, b: u64, carry: u64) -> u128 {
    return u128.wrapping_add(u128.wrapping_add(u128(a), u128(b)), u128(carry))
}

// a - b - borrow; the borrow out is bit 64 of the result.
@inline fn sbb(a: u64, b: u64, borrow: u64) -> u128 {
    return u128.wrapping_sub(u128.wrapping_sub(u128(a), u128(b)), u128(borrow))
}

fn trim(m: inout List[u64]) {
    var n = m.len()
    while n > 0 && m[n - 1] == 0 { n -= 1 }
    m.truncate(n)
}

fn copy_mag(a: []u64) -> List[u64] {
    var r = list_with_capacity[u64](a.len())
    for i in 0..a.len() { r.push(a[i]) }
    return r
}

// The length of a without its zero limbs at the top.
fn used(a: []u64) -> size {
    var n = a.len()
    while n > 0 && a[n - 1] == 0 { n -= 1 }
    return n
}

// -1, 0 or 1 as a is below, equal to or above b; both trimmed.
fn cmp_mag(a: []u64, b: []u64) -> int {
    if a.len() != b.len() {
        if a.len() < b.len() { return -1 }
        return 1
    }
    var i = a.len()
    while i > 0 {
        i -= 1
        if a[i] != b[i] {
            if a[i] < b[i] { return -1 }
            return 1
        }
    }
    return 0
}

fn add_mag(a: []u64, b: []u64) -> List[u64] {
    if a.len() < b.len() { return add_mag(b, a) }
    var r = list_with_capacity[u64](a.len() + 1)
    var carry: u64 = 0
    for i in 0..a.len() {
        var y: u64 = 0
        if i < b.len() { y = b[i] }
        let t = adc(a[i], y, carry)
        r.push(lo(t))
        carry = hi(t)
    }
    if carry != 0 { r.push(carry) }
    trim(&r)
    return r
}

// a - b, for a >= b.
fn sub_mag(a: []u64, b: []u64) -> List[u64] {
    var r = list_with_capacity[u64](a.len())
    var borrow: u64 = 0
    for i in 0..a.len() {
        var y: u64 = 0
        if i < b.len() { y = b[i] }
        let t = sbb(a[i], y, borrow)
        r.push(lo(t))
        borrow = hi(t) & 1
    }
    trim(&r)
    return r
}

// r += x << (64 * at); r has the room.
fn add_into(r: inout List[u64], x: []u64, at: size) {
    var carry: u64 = 0
    var i: size = 0
    while i < x.len() || carry != 0 {
        var y: u64 = 0
        if i < x.len() { y = x[i] }
        let t = adc(r[at + i], y, carry)
        r[at + i] = lo(t)
        carry = hi(t)
        i += 1
    }
}

// r -= x, for r >= x.
fn sub_from(r: inout List[u64], x: []u64) {
    var borrow: u64 = 0
    var i: size = 0
    while i < x.len() || borrow != 0 {
        var y: u64 = 0
        if i < x.len() { y = x[i] }
        let t = sbb(r[i], y, borrow)
        r[i] = lo(t)
        borrow = hi(t) & 1
        i += 1
    }
}

// a * m + add.
fn mul_small(a: []u64, m: u64, add: u64) -> List[u64] {
    var r = list_with_capacity[u64](a.len() + 1)
    var carry = add
    for i in 0..a.len() {
        let t = muladd(a[i], m, carry, 0)
        r.push(lo(t))
        carry = hi(t)
    }
    if carry != 0 { r.push(carry) }
    trim(&r)
    return r
}

// The quotient and the remainder of a by one limb, not zero.
fn divrem_small(a: []u64, d: u64) -> (List[u64], u64) {
    var q = list_filled[u64](a.len(), 0)
    var rem: u64 = 0
    var i = a.len()
    if d >> 32 == 0 {
        // Half limbs: two divisions of 64 bits beat one of 128.
        while i > 0 {
            i -= 1
            let top = (rem << 32) | (a[i] >> 32)
            let qh = top / d
            let low = ((top % d) << 32) | (a[i] & 0xFFFFFFFF)
            q[i] = (qh << 32) | (low / d)
            rem = low % d
        }
    } else {
        let wide = u128(d)
        while i > 0 {
            i -= 1
            let cur = (u128(rem) << 64) | u128(a[i])
            q[i] = lo(cur / wide)
            rem = lo(cur % wide)
        }
    }
    trim(&q)
    return (q, rem)
}

fn shl_mag(a: []u64, bits: size) -> List[u64] {
    if a.len() == 0 { return List[u64]() }
    let words = bits / 64
    let s = u64(bits % 64)
    var r = list_filled[u64](words, 0)
    if s == 0 {
        for i in 0..a.len() { r.push(a[i]) }
        return r
    }
    var carry: u64 = 0
    for i in 0..a.len() {
        r.push((a[i] << s) | carry)
        carry = a[i] >> (64 - s)
    }
    if carry != 0 { r.push(carry) }
    return r
}

fn shr_mag(a: []u64, bits: size) -> List[u64] {
    let words = bits / 64
    if words >= a.len() { return List[u64]() }
    let s = u64(bits % 64)
    var r = list_with_capacity[u64](a.len() - words)
    for i in words..a.len() {
        if s == 0 {
            r.push(a[i])
        } else {
            var up: u64 = 0
            if i + 1 < a.len() { up = a[i + 1] << (64 - s) }
            r.push((a[i] >> s) | up)
        }
    }
    trim(&r)
    return r
}

// Whether any of the low bits of a is set.
fn any_low_bits(a: []u64, bits: size) -> bool {
    let words = bits / 64
    for i in 0..words {
        if i < a.len() && a[i] != 0 { return true }
    }
    let s = u64(bits % 64)
    if s != 0 && words < a.len() && a[words] & ((u64(1) << s) - 1) != 0 { return true }
    return false
}

fn bit_len_mag(a: []u64) -> size {
    if a.len() == 0 { return 0 }
    return a.len() * 64 - size(math.leading_zeros(a[a.len() - 1]))
}

fn mul_school(a: []u64, b: []u64) -> List[u64] {
    var r = list_filled[u64](a.len() + b.len(), 0)
    let n = b.len()
    for i in 0..a.len() {
        let x = a[i]
        if x == 0 { continue }
        var carry: u64 = 0
        for j in 0..n {
            let t = muladd(x, b[j], r[i + j], carry)
            r[i + j] = lo(t)
            carry = hi(t)
        }
        r[i + n] = carry
    }
    return r
}

// The size in limbs of the smaller operand from which a product is
// split in three half-size ones (Karatsuba) instead of taken limb by
// limb. Measured with the benchmark in bigint_test.aj: below it the
// schoolbook loop wins.
let karatsuba_limbs: size = 40

// a * b, trimmed.
fn mul_mag(a: []u64, b: []u64) -> List[u64] {
    if a.len() < b.len() { return mul_mag(b, a) }
    if b.len() == 0 { return List[u64]() }
    if b.len() < karatsuba_limbs {
        var r = mul_school(a, b)
        trim(&r)
        return r
    }
    let la = a.len()
    let lb = b.len()
    var r = list_filled[u64](la + lb, 0)
    if la >= 2 * lb {
        // Very different sizes: the long one in pieces of the short
        // one's length, each product balanced.
        var at: size = 0
        while at < la {
            var end = at + lb
            if end > la { end = la }
            let piece = a[at..end]
            let p = mul_mag(piece[..used(piece)], b)
            add_into(&r, p, at)
            at = end
        }
        trim(&r)
        return r
    }
    let h = (la + 1) / 2
    let a0 = a[..h]
    let a1 = a[h..]
    let b0 = b[..h]
    let b1 = b[h..]
    let a0t = a0[..used(a0)]
    let b0t = b0[..used(b0)]
    let z0 = mul_mag(a0t, b0t)
    let z2 = mul_mag(a1, b1[..used(b1)])
    let sa = add_mag(a0t, a1)
    let sb = add_mag(b0t, b1[..used(b1)])
    var z1 = mul_mag(sa, sb)
    sub_from(&z1, z0)
    sub_from(&z1, z2)
    trim(&z1)
    add_into(&r, z0, 0)
    add_into(&r, z1, h)
    add_into(&r, z2, 2 * h)
    trim(&r)
    return r
}

let max64: u64 = 0xFFFFFFFFFFFFFFFF

// The quotient and the remainder of a by b; both trimmed, b not zero.
// Long division by Knuth's algorithm D (TAOCP 4.3.1) on limbs of 64
// bits.
fn divrem_mag(a: []u64, b: []u64) -> (List[u64], List[u64]) {
    if cmp_mag(a, b) < 0 { return (List[u64](), copy_mag(a)) }
    if b.len() == 1 {
        let (q, r) = divrem_small(a, b[0])
        var rm = List[u64]()
        if r != 0 { rm.push(r) }
        return (q, rm)
    }
    let n = b.len()
    let m = a.len() - n
    // D1: shift so that the divisor's top bit is set; the estimate of
    // each quotient limb is then off by two at most.
    let s = size(math.leading_zeros(b[n - 1]))
    let v = shl_mag(b, s)
    var u = shl_mag(a, s)
    while u.len() < a.len() + 1 { u.push(0) }
    var q = list_filled[u64](m + 1, 0)
    let v1 = v[n - 1]
    let v2 = v[n - 2]
    var j = m + 1
    while j > 0 {
        j -= 1
        // D3: estimate from the top two limbs, corrected by the third.
        let top = u[j + n]
        var qhat: u128 = u128(max64)
        var rhat: u128 = u128.wrapping_add(u128(u[j + n - 1]), u128(v1))
        if top < v1 {
            let num = (u128(top) << 64) | u128(u[j + n - 1])
            qhat = num / u128(v1)
            rhat = num % u128(v1)
        }
        while rhat >> 64 == 0 && u128.wrapping_mul(qhat, u128(v2)) > ((rhat << 64) | u128(u[j + n - 2])) {
            qhat -= 1
            rhat = u128.wrapping_add(rhat, u128(v1))
        }
        // D4: multiply and subtract.
        var qh = lo(qhat)
        var carry: u64 = 0
        var borrow: u64 = 0
        for i in 0..n {
            let p = muladd(qh, v[i], carry, 0)
            carry = hi(p)
            let t = sbb(u[i + j], lo(p), borrow)
            u[i + j] = lo(t)
            borrow = hi(t) & 1
        }
        let t = sbb(u[j + n], carry, borrow)
        u[j + n] = lo(t)
        if hi(t) & 1 != 0 {
            // D6: the estimate was one too large, which is rare (about
            // 2 in 2^64 for random operands): add the divisor back.
            qh -= 1
            var c: u64 = 0
            for i in 0..n {
                let w = adc(u[i + j], v[i], c)
                u[i + j] = lo(w)
                c = hi(w)
            }
            u[j + n] = u64.wrapping_add(u[j + n], c)
        }
        q[j] = qh
    }
    u.truncate(n)
    trim(&u)
    let r = shr_mag(u, s)
    trim(&q)
    return (q, r)
}

// a mod b alone.
fn rem_mag(a: []u64, b: []u64) -> List[u64] {
    let (_, r) = divrem_mag(a, b)
    return r
}

// base^e by squaring.
fn pow_mag(base: []u64, e: u64) -> List[u64] {
    var result = List[u64]()
    result.push(1)
    if e == 0 { return result }
    var b = copy_mag(base)
    var k = e
    loop {
        if k & 1 != 0 { result = mul_mag(result, b) }
        k = k >> 1
        if k == 0 { break }
        b = mul_mag(b, b)
    }
    return result
}

// ---------------------------------------------------------------------
// Montgomery multiplication, for powers modulo an odd number.

struct Mont {
    n: List[u64]
    // -1/n mod 2^64.
    n0: u64
    // R mod n and R^2 mod n, for R = 2^(64 * limbs).
    one: List[u64]
    rr: List[u64]
}

// a with zero limbs up to k.
fn padded(a: []u64, k: size) -> List[u64] {
    var r = list_with_capacity[u64](k)
    for i in 0..a.len() { r.push(a[i]) }
    while r.len() < k { r.push(0) }
    return r
}

fn new_mont(n: []u64) -> Mont {
    let k = n.len()
    // Newton's iteration doubles the correct low bits of 1/n each
    // round, from the 3 that x = n has for an odd n.
    var x = n[0]
    for _ in 0..6 { x = u64.wrapping_mul(x, u64.wrapping_sub(2, u64.wrapping_mul(n[0], x))) }
    var r = list_filled[u64](k, 0)
    r.push(1)
    var r2 = list_filled[u64](2 * k, 0)
    r2.push(1)
    return Mont{ n: copy_mag(n), n0: u64.wrapping_sub(0, x), one: padded(rem_mag(r, n), k), rr: padded(rem_mag(r2, n), k) }
}

// out = a * b / R mod n; a, b and out have the limbs of n (the
// coarsely integrated operand scanning of Koç, Acar and Kaliski).
fn (m: Mont) mul(a: []u64, b: []u64, out: inout List[u64]) {
    let k = m.n.len()
    for i in 0..k { out[i] = 0 }
    var tk: u64 = 0
    for i in 0..k {
        let y = b[i]
        var carry: u64 = 0
        for j in 0..k {
            let t = muladd(a[j], y, out[j], carry)
            out[j] = lo(t)
            carry = hi(t)
        }
        let s = adc(tk, carry, 0)
        tk = lo(s)
        let tk1 = hi(s)
        let f = u64.wrapping_mul(out[0], m.n0)
        carry = hi(muladd(f, m.n[0], out[0], 0))
        for j in 1..k {
            let t = muladd(f, m.n[j], out[j], carry)
            out[j - 1] = lo(t)
            carry = hi(t)
        }
        let s2 = adc(tk, carry, 0)
        out[k - 1] = lo(s2)
        tk = u64.wrapping_add(tk1, hi(s2))
    }
    var over = tk != 0
    if !over {
        // out >= n?
        over = true
        var i = k
        while i > 0 {
            i -= 1
            if out[i] != m.n[i] {
                over = out[i] > m.n[i]
                break
            }
        }
    }
    if over {
        var borrow: u64 = 0
        for i in 0..k {
            let t = sbb(out[i], m.n[i], borrow)
            out[i] = lo(t)
            borrow = hi(t) & 1
        }
    }
}

// base^e mod n for an odd n above 1, with base below n; e is a
// magnitude. A fixed window of four bits.
fn (m: Mont) pow(base: []u64, e: []u64) -> List[u64] {
    let k = m.n.len()
    let b = padded(base, k)
    var table = List[List[u64]]()
    table.push(m.one.copy())
    var first = list_filled[u64](k, 0)
    m.mul(b, m.rr, &first)
    table.push(first)
    for i in 2..16 {
        var next = list_filled[u64](k, 0)
        m.mul(table[size(i) - 1], table[1], &next)
        table.push(next)
    }
    var acc = m.one.copy()
    var tmp = list_filled[u64](k, 0)
    var i = e.len() * 16
    while i > 0 {
        i -= 1
        for _ in 0..4 {
            m.mul(acc, acc, &tmp)
            swap(&acc, &tmp)
        }
        let nibble = size((e[i / 16] >> u64(4 * (i % 16))) & 0xF)
        if nibble != 0 {
            m.mul(acc, table[nibble], &tmp)
            swap(&acc, &tmp)
        }
    }
    var unit = list_filled[u64](k, 0)
    unit[0] = 1
    m.mul(acc, unit, &tmp)
    trim(&tmp)
    return tmp
}
