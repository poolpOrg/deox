// A dependency of the coverage fixture: counted only under -coverpkg.
// The comments are read by the Go test, as in fix.aj.

/// The larger of two values. The fixture's tests instantiate it for
/// int, taking the first return, and for string, taking the second: one
/// set of counters serves both.
pub fn largest[T: ordered + copyable](a: T, b: T) -> T {
    if a < b {  // cov: +1
        return b.copy()  // cov: +1
    }
    return a.copy()  // cov: +1
}

/// A generic function nothing instantiates: no C is generated for it,
/// and it is listed as not run all the same.
pub fn never[T](x: own T) -> T {
    return x  // cov: -1
}

/// A plain function the tests do not reach.
pub fn idle(x: int) -> int {
    return x + 1  // cov: -1
}
