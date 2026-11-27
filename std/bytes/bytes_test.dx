@test fn strings_in_and_out() {
    mut block: [16]u8 = [16]u8{}
    from_string(&block[3..], "hello")
    from_string(&block[..], "")
    assert(block[2] == 0 && block[3] == 104 && block[7] == 111 && block[8] == 0, "from_string writes its bytes and no more")
    assert(to_string(block[3..8]) == "hello" && to_string(block[0..0]) == "", "to_string")
    from_string(&block[11..16], "world")
    assert(to_string(block[11..]) == "world", "a string that fills the view exactly")
    mut list = List[u8]()
    list.push(97)
    list.push(98)
    list.push(99)
    assert(to_string(list) == "abc", "a list of bytes")
}

@test fn equal_and_index_of() {
    let a: [6]u8 = [1, 2, 3, 1, 2, 4]
    let b: [3]u8 = [1, 2, 4]
    let none: [0]u8 = []
    assert(equal(a[3..], b) && !equal(a[0..3], b) && !equal(a, b) && equal(none, a[2..2]), "equal")
    assert((index_of(a, b) or 99) == 3 && (index_of(a, a[0..2]) or 99) == 0, "index_of finds the first")
    assert((index_of(a, none) or 99) == 0 && (index_of(none, none) or 99) == 0, "an empty needle is at 0")
    assert(index_of(b, a) == None && index_of(none, b) == None && index_of(a[0..5], b) == None, "a needle that is not there")
    assert((index_of(a, a[5..]) or 99) == 5, "a needle at the very end")
}

@test fn common_prefix_at_every_length() {
    // Two buffers equal up to k, for every k around the word size,
    // compared at every view length: never more than the shorter one.
    for k in 0..size(40) {
        mut x: [40]u8 = [40]u8{}
        mut y: [40]u8 = [40]u8{}
        for i in 0..size(40) {
            x[i] = u8.truncate(i * 31 + 5)
            y[i] = x[i]
        }
        y[k] = x[k] ^ 0x80
        for n in 0..size(41) {
            let want = if k < n { k } else { n }
            assert(common_prefix(x[0..n], y[0..n]) == want, f"differ at {k}, {n} long")
            assert(common_prefix(x[0..n], y) == want && common_prefix(x, y[0..n]) == want, f"differ at {k}, one side {n} long")
        }
    }
    let same: [9]u8 = [7, 7, 7, 7, 7, 7, 7, 7, 7]
    assert(common_prefix(same, same) == 9 && common_prefix(same[1..], same[0..8]) == 8, "equal all the way")
}
