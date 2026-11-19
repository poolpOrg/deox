// ECDSA signatures on the NIST curves P-256, P-384 and P-521, through
// the system's libcrypto.
//
//   let key = ecdsa.generate(ecdsa.Curve.P256)?
//   let sig = key.sign("sha256", msg)?
//   if key.public_key()?.verify("sha256", msg, sig)? { ... }
//
// Choose ECDSA when something else already did: certificates, TLS,
// JOSE's ES256, WebAuthn, a hardware token. For signatures of your own
// design `ed25519` is the one to use: it is deterministic, it has one
// encoding and no hash to pick.
//
// A signature is two numbers, r and s, and the world carries them two
// ways. X.509, TLS and most libraries use the DER of a SEQUENCE of two
// INTEGERs, which is 70 to 72 bytes on P-256 and varies; JOSE,
// WebCrypto and COSE use the two numbers at fixed width, 64 bytes on
// P-256 (also called P1363 or "raw"). `sign` and `verify` speak DER,
// `sign_raw` and `verify_raw` the fixed width, and `signature_to_raw`
// and `signature_to_der` convert. A verifier takes exactly one
// encoding of a signature: DER that is not the shortest form, with
// bytes after it or with a negative number is refused, and so is a
// fixed-width signature of another length.
//
// The hash is named as the library names it, "sha256", "sha384",
// "sha512", and it is the caller's to pair with the curve: P-256 with
// SHA-256, P-384 with SHA-384 and P-521 with SHA-512 are what every
// protocol does. The functions take the message and hash it
// themselves. Signing draws a random nonce from the library's
// generator: two signatures of one message differ, and both verify.
// (s, and its negation modulo the order, both verify too: an ECDSA
// signature can be altered into another valid one for the same
// message, which matters to a protocol that identifies things by
// their signature.)
//
// Keys. A private key reads from PKCS #8 ("PRIVATE KEY"), encrypted
// PKCS #8 and SEC 1 ("EC PRIVATE KEY"), DER or PEM, and from its
// scalar, the "d" of a JWK; it writes as PKCS #8. A public key reads
// and writes as SubjectPublicKeyInfo ("PUBLIC KEY") and as a point in
// the forms of SEC 1, uncompressed (0x04, x, y: the "x" and "y" of a
// JWK) or compressed (0x02 or 0x03, x). A key on another curve, or
// one that spells out its curve's parameters instead of naming it, is
// the error `WrongKey`; the library checks that a point is on its
// curve.
//
// A PrivateKey and a PublicKey own a key of the library and free it
// when they are dropped. Errors are `pkey.Error` and carry the
// library's own reason. The arithmetic, its timing and the wiping of
// its memory are OpenSSL's.
import "pkey"

/// One of the NIST prime curves.
pub enum Curve {
    /// P-256, also secp256r1 and prime256v1: the one nearly everything
    /// uses.
    P256
    /// P-384, also secp384r1.
    P384
    /// P-521, also secp521r1.
    P521
}

fn (c: Curve) of() -> pkey.Curve {
    return match c {
        P256 => pkey.Curve.P256
        P384 => pkey.Curve.P384
        P521 => pkey.Curve.P521
    }
}

fn curve_of(c: pkey.Curve) -> Curve {
    return match c {
        P256 => Curve.P256
        P384 => Curve.P384
        P521 => Curve.P521
    }
}

/// The name of the curve: "P-256".
pub fn (c: Curve) name() -> string {
    return c.of().name()
}

/// The size in bytes of a coordinate, of a scalar and of each half of
/// a fixed-width signature: 32, 48 or 66.
pub fn (c: Curve) size() -> size {
    return c.of().size()
}

/// An ECDSA private key.
pub struct PrivateKey {
    key: pkey.Key
    on: Curve
}

/// An ECDSA public key.
pub struct PublicKey {
    key: pkey.Key
    on: Curve
}

/// A fresh private key on the curve.
pub fn generate(curve: Curve) -> Result[PrivateKey, pkey.Error] {
    return Ok(PrivateKey{ key: pkey.generate_on(curve.of())?, on: curve })
}

/// The PrivateKey of a key of the library, which must be a private
/// key on one of the three curves.
pub fn private_from_key(key: own pkey.Key) -> Result[PrivateKey, pkey.Error] {
    let on = curve_of(key.curve()?)
    if !key.is_private() { return Err(pkey.Error.WrongKey(want: "an EC private key", got: "a public key")) }
    return Ok(PrivateKey{ key: key, on: on })
}

/// The PublicKey of a key of the library, which must be on one of the
/// three curves.
pub fn public_from_key(key: own pkey.Key) -> Result[PublicKey, pkey.Error] {
    let on = curve_of(key.curve()?)
    if key.is_private() { return Ok(PublicKey{ key: key.public_key()?, on: on }) }
    return Ok(PublicKey{ key: key, on: on })
}

/// The key of the library under the PrivateKey, for the packages that
/// take one, such as `x509`.
pub fn (k: PrivateKey) pkey() -> pkey.Key {
    return k.key.clone()
}

/// The key of the library under the PublicKey.
pub fn (k: PublicKey) pkey() -> pkey.Key {
    return k.key.clone()
}

/// The curve the key is on.
pub fn (k: PrivateKey) curve() -> Curve {
    return k.on
}

/// The curve the key is on.
pub fn (k: PublicKey) curve() -> Curve {
    return k.on
}

/// The public key of the private key.
pub fn (k: PrivateKey) public_key() -> Result[PublicKey, pkey.Error] {
    return Ok(PublicKey{ key: k.key.public_key()?, on: k.on })
}

// ---------------------------------------------------------------------------
// Reading and writing keys

/// The private key of DER that is not encrypted: PKCS #8, or SEC 1
/// (the "EC PRIVATE KEY" form).
pub fn private_from_der(der: string) -> Result[PrivateKey, pkey.Error] {
    return private_from_key(pkey.private_from_der(der)?)
}

/// The private key of a PEM text: "PRIVATE KEY", "EC PRIVATE KEY", or
/// "ENCRYPTED PRIVATE KEY", which the passphrase opens. Pass "" for a
/// key that is not encrypted.
pub fn private_from_pem(text: string, passphrase: string) -> Result[PrivateKey, pkey.Error] {
    return private_from_key(pkey.private_from_pem(text, passphrase)?)
}

/// The private key of encrypted PKCS #8 in DER, opened with the
/// passphrase.
pub fn private_from_encrypted_der(der: string, passphrase: string) -> Result[PrivateKey, pkey.Error] {
    return private_from_key(pkey.private_from_encrypted_der(der, passphrase)?)
}

/// The private key of a scalar, as big-endian bytes of the curve's
/// size: the "d" of a JWK, decoded. Zero and numbers not below the
/// order of the curve are refused.
pub fn private_from_scalar(curve: Curve, scalar: string) -> Result[PrivateKey, pkey.Error] {
    return Ok(PrivateKey{ key: pkey.private_from_scalar(curve.of(), scalar)?, on: curve })
}

/// The scalar of the private key, as big-endian bytes of the curve's
/// size.
pub fn (k: PrivateKey) scalar() -> Result[string, pkey.Error] {
    return k.key.scalar()
}

/// The private key as DER: PKCS #8, not encrypted.
pub fn (k: PrivateKey) der() -> Result[string, pkey.Error] {
    return k.key.private_der()
}

/// The private key as PEM: a "PRIVATE KEY" block, not encrypted.
pub fn (k: PrivateKey) pem() -> Result[string, pkey.Error] {
    return k.key.private_pem("")
}

/// The private key as DER, encrypted under a passphrase: PKCS #8 with
/// PBES2 and AES-256-CBC.
pub fn (k: PrivateKey) encrypted_der(passphrase: string) -> Result[string, pkey.Error] {
    return k.key.private_encrypted_der(passphrase)
}

/// The private key as PEM, encrypted under a passphrase: an "ENCRYPTED
/// PRIVATE KEY" block.
pub fn (k: PrivateKey) encrypted_pem(passphrase: string) -> Result[string, pkey.Error] {
    if passphrase.len() == 0 { return Err(pkey.Error.Passphrase) }
    return k.key.private_pem(passphrase)
}

/// The public key of a SubjectPublicKeyInfo in DER.
pub fn public_from_der(der: string) -> Result[PublicKey, pkey.Error] {
    return public_from_key(pkey.public_from_der(der)?)
}

/// The public key of a PEM text: its first "PUBLIC KEY" block.
pub fn public_from_pem(text: string) -> Result[PublicKey, pkey.Error] {
    return public_from_key(pkey.public_from_pem(text)?)
}

/// The public key of a point of the curve in the forms of SEC 1:
/// uncompressed (0x04, x, y) or compressed (0x02 or 0x03, x). A point
/// that is not on the curve is refused.
pub fn public_from_point(curve: Curve, point: string) -> Result[PublicKey, pkey.Error] {
    return Ok(PublicKey{ key: pkey.public_from_point(curve.of(), point)?, on: curve })
}

/// The public key as a point in the uncompressed form of SEC 1: 0x04,
/// then x and y, each of the curve's size.
pub fn (k: PublicKey) point() -> Result[string, pkey.Error] {
    return k.key.point()
}

/// The public key as a point in the compressed form of SEC 1: 0x02 or
/// 0x03, then x.
pub fn (k: PublicKey) point_compressed() -> Result[string, pkey.Error] {
    let p = k.key.point()?
    return Ok(pkey.compress(p) or return Err(pkey.Error.Encoding(what: "an uncompressed point", detail: "")))
}

/// The public key as DER: SubjectPublicKeyInfo.
pub fn (k: PublicKey) der() -> Result[string, pkey.Error] {
    return k.key.public_der()
}

/// The public key as PEM: a "PUBLIC KEY" block.
pub fn (k: PublicKey) pem() -> Result[string, pkey.Error] {
    return k.key.public_pem()
}

// ---------------------------------------------------------------------------
// Signatures

/// The signature of msg, hashed with the named hash, as DER: the form
/// X.509 and TLS carry.
pub fn (k: PrivateKey) sign(hash: string, msg: string) -> Result[string, pkey.Error] {
    return k.key.sign(hash, msg, None)
}

/// The signature of msg at fixed width, r then s: the form JOSE and
/// WebCrypto carry, twice the size of the curve.
pub fn (k: PrivateKey) sign_raw(hash: string, msg: string) -> Result[string, pkey.Error] {
    let der = k.key.sign(hash, msg, None)?
    return Ok(pkey.signature_to_raw(k.on.of(), der) or return Err(pkey.Error.Library(what: "the library's signature is not DER", detail: "")))
}

/// Whether sig, in DER, is a signature of msg under the key. Ok(false)
/// for a signature that does not verify, whatever is wrong with it.
pub fn (k: PublicKey) verify(hash: string, msg: string, sig: string) -> Result[bool, pkey.Error] {
    // One encoding only: what does not survive a strict reading is not
    // shown to the library at all.
    match pkey.signature_to_raw(k.on.of(), sig) {
        Some(_) => return k.key.verify(hash, msg, sig, None)
        None    => {
            // Still an error for a hash the library does not know.
            discard k.key.verify(hash, "", "", None)?
            return Ok(false)
        }
    }
}

/// Whether sig, at fixed width, is a signature of msg under the key.
pub fn (k: PublicKey) verify_raw(hash: string, msg: string, sig: string) -> Result[bool, pkey.Error] {
    match pkey.signature_to_der(k.on.of(), sig) {
        Some(der) => return k.key.verify(hash, msg, der, None)
        None      => {
            discard k.key.verify(hash, "", "", None)?
            return Ok(false)
        }
    }
}

/// The fixed-width form of a signature in DER, or None when the bytes
/// are not the one DER encoding of two positive numbers that fit the
/// curve.
pub fn signature_to_raw(curve: Curve, sig: string) -> Option[string] {
    return pkey.signature_to_raw(curve.of(), sig)
}

/// The DER form of a fixed-width signature, or None when it is not
/// twice the size of the curve.
pub fn signature_to_der(curve: Curve, sig: string) -> Option[string] {
    return pkey.signature_to_der(curve.of(), sig)
}
