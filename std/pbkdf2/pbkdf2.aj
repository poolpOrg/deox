// PBKDF2 (RFC 8018, PKCS #5): a key derived from a password by
// running HMAC many times, over any hash.
//
//   let salt = rand.bytes(16)
//   let key = pbkdf2.derive(sha256.hash, password, salt, 600000, 32)?
//
//   // later, to check a password against the stored key:
//   let again = pbkdf2.derive(sha256.hash, attempt, salt, 600000, 32)?
//   if subtle.equal(again, key) { ... }
//
// To store and check the passwords of users, use `password`: it
// hashes with Argon2id, keeps the parameters and the salt in one
// string, and still verifies PBKDF2 hashes that exist. This package
// is the function itself.
//
// A password has little entropy, so whoever steals a stored hash tries
// candidates until one fits. PBKDF2 makes each try cost `iterations`
// HMACs: the count is the whole defence, and is chosen as high as the
// login can bear. As of this writing the usual advice is 600000 for
// HMAC-SHA256 and 210000 for HMAC-SHA512. The salt must be unique per
// password, 16 random bytes from `rand`, and is stored beside the
// result with the iteration count; it stops one table of guesses
// serving for every user.
//
// What it is not: memory-hard. Each try needs only a few hundred
// bytes, so graphics cards and custom chips try passwords thousands of
// times faster than this code does. Where the choice is free, a
// memory-hard function (scrypt, Argon2) is the better password hash,
// and PBKDF2 is for where a standard or a file format names it. It is
// not for deriving keys from a secret that is already strong: that is
// hkdf, which costs one HMAC and not a million.
//
// Ask for no more bytes than the digest of the hash is long. Each
// further digest of output costs the defender the full count again and
// an attacker, who only needs the first, nothing; a longer key is
// better made from the result with hkdf.expand.
//
// The output can be at most 2^32 - 1 digests long and needs at least
// one iteration and one byte: a request outside that is an error and
// not a panic. The time taken depends on the lengths of the password
// and the salt, on the count and on the length asked for, and not on
// the bytes of the password. The blocks the rounds work in, and the
// padded key that keys the HMAC, are wiped before the call returns;
// the password and the key derived are strings, which cannot be, and
// the keyed states of the hash are not wiped either.
import "hash"
import "hmac"
import "subtle"

/// What can be wrong with a request.
pub enum Error {
    /// An iteration count of zero: the RFC wants at least one.
    NoIterations
    /// An output of zero bytes.
    NoOutput
    /// More output than PBKDF2 defines: `asked` bytes where the limit
    /// for the hash, 2^32 - 1 digests, is `max`.
    OutputTooLong(asked: size, max: size)
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        NoIterations              => "pbkdf2: the iteration count is zero"
        NoOutput                  => "pbkdf2: zero bytes of output asked for"
        OutputTooLong(asked, max) => f"pbkdf2: {asked} bytes of output asked for, and the hash allows {max}"
    }
}

/// n bytes of key from password and salt, by `iterations` rounds of
/// HMAC over the hash h: PBKDF2-HMAC, as `pbkdf2.derive(sha256.hash,
/// password, salt, 600000, 32)`. The cost is in proportion to
/// iterations, and to the number of digests n spans. Zero iterations,
/// zero bytes, or more than 2^32 - 1 digests of output is an error.
pub fn derive[H: hash.Hash + copyable](h: H, password: string, salt: string, iterations: size, n: size) -> Result[string, Error] {
    let hlen = h.digest_size()
    if iterations == 0 { return Err(Error.NoIterations) }
    if n == 0 { return Err(Error.NoOutput) }
    // The blocks of output are numbered by a 32-bit counter from 1.
    let blocks = (n - 1) / hlen + 1
    if blocks > 0xFFFF_FFFF { return Err(Error.OutputTooLong(asked: n, max: 0xFFFF_FFFF * hlen)) }
    // The password keys the HMAC once; every round starts from a copy
    // of the keyed state and allocates nothing.
    let keyed = hmac.new(h, password)
    var out = strbuf()
    for block in 1..blocks + 1 {
        // U1 = HMAC(password, salt | block), the block number as four
        // big-endian bytes.
        var first = keyed.copy()
        first.update(salt)
        let index: [4]u8 = [
            u8.truncate(block >> 24), u8.truncate(block >> 16), u8.truncate(block >> 8), u8.truncate(block),
        ]
        first.update_bytes(index)
        var u = [64]u8{}
        first.sum_into(&u)
        // The block is U1 xor U2 xor ..., each the HMAC of the last.
        var t = u
        for _ in 1..iterations {
            var m = keyed.copy()
            m.update_bytes(u[..hlen])
            m.sum_into(&u)
            for i in 0..hlen { t[i] = t[i] ^ u[i] }
        }
        let left = n - out.len()
        let take = if left < hlen { left } else { hlen }
        for i in 0..take { out.push_byte(t[i]) }
        subtle.wipe(&u)
        subtle.wipe(&t)
    }
    return Ok(out.into_string())
}
