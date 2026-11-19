struct Pair {
    a: u32
    b: u16
}

@test fn fill_sets_every_element() {
    var bytes: [9]u8 = [9]u8{}
    fill(&bytes[1..8], 0xAB)
    assert(bytes[0] == 0 && bytes[1] == 0xAB && bytes[7] == 0xAB && bytes[8] == 0, "bytes, inside the view only")
    var words: [5]u64 = [5]u64{}
    fill(&words[..], 0x0102030405060708)
    for w in words { assert(w == 0x0102030405060708, "words") }
    fill(&words[2..2], 9)
    assert(words[2] == 0x0102030405060708, "an empty view writes nothing")
    var list = List.filled(4, false)
    fill(&list[..], true)
    assert(list[0] && list[3], "a list of bools")
    var pairs: [3]Pair = [Pair{ a: 0, b: 0 }, Pair{ a: 0, b: 0 }, Pair{ a: 0, b: 0 }]
    fill(&pairs[..], Pair{ a: 70000, b: 9 })
    assert(pairs[0].a == 70000 && pairs[2].b == 9, "structs of numbers")
}

@test fn copy_moves_elements() {
    var dst: [6]u32 = [6]u32{}
    let src: [3]u32 = [10, 20, 30]
    copy(&dst[2..], src)
    assert(dst[1] == 0 && dst[2] == 10 && dst[4] == 30 && dst[5] == 0, "into the start of the view")
    copy(&dst[0..3], src)
    assert(dst[0] == 10 && dst[2] == 30 && dst[3] == 20, "a view exactly as long")
    copy(&dst[..], src[1..1])
    assert(dst[0] == 10, "nothing from an empty source")
    var out = List.filled(3, u8(0))
    let text: [3]u8 = [120, 121, 122]
    copy(&out[..], text)
    assert(out[0] == 120 && out[2] == 122, "into a list")
}
