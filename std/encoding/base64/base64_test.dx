@test fn known_vectors() {
    assert(encode("") == "" && encode("f") == "Zg==" && encode("fo") == "Zm8=" && encode("foo") == "Zm9v", "short inputs")
    assert(encode("foob") == "Zm9vYg==" && encode("fooba") == "Zm9vYmE=" && encode("foobar") == "Zm9vYmFy", "longer inputs")
    assert((decode("Zm9vYmFy") or "") == "foobar" && (decode("Zg==") or "") == "f" && (decode("") or "x") == "", "decoding")
    assert((decode("Zg=") or "bad") == "bad" && (decode("Z===") or "bad") == "bad" && (decode("Zg==Zg==") or "bad") == "bad" && (decode("Zm!v") or "bad") == "bad", "refusals")
    mut all = strbuf()
    for i in 0..256 { all.push_byte(u8(i)) }
    let bytes = all.into_string()
    assert((decode(encode(bytes)) or "") == bytes, "every byte value survives")
}
