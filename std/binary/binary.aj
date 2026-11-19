// Fixed-width integers as bytes, little- and big-endian, appended to
// a strbuf or read from a string at an offset.
//
//   binary.push_u32_be(&sb, 0xCAFEBABE)
//   let n = binary.u32_be(header, 4)

/// Appends v to sb as two bytes, least significant first.
pub fn push_u16_le(sb: inout strbuf, v: u16) {
    sb.push_byte(u8.truncate(v))
    sb.push_byte(u8.truncate(v >> 8))
}

/// Appends v to sb as two bytes, most significant first.
pub fn push_u16_be(sb: inout strbuf, v: u16) {
    sb.push_byte(u8.truncate(v >> 8))
    sb.push_byte(u8.truncate(v))
}

/// Appends v to sb as four bytes, least significant first.
pub fn push_u32_le(sb: inout strbuf, v: u32) {
    push_u16_le(&sb, u16.truncate(v))
    push_u16_le(&sb, u16.truncate(v >> 16))
}

/// Appends v to sb as four bytes, most significant first.
pub fn push_u32_be(sb: inout strbuf, v: u32) {
    push_u16_be(&sb, u16.truncate(v >> 16))
    push_u16_be(&sb, u16.truncate(v))
}

/// Appends v to sb as eight bytes, least significant first.
pub fn push_u64_le(sb: inout strbuf, v: u64) {
    push_u32_le(&sb, u32.truncate(v))
    push_u32_le(&sb, u32.truncate(v >> 32))
}

/// Appends v to sb as eight bytes, most significant first.
pub fn push_u64_be(sb: inout strbuf, v: u64) {
    push_u32_be(&sb, u32.truncate(v >> 32))
    push_u32_be(&sb, u32.truncate(v))
}

/// The two bytes at `at`, little-endian; out of range panics.
pub fn u16_le(s: string, at: size) -> u16 {
    return u16(s[at]) | (u16(s[at + 1]) << 8)
}

/// The two bytes at `at`, big-endian; out of range panics.
pub fn u16_be(s: string, at: size) -> u16 {
    return (u16(s[at]) << 8) | u16(s[at + 1])
}

/// The four bytes at `at`, little-endian; out of range panics.
pub fn u32_le(s: string, at: size) -> u32 {
    return u32(u16_le(s, at)) | (u32(u16_le(s, at + 2)) << 16)
}

/// The four bytes at `at`, big-endian; out of range panics.
pub fn u32_be(s: string, at: size) -> u32 {
    return (u32(u16_be(s, at)) << 16) | u32(u16_be(s, at + 2))
}

/// The eight bytes at `at`, little-endian; out of range panics.
pub fn u64_le(s: string, at: size) -> u64 {
    return u64(u32_le(s, at)) | (u64(u32_le(s, at + 4)) << 32)
}

/// The eight bytes at `at`, big-endian; out of range panics.
pub fn u64_be(s: string, at: size) -> u64 {
    return (u64(u32_be(s, at)) << 32) | u64(u32_be(s, at + 4))
}
