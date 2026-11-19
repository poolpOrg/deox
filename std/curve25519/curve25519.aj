// The arithmetic of curve25519: the field of integers modulo
// 2^255 - 19, the Montgomery ladder of RFC 7748, the points of the
// twisted Edwards curve of RFC 8032, and the scalars modulo the order
// of its base point.
//
// Most programs do not want this package. It is the machinery that
// `x25519` (key agreement) and `ed25519` (signatures) are built from,
// and those are the packages to use: a protocol assembled by hand from
// the pieces here is easy to get wrong in ways no test shows. It is
// exported for the constructions that are specified over the group
// itself.
//
//   let shared = curve25519.x25519(secret, peer)         // the ladder, on arrays of 32 bytes
//   let point = curve25519.base_mul(curve25519.scalar_reduce(wide))
//   let bytes = point.encode()
//
// A field element is five limbs of 51 bits with 128-bit products, and
// a scalar five limbs of 52 bits in Montgomery form. What is promised
// about time: `x25519`, `x25519_base`, `base_mul`, `scalar_reduce`,
// `scalar_mul_add`, `Scalar.bytes` and `Point.encode` take the same
// time whatever their inputs hold. They have no branch on and no table
// indexed by anything derived from them: every operation is a wrapping
// addition, subtraction or multiplication, a shift by a constant or a
// mask; the ladder swaps with a mask, and the signing multiplication
// reads every entry of its table and keeps one with a mask. That holds
// as far as the processor multiplies in constant time, which the
// common 64-bit ones do. `decode`, `scalar_canonical`,
// `double_base_mul` and `is_small_order` are for public values, a
// signature and a public key, and take time that depends on them.
// Nothing is wiped from memory, and side channels other than time are
// out of scope.

// ---------------------------------------------------------------------------
// The field, modulo p = 2^255 - 19.
//
// A limb is "reduced" when it is below 2^51 plus a little (2^52 at
// most). The inputs of a multiplication may be up to 2^54, which is
// the sum of four reduced elements, so sums need no reduction before
// they are multiplied; a subtraction reduces its result.

struct Fe {
    v: [5]u64
}

fn fe_zero() -> Fe {
    return Fe{ v: [0, 0, 0, 0, 0] }
}

fn fe_one() -> Fe {
    return Fe{ v: [1, 0, 0, 0, 0] }
}

// The product of two 64-bit words. It cannot overflow 128 bits, and it
// is spelled as a wrapping multiplication so that it never compiles to
// an overflow check, which would be a branch on secret data.
fn m(a: u64, b: u64) -> u128 {
    return u128.wrapping_mul(u128(a), u128(b))
}

fn sum5(a: u128, b: u128, c: u128, d: u128, e: u128) -> u128 {
    return u128.wrapping_add(u128.wrapping_add(u128.wrapping_add(u128.wrapping_add(a, b), c), d), e)
}

fn sum3(a: u128, b: u128, c: u128) -> u128 {
    return u128.wrapping_add(u128.wrapping_add(a, b), c)
}

// Carries five columns into reduced limbs: what leaves the top comes
// back at the bottom nineteen times over, since 2^255 = 19.
fn fe_carry(c0: u128, c1in: u128, c2in: u128, c3in: u128, c4in: u128) -> Fe {
    let mask: u64 = 0x7_FFFF_FFFF_FFFF
    let c1 = u128.wrapping_add(c1in, c0 >> 51)
    let c2 = u128.wrapping_add(c2in, c1 >> 51)
    let c3 = u128.wrapping_add(c3in, c2 >> 51)
    let c4 = u128.wrapping_add(c4in, c3 >> 51)
    let top = u64.truncate(c4 >> 51)
    let l0 = u64.wrapping_add(u64.truncate(c0) & mask, u64.wrapping_mul(top, 19))
    let l1 = u64.wrapping_add(u64.truncate(c1) & mask, l0 >> 51)
    return Fe{ v: [
        l0 & mask,
        l1,
        u64.truncate(c2) & mask,
        u64.truncate(c3) & mask,
        u64.truncate(c4) & mask,
    ] }
}

// Carries limbs of up to 64 bits into reduced ones.
fn fe_reduce(l0: u64, l1: u64, l2: u64, l3: u64, l4: u64) -> Fe {
    let mask: u64 = 0x7_FFFF_FFFF_FFFF
    return Fe{ v: [
        u64.wrapping_add(l0 & mask, u64.wrapping_mul(l4 >> 51, 19)),
        u64.wrapping_add(l1 & mask, l0 >> 51),
        u64.wrapping_add(l2 & mask, l1 >> 51),
        u64.wrapping_add(l3 & mask, l2 >> 51),
        u64.wrapping_add(l4 & mask, l3 >> 51),
    ] }
}

// f + g, not reduced: the limbs add.
fn fe_add(f: Fe, g: Fe) -> Fe {
    return Fe{ v: [
        u64.wrapping_add(f.v[0], g.v[0]),
        u64.wrapping_add(f.v[1], g.v[1]),
        u64.wrapping_add(f.v[2], g.v[2]),
        u64.wrapping_add(f.v[3], g.v[3]),
        u64.wrapping_add(f.v[4], g.v[4]),
    ] }
}

// f - g, reduced. 16p is added first, limb by limb, so that no limb
// goes below zero while those of g are below 2^55.
fn fe_sub(f: Fe, g: Fe) -> Fe {
    let p0: u64 = 0x7F_FFFF_FFFF_FED0  // 16 * (2^51 - 19)
    let pn: u64 = 0x7F_FFFF_FFFF_FFF0  // 16 * (2^51 - 1)
    return fe_reduce(
        u64.wrapping_sub(u64.wrapping_add(f.v[0], p0), g.v[0]),
        u64.wrapping_sub(u64.wrapping_add(f.v[1], pn), g.v[1]),
        u64.wrapping_sub(u64.wrapping_add(f.v[2], pn), g.v[2]),
        u64.wrapping_sub(u64.wrapping_add(f.v[3], pn), g.v[3]),
        u64.wrapping_sub(u64.wrapping_add(f.v[4], pn), g.v[4]),
    )
}

fn fe_neg(f: Fe) -> Fe {
    return fe_sub(fe_zero(), f)
}

// f * g, reduced. With limbs below 2^54 a column is five products of
// 2^54 by 19 * 2^54, below 2^115, and the top column, which has no 19
// in it, is below 2^111, so that what it carries out times 19 fits a
// word.
fn fe_mul(f: Fe, g: Fe) -> Fe {
    let f0 = f.v[0]
    let f1 = f.v[1]
    let f2 = f.v[2]
    let f3 = f.v[3]
    let f4 = f.v[4]
    let g0 = g.v[0]
    let g1 = g.v[1]
    let g2 = g.v[2]
    let g3 = g.v[3]
    let g4 = g.v[4]
    let g1_19 = u64.wrapping_mul(g1, 19)
    let g2_19 = u64.wrapping_mul(g2, 19)
    let g3_19 = u64.wrapping_mul(g3, 19)
    let g4_19 = u64.wrapping_mul(g4, 19)
    let c0 = sum5(m(f0, g0), m(f4, g1_19), m(f3, g2_19), m(f2, g3_19), m(f1, g4_19))
    let c1 = sum5(m(f1, g0), m(f0, g1), m(f4, g2_19), m(f3, g3_19), m(f2, g4_19))
    let c2 = sum5(m(f2, g0), m(f1, g1), m(f0, g2), m(f4, g3_19), m(f3, g4_19))
    let c3 = sum5(m(f3, g0), m(f2, g1), m(f1, g2), m(f0, g3), m(f4, g4_19))
    let c4 = sum5(m(f4, g0), m(f3, g1), m(f2, g2), m(f1, g3), m(f0, g4))
    // Carry: what leaves the top comes back at the bottom nineteen
    // times over, since 2^255 = 19. Written out here and in fe_sq
    // rather than called: five 128-bit arguments cost more to pass
    // than the carries cost to do.
    let mask: u64 = 0x7_FFFF_FFFF_FFFF
    let d1 = u128.wrapping_add(c1, c0 >> 51)
    let d2 = u128.wrapping_add(c2, d1 >> 51)
    let d3 = u128.wrapping_add(c3, d2 >> 51)
    let d4 = u128.wrapping_add(c4, d3 >> 51)
    let top = u64.truncate(d4 >> 51)
    let l0 = u64.wrapping_add(u64.truncate(c0) & mask, u64.wrapping_mul(top, 19))
    let l1 = u64.wrapping_add(u64.truncate(d1) & mask, l0 >> 51)
    return Fe{ v: [
        l0 & mask,
        l1,
        u64.truncate(d2) & mask,
        u64.truncate(d3) & mask,
        u64.truncate(d4) & mask,
    ] }
}

// f * f, reduced, under the bounds of fe_mul.
fn fe_sq(f: Fe) -> Fe {
    let f0 = f.v[0]
    let f1 = f.v[1]
    let f2 = f.v[2]
    let f3 = f.v[3]
    let f4 = f.v[4]
    let f0_2 = u64.wrapping_mul(f0, 2)
    let f1_2 = u64.wrapping_mul(f1, 2)
    let f3_19 = u64.wrapping_mul(f3, 19)
    let f4_19 = u64.wrapping_mul(f4, 19)
    let f1_38 = u64.wrapping_mul(f1, 38)
    let f2_38 = u64.wrapping_mul(f2, 38)
    let f3_38 = u64.wrapping_mul(f3, 38)
    let c0 = sum3(m(f0, f0), m(f1_38, f4), m(f2_38, f3))
    let c1 = sum3(m(f0_2, f1), m(f2_38, f4), m(f3_19, f3))
    let c2 = sum3(m(f0_2, f2), m(f1, f1), m(f3_38, f4))
    let c3 = sum3(m(f0_2, f3), m(f1_2, f2), m(f4_19, f4))
    let c4 = sum3(m(f0_2, f4), m(f1_2, f3), m(f2, f2))
    // The carry of fe_mul.
    let mask: u64 = 0x7_FFFF_FFFF_FFFF
    let d1 = u128.wrapping_add(c1, c0 >> 51)
    let d2 = u128.wrapping_add(c2, d1 >> 51)
    let d3 = u128.wrapping_add(c3, d2 >> 51)
    let d4 = u128.wrapping_add(c4, d3 >> 51)
    let top = u64.truncate(d4 >> 51)
    let l0 = u64.wrapping_add(u64.truncate(c0) & mask, u64.wrapping_mul(top, 19))
    let l1 = u64.wrapping_add(u64.truncate(d1) & mask, l0 >> 51)
    return Fe{ v: [
        l0 & mask,
        l1,
        u64.truncate(d2) & mask,
        u64.truncate(d3) & mask,
        u64.truncate(d4) & mask,
    ] }
}

// f squared n times: f^(2^n).
fn fe_sqn(f: Fe, n: int) -> Fe {
    var r = fe_sq(f)
    for _ in 1..n { r = fe_sq(r) }
    return r
}

// f * k for a small constant k, reduced.
fn fe_mul_small(f: Fe, k: u64) -> Fe {
    return fe_carry(m(f.v[0], k), m(f.v[1], k), m(f.v[2], k), m(f.v[3], k), m(f.v[4], k))
}

// f^(2^250 - 1) and f^11, the two ends of the chains below.
fn fe_pow_250(f: Fe) -> (Fe, Fe) {
    let z2 = fe_sq(f)
    let z9 = fe_mul(f, fe_sqn(z2, 2))
    let z11 = fe_mul(z2, z9)
    let z_5_0 = fe_mul(z9, fe_sq(z11))
    let z_10_0 = fe_mul(fe_sqn(z_5_0, 5), z_5_0)
    let z_20_0 = fe_mul(fe_sqn(z_10_0, 10), z_10_0)
    let z_40_0 = fe_mul(fe_sqn(z_20_0, 20), z_20_0)
    let z_50_0 = fe_mul(fe_sqn(z_40_0, 10), z_10_0)
    let z_100_0 = fe_mul(fe_sqn(z_50_0, 50), z_50_0)
    let z_200_0 = fe_mul(fe_sqn(z_100_0, 100), z_100_0)
    let z_250_0 = fe_mul(fe_sqn(z_200_0, 50), z_50_0)
    return (z_250_0, z11)
}

// 1/f, as f^(p - 2); zero for zero. The chain of squarings and
// multiplications is fixed: it does not depend on f.
fn fe_invert(f: Fe) -> Fe {
    let (z_250_0, z11) = fe_pow_250(f)
    return fe_mul(fe_sqn(z_250_0, 5), z11)
}

// f^((p - 5)/8) = f^(2^252 - 3), the power a square root is made of.
fn fe_pow_p58(f: Fe) -> Fe {
    let (z_250_0, _) = fe_pow_250(f)
    return fe_mul(fe_sqn(z_250_0, 2), f)
}

// The eight bytes of b at `at` as a little-endian word.
fn load8(b: [32]u8, at: size) -> u64 {
    return u64(b[at]) | (u64(b[at + 1]) << 8) | (u64(b[at + 2]) << 16) | (u64(b[at + 3]) << 24) |
        (u64(b[at + 4]) << 32) | (u64(b[at + 5]) << 40) | (u64(b[at + 6]) << 48) | (u64(b[at + 7]) << 56)
}

fn store8(b: inout [32]u8, at: size, w: u64) {
    for i in 0..size(8) { b[at + i] = u8.truncate(w >> (8 * u64(i))) }
}

// The element of 32 little-endian bytes. The top bit is ignored, and a
// value of p or more is taken modulo p, as RFC 7748 asks.
fn fe_from_bytes(b: [32]u8) -> Fe {
    let mask: u64 = 0x7_FFFF_FFFF_FFFF
    return Fe{ v: [
        load8(b, 0) & mask,
        (load8(b, 6) >> 3) & mask,
        (load8(b, 12) >> 6) & mask,
        (load8(b, 19) >> 1) & mask,
        (load8(b, 24) >> 12) & mask,
    ] }
}

// The one encoding of f: its value below p, as 32 little-endian bytes.
fn fe_to_bytes(f: Fe) -> [32]u8 {
    let mask: u64 = 0x7_FFFF_FFFF_FFFF
    let r = fe_reduce(f.v[0], f.v[1], f.v[2], f.v[3], f.v[4])
    // r is below 2p. q is 1 when it is p or more: adding 19 then
    // carries out of the top.
    var q = u64.wrapping_add(r.v[0], 19) >> 51
    q = u64.wrapping_add(r.v[1], q) >> 51
    q = u64.wrapping_add(r.v[2], q) >> 51
    q = u64.wrapping_add(r.v[3], q) >> 51
    q = u64.wrapping_add(r.v[4], q) >> 51
    // r - qp = r + 19q - 2^255 q: add 19q and drop the carry out.
    var l0 = u64.wrapping_add(r.v[0], u64.wrapping_mul(q, 19))
    var l1 = u64.wrapping_add(r.v[1], l0 >> 51)
    l0 = l0 & mask
    var l2 = u64.wrapping_add(r.v[2], l1 >> 51)
    l1 = l1 & mask
    var l3 = u64.wrapping_add(r.v[3], l2 >> 51)
    l2 = l2 & mask
    var l4 = u64.wrapping_add(r.v[4], l3 >> 51)
    l3 = l3 & mask
    l4 = l4 & mask
    var out = [32]u8{}
    store8(&out, 0, l0 | (l1 << 51))
    store8(&out, 8, (l1 >> 13) | (l2 << 38))
    store8(&out, 16, (l2 >> 26) | (l3 << 25))
    store8(&out, 24, (l3 >> 39) | (l4 << 12))
    return out
}

// 1 when a and b are equal and 0 when they are not, without a branch.
fn eq_u64(a: u64, b: u64) -> u64 {
    let x = a ^ b
    return ((x | u64.wrapping_sub(0, x)) >> 63) ^ 1
}

// 1 when the 32 bytes are all zero, without a branch.
fn zero32(b: [32]u8) -> u64 {
    var acc: u8 = 0
    for i in 0..size(32) { acc = acc | b[i] }
    return eq_u64(u64(acc), 0)
}

// 1 when f is zero modulo p.
fn fe_is_zero(f: Fe) -> u64 {
    return zero32(fe_to_bytes(f))
}

// 1 when f and g are the same element.
fn fe_eq(f: Fe, g: Fe) -> u64 {
    return fe_is_zero(fe_sub(f, g))
}

// The low bit of f's encoding: the "sign" of RFC 8032.
fn fe_is_negative(f: Fe) -> u64 {
    return u64(fe_to_bytes(f)[0] & 1)
}

// g when pick is 1 and f when it is 0, by a mask.
fn fe_select(f: Fe, g: Fe, pick: u64) -> Fe {
    let mask = u64.wrapping_sub(0, pick)
    return Fe{ v: [
        f.v[0] ^ (mask & (f.v[0] ^ g.v[0])),
        f.v[1] ^ (mask & (f.v[1] ^ g.v[1])),
        f.v[2] ^ (mask & (f.v[2] ^ g.v[2])),
        f.v[3] ^ (mask & (f.v[3] ^ g.v[3])),
        f.v[4] ^ (mask & (f.v[4] ^ g.v[4])),
    ] }
}

// Exchanges f and g when swap is 1 and leaves them when it is 0, by a
// mask: the same reads and writes either way.
fn fe_cswap(f: inout Fe, g: inout Fe, swap: u64) {
    let mask = u64.wrapping_sub(0, swap)
    for i in 0..size(5) {
        let t = mask & (f.v[i] ^ g.v[i])
        f.v[i] = f.v[i] ^ t
        g.v[i] = g.v[i] ^ t
    }
}

// ---------------------------------------------------------------------------
// The Montgomery ladder.

/// X25519 of RFC 7748 §5: the u-coordinate of `scalar` times the point
/// whose u-coordinate is `u`. The scalar is clamped as the RFC says,
/// the top bit of `u` is ignored and a `u` of p or more is taken
/// modulo p. The result is all zeros for a point of low order, which
/// the caller must refuse. Constant time in both arguments.
pub fn x25519(scalar: [32]u8, u: [32]u8) -> [32]u8 {
    var k = scalar
    k[0] = k[0] & 248
    k[31] = (k[31] & 127) | 64
    let x1 = fe_from_bytes(u)
    var x2 = fe_one()
    var z2 = fe_zero()
    var x3 = x1
    var z3 = fe_one()
    var swap: u64 = 0
    for i in 0..size(255) {
        let t = 254 - i
        let bit = u64(k[t >> 3] >> u8.truncate(t & 7)) & 1
        swap = swap ^ bit
        fe_cswap(&x2, &x3, swap)
        fe_cswap(&z2, &z3, swap)
        swap = bit
        let a = fe_add(x2, z2)
        let aa = fe_sq(a)
        let b = fe_sub(x2, z2)
        let bb = fe_sq(b)
        let e = fe_sub(aa, bb)
        let c = fe_add(x3, z3)
        let d = fe_sub(x3, z3)
        let da = fe_mul(d, a)
        let cb = fe_mul(c, b)
        x3 = fe_sq(fe_add(da, cb))
        z3 = fe_mul(x1, fe_sq(fe_sub(da, cb)))
        x2 = fe_mul(aa, bb)
        z2 = fe_mul(e, fe_add(aa, fe_mul_small(e, 121665)))
    }
    fe_cswap(&x2, &x3, swap)
    fe_cswap(&z2, &z3, swap)
    return fe_to_bytes(fe_mul(x2, fe_invert(z2)))
}

/// X25519 of the base point, u = 9: the public key of a secret. The
/// same answer as `x25519(scalar, nine)`, about three times faster: it
/// goes through the table of `base_mul`. Constant time.
pub fn x25519_base(scalar: [32]u8) -> [32]u8 {
    var wide = [64]u8{}
    for i in 0..size(32) { wide[i] = scalar[i] }
    wide[0] = wide[0] & 248
    wide[31] = (wide[31] & 127) | 64
    // The base point has order L, so the scalar may be reduced; and
    // u = (1 + y)/(1 - y) = (Z + Y)/(Z - Y).
    let p = base_mul(scalar_reduce(wide))
    return fe_to_bytes(fe_mul(fe_add(p.z, p.y), fe_invert(fe_sub(p.z, p.y))))
}

// ---------------------------------------------------------------------------
// Scalars, modulo L = 2^252 + 27742317777372353535851937790883648493.

/// An integer modulo L, the order of the base point: always below L.
pub struct Scalar {
    v: [5]u64
}

// a - b modulo L, for a below 2L and b at most L; with b = L it is the
// last step of a reduction. The borrow becomes a mask that adds L back
// without a branch.
fn sc_sub(a: [5]u64, b: [5]u64) -> [5]u64 {
    let mask: u64 = 0xF_FFFF_FFFF_FFFF
    var d = [5]u64{}
    var borrow: u64 = 0
    for i in 0..size(5) {
        borrow = u64.wrapping_sub(a[i], u64.wrapping_add(b[i], borrow >> 63))
        d[i] = borrow & mask
    }
    let under = u64.wrapping_sub(0, borrow >> 63)
    var carry: u64 = 0
    for i in 0..size(5) {
        carry = u64.wrapping_add(u64.wrapping_add(carry >> 52, d[i]), const_l[i] & under)
        d[i] = carry & mask
    }
    return d
}

// a + b modulo L, for a and b below L.
fn sc_add(a: [5]u64, b: [5]u64) -> [5]u64 {
    let mask: u64 = 0xF_FFFF_FFFF_FFFF
    var s = [5]u64{}
    var carry: u64 = 0
    for i in 0..size(5) {
        carry = u64.wrapping_add(u64.wrapping_add(a[i], b[i]), carry >> 52)
        s[i] = carry & mask
    }
    return sc_sub(s, const_l)
}

// a * b / R modulo L, where R = 2^260: a Montgomery multiplication.
// The result is below L when a * b is below R * L.
fn sc_montgomery_mul(a: [5]u64, b: [5]u64) -> [5]u64 {
    let mask: u64 = 0xF_FFFF_FFFF_FFFF
    // The nine columns of the product, each below 5 * 2^104.
    var z = [9]u128{}
    for i in 0..size(5) {
        for j in 0..size(5) { z[i + j] = u128.wrapping_add(z[i + j], m(a[i], b[j])) }
    }
    // Five multiples of L, chosen limb by limb, clear the low 260 bits;
    // what is left above them is the result, below 2L.
    var n = [5]u64{}
    var carry: u128 = 0
    for i in 0..size(5) {
        var sum = u128.wrapping_add(carry, z[i])
        for j in 0..i { sum = u128.wrapping_add(sum, m(n[j], const_l[i - j])) }
        let p = u64.wrapping_mul(u64.truncate(sum), const_lfactor) & mask
        n[i] = p
        carry = u128.wrapping_add(sum, m(p, const_l[0])) >> 52
    }
    var r = [5]u64{}
    for i in size(5)..size(9) {
        var sum = u128.wrapping_add(carry, z[i])
        for j in i - 4..size(5) { sum = u128.wrapping_add(sum, m(n[j], const_l[i - j])) }
        r[i - 5] = u64.truncate(sum) & mask
        carry = sum >> 52
    }
    r[4] = u64.truncate(carry)
    return sc_sub(r, const_l)
}

// a * b modulo L.
fn sc_mul(a: [5]u64, b: [5]u64) -> [5]u64 {
    return sc_montgomery_mul(sc_montgomery_mul(a, b), const_rr)
}

fn load8_at(b: [64]u8, at: size) -> u64 {
    return u64(b[at]) | (u64(b[at + 1]) << 8) | (u64(b[at + 2]) << 16) | (u64(b[at + 3]) << 24) |
        (u64(b[at + 4]) << 32) | (u64(b[at + 5]) << 40) | (u64(b[at + 6]) << 48) | (u64(b[at + 7]) << 56)
}

/// The scalar of 64 little-endian bytes, reduced modulo L: what a
/// SHA-512 digest becomes in Ed25519. Constant time.
pub fn scalar_reduce(wide: [64]u8) -> Scalar {
    let mask: u64 = 0xF_FFFF_FFFF_FFFF
    let w0 = load8_at(wide, 0)
    let w1 = load8_at(wide, 8)
    let w2 = load8_at(wide, 16)
    let w3 = load8_at(wide, 24)
    let w4 = load8_at(wide, 32)
    let w5 = load8_at(wide, 40)
    let w6 = load8_at(wide, 48)
    let w7 = load8_at(wide, 56)
    // The 512 bits as lo + hi * 2^260.
    let lo: [5]u64 = [
        w0 & mask,
        ((w0 >> 52) | (w1 << 12)) & mask,
        ((w1 >> 40) | (w2 << 24)) & mask,
        ((w2 >> 28) | (w3 << 36)) & mask,
        ((w3 >> 16) | (w4 << 48)) & mask,
    ]
    let hi: [5]u64 = [
        (w4 >> 4) & mask,
        ((w4 >> 56) | (w5 << 8)) & mask,
        ((w5 >> 44) | (w6 << 20)) & mask,
        ((w6 >> 32) | (w7 << 32)) & mask,
        w7 >> 20,
    ]
    // lo * R / R + hi * R^2 / R = lo + hi * R.
    return Scalar{ v: sc_add(sc_montgomery_mul(lo, const_r), sc_montgomery_mul(hi, const_rr)) }
}

/// The scalar of 32 little-endian bytes when they are its one
/// encoding, a number below L, and None when they are L or more: the
/// check RFC 8032 makes on the S of a signature. For public values;
/// not constant time.
pub fn scalar_canonical(b: [32]u8) -> Option[Scalar] {
    let mask: u64 = 0xF_FFFF_FFFF_FFFF
    let w0 = load8(b, 0)
    let w1 = load8(b, 8)
    let w2 = load8(b, 16)
    let w3 = load8(b, 24)
    let v: [5]u64 = [
        w0 & mask,
        ((w0 >> 52) | (w1 << 12)) & mask,
        ((w1 >> 40) | (w2 << 24)) & mask,
        ((w2 >> 28) | (w3 << 36)) & mask,
        w3 >> 16,
    ]
    var borrow: u64 = 0
    for i in 0..size(5) { borrow = u64.wrapping_sub(v[i], u64.wrapping_add(const_l[i], borrow >> 63)) }
    if borrow >> 63 == 0 { return None }
    return Some(Scalar{ v: v })
}

/// The scalar as 32 little-endian bytes. Constant time.
pub fn (s: Scalar) bytes() -> [32]u8 {
    var out = [32]u8{}
    store8(&out, 0, s.v[0] | (s.v[1] << 52))
    store8(&out, 8, (s.v[1] >> 12) | (s.v[2] << 40))
    store8(&out, 16, (s.v[2] >> 24) | (s.v[3] << 28))
    store8(&out, 24, (s.v[3] >> 36) | (s.v[4] << 16))
    return out
}

/// a * b + c modulo L: the S of a signature from the nonce, the
/// challenge and the secret scalar. Constant time.
pub fn scalar_mul_add(a: Scalar, b: Scalar, c: Scalar) -> Scalar {
    return Scalar{ v: sc_add(sc_mul(a.v, b.v), c.v) }
}

// ---------------------------------------------------------------------------
// The twisted Edwards curve -x^2 + y^2 = 1 + d x^2 y^2.

/// A point of the Edwards curve, in extended coordinates: x = X/Z,
/// y = Y/Z, xy = T/Z.
pub struct Point {
    x: Fe
    y: Fe
    z: Fe
    t: Fe
}

// A point in the middle of an addition or a doubling: x = X/Z, y = Y/T.
struct Completed {
    x: Fe
    y: Fe
    z: Fe
    t: Fe
}

// A point without its T, which a doubling does not read.
struct Projective {
    x: Fe
    y: Fe
    z: Fe
}

// A point as the second operand of an addition: Y + X, Y - X, Z, 2dT.
struct Cached {
    ypx: Fe
    ymx: Fe
    z: Fe
    t2d: Fe
}

// A point of a table, with Z = 1: y + x, y - x, 2dxy.
struct Affine {
    ypx: Fe
    ymx: Fe
    xy2d: Fe
}

/// The neutral element: (0, 1).
pub fn identity() -> Point {
    return Point{ x: fe_zero(), y: fe_one(), z: fe_one(), t: fe_zero() }
}

fn to_point(p: Completed) -> Point {
    return Point{ x: fe_mul(p.x, p.t), y: fe_mul(p.y, p.z), z: fe_mul(p.z, p.t), t: fe_mul(p.x, p.y) }
}

fn to_projective(p: Completed) -> Projective {
    return Projective{ x: fe_mul(p.x, p.t), y: fe_mul(p.y, p.z), z: fe_mul(p.z, p.t) }
}

fn to_cached(p: Point) -> Cached {
    return Cached{ ypx: fe_add(p.y, p.x), ymx: fe_sub(p.y, p.x), z: p.z, t2d: fe_mul(p.t, Fe{ v: const_2d }) }
}

// 2p. The formulas of "Twisted Edwards Curves Revisited" (Hisil, Wong,
// Carter, Dawson), as ref10 arranges them; they are complete, so no
// case is special.
fn double(p: Projective) -> Completed {
    let xx = fe_sq(p.x)
    let yy = fe_sq(p.y)
    let zz = fe_sq(p.z)
    let zz2 = fe_add(zz, zz)
    let xy2 = fe_sq(fe_add(p.x, p.y))
    let y = fe_add(yy, xx)
    let z = fe_sub(yy, xx)
    return Completed{ x: fe_sub(xy2, y), y: y, z: z, t: fe_sub(zz2, z) }
}

fn double_point(p: Point) -> Completed {
    return double(Projective{ x: p.x, y: p.y, z: p.z })
}

// p + q.
fn add(p: Point, q: Cached) -> Completed {
    let a = fe_mul(fe_add(p.y, p.x), q.ypx)
    let b = fe_mul(fe_sub(p.y, p.x), q.ymx)
    let c = fe_mul(q.t2d, p.t)
    let zz = fe_mul(p.z, q.z)
    let d = fe_add(zz, zz)
    return Completed{ x: fe_sub(a, b), y: fe_add(a, b), z: fe_add(d, c), t: fe_sub(d, c) }
}

// p - q.
fn sub(p: Point, q: Cached) -> Completed {
    let a = fe_mul(fe_add(p.y, p.x), q.ymx)
    let b = fe_mul(fe_sub(p.y, p.x), q.ypx)
    let c = fe_mul(q.t2d, p.t)
    let zz = fe_mul(p.z, q.z)
    let d = fe_add(zz, zz)
    return Completed{ x: fe_sub(a, b), y: fe_add(a, b), z: fe_sub(d, c), t: fe_add(d, c) }
}

// p + q for a q of a table.
fn add_affine(p: Point, q: Affine) -> Completed {
    let a = fe_mul(fe_add(p.y, p.x), q.ypx)
    let b = fe_mul(fe_sub(p.y, p.x), q.ymx)
    let c = fe_mul(q.xy2d, p.t)
    let d = fe_add(p.z, p.z)
    return Completed{ x: fe_sub(a, b), y: fe_add(a, b), z: fe_add(d, c), t: fe_sub(d, c) }
}

// p - q for a q of a table.
fn sub_affine(p: Point, q: Affine) -> Completed {
    let a = fe_mul(fe_add(p.y, p.x), q.ymx)
    let b = fe_mul(fe_sub(p.y, p.x), q.ypx)
    let c = fe_mul(q.xy2d, p.t)
    let d = fe_add(p.z, p.z)
    return Completed{ x: fe_sub(a, b), y: fe_add(a, b), z: fe_sub(d, c), t: fe_add(d, c) }
}

/// -p.
pub fn (p: Point) negate() -> Point {
    return Point{ x: fe_neg(p.x), y: p.y, z: p.z, t: fe_neg(p.t) }
}

/// p + q. Constant time.
pub fn (p: Point) plus(q: Point) -> Point {
    return to_point(add(p, to_cached(q)))
}

/// Whether p and q are the same point, whatever their coordinates.
pub fn (p: Point) equal(q: Point) -> bool {
    // X1/Z1 = X2/Z2 and Y1/Z1 = Y2/Z2, cross-multiplied.
    let same_x = fe_eq(fe_mul(p.x, q.z), fe_mul(q.x, p.z))
    let same_y = fe_eq(fe_mul(p.y, q.z), fe_mul(q.y, p.z))
    return same_x & same_y == 1
}

/// The encoding of RFC 8032 §5.1.2: y as 32 little-endian bytes, with
/// the low bit of x in the top bit. It is the one encoding of the
/// point. Constant time.
pub fn (p: Point) encode() -> [32]u8 {
    let zinv = fe_invert(p.z)
    let x = fe_mul(p.x, zinv)
    var out = fe_to_bytes(fe_mul(p.y, zinv))
    out[31] = out[31] ^ u8.truncate(fe_is_negative(x) << 7)
    return out
}

/// The point of an encoding, under the strict rules of RFC 8032
/// §5.1.3: None when y is not below p (a non-canonical encoding), when
/// no x goes with y (the bytes are not a point of the curve), and when
/// x is zero and the sign bit is set. For public values; not constant
/// time.
pub fn decode(b: [32]u8) -> Option[Point] {
    let y = fe_from_bytes(b)
    let sign = u64(b[31] >> 7)
    // Canonical: encoding y again gives the bytes back.
    let again = fe_to_bytes(y)
    for i in 0..size(31) {
        if again[i] != b[i] { return None }
    }
    if again[31] != b[31] & 127 { return None }
    // x^2 = (y^2 - 1) / (d y^2 + 1) = u/v, and a candidate root is
    // u v^3 (u v^7)^((p - 5)/8).
    let yy = fe_sq(y)
    let u = fe_sub(yy, fe_one())
    let v = fe_add(fe_mul(yy, Fe{ v: const_d }), fe_one())
    let v3 = fe_mul(fe_sq(v), v)
    let v7 = fe_mul(fe_sq(v3), v)
    var x = fe_mul(fe_mul(u, v3), fe_pow_p58(fe_mul(u, v7)))
    let vxx = fe_mul(v, fe_sq(x))
    if fe_eq(vxx, u) == 0 {
        if fe_eq(vxx, fe_neg(u)) == 0 { return None }
        x = fe_mul(x, Fe{ v: const_sqrt_m1 })
    }
    if fe_is_zero(x) == 1 && sign == 1 { return None }
    if fe_is_negative(x) != sign { x = fe_neg(x) }
    return Some(Point{ x: x, y: y, z: fe_one(), t: fe_mul(x, y) })
}

/// Whether p is one of the eight points of small order: 8p is the
/// neutral element. A public key that is one signs every message with
/// some signature. For public values; not constant time.
pub fn (p: Point) is_small_order() -> bool {
    let p2 = to_projective(double_point(p))
    let p4 = to_projective(double(p2))
    let p8 = to_projective(double(p4))
    return fe_is_zero(p8.x) == 1 && fe_eq(p8.y, p8.z) == 1
}

// Entry `at` of a table of points, each fifteen limbs.
fn affine_at(table: []u64, at: size) -> Affine {
    let o = 15 * at
    return Affine{
        ypx: Fe{ v: [table[o], table[o + 1], table[o + 2], table[o + 3], table[o + 4]] },
        ymx: Fe{ v: [table[o + 5], table[o + 6], table[o + 7], table[o + 8], table[o + 9]] },
        xy2d: Fe{ v: [table[o + 10], table[o + 11], table[o + 12], table[o + 13], table[o + 14]] },
    }
}

// digit * 256^i * B for a digit in -8..=8, given as a 64-bit two's
// complement number. Every one of the eight entries of row i is read,
// and a mask keeps the one wanted, so the memory touched does not
// depend on the digit; the sign is applied by a mask as well.
fn lookup(i: size, digit: u64) -> Affine {
    let negative = digit >> 63
    let neg_mask = u64.wrapping_sub(0, negative)
    let magnitude = u64.wrapping_sub(digit ^ neg_mask, neg_mask)
    // The neutral element, which a digit of zero keeps.
    var t = [15]u64{}
    t[0] = 1
    t[5] = 1
    for j in 0..size(8) {
        let pick = u64.wrapping_sub(0, eq_u64(magnitude, u64(j) + 1))
        let o = 15 * (8 * i + j)
        for k in 0..size(15) { t[k] = t[k] ^ (pick & (t[k] ^ base_table[o + k])) }
    }
    let ypx = Fe{ v: [t[0], t[1], t[2], t[3], t[4]] }
    let ymx = Fe{ v: [t[5], t[6], t[7], t[8], t[9]] }
    let xy2d = Fe{ v: [t[10], t[11], t[12], t[13], t[14]] }
    // The negative of (y + x, y - x, 2dxy) is (y - x, y + x, -2dxy).
    return Affine{
        ypx: fe_select(ypx, ymx, negative),
        ymx: fe_select(ymx, ypx, negative),
        xy2d: fe_select(xy2d, fe_neg(xy2d), negative),
    }
}

/// s times the base point. Constant time: this is the multiplication
/// that signing and key generation make with their secrets. The scalar
/// is read four bits at a time as sixty-four digits between -8 and 8,
/// and each selects a multiple of the base point from a table by
/// reading all of its row.
pub fn base_mul(s: Scalar) -> Point {
    let b = s.bytes()
    // The digits, as two's complement words.
    var e = [64]u64{}
    for i in 0..size(32) {
        e[2 * i] = u64(b[i] & 15)
        e[2 * i + 1] = u64(b[i] >> 4)
    }
    var carry: u64 = 0
    for i in 0..size(63) {
        let v = u64.wrapping_add(e[i], carry)
        carry = u64.wrapping_add(v, 8) >> 4
        e[i] = u64.wrapping_sub(v, carry << 4)
    }
    e[63] = u64.wrapping_add(e[63], carry)
    // The odd digits, times 16, then the even ones: row i of the table
    // holds the multiples of 256^i * B.
    var h = identity()
    for i in 0..size(32) { h = to_point(add_affine(h, lookup(i, e[2 * i + 1]))) }
    h = to_point(double(to_projective(double(to_projective(double(to_projective(double_point(h))))))))
    for i in 0..size(32) { h = to_point(add_affine(h, lookup(i, e[2 * i]))) }
    return h
}

// The bits of a scalar as signed odd digits below 16 in magnitude with
// zeros between them (a sliding window): the sum of r[i] * 2^i is the
// scalar. Variable time.
fn slide(s: Scalar) -> [256]int {
    let b = s.bytes()
    var r = [256]int{}
    for i in 0..size(256) { r[i] = int((b[i >> 3] >> u8.truncate(i & 7)) & 1) }
    for i in 0..size(256) {
        if r[i] == 0 { continue }
        var k: size = 1
        while k <= 6 && i + k < 256 {
            if r[i + k] != 0 {
                let shifted = r[i + k] << int(k)
                if r[i] + shifted <= 15 {
                    r[i] += shifted
                    r[i + k] = 0
                } else if r[i] - shifted >= -15 {
                    r[i] -= shifted
                    // Borrowed from above: carry a one up to the next zero.
                    var j = i + k
                    while j < 256 {
                        if r[j] == 0 {
                            r[j] = 1
                            break
                        }
                        r[j] = 0
                        j += 1
                    }
                } else {
                    break
                }
            }
            k += 1
        }
    }
    return r
}

/// a * p + b * B, where B is the base point: what a verification
/// computes. For public values: it is fast, and its time depends on
/// both scalars.
pub fn double_base_mul(a: Scalar, p: Point, b: Scalar) -> Point {
    let aslide = slide(a)
    let bslide = slide(b)
    // p, 3p, 5p, ..., 15p.
    var odd = [8]Cached{}
    odd[0] = to_cached(p)
    let p2 = to_point(double_point(p))
    for i in 1..size(8) { odd[i] = to_cached(to_point(add(p2, odd[i - 1]))) }
    var top: int = 255
    while top >= 0 && aslide[size(top)] == 0 && bslide[size(top)] == 0 { top -= 1 }
    var r = identity()
    var i = top
    while i >= 0 {
        var t = double_point(r)
        let da = aslide[size(i)]
        if da > 0 {
            t = add(to_point(t), odd[size(da / 2)])
        } else if da < 0 {
            t = sub(to_point(t), odd[size(-da / 2)])
        }
        let db = bslide[size(i)]
        if db > 0 {
            t = add_affine(to_point(t), affine_at(base_odd, size(db / 2)))
        } else if db < 0 {
            t = sub_affine(to_point(t), affine_at(base_odd, size(-db / 2)))
        }
        r = to_point(t)
        i -= 1
    }
    return r
}
