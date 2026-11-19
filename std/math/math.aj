/// Floating-point functions from the C library, inlined by the backend.
@builtin pub fn sqrt(x: f64) -> f64
@builtin pub fn pow(x: f64, y: f64) -> f64
@builtin pub fn abs(x: f64) -> f64
@builtin pub fn floor(x: f64) -> f64
@builtin pub fn ceil(x: f64) -> f64
@builtin pub fn round(x: f64) -> f64
@builtin pub fn sin(x: f64) -> f64
@builtin pub fn cos(x: f64) -> f64
@builtin pub fn tan(x: f64) -> f64
@builtin pub fn atan2(y: f64, x: f64) -> f64
@builtin pub fn exp(x: f64) -> f64
@builtin pub fn log(x: f64) -> f64
@builtin pub fn log2(x: f64) -> f64
@builtin pub fn fmin(x: f64, y: f64) -> f64
@builtin pub fn fmax(x: f64, y: f64) -> f64
@builtin pub fn trunc(x: f64) -> f64
@builtin pub fn cbrt(x: f64) -> f64
@builtin pub fn hypot(x: f64, y: f64) -> f64
/// The remainder of x / y with the sign of x, as C's fmod; `%` is for integers.
@builtin pub fn fmod(x: f64, y: f64) -> f64
@builtin pub fn asin(x: f64) -> f64
@builtin pub fn acos(x: f64) -> f64
@builtin pub fn atan(x: f64) -> f64
@builtin pub fn sinh(x: f64) -> f64
@builtin pub fn cosh(x: f64) -> f64
@builtin pub fn tanh(x: f64) -> f64
@builtin pub fn log10(x: f64) -> f64
@builtin pub fn exp2(x: f64) -> f64
/// The not-a-number and infinity values.
@builtin pub fn nan() -> f64
@builtin pub fn inf() -> f64
pub let pi = 3.141592653589793
pub let e = 2.718281828459045

/// Whether x is not a number, or is infinite.
pub fn is_nan(x: f64) -> bool {
    return x != x
}

pub fn is_inf(x: f64) -> bool {
    return x == inf() || x == 0.0 - inf()
}

/// x held within lo..=hi.
pub fn fclamp(x: f64, lo: f64, hi: f64) -> f64 {
    return fmin(fmax(x, lo), hi)
}

// Integers.

pub fn imin(a: int, b: int) -> int {
    return if a < b { a } else { b }
}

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

/// The number of one bits, and of leading and trailing zero bits, in
/// a 64-bit value; the zero bits of 0 are 64.
@builtin pub fn popcount(x: u64) -> int
@builtin pub fn leading_zeros(x: u64) -> int
@builtin pub fn trailing_zeros(x: u64) -> int
