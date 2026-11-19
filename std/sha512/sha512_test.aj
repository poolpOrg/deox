import "hex"
import "io"
import "strings"

// A digest of the first n bytes of the test input.
struct Known {
    n: size
    digest: string
}

// One of the four hashes of the package, and its answers from
// vectors_test.aj.
struct Variant {
    name: string
    fresh: fn() -> Hasher
    size: size
    fips: [5]string
    every: string
    big: string
}

fn variants() -> [4]Variant {
    return [
        Variant{ name: "SHA-512", fresh: new, size: 64, fips: fips512.copy(), every: every512.copy(), big: big512.copy() },
        Variant{ name: "SHA-384", fresh: new384, size: 48, fips: fips384.copy(), every: every384.copy(), big: big384.copy() },
        Variant{ name: "SHA-512/256", fresh: new512_256, size: 32, fips: fips512_256.copy(), every: every512_256.copy(), big: big512_256.copy() },
        Variant{ name: "SHA-512/224", fresh: new512_224, size: 28, fips: fips512_224.copy(), every: every512_224.copy(), big: big512_224.copy() },
    ]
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

let big_size: size = 3 * 1024 * 1024 + 17

fn digest(v: Variant, data: string) -> string {
    let fresh = v.fresh
    var h = fresh()
    h.update(data)
    return h.sum()
}

@test fn fips_examples() {
    let messages = [
        "",
        "abc",
        "abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq",
        "abcdefghbcdefghicdefghijdefghijkefghijklfghijklmghijklmnhijklmnoijklmnopjklmnopqklmnopqrlmnopqrsmnopqrstnopqrstu",
        strings.repeat("a", 1000000),
    ]
    let vs = variants()
    for v in vs {
        for i in 0..messages.len() {
            let got = hex.encode(digest(v, messages[i]))
            assert(got == v.fips[i], f"{v.name} of message {i}: {got}")
        }
    }
    assert(hex_sum("abc") == fips512[1] && hex_sum384("abc") == fips384[1], "the one-shot functions")
    assert(hex_sum512_256("abc") == fips512_256[1] && hex_sum512_224("abc") == fips512_224[1], "the one-shot functions")
    assert(sum("abc").len() == digest_size && sum384("abc").len() == digest_size384, "raw digest sizes")
    assert(sum512_256("abc").len() == digest_size512_256 && sum512_224("abc").len() == digest_size512_224, "raw digest sizes")
    assert(hash.digest_size() == 64 && hash384.digest_size() == 48 && hash.block_size() == block_size, "the descriptors")
    assert(hash512_256.digest_size() == 32 && hash512_224.digest_size() == 28, "the descriptors")
    var h = hash384.copy()
    h.update("abc")
    assert(h.hex_sum() == fips384[1] && hash384.hex_sum() == fips384[0], "a descriptor is a fresh hasher")
}

fn check_lengths(v: Variant, known: []Known, data: string) {
    for k in known {
        let got = hex.encode(digest(v, data[..k.n]))
        assert(got == k.digest, f"{v.name} of {k.n} bytes: {got}")
    }
}

@test fn lengths_around_the_block_and_the_padding() {
    let data = input(400)
    let vs = variants()
    check_lengths(vs[0], lengths512, data)
    check_lengths(vs[1], lengths384, data)
    check_lengths(vs[2], lengths512_256, data)
    check_lengths(vs[3], lengths512_224, data)
}

@test fn every_length_up_to_three_blocks() {
    let data = input(3 * block_size + 1)
    let vs = variants()
    for v in vs {
        let fresh = v.fresh
        var chain = fresh()
        for n in 0..data.len() + 1 {
            let d = digest(v, data[..n])
            assert(d.len() == v.size, "the digest size")
            chain.update(d)
        }
        assert(chain.hex_sum() == v.every, f"{v.name}: the digest of the digests is {chain.hex_sum()}")
    }
}

@test fn megabytes_whole_and_in_pieces() {
    let data = input(big_size)
    let vs = variants()
    for v in vs {
        assert(hex.encode(digest(v, data)) == v.big, f"{v.name} of {big_size} bytes")
        // Pieces of uneven sizes, from one byte to a few thousand.
        let fresh = v.fresh
        var h = fresh()
        var at: size = 0
        var step: size = 1
        while at < data.len() {
            let end = if at + step > data.len() { data.len() } else { at + step }
            h.update(data[at..end])
            at = end
            step = step * 7 % 4099 + 1
        }
        assert(h.hex_sum() == v.big, f"{v.name} of {big_size} bytes in pieces")
    }
}

@test fn every_split_point() {
    let data = input(3 * block_size + 1)
    let vs = variants()
    for v in vs {
        let fresh = v.fresh
        for n in 0..data.len() + 1 {
            let whole = digest(v, data[..n])
            for cut in 0..n + 1 {
                var h = fresh()
                h.update(data[..cut])
                h.update(data[cut..n])
                assert(h.sum() == whole, f"{v.name}: {n} bytes split at {cut}")
            }
        }
    }
}

@test fn sum_does_not_end_the_hash() {
    let data = input(1000)
    let vs = variants()
    for v in vs {
        let fresh = v.fresh
        var h = fresh()
        var at: size = 0
        var step: size = 1
        while at < data.len() {
            let end = if at + step > data.len() { data.len() } else { at + step }
            h.update(data[at..end])
            at = end
            // A sum in the middle changes nothing, taken once or twice.
            assert(h.sum() == digest(v, data[..at]), f"{v.name}: the digest after {at} bytes")
            assert(h.sum() == h.sum(), "sum twice")
            step = step * 3 % 97 + 1
        }
        // A copy goes its own way.
        var fork = h.copy()
        fork.update("!")
        assert(h.sum() == digest(v, data) && fork.sum() == digest(v, data + "!"), f"{v.name}: a copy is independent")
    }
}

@test fn arrays_in_and_out() {
    let data = input(3 * block_size + 1)
    var raw = List[u8]()
    for i in 0..data.len() { raw.push(data[i]) }
    let vs = variants()
    for v in vs {
        let fresh = v.fresh
        for n in 0..data.len() + 1 {
            let whole = digest(v, data[..n])
            // The same bytes from a slice, alone and after a string.
            var h = fresh()
            h.update_bytes(raw[..n])
            assert(h.sum() == whole, f"{v.name}: {n} bytes from a slice")
            let cut = n * 5 / 7
            var mixed = fresh()
            mixed.update(data[..cut])
            mixed.update_bytes(raw[cut..n])
            mixed.update_bytes(raw[n..n])
            assert(mixed.sum() == whole, f"{v.name}: {n} bytes, a slice from {cut}")
            // sum_into writes the digest and nothing after it.
            var out = [64]u8{}
            for i in 0..size(64) { out[i] = 0xA5 }
            h.sum_into(&out)
            for i in 0..size(64) {
                let want: u8 = if i < v.size { whole[i] } else { 0xA5 }
                assert(out[i] == want, f"{v.name}: byte {i} of sum_into after {n} bytes")
            }
        }
    }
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

@test fn a_reader_copied_into_the_hasher() -> Result[(), Error] {
    let text = strings.repeat("The quick brown fox jumps over the lazy dog. ", 50)
    var src = Chunks{ data: text.copy(), pos: 0 }
    var w = new()
    let n = io.copy(&w, &src)?
    assert(n == text.len() && w.hex_sum() == hex_sum(text), "a Reader copied into the hasher")
    return Ok(())
}

@bench fn hash_1k(n: int) {
    let data = strings.repeat("x", 1024)
    for _ in 0..n { discard sum(data) }
}

@bench fn hash_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sum(data) }
}

@bench fn hash_64_bytes(n: int) {
    let data = strings.repeat("x", 64)
    for _ in 0..n { discard sum(data) }
}
