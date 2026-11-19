// SHA-512 and the three hashes cut from it, SHA-384, SHA-512/256 and
// SHA-512/224 (FIPS 180-4): a one-shot sum and a streaming Hasher that
// is also an io.Writer.
//
//   sha512.hex_sum("abc")
//   sha512.sum384(data)
//   var h = sha512.new512_256()
//   h.update(chunk)
//   let digest = h.sum()
//
//   let tag = hmac.sum(sha512.hash, key, msg)
//
// The four are one function over 64-bit words, each from its own
// starting state and with its own digest length: 64, 48, 32 and 28
// bytes. On a 64-bit machine it is faster than SHA-256 on long
// inputs. SHA-384 is what TLS and the larger elliptic curves pair
// with; Ed25519 uses SHA-512 itself; SHA-512/256 gives a 32-byte
// digest that, unlike SHA-256, cannot be extended by someone who knows
// only the digest. `hash`, `hash384`, `hash512_256` and `hash512_224`
// describe them to the packages that work over any hash: hmac, hkdf,
// pbkdf2.
//
// It is not a password hash: it is fast on purpose, so a stored
// password needs pbkdf2 or better. `sum(key + msg)` with the full
// 64-byte digest is not a MAC either; hmac is.
//
// This is portable scalar code with the 80 rounds written out and the
// state held in locals; it uses no SIMD. Its control flow and memory
// access depend on the length of the input and never on its bytes: the
// function is additions, rotations and bitwise logic on 64-bit words,
// with no table indexed by data and no branch on data. The state is
// not wiped from memory.
import "hex"
import "io"

/// The size of a SHA-512 digest in bytes.
pub let digest_size: size = 64
/// The size of a SHA-384 digest in bytes.
pub let digest_size384: size = 48
/// The size of a SHA-512/256 digest in bytes.
pub let digest_size512_256: size = 32
/// The size of a SHA-512/224 digest in bytes.
pub let digest_size512_224: size = 28
/// The size in bytes of the blocks the hash works on, which HMAC needs.
pub let block_size: size = 128

/// A hash in progress, any of the four. It holds no pointers: a copy
/// is an independent hash from the same point.
pub struct Hasher {
    h: [8]u64
    // The bytes not yet compressed: fewer than a block.
    buf: [128]u8
    held: size
    // The length of everything fed, in bytes.
    total: u64
    // The length of the digest in bytes.
    out: size
}

fn start(h: [8]u64, out: size) -> Hasher {
    return Hasher{ h: h, buf: [128]u8{}, held: 0, total: 0, out: out }
}

/// A fresh SHA-512 hasher.
pub fn new() -> Hasher {
    return start(
        [
            0x6a09e667f3bcc908, 0xbb67ae8584caa73b, 0x3c6ef372fe94f82b, 0xa54ff53a5f1d36f1,
            0x510e527fade682d1, 0x9b05688c2b3e6c1f, 0x1f83d9abfb41bd6b, 0x5be0cd19137e2179,
        ],
        digest_size,
    )
}

/// A fresh SHA-384 hasher.
pub fn new384() -> Hasher {
    return start(
        [
            0xcbbb9d5dc1059ed8, 0x629a292a367cd507, 0x9159015a3070dd17, 0x152fecd8f70e5939,
            0x67332667ffc00b31, 0x8eb44a8768581511, 0xdb0c2e0d64f98fa7, 0x47b5481dbefa4fa4,
        ],
        digest_size384,
    )
}

/// A fresh SHA-512/256 hasher.
pub fn new512_256() -> Hasher {
    return start(
        [
            0x22312194fc2bf72c, 0x9f555fa3c84c64c2, 0x2393b86b6f53b151, 0x963877195940eabd,
            0x96283ee2a88effe3, 0xbe5e1e2553863992, 0x2b0199fc2c85b8aa, 0x0eb72ddc81c52ca2,
        ],
        digest_size512_256,
    )
}

/// A fresh SHA-512/224 hasher.
pub fn new512_224() -> Hasher {
    return start(
        [
            0x8c3d37c819544da2, 0x73e1996689dcd4d6, 0x1dfab7ae32ff9c82, 0x679dd514582f9fcf,
            0x0f6d2b697bd44da8, 0x77e36f7304c48942, 0x3f9d85a86a1d36c8, 0x1112e6ad91d692a1,
        ],
        digest_size512_224,
    )
}

/// SHA-512 as a value, for the functions that take any hash:
/// `hmac.sum(sha512.hash, key, msg)`. It is a fresh hasher, which they
/// copy and never change.
pub let hash: Hasher = new()

/// SHA-384 as a value, for the functions that take any hash.
pub let hash384: Hasher = new384()

/// SHA-512/256 as a value, for the functions that take any hash.
pub let hash512_256: Hasher = new512_256()

/// SHA-512/224 as a value, for the functions that take any hash.
pub let hash512_224: Hasher = new512_224()

/// The SHA-512 digest of s, as 64 raw bytes.
pub fn sum(s: string) -> string {
    var h = new()
    h.update(s)
    return h.sum()
}

/// The SHA-512 digest of s in lowercase hex.
pub fn hex_sum(s: string) -> string {
    return hex.encode(sum(s))
}

/// The SHA-384 digest of s, as 48 raw bytes.
pub fn sum384(s: string) -> string {
    var h = new384()
    h.update(s)
    return h.sum()
}

/// The SHA-384 digest of s in lowercase hex.
pub fn hex_sum384(s: string) -> string {
    return hex.encode(sum384(s))
}

/// The SHA-512/256 digest of s, as 32 raw bytes.
pub fn sum512_256(s: string) -> string {
    var h = new512_256()
    h.update(s)
    return h.sum()
}

/// The SHA-512/256 digest of s in lowercase hex.
pub fn hex_sum512_256(s: string) -> string {
    return hex.encode(sum512_256(s))
}

/// The SHA-512/224 digest of s, as 28 raw bytes.
pub fn sum512_224(s: string) -> string {
    var h = new512_224()
    h.update(s)
    return h.sum()
}

/// The SHA-512/224 digest of s in lowercase hex.
pub fn hex_sum512_224(s: string) -> string {
    return hex.encode(sum512_224(s))
}

// compress folds one block, as sixteen big-endian words, into the
// state. The eight working variables and the sixteen words of the
// message schedule live in locals, and the 80 rounds are written out:
// each adds to the variable that plays h, then to the one that plays d,
// and the roles turn by one, so nothing is moved between rounds. The
// schedule is extended in place, word t over word t - 16.
fn compress(st: inout [8]u64, m: [16]u64) {
    var x0 = st[0]
    var x1 = st[1]
    var x2 = st[2]
    var x3 = st[3]
    var x4 = st[4]
    var x5 = st[5]
    var x6 = st[6]
    var x7 = st[7]
    var w0 = m[0]
    var w1 = m[1]
    var w2 = m[2]
    var w3 = m[3]
    var w4 = m[4]
    var w5 = m[5]
    var w6 = m[6]
    var w7 = m[7]
    var w8 = m[8]
    var w9 = m[9]
    var w10 = m[10]
    var w11 = m[11]
    var w12 = m[12]
    var w13 = m[13]
    var w14 = m[14]
    var w15 = m[15]
    x7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x7, ((x4 >> 14) | (x4 << 50)) ^ ((x4 >> 18) | (x4 << 46)) ^ ((x4 >> 41) | (x4 << 23))), x6 ^ (x4 & (x5 ^ x6))), 0x428a2f98d728ae22), w0)
    x3 = u64.wrapping_add(x3, x7)
    x7 = u64.wrapping_add(u64.wrapping_add(x7, ((x0 >> 28) | (x0 << 36)) ^ ((x0 >> 34) | (x0 << 30)) ^ ((x0 >> 39) | (x0 << 25))), (x0 & x1) | (x2 & (x0 | x1)))
    x6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x6, ((x3 >> 14) | (x3 << 50)) ^ ((x3 >> 18) | (x3 << 46)) ^ ((x3 >> 41) | (x3 << 23))), x5 ^ (x3 & (x4 ^ x5))), 0x7137449123ef65cd), w1)
    x2 = u64.wrapping_add(x2, x6)
    x6 = u64.wrapping_add(u64.wrapping_add(x6, ((x7 >> 28) | (x7 << 36)) ^ ((x7 >> 34) | (x7 << 30)) ^ ((x7 >> 39) | (x7 << 25))), (x7 & x0) | (x1 & (x7 | x0)))
    x5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x5, ((x2 >> 14) | (x2 << 50)) ^ ((x2 >> 18) | (x2 << 46)) ^ ((x2 >> 41) | (x2 << 23))), x4 ^ (x2 & (x3 ^ x4))), 0xb5c0fbcfec4d3b2f), w2)
    x1 = u64.wrapping_add(x1, x5)
    x5 = u64.wrapping_add(u64.wrapping_add(x5, ((x6 >> 28) | (x6 << 36)) ^ ((x6 >> 34) | (x6 << 30)) ^ ((x6 >> 39) | (x6 << 25))), (x6 & x7) | (x0 & (x6 | x7)))
    x4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x4, ((x1 >> 14) | (x1 << 50)) ^ ((x1 >> 18) | (x1 << 46)) ^ ((x1 >> 41) | (x1 << 23))), x3 ^ (x1 & (x2 ^ x3))), 0xe9b5dba58189dbbc), w3)
    x0 = u64.wrapping_add(x0, x4)
    x4 = u64.wrapping_add(u64.wrapping_add(x4, ((x5 >> 28) | (x5 << 36)) ^ ((x5 >> 34) | (x5 << 30)) ^ ((x5 >> 39) | (x5 << 25))), (x5 & x6) | (x7 & (x5 | x6)))
    x3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x3, ((x0 >> 14) | (x0 << 50)) ^ ((x0 >> 18) | (x0 << 46)) ^ ((x0 >> 41) | (x0 << 23))), x2 ^ (x0 & (x1 ^ x2))), 0x3956c25bf348b538), w4)
    x7 = u64.wrapping_add(x7, x3)
    x3 = u64.wrapping_add(u64.wrapping_add(x3, ((x4 >> 28) | (x4 << 36)) ^ ((x4 >> 34) | (x4 << 30)) ^ ((x4 >> 39) | (x4 << 25))), (x4 & x5) | (x6 & (x4 | x5)))
    x2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x2, ((x7 >> 14) | (x7 << 50)) ^ ((x7 >> 18) | (x7 << 46)) ^ ((x7 >> 41) | (x7 << 23))), x1 ^ (x7 & (x0 ^ x1))), 0x59f111f1b605d019), w5)
    x6 = u64.wrapping_add(x6, x2)
    x2 = u64.wrapping_add(u64.wrapping_add(x2, ((x3 >> 28) | (x3 << 36)) ^ ((x3 >> 34) | (x3 << 30)) ^ ((x3 >> 39) | (x3 << 25))), (x3 & x4) | (x5 & (x3 | x4)))
    x1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x1, ((x6 >> 14) | (x6 << 50)) ^ ((x6 >> 18) | (x6 << 46)) ^ ((x6 >> 41) | (x6 << 23))), x0 ^ (x6 & (x7 ^ x0))), 0x923f82a4af194f9b), w6)
    x5 = u64.wrapping_add(x5, x1)
    x1 = u64.wrapping_add(u64.wrapping_add(x1, ((x2 >> 28) | (x2 << 36)) ^ ((x2 >> 34) | (x2 << 30)) ^ ((x2 >> 39) | (x2 << 25))), (x2 & x3) | (x4 & (x2 | x3)))
    x0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x0, ((x5 >> 14) | (x5 << 50)) ^ ((x5 >> 18) | (x5 << 46)) ^ ((x5 >> 41) | (x5 << 23))), x7 ^ (x5 & (x6 ^ x7))), 0xab1c5ed5da6d8118), w7)
    x4 = u64.wrapping_add(x4, x0)
    x0 = u64.wrapping_add(u64.wrapping_add(x0, ((x1 >> 28) | (x1 << 36)) ^ ((x1 >> 34) | (x1 << 30)) ^ ((x1 >> 39) | (x1 << 25))), (x1 & x2) | (x3 & (x1 | x2)))
    x7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x7, ((x4 >> 14) | (x4 << 50)) ^ ((x4 >> 18) | (x4 << 46)) ^ ((x4 >> 41) | (x4 << 23))), x6 ^ (x4 & (x5 ^ x6))), 0xd807aa98a3030242), w8)
    x3 = u64.wrapping_add(x3, x7)
    x7 = u64.wrapping_add(u64.wrapping_add(x7, ((x0 >> 28) | (x0 << 36)) ^ ((x0 >> 34) | (x0 << 30)) ^ ((x0 >> 39) | (x0 << 25))), (x0 & x1) | (x2 & (x0 | x1)))
    x6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x6, ((x3 >> 14) | (x3 << 50)) ^ ((x3 >> 18) | (x3 << 46)) ^ ((x3 >> 41) | (x3 << 23))), x5 ^ (x3 & (x4 ^ x5))), 0x12835b0145706fbe), w9)
    x2 = u64.wrapping_add(x2, x6)
    x6 = u64.wrapping_add(u64.wrapping_add(x6, ((x7 >> 28) | (x7 << 36)) ^ ((x7 >> 34) | (x7 << 30)) ^ ((x7 >> 39) | (x7 << 25))), (x7 & x0) | (x1 & (x7 | x0)))
    x5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x5, ((x2 >> 14) | (x2 << 50)) ^ ((x2 >> 18) | (x2 << 46)) ^ ((x2 >> 41) | (x2 << 23))), x4 ^ (x2 & (x3 ^ x4))), 0x243185be4ee4b28c), w10)
    x1 = u64.wrapping_add(x1, x5)
    x5 = u64.wrapping_add(u64.wrapping_add(x5, ((x6 >> 28) | (x6 << 36)) ^ ((x6 >> 34) | (x6 << 30)) ^ ((x6 >> 39) | (x6 << 25))), (x6 & x7) | (x0 & (x6 | x7)))
    x4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x4, ((x1 >> 14) | (x1 << 50)) ^ ((x1 >> 18) | (x1 << 46)) ^ ((x1 >> 41) | (x1 << 23))), x3 ^ (x1 & (x2 ^ x3))), 0x550c7dc3d5ffb4e2), w11)
    x0 = u64.wrapping_add(x0, x4)
    x4 = u64.wrapping_add(u64.wrapping_add(x4, ((x5 >> 28) | (x5 << 36)) ^ ((x5 >> 34) | (x5 << 30)) ^ ((x5 >> 39) | (x5 << 25))), (x5 & x6) | (x7 & (x5 | x6)))
    x3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x3, ((x0 >> 14) | (x0 << 50)) ^ ((x0 >> 18) | (x0 << 46)) ^ ((x0 >> 41) | (x0 << 23))), x2 ^ (x0 & (x1 ^ x2))), 0x72be5d74f27b896f), w12)
    x7 = u64.wrapping_add(x7, x3)
    x3 = u64.wrapping_add(u64.wrapping_add(x3, ((x4 >> 28) | (x4 << 36)) ^ ((x4 >> 34) | (x4 << 30)) ^ ((x4 >> 39) | (x4 << 25))), (x4 & x5) | (x6 & (x4 | x5)))
    x2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x2, ((x7 >> 14) | (x7 << 50)) ^ ((x7 >> 18) | (x7 << 46)) ^ ((x7 >> 41) | (x7 << 23))), x1 ^ (x7 & (x0 ^ x1))), 0x80deb1fe3b1696b1), w13)
    x6 = u64.wrapping_add(x6, x2)
    x2 = u64.wrapping_add(u64.wrapping_add(x2, ((x3 >> 28) | (x3 << 36)) ^ ((x3 >> 34) | (x3 << 30)) ^ ((x3 >> 39) | (x3 << 25))), (x3 & x4) | (x5 & (x3 | x4)))
    x1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x1, ((x6 >> 14) | (x6 << 50)) ^ ((x6 >> 18) | (x6 << 46)) ^ ((x6 >> 41) | (x6 << 23))), x0 ^ (x6 & (x7 ^ x0))), 0x9bdc06a725c71235), w14)
    x5 = u64.wrapping_add(x5, x1)
    x1 = u64.wrapping_add(u64.wrapping_add(x1, ((x2 >> 28) | (x2 << 36)) ^ ((x2 >> 34) | (x2 << 30)) ^ ((x2 >> 39) | (x2 << 25))), (x2 & x3) | (x4 & (x2 | x3)))
    x0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x0, ((x5 >> 14) | (x5 << 50)) ^ ((x5 >> 18) | (x5 << 46)) ^ ((x5 >> 41) | (x5 << 23))), x7 ^ (x5 & (x6 ^ x7))), 0xc19bf174cf692694), w15)
    x4 = u64.wrapping_add(x4, x0)
    x0 = u64.wrapping_add(u64.wrapping_add(x0, ((x1 >> 28) | (x1 << 36)) ^ ((x1 >> 34) | (x1 << 30)) ^ ((x1 >> 39) | (x1 << 25))), (x1 & x2) | (x3 & (x1 | x2)))
    w0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w0, ((w14 >> 19) | (w14 << 45)) ^ ((w14 >> 61) | (w14 << 3)) ^ (w14 >> 6)), w9), ((w1 >> 1) | (w1 << 63)) ^ ((w1 >> 8) | (w1 << 56)) ^ (w1 >> 7))
    x7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x7, ((x4 >> 14) | (x4 << 50)) ^ ((x4 >> 18) | (x4 << 46)) ^ ((x4 >> 41) | (x4 << 23))), x6 ^ (x4 & (x5 ^ x6))), 0xe49b69c19ef14ad2), w0)
    x3 = u64.wrapping_add(x3, x7)
    x7 = u64.wrapping_add(u64.wrapping_add(x7, ((x0 >> 28) | (x0 << 36)) ^ ((x0 >> 34) | (x0 << 30)) ^ ((x0 >> 39) | (x0 << 25))), (x0 & x1) | (x2 & (x0 | x1)))
    w1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w1, ((w15 >> 19) | (w15 << 45)) ^ ((w15 >> 61) | (w15 << 3)) ^ (w15 >> 6)), w10), ((w2 >> 1) | (w2 << 63)) ^ ((w2 >> 8) | (w2 << 56)) ^ (w2 >> 7))
    x6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x6, ((x3 >> 14) | (x3 << 50)) ^ ((x3 >> 18) | (x3 << 46)) ^ ((x3 >> 41) | (x3 << 23))), x5 ^ (x3 & (x4 ^ x5))), 0xefbe4786384f25e3), w1)
    x2 = u64.wrapping_add(x2, x6)
    x6 = u64.wrapping_add(u64.wrapping_add(x6, ((x7 >> 28) | (x7 << 36)) ^ ((x7 >> 34) | (x7 << 30)) ^ ((x7 >> 39) | (x7 << 25))), (x7 & x0) | (x1 & (x7 | x0)))
    w2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w2, ((w0 >> 19) | (w0 << 45)) ^ ((w0 >> 61) | (w0 << 3)) ^ (w0 >> 6)), w11), ((w3 >> 1) | (w3 << 63)) ^ ((w3 >> 8) | (w3 << 56)) ^ (w3 >> 7))
    x5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x5, ((x2 >> 14) | (x2 << 50)) ^ ((x2 >> 18) | (x2 << 46)) ^ ((x2 >> 41) | (x2 << 23))), x4 ^ (x2 & (x3 ^ x4))), 0x0fc19dc68b8cd5b5), w2)
    x1 = u64.wrapping_add(x1, x5)
    x5 = u64.wrapping_add(u64.wrapping_add(x5, ((x6 >> 28) | (x6 << 36)) ^ ((x6 >> 34) | (x6 << 30)) ^ ((x6 >> 39) | (x6 << 25))), (x6 & x7) | (x0 & (x6 | x7)))
    w3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w3, ((w1 >> 19) | (w1 << 45)) ^ ((w1 >> 61) | (w1 << 3)) ^ (w1 >> 6)), w12), ((w4 >> 1) | (w4 << 63)) ^ ((w4 >> 8) | (w4 << 56)) ^ (w4 >> 7))
    x4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x4, ((x1 >> 14) | (x1 << 50)) ^ ((x1 >> 18) | (x1 << 46)) ^ ((x1 >> 41) | (x1 << 23))), x3 ^ (x1 & (x2 ^ x3))), 0x240ca1cc77ac9c65), w3)
    x0 = u64.wrapping_add(x0, x4)
    x4 = u64.wrapping_add(u64.wrapping_add(x4, ((x5 >> 28) | (x5 << 36)) ^ ((x5 >> 34) | (x5 << 30)) ^ ((x5 >> 39) | (x5 << 25))), (x5 & x6) | (x7 & (x5 | x6)))
    w4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w4, ((w2 >> 19) | (w2 << 45)) ^ ((w2 >> 61) | (w2 << 3)) ^ (w2 >> 6)), w13), ((w5 >> 1) | (w5 << 63)) ^ ((w5 >> 8) | (w5 << 56)) ^ (w5 >> 7))
    x3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x3, ((x0 >> 14) | (x0 << 50)) ^ ((x0 >> 18) | (x0 << 46)) ^ ((x0 >> 41) | (x0 << 23))), x2 ^ (x0 & (x1 ^ x2))), 0x2de92c6f592b0275), w4)
    x7 = u64.wrapping_add(x7, x3)
    x3 = u64.wrapping_add(u64.wrapping_add(x3, ((x4 >> 28) | (x4 << 36)) ^ ((x4 >> 34) | (x4 << 30)) ^ ((x4 >> 39) | (x4 << 25))), (x4 & x5) | (x6 & (x4 | x5)))
    w5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w5, ((w3 >> 19) | (w3 << 45)) ^ ((w3 >> 61) | (w3 << 3)) ^ (w3 >> 6)), w14), ((w6 >> 1) | (w6 << 63)) ^ ((w6 >> 8) | (w6 << 56)) ^ (w6 >> 7))
    x2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x2, ((x7 >> 14) | (x7 << 50)) ^ ((x7 >> 18) | (x7 << 46)) ^ ((x7 >> 41) | (x7 << 23))), x1 ^ (x7 & (x0 ^ x1))), 0x4a7484aa6ea6e483), w5)
    x6 = u64.wrapping_add(x6, x2)
    x2 = u64.wrapping_add(u64.wrapping_add(x2, ((x3 >> 28) | (x3 << 36)) ^ ((x3 >> 34) | (x3 << 30)) ^ ((x3 >> 39) | (x3 << 25))), (x3 & x4) | (x5 & (x3 | x4)))
    w6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w6, ((w4 >> 19) | (w4 << 45)) ^ ((w4 >> 61) | (w4 << 3)) ^ (w4 >> 6)), w15), ((w7 >> 1) | (w7 << 63)) ^ ((w7 >> 8) | (w7 << 56)) ^ (w7 >> 7))
    x1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x1, ((x6 >> 14) | (x6 << 50)) ^ ((x6 >> 18) | (x6 << 46)) ^ ((x6 >> 41) | (x6 << 23))), x0 ^ (x6 & (x7 ^ x0))), 0x5cb0a9dcbd41fbd4), w6)
    x5 = u64.wrapping_add(x5, x1)
    x1 = u64.wrapping_add(u64.wrapping_add(x1, ((x2 >> 28) | (x2 << 36)) ^ ((x2 >> 34) | (x2 << 30)) ^ ((x2 >> 39) | (x2 << 25))), (x2 & x3) | (x4 & (x2 | x3)))
    w7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w7, ((w5 >> 19) | (w5 << 45)) ^ ((w5 >> 61) | (w5 << 3)) ^ (w5 >> 6)), w0), ((w8 >> 1) | (w8 << 63)) ^ ((w8 >> 8) | (w8 << 56)) ^ (w8 >> 7))
    x0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x0, ((x5 >> 14) | (x5 << 50)) ^ ((x5 >> 18) | (x5 << 46)) ^ ((x5 >> 41) | (x5 << 23))), x7 ^ (x5 & (x6 ^ x7))), 0x76f988da831153b5), w7)
    x4 = u64.wrapping_add(x4, x0)
    x0 = u64.wrapping_add(u64.wrapping_add(x0, ((x1 >> 28) | (x1 << 36)) ^ ((x1 >> 34) | (x1 << 30)) ^ ((x1 >> 39) | (x1 << 25))), (x1 & x2) | (x3 & (x1 | x2)))
    w8 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w8, ((w6 >> 19) | (w6 << 45)) ^ ((w6 >> 61) | (w6 << 3)) ^ (w6 >> 6)), w1), ((w9 >> 1) | (w9 << 63)) ^ ((w9 >> 8) | (w9 << 56)) ^ (w9 >> 7))
    x7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x7, ((x4 >> 14) | (x4 << 50)) ^ ((x4 >> 18) | (x4 << 46)) ^ ((x4 >> 41) | (x4 << 23))), x6 ^ (x4 & (x5 ^ x6))), 0x983e5152ee66dfab), w8)
    x3 = u64.wrapping_add(x3, x7)
    x7 = u64.wrapping_add(u64.wrapping_add(x7, ((x0 >> 28) | (x0 << 36)) ^ ((x0 >> 34) | (x0 << 30)) ^ ((x0 >> 39) | (x0 << 25))), (x0 & x1) | (x2 & (x0 | x1)))
    w9 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w9, ((w7 >> 19) | (w7 << 45)) ^ ((w7 >> 61) | (w7 << 3)) ^ (w7 >> 6)), w2), ((w10 >> 1) | (w10 << 63)) ^ ((w10 >> 8) | (w10 << 56)) ^ (w10 >> 7))
    x6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x6, ((x3 >> 14) | (x3 << 50)) ^ ((x3 >> 18) | (x3 << 46)) ^ ((x3 >> 41) | (x3 << 23))), x5 ^ (x3 & (x4 ^ x5))), 0xa831c66d2db43210), w9)
    x2 = u64.wrapping_add(x2, x6)
    x6 = u64.wrapping_add(u64.wrapping_add(x6, ((x7 >> 28) | (x7 << 36)) ^ ((x7 >> 34) | (x7 << 30)) ^ ((x7 >> 39) | (x7 << 25))), (x7 & x0) | (x1 & (x7 | x0)))
    w10 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w10, ((w8 >> 19) | (w8 << 45)) ^ ((w8 >> 61) | (w8 << 3)) ^ (w8 >> 6)), w3), ((w11 >> 1) | (w11 << 63)) ^ ((w11 >> 8) | (w11 << 56)) ^ (w11 >> 7))
    x5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x5, ((x2 >> 14) | (x2 << 50)) ^ ((x2 >> 18) | (x2 << 46)) ^ ((x2 >> 41) | (x2 << 23))), x4 ^ (x2 & (x3 ^ x4))), 0xb00327c898fb213f), w10)
    x1 = u64.wrapping_add(x1, x5)
    x5 = u64.wrapping_add(u64.wrapping_add(x5, ((x6 >> 28) | (x6 << 36)) ^ ((x6 >> 34) | (x6 << 30)) ^ ((x6 >> 39) | (x6 << 25))), (x6 & x7) | (x0 & (x6 | x7)))
    w11 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w11, ((w9 >> 19) | (w9 << 45)) ^ ((w9 >> 61) | (w9 << 3)) ^ (w9 >> 6)), w4), ((w12 >> 1) | (w12 << 63)) ^ ((w12 >> 8) | (w12 << 56)) ^ (w12 >> 7))
    x4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x4, ((x1 >> 14) | (x1 << 50)) ^ ((x1 >> 18) | (x1 << 46)) ^ ((x1 >> 41) | (x1 << 23))), x3 ^ (x1 & (x2 ^ x3))), 0xbf597fc7beef0ee4), w11)
    x0 = u64.wrapping_add(x0, x4)
    x4 = u64.wrapping_add(u64.wrapping_add(x4, ((x5 >> 28) | (x5 << 36)) ^ ((x5 >> 34) | (x5 << 30)) ^ ((x5 >> 39) | (x5 << 25))), (x5 & x6) | (x7 & (x5 | x6)))
    w12 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w12, ((w10 >> 19) | (w10 << 45)) ^ ((w10 >> 61) | (w10 << 3)) ^ (w10 >> 6)), w5), ((w13 >> 1) | (w13 << 63)) ^ ((w13 >> 8) | (w13 << 56)) ^ (w13 >> 7))
    x3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x3, ((x0 >> 14) | (x0 << 50)) ^ ((x0 >> 18) | (x0 << 46)) ^ ((x0 >> 41) | (x0 << 23))), x2 ^ (x0 & (x1 ^ x2))), 0xc6e00bf33da88fc2), w12)
    x7 = u64.wrapping_add(x7, x3)
    x3 = u64.wrapping_add(u64.wrapping_add(x3, ((x4 >> 28) | (x4 << 36)) ^ ((x4 >> 34) | (x4 << 30)) ^ ((x4 >> 39) | (x4 << 25))), (x4 & x5) | (x6 & (x4 | x5)))
    w13 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w13, ((w11 >> 19) | (w11 << 45)) ^ ((w11 >> 61) | (w11 << 3)) ^ (w11 >> 6)), w6), ((w14 >> 1) | (w14 << 63)) ^ ((w14 >> 8) | (w14 << 56)) ^ (w14 >> 7))
    x2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x2, ((x7 >> 14) | (x7 << 50)) ^ ((x7 >> 18) | (x7 << 46)) ^ ((x7 >> 41) | (x7 << 23))), x1 ^ (x7 & (x0 ^ x1))), 0xd5a79147930aa725), w13)
    x6 = u64.wrapping_add(x6, x2)
    x2 = u64.wrapping_add(u64.wrapping_add(x2, ((x3 >> 28) | (x3 << 36)) ^ ((x3 >> 34) | (x3 << 30)) ^ ((x3 >> 39) | (x3 << 25))), (x3 & x4) | (x5 & (x3 | x4)))
    w14 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w14, ((w12 >> 19) | (w12 << 45)) ^ ((w12 >> 61) | (w12 << 3)) ^ (w12 >> 6)), w7), ((w15 >> 1) | (w15 << 63)) ^ ((w15 >> 8) | (w15 << 56)) ^ (w15 >> 7))
    x1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x1, ((x6 >> 14) | (x6 << 50)) ^ ((x6 >> 18) | (x6 << 46)) ^ ((x6 >> 41) | (x6 << 23))), x0 ^ (x6 & (x7 ^ x0))), 0x06ca6351e003826f), w14)
    x5 = u64.wrapping_add(x5, x1)
    x1 = u64.wrapping_add(u64.wrapping_add(x1, ((x2 >> 28) | (x2 << 36)) ^ ((x2 >> 34) | (x2 << 30)) ^ ((x2 >> 39) | (x2 << 25))), (x2 & x3) | (x4 & (x2 | x3)))
    w15 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w15, ((w13 >> 19) | (w13 << 45)) ^ ((w13 >> 61) | (w13 << 3)) ^ (w13 >> 6)), w8), ((w0 >> 1) | (w0 << 63)) ^ ((w0 >> 8) | (w0 << 56)) ^ (w0 >> 7))
    x0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x0, ((x5 >> 14) | (x5 << 50)) ^ ((x5 >> 18) | (x5 << 46)) ^ ((x5 >> 41) | (x5 << 23))), x7 ^ (x5 & (x6 ^ x7))), 0x142929670a0e6e70), w15)
    x4 = u64.wrapping_add(x4, x0)
    x0 = u64.wrapping_add(u64.wrapping_add(x0, ((x1 >> 28) | (x1 << 36)) ^ ((x1 >> 34) | (x1 << 30)) ^ ((x1 >> 39) | (x1 << 25))), (x1 & x2) | (x3 & (x1 | x2)))
    w0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w0, ((w14 >> 19) | (w14 << 45)) ^ ((w14 >> 61) | (w14 << 3)) ^ (w14 >> 6)), w9), ((w1 >> 1) | (w1 << 63)) ^ ((w1 >> 8) | (w1 << 56)) ^ (w1 >> 7))
    x7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x7, ((x4 >> 14) | (x4 << 50)) ^ ((x4 >> 18) | (x4 << 46)) ^ ((x4 >> 41) | (x4 << 23))), x6 ^ (x4 & (x5 ^ x6))), 0x27b70a8546d22ffc), w0)
    x3 = u64.wrapping_add(x3, x7)
    x7 = u64.wrapping_add(u64.wrapping_add(x7, ((x0 >> 28) | (x0 << 36)) ^ ((x0 >> 34) | (x0 << 30)) ^ ((x0 >> 39) | (x0 << 25))), (x0 & x1) | (x2 & (x0 | x1)))
    w1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w1, ((w15 >> 19) | (w15 << 45)) ^ ((w15 >> 61) | (w15 << 3)) ^ (w15 >> 6)), w10), ((w2 >> 1) | (w2 << 63)) ^ ((w2 >> 8) | (w2 << 56)) ^ (w2 >> 7))
    x6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x6, ((x3 >> 14) | (x3 << 50)) ^ ((x3 >> 18) | (x3 << 46)) ^ ((x3 >> 41) | (x3 << 23))), x5 ^ (x3 & (x4 ^ x5))), 0x2e1b21385c26c926), w1)
    x2 = u64.wrapping_add(x2, x6)
    x6 = u64.wrapping_add(u64.wrapping_add(x6, ((x7 >> 28) | (x7 << 36)) ^ ((x7 >> 34) | (x7 << 30)) ^ ((x7 >> 39) | (x7 << 25))), (x7 & x0) | (x1 & (x7 | x0)))
    w2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w2, ((w0 >> 19) | (w0 << 45)) ^ ((w0 >> 61) | (w0 << 3)) ^ (w0 >> 6)), w11), ((w3 >> 1) | (w3 << 63)) ^ ((w3 >> 8) | (w3 << 56)) ^ (w3 >> 7))
    x5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x5, ((x2 >> 14) | (x2 << 50)) ^ ((x2 >> 18) | (x2 << 46)) ^ ((x2 >> 41) | (x2 << 23))), x4 ^ (x2 & (x3 ^ x4))), 0x4d2c6dfc5ac42aed), w2)
    x1 = u64.wrapping_add(x1, x5)
    x5 = u64.wrapping_add(u64.wrapping_add(x5, ((x6 >> 28) | (x6 << 36)) ^ ((x6 >> 34) | (x6 << 30)) ^ ((x6 >> 39) | (x6 << 25))), (x6 & x7) | (x0 & (x6 | x7)))
    w3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w3, ((w1 >> 19) | (w1 << 45)) ^ ((w1 >> 61) | (w1 << 3)) ^ (w1 >> 6)), w12), ((w4 >> 1) | (w4 << 63)) ^ ((w4 >> 8) | (w4 << 56)) ^ (w4 >> 7))
    x4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x4, ((x1 >> 14) | (x1 << 50)) ^ ((x1 >> 18) | (x1 << 46)) ^ ((x1 >> 41) | (x1 << 23))), x3 ^ (x1 & (x2 ^ x3))), 0x53380d139d95b3df), w3)
    x0 = u64.wrapping_add(x0, x4)
    x4 = u64.wrapping_add(u64.wrapping_add(x4, ((x5 >> 28) | (x5 << 36)) ^ ((x5 >> 34) | (x5 << 30)) ^ ((x5 >> 39) | (x5 << 25))), (x5 & x6) | (x7 & (x5 | x6)))
    w4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w4, ((w2 >> 19) | (w2 << 45)) ^ ((w2 >> 61) | (w2 << 3)) ^ (w2 >> 6)), w13), ((w5 >> 1) | (w5 << 63)) ^ ((w5 >> 8) | (w5 << 56)) ^ (w5 >> 7))
    x3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x3, ((x0 >> 14) | (x0 << 50)) ^ ((x0 >> 18) | (x0 << 46)) ^ ((x0 >> 41) | (x0 << 23))), x2 ^ (x0 & (x1 ^ x2))), 0x650a73548baf63de), w4)
    x7 = u64.wrapping_add(x7, x3)
    x3 = u64.wrapping_add(u64.wrapping_add(x3, ((x4 >> 28) | (x4 << 36)) ^ ((x4 >> 34) | (x4 << 30)) ^ ((x4 >> 39) | (x4 << 25))), (x4 & x5) | (x6 & (x4 | x5)))
    w5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w5, ((w3 >> 19) | (w3 << 45)) ^ ((w3 >> 61) | (w3 << 3)) ^ (w3 >> 6)), w14), ((w6 >> 1) | (w6 << 63)) ^ ((w6 >> 8) | (w6 << 56)) ^ (w6 >> 7))
    x2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x2, ((x7 >> 14) | (x7 << 50)) ^ ((x7 >> 18) | (x7 << 46)) ^ ((x7 >> 41) | (x7 << 23))), x1 ^ (x7 & (x0 ^ x1))), 0x766a0abb3c77b2a8), w5)
    x6 = u64.wrapping_add(x6, x2)
    x2 = u64.wrapping_add(u64.wrapping_add(x2, ((x3 >> 28) | (x3 << 36)) ^ ((x3 >> 34) | (x3 << 30)) ^ ((x3 >> 39) | (x3 << 25))), (x3 & x4) | (x5 & (x3 | x4)))
    w6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w6, ((w4 >> 19) | (w4 << 45)) ^ ((w4 >> 61) | (w4 << 3)) ^ (w4 >> 6)), w15), ((w7 >> 1) | (w7 << 63)) ^ ((w7 >> 8) | (w7 << 56)) ^ (w7 >> 7))
    x1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x1, ((x6 >> 14) | (x6 << 50)) ^ ((x6 >> 18) | (x6 << 46)) ^ ((x6 >> 41) | (x6 << 23))), x0 ^ (x6 & (x7 ^ x0))), 0x81c2c92e47edaee6), w6)
    x5 = u64.wrapping_add(x5, x1)
    x1 = u64.wrapping_add(u64.wrapping_add(x1, ((x2 >> 28) | (x2 << 36)) ^ ((x2 >> 34) | (x2 << 30)) ^ ((x2 >> 39) | (x2 << 25))), (x2 & x3) | (x4 & (x2 | x3)))
    w7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w7, ((w5 >> 19) | (w5 << 45)) ^ ((w5 >> 61) | (w5 << 3)) ^ (w5 >> 6)), w0), ((w8 >> 1) | (w8 << 63)) ^ ((w8 >> 8) | (w8 << 56)) ^ (w8 >> 7))
    x0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x0, ((x5 >> 14) | (x5 << 50)) ^ ((x5 >> 18) | (x5 << 46)) ^ ((x5 >> 41) | (x5 << 23))), x7 ^ (x5 & (x6 ^ x7))), 0x92722c851482353b), w7)
    x4 = u64.wrapping_add(x4, x0)
    x0 = u64.wrapping_add(u64.wrapping_add(x0, ((x1 >> 28) | (x1 << 36)) ^ ((x1 >> 34) | (x1 << 30)) ^ ((x1 >> 39) | (x1 << 25))), (x1 & x2) | (x3 & (x1 | x2)))
    w8 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w8, ((w6 >> 19) | (w6 << 45)) ^ ((w6 >> 61) | (w6 << 3)) ^ (w6 >> 6)), w1), ((w9 >> 1) | (w9 << 63)) ^ ((w9 >> 8) | (w9 << 56)) ^ (w9 >> 7))
    x7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x7, ((x4 >> 14) | (x4 << 50)) ^ ((x4 >> 18) | (x4 << 46)) ^ ((x4 >> 41) | (x4 << 23))), x6 ^ (x4 & (x5 ^ x6))), 0xa2bfe8a14cf10364), w8)
    x3 = u64.wrapping_add(x3, x7)
    x7 = u64.wrapping_add(u64.wrapping_add(x7, ((x0 >> 28) | (x0 << 36)) ^ ((x0 >> 34) | (x0 << 30)) ^ ((x0 >> 39) | (x0 << 25))), (x0 & x1) | (x2 & (x0 | x1)))
    w9 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w9, ((w7 >> 19) | (w7 << 45)) ^ ((w7 >> 61) | (w7 << 3)) ^ (w7 >> 6)), w2), ((w10 >> 1) | (w10 << 63)) ^ ((w10 >> 8) | (w10 << 56)) ^ (w10 >> 7))
    x6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x6, ((x3 >> 14) | (x3 << 50)) ^ ((x3 >> 18) | (x3 << 46)) ^ ((x3 >> 41) | (x3 << 23))), x5 ^ (x3 & (x4 ^ x5))), 0xa81a664bbc423001), w9)
    x2 = u64.wrapping_add(x2, x6)
    x6 = u64.wrapping_add(u64.wrapping_add(x6, ((x7 >> 28) | (x7 << 36)) ^ ((x7 >> 34) | (x7 << 30)) ^ ((x7 >> 39) | (x7 << 25))), (x7 & x0) | (x1 & (x7 | x0)))
    w10 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w10, ((w8 >> 19) | (w8 << 45)) ^ ((w8 >> 61) | (w8 << 3)) ^ (w8 >> 6)), w3), ((w11 >> 1) | (w11 << 63)) ^ ((w11 >> 8) | (w11 << 56)) ^ (w11 >> 7))
    x5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x5, ((x2 >> 14) | (x2 << 50)) ^ ((x2 >> 18) | (x2 << 46)) ^ ((x2 >> 41) | (x2 << 23))), x4 ^ (x2 & (x3 ^ x4))), 0xc24b8b70d0f89791), w10)
    x1 = u64.wrapping_add(x1, x5)
    x5 = u64.wrapping_add(u64.wrapping_add(x5, ((x6 >> 28) | (x6 << 36)) ^ ((x6 >> 34) | (x6 << 30)) ^ ((x6 >> 39) | (x6 << 25))), (x6 & x7) | (x0 & (x6 | x7)))
    w11 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w11, ((w9 >> 19) | (w9 << 45)) ^ ((w9 >> 61) | (w9 << 3)) ^ (w9 >> 6)), w4), ((w12 >> 1) | (w12 << 63)) ^ ((w12 >> 8) | (w12 << 56)) ^ (w12 >> 7))
    x4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x4, ((x1 >> 14) | (x1 << 50)) ^ ((x1 >> 18) | (x1 << 46)) ^ ((x1 >> 41) | (x1 << 23))), x3 ^ (x1 & (x2 ^ x3))), 0xc76c51a30654be30), w11)
    x0 = u64.wrapping_add(x0, x4)
    x4 = u64.wrapping_add(u64.wrapping_add(x4, ((x5 >> 28) | (x5 << 36)) ^ ((x5 >> 34) | (x5 << 30)) ^ ((x5 >> 39) | (x5 << 25))), (x5 & x6) | (x7 & (x5 | x6)))
    w12 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w12, ((w10 >> 19) | (w10 << 45)) ^ ((w10 >> 61) | (w10 << 3)) ^ (w10 >> 6)), w5), ((w13 >> 1) | (w13 << 63)) ^ ((w13 >> 8) | (w13 << 56)) ^ (w13 >> 7))
    x3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x3, ((x0 >> 14) | (x0 << 50)) ^ ((x0 >> 18) | (x0 << 46)) ^ ((x0 >> 41) | (x0 << 23))), x2 ^ (x0 & (x1 ^ x2))), 0xd192e819d6ef5218), w12)
    x7 = u64.wrapping_add(x7, x3)
    x3 = u64.wrapping_add(u64.wrapping_add(x3, ((x4 >> 28) | (x4 << 36)) ^ ((x4 >> 34) | (x4 << 30)) ^ ((x4 >> 39) | (x4 << 25))), (x4 & x5) | (x6 & (x4 | x5)))
    w13 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w13, ((w11 >> 19) | (w11 << 45)) ^ ((w11 >> 61) | (w11 << 3)) ^ (w11 >> 6)), w6), ((w14 >> 1) | (w14 << 63)) ^ ((w14 >> 8) | (w14 << 56)) ^ (w14 >> 7))
    x2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x2, ((x7 >> 14) | (x7 << 50)) ^ ((x7 >> 18) | (x7 << 46)) ^ ((x7 >> 41) | (x7 << 23))), x1 ^ (x7 & (x0 ^ x1))), 0xd69906245565a910), w13)
    x6 = u64.wrapping_add(x6, x2)
    x2 = u64.wrapping_add(u64.wrapping_add(x2, ((x3 >> 28) | (x3 << 36)) ^ ((x3 >> 34) | (x3 << 30)) ^ ((x3 >> 39) | (x3 << 25))), (x3 & x4) | (x5 & (x3 | x4)))
    w14 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w14, ((w12 >> 19) | (w12 << 45)) ^ ((w12 >> 61) | (w12 << 3)) ^ (w12 >> 6)), w7), ((w15 >> 1) | (w15 << 63)) ^ ((w15 >> 8) | (w15 << 56)) ^ (w15 >> 7))
    x1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x1, ((x6 >> 14) | (x6 << 50)) ^ ((x6 >> 18) | (x6 << 46)) ^ ((x6 >> 41) | (x6 << 23))), x0 ^ (x6 & (x7 ^ x0))), 0xf40e35855771202a), w14)
    x5 = u64.wrapping_add(x5, x1)
    x1 = u64.wrapping_add(u64.wrapping_add(x1, ((x2 >> 28) | (x2 << 36)) ^ ((x2 >> 34) | (x2 << 30)) ^ ((x2 >> 39) | (x2 << 25))), (x2 & x3) | (x4 & (x2 | x3)))
    w15 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w15, ((w13 >> 19) | (w13 << 45)) ^ ((w13 >> 61) | (w13 << 3)) ^ (w13 >> 6)), w8), ((w0 >> 1) | (w0 << 63)) ^ ((w0 >> 8) | (w0 << 56)) ^ (w0 >> 7))
    x0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x0, ((x5 >> 14) | (x5 << 50)) ^ ((x5 >> 18) | (x5 << 46)) ^ ((x5 >> 41) | (x5 << 23))), x7 ^ (x5 & (x6 ^ x7))), 0x106aa07032bbd1b8), w15)
    x4 = u64.wrapping_add(x4, x0)
    x0 = u64.wrapping_add(u64.wrapping_add(x0, ((x1 >> 28) | (x1 << 36)) ^ ((x1 >> 34) | (x1 << 30)) ^ ((x1 >> 39) | (x1 << 25))), (x1 & x2) | (x3 & (x1 | x2)))
    w0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w0, ((w14 >> 19) | (w14 << 45)) ^ ((w14 >> 61) | (w14 << 3)) ^ (w14 >> 6)), w9), ((w1 >> 1) | (w1 << 63)) ^ ((w1 >> 8) | (w1 << 56)) ^ (w1 >> 7))
    x7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x7, ((x4 >> 14) | (x4 << 50)) ^ ((x4 >> 18) | (x4 << 46)) ^ ((x4 >> 41) | (x4 << 23))), x6 ^ (x4 & (x5 ^ x6))), 0x19a4c116b8d2d0c8), w0)
    x3 = u64.wrapping_add(x3, x7)
    x7 = u64.wrapping_add(u64.wrapping_add(x7, ((x0 >> 28) | (x0 << 36)) ^ ((x0 >> 34) | (x0 << 30)) ^ ((x0 >> 39) | (x0 << 25))), (x0 & x1) | (x2 & (x0 | x1)))
    w1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w1, ((w15 >> 19) | (w15 << 45)) ^ ((w15 >> 61) | (w15 << 3)) ^ (w15 >> 6)), w10), ((w2 >> 1) | (w2 << 63)) ^ ((w2 >> 8) | (w2 << 56)) ^ (w2 >> 7))
    x6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x6, ((x3 >> 14) | (x3 << 50)) ^ ((x3 >> 18) | (x3 << 46)) ^ ((x3 >> 41) | (x3 << 23))), x5 ^ (x3 & (x4 ^ x5))), 0x1e376c085141ab53), w1)
    x2 = u64.wrapping_add(x2, x6)
    x6 = u64.wrapping_add(u64.wrapping_add(x6, ((x7 >> 28) | (x7 << 36)) ^ ((x7 >> 34) | (x7 << 30)) ^ ((x7 >> 39) | (x7 << 25))), (x7 & x0) | (x1 & (x7 | x0)))
    w2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w2, ((w0 >> 19) | (w0 << 45)) ^ ((w0 >> 61) | (w0 << 3)) ^ (w0 >> 6)), w11), ((w3 >> 1) | (w3 << 63)) ^ ((w3 >> 8) | (w3 << 56)) ^ (w3 >> 7))
    x5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x5, ((x2 >> 14) | (x2 << 50)) ^ ((x2 >> 18) | (x2 << 46)) ^ ((x2 >> 41) | (x2 << 23))), x4 ^ (x2 & (x3 ^ x4))), 0x2748774cdf8eeb99), w2)
    x1 = u64.wrapping_add(x1, x5)
    x5 = u64.wrapping_add(u64.wrapping_add(x5, ((x6 >> 28) | (x6 << 36)) ^ ((x6 >> 34) | (x6 << 30)) ^ ((x6 >> 39) | (x6 << 25))), (x6 & x7) | (x0 & (x6 | x7)))
    w3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w3, ((w1 >> 19) | (w1 << 45)) ^ ((w1 >> 61) | (w1 << 3)) ^ (w1 >> 6)), w12), ((w4 >> 1) | (w4 << 63)) ^ ((w4 >> 8) | (w4 << 56)) ^ (w4 >> 7))
    x4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x4, ((x1 >> 14) | (x1 << 50)) ^ ((x1 >> 18) | (x1 << 46)) ^ ((x1 >> 41) | (x1 << 23))), x3 ^ (x1 & (x2 ^ x3))), 0x34b0bcb5e19b48a8), w3)
    x0 = u64.wrapping_add(x0, x4)
    x4 = u64.wrapping_add(u64.wrapping_add(x4, ((x5 >> 28) | (x5 << 36)) ^ ((x5 >> 34) | (x5 << 30)) ^ ((x5 >> 39) | (x5 << 25))), (x5 & x6) | (x7 & (x5 | x6)))
    w4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w4, ((w2 >> 19) | (w2 << 45)) ^ ((w2 >> 61) | (w2 << 3)) ^ (w2 >> 6)), w13), ((w5 >> 1) | (w5 << 63)) ^ ((w5 >> 8) | (w5 << 56)) ^ (w5 >> 7))
    x3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x3, ((x0 >> 14) | (x0 << 50)) ^ ((x0 >> 18) | (x0 << 46)) ^ ((x0 >> 41) | (x0 << 23))), x2 ^ (x0 & (x1 ^ x2))), 0x391c0cb3c5c95a63), w4)
    x7 = u64.wrapping_add(x7, x3)
    x3 = u64.wrapping_add(u64.wrapping_add(x3, ((x4 >> 28) | (x4 << 36)) ^ ((x4 >> 34) | (x4 << 30)) ^ ((x4 >> 39) | (x4 << 25))), (x4 & x5) | (x6 & (x4 | x5)))
    w5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w5, ((w3 >> 19) | (w3 << 45)) ^ ((w3 >> 61) | (w3 << 3)) ^ (w3 >> 6)), w14), ((w6 >> 1) | (w6 << 63)) ^ ((w6 >> 8) | (w6 << 56)) ^ (w6 >> 7))
    x2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x2, ((x7 >> 14) | (x7 << 50)) ^ ((x7 >> 18) | (x7 << 46)) ^ ((x7 >> 41) | (x7 << 23))), x1 ^ (x7 & (x0 ^ x1))), 0x4ed8aa4ae3418acb), w5)
    x6 = u64.wrapping_add(x6, x2)
    x2 = u64.wrapping_add(u64.wrapping_add(x2, ((x3 >> 28) | (x3 << 36)) ^ ((x3 >> 34) | (x3 << 30)) ^ ((x3 >> 39) | (x3 << 25))), (x3 & x4) | (x5 & (x3 | x4)))
    w6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w6, ((w4 >> 19) | (w4 << 45)) ^ ((w4 >> 61) | (w4 << 3)) ^ (w4 >> 6)), w15), ((w7 >> 1) | (w7 << 63)) ^ ((w7 >> 8) | (w7 << 56)) ^ (w7 >> 7))
    x1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x1, ((x6 >> 14) | (x6 << 50)) ^ ((x6 >> 18) | (x6 << 46)) ^ ((x6 >> 41) | (x6 << 23))), x0 ^ (x6 & (x7 ^ x0))), 0x5b9cca4f7763e373), w6)
    x5 = u64.wrapping_add(x5, x1)
    x1 = u64.wrapping_add(u64.wrapping_add(x1, ((x2 >> 28) | (x2 << 36)) ^ ((x2 >> 34) | (x2 << 30)) ^ ((x2 >> 39) | (x2 << 25))), (x2 & x3) | (x4 & (x2 | x3)))
    w7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w7, ((w5 >> 19) | (w5 << 45)) ^ ((w5 >> 61) | (w5 << 3)) ^ (w5 >> 6)), w0), ((w8 >> 1) | (w8 << 63)) ^ ((w8 >> 8) | (w8 << 56)) ^ (w8 >> 7))
    x0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x0, ((x5 >> 14) | (x5 << 50)) ^ ((x5 >> 18) | (x5 << 46)) ^ ((x5 >> 41) | (x5 << 23))), x7 ^ (x5 & (x6 ^ x7))), 0x682e6ff3d6b2b8a3), w7)
    x4 = u64.wrapping_add(x4, x0)
    x0 = u64.wrapping_add(u64.wrapping_add(x0, ((x1 >> 28) | (x1 << 36)) ^ ((x1 >> 34) | (x1 << 30)) ^ ((x1 >> 39) | (x1 << 25))), (x1 & x2) | (x3 & (x1 | x2)))
    w8 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w8, ((w6 >> 19) | (w6 << 45)) ^ ((w6 >> 61) | (w6 << 3)) ^ (w6 >> 6)), w1), ((w9 >> 1) | (w9 << 63)) ^ ((w9 >> 8) | (w9 << 56)) ^ (w9 >> 7))
    x7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x7, ((x4 >> 14) | (x4 << 50)) ^ ((x4 >> 18) | (x4 << 46)) ^ ((x4 >> 41) | (x4 << 23))), x6 ^ (x4 & (x5 ^ x6))), 0x748f82ee5defb2fc), w8)
    x3 = u64.wrapping_add(x3, x7)
    x7 = u64.wrapping_add(u64.wrapping_add(x7, ((x0 >> 28) | (x0 << 36)) ^ ((x0 >> 34) | (x0 << 30)) ^ ((x0 >> 39) | (x0 << 25))), (x0 & x1) | (x2 & (x0 | x1)))
    w9 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w9, ((w7 >> 19) | (w7 << 45)) ^ ((w7 >> 61) | (w7 << 3)) ^ (w7 >> 6)), w2), ((w10 >> 1) | (w10 << 63)) ^ ((w10 >> 8) | (w10 << 56)) ^ (w10 >> 7))
    x6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x6, ((x3 >> 14) | (x3 << 50)) ^ ((x3 >> 18) | (x3 << 46)) ^ ((x3 >> 41) | (x3 << 23))), x5 ^ (x3 & (x4 ^ x5))), 0x78a5636f43172f60), w9)
    x2 = u64.wrapping_add(x2, x6)
    x6 = u64.wrapping_add(u64.wrapping_add(x6, ((x7 >> 28) | (x7 << 36)) ^ ((x7 >> 34) | (x7 << 30)) ^ ((x7 >> 39) | (x7 << 25))), (x7 & x0) | (x1 & (x7 | x0)))
    w10 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w10, ((w8 >> 19) | (w8 << 45)) ^ ((w8 >> 61) | (w8 << 3)) ^ (w8 >> 6)), w3), ((w11 >> 1) | (w11 << 63)) ^ ((w11 >> 8) | (w11 << 56)) ^ (w11 >> 7))
    x5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x5, ((x2 >> 14) | (x2 << 50)) ^ ((x2 >> 18) | (x2 << 46)) ^ ((x2 >> 41) | (x2 << 23))), x4 ^ (x2 & (x3 ^ x4))), 0x84c87814a1f0ab72), w10)
    x1 = u64.wrapping_add(x1, x5)
    x5 = u64.wrapping_add(u64.wrapping_add(x5, ((x6 >> 28) | (x6 << 36)) ^ ((x6 >> 34) | (x6 << 30)) ^ ((x6 >> 39) | (x6 << 25))), (x6 & x7) | (x0 & (x6 | x7)))
    w11 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w11, ((w9 >> 19) | (w9 << 45)) ^ ((w9 >> 61) | (w9 << 3)) ^ (w9 >> 6)), w4), ((w12 >> 1) | (w12 << 63)) ^ ((w12 >> 8) | (w12 << 56)) ^ (w12 >> 7))
    x4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x4, ((x1 >> 14) | (x1 << 50)) ^ ((x1 >> 18) | (x1 << 46)) ^ ((x1 >> 41) | (x1 << 23))), x3 ^ (x1 & (x2 ^ x3))), 0x8cc702081a6439ec), w11)
    x0 = u64.wrapping_add(x0, x4)
    x4 = u64.wrapping_add(u64.wrapping_add(x4, ((x5 >> 28) | (x5 << 36)) ^ ((x5 >> 34) | (x5 << 30)) ^ ((x5 >> 39) | (x5 << 25))), (x5 & x6) | (x7 & (x5 | x6)))
    w12 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w12, ((w10 >> 19) | (w10 << 45)) ^ ((w10 >> 61) | (w10 << 3)) ^ (w10 >> 6)), w5), ((w13 >> 1) | (w13 << 63)) ^ ((w13 >> 8) | (w13 << 56)) ^ (w13 >> 7))
    x3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x3, ((x0 >> 14) | (x0 << 50)) ^ ((x0 >> 18) | (x0 << 46)) ^ ((x0 >> 41) | (x0 << 23))), x2 ^ (x0 & (x1 ^ x2))), 0x90befffa23631e28), w12)
    x7 = u64.wrapping_add(x7, x3)
    x3 = u64.wrapping_add(u64.wrapping_add(x3, ((x4 >> 28) | (x4 << 36)) ^ ((x4 >> 34) | (x4 << 30)) ^ ((x4 >> 39) | (x4 << 25))), (x4 & x5) | (x6 & (x4 | x5)))
    w13 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w13, ((w11 >> 19) | (w11 << 45)) ^ ((w11 >> 61) | (w11 << 3)) ^ (w11 >> 6)), w6), ((w14 >> 1) | (w14 << 63)) ^ ((w14 >> 8) | (w14 << 56)) ^ (w14 >> 7))
    x2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x2, ((x7 >> 14) | (x7 << 50)) ^ ((x7 >> 18) | (x7 << 46)) ^ ((x7 >> 41) | (x7 << 23))), x1 ^ (x7 & (x0 ^ x1))), 0xa4506cebde82bde9), w13)
    x6 = u64.wrapping_add(x6, x2)
    x2 = u64.wrapping_add(u64.wrapping_add(x2, ((x3 >> 28) | (x3 << 36)) ^ ((x3 >> 34) | (x3 << 30)) ^ ((x3 >> 39) | (x3 << 25))), (x3 & x4) | (x5 & (x3 | x4)))
    w14 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w14, ((w12 >> 19) | (w12 << 45)) ^ ((w12 >> 61) | (w12 << 3)) ^ (w12 >> 6)), w7), ((w15 >> 1) | (w15 << 63)) ^ ((w15 >> 8) | (w15 << 56)) ^ (w15 >> 7))
    x1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x1, ((x6 >> 14) | (x6 << 50)) ^ ((x6 >> 18) | (x6 << 46)) ^ ((x6 >> 41) | (x6 << 23))), x0 ^ (x6 & (x7 ^ x0))), 0xbef9a3f7b2c67915), w14)
    x5 = u64.wrapping_add(x5, x1)
    x1 = u64.wrapping_add(u64.wrapping_add(x1, ((x2 >> 28) | (x2 << 36)) ^ ((x2 >> 34) | (x2 << 30)) ^ ((x2 >> 39) | (x2 << 25))), (x2 & x3) | (x4 & (x2 | x3)))
    w15 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w15, ((w13 >> 19) | (w13 << 45)) ^ ((w13 >> 61) | (w13 << 3)) ^ (w13 >> 6)), w8), ((w0 >> 1) | (w0 << 63)) ^ ((w0 >> 8) | (w0 << 56)) ^ (w0 >> 7))
    x0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x0, ((x5 >> 14) | (x5 << 50)) ^ ((x5 >> 18) | (x5 << 46)) ^ ((x5 >> 41) | (x5 << 23))), x7 ^ (x5 & (x6 ^ x7))), 0xc67178f2e372532b), w15)
    x4 = u64.wrapping_add(x4, x0)
    x0 = u64.wrapping_add(u64.wrapping_add(x0, ((x1 >> 28) | (x1 << 36)) ^ ((x1 >> 34) | (x1 << 30)) ^ ((x1 >> 39) | (x1 << 25))), (x1 & x2) | (x3 & (x1 | x2)))
    w0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w0, ((w14 >> 19) | (w14 << 45)) ^ ((w14 >> 61) | (w14 << 3)) ^ (w14 >> 6)), w9), ((w1 >> 1) | (w1 << 63)) ^ ((w1 >> 8) | (w1 << 56)) ^ (w1 >> 7))
    x7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x7, ((x4 >> 14) | (x4 << 50)) ^ ((x4 >> 18) | (x4 << 46)) ^ ((x4 >> 41) | (x4 << 23))), x6 ^ (x4 & (x5 ^ x6))), 0xca273eceea26619c), w0)
    x3 = u64.wrapping_add(x3, x7)
    x7 = u64.wrapping_add(u64.wrapping_add(x7, ((x0 >> 28) | (x0 << 36)) ^ ((x0 >> 34) | (x0 << 30)) ^ ((x0 >> 39) | (x0 << 25))), (x0 & x1) | (x2 & (x0 | x1)))
    w1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w1, ((w15 >> 19) | (w15 << 45)) ^ ((w15 >> 61) | (w15 << 3)) ^ (w15 >> 6)), w10), ((w2 >> 1) | (w2 << 63)) ^ ((w2 >> 8) | (w2 << 56)) ^ (w2 >> 7))
    x6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x6, ((x3 >> 14) | (x3 << 50)) ^ ((x3 >> 18) | (x3 << 46)) ^ ((x3 >> 41) | (x3 << 23))), x5 ^ (x3 & (x4 ^ x5))), 0xd186b8c721c0c207), w1)
    x2 = u64.wrapping_add(x2, x6)
    x6 = u64.wrapping_add(u64.wrapping_add(x6, ((x7 >> 28) | (x7 << 36)) ^ ((x7 >> 34) | (x7 << 30)) ^ ((x7 >> 39) | (x7 << 25))), (x7 & x0) | (x1 & (x7 | x0)))
    w2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w2, ((w0 >> 19) | (w0 << 45)) ^ ((w0 >> 61) | (w0 << 3)) ^ (w0 >> 6)), w11), ((w3 >> 1) | (w3 << 63)) ^ ((w3 >> 8) | (w3 << 56)) ^ (w3 >> 7))
    x5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x5, ((x2 >> 14) | (x2 << 50)) ^ ((x2 >> 18) | (x2 << 46)) ^ ((x2 >> 41) | (x2 << 23))), x4 ^ (x2 & (x3 ^ x4))), 0xeada7dd6cde0eb1e), w2)
    x1 = u64.wrapping_add(x1, x5)
    x5 = u64.wrapping_add(u64.wrapping_add(x5, ((x6 >> 28) | (x6 << 36)) ^ ((x6 >> 34) | (x6 << 30)) ^ ((x6 >> 39) | (x6 << 25))), (x6 & x7) | (x0 & (x6 | x7)))
    w3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w3, ((w1 >> 19) | (w1 << 45)) ^ ((w1 >> 61) | (w1 << 3)) ^ (w1 >> 6)), w12), ((w4 >> 1) | (w4 << 63)) ^ ((w4 >> 8) | (w4 << 56)) ^ (w4 >> 7))
    x4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x4, ((x1 >> 14) | (x1 << 50)) ^ ((x1 >> 18) | (x1 << 46)) ^ ((x1 >> 41) | (x1 << 23))), x3 ^ (x1 & (x2 ^ x3))), 0xf57d4f7fee6ed178), w3)
    x0 = u64.wrapping_add(x0, x4)
    x4 = u64.wrapping_add(u64.wrapping_add(x4, ((x5 >> 28) | (x5 << 36)) ^ ((x5 >> 34) | (x5 << 30)) ^ ((x5 >> 39) | (x5 << 25))), (x5 & x6) | (x7 & (x5 | x6)))
    w4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w4, ((w2 >> 19) | (w2 << 45)) ^ ((w2 >> 61) | (w2 << 3)) ^ (w2 >> 6)), w13), ((w5 >> 1) | (w5 << 63)) ^ ((w5 >> 8) | (w5 << 56)) ^ (w5 >> 7))
    x3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x3, ((x0 >> 14) | (x0 << 50)) ^ ((x0 >> 18) | (x0 << 46)) ^ ((x0 >> 41) | (x0 << 23))), x2 ^ (x0 & (x1 ^ x2))), 0x06f067aa72176fba), w4)
    x7 = u64.wrapping_add(x7, x3)
    x3 = u64.wrapping_add(u64.wrapping_add(x3, ((x4 >> 28) | (x4 << 36)) ^ ((x4 >> 34) | (x4 << 30)) ^ ((x4 >> 39) | (x4 << 25))), (x4 & x5) | (x6 & (x4 | x5)))
    w5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w5, ((w3 >> 19) | (w3 << 45)) ^ ((w3 >> 61) | (w3 << 3)) ^ (w3 >> 6)), w14), ((w6 >> 1) | (w6 << 63)) ^ ((w6 >> 8) | (w6 << 56)) ^ (w6 >> 7))
    x2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x2, ((x7 >> 14) | (x7 << 50)) ^ ((x7 >> 18) | (x7 << 46)) ^ ((x7 >> 41) | (x7 << 23))), x1 ^ (x7 & (x0 ^ x1))), 0x0a637dc5a2c898a6), w5)
    x6 = u64.wrapping_add(x6, x2)
    x2 = u64.wrapping_add(u64.wrapping_add(x2, ((x3 >> 28) | (x3 << 36)) ^ ((x3 >> 34) | (x3 << 30)) ^ ((x3 >> 39) | (x3 << 25))), (x3 & x4) | (x5 & (x3 | x4)))
    w6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w6, ((w4 >> 19) | (w4 << 45)) ^ ((w4 >> 61) | (w4 << 3)) ^ (w4 >> 6)), w15), ((w7 >> 1) | (w7 << 63)) ^ ((w7 >> 8) | (w7 << 56)) ^ (w7 >> 7))
    x1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x1, ((x6 >> 14) | (x6 << 50)) ^ ((x6 >> 18) | (x6 << 46)) ^ ((x6 >> 41) | (x6 << 23))), x0 ^ (x6 & (x7 ^ x0))), 0x113f9804bef90dae), w6)
    x5 = u64.wrapping_add(x5, x1)
    x1 = u64.wrapping_add(u64.wrapping_add(x1, ((x2 >> 28) | (x2 << 36)) ^ ((x2 >> 34) | (x2 << 30)) ^ ((x2 >> 39) | (x2 << 25))), (x2 & x3) | (x4 & (x2 | x3)))
    w7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w7, ((w5 >> 19) | (w5 << 45)) ^ ((w5 >> 61) | (w5 << 3)) ^ (w5 >> 6)), w0), ((w8 >> 1) | (w8 << 63)) ^ ((w8 >> 8) | (w8 << 56)) ^ (w8 >> 7))
    x0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x0, ((x5 >> 14) | (x5 << 50)) ^ ((x5 >> 18) | (x5 << 46)) ^ ((x5 >> 41) | (x5 << 23))), x7 ^ (x5 & (x6 ^ x7))), 0x1b710b35131c471b), w7)
    x4 = u64.wrapping_add(x4, x0)
    x0 = u64.wrapping_add(u64.wrapping_add(x0, ((x1 >> 28) | (x1 << 36)) ^ ((x1 >> 34) | (x1 << 30)) ^ ((x1 >> 39) | (x1 << 25))), (x1 & x2) | (x3 & (x1 | x2)))
    w8 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w8, ((w6 >> 19) | (w6 << 45)) ^ ((w6 >> 61) | (w6 << 3)) ^ (w6 >> 6)), w1), ((w9 >> 1) | (w9 << 63)) ^ ((w9 >> 8) | (w9 << 56)) ^ (w9 >> 7))
    x7 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x7, ((x4 >> 14) | (x4 << 50)) ^ ((x4 >> 18) | (x4 << 46)) ^ ((x4 >> 41) | (x4 << 23))), x6 ^ (x4 & (x5 ^ x6))), 0x28db77f523047d84), w8)
    x3 = u64.wrapping_add(x3, x7)
    x7 = u64.wrapping_add(u64.wrapping_add(x7, ((x0 >> 28) | (x0 << 36)) ^ ((x0 >> 34) | (x0 << 30)) ^ ((x0 >> 39) | (x0 << 25))), (x0 & x1) | (x2 & (x0 | x1)))
    w9 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w9, ((w7 >> 19) | (w7 << 45)) ^ ((w7 >> 61) | (w7 << 3)) ^ (w7 >> 6)), w2), ((w10 >> 1) | (w10 << 63)) ^ ((w10 >> 8) | (w10 << 56)) ^ (w10 >> 7))
    x6 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x6, ((x3 >> 14) | (x3 << 50)) ^ ((x3 >> 18) | (x3 << 46)) ^ ((x3 >> 41) | (x3 << 23))), x5 ^ (x3 & (x4 ^ x5))), 0x32caab7b40c72493), w9)
    x2 = u64.wrapping_add(x2, x6)
    x6 = u64.wrapping_add(u64.wrapping_add(x6, ((x7 >> 28) | (x7 << 36)) ^ ((x7 >> 34) | (x7 << 30)) ^ ((x7 >> 39) | (x7 << 25))), (x7 & x0) | (x1 & (x7 | x0)))
    w10 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w10, ((w8 >> 19) | (w8 << 45)) ^ ((w8 >> 61) | (w8 << 3)) ^ (w8 >> 6)), w3), ((w11 >> 1) | (w11 << 63)) ^ ((w11 >> 8) | (w11 << 56)) ^ (w11 >> 7))
    x5 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x5, ((x2 >> 14) | (x2 << 50)) ^ ((x2 >> 18) | (x2 << 46)) ^ ((x2 >> 41) | (x2 << 23))), x4 ^ (x2 & (x3 ^ x4))), 0x3c9ebe0a15c9bebc), w10)
    x1 = u64.wrapping_add(x1, x5)
    x5 = u64.wrapping_add(u64.wrapping_add(x5, ((x6 >> 28) | (x6 << 36)) ^ ((x6 >> 34) | (x6 << 30)) ^ ((x6 >> 39) | (x6 << 25))), (x6 & x7) | (x0 & (x6 | x7)))
    w11 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w11, ((w9 >> 19) | (w9 << 45)) ^ ((w9 >> 61) | (w9 << 3)) ^ (w9 >> 6)), w4), ((w12 >> 1) | (w12 << 63)) ^ ((w12 >> 8) | (w12 << 56)) ^ (w12 >> 7))
    x4 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x4, ((x1 >> 14) | (x1 << 50)) ^ ((x1 >> 18) | (x1 << 46)) ^ ((x1 >> 41) | (x1 << 23))), x3 ^ (x1 & (x2 ^ x3))), 0x431d67c49c100d4c), w11)
    x0 = u64.wrapping_add(x0, x4)
    x4 = u64.wrapping_add(u64.wrapping_add(x4, ((x5 >> 28) | (x5 << 36)) ^ ((x5 >> 34) | (x5 << 30)) ^ ((x5 >> 39) | (x5 << 25))), (x5 & x6) | (x7 & (x5 | x6)))
    w12 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w12, ((w10 >> 19) | (w10 << 45)) ^ ((w10 >> 61) | (w10 << 3)) ^ (w10 >> 6)), w5), ((w13 >> 1) | (w13 << 63)) ^ ((w13 >> 8) | (w13 << 56)) ^ (w13 >> 7))
    x3 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x3, ((x0 >> 14) | (x0 << 50)) ^ ((x0 >> 18) | (x0 << 46)) ^ ((x0 >> 41) | (x0 << 23))), x2 ^ (x0 & (x1 ^ x2))), 0x4cc5d4becb3e42b6), w12)
    x7 = u64.wrapping_add(x7, x3)
    x3 = u64.wrapping_add(u64.wrapping_add(x3, ((x4 >> 28) | (x4 << 36)) ^ ((x4 >> 34) | (x4 << 30)) ^ ((x4 >> 39) | (x4 << 25))), (x4 & x5) | (x6 & (x4 | x5)))
    w13 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w13, ((w11 >> 19) | (w11 << 45)) ^ ((w11 >> 61) | (w11 << 3)) ^ (w11 >> 6)), w6), ((w14 >> 1) | (w14 << 63)) ^ ((w14 >> 8) | (w14 << 56)) ^ (w14 >> 7))
    x2 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x2, ((x7 >> 14) | (x7 << 50)) ^ ((x7 >> 18) | (x7 << 46)) ^ ((x7 >> 41) | (x7 << 23))), x1 ^ (x7 & (x0 ^ x1))), 0x597f299cfc657e2a), w13)
    x6 = u64.wrapping_add(x6, x2)
    x2 = u64.wrapping_add(u64.wrapping_add(x2, ((x3 >> 28) | (x3 << 36)) ^ ((x3 >> 34) | (x3 << 30)) ^ ((x3 >> 39) | (x3 << 25))), (x3 & x4) | (x5 & (x3 | x4)))
    w14 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w14, ((w12 >> 19) | (w12 << 45)) ^ ((w12 >> 61) | (w12 << 3)) ^ (w12 >> 6)), w7), ((w15 >> 1) | (w15 << 63)) ^ ((w15 >> 8) | (w15 << 56)) ^ (w15 >> 7))
    x1 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x1, ((x6 >> 14) | (x6 << 50)) ^ ((x6 >> 18) | (x6 << 46)) ^ ((x6 >> 41) | (x6 << 23))), x0 ^ (x6 & (x7 ^ x0))), 0x5fcb6fab3ad6faec), w14)
    x5 = u64.wrapping_add(x5, x1)
    x1 = u64.wrapping_add(u64.wrapping_add(x1, ((x2 >> 28) | (x2 << 36)) ^ ((x2 >> 34) | (x2 << 30)) ^ ((x2 >> 39) | (x2 << 25))), (x2 & x3) | (x4 & (x2 | x3)))
    w15 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(w15, ((w13 >> 19) | (w13 << 45)) ^ ((w13 >> 61) | (w13 << 3)) ^ (w13 >> 6)), w8), ((w0 >> 1) | (w0 << 63)) ^ ((w0 >> 8) | (w0 << 56)) ^ (w0 >> 7))
    x0 = u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(u64.wrapping_add(x0, ((x5 >> 14) | (x5 << 50)) ^ ((x5 >> 18) | (x5 << 46)) ^ ((x5 >> 41) | (x5 << 23))), x7 ^ (x5 & (x6 ^ x7))), 0x6c44198c4a475817), w15)
    x4 = u64.wrapping_add(x4, x0)
    x0 = u64.wrapping_add(u64.wrapping_add(x0, ((x1 >> 28) | (x1 << 36)) ^ ((x1 >> 34) | (x1 << 30)) ^ ((x1 >> 39) | (x1 << 25))), (x1 & x2) | (x3 & (x1 | x2)))
    st[0] = u64.wrapping_add(st[0], x0)
    st[1] = u64.wrapping_add(st[1], x1)
    st[2] = u64.wrapping_add(st[2], x2)
    st[3] = u64.wrapping_add(st[3], x3)
    st[4] = u64.wrapping_add(st[4], x4)
    st[5] = u64.wrapping_add(st[5], x5)
    st[6] = u64.wrapping_add(st[6], x6)
    st[7] = u64.wrapping_add(st[7], x7)
}

// The sixteen big-endian words of a buffered block.
fn words(b: [128]u8) -> [16]u64 {
    var m = [16]u64{}
    for i in 0..size(16) {
        var w: u64 = 0
        for j in 0..size(8) { w = (w << 8) | u64(b[8 * i + j]) }
        m[i] = w
    }
    return m
}

/// Feeds data to the hash.
pub fn (h: inout Hasher) update(data: string) {
    let n = data.len()
    h.total = u64.wrapping_add(h.total, u64(n))
    var at: size = 0
    if h.held > 0 {
        while h.held < 128 && at < n {
            h.buf[h.held] = data[at]
            h.held += 1
            at += 1
        }
        if h.held < 128 { return }
        compress(&h.h, words(h.buf))
        h.held = 0
    }
    // Whole blocks are compressed straight from data.
    while n - at >= 128 {
        let p = data[at..at + 128]
        compress(&h.h, [
            (u64(p[0]) << 56) | (u64(p[1]) << 48) | (u64(p[2]) << 40) | (u64(p[3]) << 32) | (u64(p[4]) << 24) | (u64(p[5]) << 16) | (u64(p[6]) << 8) | u64(p[7]),
            (u64(p[8]) << 56) | (u64(p[9]) << 48) | (u64(p[10]) << 40) | (u64(p[11]) << 32) | (u64(p[12]) << 24) | (u64(p[13]) << 16) | (u64(p[14]) << 8) | u64(p[15]),
            (u64(p[16]) << 56) | (u64(p[17]) << 48) | (u64(p[18]) << 40) | (u64(p[19]) << 32) | (u64(p[20]) << 24) | (u64(p[21]) << 16) | (u64(p[22]) << 8) | u64(p[23]),
            (u64(p[24]) << 56) | (u64(p[25]) << 48) | (u64(p[26]) << 40) | (u64(p[27]) << 32) | (u64(p[28]) << 24) | (u64(p[29]) << 16) | (u64(p[30]) << 8) | u64(p[31]),
            (u64(p[32]) << 56) | (u64(p[33]) << 48) | (u64(p[34]) << 40) | (u64(p[35]) << 32) | (u64(p[36]) << 24) | (u64(p[37]) << 16) | (u64(p[38]) << 8) | u64(p[39]),
            (u64(p[40]) << 56) | (u64(p[41]) << 48) | (u64(p[42]) << 40) | (u64(p[43]) << 32) | (u64(p[44]) << 24) | (u64(p[45]) << 16) | (u64(p[46]) << 8) | u64(p[47]),
            (u64(p[48]) << 56) | (u64(p[49]) << 48) | (u64(p[50]) << 40) | (u64(p[51]) << 32) | (u64(p[52]) << 24) | (u64(p[53]) << 16) | (u64(p[54]) << 8) | u64(p[55]),
            (u64(p[56]) << 56) | (u64(p[57]) << 48) | (u64(p[58]) << 40) | (u64(p[59]) << 32) | (u64(p[60]) << 24) | (u64(p[61]) << 16) | (u64(p[62]) << 8) | u64(p[63]),
            (u64(p[64]) << 56) | (u64(p[65]) << 48) | (u64(p[66]) << 40) | (u64(p[67]) << 32) | (u64(p[68]) << 24) | (u64(p[69]) << 16) | (u64(p[70]) << 8) | u64(p[71]),
            (u64(p[72]) << 56) | (u64(p[73]) << 48) | (u64(p[74]) << 40) | (u64(p[75]) << 32) | (u64(p[76]) << 24) | (u64(p[77]) << 16) | (u64(p[78]) << 8) | u64(p[79]),
            (u64(p[80]) << 56) | (u64(p[81]) << 48) | (u64(p[82]) << 40) | (u64(p[83]) << 32) | (u64(p[84]) << 24) | (u64(p[85]) << 16) | (u64(p[86]) << 8) | u64(p[87]),
            (u64(p[88]) << 56) | (u64(p[89]) << 48) | (u64(p[90]) << 40) | (u64(p[91]) << 32) | (u64(p[92]) << 24) | (u64(p[93]) << 16) | (u64(p[94]) << 8) | u64(p[95]),
            (u64(p[96]) << 56) | (u64(p[97]) << 48) | (u64(p[98]) << 40) | (u64(p[99]) << 32) | (u64(p[100]) << 24) | (u64(p[101]) << 16) | (u64(p[102]) << 8) | u64(p[103]),
            (u64(p[104]) << 56) | (u64(p[105]) << 48) | (u64(p[106]) << 40) | (u64(p[107]) << 32) | (u64(p[108]) << 24) | (u64(p[109]) << 16) | (u64(p[110]) << 8) | u64(p[111]),
            (u64(p[112]) << 56) | (u64(p[113]) << 48) | (u64(p[114]) << 40) | (u64(p[115]) << 32) | (u64(p[116]) << 24) | (u64(p[117]) << 16) | (u64(p[118]) << 8) | u64(p[119]),
            (u64(p[120]) << 56) | (u64(p[121]) << 48) | (u64(p[122]) << 40) | (u64(p[123]) << 32) | (u64(p[124]) << 24) | (u64(p[125]) << 16) | (u64(p[126]) << 8) | u64(p[127]),
        ])
        at += 128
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
        if h.held == 128 {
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

/// The digest of everything fed so far, as raw bytes: 64 from a
/// SHA-512 hasher, 48, 32 or 28 from the others. The hasher is
/// unchanged and can take more.
pub fn (h: Hasher) sum() -> string {
    var d = [64]u8{}
    h.sum_into(&d)
    var out = strbuf()
    for i in 0..h.out { out.push_byte(d[i]) }
    return out.into_string()
}

/// Writes the digest of everything fed so far to the front of out and
/// leaves the rest of out as it was, allocating nothing: what a loop
/// that hashes digests wants. The hasher is unchanged.
pub fn (h: Hasher) sum_into(out: inout [64]u8) {
    // The padding: a 1 bit, zeros, and the length in bits as 128 bits
    // at the end of a block, which is the next block when fewer than
    // sixteen bytes are left in this one.
    var st = h.h
    var block = h.buf
    block[h.held] = 0x80
    for i in h.held + 1..size(128) { block[i] = 0 }
    if h.held >= 112 {
        compress(&st, words(block))
        for i in 0..size(128) { block[i] = 0 }
    }
    // The length in bytes is kept in 64 bits, so its top three bits
    // are all that reaches the upper half of the length in bits.
    block[119] = u8.truncate(h.total >> 61)
    let bits = h.total << 3
    for i in 0..size(8) { block[120 + i] = u8.truncate(bits >> u64(56 - 8 * i)) }
    compress(&st, words(block))
    for i in 0..h.out { out[i] = u8.truncate(st[i / 8] >> u64(56 - 8 * (i % 8))) }
}

/// sum in lowercase hex.
pub fn (h: Hasher) hex_sum() -> string {
    return hex.encode(h.sum())
}

/// The size in bytes of the blocks this hash works on: 128.
pub fn (h: Hasher) block_size() -> size {
    return block_size
}

/// The size in bytes of the digest `sum` returns.
pub fn (h: Hasher) digest_size() -> size {
    return h.out
}
