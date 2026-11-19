// xxHash: the fast 32-bit and 64-bit checksums of LZ4 and Zstandard
// frames. They detect accidental damage and nothing else: anyone can
// make two inputs with the same sum, so they are not for secrets or
// for input an adversary shapes.
//
//   xxhash.sum64(data, 0)
//   xxhash.sum32(data, 0)
//   var h = xxhash.new64(0)
//   h.update(piece)
//   let sum = h.sum()
//
// A sum takes a seed; the frame formats use 0. A Hasher holds less
// than one stripe of input, 32 bytes for the 64-bit sum and 16 for
// the 32-bit one, whatever is fed to it.

let p64_1: u64 = 0x9E3779B185EBCA87
let p64_2: u64 = 0xC2B2AE3D27D4EB4F
let p64_3: u64 = 0x165667B19E3779F9
let p64_4: u64 = 0x85EBCA77C2B2AE63
let p64_5: u64 = 0x27D4EB2F165667C5

let p32_1: u32 = 0x9E3779B1
let p32_2: u32 = 0x85EBCA77
let p32_3: u32 = 0xC2B2AE3D
let p32_4: u32 = 0x27D4EB2F
let p32_5: u32 = 0x165667B1

fn le64(s: string, i: size) -> u64 {
    return u64(s[i]) | u64(s[i + 1]) << 8 | u64(s[i + 2]) << 16 | u64(s[i + 3]) << 24 | u64(s[i + 4]) << 32 | u64(s[i + 5]) << 40 | u64(s[i + 6]) << 48 | u64(s[i + 7]) << 56
}

fn le32(s: string, i: size) -> u32 {
    return u32(s[i]) | u32(s[i + 1]) << 8 | u32(s[i + 2]) << 16 | u32(s[i + 3]) << 24
}

fn rotl64(x: u64, r: u64) -> u64 {
    return x << r | x >> (64 - r)
}

fn rotl32(x: u32, r: u32) -> u32 {
    return x << r | x >> (32 - r)
}

fn round64(acc: u64, input: u64) -> u64 {
    return u64.wrapping_mul(rotl64(u64.wrapping_add(acc, u64.wrapping_mul(input, p64_2)), 31), p64_1)
}

fn merge64(h: u64, v: u64) -> u64 {
    return u64.wrapping_add(u64.wrapping_mul(h ^ round64(0, v), p64_1), p64_4)
}

fn round32(acc: u32, input: u32) -> u32 {
    return u32.wrapping_mul(rotl32(u32.wrapping_add(acc, u32.wrapping_mul(input, p32_2)), 13), p32_1)
}

/// A 64-bit sum in progress.
pub struct Hasher64 {
    v1: u64
    v2: u64
    v3: u64
    v4: u64
    seed: u64
    /// Input not yet a whole stripe of 32 bytes.
    held: string
    total: u64
}

/// A 64-bit sum of nothing yet, with the given seed.
pub fn new64(seed: u64) -> Hasher64 {
    return Hasher64{ v1: u64.wrapping_add(u64.wrapping_add(seed, p64_1), p64_2), v2: u64.wrapping_add(seed, p64_2), v3: seed, v4: u64.wrapping_sub(seed, p64_1), seed: seed, held: "", total: 0 }
}

/// Feeds data to the sum.
pub fn (h: inout Hasher64) update(data: string) {
    h.total = u64.wrapping_add(h.total, u64(data.len()))
    if h.held.len() + data.len() < 32 {
        h.held = h.held + data
        return
    }
    var at: size = 0
    var v1 = h.v1
    var v2 = h.v2
    var v3 = h.v3
    var v4 = h.v4
    if h.held.len() > 0 {
        at = 32 - h.held.len()
        let first = h.held + data[..at]
        v1 = round64(v1, le64(first, 0))
        v2 = round64(v2, le64(first, 8))
        v3 = round64(v3, le64(first, 16))
        v4 = round64(v4, le64(first, 24))
    }
    let n = data.len()
    // The primes as locals: a package-level value is read from memory
    // at each use.
    let k1: u64 = 0x9E3779B185EBCA87
    let k2: u64 = 0xC2B2AE3D27D4EB4F
    while at + 32 <= n {
        // One slice, so the eight loads below check their bounds once.
        let s = data[at..at + 32]
        v1 = u64.wrapping_mul(rotl64(u64.wrapping_add(v1, u64.wrapping_mul((u64(s[0]) | u64(s[1]) << 8 | u64(s[2]) << 16 | u64(s[3]) << 24 | u64(s[4]) << 32 | u64(s[5]) << 40 | u64(s[6]) << 48 | u64(s[7]) << 56), k2)), 31), k1)
        v2 = u64.wrapping_mul(rotl64(u64.wrapping_add(v2, u64.wrapping_mul((u64(s[8]) | u64(s[9]) << 8 | u64(s[10]) << 16 | u64(s[11]) << 24 | u64(s[12]) << 32 | u64(s[13]) << 40 | u64(s[14]) << 48 | u64(s[15]) << 56), k2)), 31), k1)
        v3 = u64.wrapping_mul(rotl64(u64.wrapping_add(v3, u64.wrapping_mul((u64(s[16]) | u64(s[17]) << 8 | u64(s[18]) << 16 | u64(s[19]) << 24 | u64(s[20]) << 32 | u64(s[21]) << 40 | u64(s[22]) << 48 | u64(s[23]) << 56), k2)), 31), k1)
        v4 = u64.wrapping_mul(rotl64(u64.wrapping_add(v4, u64.wrapping_mul((u64(s[24]) | u64(s[25]) << 8 | u64(s[26]) << 16 | u64(s[27]) << 24 | u64(s[28]) << 32 | u64(s[29]) << 40 | u64(s[30]) << 48 | u64(s[31]) << 56), k2)), 31), k1)
        at += 32
    }
    h.v1 = v1
    h.v2 = v2
    h.v3 = v3
    h.v4 = v4
    h.held = data[at..].copy()
}

/// The sum of everything fed so far. The Hasher is unchanged and can
/// take more.
pub fn (h: Hasher64) sum() -> u64 {
    var acc: u64 = 0
    if h.total >= 32 {
        acc = u64.wrapping_add(u64.wrapping_add(rotl64(h.v1, 1), rotl64(h.v2, 7)), u64.wrapping_add(rotl64(h.v3, 12), rotl64(h.v4, 18)))
        acc = merge64(acc, h.v1)
        acc = merge64(acc, h.v2)
        acc = merge64(acc, h.v3)
        acc = merge64(acc, h.v4)
    } else {
        acc = u64.wrapping_add(h.seed, p64_5)
    }
    acc = u64.wrapping_add(acc, h.total)
    let s = h.held
    var at: size = 0
    while at + 8 <= s.len() {
        acc = u64.wrapping_add(u64.wrapping_mul(rotl64(acc ^ round64(0, le64(s, at)), 27), p64_1), p64_4)
        at += 8
    }
    if at + 4 <= s.len() {
        acc = u64.wrapping_add(u64.wrapping_mul(rotl64(acc ^ u64.wrapping_mul(u64(le32(s, at)), p64_1), 23), p64_2), p64_3)
        at += 4
    }
    while at < s.len() {
        acc = u64.wrapping_mul(rotl64(acc ^ u64.wrapping_mul(u64(s[at]), p64_5), 11), p64_1)
        at += 1
    }
    acc ^= acc >> 33
    acc = u64.wrapping_mul(acc, p64_2)
    acc ^= acc >> 29
    acc = u64.wrapping_mul(acc, p64_3)
    acc ^= acc >> 32
    return acc
}

/// The 64-bit xxHash (XXH64) of data with the given seed.
pub fn sum64(data: string, seed: u64) -> u64 {
    var h = new64(seed)
    h.update(data)
    return h.sum()
}

/// A 32-bit sum in progress.
pub struct Hasher32 {
    v1: u32
    v2: u32
    v3: u32
    v4: u32
    seed: u32
    /// Input not yet a whole stripe of 16 bytes.
    held: string
    total: u64
}

/// A 32-bit sum of nothing yet, with the given seed.
pub fn new32(seed: u32) -> Hasher32 {
    return Hasher32{ v1: u32.wrapping_add(u32.wrapping_add(seed, p32_1), p32_2), v2: u32.wrapping_add(seed, p32_2), v3: seed, v4: u32.wrapping_sub(seed, p32_1), seed: seed, held: "", total: 0 }
}

/// Feeds data to the sum.
pub fn (h: inout Hasher32) update(data: string) {
    h.total = u64.wrapping_add(h.total, u64(data.len()))
    if h.held.len() + data.len() < 16 {
        h.held = h.held + data
        return
    }
    var at: size = 0
    var v1 = h.v1
    var v2 = h.v2
    var v3 = h.v3
    var v4 = h.v4
    if h.held.len() > 0 {
        at = 16 - h.held.len()
        let first = h.held + data[..at]
        v1 = round32(v1, le32(first, 0))
        v2 = round32(v2, le32(first, 4))
        v3 = round32(v3, le32(first, 8))
        v4 = round32(v4, le32(first, 12))
    }
    let n = data.len()
    let k1: u32 = 0x9E3779B1
    let k2: u32 = 0x85EBCA77
    while at + 16 <= n {
        let s = data[at..at + 16]
        v1 = u32.wrapping_mul(rotl32(u32.wrapping_add(v1, u32.wrapping_mul(u32(s[0]) | u32(s[1]) << 8 | u32(s[2]) << 16 | u32(s[3]) << 24, k2)), 13), k1)
        v2 = u32.wrapping_mul(rotl32(u32.wrapping_add(v2, u32.wrapping_mul(u32(s[4]) | u32(s[5]) << 8 | u32(s[6]) << 16 | u32(s[7]) << 24, k2)), 13), k1)
        v3 = u32.wrapping_mul(rotl32(u32.wrapping_add(v3, u32.wrapping_mul(u32(s[8]) | u32(s[9]) << 8 | u32(s[10]) << 16 | u32(s[11]) << 24, k2)), 13), k1)
        v4 = u32.wrapping_mul(rotl32(u32.wrapping_add(v4, u32.wrapping_mul(u32(s[12]) | u32(s[13]) << 8 | u32(s[14]) << 16 | u32(s[15]) << 24, k2)), 13), k1)
        at += 16
    }
    h.v1 = v1
    h.v2 = v2
    h.v3 = v3
    h.v4 = v4
    h.held = data[at..].copy()
}

/// The sum of everything fed so far. The Hasher is unchanged and can
/// take more.
pub fn (h: Hasher32) sum() -> u32 {
    var acc: u32 = 0
    if h.total >= 16 {
        acc = u32.wrapping_add(u32.wrapping_add(rotl32(h.v1, 1), rotl32(h.v2, 7)), u32.wrapping_add(rotl32(h.v3, 12), rotl32(h.v4, 18)))
    } else {
        acc = u32.wrapping_add(h.seed, p32_5)
    }
    acc = u32.wrapping_add(acc, u32.truncate(h.total))
    let s = h.held
    var at: size = 0
    while at + 4 <= s.len() {
        acc = u32.wrapping_mul(rotl32(u32.wrapping_add(acc, u32.wrapping_mul(le32(s, at), p32_3)), 17), p32_4)
        at += 4
    }
    while at < s.len() {
        acc = u32.wrapping_mul(rotl32(u32.wrapping_add(acc, u32.wrapping_mul(u32(s[at]), p32_5)), 11), p32_1)
        at += 1
    }
    acc ^= acc >> 15
    acc = u32.wrapping_mul(acc, p32_2)
    acc ^= acc >> 13
    acc = u32.wrapping_mul(acc, p32_3)
    acc ^= acc >> 16
    return acc
}

/// The 32-bit xxHash (XXH32) of data with the given seed.
pub fn sum32(data: string, seed: u32) -> u32 {
    var h = new32(seed)
    h.update(data)
    return h.sum()
}
