// Hashing: FNV-1a over bytes, the runtime's own hash of any value a
// Map can key on, and the checksums of the compression formats,
// CRC-32, CRC-64 and Adler-32. None of them is cryptographic.
//
// fnv64, crc32, crc64 and adler32 are the named algorithms and give the same
// value everywhere. of is the hash the Map uses, which is keyed with
// what the process drew from the system's entropy when it started: it
// is for tables of one's own, in one run, and nothing to store or to
// send.
//
//   hash.crc32("hello")
//   hash.crc32_update(hash.crc32("hel"), "lo")     // the same value
//   hash.fnv64(key)
//
// The cryptographic hashes are packages of their own: sha256, sha512,
// sha3, blake3, and sha1 and md5 for old protocols. What this package
// holds for them is Hash, the interface their hashers share, which is
// how hmac, hkdf and pbkdf2 take any of them:
//
//   fn fingerprint[H: hash.Hash + copyable](h: H, parts: List[string]) -> string {
//       var state = h.copy()
//       for p in parts { state.update(p) }
//       return state.sum()
//   }
//   fingerprint(sha256.hash, parts)

/// FNV-1a, 64 bits, over the bytes of s.
@builtin pub fn fnv64(s: string) -> u64

/// The hash a Map would use for x. Equal values hash equally, in one
/// run of the program: the hash is keyed, and the key is new in every
/// process, unless ALJUNA_HASH_SEED fixes it (SPEC §8.2). So the
/// value differs from run to run, and cannot be found by someone who
/// only chooses x.
@builtin pub fn of[T: hashable](x: T) -> u64

// The CRC-32 table for the reflected polynomial 0xEDB88320: entry n is
// the CRC of the single byte n.
fn crc32_table() -> [256]u32 {
    var table = [256]u32{}
    for n in 0..size(256) {
        var c = u32(n)
        for _ in 0..8 { c = if c & 1 == 1 { 0xEDB8_8320 ^ (c >> 1) } else { c >> 1 } }
        table[n] = c
    }
    return table
}

let crc32_of: [256]u32 = crc32_table()

// Eight tables side by side, for eight bytes at a step: table k, at
// k * 256, is the CRC of a byte followed by k zero bytes.
fn crc32_by8() -> [2048]u32 {
    var t = [2048]u32{}
    let first = crc32_table()
    for n in 0..size(256) {
        var c = first[n]
        t[n] = c
        for k in 1..size(8) {
            c = first[size(c & 0xFF)] ^ (c >> 8)
            t[k * 256 + n] = c
        }
    }
    return t
}

let crc32_wide: [2048]u32 = crc32_by8()

/// CRC-32 of the bytes of s: the IEEE 802.3 polynomial, as gzip, zip
/// and PNG use it.
pub fn crc32(s: string) -> u32 {
    return crc32_update(0, s)
}

/// Continues a CRC-32 over more bytes: crc32_update(crc32(a), b) is
/// crc32(a + b), and 0 is the CRC of nothing.
pub fn crc32_update(crc: u32, s: string) -> u32 {
    var c = ~crc
    let n = s.len()
    var i: size = 0
    // Eight bytes at a step: the lookups of one step do not wait on
    // each other, where byte by byte each waits on the one before.
    while n - i >= 8 {
        let w = s[i..i + 8]
        let a = c ^ (u32(w[0]) | u32(w[1]) << 8 | u32(w[2]) << 16 | u32(w[3]) << 24)
        c = crc32_wide[1792 + size(a & 0xFF)] ^ crc32_wide[1536 + size((a >> 8) & 0xFF)] ^ crc32_wide[1280 + size((a >> 16) & 0xFF)] ^ crc32_wide[1024 + size(a >> 24)] ^
            crc32_wide[768 + size(w[4])] ^ crc32_wide[512 + size(w[5])] ^ crc32_wide[256 + size(w[6])] ^ crc32_wide[size(w[7])]
        i += 8
    }
    while i < n {
        c = crc32_of[size((c ^ u32(s[i])) & 0xFF)] ^ (c >> 8)
        i += 1
    }
    return ~c
}

fn crc64_table() -> [256]u64 {
    var t = [256]u64{}
    for i in 0..size(256) {
        var c = u64(i)
        for _ in 0..8 { c = if c & 1 != 0 { 0xC96C5795D7870F42 ^ (c >> 1) } else { c >> 1 } }
        t[i] = c
    }
    return t
}

let crc64_of: [256]u64 = crc64_table()

// As crc32_by8, for the 64-bit sum.
fn crc64_by8() -> [2048]u64 {
    var t = [2048]u64{}
    let first = crc64_table()
    for n in 0..size(256) {
        var c = first[n]
        t[n] = c
        for k in 1..size(8) {
            c = first[size(c & 0xFF)] ^ (c >> 8)
            t[k * 256 + n] = c
        }
    }
    return t
}

let crc64_wide: [2048]u64 = crc64_by8()

/// CRC-64 of the bytes of s as xz computes it (CRC-64/XZ: the ECMA-182
/// polynomial, reflected).
pub fn crc64(s: string) -> u64 {
    return crc64_update(0, s)
}

/// Continues a CRC-64 over more bytes: crc64_update(crc64(a), b) is
/// crc64(a + b), and 0 is the sum of nothing.
pub fn crc64_update(crc: u64, s: string) -> u64 {
    var c = ~crc
    let n = s.len()
    var i: size = 0
    while n - i >= 8 {
        let w = s[i..i + 8]
        let a = c ^ (u64(w[0]) | u64(w[1]) << 8 | u64(w[2]) << 16 | u64(w[3]) << 24 | u64(w[4]) << 32 | u64(w[5]) << 40 | u64(w[6]) << 48 | u64(w[7]) << 56)
        c = crc64_wide[1792 + size(a & 0xFF)] ^ crc64_wide[1536 + size((a >> 8) & 0xFF)] ^ crc64_wide[1280 + size((a >> 16) & 0xFF)] ^ crc64_wide[1024 + size((a >> 24) & 0xFF)] ^
            crc64_wide[768 + size((a >> 32) & 0xFF)] ^ crc64_wide[512 + size((a >> 40) & 0xFF)] ^ crc64_wide[256 + size((a >> 48) & 0xFF)] ^ crc64_wide[size(a >> 56)]
        i += 8
    }
    while i < n {
        c = crc64_of[size((c ^ u64(s[i])) & 0xFF)] ^ (c >> 8)
        i += 1
    }
    return ~c
}

/// Adler-32 of the bytes of s (RFC 1950), the checksum of zlib.
pub fn adler32(s: string) -> u32 {
    return adler32_update(1, s)
}

/// Continues an Adler-32 over more bytes: adler32_update(adler32(a), b)
/// is adler32(a + b), and 1 is the sum of nothing.
pub fn adler32_update(adler: u32, s: string) -> u32 {
    var a = adler & 0xFFFF
    var b = adler >> 16
    var at: size = 0
    while at < s.len() {
        // 5552 is the most bytes whose sums cannot pass 32 bits before
        // the remainder is taken.
        let end = if s.len() - at > 5552 { at + 5552 } else { s.len() }
        for i in at..end {
            a += u32(s[i])
            b += a
        }
        a %= 65521
        b %= 65521
        at = end
    }
    return b << 16 | a
}

/// The longest digest a Hash may have, in bytes: what `sum_into`
/// writes into.
pub let max_digest_size: size = 64

/// The largest block a Hash may work on, in bytes.
pub let max_block_size: size = 256

/// A cryptographic hash in progress, as the code that works over any
/// hash sees it: HMAC, HKDF, PBKDF2, signatures. The Hasher of each
/// hash package is one, and each package exports a fresh one under
/// the name `hash` (`sha256.hash`, `sha512.hash384`, `sha3.hash512`)
/// to stand for the function itself: a generic function takes it as
/// `h: H` with `H: hash.Hash + copyable`, copies it for every hash it
/// computes and never changes it. Nothing is allocated for the choice
/// of hash, and the code is compiled for each hash it is used with.
///
/// A value passed this way must be fresh, with nothing fed to it;
/// one that has been fed is that prefix hashed before everything
/// else.
pub interface Hash {
    /// Feeds data to the hash.
    fn update(inout, data: string)
    /// Feeds the bytes of an array or of a slice to the hash.
    fn update_bytes(inout, data: []u8)
    /// The digest of everything fed so far, as raw bytes. The hash is
    /// unchanged and can take more.
    fn sum() -> string
    /// Writes that digest to the front of out, allocating nothing,
    /// and leaves the rest of out as it was.
    fn sum_into(out: inout [64]u8)
    /// The size in bytes of the blocks the hash works on, at most
    /// max_block_size. HMAC pads its key to it.
    fn block_size() -> size
    /// The size of the digest in bytes, at most max_digest_size.
    fn digest_size() -> size
}
