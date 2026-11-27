import "hex"

@test fn little_and_big_endian() {
    mut sb = strbuf()
    push_u16_le(&sb, 0x0102)
    push_u16_be(&sb, 0x0102)
    push_u32_le(&sb, 0x01020304)
    push_u32_be(&sb, 0x01020304)
    push_u64_le(&sb, 0x0102030405060708)
    push_u64_be(&sb, 0x0102030405060708)
    let s = sb.into_string()
    assert(hex.encode(s) == "0201010204030201010203040807060504030201" + "0102030405060708", hex.encode(s))
    assert(u16_le(s, 0) == 0x0102 && u16_be(s, 2) == 0x0102, "u16 back")
    assert(u32_le(s, 4) == 0x01020304 && u32_be(s, 8) == 0x01020304, "u32 back")
    assert(u64_le(s, 12) == 0x0102030405060708 && u64_be(s, 20) == 0x0102030405060708, "u64 back")
    assert(s.len() == 28, "28 bytes in all")
}

@test fn every_offset_of_a_string_and_a_slice() {
    // Unaligned on purpose: a word is read and written at every
    // offset, against the bytes one by one.
    mut sb = strbuf()
    for i in 0..size(40) { sb.push_byte(u8.truncate(i * 37 + 11)) }
    let s = sb.into_string()
    mut xs: [40]u8 = [40]u8{}
    for i in 0..size(40) { xs[i] = s[i] }
    for at in 0..size(33) {
        mut le: u64 = 0
        mut be: u64 = 0
        for k in 0..size(8) {
            le = le | u64(s[at + k]) << u64(8 * k)
            be = be << 8 | u64(s[at + k])
        }
        assert(u64_le(s, at) == le && u64_be(s, at) == be, f"u64 at {at}")
        assert(u32_le(s, at) == u32.truncate(le) && u32_be(s, at) == u32.truncate(be >> 32), f"u32 at {at}")
        assert(u16_le(s, at) == u16.truncate(le) && u16_be(s, at) == u16.truncate(be >> 48), f"u16 at {at}")
        assert(get_u64_le(xs, at) == le && get_u64_be(xs, at) == be, f"slice u64 at {at}")
        assert(get_u32_le(xs, at) == u32.truncate(le) && get_u32_be(xs, at) == u32.truncate(be >> 32), f"slice u32 at {at}")
        assert(get_u16_le(xs, at) == u16.truncate(le) && get_u16_be(xs, at) == u16.truncate(be >> 48), f"slice u16 at {at}")
        mut out: [40]u8 = [40]u8{}
        put_u64_le(&out[..], at, le)
        assert(get_u64_le(out, at) == le && out[at] == s[at] && out[at + 7] == s[at + 7], f"put u64 le at {at}")
        put_u64_be(&out[..], at, be)
        assert(out[at] == s[at] && out[at + 7] == s[at + 7], f"put u64 be at {at}")
        put_u32_le(&out[..], at, 0x01020304)
        put_u16_be(&out[..], at + 4, 0x0506)
        assert(out[at] == 4 && out[at + 3] == 1 && out[at + 4] == 5 && out[at + 5] == 6, f"put u32 and u16 at {at}")
        put_u32_be(&out[..], at, 0x01020304)
        put_u16_le(&out[..], at + 4, 0x0506)
        assert(out[at] == 1 && out[at + 3] == 4 && out[at + 4] == 6 && out[at + 5] == 5, f"put the other way at {at}")
        if at > 0 { assert(out[at - 1] == 0, f"nothing before {at}") }
    }
    // The last word of a string and of a view end exactly at the end.
    assert(u16_le(s[38..], 0) == u16(s[38]) | u16(s[39]) << 8, "the last two bytes")
    assert(get_u32_le(xs[36..], 0) == u32_le(s, 36), "the last four bytes of a view")
}
