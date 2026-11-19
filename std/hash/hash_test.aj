import "strings"

@test fn crc32_known_values() {
    assert(crc32("") == 0, "empty")
    assert(crc32("123456789") == 0xCBF4_3926, "the check value")
    assert(crc32("The quick brown fox jumps over the lazy dog") == 0x414F_A339, "fox")
    assert(crc32("\0\0\0\0") == 0x2144_DF1C, "four zero bytes")
    assert(crc32_update(crc32("1234"), "56789") == crc32("123456789"), "in two pieces")
    assert(crc32_update(0, "") == 0, "nothing more")
}

@test fn adler32_known_values() {
    assert(adler32("") == 1, "empty")
    assert(adler32("Wikipedia") == 0x11E6_0398, "Wikipedia")
    assert(adler32("123456789") == 0x091E_01DE, "digits")
    assert(adler32_update(adler32("Wiki"), "pedia") == adler32("Wikipedia"), "in two pieces")
    // Enough 0xFF bytes to need the remainder inside the loop.
    assert(adler32(strings.repeat("\xff", 100000)) == 0x149A_302C, "a hundred thousand 0xFF")
}

@test fn fnv_vectors() {
    assert(fnv64("") == 0xcbf29ce484222325, f"{fnv64(""):x}")
    assert(fnv64("a") == 0xaf63dc4c8601ec8c, f"{fnv64("a"):x}")
    assert(fnv64("foobar") == 0x85944171f73967e8, f"{fnv64("foobar"):x}")
}

@test fn of_agrees_with_equality() {
    assert(of(42) == of(42) && of("x") == of("x"), "equal values hash equally")
    assert(of(1) != of(2) || of("a") != of("b"), "different values usually differ")
    let p = (1, "one")
    assert(of(p) == of((1, "one")), "tuples")
}
