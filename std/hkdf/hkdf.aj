// HKDF (RFC 5869): keys derived from a secret that is already strong,
// over any hash.
//
//   let key = hkdf.derive(sha256.hash, shared_secret, salt, "app v1 file key", 32)?
//
//   let prk = hkdf.extract(sha256.hash, salt, shared_secret)
//   let enc = hkdf.expand(sha256.hash, prk, "encrypt", 32)?
//   let mac = hkdf.expand(sha256.hash, prk, "authenticate", 32)?
//
// It has two steps. `extract` concentrates the entropy of the input
// keying material, which may be long and uneven like the result of a
// Diffie-Hellman exchange, into one pseudorandom key as long as the
// digest. `expand` stretches such a key into as many bytes as wanted,
// bound to an `info` string, so that one secret gives independent keys
// for different purposes: a different info, an unrelated key. `derive`
// is the two in a row. The salt is optional and need not be secret; a
// random one makes the result stronger and an empty one is allowed.
// The hash is named as for hmac: `sha256.hash`, `sha512.hash384`.
//
// It is not for passwords. HKDF is fast, and a password has too little
// entropy to survive a fast function: use pbkdf2, or better a
// memory-hard hash, for anything a person typed. It does not make a
// weak secret strong; it makes a strong one usable. `expand` alone
// needs a key that is already uniformly random and at least as long
// as the digest: a raw Diffie-Hellman result goes through `extract`
// first.
//
// The output is at most 255 digests long; asking for more is an error
// and not a panic. The time taken depends on the lengths of the inputs
// and not on their bytes. The secrets are not wiped from memory.
import "hash"
import "hmac"

/// What can be wrong with a request.
pub enum Error {
    /// More output than HKDF defines: `asked` bytes where the limit for
    /// the hash, 255 digests, is `max`.
    OutputTooLong(asked: size, max: size)
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        OutputTooLong(asked, max) => f"hkdf: {asked} bytes of output asked for, and the hash allows {max}"
    }
}

/// The most bytes `expand` gives over the hash h: 255 digests.
pub fn max_output[H: hash.Hash + copyable](h: H) -> size {
    return 255 * h.digest_size()
}

/// The first step: a pseudorandom key, as long as the digest of h,
/// from input keying material and an optional salt. An empty salt
/// stands for a digest's worth of zero bytes, as the RFC defines.
pub fn extract[H: hash.Hash + copyable](h: H, salt: string, ikm: string) -> string {
    // HMAC pads its key with zeros to a block, so the empty key is the
    // key of zeros already.
    return hmac.sum(h, salt, ikm)
}

/// The second step: n bytes of output keying material from a
/// pseudorandom key, bound to info. prk is the result of `extract`, or
/// a uniformly random key at least as long as the digest. Different
/// info strings give unrelated outputs; a shorter output is the start
/// of a longer one under the same info. More than 255 digests is an
/// error.
pub fn expand[H: hash.Hash + copyable](h: H, prk: string, info: string, n: size) -> Result[string, Error] {
    let hlen = h.digest_size()
    if n > 255 * hlen { return Err(Error.OutputTooLong(asked: n, max: 255 * hlen)) }
    let keyed = hmac.new(h, prk)
    var out = strbuf()
    // T(i) = HMAC(prk, T(i - 1) | info | i), with T(0) empty.
    var t = [64]u8{}
    var counter: u8 = 0
    while out.len() < n {
        var m = keyed.copy()
        if counter > 0 { m.update_bytes(t[..hlen]) }
        counter += 1
        m.update(info)
        let last: [1]u8 = [counter]
        m.update_bytes(last)
        m.sum_into(&t)
        let left = n - out.len()
        let take = if left < hlen { left } else { hlen }
        for i in 0..take { out.push_byte(t[i]) }
    }
    return Ok(out.into_string())
}

/// n bytes of key from input keying material: `extract` with salt,
/// then `expand` with info. The material must already be secret and
/// high in entropy; this is not a password hash. More than 255
/// digests of output is an error.
pub fn derive[H: hash.Hash + copyable](h: H, ikm: string, salt: string, info: string, n: size) -> Result[string, Error] {
    if n > 255 * h.digest_size() { return Err(Error.OutputTooLong(asked: n, max: 255 * h.digest_size())) }
    return expand(h, extract(h, salt, ikm), info, n)
}
