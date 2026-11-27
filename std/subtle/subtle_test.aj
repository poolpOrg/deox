import "strings"

// n bytes of a 32-bit linear congruential generator.
fn noise(n: size, seed: u32) -> string {
    mut sb = strbuf()
    mut x = seed
    for _ in 0..n {
        x = u32.wrapping_add(u32.wrapping_mul(x, 1664525), 1013904223)
        sb.push_byte(u8.truncate(x >> 24))
    }
    return sb.into_string()
}

// s with one bit of one byte flipped.
fn flipped(s: string, at: size, bit: u8) -> string {
    mut sb = strbuf()
    for i in 0..s.len() { sb.push_byte(if i == at { s[i] ^ (u8(1) << bit) } else { s[i] }) }
    return sb.into_string()
}

fn refused(o: Option[string]) -> bool {
    return match o {
        Some(_) => false
        None    => true
    }
}

@test fn equal_is_equality() {
    assert(equal("", ""), "two empty strings")
    assert(!equal("", "a") && !equal("a", ""), "an empty string and another")
    let sizes: [8]size = [1, 2, 15, 16, 17, 32, 64, 100]
    for n in sizes {
        let a = noise(n, 7)
        let same = noise(n, 7)
        assert(equal(a, same), f"{n} equal bytes")
        assert(!equal(a, a[..n - 1]) && !equal(a[..n - 1], a), f"{n} bytes and a prefix")
        assert(!equal(a, a + "\x00"), f"{n} bytes and one more")
        // A difference of any one bit, anywhere, is seen: the first
        // byte, the last, and each in between.
        for at in 0..n {
            for bit in 0..8 {
                let b = flipped(a, at, u8(bit))
                assert(!equal(a, b) && !equal(b, a), f"{n} bytes, bit {bit} of byte {at} flipped")
            }
        }
    }
    // Differences that cancel under addition do not cancel here.
    assert(!equal("\x01\xff", "\xff\x01") && !equal("\x80\x80", "\x00\x00"), "no cancelling")
    assert(equal(strings.repeat("\xff", 1000), strings.repeat("\xff", 1000)), "all ones")
}

@test fn equal_bytes_is_equality() {
    let a: [5]u8 = [1, 2, 3, 4, 5]
    let b: [5]u8 = [1, 2, 3, 4, 5]
    let c: [5]u8 = [1, 2, 3, 4, 4]
    let d: [5]u8 = [129, 2, 3, 4, 5]
    assert(equal_bytes(a, b) && !equal_bytes(a, c) && !equal_bytes(a, d), "arrays")
    assert(equal_bytes(a[..4], c[..4]) && !equal_bytes(a[..4], a), "slices, and lengths")
    assert(equal_bytes(a[..0], c[..0]), "two empty slices")
    mut xs = List[u8]()
    for i in 0..size(5) { xs.push(a[i]) }
    assert(equal_bytes(xs, a) && !equal_bytes(xs, c), "a list")
}

@test fn eq_u64_is_one_or_zero() {
    let values: [9]u64 = [
        0, 1, 2, 0x7FFF_FFFF_FFFF_FFFF, 0x8000_0000_0000_0000, 0x8000_0000_0000_0001,
        0xFFFF_FFFF_FFFF_FFFE, 0xFFFF_FFFF_FFFF_FFFF, 0x0000_0001_0000_0000,
    ]
    for a in values {
        for b in values {
            let want: u64 = if a == b { 1 } else { 0 }
            assert(eq_u64(a, b) == want, f"eq_u64({a}, {b})")
        }
    }
}

@test fn choose_picks_without_mixing() {
    let values: [5]u64 = [0, 1, 0x8000_0000_0000_0000, 0xFFFF_FFFF_FFFF_FFFF, 0x0123_4567_89AB_CDEF]
    for a in values {
        for b in values {
            assert(choose_u64(1, a, b) == a && choose_u64(0, a, b) == b, f"choose_u64 of {a} and {b}")
            assert(choose_u64(eq_u64(a, a), a, b) == a && choose_u64(eq_u64(a, ~a), a, b) == b, "a pick from eq_u64")
        }
    }
    let x = noise(100, 1)
    let y = noise(100, 2)
    assert((choose(1, x, y) or "") == x && (choose(0, x, y) or "") == y, "choose of two strings")
    assert((choose(1, "", "") or "x") == "", "choose of two empty strings")
    assert(refused(choose(1, "ab", "abc")) && refused(choose(0, "", "a")), "choose refuses two lengths")
}

@test fn xor_combines_and_undoes() {
    let x = noise(257, 3)
    let y = noise(257, 4)
    let z = xor(x, y) or panic("the same length")
    assert(z.len() == 257 && z != x && z != y, "xor is neither input")
    assert((xor(z, y) or "") == x && (xor(z, x) or "") == y, "xor twice is the identity")
    for i in 0..z.len() { assert(z[i] == x[i] ^ y[i], f"byte {i}") }
    assert((xor("\x0f\xf0", "\xff\xff") or "") == "\xf0\x0f", "a known answer")
    assert((xor("", "") or "x") == "", "two empty strings")
    assert(refused(xor("a", "ab")) && refused(xor("a", "")), "xor refuses two lengths")
}

@bench fn equal_32_bytes(n: int) {
    let a = noise(32, 5)
    let b = noise(32, 5)
    for _ in 0..n { discard equal(a, b) }
}

struct State {
    words: [4]u64
    held: size
    flag: bool
}

@test fn wipe_zeros_arrays_and_structs() {
    mut key = [32]u8{}
    for i in 0..key.len() { key[i] = u8.truncate(i + 1) }
    wipe(&key)
    for i in 0..key.len() { assert(key[i] == 0, f"byte {i} of a wiped array") }
    mut words: [5]u64 = [1, 2, 3, 4, 0xFFFF_FFFF_FFFF_FFFF]
    wipe(&words)
    for w in words { assert(w == 0, "a word of a wiped array") }
    mut st = State{ words: [9, 8, 7, 6], held: 3, flag: true }
    wipe(&st)
    assert(st.words[0] == 0 && st.words[3] == 0 && st.held == 0 && !st.flag, "a wiped struct")
    mut one: u64 = 77
    wipe(&one)
    assert(one == 0, "a wiped number")
}

@test fn wipe_list_keeps_the_length() {
    mut xs = List[u64]()
    for i in 0..size(100) { xs.push(u64(i) + 1) }
    discard xs.pop()
    wipe_list(&xs)
    assert(xs.len() == 99, "the length is unchanged")
    for x in xs { assert(x == 0, "an element of a wiped list") }
    xs.push(5)
    assert(xs.len() == 100 && xs[99] == 5, "a wiped list is still a list")
    mut empty = List[u8]()
    wipe_list(&empty)
    assert(empty.len() == 0, "an empty list")
}

@test fn wipe_strbuf_keeps_the_length() {
    mut sb = strbuf()
    sb.push("a secret of some length")
    wipe_strbuf(&sb)
    assert(sb.len() == 23, "the length is unchanged")
    for i in 0..sb.len() { assert((sb.get(i) or 1) == 0, "a byte of a wiped strbuf") }
    sb.push_byte('x')
    assert(sb.into_string()[23] == 'x', "a wiped strbuf is still a strbuf")
    mut empty = strbuf()
    wipe_strbuf(&empty)
    assert(empty.len() == 0, "an empty strbuf")
}

@test fn wipe_bytes_zeros_the_view_and_no_more() {
    mut key = [8]u8{ 1, 2, 3, 4, 5, 6, 7, 8 }
    wipe_bytes(&key[2..6])
    assert(key[0] == 1 && key[1] == 2 && key[6] == 7 && key[7] == 8, "bytes outside the view are kept")
    for i in 2..size(6) { assert(key[i] == 0, f"byte {i} of a wiped view") }
    wipe_bytes(&key[..])
    for b in key { assert(b == 0, "a byte of a wiped array") }
    mut buf = List[u8]()
    for i in 0..10 { buf.push(u8(i + 1)) }
    wipe_bytes(&buf[5..])
    assert(buf.len() == 10 && buf[4] == 5 && buf[5] == 0 && buf[9] == 0, "the tail of a list")
    wipe_bytes(&buf[0..0])
    assert(buf[0] == 1, "an empty view wipes nothing")
}
