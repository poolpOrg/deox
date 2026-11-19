// Hashing: FNV-1a over bytes, the runtime's own hash of any value a
// Map can key on, and the two checksums of the compression formats,
// CRC-32 and Adler-32. None of them is cryptographic.
//
//   hash.crc32("hello")
//   hash.crc32_update(hash.crc32("hel"), "lo")     // the same value
//   hash.fnv64(key)

/// FNV-1a, 64 bits, over the bytes of s.
@builtin pub fn fnv64(s: string) -> u64

/// The hash a Map would use for x. Equal values hash equally; the
/// value is stable within one build, not across builds.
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

/// CRC-32 of the bytes of s: the IEEE 802.3 polynomial, as gzip, zip
/// and PNG use it.
pub fn crc32(s: string) -> u32 {
    return crc32_update(0, s)
}

/// Continues a CRC-32 over more bytes: crc32_update(crc32(a), b) is
/// crc32(a + b), and 0 is the CRC of nothing.
pub fn crc32_update(crc: u32, s: string) -> u32 {
    var c = ~crc
    for i in 0..s.len() { c = crc32_of[size((c ^ u32(s[i])) & 0xFF)] ^ (c >> 8) }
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
