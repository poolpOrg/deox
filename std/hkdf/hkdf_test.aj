import "blake3"
import "hash"
import "hex"
import "md5"
import "sha1"
import "sha256"
import "sha3"
import "sha512"
import "strings"

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("the vector is hex")
}

fn must(r: Result[string, Error]) -> string {
    return match r {
        Ok(s)  => s.copy()
        Err(e) => panic(e.message())
    }
}

// One case of the RFC over the hash it names: extract, expand, and
// the two in one.
fn rfc_case[H: hash.Hash + copyable](h: H, c: Rfc, i: size) {
    let ikm = unhex(c.ikm)
    let salt = unhex(c.salt)
    let info = unhex(c.info)
    let prk = extract(h, salt, ikm)
    assert(hex.encode(prk) == c.prk, f"RFC 5869 case {i + 1}: the PRK is {hex.encode(prk)}")
    let okm = must(expand(h, prk, info, c.n))
    assert(hex.encode(okm) == c.okm, f"RFC 5869 case {i + 1}: the OKM is {hex.encode(okm)}")
    assert(must(derive(h, ikm, salt, info, c.n)) == okm, f"RFC 5869 case {i + 1}: derive")
}

@test fn rfc5869_cases() {
    for i in 0..rfc5869.len() {
        if rfc5869[i].hash == "sha1" { rfc_case(sha1.hash, rfc5869[i], i) } else { rfc_case(sha256.hash, rfc5869[i], i) }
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

// The SHA-256 of the outputs over the lengths vectors_test.aj lists.
fn grid[H: hash.Hash + copyable](h: H, data: string) -> string {
    let hlen = h.digest_size()
    let keys: [4]size = [1, 22, 80, 200]
    let salts: [4]size = [0, 13, 80, 200]
    let infos: [3]size = [0, 10, 80]
    let outs = [1, hlen - 1, hlen, hlen + 1, 2 * hlen, 5 * hlen + 7, 255 * hlen]
    var acc = sha256.new()
    // One loop over every combination, and not four nested ones: the C
    // compiler unrolls nested loops over small arrays into hundreds of
    // copies of the body.
    for c in 0..keys.len() * salts.len() * infos.len() * outs.len() {
        let n = outs[c % 7]
        let i = infos[c / 7 % 3]
        let s = salts[c / 21 % 4]
        let k = keys[c / 84]
        let okm = must(derive(h, data[1000..1000 + k], data[2000..2000 + s], data[3000..3000 + i], n))
        assert(okm.len() == n, "the length asked for")
        acc.update(okm)
    }
    return acc.hex_sum()
}

fn expected(name: string) -> string {
    for g in grids {
        if g.name == name { return g.digest.copy() }
    }
    panic(f"no grid for {name}")
}

// One hash against its grid. Each hash has a test of its own: the
// derivation is compiled once per hash, and one function that reached
// all nine would be a very large one for the C compiler.
fn check[H: hash.Hash + copyable](h: H, name: string) {
    let got = grid(h, input(4000))
    assert(got == expected(name), f"HKDF over {name}: the grid is {got}")
}

@test fn awkward_lengths_md5() { check(md5.hash, "md5") }
@test fn awkward_lengths_sha1() { check(sha1.hash, "sha1") }
@test fn awkward_lengths_sha224() { check(sha256.hash224, "sha224") }
@test fn awkward_lengths_sha256() { check(sha256.hash, "sha256") }
@test fn awkward_lengths_sha384() { check(sha512.hash384, "sha384") }
@test fn awkward_lengths_sha512() { check(sha512.hash, "sha512") }
@test fn awkward_lengths_sha512_256() { check(sha512.hash512_256, "sha512_256") }
@test fn awkward_lengths_sha3_256() { check(sha3.hash, "sha3_256") }
@test fn awkward_lengths_sha3_512() { check(sha3.hash512, "sha3_512") }

fn too_long(r: Result[string, Error], asked: size, max: size) -> bool {
    return match r {
        Ok(_)                    => false
        Err(OutputTooLong(a, m)) => a == asked && m == max
    }
}

@test fn lengths_out_of_range_are_errors() {
    let prk = extract(sha256.hash, "salt", "secret")
    assert(max_output(sha256.hash) == 8160 && max_output(sha512.hash) == 16320 && max_output(sha1.hash) == 5100, "255 digests")
    assert(must(expand(sha256.hash, prk, "info", 8160)).len() == 8160, "the limit itself is allowed")
    assert(too_long(expand(sha256.hash, prk, "info", 8161), 8161, 8160), "one byte past the limit")
    assert(too_long(derive(sha256.hash, "secret", "salt", "info", 8161), 8161, 8160), "derive checks too")
    assert(too_long(expand(sha512.hash, prk, "", 1 << 40), 1 << 40, 16320), "a length far out of range")
    assert(must(expand(sha256.hash, prk, "info", 0)) == "", "no bytes is an empty key")
    match expand(sha1.hash, prk, "", 5101) {
        Ok(_)  => panic("5101 bytes over SHA-1 is past the limit")
        Err(e) => assert(strings.contains(e.message(), "5101") && strings.contains(e.message(), "5100"), e.message())
    }
}

@test fn what_the_output_depends_on() {
    let h = sha256.hash
    let a = must(derive(h, "input keying material", "salt", "purpose one", 64))
    // A shorter output is a prefix; expand is deterministic.
    assert(must(derive(h, "input keying material", "salt", "purpose one", 20)) == a[..20], "a prefix")
    assert(must(derive(h, "input keying material", "salt", "purpose one", 64)) == a, "the same inputs, the same key")
    // Each input counts, and inputs do not run together.
    assert(must(derive(h, "input keying material", "salt", "purpose two", 64)) != a, "the info counts")
    assert(must(derive(h, "input keying material", "pepper", "purpose one", 64)) != a, "the salt counts")
    assert(must(derive(h, "input keying materiaL", "salt", "purpose one", 64)) != a, "the material counts")
    assert(must(derive(h, "input keying material", "saltpurpose", " one", 64)) != a, "the salt and the info are apart")
    assert(must(derive(sha512.hash512_256, "input keying material", "salt", "purpose one", 64)) != a, "the hash counts")
    // An empty salt is a digest's worth of zeros.
    assert(extract(h, "", "ikm") == extract(h, strings.repeat("\x00", 32), "ikm"), "the empty salt")
    assert(extract(h, "", "ikm").len() == 32 && extract(sha512.hash384, "", "ikm").len() == 48, "a PRK is one digest")
    // derive is extract then expand.
    assert(must(expand(h, extract(h, "salt", "input keying material"), "purpose one", 64)) == a, "the two steps")
    // Any Hash will do, BLAKE3's included.
    let b = must(derive(blake3.hash, "input keying material", "salt", "purpose one", 100))
    assert(b.len() == 100 && b[..32] != a[..32], "over BLAKE3")
    assert(must(expand(blake3.hash, extract(blake3.hash, "salt", "input keying material"), "purpose one", 100)) == b, "over BLAKE3, in two steps")
}

@bench fn derive_32_bytes_sha256(n: int) {
    for _ in 0..n { discard derive(sha256.hash, "input keying material", "salt", "info", 32) }
}
