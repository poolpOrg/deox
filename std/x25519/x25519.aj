// X25519 (RFC 7748): Diffie-Hellman key agreement on curve25519. Two
// parties each make a secret and send the other its public key; both
// then compute the same 32 bytes, which nobody who only saw the public
// keys can.
//
//   let (secret, public) = x25519.generate()
//   let theirs = ...                                  // the peer's public key, 32 bytes
//   let shared = x25519.shared(secret, theirs)?
//   let key = hkdf.derive(sha256.hash, shared, salt, "my protocol v1", 32)?
//
// This is the key agreement to use unless a protocol names another;
// `ecdh` has the NIST curves for the protocols that do. A secret and a
// public key are 32 bytes each, any 32 bytes: there is nothing to
// validate, and `public_key` gives the public key of a secret that
// came from elsewhere.
//
// The shared secret is not a key. It is not uniformly random, and both
// sides usually need more than one key: pass it through `hkdf` with
// the two public keys or a transcript in the info. Nothing here
// authenticates the peer either: a public key that arrives unsigned
// may be an attacker's. `ed25519` signs.
//
// `shared` refuses a result of all zeros, which is what a peer gets by
// sending one of the few points of low order instead of a public key:
// the "shared" secret would then be the same whatever the secret, and
// RFC 7748 §6.1 tells a protocol to check. A public key of 2^255 - 19
// or more, and one with the top bit set, are taken as the RFC says:
// reduced, and with the bit ignored.
//
// What is promised about time: `public_key` and `shared` take the same
// time whatever the secret and the peer's key hold; the arithmetic is
// that of `curve25519`, which says how. Secrets are not wiped from
// memory, and side channels other than time are out of scope.
//
// Keys travel as raw bytes in most protocols. For files and for other
// tools, `private_der` and `public_der` (with `_pem` forms) write a
// secret as PKCS #8 and a public key as SubjectPublicKeyInfo (RFC
// 8410), which is what `openssl genpkey -algorithm X25519` writes and
// reads, and `private_from_der` and `public_from_der` read them.
import "curve25519"
import "pem"
import "rand"
import "subtle"

/// The size in bytes of a secret, of a public key and of a shared
/// secret.
pub let key_size: size = 32

/// What can be wrong with a key.
pub enum Error {
    /// A secret or a public key is not 32 bytes long; `got` is its
    /// length.
    KeyLength(got: size)
    /// The shared secret is all zeros: the peer's public key is a
    /// point of low order, not a key.
    LowOrder
    /// The bytes are not the encoding of an X25519 key that this
    /// package reads: PKCS #8 without attributes for a secret,
    /// SubjectPublicKeyInfo for a public key.
    Encoding
    /// The text is not PEM, or its block has another label than the
    /// key wanted.
    Pem(err: pem.Error)
}

/// The error as one line starting with "x25519: ".
pub fn (e: Error) message() -> string {
    return match e {
        KeyLength(got) => f"x25519: a key is {key_size} bytes, not {got}"
        LowOrder       => "x25519: the peer's public key is a point of low order"
        Encoding       => "x25519: not an X25519 key in PKCS #8 or SubjectPublicKeyInfo"
        Pem(err)       => f"x25519: {err.message()}"
    }
}

fn array(s: string) -> Result[[32]u8, Error] {
    if s.len() != key_size { return Err(Error.KeyLength(got: s.len())) }
    var out = [32]u8{}
    for i in 0..size(32) { out[i] = s[i] }
    return Ok(out)
}

fn text(b: [32]u8) -> string {
    var sb = strbuf()
    for i in 0..size(32) { sb.push_byte(b[i]) }
    return sb.into_string()
}

/// The public key of a 32-byte secret. Constant time.
pub fn public_key(secret: string) -> Result[string, Error] {
    return Ok(text(curve25519.x25519_base(array(secret)?)))
}

/// A fresh secret from `rand` and its public key, in that order.
pub fn generate() -> (string, string) {
    let secret = rand.bytes(key_size)
    var k = [32]u8{}
    for i in 0..size(32) { k[i] = secret[i] }
    return (secret, text(curve25519.x25519_base(k)))
}

/// The secret shared with the holder of peer_public: 32 bytes, the
/// same that the peer computes from its secret and our public key.
/// `LowOrder` when it would be all zeros. Constant time, the check
/// included.
pub fn shared(secret: string, peer_public: string) -> Result[string, Error] {
    let k = array(secret)?
    let u = array(peer_public)?
    let out = curve25519.x25519(k, u)
    let zeros = [32]u8{}
    if subtle.equal_bytes(out, zeros) { return Err(Error.LowOrder) }
    return Ok(text(out))
}

// RFC 8410: PrivateKeyInfo, version 0, the algorithm id-X25519
// (1.3.101.110) without parameters, and the key as an OCTET STRING in
// an OCTET STRING; SubjectPublicKeyInfo with the key as a BIT STRING.
let pkcs8_prefix = "\x30\x2e\x02\x01\x00\x30\x05\x06\x03\x2b\x65\x6e\x04\x22\x04\x20"
let spki_prefix = "\x30\x2a\x30\x05\x06\x03\x2b\x65\x6e\x03\x21\x00"

/// The secret as DER: PKCS #8, as RFC 8410 writes an X25519 key.
pub fn private_der(secret: string) -> Result[string, Error] {
    if secret.len() != key_size { return Err(Error.KeyLength(got: secret.len())) }
    return Ok(pkcs8_prefix + secret)
}

/// The public key as DER: SubjectPublicKeyInfo.
pub fn public_der(public: string) -> Result[string, Error] {
    if public.len() != key_size { return Err(Error.KeyLength(got: public.len())) }
    return Ok(spki_prefix + public)
}

/// The secret of a PKCS #8 encoding. Only the plain form is read: 48
/// bytes, version 0, no attributes and no public key attached.
pub fn private_from_der(der: string) -> Result[string, Error] {
    if der.len() != pkcs8_prefix.len() + key_size || der[0..pkcs8_prefix.len()] != pkcs8_prefix {
        return Err(Error.Encoding)
    }
    return Ok(der[pkcs8_prefix.len()..].copy())
}

/// The public key of a SubjectPublicKeyInfo encoding.
pub fn public_from_der(der: string) -> Result[string, Error] {
    if der.len() != spki_prefix.len() + key_size || der[0..spki_prefix.len()] != spki_prefix {
        return Err(Error.Encoding)
    }
    return Ok(der[spki_prefix.len()..].copy())
}

/// The secret as PEM: a "PRIVATE KEY" block of `private_der`.
pub fn private_pem(secret: string) -> Result[string, Error] {
    return Ok(pem.encode("PRIVATE KEY", private_der(secret)?)?)
}

/// The public key as PEM: a "PUBLIC KEY" block of `public_der`.
pub fn public_pem(public: string) -> Result[string, Error] {
    return Ok(pem.encode("PUBLIC KEY", public_der(public)?)?)
}

/// The secret of the first "PRIVATE KEY" block of a PEM text.
pub fn private_from_pem(text: string) -> Result[string, Error] {
    let der = pem.find(text, "PRIVATE KEY")? or return Err(Error.Encoding)
    return private_from_der(der)
}

/// The public key of the first "PUBLIC KEY" block of a PEM text.
pub fn public_from_pem(text: string) -> Result[string, Error] {
    let der = pem.find(text, "PUBLIC KEY")? or return Err(Error.Encoding)
    return public_from_der(der)
}
