// SHA-256 (FIPS 180-4): a one-shot sum and a streaming Hasher that is
// also an io.Writer, so a Reader can be copied into it.
//
//   sha256.hex_sum("abc")
//   var h = sha256.new()
//   h.update(chunk)
//   let digest = h.sum()
import "hex"
import "io"

/// The size of a digest in bytes.
pub let digest_size: size = 32
/// The size in bytes of the blocks the hash works on, which HMAC needs.
pub let block_size: size = 64

/// A hash in progress.
pub struct Hasher {
    h: [8]u32
    pending: string
    total: u64
}

/// A fresh hasher.
pub fn new() -> Hasher {
    return Hasher{ h: [0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19], pending: "", total: 0 }
}

/// The digest of s, as 32 raw bytes.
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
fn rotr(x: u32, n: u32) -> u32 { return (x >> n) | (x << (32 - n)) }

fn k(i: size) -> u32 {
    return match i {
        0 => 0x428a2f98,  1 => 0x71374491,  2 => 0xb5c0fbcf,  3 => 0xe9b5dba5,  4 => 0x3956c25b,  5 => 0x59f111f1,  6 => 0x923f82a4,  7 => 0xab1c5ed5,
        8 => 0xd807aa98,  9 => 0x12835b01, 10 => 0x243185be, 11 => 0x550c7dc3, 12 => 0x72be5d74, 13 => 0x80deb1fe, 14 => 0x9bdc06a7, 15 => 0xc19bf174,
        16 => 0xe49b69c1, 17 => 0xefbe4786, 18 => 0x0fc19dc6, 19 => 0x240ca1cc, 20 => 0x2de92c6f, 21 => 0x4a7484aa, 22 => 0x5cb0a9dc, 23 => 0x76f988da,
        24 => 0x983e5152, 25 => 0xa831c66d, 26 => 0xb00327c8, 27 => 0xbf597fc7, 28 => 0xc6e00bf3, 29 => 0xd5a79147, 30 => 0x06ca6351, 31 => 0x14292967,
        32 => 0x27b70a85, 33 => 0x2e1b2138, 34 => 0x4d2c6dfc, 35 => 0x53380d13, 36 => 0x650a7354, 37 => 0x766a0abb, 38 => 0x81c2c92e, 39 => 0x92722c85,
        40 => 0xa2bfe8a1, 41 => 0xa81a664b, 42 => 0xc24b8b70, 43 => 0xc76c51a3, 44 => 0xd192e819, 45 => 0xd6990624, 46 => 0xf40e3585, 47 => 0x106aa070,
        48 => 0x19a4c116, 49 => 0x1e376c08, 50 => 0x2748774c, 51 => 0x34b0bcb5, 52 => 0x391c0cb3, 53 => 0x4ed8aa4a, 54 => 0x5b9cca4f, 55 => 0x682e6ff3,
        56 => 0x748f82ee, 57 => 0x78a5636f, 58 => 0x84c87814, 59 => 0x8cc70208, 60 => 0x90befffa, 61 => 0xa4506ceb, 62 => 0xbef9a3f7, _  => 0xc67178f2
    }
}

fn word(s: string, at: size) -> u32 {
    return (u32(s[at]) << 24) | (u32(s[at + 1]) << 16) | (u32(s[at + 2]) << 8) | u32(s[at + 3])
}

// block folds the 64 bytes at s[at..] into the state.
fn (h: inout Hasher) block(s: string, at: size) {
    var w: [64]u32 = [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0]
    for i in 0..size(16) { w[i] = word(s, at + 4 * i) }
    for i in size(16)..size(64) {
        let s0 = rotr(w[i - 15], 7) ^ rotr(w[i - 15], 18) ^ (w[i - 15] >> 3)
        let s1 = rotr(w[i - 2], 17) ^ rotr(w[i - 2], 19) ^ (w[i - 2] >> 10)
        w[i] = add(add(w[i - 16], s0), add(w[i - 7], s1))
    }
    var a = h.h[0]
    var b = h.h[1]
    var c = h.h[2]
    var d = h.h[3]
    var e = h.h[4]
    var f = h.h[5]
    var g = h.h[6]
    var hh = h.h[7]
    for i in 0..size(64) {
        let s1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25)
        let ch = (e & f) ^ ((~e) & g)
        let t1 = add(add(add(hh, s1), add(ch, k(i))), w[i])
        let s0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22)
        let maj = (a & b) ^ (a & c) ^ (b & c)
        let t2 = add(s0, maj)
        hh = g
        g = f
        f = e
        e = add(d, t1)
        d = c
        c = b
        b = a
        a = add(t1, t2)
    }
    h.h[0] = add(h.h[0], a)
    h.h[1] = add(h.h[1], b)
    h.h[2] = add(h.h[2], c)
    h.h[3] = add(h.h[3], d)
    h.h[4] = add(h.h[4], e)
    h.h[5] = add(h.h[5], f)
    h.h[6] = add(h.h[6], g)
    h.h[7] = add(h.h[7], hh)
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

/// The digest of everything fed so far, as 32 raw bytes. The hasher
/// is unchanged and can take more.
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
    for i in 0..size(8) {
        let v = copy.h[i]
        out.push_byte(u8.truncate(v >> 24))
        out.push_byte(u8.truncate(v >> 16))
        out.push_byte(u8.truncate(v >> 8))
        out.push_byte(u8.truncate(v))
    }
    return out.into_string()
}

/// sum in lowercase hex.
pub fn (h: Hasher) hex_sum() -> string {
    return hex.encode(h.sum())
}
