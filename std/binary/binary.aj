// Fixed-width integers as bytes, little- and big-endian: appended to
// a strbuf, read from a string at an offset, read from and written to
// a slice of bytes. Each is one unaligned load or store, with one
// bounds check.
//
//   binary.push_u32_be(&sb, 0xCAFEBABE)
//   let n = binary.u32_be(header, 4)
//   binary.put_u64_le(&block[8..16], 0, counter)

/// Appends v to sb as two bytes, least significant first.
@builtin pub fn push_u16_le(sb: inout strbuf, v: u16)
/// Appends v to sb as two bytes, most significant first.
@builtin pub fn push_u16_be(sb: inout strbuf, v: u16)
/// Appends v to sb as four bytes, least significant first.
@builtin pub fn push_u32_le(sb: inout strbuf, v: u32)
/// Appends v to sb as four bytes, most significant first.
@builtin pub fn push_u32_be(sb: inout strbuf, v: u32)
/// Appends v to sb as eight bytes, least significant first.
@builtin pub fn push_u64_le(sb: inout strbuf, v: u64)
/// Appends v to sb as eight bytes, most significant first.
@builtin pub fn push_u64_be(sb: inout strbuf, v: u64)

/// The two bytes at `at`, little-endian; out of range panics.
@builtin pub fn u16_le(s: string, at: size) -> u16
/// The two bytes at `at`, big-endian; out of range panics.
@builtin pub fn u16_be(s: string, at: size) -> u16
/// The four bytes at `at`, little-endian; out of range panics.
@builtin pub fn u32_le(s: string, at: size) -> u32
/// The four bytes at `at`, big-endian; out of range panics.
@builtin pub fn u32_be(s: string, at: size) -> u32
/// The eight bytes at `at`, little-endian; out of range panics.
@builtin pub fn u64_le(s: string, at: size) -> u64
/// The eight bytes at `at`, big-endian; out of range panics.
@builtin pub fn u64_be(s: string, at: size) -> u64

/// The two bytes at `at` of xs, little-endian; out of range panics.
@builtin pub fn get_u16_le(xs: []u8, at: size) -> u16
/// The two bytes at `at` of xs, big-endian; out of range panics.
@builtin pub fn get_u16_be(xs: []u8, at: size) -> u16
/// The four bytes at `at` of xs, little-endian; out of range panics.
@builtin pub fn get_u32_le(xs: []u8, at: size) -> u32
/// The four bytes at `at` of xs, big-endian; out of range panics.
@builtin pub fn get_u32_be(xs: []u8, at: size) -> u32
/// The eight bytes at `at` of xs, little-endian; out of range panics.
@builtin pub fn get_u64_le(xs: []u8, at: size) -> u64
/// The eight bytes at `at` of xs, big-endian; out of range panics.
@builtin pub fn get_u64_be(xs: []u8, at: size) -> u64

/// Writes v at `at` of xs as two bytes, least significant first; out
/// of range panics and writes nothing.
@builtin pub fn put_u16_le(xs: inout []u8, at: size, v: u16)
/// Writes v at `at` of xs as two bytes, most significant first; out
/// of range panics and writes nothing.
@builtin pub fn put_u16_be(xs: inout []u8, at: size, v: u16)
/// Writes v at `at` of xs as four bytes, least significant first; out
/// of range panics and writes nothing.
@builtin pub fn put_u32_le(xs: inout []u8, at: size, v: u32)
/// Writes v at `at` of xs as four bytes, most significant first; out
/// of range panics and writes nothing.
@builtin pub fn put_u32_be(xs: inout []u8, at: size, v: u32)
/// Writes v at `at` of xs as eight bytes, least significant first;
/// out of range panics and writes nothing.
@builtin pub fn put_u64_le(xs: inout []u8, at: size, v: u64)
/// Writes v at `at` of xs as eight bytes, most significant first; out
/// of range panics and writes nothing.
@builtin pub fn put_u64_be(xs: inout []u8, at: size, v: u64)
