// Exact decimal arithmetic, for money and measurements: numbers that
// are what their digits say, where a float is only near.
//
//   let price = decimal.parse("19.99")?
//   let total = price.mul(decimal.from_int(3))?            // 59.97
//   let each = total.div(decimal.from_int(7), 2, decimal.Rounding.HalfEven)?   // 8.57
//   print(f"{total.quantize(4, decimal.Rounding.HalfUp)?}")  // 59.9700
//
// Arithmetic is by method, not by operator: a result that does not
// fit in 38 digits is an error, so add, sub and mul return a Result,
// and `a + b` is refused with a message that says so.
//
// A Decimal is a coefficient of up to 38 decimal digits, held in 128
// bits, with a sign and a scale from 0 to 38: the number of digits
// after the point. Its value is the coefficient divided by 10^scale.
// That is the DECIMAL(38, s) of SQL and close to C#'s decimal; it is a
// plain value, copied like an integer, and arithmetic on it allocates
// nothing unless an intermediate result outgrows 128 bits, which
// money does not do. There is no exponent beyond the scale, no
// infinity and no NaN.
//
// Nothing rounds unless the program says how. add, sub and mul are
// exact: the scale of a sum is the larger of the two and that of a
// product their sum, as on paper, and a result that needs more than
// 38 digits is the error Overflow, never a rounded number. Where a
// result cannot be exact the caller names the scale and the rounding:
// div, mul_round, round, quantize. Errors are values; nothing here
// panics on any input.
//
// 1.50 and 1.5 are equal, compare equal, and hash alike, but keep
// their scales: they print as written. Text is plain digits with a
// point, never a comma, whatever the locale.

import "bigint"
import "hash"
import "math"
import "strings"

/// The most digits a coefficient holds, and the largest scale.
pub let max_digits: size = 38

/// How a result that cannot be exact is rounded to the digits kept.
pub enum Rounding {
    /// To the nearest; a tie goes to the even digit. Banker's rounding:
    /// what accounting and IEEE 754 use, since ties do not drift.
    HalfEven
    /// To the nearest; a tie goes away from zero. What school teaches.
    HalfUp
    /// Towards zero: the digits are cut.
    Down
    /// Away from zero.
    Up
    /// Towards positive infinity.
    Ceiling
    /// Towards negative infinity.
    Floor
}

/// Why an operation has no result.
pub enum Error {
    /// The text is not a number; at is the offset of the byte that is
    /// wrong, or the length of the text when it ends too soon.
    Syntax(at: size)
    /// The exact result needs more than 38 digits, or a scale above 38.
    Overflow
    /// The divisor is zero.
    DivisionByZero
    /// A conversion to an integer of a number that has a fraction.
    Inexact
    /// A float that is a NaN or an infinity.
    NotFinite
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        Syntax(at)     => f"decimal: not a number at byte {at}"
        Overflow       => "decimal: the result needs more than 38 digits"
        DivisionByZero => "decimal: division by zero"
        Inexact        => "decimal: the number has a fraction"
        NotFinite      => "decimal: not a finite number"
    }
}

/// A decimal number: see the package overview.
pub struct Decimal {
    // Never set on zero.
    neg: bool
    // Below 10^38.
    coeff: u128
    // 0 to 38.
    scale: u32
}

let pow10: [39]u128 = [
    1,
    10,
    100,
    1000,
    10000,
    100000,
    1000000,
    10000000,
    100000000,
    1000000000,
    10000000000,
    100000000000,
    1000000000000,
    10000000000000,
    100000000000000,
    1000000000000000,
    10000000000000000,
    100000000000000000,
    1000000000000000000,
    10000000000000000000,
    100000000000000000000,
    1000000000000000000000,
    10000000000000000000000,
    100000000000000000000000,
    1000000000000000000000000,
    10000000000000000000000000,
    100000000000000000000000000,
    1000000000000000000000000000,
    10000000000000000000000000000,
    100000000000000000000000000000,
    1000000000000000000000000000000,
    10000000000000000000000000000000,
    100000000000000000000000000000000,
    1000000000000000000000000000000000,
    10000000000000000000000000000000000,
    100000000000000000000000000000000000,
    1000000000000000000000000000000000000,
    10000000000000000000000000000000000000,
    100000000000000000000000000000000000000,
]

// 10^38: one more than the largest coefficient.
let limit: u128 = 100000000000000000000000000000000000000

fn make(neg: bool, coeff: u128, scale: u32) -> Decimal {
    return Decimal{ neg: neg && coeff != 0, coeff: coeff, scale: scale }
}

/// Zero, with scale 0.
pub fn zero() -> Decimal {
    return make(false, 0, 0)
}

/// One, with scale 0.
pub fn one() -> Decimal {
    return make(false, 1, 0)
}

/// The Decimal of an int, with scale 0.
pub fn from_int(x: int) -> Decimal {
    return from_i64(i64(x))
}

/// The Decimal of an i64, with scale 0.
pub fn from_i64(x: i64) -> Decimal {
    if x < 0 { return make(true, u128.wrapping_sub(0, u128.truncate(i128(x))), 0) }
    return make(false, u128(x), 0)
}

/// The Decimal of a u64, with scale 0.
pub fn from_u64(x: u64) -> Decimal {
    return make(false, u128(x), 0)
}

/// The Decimal of an i128, with scale 0; Overflow when it has more
/// than 38 digits.
pub fn from_i128(x: i128) -> Result[Decimal, Error] {
    return from_parts(x, 0)
}

/// The Decimal of a u128, with scale 0; Overflow when it has more
/// than 38 digits.
pub fn from_u128(x: u128) -> Result[Decimal, Error] {
    if x >= limit { return Err(Error.Overflow) }
    return Ok(make(false, x, 0))
}

/// The Decimal coeff / 10^scale: `from_parts(1999, 2)` is 19.99.
/// Overflow when the coefficient has more than 38 digits or the scale
/// is above 38.
pub fn from_parts(coeff: i128, scale: u32) -> Result[Decimal, Error] {
    var m = u128.truncate(coeff)
    if coeff < 0 { m = u128.wrapping_sub(0, m) }
    if m >= limit || scale > 38 { return Err(Error.Overflow) }
    return Ok(make(coeff < 0, m, scale))
}

// ---------------------------------------------------------------------
// Rounding

// Whether a quotient is moved one away from zero, given whether it is
// odd, how the remainder compares with half the divisor (-1, 0, 1),
// whether the remainder is zero, and the sign.
fn rounds_away(mode: Rounding, odd: bool, half: int, exact: bool, neg: bool) -> bool {
    if exact { return false }
    return match mode {
        HalfEven => half > 0 || (half == 0 && odd)
        HalfUp   => half >= 0
        Down     => false
        Up       => true
        Ceiling  => !neg
        Floor    => neg
    }
}

// num / den rounded; den is not zero. The result may be one above the
// largest quotient, which fits since den is at least 1 only when the
// caller made num small enough: every caller checks the limit after.
fn round_div(num: u128, den: u128, neg: bool, mode: Rounding) -> u128 {
    let q = num / den
    let r = num % den
    var half = 0
    // r against den - r is 2r against den, without the overflow.
    if r > den - r {
        half = 1
    } else if r < den - r {
        half = -1
    }
    if rounds_away(mode, q & 1 == 1, half, r == 0, neg) { return u128.wrapping_add(q, 1) }
    return q
}

fn big(x: u128) -> bigint.Int {
    return bigint.from_u128(x)
}

fn big_pow10(n: u32) -> bigint.Int {
    return bigint.from_u64(10).pow(u64(n))
}

// The same over integers of any size, for the intermediate results
// that outgrow 128 bits.
fn round_div_big(num: bigint.Int, den: bigint.Int, neg: bool, mode: Rounding) -> bigint.Int {
    let (q, r) = num.div_rem(den)
    let half = r.add(r).compare(den)
    if rounds_away(mode, q.is_odd(), half, r.is_zero(), neg) { return q.add(bigint.one()) }
    return q
}

// A Decimal from a magnitude of any size at a scale of any size: zeros
// at the end of the fraction are dropped while there are too many
// digits, and what still does not fit is Overflow.
fn fit(neg: bool, m: bigint.Int, scale: u64) -> Result[Decimal, Error] {
    var v = m.copy()
    var s = scale
    let ten = bigint.from_u64(10)
    let top = big(limit)
    while s > 0 && (s > 38 || v.compare(top) >= 0) {
        let (q, r) = v.div_rem(ten)
        if !r.is_zero() { break }
        v = q
        s -= 1
    }
    if s > 38 { return Err(Error.Overflow) }
    let c = v.to_u128() or return Err(Error.Overflow)
    if c >= limit { return Err(Error.Overflow) }
    return Ok(make(neg, c, u32(s)))
}

// ---------------------------------------------------------------------
// Parts and tests

/// The coefficient with the sign: 19.99 has -1999 for -19.99.
pub fn (d: Decimal) coefficient() -> i128 {
    if d.neg { return i128.truncate(u128.wrapping_sub(0, d.coeff)) }
    return i128(d.coeff)
}

/// The number of digits after the point.
pub fn (d: Decimal) scale() -> u32 {
    return d.scale
}

/// -1, 0 or 1 as d is negative, zero or positive.
pub fn (d: Decimal) sign() -> int {
    if d.coeff == 0 { return 0 }
    if d.neg { return -1 }
    return 1
}

/// Whether d is zero, at any scale.
pub fn (d: Decimal) is_zero() -> bool {
    return d.coeff == 0
}

/// Whether d is below zero.
pub fn (d: Decimal) is_negative() -> bool {
    return d.neg
}

/// Whether d has no fraction: 2.00 is an integer.
pub fn (d: Decimal) is_integer() -> bool {
    return d.coeff % pow10[size(d.scale)] == 0
}

/// -d.
pub fn (d: Decimal) neg() -> Decimal {
    return make(!d.neg, d.coeff, d.scale)
}

/// The magnitude of d.
pub fn (d: Decimal) abs() -> Decimal {
    return make(false, d.coeff, d.scale)
}

/// d without the zeros at the end of its fraction: 1.500 becomes 1.5
/// and 2.00 becomes 2. The value is the same.
pub fn (d: Decimal) normalize() -> Decimal {
    var c = d.coeff
    var s = d.scale
    if c == 0 { return zero() }
    while s > 0 && c % 10 == 0 {
        c = c / 10
        s -= 1
    }
    return make(d.neg, c, s)
}

// ---------------------------------------------------------------------
// Comparison

// The coefficients of a and b at the larger of their scales, when both
// fit 128 bits.
fn aligned(a: Decimal, b: Decimal) -> Option[(u128, u128, u32)] {
    if a.scale == b.scale { return Some((a.coeff, b.coeff, a.scale)) }
    if a.scale < b.scale {
        let x = u128.checked_mul(a.coeff, pow10[size(b.scale - a.scale)])?
        return Some((x, b.coeff, b.scale))
    }
    let y = u128.checked_mul(b.coeff, pow10[size(a.scale - b.scale)])?
    return Some((a.coeff, y, a.scale))
}

// The same over integers of any size.
fn aligned_big(a: Decimal, b: Decimal) -> (bigint.Int, bigint.Int, u32) {
    var s = a.scale
    if b.scale > s { s = b.scale }
    return (big(a.coeff).mul(big_pow10(s - a.scale)), big(b.coeff).mul(big_pow10(s - b.scale)), s)
}

fn compare_magnitudes(a: Decimal, b: Decimal) -> int {
    if let Some((x, y, _)) = aligned(a, b) {
        if x < y { return -1 }
        if x > y { return 1 }
        return 0
    }
    let (x, y, _) = aligned_big(a, b)
    return x.compare(y)
}

/// -1, 0 or 1 as a is below, equal to or above b in value, whatever
/// their scales: what `<` and its kin use.
pub fn (a: Decimal) compare(b: Decimal) -> int {
    if a.neg != b.neg {
        if a.neg { return -1 }
        return 1
    }
    let c = compare_magnitudes(a, b)
    if a.neg { return -c }
    return c
}

/// Whether a and b have the same value: 1.50 equals 1.5. What `==`
/// uses.
pub fn (a: Decimal) equals(b: Decimal) -> bool {
    return a.neg == b.neg && compare_magnitudes(a, b) == 0
}

/// A hash of the value, the same for 1.50 and 1.5: what a Map uses
/// for a key.
pub fn (d: Decimal) hash() -> u64 {
    let n = d.normalize()
    return hash.of((n.neg, u64.truncate(n.coeff), u64.truncate(n.coeff >> 64), n.scale))
}

// ---------------------------------------------------------------------
// Arithmetic

fn add_signed(a: Decimal, b: Decimal, b_neg: bool) -> Result[Decimal, Error] {
    if let Some((x, y, s)) = aligned(a, b) {
        // Both below 10^38: the sum is below 2^128.
        if x < limit && y < limit {
            if a.neg != b_neg {
                if x >= y { return Ok(make(a.neg, x - y, s)) }
                return Ok(make(b_neg, y - x, s))
            }
            if x + y < limit { return Ok(make(a.neg, x + y, s)) }
        }
    }
    let (x, y, s) = aligned_big(a, b)
    if a.neg == b_neg { return fit(a.neg, x.add(y), u64(s)) }
    if x.compare(y) >= 0 { return fit(a.neg, x.sub(y), u64(s)) }
    return fit(b_neg, y.sub(x), u64(s))
}

/// a + b, exactly, at the larger of the two scales. Overflow when the
/// sum needs more than 38 digits.
pub fn (a: Decimal) add(b: Decimal) -> Result[Decimal, Error] {
    return add_signed(a, b, b.neg)
}

/// a - b, exactly, at the larger of the two scales. Overflow when the
/// difference needs more than 38 digits.
pub fn (a: Decimal) sub(b: Decimal) -> Result[Decimal, Error] {
    return add_signed(a, b, !b.neg && b.coeff != 0)
}

/// a * b, exactly, at the sum of the two scales: 1.5 * 0.25 is 0.375.
/// Overflow when the product needs more than 38 digits; mul_round
/// names a scale instead.
pub fn (a: Decimal) mul(b: Decimal) -> Result[Decimal, Error] {
    let neg = a.neg != b.neg
    if let Some(c) = u128.checked_mul(a.coeff, b.coeff) {
        if c < limit && a.scale + b.scale <= 38 { return Ok(make(neg, c, a.scale + b.scale)) }
    }
    return fit(neg, big(a.coeff).mul(big(b.coeff)), u64(a.scale) + u64(b.scale))
}

/// a * b rounded to the given scale: the product is formed exactly,
/// however long, and rounded once. Overflow when the result needs
/// more than 38 digits or the scale is above 38.
pub fn (a: Decimal) mul_round(b: Decimal, scale: u32, mode: Rounding) -> Result[Decimal, Error] {
    if scale > 38 { return Err(Error.Overflow) }
    let neg = a.neg != b.neg
    let have = a.scale + b.scale
    let product = big(a.coeff).mul(big(b.coeff))
    if scale >= have { return fit_exact(neg, product.mul(big_pow10(scale - have)), scale) }
    return fit_exact(neg, round_div_big(product, big_pow10(have - scale), neg, mode), scale)
}

// A Decimal from a magnitude at exactly this scale.
fn fit_exact(neg: bool, m: bigint.Int, scale: u32) -> Result[Decimal, Error] {
    let c = m.to_u128() or return Err(Error.Overflow)
    if c >= limit { return Err(Error.Overflow) }
    return Ok(make(neg, c, scale))
}

/// a / b rounded to the given scale: `one().div(from_int(3), 4,
/// Rounding.HalfEven)` is 0.3333. DivisionByZero when b is zero;
/// Overflow when the quotient needs more than 38 digits or the scale
/// is above 38.
pub fn (a: Decimal) div(b: Decimal, scale: u32, mode: Rounding) -> Result[Decimal, Error] {
    if b.coeff == 0 { return Err(Error.DivisionByZero) }
    if scale > 38 { return Err(Error.Overflow) }
    let neg = a.neg != b.neg
    // The quotient's coefficient is a.coeff * 10^(scale + b.scale -
    // a.scale) / b.coeff.
    let up = scale + b.scale
    if up >= a.scale {
        if up - a.scale <= 38 {
            if let Some(num) = u128.checked_mul(a.coeff, pow10[size(up - a.scale)]) {
                let q = round_div(num, b.coeff, neg, mode)
                if q >= limit { return Err(Error.Overflow) }
                return Ok(make(neg, q, scale))
            }
        }
        return fit_exact(neg, round_div_big(big(a.coeff).mul(big_pow10(up - a.scale)), big(b.coeff), neg, mode), scale)
    }
    return fit_exact(neg, round_div_big(big(a.coeff), big(b.coeff).mul(big_pow10(a.scale - up)), neg, mode), scale)
}

/// The whole quotient of a by b, cut towards zero, and what is left:
/// `a == q*b + r`, r has the sign of a and is smaller than b in
/// magnitude. 7.5 by 2 gives (3, 1.5). The quotient has scale 0 and
/// the remainder the larger of the two scales. DivisionByZero when b
/// is zero; Overflow when the quotient has more than 38 digits.
pub fn (a: Decimal) div_rem(b: Decimal) -> Result[(Decimal, Decimal), Error] {
    if b.coeff == 0 { return Err(Error.DivisionByZero) }
    if let Some((x, y, s)) = aligned(a, b) {
        if x / y >= limit { return Err(Error.Overflow) }
        if x % y < limit { return Ok((make(a.neg != b.neg, x / y, 0), make(a.neg, x % y, s))) }
    }
    let (x, y, s) = aligned_big(a, b)
    let (q, r) = x.div_rem(y)
    let quotient = fit_exact(a.neg != b.neg, q, 0)?
    return Ok((quotient, fit(a.neg, r, u64(s))?))
}

/// The remainder of div_rem.
pub fn (a: Decimal) rem(b: Decimal) -> Result[Decimal, Error] {
    let (_, r) = a.div_rem(b)?
    return Ok(r)
}

/// d with at most `scale` digits after the point, rounded as mode
/// says; a number that already has no more is returned as it is.
/// `parse("2.675")?.round(2, Rounding.HalfEven)` is 2.68, where the
/// float 2.675 would give 2.67.
pub fn (d: Decimal) round(scale: u32, mode: Rounding) -> Decimal {
    if scale >= d.scale { return d }
    // Cutting digits cannot overflow: at most a carry into the next.
    return make(d.neg, round_div(d.coeff, pow10[size(d.scale - scale)], d.neg, mode), scale)
}

/// d with exactly `scale` digits after the point: rounded as mode
/// says when it has more, zeros added when it has fewer, so that
/// amounts print alike. Overflow when the zeros do not fit 38 digits
/// or the scale is above 38.
pub fn (d: Decimal) quantize(scale: u32, mode: Rounding) -> Result[Decimal, Error] {
    if scale > 38 { return Err(Error.Overflow) }
    if scale <= d.scale { return Ok(d.round(scale, mode)) }
    let c = u128.checked_mul(d.coeff, pow10[size(scale - d.scale)]) or return Err(Error.Overflow)
    if c >= limit { return Err(Error.Overflow) }
    return Ok(make(d.neg, c, scale))
}

/// d without its fraction, cut towards zero, with scale 0.
pub fn (d: Decimal) trunc() -> Decimal {
    return d.round(0, Rounding.Down)
}

/// The largest whole number not above d, with scale 0.
pub fn (d: Decimal) floor() -> Decimal {
    return d.round(0, Rounding.Floor)
}

/// The smallest whole number not below d, with scale 0.
pub fn (d: Decimal) ceil() -> Decimal {
    return d.round(0, Rounding.Ceiling)
}

// ---------------------------------------------------------------------
// Integers and floats

/// d as an i128. Inexact when d has a fraction: round or trunc first.
pub fn (d: Decimal) to_i128() -> Result[i128, Error] {
    if !d.is_integer() { return Err(Error.Inexact) }
    let m = d.coeff / pow10[size(d.scale)]
    if d.neg { return Ok(i128.truncate(u128.wrapping_sub(0, m))) }
    return Ok(i128(m))
}

/// d as an i64. Inexact when d has a fraction; Overflow when it does
/// not fit.
pub fn (d: Decimal) to_i64() -> Result[i64, Error] {
    let v = d.to_i128()?
    if v < -9223372036854775808 || v > 9223372036854775807 { return Err(Error.Overflow) }
    return Ok(i64(v))
}

/// d as an int. Inexact when d has a fraction; Overflow when it does
/// not fit.
pub fn (d: Decimal) to_int() -> Result[int, Error] {
    return Ok(int(d.to_i64()?))
}

/// The float nearest to d. Lossy: most decimal fractions have no
/// exact float.
pub fn (d: Decimal) to_f64() -> f64 {
    return strings.parse_float(d.to_scientific()) or 0.0
}

// x with p digits after the first, in scientific notation.
fn float_digits(x: f64, p: int) -> string {
    return match p {
        0  => f"{x:.0e}"
        1  => f"{x:.1e}"
        2  => f"{x:.2e}"
        3  => f"{x:.3e}"
        4  => f"{x:.4e}"
        5  => f"{x:.5e}"
        6  => f"{x:.6e}"
        7  => f"{x:.7e}"
        8  => f"{x:.8e}"
        9  => f"{x:.9e}"
        10 => f"{x:.10e}"
        11 => f"{x:.11e}"
        12 => f"{x:.12e}"
        13 => f"{x:.13e}"
        14 => f"{x:.14e}"
        15 => f"{x:.15e}"
        _  => f"{x:.16e}"
    }
}

/// The Decimal of the shortest decimal text that reads back as the
/// float x: 0.1 gives 0.1, not the 55 digits the float really holds.
/// A float is a lossy input: it was already rounded to binary before
/// it came here, and money should never have been one. A value with
/// digits beyond the 38th place after the point is rounded there, to
/// even. NotFinite for a NaN or an infinity; Overflow from 10^38 up.
pub fn from_f64(x: f64) -> Result[Decimal, Error] {
    if math.is_nan(x) || math.is_inf(x) { return Err(Error.NotFinite) }
    var text = float_digits(x, 16)
    for p in 0..16 {
        let t = float_digits(x, p)
        if (strings.parse_float(t) or 0.0) == x {
            text = t
            break
        }
    }
    return parse_rounding(text, true)
}

// ---------------------------------------------------------------------
// Text

/// The Decimal a text names: an optional sign, digits with an optional
/// point among them, and an optional exponent, `e` or `E` with its own
/// sign: "19.99", "-0.5", ".5", "5.", "1.5e3", "25E-4". The scale is
/// the number of digits written after the point, less the exponent,
/// and not below zero: "1.50" has scale 2, "1.5e3" is 1500. The
/// reading is exact: a number that needs more than 38 digits, or more
/// than 38 after the point that are not zeros, is Overflow, not
/// rounded. Nothing else is taken: no spaces, no thousands separators,
/// no comma for the point, no "inf" or "nan".
pub fn parse(s: string) -> Result[Decimal, Error] {
    return parse_rounding(s, false)
}

// No number fits whose exponent, or whose count of digits, reaches
// this: the counters stop there, so that no text overflows them.
let exponent_cap: int = 100000

fn parse_rounding(s: string, round: bool) -> Result[Decimal, Error] {
    var i: size = 0
    let n = s.len()
    var neg = false
    if i < n && (s[i] == '-' || s[i] == '+') {
        neg = s[i] == '-'
        i += 1
    }
    // The coefficient: its first 38 digits past the leading zeros, how
    // many more there were, and whether any of those was not a zero.
    var coeff: u128 = 0
    var kept: int = 0
    var dropped: int = 0
    var dropped_nonzero = false
    var first_dropped: u8 = 0
    var frac: int = 0
    var seen_point = false
    var digits: size = 0
    while i < n {
        let b = s[i]
        if b == '.' {
            if seen_point { return Err(Error.Syntax(i)) }
            seen_point = true
            i += 1
            continue
        }
        if b < '0' || b > '9' { break }
        digits += 1
        if seen_point && frac < exponent_cap { frac += 1 }
        if kept < 38 && (kept > 0 || b != '0') {
            coeff = coeff * 10 + u128(b - '0')
            kept += 1
        } else if kept == 38 {
            if dropped == 0 {
                first_dropped = b - '0'
            } else if b != '0' {
                dropped_nonzero = true
            }
            if dropped < exponent_cap { dropped += 1 }
        }
        i += 1
    }
    if digits == 0 { return Err(Error.Syntax(i)) }
    var exp: int = 0
    if i < n && (s[i] == 'e' || s[i] == 'E') {
        i += 1
        var exp_neg = false
        if i < n && (s[i] == '-' || s[i] == '+') {
            exp_neg = s[i] == '-'
            i += 1
        }
        let start = i
        while i < n && s[i] >= '0' && s[i] <= '9' {
            // Past the cap the number cannot fit: stop counting, keep
            // reading.
            if exp < exponent_cap { exp = exp * 10 + int(s[i] - '0') }
            i += 1
        }
        if i == start { return Err(Error.Syntax(i)) }
        if exp_neg { exp = -exp }
    }
    if i != n { return Err(Error.Syntax(i)) }
    if coeff == 0 { return Ok(zero_at(frac - exp)) }
    if frac >= exponent_cap || dropped >= exponent_cap || exp >= exponent_cap || exp <= -exponent_cap {
        // Absurdly long or far: a tiny float rounds to zero, anything
        // else has no exact Decimal.
        if round && exp < 0 { return Ok(zero_at(38)) }
        return Err(Error.Overflow)
    }
    // The value is coeff * 10^(dropped - frac + exp).
    var scale = frac - exp - dropped
    if dropped > 0 {
        // More than 38 digits: only zeros may go, unless rounding.
        if !round && (first_dropped != 0 || dropped_nonzero) { return Err(Error.Overflow) }
        if scale < 0 || scale > 38 { return Err(Error.Overflow) }
        if round {
            var half = -1
            if first_dropped > 5 || (first_dropped == 5 && dropped_nonzero) {
                half = 1
            } else if first_dropped == 5 {
                half = 0
            }
            let exact = first_dropped == 0 && !dropped_nonzero
            if rounds_away(Rounding.HalfEven, coeff & 1 == 1, half, exact, neg) { coeff += 1 }
            if coeff >= limit { return Err(Error.Overflow) }
        }
        return Ok(make(neg, coeff, u32(scale)))
    }
    if scale < 0 {
        // Zeros to add: 1.5e3.
        if scale < -38 { return Err(Error.Overflow) }
        let c = u128.checked_mul(coeff, pow10[size(-scale)]) or return Err(Error.Overflow)
        if c >= limit { return Err(Error.Overflow) }
        return Ok(make(neg, c, 0))
    }
    // Digits past the 38th place: zeros go, the rest is too fine.
    while scale > 38 {
        if coeff % 10 != 0 {
            if !round { return Err(Error.Overflow) }
            if scale - 38 > 38 { return Ok(zero_at(38)) }
            return Ok(make(neg, round_div(coeff, pow10[size(scale - 38)], neg, Rounding.HalfEven), 38))
        }
        coeff = coeff / 10
        scale -= 1
    }
    return Ok(make(neg, coeff, u32(scale)))
}

// Zero written with this many digits after the point, within 0 to 38.
fn zero_at(scale: int) -> Decimal {
    if scale < 0 { return make(false, 0, 0) }
    if scale > 38 { return make(false, 0, 38) }
    return make(false, 0, u32(scale))
}

/// d in plain digits, with exactly its scale after the point: "19.99",
/// "-0.50", "1500". What an f-string prints for `{d}`, and what parse
/// reads back to the same number and scale.
pub fn (d: Decimal) format() -> string {
    let digits = f"{d.coeff}"
    let s = size(d.scale)
    var sb = strbuf()
    if d.neg { sb.push_byte('-') }
    if s == 0 {
        sb.push(digits)
        return sb.into_string()
    }
    if digits.len() <= s {
        sb.push("0.")
        for _ in digits.len()..s { sb.push_byte('0') }
        sb.push(digits)
    } else {
        sb.push(digits[..digits.len() - s])
        sb.push_byte('.')
        sb.push(digits[digits.len() - s..])
    }
    return sb.into_string()
}

/// d in scientific notation: one digit, the point, the rest of the
/// coefficient, then `E` and the exponent with its sign: 123.450 is
/// "1.23450E+2" and 0.00015 is "1.5E-4". Every digit of the
/// coefficient is written, so parse reads back the same value. Zero
/// is "0E-2" at scale 2.
pub fn (d: Decimal) to_scientific() -> string {
    let digits = f"{d.coeff}"
    var sb = strbuf()
    if d.neg { sb.push_byte('-') }
    sb.push(digits[..1])
    if digits.len() > 1 {
        sb.push_byte('.')
        sb.push(digits[1..])
    }
    let exp = int(digits.len()) - 1 - int(d.scale)
    if exp < 0 {
        sb.push(f"E-{-exp}")
    } else {
        sb.push(f"E+{exp}")
    }
    return sb.into_string()
}
