// scrypt (RFC 7914): a memory-hard function for deriving a key from a
// password.
//
//   let salt = rand.bytes(16)
//   let key = scrypt.derive(password, salt, 32768, 8, 1, 32)?   // N = 2^15, r = 8, p = 1: 32 MiB
//
// To store and check the passwords of users, use `password`, which
// hashes with Argon2id and still verifies the scrypt hashes an
// application already holds. This package is the function itself, for
// a key derived from a passphrase or for a file format or protocol
// that names scrypt and its parameters.
//
// The cost is three numbers. N, a power of two, is the number of
// blocks of memory that are filled and then read back in an order the
// password decides; r is the size of a block in units of 128 bytes; p
// is how many times the whole is run. A call needs 128 * r * N bytes,
// 32 MiB at N = 32768 and r = 8, and time in proportion to N * r * p.
// Raise N to raise the cost; r = 8 and p = 1 are the usual choice.
//
// A parameter out of range is an error value: N a power of two above
// 1 and below 2^(16 r), r and p at least 1 with r * p below 2^30, an
// output of 1 to 32 * (2^32 - 1) bytes. So is a request for more
// memory than a cap, since the parameters may come from a file or a
// peer: `derive` refuses beyond `default_max_memory`, a little over
// 1 GiB, and `derive_within` takes the cap as an argument, to raise it
// or to lower it.
//
// It is PBKDF2-HMAC-SHA256 around the mixing function ROMix, whose
// core is eight rounds of Salsa20. The p runs are computed one after
// the other over the same memory, not in parallel.
//
// Timing: the Salsa20 core is additions, rotations and xors, with no
// branch or index that depends on data. ROMix reads its memory at
// addresses derived from the password: that is the design, as in
// Argon2d, and what makes the function memory-hard. What is wiped
// before a call returns: the whole memory and the working blocks.
// What is not: the password, the salt and the key, which are strings
// and immutable, and the block that PBKDF2 expands the password into,
// which is a string too.
import "pbkdf2"
import "sha256"
import "subtle"

/// The most memory `derive` will use, in bytes: 1 GiB and 1 MiB, which
/// is room for N = 2^20 at r = 8, the largest parameters in common
/// use, and nothing beyond. `derive_within` takes another cap.
pub let default_max_memory: size = 1025 << 20

/// What can be wrong with a request.
pub enum Error {
    /// N is not a power of two above 1, or is not below 2^(16 r).
    Cost(n: size, r: size)
    /// r is zero.
    BlockSize
    /// p is zero, or r * p is 2^30 or more.
    Parallelism(r: size, p: size)
    /// An output of zero bytes, or of more than 32 * (2^32 - 1).
    OutputLength(got: size)
    /// The parameters need `needed` bytes of memory, more than the
    /// cap `max`.
    Memory(needed: size, max: size)
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        Cost(n, r)          => f"scrypt: N = {n} is not a power of two above 1 and below 2^(16 r), with r = {r}"
        BlockSize           => "scrypt: r is zero"
        Parallelism(r, p)   => f"scrypt: r = {r} and p = {p}, where p is at least 1 and r * p is below 1073741824"
        OutputLength(got)   => f"scrypt: an output of {got} bytes, where 1 to 137438953440 can be asked for"
        Memory(needed, max) => f"scrypt: the parameters need {needed} bytes of memory, and the cap is {max}"
    }
}

/// The bytes of memory a call with these parameters allocates:
/// 128 r (N + 2 + 2 p), for the table of N blocks, two working blocks
/// and the p blocks before and after mixing; saturating at the largest
/// size.
pub fn memory(n: size, r: size, p: size) -> size {
    let block = size.saturating_mul(128, r)
    let blocks = size.saturating_add(size.saturating_add(n, 2), size.saturating_mul(2, p))
    return size.saturating_mul(block, blocks)
}

/// Whether the parameters and an output of `len` bytes are in range
/// and need no more than max_memory bytes, without computing anything:
/// what `derive_within` checks first.
pub fn check(n: size, r: size, p: size, len: size, max_memory: size) -> Result[(), Error] {
    if r == 0 { return Err(Error.BlockSize) }
    if p == 0 || r > 0x3FFF_FFFF || p > 0x3FFF_FFFF || r * p >= 0x4000_0000 { return Err(Error.Parallelism(r: r, p: p)) }
    if n < 2 || n & (n - 1) != 0 { return Err(Error.Cost(n: n, r: r)) }
    // N must fit the 16 r bytes the index is read from.
    if r < 4 && n >= size(1) << (16 * r) { return Err(Error.Cost(n: n, r: r)) }
    if len == 0 || len > 32 * 0xFFFF_FFFF { return Err(Error.OutputLength(got: len)) }
    let needed = memory(n, r, p)
    if needed > max_memory { return Err(Error.Memory(needed: needed, max: max_memory)) }
    return Ok(())
}

// salsa is the Salsa20 core of eight rounds over sixteen words, in
// place: the rounds over locals, then the input added back.
fn salsa(b: inout [16]u32) {
    // generated: the rounds of Salsa20/8 (scripts/hashgen/gen_scrypt.py)
    var x0 = b[0]
    var x1 = b[1]
    var x2 = b[2]
    var x3 = b[3]
    var x4 = b[4]
    var x5 = b[5]
    var x6 = b[6]
    var x7 = b[7]
    var x8 = b[8]
    var x9 = b[9]
    var x10 = b[10]
    var x11 = b[11]
    var x12 = b[12]
    var x13 = b[13]
    var x14 = b[14]
    var x15 = b[15]
    var t: u32 = 0
    // Rounds 1 and 2.
    t = u32.wrapping_add(x0, x12)
    x4 = x4 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x4, x0)
    x8 = x8 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x8, x4)
    x12 = x12 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x12, x8)
    x0 = x0 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x5, x1)
    x9 = x9 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x9, x5)
    x13 = x13 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x13, x9)
    x1 = x1 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x1, x13)
    x5 = x5 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x10, x6)
    x14 = x14 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x14, x10)
    x2 = x2 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x2, x14)
    x6 = x6 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x6, x2)
    x10 = x10 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x15, x11)
    x3 = x3 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x3, x15)
    x7 = x7 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x7, x3)
    x11 = x11 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x11, x7)
    x15 = x15 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x0, x3)
    x1 = x1 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x1, x0)
    x2 = x2 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x2, x1)
    x3 = x3 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x3, x2)
    x0 = x0 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x5, x4)
    x6 = x6 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x6, x5)
    x7 = x7 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x7, x6)
    x4 = x4 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x4, x7)
    x5 = x5 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x10, x9)
    x11 = x11 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x11, x10)
    x8 = x8 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x8, x11)
    x9 = x9 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x9, x8)
    x10 = x10 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x15, x14)
    x12 = x12 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x12, x15)
    x13 = x13 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x13, x12)
    x14 = x14 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x14, x13)
    x15 = x15 ^ ((t << 18) | (t >> 14))
    // Rounds 3 and 4.
    t = u32.wrapping_add(x0, x12)
    x4 = x4 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x4, x0)
    x8 = x8 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x8, x4)
    x12 = x12 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x12, x8)
    x0 = x0 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x5, x1)
    x9 = x9 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x9, x5)
    x13 = x13 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x13, x9)
    x1 = x1 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x1, x13)
    x5 = x5 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x10, x6)
    x14 = x14 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x14, x10)
    x2 = x2 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x2, x14)
    x6 = x6 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x6, x2)
    x10 = x10 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x15, x11)
    x3 = x3 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x3, x15)
    x7 = x7 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x7, x3)
    x11 = x11 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x11, x7)
    x15 = x15 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x0, x3)
    x1 = x1 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x1, x0)
    x2 = x2 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x2, x1)
    x3 = x3 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x3, x2)
    x0 = x0 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x5, x4)
    x6 = x6 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x6, x5)
    x7 = x7 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x7, x6)
    x4 = x4 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x4, x7)
    x5 = x5 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x10, x9)
    x11 = x11 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x11, x10)
    x8 = x8 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x8, x11)
    x9 = x9 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x9, x8)
    x10 = x10 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x15, x14)
    x12 = x12 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x12, x15)
    x13 = x13 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x13, x12)
    x14 = x14 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x14, x13)
    x15 = x15 ^ ((t << 18) | (t >> 14))
    // Rounds 5 and 6.
    t = u32.wrapping_add(x0, x12)
    x4 = x4 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x4, x0)
    x8 = x8 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x8, x4)
    x12 = x12 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x12, x8)
    x0 = x0 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x5, x1)
    x9 = x9 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x9, x5)
    x13 = x13 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x13, x9)
    x1 = x1 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x1, x13)
    x5 = x5 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x10, x6)
    x14 = x14 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x14, x10)
    x2 = x2 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x2, x14)
    x6 = x6 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x6, x2)
    x10 = x10 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x15, x11)
    x3 = x3 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x3, x15)
    x7 = x7 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x7, x3)
    x11 = x11 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x11, x7)
    x15 = x15 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x0, x3)
    x1 = x1 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x1, x0)
    x2 = x2 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x2, x1)
    x3 = x3 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x3, x2)
    x0 = x0 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x5, x4)
    x6 = x6 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x6, x5)
    x7 = x7 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x7, x6)
    x4 = x4 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x4, x7)
    x5 = x5 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x10, x9)
    x11 = x11 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x11, x10)
    x8 = x8 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x8, x11)
    x9 = x9 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x9, x8)
    x10 = x10 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x15, x14)
    x12 = x12 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x12, x15)
    x13 = x13 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x13, x12)
    x14 = x14 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x14, x13)
    x15 = x15 ^ ((t << 18) | (t >> 14))
    // Rounds 7 and 8.
    t = u32.wrapping_add(x0, x12)
    x4 = x4 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x4, x0)
    x8 = x8 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x8, x4)
    x12 = x12 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x12, x8)
    x0 = x0 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x5, x1)
    x9 = x9 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x9, x5)
    x13 = x13 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x13, x9)
    x1 = x1 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x1, x13)
    x5 = x5 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x10, x6)
    x14 = x14 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x14, x10)
    x2 = x2 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x2, x14)
    x6 = x6 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x6, x2)
    x10 = x10 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x15, x11)
    x3 = x3 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x3, x15)
    x7 = x7 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x7, x3)
    x11 = x11 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x11, x7)
    x15 = x15 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x0, x3)
    x1 = x1 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x1, x0)
    x2 = x2 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x2, x1)
    x3 = x3 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x3, x2)
    x0 = x0 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x5, x4)
    x6 = x6 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x6, x5)
    x7 = x7 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x7, x6)
    x4 = x4 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x4, x7)
    x5 = x5 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x10, x9)
    x11 = x11 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x11, x10)
    x8 = x8 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x8, x11)
    x9 = x9 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x9, x8)
    x10 = x10 ^ ((t << 18) | (t >> 14))
    t = u32.wrapping_add(x15, x14)
    x12 = x12 ^ ((t << 7) | (t >> 25))
    t = u32.wrapping_add(x12, x15)
    x13 = x13 ^ ((t << 9) | (t >> 23))
    t = u32.wrapping_add(x13, x12)
    x14 = x14 ^ ((t << 13) | (t >> 19))
    t = u32.wrapping_add(x14, x13)
    x15 = x15 ^ ((t << 18) | (t >> 14))
    b[0] = u32.wrapping_add(b[0], x0)
    b[1] = u32.wrapping_add(b[1], x1)
    b[2] = u32.wrapping_add(b[2], x2)
    b[3] = u32.wrapping_add(b[3], x3)
    b[4] = u32.wrapping_add(b[4], x4)
    b[5] = u32.wrapping_add(b[5], x5)
    b[6] = u32.wrapping_add(b[6], x6)
    b[7] = u32.wrapping_add(b[7], x7)
    b[8] = u32.wrapping_add(b[8], x8)
    b[9] = u32.wrapping_add(b[9], x9)
    b[10] = u32.wrapping_add(b[10], x10)
    b[11] = u32.wrapping_add(b[11], x11)
    b[12] = u32.wrapping_add(b[12], x12)
    b[13] = u32.wrapping_add(b[13], x13)
    b[14] = u32.wrapping_add(b[14], x14)
    b[15] = u32.wrapping_add(b[15], x15)
    // end of generated
}

// block_mix is BlockMix of the RFC over 2 r blocks of sixteen words in
// m: the input is the block of words at `a`, xored with the one at
// `b` when `with` is set, and the output goes to `dst`. Each of the
// 2 r blocks is xored into a running state that goes through the
// Salsa20 core; the states come out with the even ones first and the
// odd ones after.
fn block_mix(m: inout List[u32], a: size, b: size, with: bool, dst: size, r: size) {
    var x = [16]u32{}
    let last = 16 * (2 * r - 1)
    if with {
        for k in 0..size(16) { x[k] = m[a + last + k] ^ m[b + last + k] }
    } else {
        for k in 0..size(16) { x[k] = m[a + last + k] }
    }
    for i in 0..2 * r {
        let at = 16 * i
        if with {
            for k in 0..size(16) { x[k] = x[k] ^ m[a + at + k] ^ m[b + at + k] }
        } else {
            for k in 0..size(16) { x[k] = x[k] ^ m[a + at + k] }
        }
        salsa(&x)
        let to = dst + 16 * (if i % 2 == 0 { i / 2 } else { r + i / 2 })
        for k in 0..size(16) { m[to + k] = x[k] }
    }
    subtle.wipe(&x)
}

// ro_mix is ROMix over the block at word `x` of m, whose first n
// blocks are the table V and whose block at `y` is scratch. V is
// filled with the block and its successive mixes, then the block is
// mixed n more times, each time with the entry of V that its own last
// words pick. The result is at the offset returned, x or y.
fn ro_mix(m: inout List[u32], x: size, y: size, n: size, r: size) -> size {
    let w = 32 * r
    for k in 0..w { m[k] = m[x + k] }
    for i in 1..n { block_mix(&m, (i - 1) * w, 0, false, i * w, r) }
    block_mix(&m, (n - 1) * w, 0, false, x, r)
    var from = x
    var to = y
    for _ in 0..n {
        // Integerify: the first word of the last sixteen, modulo N.
        let j = size(m[from + w - 16]) & (n - 1)
        block_mix(&m, from, j * w, true, to, r)
        let t = from
        from = to
        to = t
    }
    return from
}

/// len bytes of key from password and salt by scrypt with the cost N,
/// the block size r and the parallelism p: `scrypt.derive(password,
/// salt, 32768, 8, 1, 32)`. A parameter out of range, or one that
/// needs more than `default_max_memory` bytes, is an error.
pub fn derive(password: string, salt: string, n: size, r: size, p: size, len: size) -> Result[string, Error] {
    return derive_within(password, salt, n, r, p, len, default_max_memory)
}

/// derive with the cap on memory given, in bytes: more than the
/// default for parameters known to be wanted, less for parameters read
/// from somewhere that is not trusted. The call allocates
/// `memory(n, r, p)` bytes.
pub fn derive_within(password: string, salt: string, n: size, r: size, p: size, len: size, max_memory: size) -> Result[string, Error] {
    check(n, r, p, len, max_memory)?
    let w = 32 * r
    // B: p blocks of 128 r bytes from the password and the salt.
    let b = pbkdf2.derive(sha256.hash, password, salt, 1, 128 * r * p) or panic("scrypt: a PBKDF2 output in range")
    // The memory, allocated once: V, the block being mixed and a
    // scratch block.
    var m = List[u32]()
    for _ in 0..(n + 2) * w { m.push(0) }
    let x = n * w
    let y = x + w
    var mixed = strbuf()
    for i in 0..p {
        let at = 128 * r * i
        for k in 0..w {
            let j = at + 4 * k
            m[x + k] = u32(b[j]) | (u32(b[j + 1]) << 8) | (u32(b[j + 2]) << 16) | (u32(b[j + 3]) << 24)
        }
        let out = ro_mix(&m, x, y, n, r)
        for k in 0..w {
            let v = m[out + k]
            mixed.push_byte(u8.truncate(v))
            mixed.push_byte(u8.truncate(v >> 8))
            mixed.push_byte(u8.truncate(v >> 16))
            mixed.push_byte(u8.truncate(v >> 24))
        }
    }
    subtle.wipe_list(&m)
    let salt2 = mixed.into_string()
    let key = pbkdf2.derive(sha256.hash, password, salt2, 1, len) or panic("scrypt: a PBKDF2 output in range")
    return Ok(key)
}
