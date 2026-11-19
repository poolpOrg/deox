// RSA signatures and encryption, through the system's libcrypto: PSS
// and PKCS #1 v1.5 signatures, OAEP encryption (RFC 8017).
//
//   let key = rsa.generate(3072)?
//   let sig = key.sign_pss("sha256", msg)?
//   if key.public_key()?.verify_pss("sha256", msg, sig)? { ... }
//
// Choose RSA when something else already did: a certificate authority,
// a JWT issuer, a peer that speaks nothing newer. For signatures of
// your own design `ed25519` is smaller, faster and has no parameters
// to get wrong, and for agreeing on a key `x25519` is. Where RSA it
// is, sign with PSS unless the protocol says PKCS #1 v1.5 (X.509 and
// TLS 1.2 mostly do, JOSE's RS256 does), and encrypt with OAEP.
//
// A hash is named as the library names it: "sha256", "sha384",
// "sha512", and for old protocols "sha1"; a name it does not know is
// the error `Hash`. The functions take the message, not its digest,
// and hash it themselves. PSS uses a salt as long as the digest and
// MGF1 over the same hash, and a verifier insists on exactly that; the
// `_with` forms take another salt length or MGF1 hash for the
// protocols that fix them. OAEP is over SHA-256 with an empty label
// unless `_with` says otherwise.
//
// What is left out on purpose: PKCS #1 v1.5 encryption. Decrypting it
// safely needs a caller that cannot tell a padding failure from a
// wrong key by any means, timing included, and the libcrypto this is
// written against (3.0) does not hide that by itself; a new protocol
// has no reason to use it. Signing a digest computed elsewhere, raw
// RSA without padding, and keys with more than two primes are not
// offered either.
//
// Keys. `generate` makes keys of 2048 bits and up and refuses smaller
// ones with the error `KeySize`; 3072 is the size to pick today. Keys
// read from elsewhere are taken as they are, small ones included: what
// to accept from others is the caller's policy. A private key reads
// from PKCS #8 ("PRIVATE KEY"), encrypted PKCS #8 ("ENCRYPTED PRIVATE
// KEY", with a passphrase) and PKCS #1 ("RSA PRIVATE KEY"), DER or
// PEM, and writes as PKCS #8, encrypted or not. A public key reads
// and writes as SubjectPublicKeyInfo ("PUBLIC KEY"), and reads from
// PKCS #1 ("RSA PUBLIC KEY") and from its two numbers, which is how
// a JWK carries one.
//
// A PrivateKey and a PublicKey own a key of the library and free it
// when they are dropped. Errors are `pkey.Error` and carry the
// library's own reason. The arithmetic, its timing and the wiping of
// its memory are OpenSSL's; the bytes of a key that pass through a
// string here are not wiped.
import "pem"
import "pkey"

/// An RSA private key.
pub struct PrivateKey {
    key: pkey.Key
}

/// An RSA public key.
pub struct PublicKey {
    key: pkey.Key
}

fn want_rsa(key: pkey.Key) -> Result[(), pkey.Error] {
    match key.kind()? {
        Rsa | RsaPss => return Ok(())
        other        => return Err(pkey.Error.WrongKey(want: "an RSA key", got: other.name()))
    }
}

/// A fresh key of the given size in bits, with the public exponent
/// 65537. `KeySize` below 2048 and above 16384; 3072 is a sound
/// choice, 4096 a slow one.
pub fn generate(bits: int) -> Result[PrivateKey, pkey.Error] {
    return Ok(PrivateKey{ key: pkey.generate_rsa(bits)? })
}

/// The PrivateKey of a key of the library, which must be an RSA
/// private key: how `x509` and the other packages hand one over.
pub fn private_from_key(key: own pkey.Key) -> Result[PrivateKey, pkey.Error] {
    want_rsa(key)?
    if !key.is_private() { return Err(pkey.Error.WrongKey(want: "an RSA private key", got: "a public key")) }
    return Ok(PrivateKey{ key: key })
}

/// The PublicKey of a key of the library, which must be an RSA key.
pub fn public_from_key(key: own pkey.Key) -> Result[PublicKey, pkey.Error] {
    want_rsa(key)?
    if key.is_private() { return Ok(PublicKey{ key: key.public_key()? }) }
    return Ok(PublicKey{ key: key })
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

/// The public key of the private key.
pub fn (k: PrivateKey) public_key() -> Result[PublicKey, pkey.Error] {
    return Ok(PublicKey{ key: k.key.public_key()? })
}

// ---------------------------------------------------------------------------
// Reading and writing keys

/// The private key of DER that is not encrypted: PKCS #8, or PKCS #1
/// (the "RSA PRIVATE KEY" form).
pub fn private_from_der(der: string) -> Result[PrivateKey, pkey.Error] {
    return private_from_key(pkey.private_from_der(der)?)
}

/// The private key of a PEM text: "PRIVATE KEY", "RSA PRIVATE KEY", or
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

// rsaEncryption with its NULL parameters around a PKCS #1 key.
fn spki_of(pkcs1: string) -> string {
    let alg = pkey.der(0x30, "\x06\x09\x2a\x86\x48\x86\xf7\x0d\x01\x01\x01\x05\x00")
    return pkey.der(0x30, alg + pkey.der(0x03, "\x00" + pkcs1))
}

/// The public key of PKCS #1 DER, the "RSA PUBLIC KEY" form: the
/// modulus and the exponent alone.
pub fn public_from_pkcs1_der(der: string) -> Result[PublicKey, pkey.Error] {
    return public_from_der(spki_of(der))
}

/// The public key of a PEM text: its first "PUBLIC KEY" block, or
/// "RSA PUBLIC KEY" block when it has none.
pub fn public_from_pem(text: string) -> Result[PublicKey, pkey.Error] {
    if let Some(der) = pem.find(text, "PUBLIC KEY")? { return public_from_der(der) }
    if let Some(der) = pem.find(text, "RSA PUBLIC KEY")? { return public_from_pkcs1_der(der) }
    return Err(pkey.Error.Encoding(what: "a PEM public key", detail: "no PUBLIC KEY block"))
}

// A positive INTEGER of big-endian bytes.
fn integer(bytes: string) -> string {
    var from: size = 0
    while from + 1 < bytes.len() && bytes[from] == 0 { from += 1 }
    let body = bytes[from..]
    if body.len() == 0 { return pkey.der(0x02, "\x00") }
    if body[0] & 0x80 != 0 { return pkey.der(0x02, "\x00" + body) }
    return pkey.der(0x02, body)
}

/// The public key of a modulus and a public exponent, each as
/// big-endian bytes: the "n" and "e" of a JWK, decoded.
pub fn public_from_components(modulus: string, exponent: string) -> Result[PublicKey, pkey.Error] {
    return public_from_pkcs1_der(pkey.der(0x30, integer(modulus) + integer(exponent)))
}

/// The public key as DER: SubjectPublicKeyInfo.
pub fn (k: PublicKey) der() -> Result[string, pkey.Error] {
    return k.key.public_der()
}

/// The public key as PEM: a "PUBLIC KEY" block.
pub fn (k: PublicKey) pem() -> Result[string, pkey.Error] {
    return k.key.public_pem()
}

// The modulus and the exponent, big-endian without leading zeros.
fn (k: PublicKey) components() -> Result[(string, string), pkey.Error] {
    let s = k.key.spki()?
    let bad = "an RSA public key"
    let seq = pkey.tlv(s.key, 0) or return Err(pkey.Error.Encoding(what: bad, detail: ""))
    let n = pkey.tlv(s.key, seq.start) or return Err(pkey.Error.Encoding(what: bad, detail: ""))
    let e = pkey.tlv(s.key, n.end) or return Err(pkey.Error.Encoding(what: bad, detail: ""))
    if seq.tag != 0x30 || n.tag != 0x02 || e.tag != 0x02 { return Err(pkey.Error.Encoding(what: bad, detail: "")) }
    var n_from = n.start
    while n_from + 1 < n.end && s.key[n_from] == 0 { n_from += 1 }
    var e_from = e.start
    while e_from + 1 < e.end && s.key[e_from] == 0 { e_from += 1 }
    return Ok((s.key[n_from..n.end].copy(), s.key[e_from..e.end].copy()))
}

/// The modulus n as big-endian bytes, without leading zeros.
pub fn (k: PublicKey) modulus() -> Result[string, pkey.Error] {
    let (n, _) = k.components()?
    return Ok(n)
}

/// The public exponent e as big-endian bytes: nearly always 01 00 01.
pub fn (k: PublicKey) exponent() -> Result[string, pkey.Error] {
    let (_, e) = k.components()?
    return Ok(e)
}

/// The size of the key in bits: the length of its modulus.
pub fn (k: PublicKey) bits() -> Result[int, pkey.Error] {
    let n = k.modulus()?
    var top = n[0]
    var bits = 8 * int(n.len())
    while bits > 0 && top & 0x80 == 0 {
        top = top << 1
        bits -= 1
    }
    return Ok(bits)
}

/// The size in bytes of a signature and of a ciphertext under the
/// key.
pub fn (k: PublicKey) size() -> Result[size, pkey.Error] {
    return Ok(k.modulus()?.len())
}

// ---------------------------------------------------------------------------
// Signatures

/// The PSS signature of msg (RSASSA-PSS, RFC 8017 §8.1) under the
/// named hash, with MGF1 over the same hash and a random salt as long
/// as the digest. Two signatures of one message differ.
pub fn (k: PrivateKey) sign_pss(hash: string, msg: string) -> Result[string, pkey.Error] {
    return k.key.sign(hash, msg, Some(pkey.Pss{ salt_length: -1, mgf1_hash: "" }))
}

/// sign_pss with a salt of salt_length bytes and MGF1 over another
/// hash ("" for the same): for a protocol that fixes them.
pub fn (k: PrivateKey) sign_pss_with(hash: string, msg: string, salt_length: int, mgf1_hash: string) -> Result[string, pkey.Error] {
    if salt_length < 0 { return Err(pkey.Error.Input(what: "a salt length below zero")) }
    return k.key.sign(hash, msg, Some(pkey.Pss{ salt_length: salt_length, mgf1_hash: mgf1_hash.copy() }))
}

/// Whether sig is a PSS signature of msg under the key, with the
/// parameters of `sign_pss`. Ok(false) for a signature that does not
/// verify, whatever is wrong with it.
pub fn (k: PublicKey) verify_pss(hash: string, msg: string, sig: string) -> Result[bool, pkey.Error] {
    return k.key.verify(hash, msg, sig, Some(pkey.Pss{ salt_length: -1, mgf1_hash: "" }))
}

/// verify_pss for the parameters of `sign_pss_with`. The salt must
/// have exactly the length given.
pub fn (k: PublicKey) verify_pss_with(hash: string, msg: string, sig: string, salt_length: int, mgf1_hash: string) -> Result[bool, pkey.Error] {
    if salt_length < 0 { return Err(pkey.Error.Input(what: "a salt length below zero")) }
    return k.key.verify(hash, msg, sig, Some(pkey.Pss{ salt_length: salt_length, mgf1_hash: mgf1_hash.copy() }))
}

/// The PKCS #1 v1.5 signature of msg (RSASSA-PKCS1-v1_5, RFC 8017
/// §8.2) under the named hash: what X.509 certificates and JOSE's
/// RS256 carry. The same key and message give the same signature.
pub fn (k: PrivateKey) sign_pkcs1(hash: string, msg: string) -> Result[string, pkey.Error] {
    return k.key.sign(hash, msg, None)
}

/// Whether sig is the PKCS #1 v1.5 signature of msg under the key.
pub fn (k: PublicKey) verify_pkcs1(hash: string, msg: string, sig: string) -> Result[bool, pkey.Error] {
    return k.key.verify(hash, msg, sig, None)
}

// ---------------------------------------------------------------------------
// Encryption

/// msg encrypted to the key with OAEP (RFC 8017 §7.1) over SHA-256
/// and an empty label. A message can be at most the size of the key
/// less 66 bytes, 190 for a key of 2048 bits: RSA encrypts keys, not
/// data. Two encryptions of one message differ.
pub fn (k: PublicKey) encrypt_oaep(msg: string) -> Result[string, pkey.Error] {
    return k.key.oaep_encrypt("sha256", "", "", msg)
}

/// encrypt_oaep under another hash, another MGF1 hash ("" for the
/// same) and a label, which the receiver must give as well.
pub fn (k: PublicKey) encrypt_oaep_with(hash: string, mgf1_hash: string, label: string, msg: string) -> Result[string, pkey.Error] {
    return k.key.oaep_encrypt(hash, mgf1_hash, label, msg)
}

/// The message of a ciphertext of `encrypt_oaep`. The error
/// `Decryption`, with no reason, when it does not decrypt.
pub fn (k: PrivateKey) decrypt_oaep(ciphertext: string) -> Result[string, pkey.Error] {
    return k.key.oaep_decrypt("sha256", "", "", ciphertext)
}

/// decrypt_oaep for the parameters of `encrypt_oaep_with`.
pub fn (k: PrivateKey) decrypt_oaep_with(hash: string, mgf1_hash: string, label: string, ciphertext: string) -> Result[string, pkey.Error] {
    return k.key.oaep_decrypt(hash, mgf1_hash, label, ciphertext)
}
