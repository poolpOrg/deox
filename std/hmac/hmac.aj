// HMAC (RFC 2104) over sha256 and sha1, and a comparison of tags that
// takes the same time whatever differs.
//
//   let tag = hmac.sha256(key, msg)
//   if hmac.equal(tag, given) { ... }
import "hex"
import s1 "sha1"
import s256 "sha256"

fn compute(key: string, msg: string, hash: fn(string) -> string, block: size) -> string {
    var k = if key.len() > block { hash(key) } else { key.copy() }
    var ipad = strbuf()
    var opad = strbuf()
    for i in 0..block {
        let b: u8 = if i < k.len() { k[i] } else { 0 }
        ipad.push_byte(b ^ 0x36)
        opad.push_byte(b ^ 0x5c)
    }
    let inner = hash(ipad.into_string() + msg)
    return hash(opad.into_string() + inner)
}

/// HMAC-SHA256 of msg under key, as 32 raw bytes.
pub fn sha256(key: string, msg: string) -> string {
    return compute(key, msg, s256.sum, s256.block_size)
}

/// HMAC-SHA256 in lowercase hex.
pub fn sha256_hex(key: string, msg: string) -> string {
    return hex.encode(sha256(key, msg))
}

/// HMAC-SHA1 of msg under key, as 20 raw bytes.
pub fn sha1(key: string, msg: string) -> string {
    return compute(key, msg, s1.sum, s1.block_size)
}

/// HMAC-SHA1 in lowercase hex.
pub fn sha1_hex(key: string, msg: string) -> string {
    return hex.encode(sha1(key, msg))
}

/// Whether two tags are equal, in time that depends on their length
/// alone, so a comparison cannot leak where they differ.
pub fn equal(a: string, b: string) -> bool {
    if a.len() != b.len() { return false }
    var diff: u8 = 0
    for i in 0..a.len() { diff = diff | (a[i] ^ b[i]) }
    return diff == 0
}
