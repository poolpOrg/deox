import "hex"
import "io"
import "strings"

// The bytes of a field of a vector line.
fn unhex(s: string) -> string {
    if s == "-" { return "" }
    return hex.decode(s) or panic(f"a vector is not hex: {s}")
}

// n bytes that depend on the seed, the same on every run.
fn noise(seed: u64, n: size) -> string {
    mut x = seed * 2 + 1
    mut sb = strbuf()
    for _ in 0..n {
        x = u64.wrapping_mul(x, 6364136223846793005)
        x = u64.wrapping_add(x, 1442695040888963407)
        sb.push_byte(u8.truncate(x >> 56))
    }
    return sb.into_string()
}

fn tag_of(key: string, msg: string) -> string {
    return sum(key, msg) or panic("the key is 32 bytes")
}

fn mac(key: string) -> Mac {
    return new(key) or panic("the key is 32 bytes")
}

fn check(name: string, lines: []string) {
    for i in 0..lines.len() {
        let f = strings.split(lines[i], " ")
        let key = unhex(f[0])
        let msg = unhex(f[1])
        let want = unhex(f[2])
        let got = tag_of(key, msg)
        assert(got == want, f"{name} vector {i}: {hex.encode(got)}, not {f[2]}")
        assert(verify(key, msg, want) or false, f"{name} vector {i} does not verify")
        // A byte at a time, which sends every block through the buffer.
        mut m = mac(key)
        for j in 0..msg.len() { m.update(msg[j..j + 1]) }
        assert(m.sum() == want, f"{name} vector {i}, a byte at a time")
    }
}

@test fn rfc_vectors_agree() {
    check("RFC 8439", rfc_vectors)
    assert(tag_of(unhex("85d6be7857556d337f4452fe42d506a80103808afb0db2fd4abff6af4149f51b"), "Cryptographic Forum Research Group") ==
        unhex(strings.split(rfc_vectors[0], " ")[2]), "the first vector is RFC 8439 §2.5.2")
}

// The accumulator at the modulus, just below it and just above it, and
// at its multiples: where a missing carry or a wrong last reduction
// shows.
@test fn edge_vectors_agree() {
    check("edge", edge_vectors)
}

// Every way of cutting a message of several blocks in two, with an
// empty piece at the cut.
@test fn every_split_gives_the_same_tag() {
    let key = noise(1, 32)
    for n in 0..size(100) {
        let msg = noise(u64(n) + 2, n)
        let whole = tag_of(key, msg)
        for cut in 0..n + 1 {
            mut m = mac(key)
            m.update(msg[..cut])
            m.update("")
            m.update(msg[cut..])
            assert(m.sum() == whole, f"{n} bytes cut at {cut}")
        }
    }
}

@test fn pieces_of_uneven_sizes() {
    let key = noise(3, 32)
    let msg = noise(4, 100003)
    let whole = tag_of(key, msg)
    mut m = mac(key)
    mut at: size = 0
    mut step: size = 1
    while at < msg.len() {
        let end = if at + step > msg.len() { msg.len() } else { at + step }
        m.update(msg[at..end])
        at = end
        step = step * 5 % 83 + 1
    }
    assert(m.sum() == whole, "a hundred kilobytes in pieces")
}

fn feed[W: io.Writer](w: inout W, data: string) -> Result[(), io.Error] {
    w.write(data[..data.len() / 3])?
    return w.write(data[data.len() / 3..])
}

@test fn sum_leaves_the_state_alone() {
    let key = noise(5, 32)
    let msg = noise(6, 77)
    mut m = mac(key)
    m.update(msg[..40])
    let early = m.sum()
    assert(early == tag_of(key, msg[..40]), "the tag of the first part")
    assert(m.sum() == early, "sum twice")
    m.update(msg[40..])
    assert(m.sum() == tag_of(key, msg), "more can follow a sum")
    mut w = mac(key)
    feed(&w, msg) or panic("a Mac never fails to write")
    assert(w.sum() == tag_of(key, msg), "through io.Writer")
    assert(tag_of(key, msg).len() == tag_size, "a tag is 16 bytes")
}

// Messages of all ones under a key of all ones: r and every block at
// their largest, over enough blocks for any lost carry to show. The
// tags were computed twice, with Python's integers straight from the
// definition and by OpenSSL through Python's cryptography module, which
// agreed.
@test fn all_ones() {
    let ff = strings.repeat("\xff", 32)
    let cases: [12]string = [
        "0 ffffffffffffffffffffffffffffffff",
        "1 23feffef23f8ffef23f8ffef23f8ffef",
        "15 fbff27e6030028e6030028e6030028ee",
        "16 fbffff17faffff17faffff17faffff17",
        "17 7cfe7ff768f81f2763f8bf565df85f86",
        "32 5400801f3f00204f3900c07e330060ae",
        "48 5efc6a6b51fcec4c787c5075997c95e4",
        "64 900fe32bc15fa8d7bca8efe4c7e37eb1",
        "255 c80cb43844f387946e5aa6085bdf67da",
        "256 c30c8c6a3af35fc6645a7e3a51df3f04",
        "1024 25d4926a53bb480da228ec61e0a31a38",
        "4096 2827279b4c1d3e6b93286238199e131a",
    ]
    for i in 0..cases.len() {
        let f = strings.split(cases[i], " ")
        let n = size(strings.parse_int(f[0]) or panic("a length"))
        let msg = strings.repeat("\xff", n)
        assert(hex.encode(tag_of(ff, msg)) == f[1], f"{n} bytes of ones: {hex.encode(tag_of(ff, msg))}")
        mut m = mac(ff)
        for j in 0..n { m.update(msg[j..j + 1]) }
        assert(hex.encode(m.sum()) == f[1], f"{n} bytes of ones, a byte at a time")
    }
}

@test fn verify_rejects_what_is_not_the_tag() {
    let key = noise(7, 32)
    let msg = noise(8, 50)
    let tag = tag_of(key, msg)
    assert(verify(key, msg, tag) or false, "the tag verifies")
    for i in 0..8 * tag_size {
        mut t = strbuf()
        for j in 0..tag_size { t.push_byte(if j == i / 8 { tag[j] ^ (u8(1) << u8(i % 8)) } else { tag[j] }) }
        assert(!(verify(key, msg, t.into_string()) or true), f"bit {i} of the tag flipped")
    }
    assert(!(verify(key, msg, tag[..15]) or true), "a tag cut short")
    assert(!(verify(key, msg, tag + "\x00") or true), "a tag with a byte added")
    assert(!(verify(key, msg, "") or true), "no tag")
    assert(!(verify(key, msg + "x", tag) or true), "another message")
    assert(!(verify(noise(9, 32), msg, tag) or true), "another key")
}

@test fn a_key_is_32_bytes() {
    let lengths: [5]size = [0, 16, 31, 33, 64]
    for i in 0..lengths.len() {
        let n = lengths[i]
        match sum(noise(10, n), "msg") {
            Err(KeyLength(got)) => assert(got == n, "the key length is reported")
            Ok(_)               => panic(f"a key of {n} bytes must be KeyLength")
        }
        match new(noise(10, n)) {
            Err(KeyLength(_)) => { }
            Ok(_)             => panic(f"a key of {n} bytes must be KeyLength")
        }
        match verify(noise(10, n), "msg", "0123456789abcdef") {
            Err(KeyLength(_)) => { }
            Ok(_)             => panic(f"a key of {n} bytes must be KeyLength")
        }
    }
    assert(Error.KeyLength(got: 5).message() == "a Poly1305 key is 32 bytes, not 5", "the message of KeyLength")
}

@bench fn sum_64k(n: int) {
    let key = noise(11, 32)
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sum(key, data) }
}

@bench fn sum_64(n: int) {
    let key = noise(11, 32)
    let data = strings.repeat("x", 64)
    for _ in 0..n { discard sum(key, data) }
}
