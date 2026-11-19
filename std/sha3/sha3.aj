// SHA-3 (FIPS 202): the four fixed-length hashes SHA3-224, SHA3-256,
// SHA3-384 and SHA3-512, the two extendable-output functions SHAKE128
// and SHAKE256, and from SP 800-185 their customisable form cSHAKE and
// the MAC built on it, KMAC.
//
//   sha3.hex_sum("abc")                      // SHA3-256
//   sha3.sum512(data)
//   var h = sha3.new384()
//   h.update(chunk)
//   let digest = h.sum()
//
//   let okm = sha3.shake256(seed, 64)        // 64 bytes of output
//   var x = sha3.new_shake128()
//   x.update(seed)
//   var out = x.xof()
//   let first = out.take(16)                 // and more, for as long as wanted
//
//   let tag = sha3.kmac256(key, msg, 32, "app v1 session")
//
// The fixed-length hashes have the shape of sha256: a one-shot sum, a
// streaming Hasher that is also an io.Writer, and `hash`, `hash224`,
// `hash384` and `hash512` to describe them to the packages that work
// over any hash (hmac, hkdf, pbkdf2). SHA3-256 is the one the plain
// names mean. A SHAKE is a Shake, fed the same way, whose output is
// an Output: a stream read in pieces, and an io.Reader that never
// ends.
//
// SHA-3 is a different construction from SHA-2, not a replacement for
// it: use it where a protocol names it, where a second, unrelated hash
// is wanted, or for an output of any length. It is not a password
// hash. Unlike SHA-256, a secret prefix does make a MAC, and KMAC is
// that done properly: it binds the key, the length of the tag and a
// customisation string; compare its tags with `subtle.equal`. A SHAKE
// output of n bytes is at best as strong as n bytes can be, and no
// stronger than the function's level: 128 bits for SHAKE128, 256 for
// SHAKE256.
//
// This is portable code over 64-bit lanes with the round of
// Keccak-f[1600] written out and the 25 lanes held in locals; it uses
// no SIMD. Its control flow and memory access depend on the lengths of
// its inputs and never on their bytes: the permutation is xors,
// rotations and bitwise logic, with no table indexed by data and no
// branch on data. The state, which holds the key of a KMAC, is not
// wiped from memory.
import "hex"
import "io"

/// The size of a SHA3-256 digest in bytes.
pub let digest_size: size = 32
/// The size of a SHA3-224 digest in bytes.
pub let digest_size224: size = 28
/// The size of a SHA3-384 digest in bytes.
pub let digest_size384: size = 48
/// The size of a SHA3-512 digest in bytes.
pub let digest_size512: size = 64
/// The size in bytes of the blocks SHA3-256 absorbs, its rate, which
/// is the block size HMAC needs.
pub let block_size: size = 136
/// The rate of SHA3-224 in bytes.
pub let block_size224: size = 144
/// The rate of SHA3-384 in bytes.
pub let block_size384: size = 104
/// The rate of SHA3-512 in bytes.
pub let block_size512: size = 72
/// The rate of SHAKE128 in bytes.
pub let shake128_rate: size = 168
/// The rate of SHAKE256 in bytes.
pub let shake256_rate: size = 136

// The constant xored into the first lane at the end of each round.
let round_constants: [24]u64 = [
    0x0000000000000001, 0x0000000000008082, 0x800000000000808a, 0x8000000080008000,
    0x000000000000808b, 0x0000000080000001, 0x8000000080008081, 0x8000000000008009,
    0x000000000000008a, 0x0000000000000088, 0x0000000080008009, 0x000000008000000a,
    0x000000008000808b, 0x800000000000008b, 0x8000000000008089, 0x8000000000008003,
    0x8000000000008002, 0x8000000000000080, 0x000000000000800a, 0x800000008000000a,
    0x8000000080008081, 0x8000000000008080, 0x0000000080000001, 0x8000000080008008,
]

// keccak applies Keccak-f[1600] to the state, lane (x, y) at index
// x + 5y. The lanes live in locals for the 24 rounds and a round is
// written out: the column parities and what theta xors into each
// column; each lane xored, rotated and moved to its place (theta, rho
// and pi in one step); chi along each row; the round constant.
fn keccak(a: inout [25]u64) {
    var a0 = a[0]
    var a1 = a[1]
    var a2 = a[2]
    var a3 = a[3]
    var a4 = a[4]
    var a5 = a[5]
    var a6 = a[6]
    var a7 = a[7]
    var a8 = a[8]
    var a9 = a[9]
    var a10 = a[10]
    var a11 = a[11]
    var a12 = a[12]
    var a13 = a[13]
    var a14 = a[14]
    var a15 = a[15]
    var a16 = a[16]
    var a17 = a[17]
    var a18 = a[18]
    var a19 = a[19]
    var a20 = a[20]
    var a21 = a[21]
    var a22 = a[22]
    var a23 = a[23]
    var a24 = a[24]
    for r in 0..size(24) {
        let c0 = a0 ^ a5 ^ a10 ^ a15 ^ a20
        let c1 = a1 ^ a6 ^ a11 ^ a16 ^ a21
        let c2 = a2 ^ a7 ^ a12 ^ a17 ^ a22
        let c3 = a3 ^ a8 ^ a13 ^ a18 ^ a23
        let c4 = a4 ^ a9 ^ a14 ^ a19 ^ a24
        let d0 = c4 ^ ((c1 << 1) | (c1 >> 63))
        let d1 = c0 ^ ((c2 << 1) | (c2 >> 63))
        let d2 = c1 ^ ((c3 << 1) | (c3 >> 63))
        let d3 = c2 ^ ((c4 << 1) | (c4 >> 63))
        let d4 = c3 ^ ((c0 << 1) | (c0 >> 63))
        let b0 = a0 ^ d0
        let t1 = a6 ^ d1
        let b1 = ((t1 << 44) | (t1 >> 20))
        let t2 = a12 ^ d2
        let b2 = ((t2 << 43) | (t2 >> 21))
        let t3 = a18 ^ d3
        let b3 = ((t3 << 21) | (t3 >> 43))
        let t4 = a24 ^ d4
        let b4 = ((t4 << 14) | (t4 >> 50))
        let t5 = a3 ^ d3
        let b5 = ((t5 << 28) | (t5 >> 36))
        let t6 = a9 ^ d4
        let b6 = ((t6 << 20) | (t6 >> 44))
        let t7 = a10 ^ d0
        let b7 = ((t7 << 3) | (t7 >> 61))
        let t8 = a16 ^ d1
        let b8 = ((t8 << 45) | (t8 >> 19))
        let t9 = a22 ^ d2
        let b9 = ((t9 << 61) | (t9 >> 3))
        let t10 = a1 ^ d1
        let b10 = ((t10 << 1) | (t10 >> 63))
        let t11 = a7 ^ d2
        let b11 = ((t11 << 6) | (t11 >> 58))
        let t12 = a13 ^ d3
        let b12 = ((t12 << 25) | (t12 >> 39))
        let t13 = a19 ^ d4
        let b13 = ((t13 << 8) | (t13 >> 56))
        let t14 = a20 ^ d0
        let b14 = ((t14 << 18) | (t14 >> 46))
        let t15 = a4 ^ d4
        let b15 = ((t15 << 27) | (t15 >> 37))
        let t16 = a5 ^ d0
        let b16 = ((t16 << 36) | (t16 >> 28))
        let t17 = a11 ^ d1
        let b17 = ((t17 << 10) | (t17 >> 54))
        let t18 = a17 ^ d2
        let b18 = ((t18 << 15) | (t18 >> 49))
        let t19 = a23 ^ d3
        let b19 = ((t19 << 56) | (t19 >> 8))
        let t20 = a2 ^ d2
        let b20 = ((t20 << 62) | (t20 >> 2))
        let t21 = a8 ^ d3
        let b21 = ((t21 << 55) | (t21 >> 9))
        let t22 = a14 ^ d4
        let b22 = ((t22 << 39) | (t22 >> 25))
        let t23 = a15 ^ d0
        let b23 = ((t23 << 41) | (t23 >> 23))
        let t24 = a21 ^ d1
        let b24 = ((t24 << 2) | (t24 >> 62))
        a0 = b0 ^ (~b1 & b2)
        a1 = b1 ^ (~b2 & b3)
        a2 = b2 ^ (~b3 & b4)
        a3 = b3 ^ (~b4 & b0)
        a4 = b4 ^ (~b0 & b1)
        a5 = b5 ^ (~b6 & b7)
        a6 = b6 ^ (~b7 & b8)
        a7 = b7 ^ (~b8 & b9)
        a8 = b8 ^ (~b9 & b5)
        a9 = b9 ^ (~b5 & b6)
        a10 = b10 ^ (~b11 & b12)
        a11 = b11 ^ (~b12 & b13)
        a12 = b12 ^ (~b13 & b14)
        a13 = b13 ^ (~b14 & b10)
        a14 = b14 ^ (~b10 & b11)
        a15 = b15 ^ (~b16 & b17)
        a16 = b16 ^ (~b17 & b18)
        a17 = b17 ^ (~b18 & b19)
        a18 = b18 ^ (~b19 & b15)
        a19 = b19 ^ (~b15 & b16)
        a20 = b20 ^ (~b21 & b22)
        a21 = b21 ^ (~b22 & b23)
        a22 = b22 ^ (~b23 & b24)
        a23 = b23 ^ (~b24 & b20)
        a24 = b24 ^ (~b20 & b21)
        a0 = a0 ^ round_constants[r]
    }
    a[0] = a0
    a[1] = a1
    a[2] = a2
    a[3] = a3
    a[4] = a4
    a[5] = a5
    a[6] = a6
    a[7] = a7
    a[8] = a8
    a[9] = a9
    a[10] = a10
    a[11] = a11
    a[12] = a12
    a[13] = a13
    a[14] = a14
    a[15] = a15
    a[16] = a16
    a[17] = a17
    a[18] = a18
    a[19] = a19
    a[20] = a20
    a[21] = a21
    a[22] = a22
    a[23] = a23
    a[24] = a24
}

// A sponge that is absorbing: the state, the bytes of the block not
// yet xored into it, and what kind of sponge it is.
struct Sponge {
    a: [25]u64
    // Fewer than rate bytes; 168 is the largest rate, SHAKE128's.
    buf: [168]u8
    held: size
    rate: size
    // The byte that follows the message: the bits that tell the
    // functions apart, then the first bit of the padding.
    suffix: u8
}

fn sponge(rate: size, suffix: u8) -> Sponge {
    return Sponge{ a: [25]u64{}, buf: [168]u8{}, held: 0, rate: rate, suffix: suffix }
}

// Xors a block of rate bytes into the state, as little-endian lanes.
fn xor_block(a: inout [25]u64, b: [168]u8, rate: size) {
    for i in 0..rate / 8 {
        var w: u64 = 0
        for j in 0..size(8) { w = w | (u64(b[8 * i + j]) << u64(8 * j)) }
        a[i] = a[i] ^ w
    }
}

fn (s: inout Sponge) absorb(data: string) {
    let n = data.len()
    let rate = s.rate
    var at: size = 0
    if s.held > 0 {
        while s.held < rate && at < n {
            s.buf[s.held] = data[at]
            s.held += 1
            at += 1
        }
        if s.held < rate { return }
        xor_block(&s.a, s.buf, rate)
        keccak(&s.a)
        s.held = 0
    }
    // Whole blocks are xored in straight from data.
    while n - at >= rate {
        let p = data[at..at + rate]
        for i in 0..rate / 8 {
            let j = 8 * i
            let w = u64(p[j]) | (u64(p[j + 1]) << 8) | (u64(p[j + 2]) << 16) | (u64(p[j + 3]) << 24) |
                (u64(p[j + 4]) << 32) | (u64(p[j + 5]) << 40) | (u64(p[j + 6]) << 48) | (u64(p[j + 7]) << 56)
            s.a[i] = s.a[i] ^ w
        }
        keccak(&s.a)
        at += rate
    }
    while at < n {
        s.buf[s.held] = data[at]
        s.held += 1
        at += 1
    }
}

fn (s: inout Sponge) absorb_bytes(data: []u8) {
    for i in 0..data.len() {
        s.buf[s.held] = data[i]
        s.held += 1
        if s.held == s.rate {
            xor_block(&s.a, s.buf, s.rate)
            keccak(&s.a)
            s.held = 0
        }
    }
}

// Zeros up to the end of the block, as bytepad of SP 800-185 wants
// after a prefix.
fn (s: inout Sponge) fill_block() {
    if s.held == 0 { return }
    for i in s.held..s.rate { s.buf[i] = 0 }
    xor_block(&s.a, s.buf, s.rate)
    keccak(&s.a)
    s.held = 0
}

// The state once the message is padded and absorbed, ready to be
// squeezed: its first rate bytes are the first of the output.
fn (s: Sponge) finish() -> [25]u64 {
    var a = s.a
    var last = [168]u8{}
    for i in 0..s.held { last[i] = s.buf[i] }
    last[s.held] = s.suffix
    last[s.rate - 1] = last[s.rate - 1] | 0x80
    xor_block(&a, last, s.rate)
    keccak(&a)
    return a
}

/// A SHA-3 hash in progress, any of the four. It holds no pointers: a
/// copy is an independent hash from the same point.
pub struct Hasher {
    s: Sponge
    // The length of the digest in bytes.
    out: size
}

// The rate leaves a capacity of twice the digest.
fn fixed(out: size) -> Hasher {
    return Hasher{ s: sponge(200 - 2 * out, 0x06), out: out }
}

/// A fresh SHA3-256 hasher.
pub fn new() -> Hasher {
    return fixed(digest_size)
}

/// A fresh SHA3-224 hasher.
pub fn new224() -> Hasher {
    return fixed(digest_size224)
}

/// A fresh SHA3-384 hasher.
pub fn new384() -> Hasher {
    return fixed(digest_size384)
}

/// A fresh SHA3-512 hasher.
pub fn new512() -> Hasher {
    return fixed(digest_size512)
}

/// SHA3-256 as a value, for the functions that take any hash:
/// `hmac.sum(sha3.hash, key, msg)`. It is a fresh hasher, which they
/// copy and never change.
pub let hash: Hasher = new()

/// SHA3-224 as a value, for the functions that take any hash.
pub let hash224: Hasher = new224()

/// SHA3-384 as a value, for the functions that take any hash.
pub let hash384: Hasher = new384()

/// SHA3-512 as a value, for the functions that take any hash.
pub let hash512: Hasher = new512()

/// The SHA3-256 digest of s, as 32 raw bytes.
pub fn sum(s: string) -> string {
    var h = new()
    h.update(s)
    return h.sum()
}

/// The SHA3-256 digest of s in lowercase hex.
pub fn hex_sum(s: string) -> string {
    return hex.encode(sum(s))
}

/// The SHA3-224 digest of s, as 28 raw bytes.
pub fn sum224(s: string) -> string {
    var h = new224()
    h.update(s)
    return h.sum()
}

/// The SHA3-224 digest of s in lowercase hex.
pub fn hex_sum224(s: string) -> string {
    return hex.encode(sum224(s))
}

/// The SHA3-384 digest of s, as 48 raw bytes.
pub fn sum384(s: string) -> string {
    var h = new384()
    h.update(s)
    return h.sum()
}

/// The SHA3-384 digest of s in lowercase hex.
pub fn hex_sum384(s: string) -> string {
    return hex.encode(sum384(s))
}

/// The SHA3-512 digest of s, as 64 raw bytes.
pub fn sum512(s: string) -> string {
    var h = new512()
    h.update(s)
    return h.sum()
}

/// The SHA3-512 digest of s in lowercase hex.
pub fn hex_sum512(s: string) -> string {
    return hex.encode(sum512(s))
}

/// Feeds data to the hash.
pub fn (h: inout Hasher) update(data: string) {
    h.s.absorb(data)
}

/// Feeds the bytes of an array or of a slice to the hash, as update
/// feeds those of a string: for a digest or a key held in an array.
pub fn (h: inout Hasher) update_bytes(data: []u8) {
    h.s.absorb_bytes(data)
}

/// update, as the io.Writer interface spells it.
pub fn (h: inout Hasher) write(data: string) -> Result[(), io.Error] {
    h.s.absorb(data)
    return Ok(())
}

/// The digest of everything fed so far, as raw bytes: 32 from a
/// SHA3-256 hasher, 28, 48 or 64 from the others. The hasher is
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
    // A digest is never longer than the rate, so one block holds it.
    let a = h.s.finish()
    for i in 0..h.out { out[i] = u8.truncate(a[i / 8] >> u64(8 * (i % 8))) }
}

/// sum in lowercase hex.
pub fn (h: Hasher) hex_sum() -> string {
    return hex.encode(h.sum())
}

/// The size in bytes of the blocks this hash absorbs, its rate: 136
/// for SHA3-256, 144, 104 or 72 for the others.
pub fn (h: Hasher) block_size() -> size {
    return h.s.rate
}

/// The size in bytes of the digest `sum` returns.
pub fn (h: Hasher) digest_size() -> size {
    return h.out
}

/// An extendable-output function in progress: SHAKE128, SHAKE256, or a
/// cSHAKE. It is fed like a Hasher; its output is read from `xof()` or
/// cut by `sum_len`.
pub struct Shake {
    s: Sponge
}

/// A fresh SHAKE128.
pub fn new_shake128() -> Shake {
    return Shake{ s: sponge(shake128_rate, 0x1F) }
}

/// A fresh SHAKE256.
pub fn new_shake256() -> Shake {
    return Shake{ s: sponge(shake256_rate, 0x1F) }
}

// left_encode of SP 800-185: x as big-endian bytes, as few as hold it
// and at least one, after their count.
fn left_encode(x: u64) -> string {
    var n: size = 1
    while n < 8 && x >> u64(8 * n) != 0 { n += 1 }
    var sb = strbuf()
    sb.push_byte(u8.truncate(n))
    for i in 0..n { sb.push_byte(u8.truncate(x >> u64(8 * (n - 1 - i)))) }
    return sb.into_string()
}

// right_encode: the same bytes before their count.
fn right_encode(x: u64) -> string {
    var n: size = 1
    while n < 8 && x >> u64(8 * n) != 0 { n += 1 }
    var sb = strbuf()
    for i in 0..n { sb.push_byte(u8.truncate(x >> u64(8 * (n - 1 - i)))) }
    sb.push_byte(u8.truncate(n))
    return sb.into_string()
}

// encode_string, absorbed: the length of s in bits, then s.
fn (s: inout Sponge) absorb_string(text: string) {
    s.absorb(left_encode(u64(text.len()) * 8))
    s.absorb(text)
}

fn cshake(rate: size, name: string, custom: string) -> Shake {
    // With neither string, cSHAKE is defined to be SHAKE.
    if name.len() == 0 && custom.len() == 0 { return Shake{ s: sponge(rate, 0x1F) } }
    var s = sponge(rate, 0x04)
    s.absorb(left_encode(u64(rate)))
    s.absorb_string(name)
    s.absorb_string(custom)
    s.fill_block()
    return Shake{ s: s }
}

/// A fresh cSHAKE128 (SP 800-185): SHAKE128 made a different function
/// by two strings. `name` is for the functions NIST defines on top of
/// cSHAKE and is otherwise empty; `custom` is the application's: a
/// fixed string that says what the output is for. With both empty it
/// is SHAKE128.
pub fn new_cshake128(name: string, custom: string) -> Shake {
    return cshake(shake128_rate, name, custom)
}

/// A fresh cSHAKE256; see new_cshake128.
pub fn new_cshake256(name: string, custom: string) -> Shake {
    return cshake(shake256_rate, name, custom)
}

/// Feeds data to the function.
pub fn (x: inout Shake) update(data: string) {
    x.s.absorb(data)
}

/// update, as the io.Writer interface spells it.
pub fn (x: inout Shake) write(data: string) -> Result[(), io.Error] {
    x.s.absorb(data)
    return Ok(())
}

/// The output for everything fed so far, as a stream to read from. It
/// is a snapshot: the Shake is unchanged, and what it is fed later
/// does not reach this Output.
pub fn (x: Shake) xof() -> Output {
    return Output{ a: x.s.finish(), rate: x.s.rate, at: 0, pos: 0 }
}

/// The first n bytes of the output for everything fed so far. A
/// shorter output is the start of a longer one. The Shake is unchanged
/// and can take more.
pub fn (x: Shake) sum_len(n: size) -> string {
    var out = x.xof()
    return out.take(n)
}

/// The first n bytes of SHAKE128 over data.
pub fn shake128(data: string, n: size) -> string {
    var x = new_shake128()
    x.update(data)
    return x.sum_len(n)
}

/// The first n bytes of SHAKE256 over data.
pub fn shake256(data: string, n: size) -> string {
    var x = new_shake256()
    x.update(data)
    return x.sum_len(n)
}

/// The first n bytes of cSHAKE128 over data, under a function name
/// and a customisation string; see new_cshake128.
pub fn cshake128(data: string, n: size, name: string, custom: string) -> string {
    var x = new_cshake128(name, custom)
    x.update(data)
    return x.sum_len(n)
}

/// The first n bytes of cSHAKE256 over data; see new_cshake128.
pub fn cshake256(data: string, n: size, name: string, custom: string) -> string {
    var x = new_cshake256(name, custom)
    x.update(data)
    return x.sum_len(n)
}

/// The output of an extendable-output function: a stream of bytes
/// read in pieces, each read continuing where the last one stopped. It
/// is also an io.Reader, one that never ends, so read a counted number
/// of bytes from it and do not hand it to `io.read_all`.
pub struct Output {
    a: [25]u64
    rate: size
    // How many bytes of the block the state now holds are read.
    at: size
    pos: u64
}

/// The next n bytes of the output.
pub fn (o: inout Output) take(n: size) -> string {
    var out = strbuf()
    var left = n
    while left > 0 {
        if o.at == o.rate {
            keccak(&o.a)
            o.at = 0
        }
        // The rate is a whole number of lanes, so a lane that starts
        // here is in this block.
        if o.at % 8 == 0 && left >= 8 {
            let w = o.a[o.at / 8]
            out.push_byte(u8.truncate(w))
            out.push_byte(u8.truncate(w >> 8))
            out.push_byte(u8.truncate(w >> 16))
            out.push_byte(u8.truncate(w >> 24))
            out.push_byte(u8.truncate(w >> 32))
            out.push_byte(u8.truncate(w >> 40))
            out.push_byte(u8.truncate(w >> 48))
            out.push_byte(u8.truncate(w >> 56))
            o.at += 8
            left -= 8
        } else {
            out.push_byte(u8.truncate(o.a[o.at / 8] >> u64(8 * (o.at % 8))))
            o.at += 1
            left -= 1
        }
    }
    o.pos = u64.wrapping_add(o.pos, u64(n))
    return out.into_string()
}

/// take, as the io.Reader interface spells it: max bytes each time,
/// never fewer and never an error.
pub fn (o: inout Output) read(max: size) -> Result[string, io.Error] {
    return Ok(o.take(max))
}

/// How many bytes of the output have been read.
pub fn (o: Output) position() -> u64 {
    return o.pos
}

/// A KMAC in progress (SP 800-185): a MAC under a key of any length,
/// with a tag of any length. The message is fed with update; `sum(n)`
/// is the tag.
pub struct Kmac {
    x: Shake
}

fn kmac(rate: size, key: string, custom: string) -> Kmac {
    var x = cshake(rate, "KMAC", custom)
    x.s.absorb(left_encode(u64(rate)))
    x.s.absorb_string(key)
    x.s.fill_block()
    return Kmac{ x: x }
}

/// A fresh KMAC128 under key. `custom` is a string that says what the
/// tag is for, so that tags made for one purpose are not valid for
/// another; it may be empty. The key should be at least 16 random
/// bytes.
pub fn new_kmac128(key: string, custom: string) -> Kmac {
    return kmac(shake128_rate, key, custom)
}

/// A fresh KMAC256 under key; see new_kmac128. The key should be at
/// least 32 random bytes.
pub fn new_kmac256(key: string, custom: string) -> Kmac {
    return kmac(shake256_rate, key, custom)
}

/// Feeds a piece of the message to the MAC.
pub fn (k: inout Kmac) update(data: string) {
    k.x.s.absorb(data)
}

/// update, as the io.Writer interface spells it.
pub fn (k: inout Kmac) write(data: string) -> Result[(), io.Error] {
    k.x.s.absorb(data)
    return Ok(())
}

/// The tag of n bytes over everything fed so far. The length is part
/// of what is authenticated: a tag of 16 bytes is not the start of the
/// tag of 32. The Kmac is unchanged and can take more. Compare tags
/// with `subtle.equal`.
pub fn (k: Kmac) sum(n: size) -> string {
    var x = k.x
    x.s.absorb(right_encode(u64(n) * 8))
    return x.sum_len(n)
}

/// The MAC as a stream of any length, KMACXOF: for when the length is
/// not known beforehand. Its bytes are unrelated to those of `sum`.
pub fn (k: Kmac) xof() -> Output {
    var x = k.x
    x.s.absorb(right_encode(0))
    return x.xof()
}

/// KMAC128 of msg under key: a tag of n bytes, bound to the string
/// custom. See new_kmac128.
pub fn kmac128(key: string, msg: string, n: size, custom: string) -> string {
    var k = new_kmac128(key, custom)
    k.update(msg)
    return k.sum(n)
}

/// KMAC256 of msg under key: a tag of n bytes, bound to the string
/// custom. See new_kmac128.
pub fn kmac256(key: string, msg: string, n: size, custom: string) -> string {
    var k = new_kmac256(key, custom)
    k.update(msg)
    return k.sum(n)
}
