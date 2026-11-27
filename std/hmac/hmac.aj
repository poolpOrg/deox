// HMAC (RFC 2104, FIPS 198-1): a message authentication code from
// any hash and a secret key. A one-shot sum, a streaming Mac that is
// also an io.Writer, and a comparison of tags that takes the same time
// whatever differs.
//
//   let tag = hmac.sum(sha256.hash, key, msg)
//   if hmac.verify(sha256.hash, key, msg, given) { ... }
//
//   mut m = hmac.new(sha512.hash384, key)
//   m.update(header)
//   m.update(body)
//   if !m.verify(given) { return Err(BadTag) }
//
//   hmac.sha256(key, msg)              // the two most used, by name
//   hmac.sha1(key, msg)
//
// The hash is named by the value its package exports for the purpose:
// `sha256.hash`, `sha256.hash224`, `sha512.hash`, `sha512.hash384`,
// `sha3.hash`, `sha1.hash`, `md5.hash`, `blake3.hash`; anything that
// is a `hash.Hash` and can be copied will do. Choosing one allocates
// nothing: the code is compiled for the hash, and a Mac is two hash
// states held by value.
//
// A tag proves that whoever made it knew the key and that the message
// is unchanged. It is not encryption and hides nothing of the message.
// It is not a signature: anyone who can check a tag can make one. It
// is not a key derivation function, which is hkdf, nor a password
// hash, which is pbkdf2. Always check a tag with `verify` or `equal`
// and never with `==`, which stops at the first byte that differs and
// so tells an attacker how much of a forgery was right.
//
// The key may be of any length; one at least as long as the digest
// and no longer than the block is best, and a longer one is hashed
// first, as the RFC says. HMAC stays sound over a hash whose collision
// resistance is broken, which is why HMAC-SHA1 and HMAC-MD5 survive in
// old protocols; new designs use SHA-256 or better. With `blake3` the
// keyed mode of the hash itself is the better MAC.
//
// The time taken depends on the lengths of the key and of the message
// and not on their bytes, as far as the hash underneath keeps that
// promise, and all of those in the library make it. The padded copies
// of the key that `new` works with are wiped before it returns; the
// key itself is a string, which cannot be, and a Mac holds two hash
// states that depend on the key for as long as it lives.
import "hash"
import "hex"
import "io"
import s1 "sha1"
import s256 "sha256"
import "subtle"

/// A MAC in progress under one key: feed it the message with update,
/// then take the tag with sum or check one with verify. It holds the
/// two keyed states of the hash by value, so a copy is an independent
/// MAC from the same point, and a Mac kept after `new` computes many
/// tags under one key without keying the hash again.
pub struct Mac[H: hash.Hash + copyable] {
    // The hash of the key xor ipad, then of the message so far.
    inner: H
    // The hash of the key xor opad.
    outer: H
}

/// A fresh MAC over the hash h under key: `hmac.new(sha256.hash, key)`.
/// h is copied and not changed.
pub fn new[H: hash.Hash + copyable](h: H, key: string) -> Mac[H] {
    let block = h.block_size()
    assert(block <= hash.max_block_size && h.digest_size() <= block, "hmac: the hash's sizes are out of range")
    // The key as one block: itself, or its digest when it is longer
    // than a block, then zeros.
    mut k = [256]u8{}
    if key.len() > block {
        mut kh = h.copy()
        kh.update(key)
        mut d = [64]u8{}
        kh.sum_into(&d)
        for i in 0..h.digest_size() { k[i] = d[i] }
        subtle.wipe(&d)
    } else {
        for i in 0..key.len() { k[i] = key[i] }
    }
    mut pad = [256]u8{}
    mut inner = h.copy()
    for i in 0..block { pad[i] = k[i] ^ 0x36 }
    inner.update_bytes(pad[..block])
    mut outer = h.copy()
    for i in 0..block { pad[i] = k[i] ^ 0x5c }
    outer.update_bytes(pad[..block])
    subtle.wipe(&k)
    subtle.wipe(&pad)
    return Mac[H]{ inner: inner, outer: outer }
}

/// Feeds a piece of the message to the MAC.
pub fn (m: inout Mac[H]) update(data: string) {
    m.inner.update(data)
}

/// Feeds the bytes of an array or of a slice to the MAC.
pub fn (m: inout Mac[H]) update_bytes(data: []u8) {
    m.inner.update_bytes(data)
}

/// update, as the io.Writer interface spells it.
pub fn (m: inout Mac[H]) write(data: string) -> Result[(), io.Error] {
    m.inner.update(data)
    return Ok(())
}

/// The tag of everything fed so far, as raw bytes, as long as the
/// digest of the hash. The Mac is unchanged and can take more.
pub fn (m: Mac[H]) sum() -> string {
    mut d = [64]u8{}
    m.sum_into(&d)
    mut out = strbuf()
    for i in 0..m.outer.digest_size() { out.push_byte(d[i]) }
    return out.into_string()
}

/// Writes the tag of everything fed so far to the front of out and
/// leaves the rest of out as it was, allocating nothing. The Mac is
/// unchanged.
pub fn (m: Mac[H]) sum_into(out: inout [64]u8) {
    mut d = [64]u8{}
    m.inner.sum_into(&d)
    mut outer = m.outer.copy()
    outer.update_bytes(d[..outer.digest_size()])
    outer.sum_into(&out)
}

/// sum in lowercase hex.
pub fn (m: Mac[H]) hex_sum() -> string {
    return hex.encode(m.sum())
}

/// Whether tag is the tag of everything fed so far, compared in time
/// that does not depend on where the two differ. A tag of another
/// length is refused: a protocol that truncates tags compares the
/// truncated `sum` with `equal`.
pub fn (m: Mac[H]) verify(tag: string) -> bool {
    return subtle.equal(m.sum(), tag)
}

/// The size of the tag in bytes: the digest size of the hash.
pub fn (m: Mac[H]) digest_size() -> size {
    return m.outer.digest_size()
}

/// The block size of the hash underneath, in bytes.
pub fn (m: Mac[H]) block_size() -> size {
    return m.outer.block_size()
}

/// The HMAC of msg under key over the hash h, as raw bytes:
/// `hmac.sum(sha256.hash, key, msg)`.
pub fn sum[H: hash.Hash + copyable](h: H, key: string, msg: string) -> string {
    mut m = new(h, key)
    m.update(msg)
    return m.sum()
}

/// sum in lowercase hex.
pub fn hex_sum[H: hash.Hash + copyable](h: H, key: string, msg: string) -> string {
    return hex.encode(sum(h, key, msg))
}

/// Whether tag is the HMAC of msg under key over the hash h, compared
/// in time that does not depend on where the two differ.
pub fn verify[H: hash.Hash + copyable](h: H, key: string, msg: string, tag: string) -> bool {
    return subtle.equal(sum(h, key, msg), tag)
}

/// HMAC-SHA256 of msg under key, as 32 raw bytes.
pub fn sha256(key: string, msg: string) -> string {
    return sum(s256.hash, key, msg)
}

/// HMAC-SHA256 in lowercase hex.
pub fn sha256_hex(key: string, msg: string) -> string {
    return hex.encode(sha256(key, msg))
}

/// HMAC-SHA1 of msg under key, as 20 raw bytes. For the protocols that
/// name it; new designs use SHA-256.
pub fn sha1(key: string, msg: string) -> string {
    return sum(s1.hash, key, msg)
}

/// HMAC-SHA1 in lowercase hex.
pub fn sha1_hex(key: string, msg: string) -> string {
    return hex.encode(sha1(key, msg))
}

/// Whether two tags are equal, in time that depends on their length
/// alone, so a comparison cannot leak where they differ. It is
/// `subtle.equal`, kept here where tags are made.
pub fn equal(a: string, b: string) -> bool {
    return subtle.equal(a, b)
}
