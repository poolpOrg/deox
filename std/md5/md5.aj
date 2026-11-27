// MD5 (RFC 1321), for the formats and protocols that still carry it:
// a one-shot sum and a streaming Hasher that is also an io.Writer.
//
//   md5.hex_sum("abc")
//   mut h = md5.new()
//   h.update(chunk)
//   let digest = h.sum()
//
// MD5 is broken for collision resistance, and cheaply: two different
// inputs with the same digest are made in seconds, so it must never be
// used where someone who gains by a collision chooses the input, and
// never for signatures, certificates or passwords. It is here for
// interoperability only: Content-MD5 and ETag headers, checksums that
// old tools publish, HTTP digest authentication, legacy file formats.
// As a checksum against accidental corruption it still works; so does
// `hash.crc32`, faster. New designs use sha256. `hash` describes it to
// the packages that work over any hash, for the old protocols that
// name HMAC-MD5.
//
// This is portable scalar code with the 64 steps written out and the
// state held in locals. Its control flow and memory access depend on
// the length of the input and never on its bytes: the function is
// additions, rotations and bitwise logic on 32-bit words, with no
// table indexed by data and no branch on data. The state is not wiped
// from memory.
import "hex"
import "io"

/// The size of a digest in bytes.
pub let digest_size: size = 16
/// The size in bytes of the blocks the hash works on, which HMAC needs.
pub let block_size: size = 64

/// A hash in progress. It holds no pointers: a copy is an independent
/// hash from the same point.
pub struct Hasher {
    h: [4]u32
    // The bytes not yet compressed: fewer than a block.
    buf: [64]u8
    held: size
    // The length of everything fed, in bytes.
    total: u64
}

/// A fresh hasher, with nothing fed to it.
pub fn new() -> Hasher {
    return Hasher{ h: [0x67452301, 0xefcdab89, 0x98badcfe, 0x10325476], buf: [64]u8{}, held: 0, total: 0 }
}

/// MD5 as a value, for the functions that take any hash, where an
/// old protocol asks for it. It is a fresh hasher, which they copy and
/// never change.
pub let hash: Hasher = new()

/// The digest of s, as 16 raw bytes.
pub fn sum(s: string) -> string {
    mut h = new()
    h.update(s)
    return h.sum()
}

/// The digest of s in lowercase hex.
pub fn hex_sum(s: string) -> string {
    return hex.encode(sum(s))
}

// compress folds one block, as sixteen little-endian words, into the
// state. The four working variables live in locals and the 64 steps
// are written out, each with its constant, its message word and its
// rotation: a step rewrites the variable that plays a, and the roles
// turn by one, so nothing is moved between steps.
fn compress(st: inout [4]u32, m: [16]u32) {
    mut x0 = st[0]
    mut x1 = st[1]
    mut x2 = st[2]
    mut x3 = st[3]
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
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x3 ^ (x1 & (x2 ^ x3))), w0), 0xd76aa478)
    x0 = u32.wrapping_add(x1, ((x0 << 7) | (x0 >> 25)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x2 ^ (x0 & (x1 ^ x2))), w1), 0xe8c7b756)
    x3 = u32.wrapping_add(x0, ((x3 << 12) | (x3 >> 20)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x1 ^ (x3 & (x0 ^ x1))), w2), 0x242070db)
    x2 = u32.wrapping_add(x3, ((x2 << 17) | (x2 >> 15)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x0 ^ (x2 & (x3 ^ x0))), w3), 0xc1bdceee)
    x1 = u32.wrapping_add(x2, ((x1 << 22) | (x1 >> 10)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x3 ^ (x1 & (x2 ^ x3))), w4), 0xf57c0faf)
    x0 = u32.wrapping_add(x1, ((x0 << 7) | (x0 >> 25)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x2 ^ (x0 & (x1 ^ x2))), w5), 0x4787c62a)
    x3 = u32.wrapping_add(x0, ((x3 << 12) | (x3 >> 20)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x1 ^ (x3 & (x0 ^ x1))), w6), 0xa8304613)
    x2 = u32.wrapping_add(x3, ((x2 << 17) | (x2 >> 15)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x0 ^ (x2 & (x3 ^ x0))), w7), 0xfd469501)
    x1 = u32.wrapping_add(x2, ((x1 << 22) | (x1 >> 10)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x3 ^ (x1 & (x2 ^ x3))), w8), 0x698098d8)
    x0 = u32.wrapping_add(x1, ((x0 << 7) | (x0 >> 25)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x2 ^ (x0 & (x1 ^ x2))), w9), 0x8b44f7af)
    x3 = u32.wrapping_add(x0, ((x3 << 12) | (x3 >> 20)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x1 ^ (x3 & (x0 ^ x1))), w10), 0xffff5bb1)
    x2 = u32.wrapping_add(x3, ((x2 << 17) | (x2 >> 15)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x0 ^ (x2 & (x3 ^ x0))), w11), 0x895cd7be)
    x1 = u32.wrapping_add(x2, ((x1 << 22) | (x1 >> 10)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x3 ^ (x1 & (x2 ^ x3))), w12), 0x6b901122)
    x0 = u32.wrapping_add(x1, ((x0 << 7) | (x0 >> 25)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x2 ^ (x0 & (x1 ^ x2))), w13), 0xfd987193)
    x3 = u32.wrapping_add(x0, ((x3 << 12) | (x3 >> 20)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x1 ^ (x3 & (x0 ^ x1))), w14), 0xa679438e)
    x2 = u32.wrapping_add(x3, ((x2 << 17) | (x2 >> 15)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x0 ^ (x2 & (x3 ^ x0))), w15), 0x49b40821)
    x1 = u32.wrapping_add(x2, ((x1 << 22) | (x1 >> 10)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x2 ^ (x3 & (x1 ^ x2))), w1), 0xf61e2562)
    x0 = u32.wrapping_add(x1, ((x0 << 5) | (x0 >> 27)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x1 ^ (x2 & (x0 ^ x1))), w6), 0xc040b340)
    x3 = u32.wrapping_add(x0, ((x3 << 9) | (x3 >> 23)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x0 ^ (x1 & (x3 ^ x0))), w11), 0x265e5a51)
    x2 = u32.wrapping_add(x3, ((x2 << 14) | (x2 >> 18)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x3 ^ (x0 & (x2 ^ x3))), w0), 0xe9b6c7aa)
    x1 = u32.wrapping_add(x2, ((x1 << 20) | (x1 >> 12)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x2 ^ (x3 & (x1 ^ x2))), w5), 0xd62f105d)
    x0 = u32.wrapping_add(x1, ((x0 << 5) | (x0 >> 27)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x1 ^ (x2 & (x0 ^ x1))), w10), 0x02441453)
    x3 = u32.wrapping_add(x0, ((x3 << 9) | (x3 >> 23)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x0 ^ (x1 & (x3 ^ x0))), w15), 0xd8a1e681)
    x2 = u32.wrapping_add(x3, ((x2 << 14) | (x2 >> 18)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x3 ^ (x0 & (x2 ^ x3))), w4), 0xe7d3fbc8)
    x1 = u32.wrapping_add(x2, ((x1 << 20) | (x1 >> 12)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x2 ^ (x3 & (x1 ^ x2))), w9), 0x21e1cde6)
    x0 = u32.wrapping_add(x1, ((x0 << 5) | (x0 >> 27)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x1 ^ (x2 & (x0 ^ x1))), w14), 0xc33707d6)
    x3 = u32.wrapping_add(x0, ((x3 << 9) | (x3 >> 23)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x0 ^ (x1 & (x3 ^ x0))), w3), 0xf4d50d87)
    x2 = u32.wrapping_add(x3, ((x2 << 14) | (x2 >> 18)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x3 ^ (x0 & (x2 ^ x3))), w8), 0x455a14ed)
    x1 = u32.wrapping_add(x2, ((x1 << 20) | (x1 >> 12)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x2 ^ (x3 & (x1 ^ x2))), w13), 0xa9e3e905)
    x0 = u32.wrapping_add(x1, ((x0 << 5) | (x0 >> 27)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x1 ^ (x2 & (x0 ^ x1))), w2), 0xfcefa3f8)
    x3 = u32.wrapping_add(x0, ((x3 << 9) | (x3 >> 23)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x0 ^ (x1 & (x3 ^ x0))), w7), 0x676f02d9)
    x2 = u32.wrapping_add(x3, ((x2 << 14) | (x2 >> 18)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x3 ^ (x0 & (x2 ^ x3))), w12), 0x8d2a4c8a)
    x1 = u32.wrapping_add(x2, ((x1 << 20) | (x1 >> 12)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x1 ^ x2 ^ x3), w5), 0xfffa3942)
    x0 = u32.wrapping_add(x1, ((x0 << 4) | (x0 >> 28)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x0 ^ x1 ^ x2), w8), 0x8771f681)
    x3 = u32.wrapping_add(x0, ((x3 << 11) | (x3 >> 21)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x3 ^ x0 ^ x1), w11), 0x6d9d6122)
    x2 = u32.wrapping_add(x3, ((x2 << 16) | (x2 >> 16)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x2 ^ x3 ^ x0), w14), 0xfde5380c)
    x1 = u32.wrapping_add(x2, ((x1 << 23) | (x1 >> 9)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x1 ^ x2 ^ x3), w1), 0xa4beea44)
    x0 = u32.wrapping_add(x1, ((x0 << 4) | (x0 >> 28)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x0 ^ x1 ^ x2), w4), 0x4bdecfa9)
    x3 = u32.wrapping_add(x0, ((x3 << 11) | (x3 >> 21)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x3 ^ x0 ^ x1), w7), 0xf6bb4b60)
    x2 = u32.wrapping_add(x3, ((x2 << 16) | (x2 >> 16)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x2 ^ x3 ^ x0), w10), 0xbebfbc70)
    x1 = u32.wrapping_add(x2, ((x1 << 23) | (x1 >> 9)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x1 ^ x2 ^ x3), w13), 0x289b7ec6)
    x0 = u32.wrapping_add(x1, ((x0 << 4) | (x0 >> 28)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x0 ^ x1 ^ x2), w0), 0xeaa127fa)
    x3 = u32.wrapping_add(x0, ((x3 << 11) | (x3 >> 21)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x3 ^ x0 ^ x1), w3), 0xd4ef3085)
    x2 = u32.wrapping_add(x3, ((x2 << 16) | (x2 >> 16)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x2 ^ x3 ^ x0), w6), 0x04881d05)
    x1 = u32.wrapping_add(x2, ((x1 << 23) | (x1 >> 9)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x1 ^ x2 ^ x3), w9), 0xd9d4d039)
    x0 = u32.wrapping_add(x1, ((x0 << 4) | (x0 >> 28)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x0 ^ x1 ^ x2), w12), 0xe6db99e5)
    x3 = u32.wrapping_add(x0, ((x3 << 11) | (x3 >> 21)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x3 ^ x0 ^ x1), w15), 0x1fa27cf8)
    x2 = u32.wrapping_add(x3, ((x2 << 16) | (x2 >> 16)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x2 ^ x3 ^ x0), w2), 0xc4ac5665)
    x1 = u32.wrapping_add(x2, ((x1 << 23) | (x1 >> 9)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x2 ^ (x1 | ~x3)), w0), 0xf4292244)
    x0 = u32.wrapping_add(x1, ((x0 << 6) | (x0 >> 26)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x1 ^ (x0 | ~x2)), w7), 0x432aff97)
    x3 = u32.wrapping_add(x0, ((x3 << 10) | (x3 >> 22)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x0 ^ (x3 | ~x1)), w14), 0xab9423a7)
    x2 = u32.wrapping_add(x3, ((x2 << 15) | (x2 >> 17)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x3 ^ (x2 | ~x0)), w5), 0xfc93a039)
    x1 = u32.wrapping_add(x2, ((x1 << 21) | (x1 >> 11)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x2 ^ (x1 | ~x3)), w12), 0x655b59c3)
    x0 = u32.wrapping_add(x1, ((x0 << 6) | (x0 >> 26)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x1 ^ (x0 | ~x2)), w3), 0x8f0ccc92)
    x3 = u32.wrapping_add(x0, ((x3 << 10) | (x3 >> 22)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x0 ^ (x3 | ~x1)), w10), 0xffeff47d)
    x2 = u32.wrapping_add(x3, ((x2 << 15) | (x2 >> 17)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x3 ^ (x2 | ~x0)), w1), 0x85845dd1)
    x1 = u32.wrapping_add(x2, ((x1 << 21) | (x1 >> 11)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x2 ^ (x1 | ~x3)), w8), 0x6fa87e4f)
    x0 = u32.wrapping_add(x1, ((x0 << 6) | (x0 >> 26)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x1 ^ (x0 | ~x2)), w15), 0xfe2ce6e0)
    x3 = u32.wrapping_add(x0, ((x3 << 10) | (x3 >> 22)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x0 ^ (x3 | ~x1)), w6), 0xa3014314)
    x2 = u32.wrapping_add(x3, ((x2 << 15) | (x2 >> 17)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x3 ^ (x2 | ~x0)), w13), 0x4e0811a1)
    x1 = u32.wrapping_add(x2, ((x1 << 21) | (x1 >> 11)))
    x0 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x0, x2 ^ (x1 | ~x3)), w4), 0xf7537e82)
    x0 = u32.wrapping_add(x1, ((x0 << 6) | (x0 >> 26)))
    x3 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x3, x1 ^ (x0 | ~x2)), w11), 0xbd3af235)
    x3 = u32.wrapping_add(x0, ((x3 << 10) | (x3 >> 22)))
    x2 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x2, x0 ^ (x3 | ~x1)), w2), 0x2ad7d2bb)
    x2 = u32.wrapping_add(x3, ((x2 << 15) | (x2 >> 17)))
    x1 = u32.wrapping_add(u32.wrapping_add(u32.wrapping_add(x1, x3 ^ (x2 | ~x0)), w9), 0xeb86d391)
    x1 = u32.wrapping_add(x2, ((x1 << 21) | (x1 >> 11)))
    st[0] = u32.wrapping_add(st[0], x0)
    st[1] = u32.wrapping_add(st[1], x1)
    st[2] = u32.wrapping_add(st[2], x2)
    st[3] = u32.wrapping_add(st[3], x3)
}

// The sixteen little-endian words of a buffered block.
fn words(b: [64]u8) -> [16]u32 {
    mut m = [16]u32{}
    for i in 0..size(16) {
        let j = 4 * i
        m[i] = u32(b[j]) | (u32(b[j + 1]) << 8) | (u32(b[j + 2]) << 16) | (u32(b[j + 3]) << 24)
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
            u32(p[0]) | (u32(p[1]) << 8) | (u32(p[2]) << 16) | (u32(p[3]) << 24),
            u32(p[4]) | (u32(p[5]) << 8) | (u32(p[6]) << 16) | (u32(p[7]) << 24),
            u32(p[8]) | (u32(p[9]) << 8) | (u32(p[10]) << 16) | (u32(p[11]) << 24),
            u32(p[12]) | (u32(p[13]) << 8) | (u32(p[14]) << 16) | (u32(p[15]) << 24),
            u32(p[16]) | (u32(p[17]) << 8) | (u32(p[18]) << 16) | (u32(p[19]) << 24),
            u32(p[20]) | (u32(p[21]) << 8) | (u32(p[22]) << 16) | (u32(p[23]) << 24),
            u32(p[24]) | (u32(p[25]) << 8) | (u32(p[26]) << 16) | (u32(p[27]) << 24),
            u32(p[28]) | (u32(p[29]) << 8) | (u32(p[30]) << 16) | (u32(p[31]) << 24),
            u32(p[32]) | (u32(p[33]) << 8) | (u32(p[34]) << 16) | (u32(p[35]) << 24),
            u32(p[36]) | (u32(p[37]) << 8) | (u32(p[38]) << 16) | (u32(p[39]) << 24),
            u32(p[40]) | (u32(p[41]) << 8) | (u32(p[42]) << 16) | (u32(p[43]) << 24),
            u32(p[44]) | (u32(p[45]) << 8) | (u32(p[46]) << 16) | (u32(p[47]) << 24),
            u32(p[48]) | (u32(p[49]) << 8) | (u32(p[50]) << 16) | (u32(p[51]) << 24),
            u32(p[52]) | (u32(p[53]) << 8) | (u32(p[54]) << 16) | (u32(p[55]) << 24),
            u32(p[56]) | (u32(p[57]) << 8) | (u32(p[58]) << 16) | (u32(p[59]) << 24),
            u32(p[60]) | (u32(p[61]) << 8) | (u32(p[62]) << 16) | (u32(p[63]) << 24),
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

/// The digest of everything fed so far, as 16 raw bytes. The hasher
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
    for i in 0..size(8) { block[56 + i] = u8.truncate(bits >> u64(8 * i)) }
    compress(&st, words(block))
    for i in 0..size(16) { out[i] = u8.truncate(st[i / 4] >> u32(8 * (i % 4))) }
}

/// sum in lowercase hex: 32 characters.
pub fn (h: Hasher) hex_sum() -> string {
    return hex.encode(h.sum())
}

/// The size in bytes of the blocks this hash works on: 64.
pub fn (h: Hasher) block_size() -> size {
    return block_size
}

/// The size in bytes of the digest `sum` returns: 16.
pub fn (h: Hasher) digest_size() -> size {
    return digest_size
}
