// AES-GCM (NIST SP 800-38D): authenticated encryption with associated
// data under an AES key of 128, 192 or 256 bits and a 96-bit nonce.
//
// Use this package when a format or a protocol says AES-GCM, or a
// policy asks for AES. When the choice is free, `chacha20poly1305` is
// the better default here: it is about twice as fast in this library,
// which has no access to the processor's AES instructions, and its
// XChaCha20 variant takes nonces that can be drawn at random.
//
//   let sealed = aesgcm.seal(key, nonce, plaintext, header)?      // 12-byte nonce
//   let plaintext = aesgcm.open(key, nonce, sealed, header)?
//
//   let c = aesgcm.new(key)?                    // many messages under one key
//   let sealed = c.seal(nonce, plaintext, header)?
//
// `seal` returns the ciphertext followed by a 16-byte tag. `open`
// checks the tag before it decrypts anything, and returns either the
// plaintext or an error: when the key, the nonce, the ciphertext, the
// tag or the associated data is not what `seal` had, the error is
// `Authentication` and no plaintext is returned. The errors are those
// of the `aead` package, and `algorithm()` and `algorithm128()` give
// the cipher as a value of its common shape.
//
// The nonce is the one thing to get right, and AES-GCM is unforgiving
// about it. A nonce must never be used for two messages under the
// same key. If one is, whoever sees both ciphertexts learns the XOR of
// the two plaintexts, and can recover the authentication key, which
// does not depend on the nonce: every message under that AES key,
// past and future, can then be forged. The nonce is not secret. With
// 96 bits it is too short to be drawn at random for many messages:
// NIST's limit is 2^32 messages under one key with random nonces. Use
// a counter that cannot repeat, or change keys well before that limit;
// when nonces must be random, use XChaCha20-Poly1305 instead. This
// package does not make nonces; they are parameters.
//
// A nonce is 12 bytes, the length the standard is built around and the
// one to use. A nonce of any other length but zero is accepted as
// well, as SP 800-38D defines it, for the formats that have one; it is
// hashed down to a counter block, which buys nothing over 12 bytes. An
// empty nonce is the error `NonceLength`. The tag is always 16 bytes:
// truncated tags, which weaken the authentication, are not offered.
// One message is at most 2^36 - 32 bytes, the limit of SP 800-38D, and
// a longer one is the error `TooLong`. AES-GCM-SIV (RFC 8452), which
// tolerates a repeated nonce, is not implemented.
//
// Timing: AES is the bitsliced, constant-time implementation of the
// `aes` package, and the authenticator, GHASH, multiplies in the field
// of 2^128 elements without a table that depends on the key: the
// carry-less products are built from ordinary integer multiplications
// of words whose bits are spread out, so that the carries fall into
// the gaps (the method of BearSSL's ghash_ctmul64). That is constant
// time as far as the processor's 64-bit multiplication is, which holds
// on the common 64-bit processors. The tag is compared in time that
// does not depend on where it differs. The key and the plaintext are
// not wiped from memory.
import "aead"
import "aes"
import "hmac"

/// The size of a key in bytes for AES-256-GCM; `seal` and `new` also
/// take keys of 16 and 24 bytes, for AES-128 and AES-192.
pub let key_size: size = 32
/// The size of a nonce in bytes: the standard one, which is the one to
/// use.
pub let nonce_size: size = 12
/// How many bytes longer than the plaintext a sealed message is: the
/// size of the tag.
pub let overhead: size = 16

// The longest plaintext: 2^39 - 256 bits.
let max_plaintext: u64 = (1 << 36) - 32

let zero_block = "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"

/// AES-GCM under one key, ready to seal and open: what `new` returns.
/// Making one runs the AES key schedule, so a program that handles
/// many messages under a key keeps it.
pub struct Cipher {
    block: aes.Cipher
    // The hash key H, the encryption of the zero block, as two
    // big-endian words; the same with the bits of each word reversed;
    // and the XOR of the halves of each, for Karatsuba's middle
    // product.
    h0: u64
    h1: u64
    h0r: u64
    h1r: u64
    h2: u64
    h2r: u64
}

fn convert[T](r: own Result[T, aes.Error]) -> Result[T, aead.Error] {
    return match own r {
        Ok(v)  => Ok(v)
        Err(e) => match e {
            KeyLength(got)   => Err(aead.Error.KeyLength(got: got))
            IvLength(got)    => Err(aead.Error.NonceLength(got: got))
            BlockLength(got) => Err(aead.Error.TooShort(got: got))
            Padding          => Err(aead.Error.Authentication)
        }
    }
}

// The eight bytes of s at `at` as a big-endian word.
fn word(s: string, at: size) -> u64 {
    return (u64(s[at]) << 56) | (u64(s[at + 1]) << 48) | (u64(s[at + 2]) << 40) | (u64(s[at + 3]) << 32) |
        (u64(s[at + 4]) << 24) | (u64(s[at + 5]) << 16) | (u64(s[at + 6]) << 8) | u64(s[at + 7])
}

// The multiplication below, bmul, rev and mix, follows BearSSL's
// ghash_ctmul64 (src/hash/ghash_ctmul64.c), Copyright (c) 2016 Thomas
// Pornin <pornin@bolet.org>, under the MIT licence whose text is in
// std/aes/aes.aj.

// The carry-less product of x and y, its low 64 bits: the product of
// two polynomials over GF(2). Each operand is split into four words
// that keep every fourth bit. In an integer product of two such words
// the bit that the carry-less product wants is at every fourth
// position again, and the three zero bits between two of them take
// the carries of the additions, at most fifteen terms, that an
// integer multiplication makes and a carry-less one must not.
fn bmul(x: u64, y: u64) -> u64 {
    let x0 = x & 0x1111_1111_1111_1111
    let x1 = x & 0x2222_2222_2222_2222
    let x2 = x & 0x4444_4444_4444_4444
    let x3 = x & 0x8888_8888_8888_8888
    let y0 = y & 0x1111_1111_1111_1111
    let y1 = y & 0x2222_2222_2222_2222
    let y2 = y & 0x4444_4444_4444_4444
    let y3 = y & 0x8888_8888_8888_8888
    let z0 = u64.wrapping_mul(x0, y0) ^ u64.wrapping_mul(x1, y3) ^ u64.wrapping_mul(x2, y2) ^
        u64.wrapping_mul(x3, y1)
    let z1 = u64.wrapping_mul(x0, y1) ^ u64.wrapping_mul(x1, y0) ^ u64.wrapping_mul(x2, y3) ^
        u64.wrapping_mul(x3, y2)
    let z2 = u64.wrapping_mul(x0, y2) ^ u64.wrapping_mul(x1, y1) ^ u64.wrapping_mul(x2, y0) ^
        u64.wrapping_mul(x3, y3)
    let z3 = u64.wrapping_mul(x0, y3) ^ u64.wrapping_mul(x1, y2) ^ u64.wrapping_mul(x2, y1) ^
        u64.wrapping_mul(x3, y0)
    return (z0 & 0x1111_1111_1111_1111) | (z1 & 0x2222_2222_2222_2222) | (z2 & 0x4444_4444_4444_4444) |
        (z3 & 0x8888_8888_8888_8888)
}

// x with its 64 bits in the opposite order. The high half of a
// carry-less product is the low half of the product of the reversed
// operands, reversed and moved down one bit.
fn rev(x: u64) -> u64 {
    mut v = x
    v = ((v & 0x5555_5555_5555_5555) << 1) | ((v >> 1) & 0x5555_5555_5555_5555)
    v = ((v & 0x3333_3333_3333_3333) << 2) | ((v >> 2) & 0x3333_3333_3333_3333)
    v = ((v & 0x0F0F_0F0F_0F0F_0F0F) << 4) | ((v >> 4) & 0x0F0F_0F0F_0F0F_0F0F)
    v = ((v & 0x00FF_00FF_00FF_00FF) << 8) | ((v >> 8) & 0x00FF_00FF_00FF_00FF)
    v = ((v & 0x0000_FFFF_0000_FFFF) << 16) | ((v >> 16) & 0x0000_FFFF_0000_FFFF)
    return (v << 32) | (v >> 32)
}

/// The cipher under an AES key of 16, 24 or 32 bytes.
pub fn new(key: string) -> Result[Cipher, aead.Error] {
    let block = convert(aes.new(key))?
    let h = convert(block.encrypt_block(zero_block))?
    let h1 = word(h, 0)
    let h0 = word(h, 8)
    let h0r = rev(h0)
    let h1r = rev(h1)
    return Ok(Cipher{ block: block, h0: h0, h1: h1, h0r: h0r, h1r: h1r, h2: h0 ^ h1, h2r: h0r ^ h1r })
}

// mix folds one block, given as two big-endian words, into the GHASH
// state y: y = (y ^ block) * H in GF(2^128), in GCM's reflected
// representation.
fn (c: Cipher) mix(y: inout [2]u64, b1: u64, b0: u64) {
    let y1 = y[1] ^ b1
    let y0 = y[0] ^ b0
    let y0r = rev(y0)
    let y1r = rev(y1)
    let y2 = y0 ^ y1
    let y2r = y0r ^ y1r
    // Karatsuba: three products for the low halves and three for the
    // high halves of the 256-bit result.
    let z0 = bmul(y0, c.h0)
    let z1 = bmul(y1, c.h1)
    mut z2 = bmul(y2, c.h2)
    mut z0h = bmul(y0r, c.h0r)
    mut z1h = bmul(y1r, c.h1r)
    mut z2h = bmul(y2r, c.h2r)
    z2 = z2 ^ z0 ^ z1
    z2h = z2h ^ z0h ^ z1h
    z0h = rev(z0h) >> 1
    z1h = rev(z1h) >> 1
    z2h = rev(z2h) >> 1
    mut v0 = z0
    mut v1 = z0h ^ z2
    mut v2 = z1 ^ z2h
    mut v3 = z1h
    // The product is 255 bits; GCM numbers bits from the other end,
    // which moves it up one.
    v3 = (v3 << 1) | (v2 >> 63)
    v2 = (v2 << 1) | (v1 >> 63)
    v1 = (v1 << 1) | (v0 >> 63)
    v0 = v0 << 1
    // Reduction modulo x^128 + x^7 + x^2 + x + 1, a word at a time.
    v2 = v2 ^ v0 ^ (v0 >> 1) ^ (v0 >> 2) ^ (v0 >> 7)
    v1 = v1 ^ (v0 << 63) ^ (v0 << 62) ^ (v0 << 57)
    v3 = v3 ^ v1 ^ (v1 >> 1) ^ (v1 >> 2) ^ (v1 >> 7)
    v2 = v2 ^ (v1 << 63) ^ (v1 << 62) ^ (v1 << 57)
    y[0] = v2
    y[1] = v3
}

// Folds data into the GHASH state, the last block padded with zeros.
fn (c: Cipher) absorb(y: inout [2]u64, data: string) {
    let n = data.len()
    mut at: size = 0
    while n - at >= 16 {
        let b = data[at..at + 16]
        c.mix(&y, word(b, 0), word(b, 8))
        at += 16
    }
    if at < n {
        mut b1: u64 = 0
        mut b0: u64 = 0
        for i in 0..n - at {
            if i < 8 {
                b1 = b1 | (u64(data[at + i]) << u64(56 - 8 * i))
            } else {
                b0 = b0 | (u64(data[at + i]) << u64(120 - 8 * i))
            }
        }
        c.mix(&y, b1, b0)
    }
}

// The tag: GHASH over the associated data, the ciphertext and their
// lengths in bits, XORed with the encryption of the first counter
// block, `mask`.
fn (c: Cipher) tag(mask: string, ciphertext: string, aad: string) -> string {
    mut y: [2]u64 = [0, 0]
    c.absorb(&y, aad)
    c.absorb(&y, ciphertext)
    c.mix(&y, u64(aad.len()) << 3, u64(ciphertext.len()) << 3)
    let t1 = y[1] ^ word(mask, 0)
    let t0 = y[0] ^ word(mask, 8)
    mut out = strbuf()
    for i in 0..u64(8) { out.push_byte(u8.truncate(t1 >> (56 - 8 * i))) }
    for i in 0..u64(8) { out.push_byte(u8.truncate(t0 >> (56 - 8 * i))) }
    return out.into_string()
}

// The first counter block, J0 of SP 800-38D §7.1, as two big-endian
// words, the high one first. For a 12-byte nonce it is the nonce and
// the count 1; for any other length it is GHASH of the nonce and its
// length. Its encryption masks the tag, and the data is encrypted from
// the block after it.
fn (c: Cipher) first_block(nonce: string) -> (u64, u64) {
    if nonce.len() == nonce_size {
        let low = (u64(nonce[8]) << 56) | (u64(nonce[9]) << 48) | (u64(nonce[10]) << 40) | (u64(nonce[11]) << 32)
        return (word(nonce, 0), low | 1)
    }
    mut y: [2]u64 = [0, 0]
    c.absorb(&y, nonce)
    c.mix(&y, 0, u64(nonce.len()) << 3)
    return (y[1], y[0])
}

fn block_bytes(high: u64, low: u64) -> string {
    mut out = strbuf()
    for i in 0..u64(8) { out.push_byte(u8.truncate(high >> (56 - 8 * i))) }
    for i in 0..u64(8) { out.push_byte(u8.truncate(low >> (56 - 8 * i))) }
    return out.into_string()
}

// CTR as GCM counts: only the last 32 bits of the counter block go up,
// and they wrap to zero without a carry into the rest. aes.ctr counts
// with all 128 bits, which is the same thing up to that wrap, so the
// data is cut there. A message is under 2^32 blocks: it wraps once at
// most, and only when the nonce is not 12 bytes, since the count of a
// 12-byte nonce starts at 1.
fn (c: Cipher) ctr32(high: u64, low: u64, data: string) -> Result[string, aead.Error] {
    let before = 16 * ((1 << 32) - (low & 0xFFFF_FFFF))
    if u64(data.len()) <= before { return convert(c.block.ctr(block_bytes(high, low), data)) }
    let cut = size(before)
    let head = convert(c.block.ctr(block_bytes(high, low), data[..cut]))?
    let tail = convert(c.block.ctr(block_bytes(high, low & 0xFFFF_FFFF_0000_0000), data[cut..]))?
    return Ok(head + tail)
}

/// Encrypts plaintext under a nonce, of 12 bytes unless a format says
/// otherwise, and returns the ciphertext followed by the 16-byte tag,
/// which authenticates both the plaintext and aad. The nonce must
/// never be used for another message under the same key: see the
/// overview for what a repeated nonce costs.
pub fn (c: Cipher) seal(nonce: string, plaintext: string, aad: string) -> Result[string, aead.Error] {
    if nonce.len() == 0 { return Err(aead.Error.NonceLength(got: 0)) }
    if u64(plaintext.len()) > max_plaintext { return Err(aead.Error.TooLong) }
    // One pass of CTR from the first counter block gives the mask of
    // the tag and then the ciphertext.
    let (high, low) = c.first_block(nonce)
    let stream = c.ctr32(high, low, zero_block + plaintext)?
    let ciphertext = stream[16..]
    return Ok(ciphertext + c.tag(stream[..16], ciphertext, aad))
}

/// The plaintext of what `seal` returned, given the same nonce and
/// aad. Anything that is not as it was when the message was sealed is
/// the error `Authentication`, and no plaintext is returned.
pub fn (c: Cipher) open(nonce: string, sealed: string, aad: string) -> Result[string, aead.Error] {
    if nonce.len() == 0 { return Err(aead.Error.NonceLength(got: 0)) }
    if sealed.len() < overhead { return Err(aead.Error.TooShort(got: sealed.len())) }
    let n = sealed.len() - overhead
    if u64(n) > max_plaintext { return Err(aead.Error.TooLong) }
    let ciphertext = sealed[..n]
    // The tag is checked first, over the ciphertext: nothing is
    // decrypted unless the message is authentic.
    let (high, low) = c.first_block(nonce)
    let mask = c.ctr32(high, low, zero_block)?
    if !hmac.equal(c.tag(mask, ciphertext, aad), sealed[n..]) { return Err(aead.Error.Authentication) }
    let next = (low & 0xFFFF_FFFF_0000_0000) | u64(u32.wrapping_add(u32.truncate(low), 1))
    return c.ctr32(high, next, ciphertext)
}

/// `seal` under a key of 16, 24 or 32 bytes, for a single message; for
/// more than one under a key, `new` saves the key schedule.
pub fn seal(key: string, nonce: string, plaintext: string, aad: string) -> Result[string, aead.Error] {
    let c = new(key)?
    return c.seal(nonce, plaintext, aad)
}

/// `open` under a key of 16, 24 or 32 bytes, for a single message.
pub fn open(key: string, nonce: string, sealed: string, aad: string) -> Result[string, aead.Error] {
    let c = new(key)?
    return c.open(nonce, sealed, aad)
}

// The values of the common shape are one cipher each: a key of one
// size and the 12-byte nonce.
fn seal_exact(want: size, key: string, nonce: string, plaintext: string, aad: string) -> Result[string, aead.Error] {
    if key.len() != want { return Err(aead.Error.KeyLength(got: key.len())) }
    if nonce.len() != nonce_size { return Err(aead.Error.NonceLength(got: nonce.len())) }
    return seal(key, nonce, plaintext, aad)
}

fn open_exact(want: size, key: string, nonce: string, sealed: string, aad: string) -> Result[string, aead.Error] {
    if key.len() != want { return Err(aead.Error.KeyLength(got: key.len())) }
    if nonce.len() != nonce_size { return Err(aead.Error.NonceLength(got: nonce.len())) }
    return open(key, nonce, sealed, aad)
}

fn seal256(key: string, nonce: string, plaintext: string, aad: string) -> Result[string, aead.Error] {
    return seal_exact(32, key, nonce, plaintext, aad)
}

fn open256(key: string, nonce: string, sealed: string, aad: string) -> Result[string, aead.Error] {
    return open_exact(32, key, nonce, sealed, aad)
}

fn seal128(key: string, nonce: string, plaintext: string, aad: string) -> Result[string, aead.Error] {
    return seal_exact(16, key, nonce, plaintext, aad)
}

fn open128(key: string, nonce: string, sealed: string, aad: string) -> Result[string, aead.Error] {
    return open_exact(16, key, nonce, sealed, aad)
}

/// AES-256-GCM in the common shape of the `aead` package: a 32-byte
/// key and a 12-byte nonce, and no others.
pub fn algorithm() -> aead.Aead {
    return aead.new("AES-256-GCM", 32, nonce_size, overhead, seal256, open256)
}

/// AES-128-GCM in the common shape of the `aead` package: a 16-byte
/// key and a 12-byte nonce, and no others.
pub fn algorithm128() -> aead.Aead {
    return aead.new("AES-128-GCM", 16, nonce_size, overhead, seal128, open128)
}
