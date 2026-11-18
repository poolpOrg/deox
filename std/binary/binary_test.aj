import "hex"

@test fn little_and_big_endian() {
    var sb = strbuf()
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
