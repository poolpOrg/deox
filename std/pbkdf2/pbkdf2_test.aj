import "blake3"
import "hash"
import "hex"
import "hmac"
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

fn rfc_case[H: hash.Hash + copyable](h: H, c: Rfc, i: size) {
    let key = must(derive(h, unhex(c.password), unhex(c.salt), c.iterations, c.n))
    assert(hex.encode(key) == c.key, f"RFC case {i}, {c.iterations} iterations: {hex.encode(key)}")
}

// RFC 6070 over HMAC-SHA1, and RFC 7914 section 11 over HMAC-SHA256.
@test fn rfc_cases() {
    for i in 0..rfc.len() {
        if rfc[i].hash == "sha1" { rfc_case(sha1.hash, rfc[i], i) } else { rfc_case(sha256.hash, rfc[i], i) }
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

// The SHA-256 of the keys over the lengths vectors_test.aj lists.
fn grid[H: hash.Hash + copyable](h: H, data: string) -> string {
    let hlen = h.digest_size()
    let block = h.block_size()
    let passwords = [0, 1, block - 1, block, block + 1, 2 * block + 3]
    let salts: [3]size = [0, 8, 100]
    let counts: [4]size = [1, 2, 3, 10]
    let outs = [1, hlen - 1, hlen, hlen + 1, 2 * hlen + 5]
    var acc = sha256.new()
    // One loop over every combination, and not four nested ones: the C
    // compiler unrolls nested loops over small arrays into hundreds of
    // copies of the body.
    for i in 0..passwords.len() * salts.len() * counts.len() * outs.len() {
        let n = outs[i % 5]
        let c = counts[i / 5 % 4]
        let s = salts[i / 20 % 3]
        let p = passwords[i / 60]
        let key = must(derive(h, data[1000..1000 + p], data[2000..2000 + s], c, n))
        assert(key.len() == n, "the length asked for")
        acc.update(key)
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
    assert(got == expected(name), f"PBKDF2-HMAC over {name}: the grid is {got}")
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

fn is_error(r: Result[string, Error], want: string) -> bool {
    return match r {
        Ok(_)  => false
        Err(e) => strings.contains(e.message(), want)
    }
}

@test fn requests_out_of_range_are_errors() {
    assert(is_error(derive(sha256.hash, "password", "salt", 0, 32), "iteration count is zero"), "no iterations")
    assert(is_error(derive(sha256.hash, "password", "salt", 1, 0), "zero bytes"), "no output")
    assert(is_error(derive(sha256.hash, "password", "salt", 0, 0), "iteration count is zero"), "neither")
    // One byte past 2^32 - 1 digests: refused before any work is done.
    let limit: size = 0xFFFF_FFFF * 32
    match derive(sha256.hash, "password", "salt", 1, limit + 1) {
        Ok(_)  => panic("past the limit")
        Err(OutputTooLong(asked, max)) => assert(asked == limit + 1 && max == limit, "the limit for SHA-256")
        Err(e) => panic(e.message())
    }
    assert(is_error(derive(sha1.hash, "password", "salt", 1000000, 0xFFFF_FFFF * 20 + 1), "85899345900"), "the limit for SHA-1")
    assert(must(derive(sha256.hash, "", "", 1, 1)).len() == 1, "an empty password and salt are allowed")
}

@test fn what_the_key_depends_on() {
    let h = sha256.hash
    let a = must(derive(h, "password", "salt", 50, 40))
    assert(must(derive(h, "password", "salt", 50, 40)) == a, "the same inputs, the same key")
    assert(must(derive(h, "password", "salt", 50, 32)) == a[..32], "a shorter key is a prefix")
    assert(must(derive(h, "Password", "salt", 50, 40)) != a, "the password counts")
    assert(must(derive(h, "password", "Salt", 50, 40)) != a, "the salt counts")
    assert(must(derive(h, "password", "salt", 51, 40)) != a, "the count counts")
    assert(must(derive(h, "passwords", "alt", 50, 40)) != a, "the password and the salt are apart")
    assert(must(derive(sha512.hash, "password", "salt", 50, 40)) != a, "the hash counts")
    // One iteration and one block is HMAC(password, salt | 00 00 00 01).
    assert(must(derive(h, "password", "salt", 1, 32)) == hmac.sum(h, "password", "salt\x00\x00\x00\x01"), "the first block")
    assert(must(derive(h, "password", "salt", 1, 64))[32..] == hmac.sum(h, "password", "salt\x00\x00\x00\x02"), "the second block")
    // Any Hash will do, BLAKE3's included.
    let b = must(derive(blake3.hash, "password", "salt", 3, 50))
    assert(b.len() == 50 && b[..32] != a[..32], "over BLAKE3")
    assert(must(derive(blake3.hash, "password", "salt", 1, 32)) == hmac.sum(blake3.hash, "password", "salt\x00\x00\x00\x01"), "over BLAKE3, the first block")
}

@bench fn sha256_1000_iterations(n: int) {
    for _ in 0..n { discard derive(sha256.hash, "password", "salt", 1000, 32) }
}

@bench fn sha512_1000_iterations(n: int) {
    for _ in 0..n { discard derive(sha512.hash, "password", "salt", 1000, 64) }
}
