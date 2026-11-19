// SHA-256 and SHA-224 (FIPS 180-4): a one-shot sum and a streaming
// Hasher that is also an io.Writer, so a Reader can be copied into it.
//
//   sha256.hex_sum("abc")
//   var h = sha256.new()
//   h.update(chunk)
//   let digest = h.sum()
//
//   let tag = hmac.sum(sha256.hash, key, msg)
//
// SHA-256 is the default choice of hash for signatures, HMAC, key
// derivation and content addresses. SHA-224 is the same function from
// another starting state with the digest cut to 28 bytes; it exists for
// the protocols that name it. `hash` and `hash224` describe the two to
// the packages that work over any hash: hmac, hkdf, pbkdf2.
//
// It is not a password hash: it is fast on purpose, so a stored
// password needs pbkdf2 or better. It is not a MAC by itself either:
// `sum(key + msg)` can be extended by anyone who sees the digest, which
// is what hmac is for.
//
// This is portable scalar code with the 64 rounds written out and the
// state held in locals. It uses neither the SHA extensions of the
// processor nor SIMD, so the libraries that do are several times
// faster. Its control flow and memory access depend on the length of
// the input and never on its bytes: the function is additions,
// rotations and bitwise logic on 32-bit words, with no table indexed by
// data and no branch on data. The state is not wiped from memory.
import "hex"
import "io"

/// The size of a SHA-256 digest in bytes.
pub let digest_size: size = 32
/// The size of a SHA-224 digest in bytes.
pub let digest_size224: size = 28
/// The size in bytes of the blocks the hash works on, which HMAC needs.
pub let block_size: size = 64

/// A hash in progress, SHA-256 or SHA-224. It holds no pointers: a
/// copy is an independent hash from the same point.
pub struct Hasher {
    h: [8]u32
    // The bytes not yet compressed: fewer than a block.
    buf: [64]u8
    held: size
    // The length of everything fed, in bytes.
    total: u64
    // The length of the digest: 32, or 28 for SHA-224.
    out: size
}

/// A fresh SHA-256 hasher.
pub fn new() -> Hasher {
    return Hasher{
        h: [
            0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a,
            0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19,
        ],
        buf: [64]u8{},
        held: 0,
        total: 0,
        out: digest_size,
    }
}

/// A fresh SHA-224 hasher.
pub fn new224() -> Hasher {
    return Hasher{
        h: [
            0xc1059ed8, 0x367cd507, 0x3070dd17, 0xf70e5939,
            0xffc00b31, 0x68581511, 0x64f98fa7, 0xbefa4fa4,
        ],
        buf: [64]u8{},
        held: 0,
        total: 0,
        out: digest_size224,
    }
}

/// SHA-256 as a value, for the functions that take any hash:
/// `hmac.sum(sha256.hash, key, msg)`. It is a fresh hasher, which they
/// copy and never change.
pub let hash: Hasher = new()

/// SHA-224 as a value, for the functions that take any hash.
pub let hash224: Hasher = new224()

/// The SHA-256 digest of s, as 32 raw bytes.
pub fn sum(s: string) -> string {
    var h = new()
    h.update(s)
    return h.sum()
}

/// The SHA-256 digest of s in lowercase hex.
pub fn hex_sum(s: string) -> string {
    return hex.encode(sum(s))
}

/// The SHA-224 digest of s, as 28 raw bytes.
pub fn sum224(s: string) -> string {
    var h = new224()
    h.update(s)
    return h.sum()
}

/// The SHA-224 digest of s in lowercase hex.
pub fn hex_sum224(s: string) -> string {
    return hex.encode(sum224(s))
}

// compress folds one block, as sixteen big-endian words, into the
// state. The eight working variables and the sixteen words of the
// message schedule live in locals, and the 64 rounds are written out:
// each adds to the variable that plays h, then to the one that plays d,
// and the roles turn by one, so nothing is moved between rounds. The
// schedule is extended in place, word t over word t - 16.
fn compress(st: inout [8]u32, m: [16]u32) {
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
    x7 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x7, ((x4 >> 6) | (x4 << 26)) ^ ((x4 >> 11) | (x4 << 21)) ^ ((x4 >> 25) | (x4 << 7))), x6 ^ (x4 & (x5 ^ x6))), 0x428a2f98), w0)
    x3 = u32.wrapping_add(x3, x7)
    x7 = u32.wrapping_add(u32.wrapping_add(x7, ((x0 >> 2) | (x0 << 30)) ^ ((x0 >> 13) | (x0 << 19)) ^ ((x0 >> 22) | (x0 << 10))), (x0 & x1) | (x2 & (x0 | x1)))
    x6 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x6, ((x3 >> 6) | (x3 << 26)) ^ ((x3 >> 11) | (x3 << 21)) ^ ((x3 >> 25) | (x3 << 7))), x5 ^ (x3 & (x4 ^ x5))), 0x71374491), w1)
    x2 = u32.wrapping_add(x2, x6)
    x6 = u32.wrapping_add(u32.wrapping_add(x6, ((x7 >> 2) | (x7 << 30)) ^ ((x7 >> 13) | (x7 << 19)) ^ ((x7 >> 22) | (x7 << 10))), (x7 & x0) | (x1 & (x7 | x0)))
    x5 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x5, ((x2 >> 6) | (x2 << 26)) ^ ((x2 >> 11) | (x2 << 21)) ^ ((x2 >> 25) | (x2 << 7))), x4 ^ (x2 & (x3 ^ x4))), 0xb5c0fbcf), w2)
    x1 = u32.wrapping_add(x1, x5)
    x5 = u32.wrapping_add(u32.wrapping_add(x5, ((x6 >> 2) | (x6 << 30)) ^ ((x6 >> 13) | (x6 << 19)) ^ ((x6 >> 22) | (x6 << 10))), (x6 & x7) | (x0 & (x6 | x7)))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x1 >> 6) | (x1 << 26)) ^ ((x1 >> 11) | (x1 << 21)) ^ ((x1 >> 25) | (x1 << 7))), x3 ^ (x1 & (x2 ^ x3))), 0xe9b5dba5), w3)
    x0 = u32.wrapping_add(x0, x4)
    x4 = u32.wrapping_add(u32.wrapping_add(x4, ((x5 >> 2) | (x5 << 30)) ^ ((x5 >> 13) | (x5 << 19)) ^ ((x5 >> 22) | (x5 << 10))), (x5 & x6) | (x7 & (x5 | x6)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x0 >> 6) | (x0 << 26)) ^ ((x0 >> 11) | (x0 << 21)) ^ ((x0 >> 25) | (x0 << 7))), x2 ^ (x0 & (x1 ^ x2))), 0x3956c25b), w4)
    x7 = u32.wrapping_add(x7, x3)
    x3 = u32.wrapping_add(u32.wrapping_add(x3, ((x4 >> 2) | (x4 << 30)) ^ ((x4 >> 13) | (x4 << 19)) ^ ((x4 >> 22) | (x4 << 10))), (x4 & x5) | (x6 & (x4 | x5)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x7 >> 6) | (x7 << 26)) ^ ((x7 >> 11) | (x7 << 21)) ^ ((x7 >> 25) | (x7 << 7))), x1 ^ (x7 & (x0 ^ x1))), 0x59f111f1), w5)
    x6 = u32.wrapping_add(x6, x2)
    x2 = u32.wrapping_add(u32.wrapping_add(x2, ((x3 >> 2) | (x3 << 30)) ^ ((x3 >> 13) | (x3 << 19)) ^ ((x3 >> 22) | (x3 << 10))), (x3 & x4) | (x5 & (x3 | x4)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x6 >> 6) | (x6 << 26)) ^ ((x6 >> 11) | (x6 << 21)) ^ ((x6 >> 25) | (x6 << 7))), x0 ^ (x6 & (x7 ^ x0))), 0x923f82a4), w6)
    x5 = u32.wrapping_add(x5, x1)
    x1 = u32.wrapping_add(u32.wrapping_add(x1, ((x2 >> 2) | (x2 << 30)) ^ ((x2 >> 13) | (x2 << 19)) ^ ((x2 >> 22) | (x2 << 10))), (x2 & x3) | (x4 & (x2 | x3)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x5 >> 6) | (x5 << 26)) ^ ((x5 >> 11) | (x5 << 21)) ^ ((x5 >> 25) | (x5 << 7))), x7 ^ (x5 & (x6 ^ x7))), 0xab1c5ed5), w7)
    x4 = u32.wrapping_add(x4, x0)
    x0 = u32.wrapping_add(u32.wrapping_add(x0, ((x1 >> 2) | (x1 << 30)) ^ ((x1 >> 13) | (x1 << 19)) ^ ((x1 >> 22) | (x1 << 10))), (x1 & x2) | (x3 & (x1 | x2)))
    x7 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x7, ((x4 >> 6) | (x4 << 26)) ^ ((x4 >> 11) | (x4 << 21)) ^ ((x4 >> 25) | (x4 << 7))), x6 ^ (x4 & (x5 ^ x6))), 0xd807aa98), w8)
    x3 = u32.wrapping_add(x3, x7)
    x7 = u32.wrapping_add(u32.wrapping_add(x7, ((x0 >> 2) | (x0 << 30)) ^ ((x0 >> 13) | (x0 << 19)) ^ ((x0 >> 22) | (x0 << 10))), (x0 & x1) | (x2 & (x0 | x1)))
    x6 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x6, ((x3 >> 6) | (x3 << 26)) ^ ((x3 >> 11) | (x3 << 21)) ^ ((x3 >> 25) | (x3 << 7))), x5 ^ (x3 & (x4 ^ x5))), 0x12835b01), w9)
    x2 = u32.wrapping_add(x2, x6)
    x6 = u32.wrapping_add(u32.wrapping_add(x6, ((x7 >> 2) | (x7 << 30)) ^ ((x7 >> 13) | (x7 << 19)) ^ ((x7 >> 22) | (x7 << 10))), (x7 & x0) | (x1 & (x7 | x0)))
    x5 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x5, ((x2 >> 6) | (x2 << 26)) ^ ((x2 >> 11) | (x2 << 21)) ^ ((x2 >> 25) | (x2 << 7))), x4 ^ (x2 & (x3 ^ x4))), 0x243185be), w10)
    x1 = u32.wrapping_add(x1, x5)
    x5 = u32.wrapping_add(u32.wrapping_add(x5, ((x6 >> 2) | (x6 << 30)) ^ ((x6 >> 13) | (x6 << 19)) ^ ((x6 >> 22) | (x6 << 10))), (x6 & x7) | (x0 & (x6 | x7)))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x1 >> 6) | (x1 << 26)) ^ ((x1 >> 11) | (x1 << 21)) ^ ((x1 >> 25) | (x1 << 7))), x3 ^ (x1 & (x2 ^ x3))), 0x550c7dc3), w11)
    x0 = u32.wrapping_add(x0, x4)
    x4 = u32.wrapping_add(u32.wrapping_add(x4, ((x5 >> 2) | (x5 << 30)) ^ ((x5 >> 13) | (x5 << 19)) ^ ((x5 >> 22) | (x5 << 10))), (x5 & x6) | (x7 & (x5 | x6)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x0 >> 6) | (x0 << 26)) ^ ((x0 >> 11) | (x0 << 21)) ^ ((x0 >> 25) | (x0 << 7))), x2 ^ (x0 & (x1 ^ x2))), 0x72be5d74), w12)
    x7 = u32.wrapping_add(x7, x3)
    x3 = u32.wrapping_add(u32.wrapping_add(x3, ((x4 >> 2) | (x4 << 30)) ^ ((x4 >> 13) | (x4 << 19)) ^ ((x4 >> 22) | (x4 << 10))), (x4 & x5) | (x6 & (x4 | x5)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x7 >> 6) | (x7 << 26)) ^ ((x7 >> 11) | (x7 << 21)) ^ ((x7 >> 25) | (x7 << 7))), x1 ^ (x7 & (x0 ^ x1))), 0x80deb1fe), w13)
    x6 = u32.wrapping_add(x6, x2)
    x2 = u32.wrapping_add(u32.wrapping_add(x2, ((x3 >> 2) | (x3 << 30)) ^ ((x3 >> 13) | (x3 << 19)) ^ ((x3 >> 22) | (x3 << 10))), (x3 & x4) | (x5 & (x3 | x4)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x6 >> 6) | (x6 << 26)) ^ ((x6 >> 11) | (x6 << 21)) ^ ((x6 >> 25) | (x6 << 7))), x0 ^ (x6 & (x7 ^ x0))), 0x9bdc06a7), w14)
    x5 = u32.wrapping_add(x5, x1)
    x1 = u32.wrapping_add(u32.wrapping_add(x1, ((x2 >> 2) | (x2 << 30)) ^ ((x2 >> 13) | (x2 << 19)) ^ ((x2 >> 22) | (x2 << 10))), (x2 & x3) | (x4 & (x2 | x3)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x5 >> 6) | (x5 << 26)) ^ ((x5 >> 11) | (x5 << 21)) ^ ((x5 >> 25) | (x5 << 7))), x7 ^ (x5 & (x6 ^ x7))), 0xc19bf174), w15)
    x4 = u32.wrapping_add(x4, x0)
    x0 = u32.wrapping_add(u32.wrapping_add(x0, ((x1 >> 2) | (x1 << 30)) ^ ((x1 >> 13) | (x1 << 19)) ^ ((x1 >> 22) | (x1 << 10))), (x1 & x2) | (x3 & (x1 | x2)))
    w0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w0, ((w14 >> 17) | (w14 << 15)) ^ ((w14 >> 19) | (w14 << 13)) ^ (w14 >> 10)), w9), ((w1 >> 7) | (w1 << 25)) ^ ((w1 >> 18) | (w1 << 14)) ^ (w1 >> 3))
    x7 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x7, ((x4 >> 6) | (x4 << 26)) ^ ((x4 >> 11) | (x4 << 21)) ^ ((x4 >> 25) | (x4 << 7))), x6 ^ (x4 & (x5 ^ x6))), 0xe49b69c1), w0)
    x3 = u32.wrapping_add(x3, x7)
    x7 = u32.wrapping_add(u32.wrapping_add(x7, ((x0 >> 2) | (x0 << 30)) ^ ((x0 >> 13) | (x0 << 19)) ^ ((x0 >> 22) | (x0 << 10))), (x0 & x1) | (x2 & (x0 | x1)))
    w1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w1, ((w15 >> 17) | (w15 << 15)) ^ ((w15 >> 19) | (w15 << 13)) ^ (w15 >> 10)), w10), ((w2 >> 7) | (w2 << 25)) ^ ((w2 >> 18) | (w2 << 14)) ^ (w2 >> 3))
    x6 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x6, ((x3 >> 6) | (x3 << 26)) ^ ((x3 >> 11) | (x3 << 21)) ^ ((x3 >> 25) | (x3 << 7))), x5 ^ (x3 & (x4 ^ x5))), 0xefbe4786), w1)
    x2 = u32.wrapping_add(x2, x6)
    x6 = u32.wrapping_add(u32.wrapping_add(x6, ((x7 >> 2) | (x7 << 30)) ^ ((x7 >> 13) | (x7 << 19)) ^ ((x7 >> 22) | (x7 << 10))), (x7 & x0) | (x1 & (x7 | x0)))
    w2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w2, ((w0 >> 17) | (w0 << 15)) ^ ((w0 >> 19) | (w0 << 13)) ^ (w0 >> 10)), w11), ((w3 >> 7) | (w3 << 25)) ^ ((w3 >> 18) | (w3 << 14)) ^ (w3 >> 3))
    x5 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x5, ((x2 >> 6) | (x2 << 26)) ^ ((x2 >> 11) | (x2 << 21)) ^ ((x2 >> 25) | (x2 << 7))), x4 ^ (x2 & (x3 ^ x4))), 0x0fc19dc6), w2)
    x1 = u32.wrapping_add(x1, x5)
    x5 = u32.wrapping_add(u32.wrapping_add(x5, ((x6 >> 2) | (x6 << 30)) ^ ((x6 >> 13) | (x6 << 19)) ^ ((x6 >> 22) | (x6 << 10))), (x6 & x7) | (x0 & (x6 | x7)))
    w3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w3, ((w1 >> 17) | (w1 << 15)) ^ ((w1 >> 19) | (w1 << 13)) ^ (w1 >> 10)), w12), ((w4 >> 7) | (w4 << 25)) ^ ((w4 >> 18) | (w4 << 14)) ^ (w4 >> 3))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x1 >> 6) | (x1 << 26)) ^ ((x1 >> 11) | (x1 << 21)) ^ ((x1 >> 25) | (x1 << 7))), x3 ^ (x1 & (x2 ^ x3))), 0x240ca1cc), w3)
    x0 = u32.wrapping_add(x0, x4)
    x4 = u32.wrapping_add(u32.wrapping_add(x4, ((x5 >> 2) | (x5 << 30)) ^ ((x5 >> 13) | (x5 << 19)) ^ ((x5 >> 22) | (x5 << 10))), (x5 & x6) | (x7 & (x5 | x6)))
    w4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w4, ((w2 >> 17) | (w2 << 15)) ^ ((w2 >> 19) | (w2 << 13)) ^ (w2 >> 10)), w13), ((w5 >> 7) | (w5 << 25)) ^ ((w5 >> 18) | (w5 << 14)) ^ (w5 >> 3))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x0 >> 6) | (x0 << 26)) ^ ((x0 >> 11) | (x0 << 21)) ^ ((x0 >> 25) | (x0 << 7))), x2 ^ (x0 & (x1 ^ x2))), 0x2de92c6f), w4)
    x7 = u32.wrapping_add(x7, x3)
    x3 = u32.wrapping_add(u32.wrapping_add(x3, ((x4 >> 2) | (x4 << 30)) ^ ((x4 >> 13) | (x4 << 19)) ^ ((x4 >> 22) | (x4 << 10))), (x4 & x5) | (x6 & (x4 | x5)))
    w5 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w5, ((w3 >> 17) | (w3 << 15)) ^ ((w3 >> 19) | (w3 << 13)) ^ (w3 >> 10)), w14), ((w6 >> 7) | (w6 << 25)) ^ ((w6 >> 18) | (w6 << 14)) ^ (w6 >> 3))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x7 >> 6) | (x7 << 26)) ^ ((x7 >> 11) | (x7 << 21)) ^ ((x7 >> 25) | (x7 << 7))), x1 ^ (x7 & (x0 ^ x1))), 0x4a7484aa), w5)
    x6 = u32.wrapping_add(x6, x2)
    x2 = u32.wrapping_add(u32.wrapping_add(x2, ((x3 >> 2) | (x3 << 30)) ^ ((x3 >> 13) | (x3 << 19)) ^ ((x3 >> 22) | (x3 << 10))), (x3 & x4) | (x5 & (x3 | x4)))
    w6 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w6, ((w4 >> 17) | (w4 << 15)) ^ ((w4 >> 19) | (w4 << 13)) ^ (w4 >> 10)), w15), ((w7 >> 7) | (w7 << 25)) ^ ((w7 >> 18) | (w7 << 14)) ^ (w7 >> 3))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x6 >> 6) | (x6 << 26)) ^ ((x6 >> 11) | (x6 << 21)) ^ ((x6 >> 25) | (x6 << 7))), x0 ^ (x6 & (x7 ^ x0))), 0x5cb0a9dc), w6)
    x5 = u32.wrapping_add(x5, x1)
    x1 = u32.wrapping_add(u32.wrapping_add(x1, ((x2 >> 2) | (x2 << 30)) ^ ((x2 >> 13) | (x2 << 19)) ^ ((x2 >> 22) | (x2 << 10))), (x2 & x3) | (x4 & (x2 | x3)))
    w7 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w7, ((w5 >> 17) | (w5 << 15)) ^ ((w5 >> 19) | (w5 << 13)) ^ (w5 >> 10)), w0), ((w8 >> 7) | (w8 << 25)) ^ ((w8 >> 18) | (w8 << 14)) ^ (w8 >> 3))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x5 >> 6) | (x5 << 26)) ^ ((x5 >> 11) | (x5 << 21)) ^ ((x5 >> 25) | (x5 << 7))), x7 ^ (x5 & (x6 ^ x7))), 0x76f988da), w7)
    x4 = u32.wrapping_add(x4, x0)
    x0 = u32.wrapping_add(u32.wrapping_add(x0, ((x1 >> 2) | (x1 << 30)) ^ ((x1 >> 13) | (x1 << 19)) ^ ((x1 >> 22) | (x1 << 10))), (x1 & x2) | (x3 & (x1 | x2)))
    w8 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w8, ((w6 >> 17) | (w6 << 15)) ^ ((w6 >> 19) | (w6 << 13)) ^ (w6 >> 10)), w1), ((w9 >> 7) | (w9 << 25)) ^ ((w9 >> 18) | (w9 << 14)) ^ (w9 >> 3))
    x7 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x7, ((x4 >> 6) | (x4 << 26)) ^ ((x4 >> 11) | (x4 << 21)) ^ ((x4 >> 25) | (x4 << 7))), x6 ^ (x4 & (x5 ^ x6))), 0x983e5152), w8)
    x3 = u32.wrapping_add(x3, x7)
    x7 = u32.wrapping_add(u32.wrapping_add(x7, ((x0 >> 2) | (x0 << 30)) ^ ((x0 >> 13) | (x0 << 19)) ^ ((x0 >> 22) | (x0 << 10))), (x0 & x1) | (x2 & (x0 | x1)))
    w9 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w9, ((w7 >> 17) | (w7 << 15)) ^ ((w7 >> 19) | (w7 << 13)) ^ (w7 >> 10)), w2), ((w10 >> 7) | (w10 << 25)) ^ ((w10 >> 18) | (w10 << 14)) ^ (w10 >> 3))
    x6 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x6, ((x3 >> 6) | (x3 << 26)) ^ ((x3 >> 11) | (x3 << 21)) ^ ((x3 >> 25) | (x3 << 7))), x5 ^ (x3 & (x4 ^ x5))), 0xa831c66d), w9)
    x2 = u32.wrapping_add(x2, x6)
    x6 = u32.wrapping_add(u32.wrapping_add(x6, ((x7 >> 2) | (x7 << 30)) ^ ((x7 >> 13) | (x7 << 19)) ^ ((x7 >> 22) | (x7 << 10))), (x7 & x0) | (x1 & (x7 | x0)))
    w10 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w10, ((w8 >> 17) | (w8 << 15)) ^ ((w8 >> 19) | (w8 << 13)) ^ (w8 >> 10)), w3), ((w11 >> 7) | (w11 << 25)) ^ ((w11 >> 18) | (w11 << 14)) ^ (w11 >> 3))
    x5 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x5, ((x2 >> 6) | (x2 << 26)) ^ ((x2 >> 11) | (x2 << 21)) ^ ((x2 >> 25) | (x2 << 7))), x4 ^ (x2 & (x3 ^ x4))), 0xb00327c8), w10)
    x1 = u32.wrapping_add(x1, x5)
    x5 = u32.wrapping_add(u32.wrapping_add(x5, ((x6 >> 2) | (x6 << 30)) ^ ((x6 >> 13) | (x6 << 19)) ^ ((x6 >> 22) | (x6 << 10))), (x6 & x7) | (x0 & (x6 | x7)))
    w11 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w11, ((w9 >> 17) | (w9 << 15)) ^ ((w9 >> 19) | (w9 << 13)) ^ (w9 >> 10)), w4), ((w12 >> 7) | (w12 << 25)) ^ ((w12 >> 18) | (w12 << 14)) ^ (w12 >> 3))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x1 >> 6) | (x1 << 26)) ^ ((x1 >> 11) | (x1 << 21)) ^ ((x1 >> 25) | (x1 << 7))), x3 ^ (x1 & (x2 ^ x3))), 0xbf597fc7), w11)
    x0 = u32.wrapping_add(x0, x4)
    x4 = u32.wrapping_add(u32.wrapping_add(x4, ((x5 >> 2) | (x5 << 30)) ^ ((x5 >> 13) | (x5 << 19)) ^ ((x5 >> 22) | (x5 << 10))), (x5 & x6) | (x7 & (x5 | x6)))
    w12 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w12, ((w10 >> 17) | (w10 << 15)) ^ ((w10 >> 19) | (w10 << 13)) ^ (w10 >> 10)), w5), ((w13 >> 7) | (w13 << 25)) ^ ((w13 >> 18) | (w13 << 14)) ^ (w13 >> 3))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x0 >> 6) | (x0 << 26)) ^ ((x0 >> 11) | (x0 << 21)) ^ ((x0 >> 25) | (x0 << 7))), x2 ^ (x0 & (x1 ^ x2))), 0xc6e00bf3), w12)
    x7 = u32.wrapping_add(x7, x3)
    x3 = u32.wrapping_add(u32.wrapping_add(x3, ((x4 >> 2) | (x4 << 30)) ^ ((x4 >> 13) | (x4 << 19)) ^ ((x4 >> 22) | (x4 << 10))), (x4 & x5) | (x6 & (x4 | x5)))
    w13 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w13, ((w11 >> 17) | (w11 << 15)) ^ ((w11 >> 19) | (w11 << 13)) ^ (w11 >> 10)), w6), ((w14 >> 7) | (w14 << 25)) ^ ((w14 >> 18) | (w14 << 14)) ^ (w14 >> 3))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x7 >> 6) | (x7 << 26)) ^ ((x7 >> 11) | (x7 << 21)) ^ ((x7 >> 25) | (x7 << 7))), x1 ^ (x7 & (x0 ^ x1))), 0xd5a79147), w13)
    x6 = u32.wrapping_add(x6, x2)
    x2 = u32.wrapping_add(u32.wrapping_add(x2, ((x3 >> 2) | (x3 << 30)) ^ ((x3 >> 13) | (x3 << 19)) ^ ((x3 >> 22) | (x3 << 10))), (x3 & x4) | (x5 & (x3 | x4)))
    w14 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w14, ((w12 >> 17) | (w12 << 15)) ^ ((w12 >> 19) | (w12 << 13)) ^ (w12 >> 10)), w7), ((w15 >> 7) | (w15 << 25)) ^ ((w15 >> 18) | (w15 << 14)) ^ (w15 >> 3))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x6 >> 6) | (x6 << 26)) ^ ((x6 >> 11) | (x6 << 21)) ^ ((x6 >> 25) | (x6 << 7))), x0 ^ (x6 & (x7 ^ x0))), 0x06ca6351), w14)
    x5 = u32.wrapping_add(x5, x1)
    x1 = u32.wrapping_add(u32.wrapping_add(x1, ((x2 >> 2) | (x2 << 30)) ^ ((x2 >> 13) | (x2 << 19)) ^ ((x2 >> 22) | (x2 << 10))), (x2 & x3) | (x4 & (x2 | x3)))
    w15 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w15, ((w13 >> 17) | (w13 << 15)) ^ ((w13 >> 19) | (w13 << 13)) ^ (w13 >> 10)), w8), ((w0 >> 7) | (w0 << 25)) ^ ((w0 >> 18) | (w0 << 14)) ^ (w0 >> 3))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x5 >> 6) | (x5 << 26)) ^ ((x5 >> 11) | (x5 << 21)) ^ ((x5 >> 25) | (x5 << 7))), x7 ^ (x5 & (x6 ^ x7))), 0x14292967), w15)
    x4 = u32.wrapping_add(x4, x0)
    x0 = u32.wrapping_add(u32.wrapping_add(x0, ((x1 >> 2) | (x1 << 30)) ^ ((x1 >> 13) | (x1 << 19)) ^ ((x1 >> 22) | (x1 << 10))), (x1 & x2) | (x3 & (x1 | x2)))
    w0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w0, ((w14 >> 17) | (w14 << 15)) ^ ((w14 >> 19) | (w14 << 13)) ^ (w14 >> 10)), w9), ((w1 >> 7) | (w1 << 25)) ^ ((w1 >> 18) | (w1 << 14)) ^ (w1 >> 3))
    x7 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x7, ((x4 >> 6) | (x4 << 26)) ^ ((x4 >> 11) | (x4 << 21)) ^ ((x4 >> 25) | (x4 << 7))), x6 ^ (x4 & (x5 ^ x6))), 0x27b70a85), w0)
    x3 = u32.wrapping_add(x3, x7)
    x7 = u32.wrapping_add(u32.wrapping_add(x7, ((x0 >> 2) | (x0 << 30)) ^ ((x0 >> 13) | (x0 << 19)) ^ ((x0 >> 22) | (x0 << 10))), (x0 & x1) | (x2 & (x0 | x1)))
    w1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w1, ((w15 >> 17) | (w15 << 15)) ^ ((w15 >> 19) | (w15 << 13)) ^ (w15 >> 10)), w10), ((w2 >> 7) | (w2 << 25)) ^ ((w2 >> 18) | (w2 << 14)) ^ (w2 >> 3))
    x6 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x6, ((x3 >> 6) | (x3 << 26)) ^ ((x3 >> 11) | (x3 << 21)) ^ ((x3 >> 25) | (x3 << 7))), x5 ^ (x3 & (x4 ^ x5))), 0x2e1b2138), w1)
    x2 = u32.wrapping_add(x2, x6)
    x6 = u32.wrapping_add(u32.wrapping_add(x6, ((x7 >> 2) | (x7 << 30)) ^ ((x7 >> 13) | (x7 << 19)) ^ ((x7 >> 22) | (x7 << 10))), (x7 & x0) | (x1 & (x7 | x0)))
    w2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w2, ((w0 >> 17) | (w0 << 15)) ^ ((w0 >> 19) | (w0 << 13)) ^ (w0 >> 10)), w11), ((w3 >> 7) | (w3 << 25)) ^ ((w3 >> 18) | (w3 << 14)) ^ (w3 >> 3))
    x5 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x5, ((x2 >> 6) | (x2 << 26)) ^ ((x2 >> 11) | (x2 << 21)) ^ ((x2 >> 25) | (x2 << 7))), x4 ^ (x2 & (x3 ^ x4))), 0x4d2c6dfc), w2)
    x1 = u32.wrapping_add(x1, x5)
    x5 = u32.wrapping_add(u32.wrapping_add(x5, ((x6 >> 2) | (x6 << 30)) ^ ((x6 >> 13) | (x6 << 19)) ^ ((x6 >> 22) | (x6 << 10))), (x6 & x7) | (x0 & (x6 | x7)))
    w3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w3, ((w1 >> 17) | (w1 << 15)) ^ ((w1 >> 19) | (w1 << 13)) ^ (w1 >> 10)), w12), ((w4 >> 7) | (w4 << 25)) ^ ((w4 >> 18) | (w4 << 14)) ^ (w4 >> 3))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x1 >> 6) | (x1 << 26)) ^ ((x1 >> 11) | (x1 << 21)) ^ ((x1 >> 25) | (x1 << 7))), x3 ^ (x1 & (x2 ^ x3))), 0x53380d13), w3)
    x0 = u32.wrapping_add(x0, x4)
    x4 = u32.wrapping_add(u32.wrapping_add(x4, ((x5 >> 2) | (x5 << 30)) ^ ((x5 >> 13) | (x5 << 19)) ^ ((x5 >> 22) | (x5 << 10))), (x5 & x6) | (x7 & (x5 | x6)))
    w4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w4, ((w2 >> 17) | (w2 << 15)) ^ ((w2 >> 19) | (w2 << 13)) ^ (w2 >> 10)), w13), ((w5 >> 7) | (w5 << 25)) ^ ((w5 >> 18) | (w5 << 14)) ^ (w5 >> 3))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x0 >> 6) | (x0 << 26)) ^ ((x0 >> 11) | (x0 << 21)) ^ ((x0 >> 25) | (x0 << 7))), x2 ^ (x0 & (x1 ^ x2))), 0x650a7354), w4)
    x7 = u32.wrapping_add(x7, x3)
    x3 = u32.wrapping_add(u32.wrapping_add(x3, ((x4 >> 2) | (x4 << 30)) ^ ((x4 >> 13) | (x4 << 19)) ^ ((x4 >> 22) | (x4 << 10))), (x4 & x5) | (x6 & (x4 | x5)))
    w5 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w5, ((w3 >> 17) | (w3 << 15)) ^ ((w3 >> 19) | (w3 << 13)) ^ (w3 >> 10)), w14), ((w6 >> 7) | (w6 << 25)) ^ ((w6 >> 18) | (w6 << 14)) ^ (w6 >> 3))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x7 >> 6) | (x7 << 26)) ^ ((x7 >> 11) | (x7 << 21)) ^ ((x7 >> 25) | (x7 << 7))), x1 ^ (x7 & (x0 ^ x1))), 0x766a0abb), w5)
    x6 = u32.wrapping_add(x6, x2)
    x2 = u32.wrapping_add(u32.wrapping_add(x2, ((x3 >> 2) | (x3 << 30)) ^ ((x3 >> 13) | (x3 << 19)) ^ ((x3 >> 22) | (x3 << 10))), (x3 & x4) | (x5 & (x3 | x4)))
    w6 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w6, ((w4 >> 17) | (w4 << 15)) ^ ((w4 >> 19) | (w4 << 13)) ^ (w4 >> 10)), w15), ((w7 >> 7) | (w7 << 25)) ^ ((w7 >> 18) | (w7 << 14)) ^ (w7 >> 3))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x6 >> 6) | (x6 << 26)) ^ ((x6 >> 11) | (x6 << 21)) ^ ((x6 >> 25) | (x6 << 7))), x0 ^ (x6 & (x7 ^ x0))), 0x81c2c92e), w6)
    x5 = u32.wrapping_add(x5, x1)
    x1 = u32.wrapping_add(u32.wrapping_add(x1, ((x2 >> 2) | (x2 << 30)) ^ ((x2 >> 13) | (x2 << 19)) ^ ((x2 >> 22) | (x2 << 10))), (x2 & x3) | (x4 & (x2 | x3)))
    w7 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w7, ((w5 >> 17) | (w5 << 15)) ^ ((w5 >> 19) | (w5 << 13)) ^ (w5 >> 10)), w0), ((w8 >> 7) | (w8 << 25)) ^ ((w8 >> 18) | (w8 << 14)) ^ (w8 >> 3))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x5 >> 6) | (x5 << 26)) ^ ((x5 >> 11) | (x5 << 21)) ^ ((x5 >> 25) | (x5 << 7))), x7 ^ (x5 & (x6 ^ x7))), 0x92722c85), w7)
    x4 = u32.wrapping_add(x4, x0)
    x0 = u32.wrapping_add(u32.wrapping_add(x0, ((x1 >> 2) | (x1 << 30)) ^ ((x1 >> 13) | (x1 << 19)) ^ ((x1 >> 22) | (x1 << 10))), (x1 & x2) | (x3 & (x1 | x2)))
    w8 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w8, ((w6 >> 17) | (w6 << 15)) ^ ((w6 >> 19) | (w6 << 13)) ^ (w6 >> 10)), w1), ((w9 >> 7) | (w9 << 25)) ^ ((w9 >> 18) | (w9 << 14)) ^ (w9 >> 3))
    x7 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x7, ((x4 >> 6) | (x4 << 26)) ^ ((x4 >> 11) | (x4 << 21)) ^ ((x4 >> 25) | (x4 << 7))), x6 ^ (x4 & (x5 ^ x6))), 0xa2bfe8a1), w8)
    x3 = u32.wrapping_add(x3, x7)
    x7 = u32.wrapping_add(u32.wrapping_add(x7, ((x0 >> 2) | (x0 << 30)) ^ ((x0 >> 13) | (x0 << 19)) ^ ((x0 >> 22) | (x0 << 10))), (x0 & x1) | (x2 & (x0 | x1)))
    w9 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w9, ((w7 >> 17) | (w7 << 15)) ^ ((w7 >> 19) | (w7 << 13)) ^ (w7 >> 10)), w2), ((w10 >> 7) | (w10 << 25)) ^ ((w10 >> 18) | (w10 << 14)) ^ (w10 >> 3))
    x6 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x6, ((x3 >> 6) | (x3 << 26)) ^ ((x3 >> 11) | (x3 << 21)) ^ ((x3 >> 25) | (x3 << 7))), x5 ^ (x3 & (x4 ^ x5))), 0xa81a664b), w9)
    x2 = u32.wrapping_add(x2, x6)
    x6 = u32.wrapping_add(u32.wrapping_add(x6, ((x7 >> 2) | (x7 << 30)) ^ ((x7 >> 13) | (x7 << 19)) ^ ((x7 >> 22) | (x7 << 10))), (x7 & x0) | (x1 & (x7 | x0)))
    w10 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w10, ((w8 >> 17) | (w8 << 15)) ^ ((w8 >> 19) | (w8 << 13)) ^ (w8 >> 10)), w3), ((w11 >> 7) | (w11 << 25)) ^ ((w11 >> 18) | (w11 << 14)) ^ (w11 >> 3))
    x5 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x5, ((x2 >> 6) | (x2 << 26)) ^ ((x2 >> 11) | (x2 << 21)) ^ ((x2 >> 25) | (x2 << 7))), x4 ^ (x2 & (x3 ^ x4))), 0xc24b8b70), w10)
    x1 = u32.wrapping_add(x1, x5)
    x5 = u32.wrapping_add(u32.wrapping_add(x5, ((x6 >> 2) | (x6 << 30)) ^ ((x6 >> 13) | (x6 << 19)) ^ ((x6 >> 22) | (x6 << 10))), (x6 & x7) | (x0 & (x6 | x7)))
    w11 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w11, ((w9 >> 17) | (w9 << 15)) ^ ((w9 >> 19) | (w9 << 13)) ^ (w9 >> 10)), w4), ((w12 >> 7) | (w12 << 25)) ^ ((w12 >> 18) | (w12 << 14)) ^ (w12 >> 3))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x1 >> 6) | (x1 << 26)) ^ ((x1 >> 11) | (x1 << 21)) ^ ((x1 >> 25) | (x1 << 7))), x3 ^ (x1 & (x2 ^ x3))), 0xc76c51a3), w11)
    x0 = u32.wrapping_add(x0, x4)
    x4 = u32.wrapping_add(u32.wrapping_add(x4, ((x5 >> 2) | (x5 << 30)) ^ ((x5 >> 13) | (x5 << 19)) ^ ((x5 >> 22) | (x5 << 10))), (x5 & x6) | (x7 & (x5 | x6)))
    w12 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w12, ((w10 >> 17) | (w10 << 15)) ^ ((w10 >> 19) | (w10 << 13)) ^ (w10 >> 10)), w5), ((w13 >> 7) | (w13 << 25)) ^ ((w13 >> 18) | (w13 << 14)) ^ (w13 >> 3))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x0 >> 6) | (x0 << 26)) ^ ((x0 >> 11) | (x0 << 21)) ^ ((x0 >> 25) | (x0 << 7))), x2 ^ (x0 & (x1 ^ x2))), 0xd192e819), w12)
    x7 = u32.wrapping_add(x7, x3)
    x3 = u32.wrapping_add(u32.wrapping_add(x3, ((x4 >> 2) | (x4 << 30)) ^ ((x4 >> 13) | (x4 << 19)) ^ ((x4 >> 22) | (x4 << 10))), (x4 & x5) | (x6 & (x4 | x5)))
    w13 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w13, ((w11 >> 17) | (w11 << 15)) ^ ((w11 >> 19) | (w11 << 13)) ^ (w11 >> 10)), w6), ((w14 >> 7) | (w14 << 25)) ^ ((w14 >> 18) | (w14 << 14)) ^ (w14 >> 3))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x7 >> 6) | (x7 << 26)) ^ ((x7 >> 11) | (x7 << 21)) ^ ((x7 >> 25) | (x7 << 7))), x1 ^ (x7 & (x0 ^ x1))), 0xd6990624), w13)
    x6 = u32.wrapping_add(x6, x2)
    x2 = u32.wrapping_add(u32.wrapping_add(x2, ((x3 >> 2) | (x3 << 30)) ^ ((x3 >> 13) | (x3 << 19)) ^ ((x3 >> 22) | (x3 << 10))), (x3 & x4) | (x5 & (x3 | x4)))
    w14 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w14, ((w12 >> 17) | (w12 << 15)) ^ ((w12 >> 19) | (w12 << 13)) ^ (w12 >> 10)), w7), ((w15 >> 7) | (w15 << 25)) ^ ((w15 >> 18) | (w15 << 14)) ^ (w15 >> 3))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x6 >> 6) | (x6 << 26)) ^ ((x6 >> 11) | (x6 << 21)) ^ ((x6 >> 25) | (x6 << 7))), x0 ^ (x6 & (x7 ^ x0))), 0xf40e3585), w14)
    x5 = u32.wrapping_add(x5, x1)
    x1 = u32.wrapping_add(u32.wrapping_add(x1, ((x2 >> 2) | (x2 << 30)) ^ ((x2 >> 13) | (x2 << 19)) ^ ((x2 >> 22) | (x2 << 10))), (x2 & x3) | (x4 & (x2 | x3)))
    w15 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w15, ((w13 >> 17) | (w13 << 15)) ^ ((w13 >> 19) | (w13 << 13)) ^ (w13 >> 10)), w8), ((w0 >> 7) | (w0 << 25)) ^ ((w0 >> 18) | (w0 << 14)) ^ (w0 >> 3))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x5 >> 6) | (x5 << 26)) ^ ((x5 >> 11) | (x5 << 21)) ^ ((x5 >> 25) | (x5 << 7))), x7 ^ (x5 & (x6 ^ x7))), 0x106aa070), w15)
    x4 = u32.wrapping_add(x4, x0)
    x0 = u32.wrapping_add(u32.wrapping_add(x0, ((x1 >> 2) | (x1 << 30)) ^ ((x1 >> 13) | (x1 << 19)) ^ ((x1 >> 22) | (x1 << 10))), (x1 & x2) | (x3 & (x1 | x2)))
    w0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w0, ((w14 >> 17) | (w14 << 15)) ^ ((w14 >> 19) | (w14 << 13)) ^ (w14 >> 10)), w9), ((w1 >> 7) | (w1 << 25)) ^ ((w1 >> 18) | (w1 << 14)) ^ (w1 >> 3))
    x7 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x7, ((x4 >> 6) | (x4 << 26)) ^ ((x4 >> 11) | (x4 << 21)) ^ ((x4 >> 25) | (x4 << 7))), x6 ^ (x4 & (x5 ^ x6))), 0x19a4c116), w0)
    x3 = u32.wrapping_add(x3, x7)
    x7 = u32.wrapping_add(u32.wrapping_add(x7, ((x0 >> 2) | (x0 << 30)) ^ ((x0 >> 13) | (x0 << 19)) ^ ((x0 >> 22) | (x0 << 10))), (x0 & x1) | (x2 & (x0 | x1)))
    w1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w1, ((w15 >> 17) | (w15 << 15)) ^ ((w15 >> 19) | (w15 << 13)) ^ (w15 >> 10)), w10), ((w2 >> 7) | (w2 << 25)) ^ ((w2 >> 18) | (w2 << 14)) ^ (w2 >> 3))
    x6 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x6, ((x3 >> 6) | (x3 << 26)) ^ ((x3 >> 11) | (x3 << 21)) ^ ((x3 >> 25) | (x3 << 7))), x5 ^ (x3 & (x4 ^ x5))), 0x1e376c08), w1)
    x2 = u32.wrapping_add(x2, x6)
    x6 = u32.wrapping_add(u32.wrapping_add(x6, ((x7 >> 2) | (x7 << 30)) ^ ((x7 >> 13) | (x7 << 19)) ^ ((x7 >> 22) | (x7 << 10))), (x7 & x0) | (x1 & (x7 | x0)))
    w2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w2, ((w0 >> 17) | (w0 << 15)) ^ ((w0 >> 19) | (w0 << 13)) ^ (w0 >> 10)), w11), ((w3 >> 7) | (w3 << 25)) ^ ((w3 >> 18) | (w3 << 14)) ^ (w3 >> 3))
    x5 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x5, ((x2 >> 6) | (x2 << 26)) ^ ((x2 >> 11) | (x2 << 21)) ^ ((x2 >> 25) | (x2 << 7))), x4 ^ (x2 & (x3 ^ x4))), 0x2748774c), w2)
    x1 = u32.wrapping_add(x1, x5)
    x5 = u32.wrapping_add(u32.wrapping_add(x5, ((x6 >> 2) | (x6 << 30)) ^ ((x6 >> 13) | (x6 << 19)) ^ ((x6 >> 22) | (x6 << 10))), (x6 & x7) | (x0 & (x6 | x7)))
    w3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w3, ((w1 >> 17) | (w1 << 15)) ^ ((w1 >> 19) | (w1 << 13)) ^ (w1 >> 10)), w12), ((w4 >> 7) | (w4 << 25)) ^ ((w4 >> 18) | (w4 << 14)) ^ (w4 >> 3))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x1 >> 6) | (x1 << 26)) ^ ((x1 >> 11) | (x1 << 21)) ^ ((x1 >> 25) | (x1 << 7))), x3 ^ (x1 & (x2 ^ x3))), 0x34b0bcb5), w3)
    x0 = u32.wrapping_add(x0, x4)
    x4 = u32.wrapping_add(u32.wrapping_add(x4, ((x5 >> 2) | (x5 << 30)) ^ ((x5 >> 13) | (x5 << 19)) ^ ((x5 >> 22) | (x5 << 10))), (x5 & x6) | (x7 & (x5 | x6)))
    w4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w4, ((w2 >> 17) | (w2 << 15)) ^ ((w2 >> 19) | (w2 << 13)) ^ (w2 >> 10)), w13), ((w5 >> 7) | (w5 << 25)) ^ ((w5 >> 18) | (w5 << 14)) ^ (w5 >> 3))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x0 >> 6) | (x0 << 26)) ^ ((x0 >> 11) | (x0 << 21)) ^ ((x0 >> 25) | (x0 << 7))), x2 ^ (x0 & (x1 ^ x2))), 0x391c0cb3), w4)
    x7 = u32.wrapping_add(x7, x3)
    x3 = u32.wrapping_add(u32.wrapping_add(x3, ((x4 >> 2) | (x4 << 30)) ^ ((x4 >> 13) | (x4 << 19)) ^ ((x4 >> 22) | (x4 << 10))), (x4 & x5) | (x6 & (x4 | x5)))
    w5 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w5, ((w3 >> 17) | (w3 << 15)) ^ ((w3 >> 19) | (w3 << 13)) ^ (w3 >> 10)), w14), ((w6 >> 7) | (w6 << 25)) ^ ((w6 >> 18) | (w6 << 14)) ^ (w6 >> 3))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x7 >> 6) | (x7 << 26)) ^ ((x7 >> 11) | (x7 << 21)) ^ ((x7 >> 25) | (x7 << 7))), x1 ^ (x7 & (x0 ^ x1))), 0x4ed8aa4a), w5)
    x6 = u32.wrapping_add(x6, x2)
    x2 = u32.wrapping_add(u32.wrapping_add(x2, ((x3 >> 2) | (x3 << 30)) ^ ((x3 >> 13) | (x3 << 19)) ^ ((x3 >> 22) | (x3 << 10))), (x3 & x4) | (x5 & (x3 | x4)))
    w6 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w6, ((w4 >> 17) | (w4 << 15)) ^ ((w4 >> 19) | (w4 << 13)) ^ (w4 >> 10)), w15), ((w7 >> 7) | (w7 << 25)) ^ ((w7 >> 18) | (w7 << 14)) ^ (w7 >> 3))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x6 >> 6) | (x6 << 26)) ^ ((x6 >> 11) | (x6 << 21)) ^ ((x6 >> 25) | (x6 << 7))), x0 ^ (x6 & (x7 ^ x0))), 0x5b9cca4f), w6)
    x5 = u32.wrapping_add(x5, x1)
    x1 = u32.wrapping_add(u32.wrapping_add(x1, ((x2 >> 2) | (x2 << 30)) ^ ((x2 >> 13) | (x2 << 19)) ^ ((x2 >> 22) | (x2 << 10))), (x2 & x3) | (x4 & (x2 | x3)))
    w7 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w7, ((w5 >> 17) | (w5 << 15)) ^ ((w5 >> 19) | (w5 << 13)) ^ (w5 >> 10)), w0), ((w8 >> 7) | (w8 << 25)) ^ ((w8 >> 18) | (w8 << 14)) ^ (w8 >> 3))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x5 >> 6) | (x5 << 26)) ^ ((x5 >> 11) | (x5 << 21)) ^ ((x5 >> 25) | (x5 << 7))), x7 ^ (x5 & (x6 ^ x7))), 0x682e6ff3), w7)
    x4 = u32.wrapping_add(x4, x0)
    x0 = u32.wrapping_add(u32.wrapping_add(x0, ((x1 >> 2) | (x1 << 30)) ^ ((x1 >> 13) | (x1 << 19)) ^ ((x1 >> 22) | (x1 << 10))), (x1 & x2) | (x3 & (x1 | x2)))
    w8 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w8, ((w6 >> 17) | (w6 << 15)) ^ ((w6 >> 19) | (w6 << 13)) ^ (w6 >> 10)), w1), ((w9 >> 7) | (w9 << 25)) ^ ((w9 >> 18) | (w9 << 14)) ^ (w9 >> 3))
    x7 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x7, ((x4 >> 6) | (x4 << 26)) ^ ((x4 >> 11) | (x4 << 21)) ^ ((x4 >> 25) | (x4 << 7))), x6 ^ (x4 & (x5 ^ x6))), 0x748f82ee), w8)
    x3 = u32.wrapping_add(x3, x7)
    x7 = u32.wrapping_add(u32.wrapping_add(x7, ((x0 >> 2) | (x0 << 30)) ^ ((x0 >> 13) | (x0 << 19)) ^ ((x0 >> 22) | (x0 << 10))), (x0 & x1) | (x2 & (x0 | x1)))
    w9 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w9, ((w7 >> 17) | (w7 << 15)) ^ ((w7 >> 19) | (w7 << 13)) ^ (w7 >> 10)), w2), ((w10 >> 7) | (w10 << 25)) ^ ((w10 >> 18) | (w10 << 14)) ^ (w10 >> 3))
    x6 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x6, ((x3 >> 6) | (x3 << 26)) ^ ((x3 >> 11) | (x3 << 21)) ^ ((x3 >> 25) | (x3 << 7))), x5 ^ (x3 & (x4 ^ x5))), 0x78a5636f), w9)
    x2 = u32.wrapping_add(x2, x6)
    x6 = u32.wrapping_add(u32.wrapping_add(x6, ((x7 >> 2) | (x7 << 30)) ^ ((x7 >> 13) | (x7 << 19)) ^ ((x7 >> 22) | (x7 << 10))), (x7 & x0) | (x1 & (x7 | x0)))
    w10 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w10, ((w8 >> 17) | (w8 << 15)) ^ ((w8 >> 19) | (w8 << 13)) ^ (w8 >> 10)), w3), ((w11 >> 7) | (w11 << 25)) ^ ((w11 >> 18) | (w11 << 14)) ^ (w11 >> 3))
    x5 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x5, ((x2 >> 6) | (x2 << 26)) ^ ((x2 >> 11) | (x2 << 21)) ^ ((x2 >> 25) | (x2 << 7))), x4 ^ (x2 & (x3 ^ x4))), 0x84c87814), w10)
    x1 = u32.wrapping_add(x1, x5)
    x5 = u32.wrapping_add(u32.wrapping_add(x5, ((x6 >> 2) | (x6 << 30)) ^ ((x6 >> 13) | (x6 << 19)) ^ ((x6 >> 22) | (x6 << 10))), (x6 & x7) | (x0 & (x6 | x7)))
    w11 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w11, ((w9 >> 17) | (w9 << 15)) ^ ((w9 >> 19) | (w9 << 13)) ^ (w9 >> 10)), w4), ((w12 >> 7) | (w12 << 25)) ^ ((w12 >> 18) | (w12 << 14)) ^ (w12 >> 3))
    x4 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x4, ((x1 >> 6) | (x1 << 26)) ^ ((x1 >> 11) | (x1 << 21)) ^ ((x1 >> 25) | (x1 << 7))), x3 ^ (x1 & (x2 ^ x3))), 0x8cc70208), w11)
    x0 = u32.wrapping_add(x0, x4)
    x4 = u32.wrapping_add(u32.wrapping_add(x4, ((x5 >> 2) | (x5 << 30)) ^ ((x5 >> 13) | (x5 << 19)) ^ ((x5 >> 22) | (x5 << 10))), (x5 & x6) | (x7 & (x5 | x6)))
    w12 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w12, ((w10 >> 17) | (w10 << 15)) ^ ((w10 >> 19) | (w10 << 13)) ^ (w10 >> 10)), w5), ((w13 >> 7) | (w13 << 25)) ^ ((w13 >> 18) | (w13 << 14)) ^ (w13 >> 3))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, ((x0 >> 6) | (x0 << 26)) ^ ((x0 >> 11) | (x0 << 21)) ^ ((x0 >> 25) | (x0 << 7))), x2 ^ (x0 & (x1 ^ x2))), 0x90befffa), w12)
    x7 = u32.wrapping_add(x7, x3)
    x3 = u32.wrapping_add(u32.wrapping_add(x3, ((x4 >> 2) | (x4 << 30)) ^ ((x4 >> 13) | (x4 << 19)) ^ ((x4 >> 22) | (x4 << 10))), (x4 & x5) | (x6 & (x4 | x5)))
    w13 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w13, ((w11 >> 17) | (w11 << 15)) ^ ((w11 >> 19) | (w11 << 13)) ^ (w11 >> 10)), w6), ((w14 >> 7) | (w14 << 25)) ^ ((w14 >> 18) | (w14 << 14)) ^ (w14 >> 3))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, ((x7 >> 6) | (x7 << 26)) ^ ((x7 >> 11) | (x7 << 21)) ^ ((x7 >> 25) | (x7 << 7))), x1 ^ (x7 & (x0 ^ x1))), 0xa4506ceb), w13)
    x6 = u32.wrapping_add(x6, x2)
    x2 = u32.wrapping_add(u32.wrapping_add(x2, ((x3 >> 2) | (x3 << 30)) ^ ((x3 >> 13) | (x3 << 19)) ^ ((x3 >> 22) | (x3 << 10))), (x3 & x4) | (x5 & (x3 | x4)))
    w14 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w14, ((w12 >> 17) | (w12 << 15)) ^ ((w12 >> 19) | (w12 << 13)) ^ (w12 >> 10)), w7), ((w15 >> 7) | (w15 << 25)) ^ ((w15 >> 18) | (w15 << 14)) ^ (w15 >> 3))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, ((x6 >> 6) | (x6 << 26)) ^ ((x6 >> 11) | (x6 << 21)) ^ ((x6 >> 25) | (x6 << 7))), x0 ^ (x6 & (x7 ^ x0))), 0xbef9a3f7), w14)
    x5 = u32.wrapping_add(x5, x1)
    x1 = u32.wrapping_add(u32.wrapping_add(x1, ((x2 >> 2) | (x2 << 30)) ^ ((x2 >> 13) | (x2 << 19)) ^ ((x2 >> 22) | (x2 << 10))), (x2 & x3) | (x4 & (x2 | x3)))
    w15 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(w15, ((w13 >> 17) | (w13 << 15)) ^ ((w13 >> 19) | (w13 << 13)) ^ (w13 >> 10)), w8), ((w0 >> 7) | (w0 << 25)) ^ ((w0 >> 18) | (w0 << 14)) ^ (w0 >> 3))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, ((x5 >> 6) | (x5 << 26)) ^ ((x5 >> 11) | (x5 << 21)) ^ ((x5 >> 25) | (x5 << 7))), x7 ^ (x5 & (x6 ^ x7))), 0xc67178f2), w15)
    x4 = u32.wrapping_add(x4, x0)
    x0 = u32.wrapping_add(u32.wrapping_add(x0, ((x1 >> 2) | (x1 << 30)) ^ ((x1 >> 13) | (x1 << 19)) ^ ((x1 >> 22) | (x1 << 10))), (x1 & x2) | (x3 & (x1 | x2)))
    st[0] = u32.wrapping_add(st[0], x0)
    st[1] = u32.wrapping_add(st[1], x1)
    st[2] = u32.wrapping_add(st[2], x2)
    st[3] = u32.wrapping_add(st[3], x3)
    st[4] = u32.wrapping_add(st[4], x4)
    st[5] = u32.wrapping_add(st[5], x5)
    st[6] = u32.wrapping_add(st[6], x6)
    st[7] = u32.wrapping_add(st[7], x7)
}

// The sixteen big-endian words of a buffered block.
fn words(b: [64]u8) -> [16]u32 {
    var m = [16]u32{}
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
    var at: size = 0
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

/// The digest of everything fed so far, as raw bytes: 32, or 28 from
/// a SHA-224 hasher. The hasher is unchanged and can take more.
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
    // The padding: a 1 bit, zeros, and the length in bits as 64 bits
    // at the end of a block, which is the next block when fewer than
    // eight bytes are left in this one.
    var st = h.h
    var block = h.buf
    block[h.held] = 0x80
    for i in h.held + 1..size(64) { block[i] = 0 }
    if h.held >= 56 {
        compress(&st, words(block))
        for i in 0..size(56) { block[i] = 0 }
    }
    let bits = h.total << 3
    for i in 0..size(8) { block[56 + i] = u8.truncate(bits >> u64(56 - 8 * i)) }
    compress(&st, words(block))
    for i in 0..h.out { out[i] = u8.truncate(st[i / 4] >> u32(24 - 8 * (i % 4))) }
}

/// sum in lowercase hex.
pub fn (h: Hasher) hex_sum() -> string {
    return hex.encode(h.sum())
}

/// The size in bytes of the blocks this hash works on: 64.
pub fn (h: Hasher) block_size() -> size {
    return block_size
}

/// The size in bytes of the digest `sum` returns: 32, or 28 from a
/// SHA-224 hasher.
pub fn (h: Hasher) digest_size() -> size {
    return h.out
}
