import "blake3"
import "hash"
import "hex"
import "io"
import "md5"
import s1 "sha1"
import s256 "sha256"
import "sha3"
import "sha512"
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

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("the vector is hex")
}

@test fn rfc4231_cases() {
    for i in 0..rfc4231.len() {
        let key = unhex(rfc4231[i].key)
        let msg = unhex(rfc4231[i].msg)
        assert(hex_sum(s256.hash224, key, msg) == rfc4231[i].sha224, f"HMAC-SHA224, case {i}")
        assert(hex_sum(s256.hash, key, msg) == rfc4231[i].sha256, f"HMAC-SHA256, case {i}")
        assert(hex_sum(sha512.hash384, key, msg) == rfc4231[i].sha384, f"HMAC-SHA384, case {i}")
        assert(hex_sum(sha512.hash, key, msg) == rfc4231[i].sha512, f"HMAC-SHA512, case {i}")
        assert(sha256(key, msg) == sum(s256.hash, key, msg), "hmac.sha256 is HMAC over sha256.hash")
        assert(verify(sha512.hash, key, msg, unhex(rfc4231[i].sha512)), "verify accepts the tag")
        assert(!verify(sha512.hash, key, msg, unhex(rfc4231[i].sha384)), "and refuses another")
    }
    // Case 5: the tag is cut to 128 bits, which the caller does.
    let key = strings.repeat("\x0c", 20)
    assert(hex.encode(sum(s256.hash, key, "Test With Truncation")[..16]) == truncated_sha256, "HMAC-SHA256 truncated")
    assert(hex.encode(sum(sha512.hash, key, "Test With Truncation")[..16]) == truncated_sha512, "HMAC-SHA512 truncated")
}

@test fn rfc2202_cases() {
    for i in 0..rfc2202_md5.len() {
        let c = rfc2202_md5[i]
        assert(hex_sum(md5.hash, unhex(c.key), unhex(c.msg)) == c.tag, f"HMAC-MD5, case {i}")
    }
    for i in 0..rfc2202_sha1.len() {
        let c = rfc2202_sha1[i]
        assert(hex_sum(s1.hash, unhex(c.key), unhex(c.msg)) == c.tag, f"HMAC-SHA1, case {i}")
        assert(sha1(unhex(c.key), unhex(c.msg)) == unhex(c.tag), "hmac.sha1 is HMAC over sha1.hash")
    }
}

// The test input: n bytes of a 32-bit linear congruential generator,
// the same that the script behind vectors_test.aj runs.
fn input(n: size) -> string {
    var sb = strbuf()
    var x: u32 = 0x20261119
    for _ in 0..n {
        x = u32.wrapping_add(u32.wrapping_mul(x, 1664525), 1013904223)
        sb.push_byte(u8.truncate(x >> 24))
    }
    return sb.into_string()
}

// The SHA-256 of the tags for keys and messages of the six lengths
// around the block of the hash, as vectors_test.aj describes.
fn grid[H: hash.Hash + copyable](h: H, data: string) -> string {
    let block = h.block_size()
    let sizes = [0, 1, block - 1, block, block + 1, 2 * block + 3]
    var acc = s256.new()
    // One loop over every pair, and not two nested ones: the C compiler
    // unrolls nested loops over small arrays into dozens of copies of
    // the body.
    for i in 0..sizes.len() * sizes.len() {
        let k = sizes[i / 6]
        let m = sizes[i % 6]
        let tag = sum(h, data[9000..9000 + k], data[..m])
        assert(tag.len() == h.digest_size(), "a tag is as long as the digest")
        acc.update(tag)
    }
    return acc.hex_sum()
}

fn expected(name: string) -> string {
    for g in grids {
        if g.name == name { return g.digest.copy() }
    }
    panic(f"no grid for {name}")
}

@test fn every_hash_over_keys_and_messages_around_the_block() {
    let data = input(10000)
    assert(grid(md5.hash, data) == expected("md5"), "HMAC-MD5")
    assert(grid(s1.hash, data) == expected("sha1"), "HMAC-SHA1")
    assert(grid(s256.hash224, data) == expected("sha224"), "HMAC-SHA224")
    assert(grid(s256.hash, data) == expected("sha256"), "HMAC-SHA256")
    assert(grid(sha512.hash384, data) == expected("sha384"), "HMAC-SHA384")
    assert(grid(sha512.hash, data) == expected("sha512"), "HMAC-SHA512")
    assert(grid(sha512.hash512_224, data) == expected("sha512_224"), "HMAC-SHA512/224")
    assert(grid(sha512.hash512_256, data) == expected("sha512_256"), "HMAC-SHA512/256")
    assert(grid(sha3.hash224, data) == expected("sha3_224"), "HMAC-SHA3-224")
    assert(grid(sha3.hash, data) == expected("sha3_256"), "HMAC-SHA3-256")
    assert(grid(sha3.hash384, data) == expected("sha3_384"), "HMAC-SHA3-384")
    assert(grid(sha3.hash512, data) == expected("sha3_512"), "HMAC-SHA3-512")
    assert(grid(blake3.hash, data) == expected("blake3"), "HMAC-BLAKE3")
}

// The streaming Mac against the one-shot sum, for one hash: every
// split of a message across two updates, a tag taken mid-stream,
// arrays in and out, and verify.
fn streams[H: hash.Hash + copyable](h: H, name: string) {
    let block = h.block_size()
    let data = input(3 * block + 1)
    let key = data[5..37]
    var raw = List[u8]()
    for i in 0..data.len() { raw.push(data[i]) }
    let keyed = new(h, key)
    assert(keyed.digest_size() == h.digest_size() && keyed.block_size() == block, f"{name}: the sizes")
    for n in 0..data.len() + 1 {
        let whole = sum(h, key, data[..n])
        var step: size = 1
        var at: size = 0
        while at <= n {
            // A Mac kept after new serves any number of messages.
            var m = keyed.copy()
            m.update(data[..at])
            assert(m.sum() == sum(h, key, data[..at]), f"{name}: a tag mid-stream")
            m.update(data[at..n])
            assert(m.sum() == whole, f"{name}: {n} bytes split at {at}")
            at += step
            step = if n < 2 * block { 1 } else { step * 3 % 23 + 1 }
        }
        var m = keyed.copy()
        m.update_bytes(raw[..n / 2])
        m.update(data[n / 2..n])
        var out = [64]u8{}
        for i in 0..size(64) { out[i] = 0xA5 }
        m.sum_into(&out)
        for i in 0..size(64) {
            let want: u8 = if i < whole.len() { whole[i] } else { 0xA5 }
            assert(out[i] == want, f"{name}: byte {i} of sum_into")
        }
        assert(m.hex_sum() == hex.encode(whole), f"{name}: hex_sum")
    }
    var m = new(h, key)
    m.update(data)
    let tag = m.sum()
    assert(m.verify(tag) && verify(h, key, data, tag), f"{name}: verify accepts the tag")
    assert(!m.verify(tag[..tag.len() - 1]), f"{name}: a shorter tag is refused")
    assert(!m.verify(tag + "\x00"), f"{name}: a longer tag is refused")
    assert(!m.verify(""), f"{name}: an empty tag is refused")
    // Every single bit flipped is refused.
    for i in 0..tag.len() {
        for bit in 0..8 {
            var forged = strbuf()
            for j in 0..tag.len() {
                forged.push_byte(if j == i { tag[j] ^ (u8(1) << u8(bit)) } else { tag[j] })
            }
            assert(!m.verify(forged.into_string()), f"{name}: a tag with bit {bit} of byte {i} flipped is refused")
        }
    }
    assert(!verify(h, key + "x", data, tag) && !verify(h, key, data + "x", tag), f"{name}: the key and the message count")
    // A key and its zero-padded form are the same HMAC key, by the
    // construction; a key longer than the block is its digest.
    assert(sum(h, "key", "m") == sum(h, "key\x00\x00", "m"), f"{name}: zero padding of the key")
    var kh = h.copy()
    kh.update(data[..block + 1])
    assert(sum(h, data[..block + 1], "m") == sum(h, kh.sum(), "m"), f"{name}: a long key is hashed first")
}

@test fn the_mac_streams() {
    streams(s256.hash, "HMAC-SHA256")
    streams(sha512.hash384, "HMAC-SHA384")
    streams(sha3.hash512, "HMAC-SHA3-512")
    streams(s1.hash, "HMAC-SHA1")
    streams(blake3.hash, "HMAC-BLAKE3")
}

struct Chunks { data: string, pos: size }

fn (c: inout Chunks) read(max: size) -> Result[string, io.Error] {
    if c.pos >= c.data.len() { return Ok("") }
    var n = if max < 7 { max } else { 7 }
    if c.pos + n > c.data.len() { n = c.data.len() - c.pos }
    let out = c.data[c.pos..c.pos + n].copy()
    c.pos += n
    return Ok(out)
}

@test fn a_reader_copied_into_the_mac() -> Result[(), Error] {
    let text = strings.repeat("The quick brown fox jumps over the lazy dog. ", 50)
    var src = Chunks{ data: text.copy(), pos: 0 }
    var m = new(s256.hash, "key")
    let n = io.copy(&m, &src)?
    assert(n == text.len() && m.sum() == sha256("key", text), "a Reader copied into the Mac")
    return Ok(())
}

@bench fn sha256_64_bytes(n: int) {
    let msg = strings.repeat("x", 64)
    for _ in 0..n { discard sha256("a key of some length", msg) }
}

@bench fn sha256_64_bytes_keyed_once(n: int) {
    let msg = strings.repeat("x", 64)
    let keyed = new(s256.hash, "a key of some length")
    for _ in 0..n {
        var m = keyed.copy()
        m.update(msg)
        discard m.sum()
    }
}

@bench fn sha256_64k(n: int) {
    let msg = strings.repeat("x", 65536)
    for _ in 0..n { discard sha256("a key of some length", msg) }
}

@bench fn sha512_64k(n: int) {
    let msg = strings.repeat("x", 65536)
    for _ in 0..n { discard sum(sha512.hash, "a key of some length", msg) }
}
