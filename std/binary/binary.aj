// Fixed-width integers as bytes, little- and big-endian, appended to
// a strbuf or read from a string at an offset.

pub fn push_u16_le(sb: inout strbuf, v: u16) {
    sb.push_byte(u8.truncate(v))
    sb.push_byte(u8.truncate(v >> 8))
}

pub fn push_u16_be(sb: inout strbuf, v: u16) {
    sb.push_byte(u8.truncate(v >> 8))
    sb.push_byte(u8.truncate(v))
}

pub fn push_u32_le(sb: inout strbuf, v: u32) {
    push_u16_le(&sb, u16.truncate(v))
    push_u16_le(&sb, u16.truncate(v >> 16))
}

pub fn push_u32_be(sb: inout strbuf, v: u32) {
    push_u16_be(&sb, u16.truncate(v >> 16))
    push_u16_be(&sb, u16.truncate(v))
}

pub fn push_u64_le(sb: inout strbuf, v: u64) {
    push_u32_le(&sb, u32.truncate(v))
    push_u32_le(&sb, u32.truncate(v >> 32))
}

pub fn push_u64_be(sb: inout strbuf, v: u64) {
    push_u32_be(&sb, u32.truncate(v >> 32))
    push_u32_be(&sb, u32.truncate(v))
}

/// The two bytes at `at`, little-endian; out of range panics.
pub fn u16_le(s: string, at: size) -> u16 {
    return u16(s[at]) | (u16(s[at + 1]) << 8)
}

pub fn u16_be(s: string, at: size) -> u16 {
    return (u16(s[at]) << 8) | u16(s[at + 1])
}

pub fn u32_le(s: string, at: size) -> u32 {
    return u32(u16_le(s, at)) | (u32(u16_le(s, at + 2)) << 16)
}

pub fn u32_be(s: string, at: size) -> u32 {
    return (u32(u16_be(s, at)) << 16) | u32(u16_be(s, at + 2))
}

pub fn u64_le(s: string, at: size) -> u64 {
    return u64(u32_le(s, at)) | (u64(u32_le(s, at + 4)) << 32)
}

pub fn u64_be(s: string, at: size) -> u64 {
    return (u64(u32_be(s, at)) << 32) | u64(u32_be(s, at + 4))
}
