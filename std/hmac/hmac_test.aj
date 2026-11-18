import "strings"

@test fn rfc_vectors() {
    let key = strings.repeat("\x0b", 20)
    assert(sha256_hex(key, "Hi There") == "b0344c61d8db38535ca8afceaf0bf12b881dc200c9833da726e9376c2e32cff7", sha256_hex(key, "Hi There"))
    assert(sha256_hex("Jefe", "what do ya want for nothing?") == "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843", "RFC 4231 case 2")
    let long_key = strings.repeat("\xaa", 131)
    assert(sha256_hex(long_key, "Test Using Larger Than Block-Size Key - Hash Key First") == "60e431591ee0b67f0d8a26aacbf5b77f8e0bc6213728c5140546040f0ee37f54", "a key longer than a block is hashed first")
    assert(sha1_hex(key, "Hi There") == "b617318655057264e28bc0b6fb378c8ef146be00", sha1_hex(key, "Hi There"))
    assert(sha1_hex("Jefe", "what do ya want for nothing?") == "effcdf6ae5eb2fa2d27416d5f184df9c259a7c79", "RFC 2202 case 2")
    assert(sha256("k", "m").len() == 32 && sha1("k", "m").len() == 20, "raw sizes")
}

@test fn compares_tags() {
    let a = sha256("key", "message")
    assert(equal(a, sha256("key", "message")), "same")
    assert(!equal(a, sha256("key", "message!")), "different")
    assert(!equal(a, a[..31]), "different length")
}
