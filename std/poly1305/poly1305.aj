// Poly1305 (RFC 8439 §2.5): a message authentication code with a
// 16-byte tag under a 32-byte key that is used for one message only.
//
// Most programs do not want this package. Poly1305 is a one-time
// authenticator: a key that authenticates two different messages
// gives away enough to forge tags for any message. A protocol
// therefore derives a fresh key for every message, which is what
// `chacha20poly1305` does, and that package is the one to use to
// encrypt and authenticate data. For a MAC under a long-lived key, use
// `hmac`, or the keyed mode of `blake3`. This package is here for the
// constructions that are specified over Poly1305 itself.
//
//   let tag = poly1305.sum(key, msg)?
//   if poly1305.verify(key, msg, given)? { ... }
//
//   var m = poly1305.new(key)?
//   m.update(head)
//   m.update(tail)
//   let tag = m.sum()
//
// The first half of the key is the point r the message is evaluated at,
// as a polynomial modulo 2^130 - 5, and the second half is added to the
// result. The arithmetic is on three limbs of 44, 44 and 42 bits with
// 128-bit products, and it is written to take the same time whatever
// the key and the message hold: there is no branch on and no table
// indexed by anything derived from them, every operation on them is a
// wrapping addition, a multiplication, a shift by a constant or a mask,
// and the last reduction picks its result with a mask rather than a
// comparison. That holds as far as the processor multiplies in constant
// time, which the common 64-bit ones do. Tags are compared by `verify`
// in time that does not depend on where they differ. The key and the
// state are not wiped from memory.
import "hmac"
import "io"

/// The size of a key in bytes.
pub let key_size: size = 32
/// The size of a tag in bytes.
pub let tag_size: size = 16

/// What can be wrong with a key.
pub enum Error {
    /// The key is not 32 bytes long; `got` is its length.
    KeyLength(got: size)
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        KeyLength(got) => f"a Poly1305 key is {key_size} bytes, not {got}"
    }
}

let mask44: u64 = 0xFFF_FFFF_FFFF
let mask42: u64 = 0x3FF_FFFF_FFFF

// The bit above a full block of sixteen bytes, 2^128, in the top limb.
let high_bit: u64 = 1 << 40

// The eight bytes of s at `at` as a little-endian word.
fn word(s: string, at: size) -> u64 {
    return u64(s[at]) | (u64(s[at + 1]) << 8) | (u64(s[at + 2]) << 16) | (u64(s[at + 3]) << 24) |
        (u64(s[at + 4]) << 32) | (u64(s[at + 5]) << 40) | (u64(s[at + 6]) << 48) | (u64(s[at + 7]) << 56)
}

/// A tag in progress, for a message that arrives in pieces. It is also
/// an io.Writer.
pub struct Mac {
    // The point r, clamped, in limbs of 44, 44 and 42 bits.
    r: [3]u64
    // The accumulator, in the same limbs, each kept below 2^45.
    h: [3]u64
    // The second half of the key, added at the end.
    pad: [2]u64
    // The bytes of the block being filled.
    buf: [16]u8
    held: size
}

/// A fresh authenticator under a 32-byte key. The key must be used for
/// one message only.
pub fn new(key: string) -> Result[Mac, Error] {
    if key.len() != key_size { return Err(Error.KeyLength(got: key.len())) }
    let t0 = word(key, 0)
    let t1 = word(key, 8)
    // The clamp of RFC 8439 §2.5.1, spread over the limbs.
    return Ok(Mac{
        r: [
            t0 & 0xFFC_0FFF_FFFF,
            ((t0 >> 44) | (t1 << 20)) & 0xFFF_FFC0_FFFF,
            (t1 >> 24) & 0x00F_FFFF_FC0F,
        ],
        h: [0, 0, 0],
        pad: [word(key, 16), word(key, 24)],
        buf: [16]u8{},
        held: 0,
    })
}

// absorb adds one block to the accumulator and multiplies by r:
// h = (h + block) * r mod 2^130 - 5. The block is its sixteen bytes as
// two little-endian words, and `high` the bit above them: 2^128 for a
// full block, nothing for the last block of a message, which carries
// its own end marker.
//
// The limbs of h come in below 2^45 and those of r are below 2^44, so
// each of the three sums of products is below 2^95 * 3 and cannot wrap
// its 128 bits; every operation is spelled as a wrapping one all the
// same, so that none of them compiles to an overflow check, which
// would be a branch on secret data.
fn absorb(h: inout [3]u64, r: [3]u64, t0: u64, t1: u64, high: u64) {
    let r0 = r[0]
    let r1 = r[1]
    let r2 = r[2]
    // 2^130 = 5, and the limbs are 2^44 and 2^88 apart: a product that
    // lands on 2^132 is 20 times one on 2^0.
    let s1 = u64.wrapping_mul(r1, 20)
    let s2 = u64.wrapping_mul(r2, 20)
    let h0 = u64.wrapping_add(h[0], t0 & mask44)
    let h1 = u64.wrapping_add(h[1], ((t0 >> 44) | (t1 << 20)) & mask44)
    let h2 = u64.wrapping_add(h[2], ((t1 >> 24) & mask42) | high)
    let d0 = u128.wrapping_add(
        u128.wrapping_add(u128.wrapping_mul(u128(h0), u128(r0)), u128.wrapping_mul(u128(h1), u128(s2))),
        u128.wrapping_mul(u128(h2), u128(s1)),
    )
    var d1 = u128.wrapping_add(
        u128.wrapping_add(u128.wrapping_mul(u128(h0), u128(r1)), u128.wrapping_mul(u128(h1), u128(r0))),
        u128.wrapping_mul(u128(h2), u128(s2)),
    )
    var d2 = u128.wrapping_add(
        u128.wrapping_add(u128.wrapping_mul(u128(h0), u128(r2)), u128.wrapping_mul(u128(h1), u128(r1))),
        u128.wrapping_mul(u128(h2), u128(r0)),
    )
    // A partial reduction: carries up the limbs, and what leaves the
    // top comes back at the bottom five times over.
    var c = u64.truncate(d0 >> 44)
    var n0 = u64.truncate(d0) & mask44
    d1 = u128.wrapping_add(d1, u128(c))
    c = u64.truncate(d1 >> 44)
    var n1 = u64.truncate(d1) & mask44
    d2 = u128.wrapping_add(d2, u128(c))
    c = u64.truncate(d2 >> 42)
    let n2 = u64.truncate(d2) & mask42
    n0 = u64.wrapping_add(n0, u64.wrapping_mul(c, 5))
    c = n0 >> 44
    n0 = n0 & mask44
    n1 = u64.wrapping_add(n1, c)
    h[0] = n0
    h[1] = n1
    h[2] = n2
}

/// Feeds data to the authenticator.
pub fn (m: inout Mac) update(data: string) {
    let n = data.len()
    var at: size = 0
    if m.held > 0 {
        while m.held < 16 && at < n {
            m.buf[m.held] = data[at]
            m.held += 1
            at += 1
        }
        if m.held < 16 { return }
        absorb(&m.h, m.r, buf_word(m.buf, 0), buf_word(m.buf, 8), high_bit)
        m.held = 0
    }
    // Whole blocks, straight from data.
    while n - at >= 16 {
        let b = data[at..at + 16]
        absorb(&m.h, m.r, word(b, 0), word(b, 8), high_bit)
        at += 16
    }
    while at < n {
        m.buf[m.held] = data[at]
        m.held += 1
        at += 1
    }
}

fn buf_word(b: [16]u8, at: size) -> u64 {
    return u64(b[at]) | (u64(b[at + 1]) << 8) | (u64(b[at + 2]) << 16) | (u64(b[at + 3]) << 24) |
        (u64(b[at + 4]) << 32) | (u64(b[at + 5]) << 40) | (u64(b[at + 6]) << 48) | (u64(b[at + 7]) << 56)
}

/// update, as the io.Writer interface spells it.
pub fn (m: inout Mac) write(data: string) -> Result[(), io.Error] {
    m.update(data)
    return Ok(())
}

/// The tag of everything fed so far, as 16 raw bytes. The
/// authenticator is unchanged, but a key authenticates one message:
/// the tags of two different messages under one key give the key away.
pub fn (m: Mac) sum() -> string {
    var h = m.h
    if m.held > 0 {
        // The last block: its bytes, a one, and zeros.
        var last = [16]u8{}
        for i in 0..m.held { last[i] = m.buf[i] }
        last[m.held] = 1
        absorb(&h, m.r, buf_word(last, 0), buf_word(last, 8), 0)
    }
    var h0 = h[0]
    var h1 = h[1]
    var h2 = h[2]
    // Carry all the way round, twice: the limbs end up in 44, 44 and
    // 42 bits, and h below 2^130.
    var c = h1 >> 44
    h1 = h1 & mask44
    h2 = u64.wrapping_add(h2, c)
    c = h2 >> 42
    h2 = h2 & mask42
    h0 = u64.wrapping_add(h0, u64.wrapping_mul(c, 5))
    c = h0 >> 44
    h0 = h0 & mask44
    h1 = u64.wrapping_add(h1, c)
    c = h1 >> 44
    h1 = h1 & mask44
    h2 = u64.wrapping_add(h2, c)
    c = h2 >> 42
    h2 = h2 & mask42
    h0 = u64.wrapping_add(h0, u64.wrapping_mul(c, 5))
    c = h0 >> 44
    h0 = h0 & mask44
    h1 = u64.wrapping_add(h1, c)
    // h is below 2^130 and may still be 2^130 - 5 or more. g = h + 5 -
    // 2^130 is h reduced when that is so, and negative when it is not:
    // the borrow out of its top limb says which, and becomes a mask
    // that picks one of the two without a branch.
    var g0 = u64.wrapping_add(h0, 5)
    c = g0 >> 44
    g0 = g0 & mask44
    var g1 = u64.wrapping_add(h1, c)
    c = g1 >> 44
    g1 = g1 & mask44
    var g2 = u64.wrapping_sub(u64.wrapping_add(h2, c), 1 << 42)
    // All ones when g is not negative, zero when it is.
    let keep_g = u64.wrapping_sub(g2 >> 63, 1)
    let keep_h = ~keep_g
    h0 = (h0 & keep_h) | (g0 & keep_g)
    h1 = (h1 & keep_h) | (g1 & keep_g)
    h2 = (h2 & keep_h) | (g2 & keep_g)
    // Add the second half of the key, modulo 2^128.
    let t0 = m.pad[0]
    let t1 = m.pad[1]
    h0 = u64.wrapping_add(h0, t0 & mask44)
    c = h0 >> 44
    h0 = h0 & mask44
    h1 = u64.wrapping_add(u64.wrapping_add(h1, ((t0 >> 44) | (t1 << 20)) & mask44), c)
    c = h1 >> 44
    h1 = h1 & mask44
    h2 = u64.wrapping_add(u64.wrapping_add(h2, (t1 >> 24) & mask42), c)
    h2 = h2 & mask42
    // The 128 bits, out of the limbs.
    let lo = h0 | (h1 << 44)
    let hi = (h1 >> 20) | (h2 << 24)
    var out = strbuf()
    for i in 0..u64(8) { out.push_byte(u8.truncate(lo >> (8 * i))) }
    for i in 0..u64(8) { out.push_byte(u8.truncate(hi >> (8 * i))) }
    return out.into_string()
}

/// The tag of msg under a 32-byte key, as 16 raw bytes. The key must
/// be used for this one message only.
pub fn sum(key: string, msg: string) -> Result[string, Error] {
    var m = new(key)?
    m.update(msg)
    return Ok(m.sum())
}

/// Whether tag is the tag of msg under key. The comparison takes the
/// same time wherever the tags differ; a tag of the wrong length is
/// not the tag.
pub fn verify(key: string, msg: string, tag: string) -> Result[bool, Error] {
    let want = sum(key, msg)?
    return Ok(hmac.equal(want, tag))
}
