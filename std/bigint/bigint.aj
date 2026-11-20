// Integers of any size: Int, a sign and as many limbs of 64 bits as
// the value needs.
//
//   let a = bigint.parse("123456789012345678901234567890")?
//   let b = bigint.from_int(42).pow(100)
//   print(f"{a * b + bigint.one()}")
//   a.mod_pow(e, m)                      // a^e mod m
//   a.is_prime()
//
// An Int is a value: every operation returns a new one and none
// changes its operands. It compares with `==` and `<`, is a Map key,
// and prints in decimal inside an f-string. The arithmetic methods are
// named add, sub, mul, div, rem and neg, and the operators call them:
// `a + b`, `a - b`, `a * b`, `a / b`, `a % b` and `-a` are written as
// on the built-in integers, and `total += x` too. Division comes in the four
// conventions, each spelled out: div and rem truncate towards zero, as
// `/` and `%` do on the built-in integers; div_floor and mod_floor
// round down, so the remainder has the divisor's sign; div_euclid and
// rem_euclid keep the remainder from 0 up; div_ceil rounds up.
// Dividing by zero panics, as on the built-in integers; the checked_
// forms return None instead. The bit operations see a negative number
// in two's complement with its sign extended without end, as Python
// and Go's math/big do: `-1` is all ones.
//
// Nothing here runs in constant time: how long an operation takes, and
// what memory it touches, depend on the values. Do not compute with
// secrets in this package: a secret exponent or a private key belongs
// to code written for it, with a fixed width and no branches on the
// data, as std/curve25519 is, or to the system's cryptographic
// library, as std/rsa and std/ecdsa are.
//
// Multiplication is schoolbook below forty limbs and Karatsuba above;
// division is Knuth's algorithm D; powers modulo an odd number use
// Montgomery multiplication. Reading a number from text costs little
// more than a multiplication of its size, so a long hostile text does
// not cost its length squared; writing one in a base that is not a
// power of two does cost the square of its length.

import "hash"
import "math"
import "rand"

/// An integer of any size.
pub struct Int {
    // Never set on zero.
    neg: bool
    mag: List[u64]
}

/// Why a text is not a number, or a number does not convert.
pub enum Error {
    /// The text is empty, or the byte at offset at is not a digit of
    /// the base.
    Syntax(at: size)
    /// The base is not between 2 and 36.
    Base(base: int)
    /// The value does not fit the type asked for.
    Range
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        Syntax(at) => f"bigint: not a digit at byte {at}"
        Base(base) => f"bigint: base {base} is not between 2 and 36"
        Range      => "bigint: the value does not fit"
    }
}

fn make(neg: bool, mag: own List[u64]) -> Int {
    return Int{ neg: neg && mag.len() > 0, mag: mag }
}

/// Zero.
pub fn zero() -> Int {
    return Int{ neg: false, mag: List[u64]() }
}

/// One.
pub fn one() -> Int {
    return from_u64(1)
}

/// The Int of a u64.
pub fn from_u64(x: u64) -> Int {
    var m = List[u64]()
    if x != 0 { m.push(x) }
    return Int{ neg: false, mag: m }
}

/// The Int of a u128.
pub fn from_u128(x: u128) -> Int {
    var m = List[u64]()
    m.push(lo(x))
    m.push(hi(x))
    trim(&m)
    return Int{ neg: false, mag: m }
}

/// The Int of an i128.
pub fn from_i128(x: i128) -> Int {
    if x >= 0 { return from_u128(u128(x)) }
    // The magnitude of the least i128 does not fit an i128.
    var r = from_u128(u128.wrapping_sub(0, u128.truncate(x)))
    r.neg = true
    return r
}

/// The Int of an i64.
pub fn from_i64(x: i64) -> Int { return from_i128(i128(x)) }

/// The Int of an int.
pub fn from_int(x: int) -> Int { return from_i128(i128(x)) }

/// The Int of a uint.
pub fn from_uint(x: uint) -> Int { return from_u64(u64(x)) }

/// The Int of a size.
pub fn from_size(x: size) -> Int { return from_u64(u64(x)) }

/// The Int of an i32.
pub fn from_i32(x: i32) -> Int { return from_i128(i128(x)) }

/// The Int of an i16.
pub fn from_i16(x: i16) -> Int { return from_i128(i128(x)) }

/// The Int of an i8.
pub fn from_i8(x: i8) -> Int { return from_i128(i128(x)) }

/// The Int of a u32.
pub fn from_u32(x: u32) -> Int { return from_u64(u64(x)) }

/// The Int of a u16.
pub fn from_u16(x: u16) -> Int { return from_u64(u64(x)) }

/// The Int of a u8.
pub fn from_u8(x: u8) -> Int { return from_u64(u64(x)) }

/// The integer part of x, towards zero; None for a NaN or an infinity.
pub fn from_f64(x: f64) -> Option[Int] {
    if math.is_nan(x) || math.is_inf(x) { return None }
    var m = x
    let neg = m < 0.0
    if neg { m = -m }
    // Halving a float this large is exact.
    var shift: size = 0
    while m >= 18446744073709551616.0 {
        m = m / 2.0
        shift += 1
    }
    return Some(make(neg, shl_mag(from_u64(u64.saturate(m)).mag, shift)))
}

// ---------------------------------------------------------------------
// Text

// The largest power of base that fits a limb, and its exponent.
fn chunk_of(base: u64) -> (u64, size) {
    var p = base
    var k: size = 1
    while p <= max64 / base {
        p = p * base
        k += 1
    }
    return (p, k)
}

fn digit_value(b: u8) -> u64 {
    if b >= '0' && b <= '9' { return u64(b - '0') }
    if b >= 'a' && b <= 'z' { return u64(b - 'a') + 10 }
    if b >= 'A' && b <= 'Z' { return u64(b - 'A') + 10 }
    return 99
}

// The magnitude of the digits s[from..to]. Short texts chunk by chunk;
// long ones by halves, so that the cost is that of multiplying.
fn parse_digits(s: string, from: size, to: size, base: u64, chunk: u64, per: size) -> Result[List[u64], Error] {
    if to - from <= per * 32 {
        var m = List[u64]()
        var at = from
        // The first chunk takes what does not fill one.
        var take = (to - from) % per
        if take == 0 { take = per }
        while at < to {
            var v: u64 = 0
            var scale: u64 = 1
            for i in at..at + take {
                let d = digit_value(s[i])
                if d >= base { return Err(Error.Syntax(i)) }
                v = v * base + d
                scale = u64.wrapping_mul(scale, base)
            }
            if take == per { scale = chunk }
            m = mul_small(m, scale, v)
            if m.len() == 0 && v != 0 { m.push(v) }
            at += take
            take = per
        }
        return Ok(m)
    }
    let low = ((to - from) / 2 / per) * per
    let high = parse_digits(s, from, to - low, base, chunk, per)?
    let rest = parse_digits(s, to - low, to, base, chunk, per)?
    var b = List[u64]()
    b.push(chunk)
    return Ok(add_mag(mul_mag(high, pow_mag(b, u64(low / per))), rest))
}

/// The Int a text names in the given base, 2 to 36: an optional `+` or
/// `-`, then digits, the letters in either case standing for 10 and
/// up. Nothing else is taken: no spaces, no `0x`, no `_`.
pub fn parse_base(s: string, base: int) -> Result[Int, Error] {
    if base < 2 || base > 36 { return Err(Error.Base(base)) }
    var from: size = 0
    var neg = false
    if s.len() > 0 && (s[0] == '-' || s[0] == '+') {
        neg = s[0] == '-'
        from = 1
    }
    if from == s.len() { return Err(Error.Syntax(from)) }
    let (chunk, per) = chunk_of(u64(base))
    let m = parse_digits(s, from, s.len(), u64(base), chunk, per)?
    return Ok(make(neg, m))
}

/// The Int a decimal text names: an optional sign, then digits.
pub fn parse(s: string) -> Result[Int, Error] {
    return parse_base(s, 10)
}

/// The Int a hexadecimal text names, without a `0x`.
pub fn parse_hex(s: string) -> Result[Int, Error] {
    return parse_base(s, 16)
}

/// x written in the given base, 2 to 36, with lower-case letters and a
/// `-` when negative. Panics on another base.
pub fn (x: Int) to_string_base(base: int) -> string {
    if base < 2 || base > 36 { panic(f"bigint: base {base} is not between 2 and 36") }
    if x.mag.len() == 0 { return "0" }
    let digits = "0123456789abcdefghijklmnopqrstuvwxyz"
    let b = u64(base)
    let (chunk, per) = chunk_of(b)
    // The digits come out last first.
    var rev = strbuf()
    var m = x.mag.copy()
    while m.len() > 0 {
        let (q, r) = divrem_small(m, chunk)
        m = q
        var v = r
        for _ in 0..per {
            if v == 0 && m.len() == 0 { break }
            rev.push_byte(digits[size(v % b)])
            v = v / b
        }
    }
    if x.neg { rev.push_byte('-') }
    var out = strbuf()
    var i = rev.len()
    while i > 0 {
        i -= 1
        out.push_byte(rev.get(i) or 0)
    }
    return out.into_string()
}

/// x in decimal: what an f-string prints for `{x}`.
pub fn (x: Int) format() -> string {
    return x.to_string_base(10)
}

/// x in hexadecimal, lower case, without a `0x`.
pub fn (x: Int) to_hex() -> string {
    return x.to_string_base(16)
}

// ---------------------------------------------------------------------
// Bytes

/// The non-negative Int whose big-endian bytes are b; the empty string
/// is zero.
pub fn from_bytes_be(b: string) -> Int {
    var m = List[u64].filled((b.len() + 7) / 8, 0)
    for i in 0..b.len() {
        let at = b.len() - 1 - i
        m[at / 8] = m[at / 8] | (u64(b[i]) << u64(8 * (at % 8)))
    }
    trim(&m)
    return Int{ neg: false, mag: m }
}

/// The non-negative Int whose little-endian bytes are b.
pub fn from_bytes_le(b: string) -> Int {
    var m = List[u64].filled((b.len() + 7) / 8, 0)
    for i in 0..b.len() { m[i / 8] = m[i / 8] | (u64(b[i]) << u64(8 * (i % 8))) }
    trim(&m)
    return Int{ neg: false, mag: m }
}

/// The magnitude of x in big-endian bytes, as few as hold it: none for
/// zero. The sign is not written.
pub fn (x: Int) to_bytes_be() -> string {
    let n = (x.bit_len() + 7) / 8
    var sb = strbuf()
    var i = n
    while i > 0 {
        i -= 1
        sb.push_byte(u8.truncate(x.mag[i / 8] >> u64(8 * (i % 8))))
    }
    return sb.into_string()
}

/// The magnitude of x in little-endian bytes, as few as hold it.
pub fn (x: Int) to_bytes_le() -> string {
    let n = (x.bit_len() + 7) / 8
    var sb = strbuf()
    for i in 0..n { sb.push_byte(u8.truncate(x.mag[i / 8] >> u64(8 * (i % 8)))) }
    return sb.into_string()
}

/// The magnitude of x in exactly n big-endian bytes, zeros in front;
/// an error when it needs more.
pub fn (x: Int) to_bytes_be_padded(n: size) -> Result[string, Error] {
    let raw = x.to_bytes_be()
    if raw.len() > n { return Err(Error.Range) }
    var sb = strbuf()
    for _ in raw.len()..n { sb.push_byte(0) }
    sb.push(raw)
    return Ok(sb.into_string())
}

// ---------------------------------------------------------------------
// Conversions out

/// x as a u128, or an error when it is negative or too large.
pub fn (x: Int) to_u128() -> Result[u128, Error] {
    if x.neg || x.mag.len() > 2 { return Err(Error.Range) }
    var v: u128 = 0
    if x.mag.len() > 0 { v = u128(x.mag[0]) }
    if x.mag.len() > 1 { v = v | (u128(x.mag[1]) << 64) }
    return Ok(v)
}

/// x as an i128, or an error when it does not fit.
pub fn (x: Int) to_i128() -> Result[i128, Error] {
    if x.mag.len() > 2 { return Err(Error.Range) }
    var v: u128 = 0
    if x.mag.len() > 0 { v = u128(x.mag[0]) }
    if x.mag.len() > 1 { v = v | (u128(x.mag[1]) << 64) }
    let top: u128 = 1 << 127
    if x.neg {
        if v > top { return Err(Error.Range) }
        return Ok(i128.truncate(u128.wrapping_sub(0, v)))
    }
    if v >= top { return Err(Error.Range) }
    return Ok(i128(v))
}

fn (x: Int) signed_within(lo: i128, hi: i128) -> Result[i128, Error] {
    let v = x.to_i128()?
    if v < lo || v > hi { return Err(Error.Range) }
    return Ok(v)
}

/// x as an i64, or an error when it does not fit.
pub fn (x: Int) to_i64() -> Result[i64, Error] {
    return Ok(i64(x.signed_within(-9223372036854775808, 9223372036854775807)?))
}

/// x as an int, or an error when it does not fit.
pub fn (x: Int) to_int() -> Result[int, Error] {
    return Ok(int(x.signed_within(-9223372036854775808, 9223372036854775807)?))
}

/// x as an i32, or an error when it does not fit.
pub fn (x: Int) to_i32() -> Result[i32, Error] {
    return Ok(i32(x.signed_within(-2147483648, 2147483647)?))
}

/// x as an i16, or an error when it does not fit.
pub fn (x: Int) to_i16() -> Result[i16, Error] {
    return Ok(i16(x.signed_within(-32768, 32767)?))
}

/// x as an i8, or an error when it does not fit.
pub fn (x: Int) to_i8() -> Result[i8, Error] {
    return Ok(i8(x.signed_within(-128, 127)?))
}

/// x as a u64, or an error when it is negative or too large.
pub fn (x: Int) to_u64() -> Result[u64, Error] {
    if x.neg || x.mag.len() > 1 { return Err(Error.Range) }
    if x.mag.len() == 0 { return Ok(0) }
    return Ok(x.mag[0])
}

/// x as a uint, or an error when it is negative or too large.
pub fn (x: Int) to_uint() -> Result[uint, Error] {
    return Ok(uint(x.to_u64()?))
}

/// x as a size, or an error when it is negative or too large.
pub fn (x: Int) to_size() -> Result[size, Error] {
    return Ok(size(x.to_u64()?))
}

/// x as a u32, or an error when it is negative or too large.
pub fn (x: Int) to_u32() -> Result[u32, Error] {
    let v = x.to_u64()?
    if v > 0xFFFFFFFF { return Err(Error.Range) }
    return Ok(u32(v))
}

/// x as a u16, or an error when it is negative or too large.
pub fn (x: Int) to_u16() -> Result[u16, Error] {
    let v = x.to_u64()?
    if v > 0xFFFF { return Err(Error.Range) }
    return Ok(u16(v))
}

/// x as a u8, or an error when it is negative or too large.
pub fn (x: Int) to_u8() -> Result[u8, Error] {
    let v = x.to_u64()?
    if v > 0xFF { return Err(Error.Range) }
    return Ok(u8(v))
}

/// The f64 nearest to x, ties to even; an infinity when x is beyond
/// the largest float. Lossy above 2^53.
pub fn (x: Int) to_f64() -> f64 {
    let bits = x.bit_len()
    var f: f64 = 0.0
    if bits <= 64 {
        if bits > 0 { f = f64(x.mag[0]) }
    } else {
        // The top 64 bits, with a low bit that says whether anything
        // was cut: enough for the conversion to round as if it saw all.
        let shift = bits - 64
        let top = shr_mag(x.mag, shift)
        var t = top[0]
        if any_low_bits(x.mag, shift) { t = t | 1 }
        f = f64(t) * math.pow(2.0, f64(shift))
    }
    if x.neg { return -f }
    return f
}

// ---------------------------------------------------------------------
// Sign, size, comparison

/// -1, 0 or 1 as x is negative, zero or positive.
pub fn (x: Int) sign() -> int {
    if x.mag.len() == 0 { return 0 }
    if x.neg { return -1 }
    return 1
}

/// Whether x is zero.
pub fn (x: Int) is_zero() -> bool { return x.mag.len() == 0 }

/// Whether x is below zero.
pub fn (x: Int) is_negative() -> bool { return x.neg }

/// Whether x is even.
pub fn (x: Int) is_even() -> bool { return x.mag.len() == 0 || x.mag[0] & 1 == 0 }

/// Whether x is odd.
pub fn (x: Int) is_odd() -> bool { return !x.is_even() }

/// The number of bits in the magnitude of x: 0 for zero, 1 for 1 and
/// for -1, 9 for 256.
pub fn (x: Int) bit_len() -> size {
    return bit_len_mag(x.mag)
}

/// -1, 0 or 1 as x is below, equal to or above y: what `<` and its
/// kin use.
pub fn (x: Int) compare(y: Int) -> int {
    if x.neg != y.neg {
        if x.neg { return -1 }
        return 1
    }
    let c = cmp_mag(x.mag, y.mag)
    if x.neg { return -c }
    return c
}

/// Whether x and y are the same number: what `==` uses.
pub fn (x: Int) equals(y: Int) -> bool {
    return x.neg == y.neg && cmp_mag(x.mag, y.mag) == 0
}

/// A hash of x, equal for equal numbers: what a Map uses for a key.
pub fn (x: Int) hash() -> u64 {
    var h = hash.of(x.neg)
    for i in 0..x.mag.len() { h = hash.of((h, x.mag[i])) }
    return h
}

/// The magnitude of x.
pub fn (x: Int) abs() -> Int {
    return Int{ neg: false, mag: x.mag.copy() }
}

/// -x.
pub fn (x: Int) neg() -> Int {
    return make(!x.neg, x.mag.copy())
}

// ---------------------------------------------------------------------
// Arithmetic

/// x + y.
pub fn (x: Int) add(y: Int) -> Int {
    if x.neg == y.neg { return make(x.neg, add_mag(x.mag, y.mag)) }
    let c = cmp_mag(x.mag, y.mag)
    if c == 0 { return zero() }
    if c > 0 { return make(x.neg, sub_mag(x.mag, y.mag)) }
    return make(y.neg, sub_mag(y.mag, x.mag))
}

/// x - y.
pub fn (x: Int) sub(y: Int) -> Int {
    if x.neg != y.neg { return make(x.neg, add_mag(x.mag, y.mag)) }
    let c = cmp_mag(x.mag, y.mag)
    if c == 0 { return zero() }
    if c > 0 { return make(x.neg, sub_mag(x.mag, y.mag)) }
    return make(!x.neg, sub_mag(y.mag, x.mag))
}

/// x * y.
pub fn (x: Int) mul(y: Int) -> Int {
    return make(x.neg != y.neg, mul_mag(x.mag, y.mag))
}

/// The quotient and the remainder of x by y, the quotient rounded
/// towards zero, so the remainder has the sign of x: `x == q*y + r`
/// and `|r| < |y|`. None when y is zero.
pub fn (x: Int) checked_div_rem(y: Int) -> Option[(Int, Int)] {
    if y.mag.len() == 0 { return None }
    let (q, r) = divrem_mag(x.mag, y.mag)
    return Some((make(x.neg != y.neg, q), make(x.neg, r)))
}

/// The quotient and the remainder, the quotient rounded towards zero
/// (see checked_div_rem). Panics when y is zero.
pub fn (x: Int) div_rem(y: Int) -> (Int, Int) {
    return x.checked_div_rem(y) or panic("bigint: division by zero")
}

/// x / y rounded towards zero, as `/` on the built-in integers: -7 / 2
/// is -3. Panics when y is zero.
pub fn (x: Int) div(y: Int) -> Int {
    let (q, _) = x.div_rem(y)
    return q
}

/// The remainder of the division that rounds towards zero, as `%` on
/// the built-in integers: it has the sign of x, so -7 rem 2 is -1.
/// Panics when y is zero.
pub fn (x: Int) rem(y: Int) -> Int {
    let (_, r) = x.div_rem(y)
    return r
}

/// The same as div, under the name that says how it rounds.
pub fn (x: Int) div_trunc(y: Int) -> Int {
    return x.div(y)
}

/// The quotient rounded down and its remainder, which has the sign of
/// y: -7 by 2 gives (-4, 1). Python's `//` and `%`. Panics when y is
/// zero.
pub fn (x: Int) div_rem_floor(y: Int) -> (Int, Int) {
    let (q, r) = x.div_rem(y)
    if r.mag.len() > 0 && r.neg != y.neg { return (q.sub(one()), r.add(y)) }
    return (q, r)
}

/// x / y rounded down. Panics when y is zero.
pub fn (x: Int) div_floor(y: Int) -> Int {
    let (q, _) = x.div_rem_floor(y)
    return q
}

/// The remainder of the division that rounds down: zero or of the sign
/// of y. Panics when y is zero.
pub fn (x: Int) mod_floor(y: Int) -> Int {
    let (_, r) = x.div_rem_floor(y)
    return r
}

/// The quotient and the remainder with the remainder never negative:
/// `x == q*y + r` and `0 <= r < |y|`. -7 by 2 gives (-4, 1) and 7 by
/// -2 gives (-3, 1). Panics when y is zero.
pub fn (x: Int) div_rem_euclid(y: Int) -> (Int, Int) {
    let (q, r) = x.div_rem(y)
    if !r.neg { return (q, r) }
    if y.neg { return (q.add(one()), r.sub(y)) }
    return (q.sub(one()), r.add(y))
}

/// The quotient of the Euclidean division. Panics when y is zero.
pub fn (x: Int) div_euclid(y: Int) -> Int {
    let (q, _) = x.div_rem_euclid(y)
    return q
}

/// The remainder of the Euclidean division, from 0 up to |y|: what
/// "x mod y" means in number theory. Panics when y is zero.
pub fn (x: Int) rem_euclid(y: Int) -> Int {
    let (_, r) = x.div_rem_euclid(y)
    return r
}

/// x / y rounded up: -7 by 2 gives -3 and 7 by 2 gives 4. Panics when
/// y is zero.
pub fn (x: Int) div_ceil(y: Int) -> Int {
    let (q, r) = x.div_rem(y)
    if r.mag.len() > 0 && r.neg == y.neg { return q.add(one()) }
    return q
}

/// x to the power e. `zero().pow(0)` is 1.
pub fn (x: Int) pow(e: u64) -> Int {
    return make(x.neg && e & 1 == 1, pow_mag(x.mag, e))
}

/// x shifted left by n bits: x * 2^n.
pub fn (x: Int) shl(n: size) -> Int {
    return make(x.neg, shl_mag(x.mag, n))
}

/// x shifted right by n bits, rounding down, as an arithmetic shift
/// does: `from_int(-5).shr(1)` is -3.
pub fn (x: Int) shr(n: size) -> Int {
    let q = shr_mag(x.mag, n)
    if x.neg && any_low_bits(x.mag, n) {
        var b = List[u64]()
        b.push(1)
        return make(true, add_mag(q, b))
    }
    return make(x.neg, q)
}

// ---------------------------------------------------------------------
// Bits, in two's complement

// Limb i of x in two's complement, given m = |x| - 1 for a negative x.
fn twos_limb(neg: bool, m: []u64, i: size) -> u64 {
    var v: u64 = 0
    if i < m.len() { v = m[i] }
    if neg { return ~v }
    return v
}

// The magnitude under a number's two's complement: |x| - 1 when
// negative.
fn (x: Int) twos_base() -> List[u64] {
    if !x.neg { return x.mag.copy() }
    var b = List[u64]()
    b.push(1)
    return sub_mag(x.mag, b)
}

fn bit_op(x: Int, y: Int, op: int) -> Int {
    let a = x.twos_base()
    let b = y.twos_base()
    var n = a.len()
    if b.len() > n { n = b.len() }
    var r = List[u64].with_capacity(n + 1)
    for i in 0..n {
        let p = twos_limb(x.neg, a, i)
        let q = twos_limb(y.neg, b, i)
        if op == 0 {
            r.push(p & q)
        } else if op == 1 {
            r.push(p | q)
        } else {
            r.push(p ^ q)
        }
    }
    var neg = x.neg != y.neg
    if op == 0 { neg = x.neg && y.neg }
    if op == 1 { neg = x.neg || y.neg }
    if !neg {
        trim(&r)
        return make(false, r)
    }
    // Back from two's complement: invert, add one.
    for i in 0..n { r[i] = ~r[i] }
    trim(&r)
    var unit = List[u64]()
    unit.push(1)
    return make(true, add_mag(r, unit))
}

/// The bitwise and of x and y.
pub fn (x: Int) bit_and(y: Int) -> Int { return bit_op(x, y, 0) }

/// The bitwise or of x and y.
pub fn (x: Int) bit_or(y: Int) -> Int { return bit_op(x, y, 1) }

/// The bitwise exclusive or of x and y.
pub fn (x: Int) bit_xor(y: Int) -> Int { return bit_op(x, y, 2) }

/// Every bit of x inverted: -x - 1.
pub fn (x: Int) bit_not() -> Int {
    return x.neg().sub(one())
}

/// Bit i of x, counted from the least significant; a negative number
/// has ones without end at the top.
pub fn (x: Int) bit(i: size) -> bool {
    let b = x.twos_base()
    return (twos_limb(x.neg, b, i / 64) >> u64(i % 64)) & 1 == 1
}

/// x with bit i set to v.
pub fn (x: Int) with_bit(i: size, v: bool) -> Int {
    let mask = one().shl(i)
    if v { return x.bit_or(mask) }
    return x.bit_and(mask.bit_not())
}

/// The number of zero bits below the lowest set bit of x; None for
/// zero.
pub fn (x: Int) trailing_zeros() -> Option[size] {
    for i in 0..x.mag.len() {
        if x.mag[i] != 0 { return Some(i * 64 + size(math.trailing_zeros(x.mag[i]))) }
    }
    return None
}

// ---------------------------------------------------------------------
// Number theory

/// The greatest common divisor of x and y, never negative; gcd(0, 0)
/// is 0.
pub fn (x: Int) gcd(y: Int) -> Int {
    var a = x.mag.copy()
    var b = y.mag.copy()
    while b.len() > 0 {
        let r = rem_mag(a, b)
        a = b
        b = r
    }
    return make(false, a)
}

/// The least common multiple of x and y, never negative; 0 when either
/// is 0.
pub fn (x: Int) lcm(y: Int) -> Int {
    if x.mag.len() == 0 || y.mag.len() == 0 { return zero() }
    let g = x.gcd(y)
    return x.abs().div(g).mul(y.abs())
}

/// (g, s, t) with g the greatest common divisor of x and y, never
/// negative, and s and t such that `s*x + t*y == g` (Bézout).
pub fn (x: Int) ext_gcd(y: Int) -> (Int, Int, Int) {
    var r0 = x.copy()
    var r1 = y.copy()
    var s0 = one()
    var s1 = zero()
    var t0 = zero()
    var t1 = one()
    while !r1.is_zero() {
        let (q, r2) = r0.div_rem(r1)
        let s2 = s0.sub(q.mul(s1))
        let t2 = t0.sub(q.mul(t1))
        r0 = r1
        r1 = r2
        s0 = s1
        s1 = s2
        t0 = t1
        t1 = t2
    }
    if r0.neg { return (r0.neg(), s0.neg(), t0.neg()) }
    return (r0, s0, t0)
}

/// The inverse of x modulo m, from 0 up to m: y with `x*y mod m == 1`.
/// None when m is not above zero or x and m share a factor.
pub fn (x: Int) mod_inv(m: Int) -> Option[Int] {
    if m.sign() <= 0 { return None }
    let (g, s, _) = x.rem_euclid(m).ext_gcd(m)
    if g.mag.len() != 1 || g.mag[0] != 1 {
        // Modulo 1 everything is 0, and 0 is its own inverse there.
        if m.mag.len() == 1 && m.mag[0] == 1 { return Some(zero()) }
        return None
    }
    return Some(s.rem_euclid(m))
}

/// x to the power e modulo m, from 0 up to m. A negative e takes the
/// inverse of x first. None when m is not above zero, or e is negative
/// and x has no inverse modulo m. Not constant time: no secret
/// exponents here (see the package overview).
pub fn (x: Int) mod_pow(e: Int, m: Int) -> Option[Int] {
    if m.sign() <= 0 { return None }
    if m.mag.len() == 1 && m.mag[0] == 1 { return Some(zero()) }
    var base = x.rem_euclid(m)
    if e.neg { base = base.mod_inv(m)? }
    if e.mag.len() == 0 { return Some(one()) }
    if m.mag[0] & 1 == 1 {
        let mont = new_mont(m.mag)
        return Some(make(false, mont.pow(base.mag, e.mag)))
    }
    // An even modulus: square and multiply, reducing by division.
    var acc = one().mag
    var i = bit_len_mag(e.mag)
    while i > 0 {
        i -= 1
        acc = rem_mag(mul_mag(acc, acc), m.mag)
        if (e.mag[i / 64] >> u64(i % 64)) & 1 == 1 { acc = rem_mag(mul_mag(acc, base.mag), m.mag) }
    }
    return Some(make(false, acc))
}

/// The integer square root of x: the largest r with `r*r <= x`. None
/// when x is negative.
pub fn (x: Int) sqrt() -> Option[Int] {
    return x.nth_root(2)
}

/// The integer n-th root of x: the largest r with `r^n <= x`, by
/// Newton's iteration. None when n is 0, or x is negative and n even;
/// the root of a negative x for an odd n is the negative of the root
/// of -x.
pub fn (x: Int) nth_root(n: u64) -> Option[Int] {
    if n == 0 { return None }
    if x.neg {
        if n % 2 == 0 { return None }
        let r = x.abs().nth_root(n)?
        return Some(r.neg())
    }
    if x.mag.len() == 0 || n == 1 { return Some(x.copy()) }
    let bits = x.bit_len()
    if u64(bits) <= n { return Some(one()) }
    // Start above the root and come down: 2^ceil(bits/n).
    var r = one().shl(size((u64(bits) + n - 1) / n))
    let k = from_u64(n)
    let k1 = from_u64(n - 1)
    loop {
        // next = ((n-1)*r + x / r^(n-1)) / n
        let next = k1.mul(r).add(x.div(r.pow(n - 1))).div(k)
        if next.compare(r) >= 0 { break }
        r = next
    }
    return Some(r)
}

/// Whether x is the square of an integer.
pub fn (x: Int) is_square() -> bool {
    let r = x.sqrt() or return false
    return r.mul(r).equals(x)
}

// ---------------------------------------------------------------------
// Random numbers and primes

/// A uniformly random Int from 0 up to 2^bits, from the operating
/// system's generator.
pub fn random_bits(bits: size) -> Int {
    let n = (bits + 7) / 8
    let raw = rand.bytes(n)
    var m = List[u64].filled((n + 7) / 8, 0)
    for i in 0..n { m[i / 8] = m[i / 8] | (u64(raw[i]) << u64(8 * (i % 8))) }
    if bits % 64 != 0 && m.len() > 0 {
        let top = m.len() - 1
        m[top] = m[top] & ((u64(1) << u64(bits % 64)) - 1)
    }
    trim(&m)
    return Int{ neg: false, mag: m }
}

/// A uniformly random Int from 0 up to n, n excluded, from the
/// operating system's generator, without bias. None when n is not
/// above zero.
pub fn random_below(n: Int) -> Option[Int] {
    if n.sign() <= 0 { return None }
    let bits = n.bit_len()
    // Each draw is below n more than half the time.
    loop {
        let r = random_bits(bits)
        if cmp_mag(r.mag, n.mag) < 0 { return Some(r) }
    }
}

/// A uniformly random Int from lo up to hi, hi excluded. None when the
/// range is empty.
pub fn random_range(lo: Int, hi: Int) -> Option[Int] {
    let r = random_below(hi.sub(lo))?
    return Some(lo.add(r))
}

let small_primes: [24]u64 = [
    3,
    5,
    7,
    11,
    13,
    17,
    19,
    23,
    29,
    31,
    37,
    41,
    43,
    47,
    53,
    59,
    61,
    67,
    71,
    73,
    79,
    83,
    89,
    97,
]

fn mul_mod64(a: u64, b: u64, m: u64) -> u64 {
    return lo(u128.wrapping_mul(u128(a), u128(b)) % u128(m))
}

fn pow_mod64(base: u64, e: u64, m: u64) -> u64 {
    var result: u64 = 1
    var b = base % m
    var k = e
    while k > 0 {
        if k & 1 == 1 { result = mul_mod64(result, b, m) }
        b = mul_mod64(b, b, m)
        k = k >> 1
    }
    return result
}

// Miller-Rabin for one base on a number of 64 bits: n - 1 = d * 2^s.
fn strong_probable_prime64(n: u64, a: u64, d: u64, s: int) -> bool {
    var x = pow_mod64(a, d, n)
    if x == 1 || x == n - 1 { return true }
    for _ in 1..s {
        x = mul_mod64(x, x, n)
        if x == n - 1 { return true }
    }
    return false
}

// Exact for every n below 2^64: the first twelve primes as bases leave
// no strong pseudoprime under 3.3 * 10^24 (Sorenson and Webster, 2015).
fn is_prime64(n: u64) -> bool {
    if n < 2 { return false }
    if n % 2 == 0 { return n == 2 }
    for i in 0..small_primes.len() {
        if n % small_primes[i] == 0 { return n == small_primes[i] }
    }
    if n < 97 * 97 { return true }
    let s = math.trailing_zeros(n - 1)
    let d = (n - 1) >> u64(s)
    let bases: [12]u64 = [2, 3, 5, 7, 11, 13, 17, 19, 23, 29, 31, 37]
    for i in 0..bases.len() {
        if !strong_probable_prime64(n, bases[i], d, s) { return false }
    }
    return true
}

// Miller-Rabin for one base a, 1 < a < n - 1, in Montgomery form.
fn (m: Mont) strong_probable_prime(a: []u64, d: []u64, s: size, n_minus_1: []u64) -> bool {
    var x = m.pow(a, d)
    if (x.len() == 1 && x[0] == 1) || cmp_mag(x, n_minus_1) == 0 { return true }
    for _ in 1..s {
        x = rem_mag(mul_mag(x, x), m.n)
        if cmp_mag(x, n_minus_1) == 0 { return true }
        if x.len() == 1 && x[0] == 1 { return false }
    }
    return false
}

/// Whether x is prime. Exact below 2^64, by Miller-Rabin with the
/// bases that are known to suffice there. Above, after division by the
/// small primes, Miller-Rabin with base 2 and then `rounds` bases
/// drawn at random by the operating system's generator: a composite
/// passes with probability under 4^-rounds whoever chose it, since the
/// bases cannot be foreseen. Negative numbers, 0 and 1 are not prime.
pub fn (x: Int) is_probable_prime(rounds: int) -> bool {
    if x.neg || x.mag.len() == 0 { return false }
    if x.mag.len() == 1 { return is_prime64(x.mag[0]) }
    if x.mag[0] & 1 == 0 { return false }
    for i in 0..small_primes.len() {
        let (_, r) = divrem_small(x.mag, small_primes[i])
        if r == 0 { return false }
    }
    let n1 = x.sub(one())
    let s = n1.trailing_zeros() or 0
    let d = n1.shr(s)
    let mont = new_mont(x.mag)
    var two = List[u64]()
    two.push(2)
    if !mont.strong_probable_prime(two, d.mag, s, n1.mag) { return false }
    let three = from_u64(3)
    for _ in 0..rounds {
        // A base from 2 to n - 2.
        let a = random_below(x.sub(three)) or return false
        if !mont.strong_probable_prime(a.add(from_u64(2)).mag, d.mag, s, n1.mag) { return false }
    }
    return true
}

/// Whether x is prime: exact below 2^64, and above it
/// `is_probable_prime(32)`, wrong for a composite with probability
/// under 2^-64.
pub fn (x: Int) is_prime() -> bool {
    return x.is_probable_prime(32)
}
