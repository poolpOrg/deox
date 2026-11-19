// Mathematics: the floating-point functions of the C library on f64,
// which follow IEEE 754 and answer NaN or an infinity instead of
// failing, a few integer helpers, and bit counts.
//
//   math.sqrt(2.0)
//   math.imax(a, b)
//   math.pi

/// The square root of x; NaN for a negative x.
@builtin pub fn sqrt(x: f64) -> f64
/// x raised to the power y. pow(x, 0.0) is 1 for every x, and a
/// negative x with a y that is not a whole number gives NaN.
@builtin pub fn pow(x: f64, y: f64) -> f64
/// x without its sign. For an int, iabs.
@builtin pub fn abs(x: f64) -> f64
/// The largest whole number not above x: floor(-2.7) is -3.
@builtin pub fn floor(x: f64) -> f64
/// The smallest whole number not below x: ceil(-2.7) is -2.
@builtin pub fn ceil(x: f64) -> f64
/// The whole number nearest x, halves away from zero: round(2.5) is 3
/// and round(-2.5) is -3.
@builtin pub fn round(x: f64) -> f64
/// The sine of x, x in radians.
@builtin pub fn sin(x: f64) -> f64
/// The cosine of x, x in radians.
@builtin pub fn cos(x: f64) -> f64
/// The tangent of x, x in radians.
@builtin pub fn tan(x: f64) -> f64
/// The angle in radians of the point (x, y) from the positive x axis,
/// within -pi..=pi. The first argument is y.
@builtin pub fn atan2(y: f64, x: f64) -> f64
/// e raised to the power x.
@builtin pub fn exp(x: f64) -> f64
/// The natural logarithm of x; negative infinity for 0, NaN for a
/// negative x.
@builtin pub fn log(x: f64) -> f64
/// The base-2 logarithm of x; negative infinity for 0, NaN for a
/// negative x.
@builtin pub fn log2(x: f64) -> f64
/// The smaller of x and y; when one is NaN, the other. For ints, imin.
@builtin pub fn fmin(x: f64, y: f64) -> f64
/// The larger of x and y; when one is NaN, the other. For ints, imax.
@builtin pub fn fmax(x: f64, y: f64) -> f64
/// x without its fraction, rounding toward zero: trunc(-2.7) is -2.
@builtin pub fn trunc(x: f64) -> f64
/// The cube root of x, defined for a negative x too: cbrt(-8.0) is -2.
@builtin pub fn cbrt(x: f64) -> f64
/// The square root of x*x + y*y, computed without overflowing in the
/// squares.
@builtin pub fn hypot(x: f64, y: f64) -> f64
/// The remainder of x / y with the sign of x, as C's fmod; `%` is for integers.
@builtin pub fn fmod(x: f64, y: f64) -> f64
/// The angle in radians whose sine is x, within -pi/2..=pi/2; NaN for
/// x outside -1..=1.
@builtin pub fn asin(x: f64) -> f64
/// The angle in radians whose cosine is x, within 0..=pi; NaN for x
/// outside -1..=1.
@builtin pub fn acos(x: f64) -> f64
/// The angle in radians whose tangent is x, within -pi/2..=pi/2.
@builtin pub fn atan(x: f64) -> f64
/// The hyperbolic sine of x.
@builtin pub fn sinh(x: f64) -> f64
/// The hyperbolic cosine of x.
@builtin pub fn cosh(x: f64) -> f64
/// The hyperbolic tangent of x.
@builtin pub fn tanh(x: f64) -> f64
/// The base-10 logarithm of x; negative infinity for 0, NaN for a
/// negative x.
@builtin pub fn log10(x: f64) -> f64
/// 2 raised to the power x.
@builtin pub fn exp2(x: f64) -> f64
/// A not-a-number value. It is unequal to everything, itself included:
/// test for one with is_nan.
@builtin pub fn nan() -> f64
/// Positive infinity; 0.0 - inf() is the negative one.
@builtin pub fn inf() -> f64
/// The ratio of a circle's circumference to its diameter.
pub let pi = 3.141592653589793
/// The base of the natural logarithm.
pub let e = 2.718281828459045

/// Whether x is not a number.
pub fn is_nan(x: f64) -> bool {
    return x != x
}

/// Whether x is positive or negative infinity.
pub fn is_inf(x: f64) -> bool {
    return x == inf() || x == 0.0 - inf()
}

/// x held within lo..=hi.
pub fn fclamp(x: f64, lo: f64, hi: f64) -> f64 {
    return fmin(fmax(x, lo), hi)
}

// Integers.

/// The smaller of a and b.
pub fn imin(a: int, b: int) -> int {
    return if a < b { a } else { b }
}

/// The larger of a and b.
pub fn imax(a: int, b: int) -> int {
    return if a > b { a } else { b }
}

/// |n|; traps on the minimum, as negation does.
pub fn iabs(n: int) -> int {
    return if n < 0 { 0 - n } else { n }
}

/// n held within lo..=hi.
pub fn clamp(n: int, lo: int, hi: int) -> int {
    return imin(imax(n, lo), hi)
}

/// The greatest common divisor, never negative; gcd(0, 0) is 0.
pub fn gcd(a: int, b: int) -> int {
    var x = iabs(a)
    var y = iabs(b)
    while y != 0 {
        let t = x % y
        x = y
        y = t
    }
    return x
}

/// The least common multiple; 0 when either is 0.
pub fn lcm(a: int, b: int) -> int {
    if a == 0 || b == 0 { return 0 }
    return iabs(a / gcd(a, b) * b)
}

/// base to the power exp, exp not negative; traps on overflow.
pub fn ipow(base: int, exp: int) -> int {
    assert(exp >= 0, "math.ipow needs a non-negative exponent")
    var result = 1
    var b = base
    var e = exp
    while e > 0 {
        if e % 2 == 1 { result *= b }
        e /= 2
        if e > 0 { b *= b }
    }
    return result
}

/// The number of one bits in x.
@builtin pub fn popcount(x: u64) -> int
/// The number of zero bits above the highest one bit of x as 64 bits;
/// 64 for 0.
@builtin pub fn leading_zeros(x: u64) -> int
/// The number of zero bits below the lowest one bit of x; 64 for 0.
@builtin pub fn trailing_zeros(x: u64) -> int
