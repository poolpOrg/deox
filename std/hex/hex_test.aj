@test fn round_trip() {
    assert(encode("hello") == "68656c6c6f", encode("hello"))
    assert(encode("") == "", "empty")
    assert((decode("68656C6C6F") or "") == "hello", "decode in upper case")
    assert((decode("abc") or "odd") == "odd" && (decode("zz") or "bad") == "bad", "refusals")
    var all = strbuf()
    for i in 0..256 { all.push_byte(u8(i)) }
    let bytes = all.into_string()
    assert((decode(encode(bytes)) or "") == bytes, "every byte value survives")
}
