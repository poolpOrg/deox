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

@test fn of_tells_keys_of_every_shape_apart() {
    // Not one collision among a few thousand keys of each shape: with
    // 64 bits a single one would be a broken hash, whatever the key.
    var seen = Set[u64]()
    for i in 0..2000 { seen.insert(of(i)) }
    for i in 1..2001 { seen.insert(of(i << 32)) }
    for i in 0..2000 { seen.insert(of(f"k{i}")) }
    for i in 0..2000 { seen.insert(of((i, "x"))) }
    for i in 0..2000 { seen.insert(of(("x", i))) }
    assert(seen.len() == 10000, f"{seen.len()} different hashes of 10000 keys")
    // A string is not confused with its halves: what separates two
    // strings in a pair is hashed too.
    assert(of(("ab", "c")) != of(("a", "bc")), "pairs of strings that join to the same text")
    assert(of(("", "abc")) != of(("abc", "")), "an empty string on either side")
    assert(of(u128(1) << 64) != of(u128(0)), "the high half of 128 bits counts")
}

@test fn crc64_known_answers() {
    assert(crc64("") == 0, "of nothing")
    assert(crc64("123456789") == 0x995DC9BBDF1939FA, "the check value of CRC-64/XZ")
    assert(crc64_update(crc64("12345"), "6789") == crc64("123456789"), "in two pieces")
}
