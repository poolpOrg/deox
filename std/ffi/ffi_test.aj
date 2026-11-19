extern "c" fn strlen(s: *c_char) -> c_size_t
extern "c" fn abs(x: c_int) -> c_int
extern "c" fn memcpy(dst: *c_void, src: *c_void, n: size) -> *c_void

@test fn cstring_round_trip() {
    let c = to_cstring("hello, C")
    unsafe {
        assert(strlen(c.ptr()) == c_size_t(8), "strlen sees the NUL after eight bytes")
        assert(from_cstring(c.ptr()) == "hello, C", "the bytes come back")
    }
    let empty = to_cstring("")
    unsafe {
        assert(from_cstring(empty.ptr()) == "", "an empty string is a lone NUL")
    }
}

@test fn c_types_convert() {
    unsafe {
        assert(abs(c_int(-42)) == c_int(42), "a c_int crosses the call")
    }
    assert(int(c_long(1 << 40)) == 1 << 40, "long is 64 bits on every target")
    assert(c_uchar(200) > c_uchar(127), "c_uchar is unsigned")
}

@test fn pointer_casts() {
    var src = [4]c_int{ 1, 2, 3, 4 }
    var dst = [4]c_int{}
    unsafe {
        discard memcpy(as_void[c_int](&dst[0]), as_void[c_int](&src[0]), 16)
        let p = as_ptr[c_int](as_void[c_int](&dst[0]))
        assert(*p == c_int(1), "a pointer survives the trip through void")
    }
    assert(dst[3] == c_int(4), "memcpy wrote through the pointer")
}

@test fn buffers_cross_without_a_nul() {
    let s = "ab\x00cd"
    var dst = [8]c_uchar{}
    unsafe {
        discard memcpy(as_void[c_uchar](&dst[0]), string_data(s), s.len())
        assert(string_from(as_void[c_uchar](&dst[0]), 5) == s, "five bytes back, the NUL among them")
        assert(string_from(string_data(s[3..]), 2) == "cd", "a slice's data starts at the slice")
        assert(string_from(as_void[c_uchar](&dst[0]), 0) == "", "no bytes is the empty string")
    }
    assert(dst[2] == c_uchar(0) && dst[4] == c_uchar(100), "memcpy read the string's bytes")
}
