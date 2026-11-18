import "strings"

@test fn known_vectors() {
    assert(hex_sum("") == "da39a3ee5e6b4b0d3255bfef95601890afd80709", hex_sum(""))
    assert(hex_sum("abc") == "a9993e364706816aba3e25717850c26c9cd0d89d", hex_sum("abc"))
    assert(hex_sum("abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq") == "84983e441c3bd26ebaae4aa1f95129e5e54670f1", "two blocks")
    assert(hex_sum(strings.repeat("a", 1000000)) == "34aa973cd4c4daa4f61eeb2bdbad27316534016f", "a million a's")
    var h = new()
    h.update("ab")
    h.update("c")
    assert(h.hex_sum() == hex_sum("abc") && sum("abc").len() == 20, "streamed")
}
