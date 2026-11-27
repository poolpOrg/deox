// Pseudo-random numbers: a seeded generator (xoshiro256**) that is
// deterministic from its seed, and entropy from the operating system
// to seed it when reproducibility is not wanted.
//
//   mut r = random.new()
//   r.below(6)                     // 0 to 5
//   mut same = random.seed(42)     // the same sequence every run
//
// A generator is not cryptographic. Whoever sees some of its output
// can work out the rest, and one from `new` holds 64 bits of entropy
// however many bytes are drawn from it. Keys, nonces, salts, tokens,
// session and password-reset identifiers and anything else an
// attacker must not guess come from `rand`, which takes every byte
// from the operating system. The two functions here that take no
// generator, `uuid` and `entropy_bytes`, do the same.
import "math"
import "rand"
import "strings"

/// A generator; copy it to fork the sequence.
@copyable
pub struct Rng {
    s0: u64
    s1: u64
    s2: u64
    s3: u64
}

/// Random bits from the operating system's cryptographic generator;
/// the program ends with the reason if the system gives none.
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
    mut i = xs.len()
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

/// A normally distributed number with mean 0 and deviation 1.
pub fn (r: inout Rng) gaussian() -> f64 {
    mut u1 = r.float()
    while u1 == 0.0 { u1 = r.float() }
    let u2 = r.float()
    return math.sqrt(-2.0 * math.log(u1)) * math.cos(2.0 * math.pi * u2)
}

/// n random bytes from the generator.
pub fn (r: inout Rng) bytes(n: size) -> bytes {
    mut sb = strbuf()
    mut left = n
    while left > 0 {
        mut word = r.next()
        mut k: size = 0
        while k < 8 && left > 0 {
            sb.push_byte(u8.truncate(word))
            word >>= 8
            left -= 1
            k += 1
        }
    }
    return strings.to_bytes(sb.into_string())
}

/// n bytes from the operating system's cryptographic generator, every
/// one of them: `rand.bytes` as bytes.
pub fn entropy_bytes(n: size) -> bytes {
    return strings.to_bytes(rand.bytes(n))
}

let hexdigits = "0123456789abcdef"

/// A version 4 UUID from the generator, such as
/// 7f1e9c3a-4b2d-4e8f-9a1c-0d2e3f4a5b6c.
pub fn (r: inout Rng) uuid() -> string {
    return uuid_of(r.bytes(16))
}

// The version 4 UUID of 16 random bytes: the version in the high half
// of the seventh, the variant in the top two bits of the ninth, and
// the other 122 bits as they came.
fn uuid_of(raw: bytes) -> string {
    mut sb = strbuf()
    for i in 0..raw.len() {
        mut b = raw[i]
        if i == 6 { b = (b & 0x0F) | 0x40 }
        if i == 8 { b = (b & 0x3F) | 0x80 }
        if i == 4 || i == 6 || i == 8 || i == 10 { sb.push("-") }
        sb.push_byte(hexdigits[size(b >> 4)])
        sb.push_byte(hexdigits[size(b & 0x0F)])
    }
    return sb.into_string()
}

/// A version 4 UUID whose 122 random bits come from the operating
/// system's cryptographic generator: as hard to guess as a UUID can
/// be.
pub fn uuid() -> string {
    return uuid_of(strings.to_bytes(rand.bytes(16)))
}
