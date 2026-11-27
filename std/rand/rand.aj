// Cryptographic randomness: bytes and numbers from the operating
// system's generator, for keys, nonces, salts, tokens and anything
// else an attacker must not guess.
//
//   let key = rand.bytes(32)
//   let token = rand.hex(16)             // 32 hex digits
//   let n = rand.below(6)                // 0 to 5, each as likely
//   let id = rand.uint64()
//
//   mut salt = [16]u8{}
//   rand.fill(&salt)
//
// Every byte is the kernel's: getrandom(2) on Linux, with /dev/urandom
// for a kernel too old to have it, and arc4random_buf on macOS and the
// BSDs. Nothing in the program is seeded and nothing makes the output
// repeat. On Linux a request of up to 64 bytes is served from a page
// of the kernel's bytes that each thread keeps, a system call for
// every thousand bytes instead of one for each request: a byte is
// zeroed in the page as it is handed out, and the kernel empties the
// page in a child of fork, so a child never draws what its parent
// drew.
//
// It cannot fail in a way the caller sees. If the operating system
// gives no random bytes the program ends with a message that says so:
// there is no fallback to the clock or to a seeded generator, because
// a key made from a weak source is worse than no key.
//
// It is not for simulations, games, shuffles in tests or anything that
// wants a sequence it can replay: that is `random`, a seeded generator
// that is faster per number and must never make a secret.
import "io"

/// n bytes from the operating system's cryptographic generator, as a
/// string of exactly n bytes: any byte values, not text.
@builtin pub fn bytes(n: size) -> string

/// Fills an array of bytes of any length with random bytes.
pub fn fill[N: size](buf: inout [N]u8) {
    let b = bytes(buf.len())
    for i in 0..buf.len() { buf[i] = b[i] }
}

/// 32 random bits.
pub fn uint32() -> u32 {
    let b = bytes(4)
    return (u32(b[0]) << 24) | (u32(b[1]) << 16) | (u32(b[2]) << 8) | u32(b[3])
}

/// 64 random bits.
pub fn uint64() -> u64 {
    return word(bytes(8))
}

/// A number in 0..n, every one equally likely; n must be positive.
/// There is no modulo bias: a draw that would favour the small
/// numbers is thrown away and taken again.
pub fn below(n: u64) -> u64 {
    assert(n > 0, "rand.below needs a positive bound")
    let extra = surplus(n)
    loop {
        // Several draws at once: one is enough nearly always, and
        // never fewer than half are kept.
        let b = bytes(32)
        for i in 0..size(4) {
            let x = word(b[8 * i..8 * i + 8])
            if x >= extra { return x % n }
        }
    }
}

/// n random bytes as 2n lowercase hex digits: a token that is safe
/// to print, put in a URL or use as a file name.
pub fn hex(n: size) -> string {
    let digits = "0123456789abcdef"
    let b = bytes(n)
    mut sb = strbuf()
    for i in 0..n {
        sb.push_byte(digits[size(b[i] >> 4)])
        sb.push_byte(digits[size(b[i] & 15)])
    }
    return sb.into_string()
}

/// The generator as an io.Reader, for code that takes its randomness
/// from one. It never ends and never fails: every read returns
/// exactly as many bytes as were asked for, so read a counted number
/// and do not hand it to `io.read_all`.
pub struct Reader { }

/// A Reader over the operating system's generator. All Readers are the
/// same one: there is nothing to seed or to share.
pub fn reader() -> Reader {
    return Reader{}
}

/// max random bytes, as the io.Reader interface spells it.
pub fn (r: inout Reader) read(max: size) -> Result[string, io.Error] {
    return Ok(bytes(max))
}

// 2^64 mod n: how many of the 2^64 draws are left over when they are
// dealt out evenly to the n results. Throwing the draws below it away
// leaves a whole number of n's, so that `x % n` favours nothing.
fn surplus(n: u64) -> u64 {
    // 2^64 - n is the same modulo n and fits in 64 bits.
    return u64.wrapping_sub(0, n) % n
}

// The eight bytes of b as a number.
fn word(b: string) -> u64 {
    mut x: u64 = 0
    for i in 0..size(8) { x = (x << 8) | u64(b[i]) }
    return x
}
