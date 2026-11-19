// Ed25519 (RFC 8032): signatures on curve25519. A signer holds a
// 32-byte seed; anyone with the 32-byte public key can check that a
// message was signed by the holder of the seed, and nobody without the
// seed can make a signature that checks.
//
//   let (seed, public) = ed25519.generate()
//   let sig = ed25519.sign(seed, msg)?                 // 64 bytes
//   if ed25519.verify(public, msg, sig) { ... }
//
// This is the signature to use unless a protocol names another; `rsa`
// and `ecdsa` are there for the protocols and the certificates that
// do. Signing is deterministic: the same seed and message give the
// same signature, and no random number is drawn, so a weak generator
// cannot leak the key at signing time.
//
// Keys. The seed is the private key, 32 bytes from `rand`, and
// `generate` makes one. Many libraries pass around 64 bytes instead,
// the seed followed by the public key: `private_key` makes that form
// and every function here that takes a private key takes either. When
// it is given 64 bytes it checks that the second half is the public
// key of the first and refuses the key otherwise (`Mismatch`): signing
// with a public half that is not the seed's gives the seed away. To
// sign many messages, make a `Signer` once with `signer`; it holds the
// expanded key, and its `sign` cannot fail.
//
// Which signatures verify. Verifiers of Ed25519 disagree on edge
// cases, and systems that need every party to agree on what is signed
// have forked over it, so this is exact. `verify` implements RFC 8032
// §5.1.7 with its strict options, and one check more:
//
// - the signature is 64 bytes and the public key 32;
// - S is below the group order L: a signature with S + L in place of
//   S is refused, so a signature cannot be altered into another valid
//   one (no malleability);
// - the public key A and the point R are canonical encodings of points
//   of the curve: y below 2^255 - 19, and not x = 0 with the sign bit
//   set;
// - neither A nor R is one of the eight points of small order: under
//   such an A some signature verifies for every message, and such an
//   R is never made by a signer;
// - the equation is the one without the cofactor, [S]B = R + [k]A,
//   checked by computing [S]B - [k]A and comparing its encoding with
//   the bytes of R.
//
// These are the strict options of RFC 8032, and on the twelve cases
// of ed25519-speccheck ("Taming the many EdDSAs", Chalkias, Garillot
// and Nikolaenko) they give the verdicts of libsodium and of dalek's
// `verify_strict`: only case 3 verifies. OpenSSL, Go and BoringSSL
// are laxer: they take keys and points of small order (cases 0 to 2)
// and one non-canonical key (case 11), so a signature they accept may
// be refused here, though never one an honest signer made. It is not
// ZIP-215 either, which takes non-canonical encodings and uses the
// equation with the cofactor: a signature built by hand on points of
// mixed order can verify under one rule and not the other (case 4).
// Batch verification is not offered, because a batch checks the
// equation with the cofactor and would disagree with `verify`.
//
// Variants. `sign_ctx` and `verify_ctx` are Ed25519ctx, which binds a
// signature to a context string of 1 to 255 bytes so that a key used
// by two protocols cannot have a signature moved between them.
// `sign_ph` and `verify_ph` are Ed25519ph, which signs the SHA-512 of
// the message, for a message too large to hold twice; its context may
// be empty. The three variants do not verify each other's signatures.
//
// What is promised about time: making a key and signing take the same
// time whatever the seed and the message hold; the scalar
// multiplication reads all of its table for every digit, as
// `curve25519` describes. Verifying works on public values and takes
// time that depends on them. Seeds and expanded keys are not wiped
// from memory, and side channels other than time are out of scope.
//
// For files and for other tools, `private_der` and `public_der` (with
// `_pem` forms) write a seed as PKCS #8 and a public key as
// SubjectPublicKeyInfo (RFC 8410), which is what `openssl genpkey
// -algorithm ed25519` writes and reads, and `private_from_der` and
// `public_from_der` read them.
import "curve25519"
import "pem"
import "rand"
import "sha512"

/// The size in bytes of a seed, the private key.
pub let seed_size: size = 32
/// The size in bytes of a public key.
pub let public_key_size: size = 32
/// The size in bytes of the long form of a private key: the seed
/// followed by the public key.
pub let private_key_size: size = 64
/// The size in bytes of a signature.
pub let signature_size: size = 64

/// What can be wrong with a key or a context.
pub enum Error {
    /// A private key is neither a 32-byte seed nor 64 bytes, or a
    /// public key is not 32 bytes; `got` is its length.
    KeyLength(got: size)
    /// The second half of a 64-byte private key is not the public key
    /// of its first half.
    Mismatch
    /// A context is longer than 255 bytes, or empty where Ed25519ctx
    /// wants one; `got` is its length.
    ContextLength(got: size)
    /// The bytes are not the encoding of an Ed25519 key that this
    /// package reads: PKCS #8 without attributes for a private key,
    /// SubjectPublicKeyInfo for a public key.
    Encoding
    /// The text is not PEM.
    Pem(err: pem.Error)
}

/// The error as one line starting with "ed25519: ".
pub fn (e: Error) message() -> string {
    return match e {
        KeyLength(got)     => f"ed25519: a key of {got} bytes is neither a seed of 32, a private key of 64 nor a public key of 32"
        Mismatch           => "ed25519: the public half of the private key is not the public key of its seed"
        ContextLength(got) => f"ed25519: a context of {got} bytes is not one of 1 to 255"
        Encoding           => "ed25519: not an Ed25519 key in PKCS #8 or SubjectPublicKeyInfo"
        Pem(err)           => f"ed25519: {err.message()}"
    }
}

fn text32(b: [32]u8) -> string {
    var sb = strbuf()
    for i in 0..size(32) { sb.push_byte(b[i]) }
    return sb.into_string()
}

fn array32(s: string) -> [32]u8 {
    var out = [32]u8{}
    for i in 0..size(32) { out[i] = s[i] }
    return out
}

/// A private key expanded for signing: the secret scalar, the prefix
/// that makes the nonces and the public key. Making one costs a scalar
/// multiplication, which every `sign` on it then saves.
pub struct Signer {
    a: curve25519.Scalar
    prefix: [32]u8
    public: [32]u8
}

// RFC 8032 §5.1.5: the SHA-512 of the seed gives the scalar, clamped,
// and the prefix.
fn expand(seed: string) -> Signer {
    var h = [64]u8{}
    var hasher = sha512.new()
    hasher.update(seed)
    hasher.sum_into(&h)
    var wide = [64]u8{}
    var prefix = [32]u8{}
    for i in 0..size(32) {
        wide[i] = h[i]
        prefix[i] = h[32 + i]
    }
    wide[0] = wide[0] & 248
    wide[31] = (wide[31] & 127) | 64
    // The base point has order L, so the clamped scalar may be reduced.
    let a = curve25519.scalar_reduce(wide)
    return Signer{ a: a, prefix: prefix, public: curve25519.base_mul(a).encode() }
}

/// The Signer of a private key: a 32-byte seed, or the 64 bytes of a
/// seed and its public key, which are checked against each other.
pub fn signer(private: string) -> Result[Signer, Error] {
    if private.len() != seed_size && private.len() != private_key_size {
        return Err(Error.KeyLength(got: private.len()))
    }
    let s = expand(private[0..seed_size])
    if private.len() == private_key_size && private[seed_size..] != text32(s.public) { return Err(Error.Mismatch) }
    return Ok(s)
}

/// The public key of the Signer's private key.
pub fn (s: Signer) public_key() -> string {
    return text32(s.public)
}

/// A fresh seed from `rand` and its public key, in that order.
pub fn generate() -> (string, string) {
    let seed = rand.bytes(seed_size)
    let public = text32(expand(seed).public)
    return (seed, public)
}

/// The public key of a private key, seed or long form. Constant time.
pub fn public_key(private: string) -> Result[string, Error] {
    return Ok(signer(private)?.public_key())
}

/// The long form of a private key: the seed followed by its public
/// key, 64 bytes, as libsodium, Go and NaCl hold one.
pub fn private_key(seed: string) -> Result[string, Error] {
    if seed.len() != seed_size { return Err(Error.KeyLength(got: seed.len())) }
    return Ok(seed + text32(expand(seed).public))
}

/// The seed of a private key in either form.
pub fn seed(private: string) -> Result[string, Error] {
    discard signer(private)?
    return Ok(private[0..seed_size].copy())
}

// dom2 of RFC 8032 §5.1: nothing for plain Ed25519, and for the two
// variants a fixed string, the variant and the context.
fn dom2(h: inout sha512.Hasher, variant: int, context: string) {
    if variant < 0 { return }
    h.update("SigEd25519 no Ed25519 collisions")
    var tag = strbuf()
    tag.push_byte(u8.truncate(variant))
    tag.push_byte(u8.truncate(context.len()))
    h.update(tag.into_string())
    h.update(context)
}

fn (s: Signer) sign_variant(variant: int, context: string, msg: string) -> string {
    // r = H(dom2 || prefix || M), R = rB.
    var digest = [64]u8{}
    var h = sha512.new()
    dom2(&h, variant, context)
    h.update(text32(s.prefix))
    h.update(msg)
    h.sum_into(&digest)
    let r = curve25519.scalar_reduce(digest)
    let big_r = text32(curve25519.base_mul(r).encode())
    // k = H(dom2 || R || A || M), S = r + ka.
    h = sha512.new()
    dom2(&h, variant, context)
    h.update(big_r)
    h.update(text32(s.public))
    h.update(msg)
    h.sum_into(&digest)
    let k = curve25519.scalar_reduce(digest)
    return big_r + text32(curve25519.scalar_mul_add(k, s.a, r).bytes())
}

/// The signature of msg: 64 bytes, the same for the same key and
/// message. Constant time in the key and the message.
pub fn (s: Signer) sign(msg: string) -> string {
    return s.sign_variant(-1, "", msg)
}

/// The signature of msg under a private key, seed or long form.
/// Constant time in the key and the message.
pub fn sign(private: string, msg: string) -> Result[string, Error] {
    return Ok(signer(private)?.sign(msg))
}

fn verify_variant(public: string, variant: int, context: string, msg: string, sig: string) -> bool {
    if public.len() != public_key_size || sig.len() != signature_size { return false }
    let a = curve25519.decode(array32(public)) or return false
    if a.is_small_order() { return false }
    let given_r = curve25519.decode(array32(sig[0..32])) or return false
    if given_r.is_small_order() { return false }
    let s = curve25519.scalar_canonical(array32(sig[32..64])) or return false
    var digest = [64]u8{}
    var h = sha512.new()
    dom2(&h, variant, context)
    h.update(sig[0..32])
    h.update(public)
    h.update(msg)
    h.sum_into(&digest)
    let k = curve25519.scalar_reduce(digest)
    // [S]B - [k]A, which is R for a signature that holds.
    let r = curve25519.double_base_mul(k, a.negate(), s).encode()
    for i in 0..size(32) {
        if r[i] != sig[i] { return false }
    }
    return true
}

/// Whether sig is the signature of msg under the public key, by the
/// rules the package overview states: RFC 8032 without the cofactor,
/// with canonical S, canonical encodings and no point of small order. Anything malformed is simply not a signature: false.
pub fn verify(public: string, msg: string, sig: string) -> bool {
    return verify_variant(public, -1, "", msg, sig)
}

/// Ed25519ctx: the signature of msg bound to a context of 1 to 255
/// bytes, which names the protocol or the purpose. Only `verify_ctx`
/// with the same context accepts it.
pub fn sign_ctx(private: string, msg: string, context: string) -> Result[string, Error] {
    if context.len() == 0 || context.len() > 255 { return Err(Error.ContextLength(got: context.len())) }
    return Ok(signer(private)?.sign_variant(0, context, msg))
}

/// Whether sig is the Ed25519ctx signature of msg under the public
/// key and the context.
pub fn verify_ctx(public: string, msg: string, sig: string, context: string) -> bool {
    if context.len() == 0 || context.len() > 255 { return false }
    return verify_variant(public, 0, context, msg, sig)
}

/// Ed25519ph: the signature of the SHA-512 of msg, with a context of
/// 0 to 255 bytes. Only `verify_ph` with the same context accepts it.
pub fn sign_ph(private: string, msg: string, context: string) -> Result[string, Error] {
    if context.len() > 255 { return Err(Error.ContextLength(got: context.len())) }
    return Ok(signer(private)?.sign_variant(1, context, sha512.sum(msg)))
}

/// Whether sig is the Ed25519ph signature of msg under the public key
/// and the context.
pub fn verify_ph(public: string, msg: string, sig: string, context: string) -> bool {
    if context.len() > 255 { return false }
    return verify_variant(public, 1, context, sha512.sum(msg), sig)
}

// RFC 8410: PrivateKeyInfo, version 0, the algorithm id-Ed25519
// (1.3.101.112) without parameters, and the seed as an OCTET STRING in
// an OCTET STRING; SubjectPublicKeyInfo with the key as a BIT STRING.
let pkcs8_prefix = "\x30\x2e\x02\x01\x00\x30\x05\x06\x03\x2b\x65\x70\x04\x22\x04\x20"
let spki_prefix = "\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00"

/// The private key, seed or long form, as DER: PKCS #8, as RFC 8410
/// writes an Ed25519 key. Only the seed is written.
pub fn private_der(private: string) -> Result[string, Error] {
    return Ok(pkcs8_prefix + seed(private)?)
}

/// The public key as DER: SubjectPublicKeyInfo.
pub fn public_der(public: string) -> Result[string, Error] {
    if public.len() != public_key_size { return Err(Error.KeyLength(got: public.len())) }
    return Ok(spki_prefix + public)
}

/// The seed of a PKCS #8 encoding. Only the plain form is read: 48
/// bytes, version 0, no attributes and no public key attached.
pub fn private_from_der(der: string) -> Result[string, Error] {
    if der.len() != pkcs8_prefix.len() + seed_size || der[0..pkcs8_prefix.len()] != pkcs8_prefix {
        return Err(Error.Encoding)
    }
    return Ok(der[pkcs8_prefix.len()..].copy())
}

/// The public key of a SubjectPublicKeyInfo encoding. The key is not
/// checked to be a point: `verify` does that.
pub fn public_from_der(der: string) -> Result[string, Error] {
    if der.len() != spki_prefix.len() + public_key_size || der[0..spki_prefix.len()] != spki_prefix {
        return Err(Error.Encoding)
    }
    return Ok(der[spki_prefix.len()..].copy())
}

/// The private key as PEM: a "PRIVATE KEY" block of `private_der`.
pub fn private_pem(private: string) -> Result[string, Error] {
    return Ok(pem.encode("PRIVATE KEY", private_der(private)?)?)
}

/// The public key as PEM: a "PUBLIC KEY" block of `public_der`.
pub fn public_pem(public: string) -> Result[string, Error] {
    return Ok(pem.encode("PUBLIC KEY", public_der(public)?)?)
}

/// The seed of the first "PRIVATE KEY" block of a PEM text.
pub fn private_from_pem(text: string) -> Result[string, Error] {
    let der = pem.find(text, "PRIVATE KEY")? or return Err(Error.Encoding)
    return private_from_der(der)
}

/// The public key of the first "PUBLIC KEY" block of a PEM text.
pub fn public_from_pem(text: string) -> Result[string, Error] {
    let der = pem.find(text, "PUBLIC KEY")? or return Err(Error.Encoding)
    return public_from_der(der)
}
