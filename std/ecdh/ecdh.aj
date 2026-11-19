// Elliptic-curve Diffie-Hellman on the NIST curves P-256, P-384 and
// P-521, through the system's libcrypto: two parties each make a key,
// exchange public keys and compute the same secret.
//
//   let key = ecdh.generate(ecdh.Curve.P256)?
//   let mine = key.public_key()?                    // 65 bytes to send
//   let shared = key.shared(theirs)?                // 32 bytes
//
// Choose it when the protocol does: TLS, JOSE's ECDH-ES, a peer in a
// browser or a hardware token. For a protocol of your own, `x25519` is
// the key agreement to use: it needs no library, any 32 bytes are a
// key and there is nothing to validate.
//
// A public key travels as a point in the forms of SEC 1: uncompressed,
// 0x04 then x and y (65, 97 or 133 bytes), which is what `public_key`
// gives and every protocol takes, or compressed, 0x02 or 0x03 then x.
// `shared` takes the peer's point in either form and refuses, with the
// library's reason, one that is not on the curve: a point elsewhere is
// how an attacker extracts a private key bit by bit.
//
// The shared secret is the x coordinate of the shared point, at the
// size of the curve: 32, 48 or 66 bytes. It is not a key: pass it
// through `hkdf`, with both public keys in the info. Nothing here
// authenticates the peer.
//
// Keys read and write as `ecdsa`'s do: PKCS #8 and SEC 1 for a private
// key, DER or PEM, and its scalar. A key is a key of its curve, good
// for either package, but one key should not do both jobs.
//
// A PrivateKey owns a key of the library and frees it when it is
// dropped. Errors are `pkey.Error` and carry the library's own reason.
// The arithmetic, its timing and the wiping of its memory are
// OpenSSL's.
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

/// The size in bytes of a coordinate, of a scalar and of a shared
/// secret: 32, 48 or 66.
pub fn (c: Curve) size() -> size {
    return c.of().size()
}

/// A private key for key agreement.
pub struct PrivateKey {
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

/// The private key of a scalar, as big-endian bytes of the curve's
/// size. Zero and numbers not below the order of the curve are
/// refused.
pub fn private_from_scalar(curve: Curve, scalar: string) -> Result[PrivateKey, pkey.Error] {
    return Ok(PrivateKey{ key: pkey.private_from_scalar(curve.of(), scalar)?, on: curve })
}

/// The curve the key is on.
pub fn (k: PrivateKey) curve() -> Curve {
    return k.on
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

/// The private key as PEM: a "PRIVATE KEY" block, or an "ENCRYPTED
/// PRIVATE KEY" block under the passphrase when it is not empty.
pub fn (k: PrivateKey) pem(passphrase: string) -> Result[string, pkey.Error] {
    return k.key.private_pem(passphrase)
}

/// The public key to send to the peer: the point in the uncompressed
/// form of SEC 1, 0x04 then x and y.
pub fn (k: PrivateKey) public_key() -> Result[string, pkey.Error] {
    return k.key.point()
}

/// The public key in the compressed form of SEC 1: 0x02 or 0x03, then
/// x.
pub fn (k: PrivateKey) public_key_compressed() -> Result[string, pkey.Error] {
    let p = k.key.point()?
    return Ok(pkey.compress(p) or return Err(pkey.Error.Encoding(what: "an uncompressed point", detail: "")))
}

/// The public key as DER, a SubjectPublicKeyInfo, for the protocols
/// and tools that carry one.
pub fn (k: PrivateKey) public_der() -> Result[string, pkey.Error] {
    return k.key.public_der()
}

/// The point of a public key in SubjectPublicKeyInfo DER, in the
/// uncompressed form, and its curve: what `shared` takes, from what
/// `openssl pkey -pubout` writes.
pub fn point_from_der(der: string) -> Result[(Curve, string), pkey.Error] {
    let key = pkey.public_from_der(der)?
    let on = curve_of(key.curve()?)
    return Ok((on, key.point()?))
}

/// The secret shared with the holder of the peer's public key, a point
/// of the same curve in either form of SEC 1: the x coordinate of the
/// shared point, at the size of the curve. A point that is not on the
/// curve is an error.
pub fn (k: PrivateKey) shared(peer_public: string) -> Result[string, pkey.Error] {
    let peer = pkey.public_from_point(k.on.of(), peer_public)?
    return k.key.derive(peer)
}
