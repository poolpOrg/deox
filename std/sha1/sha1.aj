// SHA-1 (FIPS 180-4), for the protocols that still need it: a one-shot
// sum and a streaming Hasher that is also an io.Writer.
//
//   sha1.hex_sum("abc")
//   mut h = sha1.new()
//   h.update(chunk)
//   let digest = h.sum()
//
// SHA-1 is broken for collision resistance: two different inputs with
// the same digest can be made, and have been, so it must not be used
// where someone who gains by a collision chooses the input:
// signatures, certificates, content addresses of files from others.
// It is here for interoperability only: Git object names, the
// WebSocket handshake, HOTP and TOTP, old TLS and SSH peers. HMAC-SHA1
// is not affected by the collisions and remains in those protocols;
// new designs use sha256. `hash` describes it to the packages that
// work over any hash (hmac, hkdf, pbkdf2).
//
// This is portable scalar code with the 80 rounds written out and the
// state held in locals. Its control flow and memory access depend on
// the length of the input and never on its bytes: the function is
// additions, rotations and bitwise logic on 32-bit words, with no
// table indexed by data and no branch on data. The state is not wiped
// from memory.
import "hex"
import "io"

/// The size of a digest in bytes.
pub let digest_size: size = 20
/// The size in bytes of the blocks the hash works on, which HMAC needs.
pub let block_size: size = 64

/// A hash in progress. It holds no pointers: a copy is an independent
/// hash from the same point.
pub struct Hasher {
    h: [5]u32
    // The bytes not yet compressed: fewer than a block.
    buf: [64]u8
    held: size
    // The length of everything fed, in bytes.
    total: u64
}

/// A fresh hasher, with nothing fed to it.
pub fn new() -> Hasher {
    return Hasher{ h: [0x67452301, 0xEFCDAB89, 0x98BADCFE, 0x10325476, 0xC3D2E1F0], buf: [64]u8{}, held: 0, total: 0 }
}

/// SHA-1 as a value, for the functions that take any hash, where an
/// old protocol asks for it. It is a fresh hasher, which they copy and
/// never change.
pub let hash: Hasher = new()

/// The digest of s, as 20 raw bytes.
pub fn sum(s: string) -> string {
    mut h = new()
    h.update(s)
    return h.sum()
}

/// The digest of s in lowercase hex.
pub fn hex_sum(s: string) -> string {
    return hex.encode(sum(s))
}

// compress folds one block, as sixteen big-endian words, into the
// state. The five working variables and the sixteen words of the
// message schedule live in locals, and the 80 rounds are written out:
// each adds to the variable that plays e and rotates the one that
// plays b, and the roles turn by one, so nothing is moved between
// rounds. The schedule is extended in place, word t over word t - 16.
fn compress(st: inout [5]u32, m: [16]u32) {
    mut x0 = st[0]
    mut x1 = st[1]
    mut x2 = st[2]
    mut x3 = st[3]
    mut x4 = st[4]
    mut w0 = m[0]
    mut w1 = m[1]
    mut w2 = m[2]
    mut w3 = m[3]
    mut w4 = m[4]
    mut w5 = m[5]
    mut w6 = m[6]
    mut w7 = m[7]
    mut w8 = m[8]
    mut w9 = m[9]
    mut w10 = m[10]
    mut w11 = m[11]
    mut w12 = m[12]
    mut w13 = m[13]
    mut w14 = m[14]
    mut w15 = m[15]
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x3 ^ (x1 & (x2 ^ x3))), 0x5a827999), w0)
    x1 = ((x1 << 30) | (x1 >> 2))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x2 ^ (x0 & (x1 ^ x2))), 0x5a827999), w1)
    x0 = ((x0 << 30) | (x0 >> 2))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x1 ^ (x4 & (x0 ^ x1))), 0x5a827999), w2)
    x4 = ((x4 << 30) | (x4 >> 2))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x0 ^ (x3 & (x4 ^ x0))), 0x5a827999), w3)
    x3 = ((x3 << 30) | (x3 >> 2))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x4 ^ (x2 & (x3 ^ x4))), 0x5a827999), w4)
    x2 = ((x2 << 30) | (x2 >> 2))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x3 ^ (x1 & (x2 ^ x3))), 0x5a827999), w5)
    x1 = ((x1 << 30) | (x1 >> 2))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x2 ^ (x0 & (x1 ^ x2))), 0x5a827999), w6)
    x0 = ((x0 << 30) | (x0 >> 2))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x1 ^ (x4 & (x0 ^ x1))), 0x5a827999), w7)
    x4 = ((x4 << 30) | (x4 >> 2))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x0 ^ (x3 & (x4 ^ x0))), 0x5a827999), w8)
    x3 = ((x3 << 30) | (x3 >> 2))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x4 ^ (x2 & (x3 ^ x4))), 0x5a827999), w9)
    x2 = ((x2 << 30) | (x2 >> 2))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x3 ^ (x1 & (x2 ^ x3))), 0x5a827999), w10)
    x1 = ((x1 << 30) | (x1 >> 2))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x2 ^ (x0 & (x1 ^ x2))), 0x5a827999), w11)
    x0 = ((x0 << 30) | (x0 >> 2))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x1 ^ (x4 & (x0 ^ x1))), 0x5a827999), w12)
    x4 = ((x4 << 30) | (x4 >> 2))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x0 ^ (x3 & (x4 ^ x0))), 0x5a827999), w13)
    x3 = ((x3 << 30) | (x3 >> 2))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x4 ^ (x2 & (x3 ^ x4))), 0x5a827999), w14)
    x2 = ((x2 << 30) | (x2 >> 2))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x3 ^ (x1 & (x2 ^ x3))), 0x5a827999), w15)
    x1 = ((x1 << 30) | (x1 >> 2))
    w0 = w13 ^ w8 ^ w2 ^ w0
    w0 = ((w0 << 1) | (w0 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x2 ^ (x0 & (x1 ^ x2))), 0x5a827999), w0)
    x0 = ((x0 << 30) | (x0 >> 2))
    w1 = w14 ^ w9 ^ w3 ^ w1
    w1 = ((w1 << 1) | (w1 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x1 ^ (x4 & (x0 ^ x1))), 0x5a827999), w1)
    x4 = ((x4 << 30) | (x4 >> 2))
    w2 = w15 ^ w10 ^ w4 ^ w2
    w2 = ((w2 << 1) | (w2 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x0 ^ (x3 & (x4 ^ x0))), 0x5a827999), w2)
    x3 = ((x3 << 30) | (x3 >> 2))
    w3 = w0 ^ w11 ^ w5 ^ w3
    w3 = ((w3 << 1) | (w3 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x4 ^ (x2 & (x3 ^ x4))), 0x5a827999), w3)
    x2 = ((x2 << 30) | (x2 >> 2))
    w4 = w1 ^ w12 ^ w6 ^ w4
    w4 = ((w4 << 1) | (w4 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x1 ^ x2 ^ x3), 0x6ed9eba1), w4)
    x1 = ((x1 << 30) | (x1 >> 2))
    w5 = w2 ^ w13 ^ w7 ^ w5
    w5 = ((w5 << 1) | (w5 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x0 ^ x1 ^ x2), 0x6ed9eba1), w5)
    x0 = ((x0 << 30) | (x0 >> 2))
    w6 = w3 ^ w14 ^ w8 ^ w6
    w6 = ((w6 << 1) | (w6 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x4 ^ x0 ^ x1), 0x6ed9eba1), w6)
    x4 = ((x4 << 30) | (x4 >> 2))
    w7 = w4 ^ w15 ^ w9 ^ w7
    w7 = ((w7 << 1) | (w7 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x3 ^ x4 ^ x0), 0x6ed9eba1), w7)
    x3 = ((x3 << 30) | (x3 >> 2))
    w8 = w5 ^ w0 ^ w10 ^ w8
    w8 = ((w8 << 1) | (w8 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x2 ^ x3 ^ x4), 0x6ed9eba1), w8)
    x2 = ((x2 << 30) | (x2 >> 2))
    w9 = w6 ^ w1 ^ w11 ^ w9
    w9 = ((w9 << 1) | (w9 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x1 ^ x2 ^ x3), 0x6ed9eba1), w9)
    x1 = ((x1 << 30) | (x1 >> 2))
    w10 = w7 ^ w2 ^ w12 ^ w10
    w10 = ((w10 << 1) | (w10 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x0 ^ x1 ^ x2), 0x6ed9eba1), w10)
    x0 = ((x0 << 30) | (x0 >> 2))
    w11 = w8 ^ w3 ^ w13 ^ w11
    w11 = ((w11 << 1) | (w11 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x4 ^ x0 ^ x1), 0x6ed9eba1), w11)
    x4 = ((x4 << 30) | (x4 >> 2))
    w12 = w9 ^ w4 ^ w14 ^ w12
    w12 = ((w12 << 1) | (w12 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x3 ^ x4 ^ x0), 0x6ed9eba1), w12)
    x3 = ((x3 << 30) | (x3 >> 2))
    w13 = w10 ^ w5 ^ w15 ^ w13
    w13 = ((w13 << 1) | (w13 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x2 ^ x3 ^ x4), 0x6ed9eba1), w13)
    x2 = ((x2 << 30) | (x2 >> 2))
    w14 = w11 ^ w6 ^ w0 ^ w14
    w14 = ((w14 << 1) | (w14 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x1 ^ x2 ^ x3), 0x6ed9eba1), w14)
    x1 = ((x1 << 30) | (x1 >> 2))
    w15 = w12 ^ w7 ^ w1 ^ w15
    w15 = ((w15 << 1) | (w15 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x0 ^ x1 ^ x2), 0x6ed9eba1), w15)
    x0 = ((x0 << 30) | (x0 >> 2))
    w0 = w13 ^ w8 ^ w2 ^ w0
    w0 = ((w0 << 1) | (w0 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x4 ^ x0 ^ x1), 0x6ed9eba1), w0)
    x4 = ((x4 << 30) | (x4 >> 2))
    w1 = w14 ^ w9 ^ w3 ^ w1
    w1 = ((w1 << 1) | (w1 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x3 ^ x4 ^ x0), 0x6ed9eba1), w1)
    x3 = ((x3 << 30) | (x3 >> 2))
    w2 = w15 ^ w10 ^ w4 ^ w2
    w2 = ((w2 << 1) | (w2 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x2 ^ x3 ^ x4), 0x6ed9eba1), w2)
    x2 = ((x2 << 30) | (x2 >> 2))
    w3 = w0 ^ w11 ^ w5 ^ w3
    w3 = ((w3 << 1) | (w3 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x1 ^ x2 ^ x3), 0x6ed9eba1), w3)
    x1 = ((x1 << 30) | (x1 >> 2))
    w4 = w1 ^ w12 ^ w6 ^ w4
    w4 = ((w4 << 1) | (w4 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x0 ^ x1 ^ x2), 0x6ed9eba1), w4)
    x0 = ((x0 << 30) | (x0 >> 2))
    w5 = w2 ^ w13 ^ w7 ^ w5
    w5 = ((w5 << 1) | (w5 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x4 ^ x0 ^ x1), 0x6ed9eba1), w5)
    x4 = ((x4 << 30) | (x4 >> 2))
    w6 = w3 ^ w14 ^ w8 ^ w6
    w6 = ((w6 << 1) | (w6 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x3 ^ x4 ^ x0), 0x6ed9eba1), w6)
    x3 = ((x3 << 30) | (x3 >> 2))
    w7 = w4 ^ w15 ^ w9 ^ w7
    w7 = ((w7 << 1) | (w7 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x2 ^ x3 ^ x4), 0x6ed9eba1), w7)
    x2 = ((x2 << 30) | (x2 >> 2))
    w8 = w5 ^ w0 ^ w10 ^ w8
    w8 = ((w8 << 1) | (w8 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), (x1 & x2) | (x3 & (x1 | x2))), 0x8f1bbcdc), w8)
    x1 = ((x1 << 30) | (x1 >> 2))
    w9 = w6 ^ w1 ^ w11 ^ w9
    w9 = ((w9 << 1) | (w9 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), (x0 & x1) | (x2 & (x0 | x1))), 0x8f1bbcdc), w9)
    x0 = ((x0 << 30) | (x0 >> 2))
    w10 = w7 ^ w2 ^ w12 ^ w10
    w10 = ((w10 << 1) | (w10 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), (x4 & x0) | (x1 & (x4 | x0))), 0x8f1bbcdc), w10)
    x4 = ((x4 << 30) | (x4 >> 2))
    w11 = w8 ^ w3 ^ w13 ^ w11
    w11 = ((w11 << 1) | (w11 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), (x3 & x4) | (x0 & (x3 | x4))), 0x8f1bbcdc), w11)
    x3 = ((x3 << 30) | (x3 >> 2))
    w12 = w9 ^ w4 ^ w14 ^ w12
    w12 = ((w12 << 1) | (w12 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), (x2 & x3) | (x4 & (x2 | x3))), 0x8f1bbcdc), w12)
    x2 = ((x2 << 30) | (x2 >> 2))
    w13 = w10 ^ w5 ^ w15 ^ w13
    w13 = ((w13 << 1) | (w13 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), (x1 & x2) | (x3 & (x1 | x2))), 0x8f1bbcdc), w13)
    x1 = ((x1 << 30) | (x1 >> 2))
    w14 = w11 ^ w6 ^ w0 ^ w14
    w14 = ((w14 << 1) | (w14 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), (x0 & x1) | (x2 & (x0 | x1))), 0x8f1bbcdc), w14)
    x0 = ((x0 << 30) | (x0 >> 2))
    w15 = w12 ^ w7 ^ w1 ^ w15
    w15 = ((w15 << 1) | (w15 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), (x4 & x0) | (x1 & (x4 | x0))), 0x8f1bbcdc), w15)
    x4 = ((x4 << 30) | (x4 >> 2))
    w0 = w13 ^ w8 ^ w2 ^ w0
    w0 = ((w0 << 1) | (w0 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), (x3 & x4) | (x0 & (x3 | x4))), 0x8f1bbcdc), w0)
    x3 = ((x3 << 30) | (x3 >> 2))
    w1 = w14 ^ w9 ^ w3 ^ w1
    w1 = ((w1 << 1) | (w1 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), (x2 & x3) | (x4 & (x2 | x3))), 0x8f1bbcdc), w1)
    x2 = ((x2 << 30) | (x2 >> 2))
    w2 = w15 ^ w10 ^ w4 ^ w2
    w2 = ((w2 << 1) | (w2 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), (x1 & x2) | (x3 & (x1 | x2))), 0x8f1bbcdc), w2)
    x1 = ((x1 << 30) | (x1 >> 2))
    w3 = w0 ^ w11 ^ w5 ^ w3
    w3 = ((w3 << 1) | (w3 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), (x0 & x1) | (x2 & (x0 | x1))), 0x8f1bbcdc), w3)
    x0 = ((x0 << 30) | (x0 >> 2))
    w4 = w1 ^ w12 ^ w6 ^ w4
    w4 = ((w4 << 1) | (w4 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), (x4 & x0) | (x1 & (x4 | x0))), 0x8f1bbcdc), w4)
    x4 = ((x4 << 30) | (x4 >> 2))
    w5 = w2 ^ w13 ^ w7 ^ w5
    w5 = ((w5 << 1) | (w5 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), (x3 & x4) | (x0 & (x3 | x4))), 0x8f1bbcdc), w5)
    x3 = ((x3 << 30) | (x3 >> 2))
    w6 = w3 ^ w14 ^ w8 ^ w6
    w6 = ((w6 << 1) | (w6 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), (x2 & x3) | (x4 & (x2 | x3))), 0x8f1bbcdc), w6)
    x2 = ((x2 << 30) | (x2 >> 2))
    w7 = w4 ^ w15 ^ w9 ^ w7
    w7 = ((w7 << 1) | (w7 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), (x1 & x2) | (x3 & (x1 | x2))), 0x8f1bbcdc), w7)
    x1 = ((x1 << 30) | (x1 >> 2))
    w8 = w5 ^ w0 ^ w10 ^ w8
    w8 = ((w8 << 1) | (w8 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), (x0 & x1) | (x2 & (x0 | x1))), 0x8f1bbcdc), w8)
    x0 = ((x0 << 30) | (x0 >> 2))
    w9 = w6 ^ w1 ^ w11 ^ w9
    w9 = ((w9 << 1) | (w9 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), (x4 & x0) | (x1 & (x4 | x0))), 0x8f1bbcdc), w9)
    x4 = ((x4 << 30) | (x4 >> 2))
    w10 = w7 ^ w2 ^ w12 ^ w10
    w10 = ((w10 << 1) | (w10 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), (x3 & x4) | (x0 & (x3 | x4))), 0x8f1bbcdc), w10)
    x3 = ((x3 << 30) | (x3 >> 2))
    w11 = w8 ^ w3 ^ w13 ^ w11
    w11 = ((w11 << 1) | (w11 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), (x2 & x3) | (x4 & (x2 | x3))), 0x8f1bbcdc), w11)
    x2 = ((x2 << 30) | (x2 >> 2))
    w12 = w9 ^ w4 ^ w14 ^ w12
    w12 = ((w12 << 1) | (w12 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x1 ^ x2 ^ x3), 0xca62c1d6), w12)
    x1 = ((x1 << 30) | (x1 >> 2))
    w13 = w10 ^ w5 ^ w15 ^ w13
    w13 = ((w13 << 1) | (w13 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x0 ^ x1 ^ x2), 0xca62c1d6), w13)
    x0 = ((x0 << 30) | (x0 >> 2))
    w14 = w11 ^ w6 ^ w0 ^ w14
    w14 = ((w14 << 1) | (w14 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x4 ^ x0 ^ x1), 0xca62c1d6), w14)
    x4 = ((x4 << 30) | (x4 >> 2))
    w15 = w12 ^ w7 ^ w1 ^ w15
    w15 = ((w15 << 1) | (w15 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x3 ^ x4 ^ x0), 0xca62c1d6), w15)
    x3 = ((x3 << 30) | (x3 >> 2))
    w0 = w13 ^ w8 ^ w2 ^ w0
    w0 = ((w0 << 1) | (w0 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x2 ^ x3 ^ x4), 0xca62c1d6), w0)
    x2 = ((x2 << 30) | (x2 >> 2))
    w1 = w14 ^ w9 ^ w3 ^ w1
    w1 = ((w1 << 1) | (w1 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x1 ^ x2 ^ x3), 0xca62c1d6), w1)
    x1 = ((x1 << 30) | (x1 >> 2))
    w2 = w15 ^ w10 ^ w4 ^ w2
    w2 = ((w2 << 1) | (w2 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x0 ^ x1 ^ x2), 0xca62c1d6), w2)
    x0 = ((x0 << 30) | (x0 >> 2))
    w3 = w0 ^ w11 ^ w5 ^ w3
    w3 = ((w3 << 1) | (w3 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x4 ^ x0 ^ x1), 0xca62c1d6), w3)
    x4 = ((x4 << 30) | (x4 >> 2))
    w4 = w1 ^ w12 ^ w6 ^ w4
    w4 = ((w4 << 1) | (w4 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x3 ^ x4 ^ x0), 0xca62c1d6), w4)
    x3 = ((x3 << 30) | (x3 >> 2))
    w5 = w2 ^ w13 ^ w7 ^ w5
    w5 = ((w5 << 1) | (w5 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x2 ^ x3 ^ x4), 0xca62c1d6), w5)
    x2 = ((x2 << 30) | (x2 >> 2))
    w6 = w3 ^ w14 ^ w8 ^ w6
    w6 = ((w6 << 1) | (w6 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x1 ^ x2 ^ x3), 0xca62c1d6), w6)
    x1 = ((x1 << 30) | (x1 >> 2))
    w7 = w4 ^ w15 ^ w9 ^ w7
    w7 = ((w7 << 1) | (w7 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x0 ^ x1 ^ x2), 0xca62c1d6), w7)
    x0 = ((x0 << 30) | (x0 >> 2))
    w8 = w5 ^ w0 ^ w10 ^ w8
    w8 = ((w8 << 1) | (w8 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x4 ^ x0 ^ x1), 0xca62c1d6), w8)
    x4 = ((x4 << 30) | (x4 >> 2))
    w9 = w6 ^ w1 ^ w11 ^ w9
    w9 = ((w9 << 1) | (w9 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x3 ^ x4 ^ x0), 0xca62c1d6), w9)
    x3 = ((x3 << 30) | (x3 >> 2))
    w10 = w7 ^ w2 ^ w12 ^ w10
    w10 = ((w10 << 1) | (w10 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x2 ^ x3 ^ x4), 0xca62c1d6), w10)
    x2 = ((x2 << 30) | (x2 >> 2))
    w11 = w8 ^ w3 ^ w13 ^ w11
    w11 = ((w11 << 1) | (w11 >> 31))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x0 << 5) | (x0 >> 27))), x1 ^ x2 ^ x3), 0xca62c1d6), w11)
    x1 = ((x1 << 30) | (x1 >> 2))
    w12 = w9 ^ w4 ^ w14 ^ w12
    w12 = ((w12 << 1) | (w12 >> 31))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x4 << 5) | (x4 >> 27))), x0 ^ x1 ^ x2), 0xca62c1d6), w12)
    x0 = ((x0 << 30) | (x0 >> 2))
    w13 = w10 ^ w5 ^ w15 ^ w13
    w13 = ((w13 << 1) | (w13 >> 31))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x3 << 5) | (x3 >> 27))), x4 ^ x0 ^ x1), 0xca62c1d6), w13)
    x4 = ((x4 << 30) | (x4 >> 2))
    w14 = w11 ^ w6 ^ w0 ^ w14
    w14 = ((w14 << 1) | (w14 >> 31))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x2 << 5) | (x2 >> 27))), x3 ^ x4 ^ x0), 0xca62c1d6), w14)
    x3 = ((x3 << 30) | (x3 >> 2))
    w15 = w12 ^ w7 ^ w1 ^ w15
    w15 = ((w15 << 1) | (w15 >> 31))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x1 << 5) | (x1 >> 27))), x2 ^ x3 ^ x4), 0xca62c1d6), w15)
    x2 = ((x2 << 30) | (x2 >> 2))
    st[0] = u32.wrapping_add(st[0], x0)
    st[1] = u32.wrapping_add(st[1], x1)
    st[2] = u32.wrapping_add(st[2], x2)
    st[3] = u32.wrapping_add(st[3], x3)
    st[4] = u32.wrapping_add(st[4], x4)
}

// The sixteen big-endian words of a buffered block.
fn words(b: [64]u8) -> [16]u32 {
    mut m = [16]u32{}
    for i in 0..size(16) {
        let j = 4 * i
        m[i] = (u32(b[j]) << 24) | (u32(b[j + 1]) << 16) | (u32(b[j + 2]) << 8) | u32(b[j + 3])
    }
    return m
}

/// Feeds data to the hash.
pub fn (h: inout Hasher) update(data: string) {
    let n = data.len()
    h.total = u64.wrapping_add(h.total, u64(n))
    mut at: size = 0
    if h.held > 0 {
        while h.held < 64 && at < n {
            h.buf[h.held] = data[at]
            h.held += 1
            at += 1
        }
        if h.held < 64 { return }
        compress(&h.h, words(h.buf))
        h.held = 0
    }
    // Whole blocks are compressed straight from data.
    while n - at >= 64 {
        let p = data[at..at + 64]
        compress(&h.h, [
            (u32(p[0]) << 24) | (u32(p[1]) << 16) | (u32(p[2]) << 8) | u32(p[3]),
            (u32(p[4]) << 24) | (u32(p[5]) << 16) | (u32(p[6]) << 8) | u32(p[7]),
            (u32(p[8]) << 24) | (u32(p[9]) << 16) | (u32(p[10]) << 8) | u32(p[11]),
            (u32(p[12]) << 24) | (u32(p[13]) << 16) | (u32(p[14]) << 8) | u32(p[15]),
            (u32(p[16]) << 24) | (u32(p[17]) << 16) | (u32(p[18]) << 8) | u32(p[19]),
            (u32(p[20]) << 24) | (u32(p[21]) << 16) | (u32(p[22]) << 8) | u32(p[23]),
            (u32(p[24]) << 24) | (u32(p[25]) << 16) | (u32(p[26]) << 8) | u32(p[27]),
            (u32(p[28]) << 24) | (u32(p[29]) << 16) | (u32(p[30]) << 8) | u32(p[31]),
            (u32(p[32]) << 24) | (u32(p[33]) << 16) | (u32(p[34]) << 8) | u32(p[35]),
            (u32(p[36]) << 24) | (u32(p[37]) << 16) | (u32(p[38]) << 8) | u32(p[39]),
            (u32(p[40]) << 24) | (u32(p[41]) << 16) | (u32(p[42]) << 8) | u32(p[43]),
            (u32(p[44]) << 24) | (u32(p[45]) << 16) | (u32(p[46]) << 8) | u32(p[47]),
            (u32(p[48]) << 24) | (u32(p[49]) << 16) | (u32(p[50]) << 8) | u32(p[51]),
            (u32(p[52]) << 24) | (u32(p[53]) << 16) | (u32(p[54]) << 8) | u32(p[55]),
            (u32(p[56]) << 24) | (u32(p[57]) << 16) | (u32(p[58]) << 8) | u32(p[59]),
            (u32(p[60]) << 24) | (u32(p[61]) << 16) | (u32(p[62]) << 8) | u32(p[63]),
        ])
        at += 64
    }
    while at < n {
        h.buf[h.held] = data[at]
        h.held += 1
        at += 1
    }
}

/// Feeds the bytes of an array or of a slice to the hash, as update
/// feeds those of a string: for a digest or a key held in an array.
pub fn (h: inout Hasher) update_bytes(data: []u8) {
    h.total = u64.wrapping_add(h.total, u64(data.len()))
    for i in 0..data.len() {
        h.buf[h.held] = data[i]
        h.held += 1
        if h.held == 64 {
            compress(&h.h, words(h.buf))
            h.held = 0
        }
    }
}

/// update, as the io.Writer interface spells it.
pub fn (h: inout Hasher) write(data: string) -> Result[(), io.Error] {
    h.update(data)
    return Ok(())
}

/// The digest of everything fed so far, as 20 raw bytes. The hasher
/// is unchanged and can take more.
pub fn (h: Hasher) sum() -> string {
    mut d = [64]u8{}
    h.sum_into(&d)
    mut out = strbuf()
    for i in 0..digest_size { out.push_byte(d[i]) }
    return out.into_string()
}

/// Writes the digest of everything fed so far to the front of out and
/// leaves the rest of out as it was, allocating nothing: what a loop
/// that hashes digests wants. The hasher is unchanged.
pub fn (h: Hasher) sum_into(out: inout [64]u8) {
    // The padding: a 1 bit, zeros, and the length in bits as 64 bits
    // at the end of a block, which is the next block when fewer than
    // eight bytes are left in this one.
    mut st = h.h
    mut block = h.buf
    block[h.held] = 0x80
    for i in h.held + 1..size(64) { block[i] = 0 }
    if h.held >= 56 {
        compress(&st, words(block))
        for i in 0..size(56) { block[i] = 0 }
    }
    let bits = h.total << 3
    for i in 0..size(8) { block[56 + i] = u8.truncate(bits >> u64(56 - 8 * i)) }
    compress(&st, words(block))
    for i in 0..size(20) { out[i] = u8.truncate(st[i / 4] >> u32(24 - 8 * (i % 4))) }
}

/// sum in lowercase hex: 40 characters.
pub fn (h: Hasher) hex_sum() -> string {
    return hex.encode(h.sum())
}

/// The size in bytes of the blocks this hash works on: 64.
pub fn (h: Hasher) block_size() -> size {
    return block_size
}

/// The size in bytes of the digest `sum` returns: 20.
pub fn (h: Hasher) digest_size() -> size {
    return digest_size
}
