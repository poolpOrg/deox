@build(os != "windows")

@test fn c_long_is_64_bits() {
    assert(int(c_long(1 << 40)) == 1 << 40, "long is 64 bits on every system but Windows")
}
