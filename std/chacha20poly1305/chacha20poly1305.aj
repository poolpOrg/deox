// ChaCha20-Poly1305 (RFC 8439) and XChaCha20-Poly1305: authenticated
// encryption with associated data under a 256-bit key.
//
// This is the package to encrypt with when nothing dictates another
// cipher. It keeps a message secret and detects any change to it, and
// it authenticates associated data, a header for instance, that is
// sent in the clear beside it. It is fast without special hardware and
// has no timing that depends on the key.
//
//   let sealed = chacha20poly1305.seal_x(key, nonce, plaintext, header)?   // 24-byte nonce
//   let plaintext = chacha20poly1305.open_x(key, nonce, sealed, header)?
//
//   let sealed = chacha20poly1305.seal(key, nonce, plaintext, header)?     // 12-byte nonce
//   let plaintext = chacha20poly1305.open(key, nonce, sealed, header)?
//
// `seal` returns the ciphertext followed by a 16-byte tag. `open`
// checks the tag before it decrypts anything, and returns either the
// plaintext or an error: when the key, the nonce, the ciphertext, the
// tag or the associated data is not what `seal` had, the error is
// `Authentication` and no plaintext is returned. The errors are those
// of the `aead` package, and `algorithm()` and `algorithm_x()` give the two
// ciphers as values of its common shape.
//
// The nonce is the one thing to get right. A nonce must never be used
// for two messages under the same key. If one is, whoever sees both
// ciphertexts learns the XOR of the two plaintexts, and can also
// recover the authentication key of that nonce and forge messages
// under it. The nonce is not secret and is usually sent with the
// message.
//
// - XChaCha20-Poly1305, `seal_x` and `open_x`, takes a 24-byte nonce.
//   That is long enough to draw at random for every message, from the
//   operating system's generator in `rand`, without a realistic chance
//   of drawing one twice. Use it when nonces are random, which is the
//   simple way to get them right.
// - ChaCha20-Poly1305 as RFC 8439 has it, `seal` and `open`, takes a
//   12-byte nonce, which is too short for that: after some 2^32
//   messages under one key a random nonce is likely to repeat. Use it
//   when a protocol asks for it or when the nonce is a counter that
//   cannot repeat, such as a record number.
//
// This package does not make nonces; they are parameters.
//
// One message is at most 2^38 - 64 bytes. The associated data is
// authenticated and not encrypted, and it is not part of the result:
// the receiver must already have it.
//
// Timing: ChaCha20 and Poly1305 are written without branches on or
// tables indexed by secret data (see `chacha20` and `poly1305`), and
// the tag is compared in time that does not depend on where it
// differs. The key and the plaintext are not wiped from memory.
import "aead"
import "chacha20"
import "hmac"
import "poly1305"

/// The size of a key in bytes.
pub let key_size: size = 32
/// The size of a nonce of ChaCha20-Poly1305 in bytes.
pub let nonce_size: size = 12
/// The size of a nonce of XChaCha20-Poly1305 in bytes.
pub let nonce_size_x: size = 24
/// How many bytes longer than the plaintext a sealed message is: the
/// size of the tag.
pub let overhead: size = 16

// The longest plaintext: the keystream from block 1 to the last one.
let max_plaintext: u64 = 64 * ((1 << 32) - 1)

let zeros = "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"

fn convert[T](r: own Result[T, chacha20.Error]) -> Result[T, aead.Error] {
    return match own r {
        Ok(v)  => Ok(v)
        Err(e) => match e {
            KeyLength(got)   => Err(aead.Error.KeyLength(got: got))
            NonceLength(got) => Err(aead.Error.NonceLength(got: got))
            CounterOverflow  => Err(aead.Error.TooLong)
        }
    }
}

fn le64(out: inout strbuf, v: u64) {
    for i in 0..u64(8) { out.push_byte(u8.truncate(v >> (8 * i))) }
}

// The tag of RFC 8439 §2.8: Poly1305, under the key that is the start
// of block 0 of the keystream, over the associated data and the
// ciphertext, each padded with zeros to a multiple of sixteen bytes,
// and their two lengths.
fn tag(c: inout chacha20.Cipher, ciphertext: string, aad: string) -> Result[string, aead.Error] {
    c.seek(0)
    let key = convert(c.keystream(poly1305.key_size))?
    var m = poly1305.new(key) or panic("the Poly1305 key is 32 bytes")
    m.update(aad)
    m.update(zeros[..(16 - aad.len() % 16) % 16])
    m.update(ciphertext)
    m.update(zeros[..(16 - ciphertext.len() % 16) % 16])
    var lengths = strbuf()
    le64(&lengths, u64(aad.len()))
    le64(&lengths, u64(ciphertext.len()))
    m.update(lengths.into_string())
    return Ok(m.sum())
}

fn seal_with(c: inout chacha20.Cipher, plaintext: string, aad: string) -> Result[string, aead.Error] {
    if u64(plaintext.len()) > max_plaintext { return Err(aead.Error.TooLong) }
    c.seek(1)
    let ciphertext = convert(c.xor(plaintext))?
    let t = tag(&c, ciphertext, aad)?
    return Ok(ciphertext + t)
}

fn open_with(c: inout chacha20.Cipher, sealed: string, aad: string) -> Result[string, aead.Error] {
    if sealed.len() < overhead { return Err(aead.Error.TooShort(got: sealed.len())) }
    let n = sealed.len() - overhead
    if u64(n) > max_plaintext { return Err(aead.Error.TooLong) }
    let ciphertext = sealed[..n]
    // The tag is checked first, over the ciphertext: nothing is
    // decrypted unless the message is authentic.
    let want = tag(&c, ciphertext, aad)?
    if !hmac.equal(want, sealed[n..]) { return Err(aead.Error.Authentication) }
    c.seek(1)
    return convert(c.xor(ciphertext))
}

/// Encrypts plaintext under a 32-byte key and a 12-byte nonce and
/// returns the ciphertext followed by the 16-byte tag, which
/// authenticates both the plaintext and aad. The nonce must never be
/// used for another message under the same key; it is too short to be
/// drawn at random for many messages, for which there is `seal_x`.
pub fn seal(key: string, nonce: string, plaintext: string, aad: string) -> Result[string, aead.Error] {
    var c = convert(chacha20.new(key, nonce, 1))?
    return seal_with(&c, plaintext, aad)
}

/// The plaintext of what `seal` returned, given the same key, nonce
/// and aad. Anything that is not as it was when the message was sealed
/// is the error `Authentication`, and no plaintext is returned.
pub fn open(key: string, nonce: string, sealed: string, aad: string) -> Result[string, aead.Error] {
    var c = convert(chacha20.new(key, nonce, 1))?
    return open_with(&c, sealed, aad)
}

/// `seal` for XChaCha20-Poly1305: a 32-byte key and a 24-byte nonce,
/// which may be drawn at random for every message.
pub fn seal_x(key: string, nonce: string, plaintext: string, aad: string) -> Result[string, aead.Error] {
    var c = convert(chacha20.new_x(key, nonce, 1))?
    return seal_with(&c, plaintext, aad)
}

/// `open` for XChaCha20-Poly1305: the plaintext of what `seal_x`
/// returned, or `Authentication`.
pub fn open_x(key: string, nonce: string, sealed: string, aad: string) -> Result[string, aead.Error] {
    var c = convert(chacha20.new_x(key, nonce, 1))?
    return open_with(&c, sealed, aad)
}

/// ChaCha20-Poly1305, with its 12-byte nonce, in the common shape of
/// the `aead` package.
pub fn algorithm() -> aead.Aead {
    return aead.new("ChaCha20-Poly1305", key_size, nonce_size, overhead, seal, open)
}

/// XChaCha20-Poly1305, with its 24-byte nonce, in the common shape of
/// the `aead` package.
pub fn algorithm_x() -> aead.Aead {
    return aead.new("XChaCha20-Poly1305", key_size, nonce_size_x, overhead, seal_x, open_x)
}
