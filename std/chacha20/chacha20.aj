// ChaCha20 (RFC 8439): a stream cipher under a 256-bit key and a 96-bit
// nonce, and HChaCha20 with the 192-bit nonce of XChaCha20.
//
// Most programs do not want this package. ChaCha20 alone keeps data
// secret and does nothing to keep it intact: anyone who can reach the
// ciphertext can flip any bit of the plaintext without being noticed.
// To encrypt messages or files, use `chacha20poly1305`, which adds the
// authentication that this lacks. This package is what that one is
// built from, and is here for the formats and protocols that name
// ChaCha20 itself.
//
//   let ct = chacha20.xor(key, nonce, 1, plaintext)?    // and back with the same call
//
//   var c = chacha20.new(key, nonce, 0)?
//   let first = c.xor(head)?
//   let rest = c.xor(tail)?                             // the same as xor(head + tail)
//   c.seek(1000)                                        // the keystream from block 1000 on
//
// The cipher is a keystream that is XORed into the data, so encrypting
// and decrypting are one operation. The keystream comes in blocks of
// 64 bytes numbered by a 32-bit counter: one key and nonce cover at
// most 2^32 blocks, 256 GiB, and going past the last block is the
// error `CounterOverflow`, never a silent wrap back to block zero.
//
// A nonce must never be used twice under one key: two messages
// encrypted with the same key and nonce are XORed with the same
// keystream, and whoever sees both ciphertexts learns the XOR of the
// plaintexts. The nonce is not secret. With 96 bits it is too short
// to be drawn at random for many messages, so it is a counter, or the
// 192-bit nonce of `new_x` is used, which is long enough for random
// nonces. This package does not make nonces: they are parameters, and
// random ones come from the operating system's generator in `rand`.
//
// The algorithm is additions, rotations and XORs of 32-bit words, so
// its control flow and memory access depend on the lengths of its
// inputs and never on the key or the data. The key and the keystream
// are not wiped from memory afterwards.
import "binary"
import "strings"

/// The size of a key in bytes.
pub let key_size: size = 32
/// The size of a nonce in bytes.
pub let nonce_size: size = 12
/// The size in bytes of the longer nonce of XChaCha20, that `new_x` and
/// `xor_x` take.
pub let nonce_size_x: size = 24
/// The size in bytes of a block of the keystream.
pub let block_size: size = 64

/// What can be wrong with a call.
pub enum Error {
    /// The key is not 32 bytes long; `got` is its length.
    KeyLength(got: size)
    /// The nonce does not have the length the function takes; `got` is
    /// its length.
    NonceLength(got: size)
    /// The data would pass the last of the 2^32 blocks of keystream
    /// that one key and nonce give.
    CounterOverflow
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        KeyLength(got)   => f"a ChaCha20 key is {key_size} bytes, not {got}"
        NonceLength(got) => f"a ChaCha20 nonce is {nonce_size} bytes, or {nonce_size_x} for XChaCha20, not {got}"
        CounterOverflow  => "the data passes the last block of the ChaCha20 keystream"
    }
}

// The number of blocks one key and nonce give.
let blocks: u64 = 1 << 32

// The four bytes of s at `at` as a little-endian word.
fn word(s: string, at: size) -> u32 {
    return binary.u32_le(s, at)
}

// rounds runs the twenty rounds over a state in place: ten times the
// quarter-round on the four columns and then on the four diagonals.
// The state is held in locals and the quarter-round is written out,
// since this is where all of the time goes.
fn rounds(s: inout [16]u32) {
    var x0 = s[0]
    var x1 = s[1]
    var x2 = s[2]
    var x3 = s[3]
    var x4 = s[4]
    var x5 = s[5]
    var x6 = s[6]
    var x7 = s[7]
    var x8 = s[8]
    var x9 = s[9]
    var x10 = s[10]
    var x11 = s[11]
    var x12 = s[12]
    var x13 = s[13]
    var x14 = s[14]
    var x15 = s[15]
    for _ in 0..10 {
        // The columns.
        x0 = u32.wrapping_add(x0, x4)
        x12 = x12 ^ x0
        x12 = (x12 << 16) | (x12 >> 16)
        x8 = u32.wrapping_add(x8, x12)
        x4 = x4 ^ x8
        x4 = (x4 << 12) | (x4 >> 20)
        x0 = u32.wrapping_add(x0, x4)
        x12 = x12 ^ x0
        x12 = (x12 << 8) | (x12 >> 24)
        x8 = u32.wrapping_add(x8, x12)
        x4 = x4 ^ x8
        x4 = (x4 << 7) | (x4 >> 25)
        x1 = u32.wrapping_add(x1, x5)
        x13 = x13 ^ x1
        x13 = (x13 << 16) | (x13 >> 16)
        x9 = u32.wrapping_add(x9, x13)
        x5 = x5 ^ x9
        x5 = (x5 << 12) | (x5 >> 20)
        x1 = u32.wrapping_add(x1, x5)
        x13 = x13 ^ x1
        x13 = (x13 << 8) | (x13 >> 24)
        x9 = u32.wrapping_add(x9, x13)
        x5 = x5 ^ x9
        x5 = (x5 << 7) | (x5 >> 25)
        x2 = u32.wrapping_add(x2, x6)
        x14 = x14 ^ x2
        x14 = (x14 << 16) | (x14 >> 16)
        x10 = u32.wrapping_add(x10, x14)
        x6 = x6 ^ x10
        x6 = (x6 << 12) | (x6 >> 20)
        x2 = u32.wrapping_add(x2, x6)
        x14 = x14 ^ x2
        x14 = (x14 << 8) | (x14 >> 24)
        x10 = u32.wrapping_add(x10, x14)
        x6 = x6 ^ x10
        x6 = (x6 << 7) | (x6 >> 25)
        x3 = u32.wrapping_add(x3, x7)
        x15 = x15 ^ x3
        x15 = (x15 << 16) | (x15 >> 16)
        x11 = u32.wrapping_add(x11, x15)
        x7 = x7 ^ x11
        x7 = (x7 << 12) | (x7 >> 20)
        x3 = u32.wrapping_add(x3, x7)
        x15 = x15 ^ x3
        x15 = (x15 << 8) | (x15 >> 24)
        x11 = u32.wrapping_add(x11, x15)
        x7 = x7 ^ x11
        x7 = (x7 << 7) | (x7 >> 25)
        // The diagonals.
        x0 = u32.wrapping_add(x0, x5)
        x15 = x15 ^ x0
        x15 = (x15 << 16) | (x15 >> 16)
        x10 = u32.wrapping_add(x10, x15)
        x5 = x5 ^ x10
        x5 = (x5 << 12) | (x5 >> 20)
        x0 = u32.wrapping_add(x0, x5)
        x15 = x15 ^ x0
        x15 = (x15 << 8) | (x15 >> 24)
        x10 = u32.wrapping_add(x10, x15)
        x5 = x5 ^ x10
        x5 = (x5 << 7) | (x5 >> 25)
        x1 = u32.wrapping_add(x1, x6)
        x12 = x12 ^ x1
        x12 = (x12 << 16) | (x12 >> 16)
        x11 = u32.wrapping_add(x11, x12)
        x6 = x6 ^ x11
        x6 = (x6 << 12) | (x6 >> 20)
        x1 = u32.wrapping_add(x1, x6)
        x12 = x12 ^ x1
        x12 = (x12 << 8) | (x12 >> 24)
        x11 = u32.wrapping_add(x11, x12)
        x6 = x6 ^ x11
        x6 = (x6 << 7) | (x6 >> 25)
        x2 = u32.wrapping_add(x2, x7)
        x13 = x13 ^ x2
        x13 = (x13 << 16) | (x13 >> 16)
        x8 = u32.wrapping_add(x8, x13)
        x7 = x7 ^ x8
        x7 = (x7 << 12) | (x7 >> 20)
        x2 = u32.wrapping_add(x2, x7)
        x13 = x13 ^ x2
        x13 = (x13 << 8) | (x13 >> 24)
        x8 = u32.wrapping_add(x8, x13)
        x7 = x7 ^ x8
        x7 = (x7 << 7) | (x7 >> 25)
        x3 = u32.wrapping_add(x3, x4)
        x14 = x14 ^ x3
        x14 = (x14 << 16) | (x14 >> 16)
        x9 = u32.wrapping_add(x9, x14)
        x4 = x4 ^ x9
        x4 = (x4 << 12) | (x4 >> 20)
        x3 = u32.wrapping_add(x3, x4)
        x14 = x14 ^ x3
        x14 = (x14 << 8) | (x14 >> 24)
        x9 = u32.wrapping_add(x9, x14)
        x4 = x4 ^ x9
        x4 = (x4 << 7) | (x4 >> 25)
    }
    s[0] = x0
    s[1] = x1
    s[2] = x2
    s[3] = x3
    s[4] = x4
    s[5] = x5
    s[6] = x6
    s[7] = x7
    s[8] = x8
    s[9] = x9
    s[10] = x10
    s[11] = x11
    s[12] = x12
    s[13] = x13
    s[14] = x14
    s[15] = x15
}

// The block function: the keystream block of a state, as sixteen
// little-endian words. The state after the rounds is added to the
// state before them, which is what makes the function one-way.
fn block_words(s: [16]u32, out: inout [16]u32) {
    var x = s
    rounds(&x)
    for i in 0..size(16) { out[i] = u32.wrapping_add(x[i], s[i]) }
}

// The state for a key, a counter and a nonce of twelve bytes found at
// `at` in `nonce`: "expand 32-byte k", the key, the counter, the nonce.
fn state(key: string, counter: u32, nonce: string, at: size) -> [16]u32 {
    return [
        0x61707865,    0x3320646e,      0x79622d32,          0x6b206574,
        word(key, 0),  word(key, 4),    word(key, 8),        word(key, 12),
        word(key, 16), word(key, 20),   word(key, 24),       word(key, 28),
        counter,       word(nonce, at), word(nonce, at + 4), word(nonce, at + 8),
    ]
}

fn push_word(out: inout strbuf, w: u32) {
    binary.push_u32_le(&out, w)
}

/// A keystream in progress: what `new` returns, to encrypt or decrypt
/// data that arrives in pieces, or from a block in the middle.
pub struct Cipher {
    // The state of the block function; word 12 is not used, the
    // counter is `next`.
    st: [16]u32
    // The index of the next block to generate; `blocks` when the last
    // one has been generated.
    next: u64
    // The block generated last, and how many of its bytes are used.
    ks: [16]u32
    used: size
}

/// A cipher under a 32-byte key and a 12-byte nonce, whose keystream
/// starts at the block `counter`. The nonce must be used once under
/// the key. RFC 8439's AEAD starts at block 1 and keeps block 0 for
/// the authenticator's key; a format that has only ChaCha20 usually
/// starts at 0.
pub fn new(key: string, nonce: string, counter: u32) -> Result[Cipher, Error] {
    if key.len() != key_size { return Err(Error.KeyLength(got: key.len())) }
    if nonce.len() != nonce_size { return Err(Error.NonceLength(got: nonce.len())) }
    return Ok(Cipher{ st: state(key, 0, nonce, 0), next: u64(counter), ks: [16]u32{}, used: block_size })
}

/// A cipher for XChaCha20: a 32-byte key and a 24-byte nonce, which is
/// long enough to be drawn at random for every message. The first 16
/// bytes of the nonce and the key give a subkey through HChaCha20, and
/// the rest is ChaCha20 under that subkey.
pub fn new_x(key: string, nonce: string, counter: u32) -> Result[Cipher, Error] {
    if key.len() != key_size { return Err(Error.KeyLength(got: key.len())) }
    if nonce.len() != nonce_size_x { return Err(Error.NonceLength(got: nonce.len())) }
    let subkey = hchacha20(key, nonce[..16])?
    // The nonce of the inner cipher is four zero bytes and the last
    // eight bytes of the long one.
    var st = state(subkey, 0, nonce, 12)
    st[13] = 0
    return Ok(Cipher{ st: st, next: u64(counter), ks: [16]u32{}, used: block_size })
}

/// data XORed with the keystream from the block `counter` on, under a
/// 32-byte key and a 12-byte nonce: the ciphertext of a plaintext, and
/// the plaintext of a ciphertext. The result is as long as data.
pub fn xor(key: string, nonce: string, counter: u32, data: string) -> Result[string, Error] {
    var c = new(key, nonce, counter)?
    return c.xor(data)
}

/// `xor` for XChaCha20, with a 24-byte nonce.
pub fn xor_x(key: string, nonce: string, counter: u32, data: string) -> Result[string, Error] {
    var c = new_x(key, nonce, counter)?
    return c.xor(data)
}

/// One 64-byte block of the keystream: the ChaCha20 block function of
/// RFC 8439 §2.3.
pub fn block(key: string, nonce: string, counter: u32) -> Result[string, Error] {
    var c = new(key, nonce, counter)?
    return c.keystream(block_size)
}

/// HChaCha20: a 32-byte subkey from a 32-byte key and a 16-byte nonce.
/// It is the step that turns the 24-byte nonce of XChaCha20 into a key
/// and a 12-byte nonce; `new_x` applies it.
pub fn hchacha20(key: string, nonce: string) -> Result[string, Error] {
    if key.len() != key_size { return Err(Error.KeyLength(got: key.len())) }
    if nonce.len() != 16 { return Err(Error.NonceLength(got: nonce.len())) }
    var s = state(key, word(nonce, 0), nonce, 4)
    rounds(&s)
    // The first and the last row, without the addition of the state.
    var out = strbuf()
    for i in 0..size(4) { push_word(&out, s[i]) }
    for i in 12..size(16) { push_word(&out, s[i]) }
    return Ok(out.into_string())
}

// The number of bytes of keystream left before the last block ends.
fn (c: Cipher) left() -> u64 {
    return u64(block_size - c.used) + (blocks - c.next) * u64(block_size)
}

// Generates the next block into c.ks. The caller has checked that
// there is one.
fn (c: inout Cipher) refill() {
    var s = c.st
    s[12] = u32.truncate(c.next)
    block_words(s, &c.ks)
    c.next += 1
    c.used = 0
}

/// data XORed with the next bytes of the keystream. Pieces may be of
/// any length: the result for a message is the same however it is cut
/// up. When data would pass the last block the result is
/// `CounterOverflow` and the cipher is unchanged.
pub fn (c: inout Cipher) xor(data: string) -> Result[string, Error] {
    let n = data.len()
    if u64(n) > c.left() { return Err(Error.CounterOverflow) }
    var out = strbuf()
    var at: size = 0
    // What is left of the block in hand.
    while c.used < block_size && at < n {
        out.push_byte(data[at] ^ u8.truncate(c.ks[c.used / 4] >> u32(8 * (c.used % 4))))
        c.used += 1
        at += 1
    }
    // Whole blocks, straight from data.
    var s = c.st
    var ks = [16]u32{}
    // A block of output is put together as sixteen word stores and
    // appended in one piece.
    var blk = [64]u8{}
    out.reserve(n - at)
    while n - at >= block_size {
        s[12] = u32.truncate(c.next)
        block_words(s, &ks)
        c.next += 1
        let b = data[at..at + block_size]
        for i in 0..size(16) { binary.put_u32_le(&blk[..], 4 * i, ks[i] ^ binary.u32_le(b, 4 * i)) }
        out.push_bytes(blk)
        at += block_size
    }
    if at < n {
        c.refill()
        while at < n {
            out.push_byte(data[at] ^ u8.truncate(c.ks[c.used / 4] >> u32(8 * (c.used % 4))))
            c.used += 1
            at += 1
        }
    }
    return Ok(out.into_string())
}

/// The next n bytes of the keystream themselves, which is `xor` of n
/// zero bytes.
pub fn (c: inout Cipher) keystream(n: size) -> Result[string, Error] {
    return c.xor(strings.repeat("\x00", n))
}

/// Moves to the start of the block `counter`, so that the next byte
/// of keystream is its first. Any block costs the same.
pub fn (c: inout Cipher) seek(counter: u32) {
    c.next = u64(counter)
    c.used = block_size
}
