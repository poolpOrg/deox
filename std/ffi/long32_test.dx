@build(os == "windows")

extern "c" fn labs(x: c_long) -> c_long

@test fn c_long_is_32_bits() {
    unsafe {
        assert(labs(c_long(-2147483647)) == c_long(2147483647), "a c_long crosses the call")
    }
    assert(int(c_ulong(4294967295)) == 4294967295, "unsigned long holds 32 bits")
}
