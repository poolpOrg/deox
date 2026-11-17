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
/// The not-a-number and infinity values.
@builtin pub fn nan() -> f64
@builtin pub fn inf() -> f64
pub let pi = 3.141592653589793
pub let e = 2.718281828459045
