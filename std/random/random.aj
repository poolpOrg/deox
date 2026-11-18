// Pseudo-random numbers: a seeded generator (xoshiro256**) that is
// deterministic from its seed, and entropy from the operating system
// to seed it when reproducibility is not wanted.

/// A generator; copy it to fork the sequence.
@copyable
pub struct Rng {
    s0: u64
    s1: u64
    s2: u64
    s3: u64
}

/// Random bits from the operating system.
@builtin pub fn entropy() -> u64

/// A generator whose sequence is fixed by s.
@builtin pub fn seed(s: u64) -> Rng

/// A generator seeded from the operating system.
pub fn new() -> Rng {
    return seed(entropy())
}

/// The next 64 random bits.
@builtin pub fn (r: inout Rng) next() -> u64

/// A number in 0..n; n must be positive.
pub fn (r: inout Rng) below(n: int) -> int {
    assert(n > 0, "random.below needs a positive bound")
    return int(r.next() % u64(n))
}

/// A number in lo..hi; hi must be above lo.
pub fn (r: inout Rng) between(lo: int, hi: int) -> int {
    assert(hi > lo, "random.between needs lo < hi")
    return lo + r.below(hi - lo)
}

/// A number in [0, 1).
pub fn (r: inout Rng) float() -> f64 {
    return f64(r.next() >> 11) * (1.0 / 9007199254740992.0)
}

/// True with probability p.
pub fn (r: inout Rng) chance(p: f64) -> bool {
    return r.float() < p
}

/// Puts xs in a uniformly random order.
pub fn (r: inout Rng) shuffle[T](xs: inout List[T]) {
    var i = xs.len()
    while i > 1 {
        let j = size(r.below(int(i)))
        i -= 1
        xs.swap(i, j)
    }
}

/// A uniformly chosen element of xs, or None when it is empty.
pub fn (r: inout Rng) pick[T](xs: List[T]) -> borrow Option[T] from xs {
    if xs.len() == 0 { return None }
    return xs.get(size(r.below(int(xs.len()))))
}
