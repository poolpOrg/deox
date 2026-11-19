// SHA-1 (FIPS 180-4), for the protocols that still need it: a one-shot
// sum and a streaming Hasher that is also an io.Writer. Not for new
// designs; sha256 is.
//
//   sha1.hex_sum("abc")
//   var h = sha1.new()
//   h.update(chunk)
import "hex"
import "io"

/// The size of a digest in bytes.
pub let digest_size: size = 20
/// The size in bytes of the blocks the hash works on, which HMAC needs.
pub let block_size: size = 64

/// A hash in progress.
pub struct Hasher {
    h: [5]u32
    pending: string
    total: u64
}

/// A fresh hasher, with nothing fed to it.
pub fn new() -> Hasher {
    return Hasher{ h: [0x67452301, 0xEFCDAB89, 0x98BADCFE, 0x10325476, 0xC3D2E1F0], pending: "", total: 0 }
}

/// The digest of s, as 20 raw bytes.
pub fn sum(s: string) -> string {
    var h = new()
    h.update(s)
    return h.sum()
}

/// The digest of s in lowercase hex.
pub fn hex_sum(s: string) -> string {
    return hex.encode(sum(s))
}

fn add(a: u32, b: u32) -> u32 { return u32.wrapping_add(a, b) }
fn rotl(x: u32, n: u32) -> u32 { return (x << n) | (x >> (32 - n)) }

fn word(s: string, at: size) -> u32 {
    return (u32(s[at]) << 24) | (u32(s[at + 1]) << 16) | (u32(s[at + 2]) << 8) | u32(s[at + 3])
}

fn (h: inout Hasher) block(s: string, at: size) {
    var w: [80]u32 = [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0]
    for i in 0..size(16) { w[i] = word(s, at + 4 * i) }
    for i in size(16)..size(80) { w[i] = rotl(w[i - 3] ^ w[i - 8] ^ w[i - 14] ^ w[i - 16], 1) }
    var a = h.h[0]
    var b = h.h[1]
    var c = h.h[2]
    var d = h.h[3]
    var e = h.h[4]
    for i in 0..size(80) {
        var f: u32 = 0
        var k: u32 = 0
        if i < 20 {
            f = (b & c) | ((~b) & d)
            k = 0x5A827999
        } else if i < 40 {
            f = b ^ c ^ d
            k = 0x6ED9EBA1
        } else if i < 60 {
            f = (b & c) | (b & d) | (c & d)
            k = 0x8F1BBCDC
        } else {
            f = b ^ c ^ d
            k = 0xCA62C1D6
        }
        let t = add(add(rotl(a, 5), f), add(add(e, k), w[i]))
        e = d
        d = c
        c = rotl(b, 30)
        b = a
        a = t
    }
    h.h[0] = add(h.h[0], a)
    h.h[1] = add(h.h[1], b)
    h.h[2] = add(h.h[2], c)
    h.h[3] = add(h.h[3], d)
    h.h[4] = add(h.h[4], e)
}

/// Feeds data to the hash.
pub fn (h: inout Hasher) update(data: string) {
    h.total += u64(data.len())
    let s = if h.pending.len() == 0 { data.copy() } else { h.pending + data }
    var at: size = 0
    while at + 64 <= s.len() {
        h.block(s, at)
        at += 64
    }
    h.pending = s[at..].copy()
}

/// update, as the io.Writer interface spells it.
pub fn (h: inout Hasher) write(data: string) -> Result[(), io.Error] {
    h.update(data)
    return Ok(())
}

/// The digest of everything fed so far, as 20 raw bytes; the hasher
/// can take more afterwards.
pub fn (h: Hasher) sum() -> string {
    var tail = strbuf()
    tail.push(h.pending)
    tail.push_byte(0x80)
    while (tail.len() + 8) % 64 != 0 { tail.push_byte(0) }
    let bits = h.total * 8
    for i in 0..size(8) { tail.push_byte(u8.truncate(bits >> u64(56 - 8 * i))) }
    var copy = Hasher{ h: h.h, pending: "", total: h.total }
    let s = tail.into_string()
    var at: size = 0
    while at < s.len() {
        copy.block(s, at)
        at += 64
    }
    var out = strbuf()
    for i in 0..size(5) {
        let v = copy.h[i]
        out.push_byte(u8.truncate(v >> 24))
        out.push_byte(u8.truncate(v >> 16))
        out.push_byte(u8.truncate(v >> 8))
        out.push_byte(u8.truncate(v))
    }
    return out.into_string()
}

/// sum in lowercase hex: 40 characters.
pub fn (h: Hasher) hex_sum() -> string {
    return hex.encode(h.sum())
}
