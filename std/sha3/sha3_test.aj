import "hex"
import "io"
import "strings"

// A digest of the first n bytes of the test input.
struct Known {
    n: size
    digest: string
}

// One of the four fixed-length hashes, and its answers from
// vectors_test.aj.
struct Variant {
    name: string
    fresh: fn() -> Hasher
    size: size
    block: size
    fips: [5]string
    every: string
    big: string
}

fn variants() -> [4]Variant {
    return [
        Variant{ name: "SHA3-256", fresh: new, size: 32, block: 136, fips: fips256.copy(), every: every256.copy(), big: big256.copy() },
        Variant{ name: "SHA3-224", fresh: new224, size: 28, block: 144, fips: fips224.copy(), every: every224.copy(), big: big224.copy() },
        Variant{ name: "SHA3-384", fresh: new384, size: 48, block: 104, fips: fips384.copy(), every: every384.copy(), big: big384.copy() },
        Variant{ name: "SHA3-512", fresh: new512, size: 64, block: 72, fips: fips512.copy(), every: every512.copy(), big: big512.copy() },
    ]
}

// The test input: n bytes of a 32-bit linear congruential generator,
// the same that the script behind vectors_test.aj runs.
fn input(n: size) -> string {
    mut sb = strbuf()
    mut x: u32 = 0x20261119
    for _ in 0..n {
        x = u32.wrapping_add(u32.wrapping_mul(x, 1664525), 1013904223)
        sb.push_byte(u8.truncate(x >> 24))
    }
    return sb.into_string()
}

let big_size: size = 3 * 1024 * 1024 + 17

fn digest(v: Variant, data: string) -> string {
    let fresh = v.fresh
    mut h = fresh()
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
        let fresh = v.fresh
        let h = fresh()
        assert(h.block_size() == v.block && h.digest_size() == v.size, f"{v.name}: the sizes")
    }
    assert(hex_sum("abc") == fips256[1] && hex_sum224("abc") == fips224[1], "the one-shot functions")
    assert(hex_sum384("abc") == fips384[1] && hex_sum512("abc") == fips512[1], "the one-shot functions")
    assert(sum("abc").len() == digest_size && sum224("abc").len() == digest_size224, "raw digest sizes")
    assert(sum384("abc").len() == digest_size384 && sum512("abc").len() == digest_size512, "raw digest sizes")
    assert(hash.block_size() == block_size && hash224.block_size() == block_size224, "the descriptors")
    assert(hash384.block_size() == block_size384 && hash512.block_size() == block_size512, "the descriptors")
    mut h = hash512.copy()
    h.update("abc")
    assert(h.hex_sum() == fips512[1] && hash512.hex_sum() == fips512[0], "a descriptor is a fresh hasher")
}

fn check_lengths(v: Variant, known: []Known, data: string) {
    for k in known {
        let got = hex.encode(digest(v, data[..k.n]))
        assert(got == k.digest, f"{v.name} of {k.n} bytes: {got}")
    }
}

@test fn lengths_around_the_rate() {
    let data = input(600)
    let vs = variants()
    check_lengths(vs[0], lengths256, data)
    check_lengths(vs[1], lengths224, data)
    check_lengths(vs[2], lengths384, data)
    check_lengths(vs[3], lengths512, data)
}

@test fn every_length_up_to_three_blocks() {
    let vs = variants()
    for v in vs {
        let data = input(3 * v.block + 1)
        let fresh = v.fresh
        mut chain = fresh()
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
        mut h = fresh()
        mut at: size = 0
        mut step: size = 1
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
    let vs = variants()
    for v in vs {
        let data = input(3 * v.block + 1)
        let fresh = v.fresh
        for n in 0..data.len() + 1 {
            let whole = digest(v, data[..n])
            for cut in 0..n + 1 {
                mut h = fresh()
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
        mut h = fresh()
        mut at: size = 0
        mut step: size = 1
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
        mut fork = h.copy()
        fork.update("!")
        assert(h.sum() == digest(v, data) && fork.sum() == digest(v, data + "!"), f"{v.name}: a copy is independent")
    }
}

@test fn arrays_in_and_out() {
    let vs = variants()
    for v in vs {
        let data = input(3 * v.block + 1)
        mut raw = List[u8]()
        for i in 0..data.len() { raw.push(data[i]) }
        let fresh = v.fresh
        for n in 0..data.len() + 1 {
            let whole = digest(v, data[..n])
            // The same bytes from a slice, alone and after a string.
            mut h = fresh()
            h.update_bytes(raw[..n])
            assert(h.sum() == whole, f"{v.name}: {n} bytes from a slice")
            let cut = n * 5 / 7
            mut mixed = fresh()
            mixed.update(data[..cut])
            mixed.update_bytes(raw[cut..n])
            mixed.update_bytes(raw[n..n])
            assert(mixed.sum() == whole, f"{v.name}: {n} bytes, a slice from {cut}")
            // sum_into writes the digest and nothing after it.
            mut out = [64]u8{}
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
    mut n = if max < 7 { max } else { 7 }
    if c.pos + n > c.data.len() { n = c.data.len() - c.pos }
    let out = c.data[c.pos..c.pos + n].copy()
    c.pos += n
    return Ok(out)
}

@test fn a_reader_copied_into_the_hasher() -> Result[(), Error] {
    let text = strings.repeat("The quick brown fox jumps over the lazy dog. ", 50)
    mut src = Chunks{ data: text.copy(), pos: 0 }
    mut w = new()
    let n = io.copy(&w, &src)?
    assert(n == text.len() && w.hex_sum() == hex_sum(text), "a Reader copied into the hasher")
    mut again = Chunks{ data: text.copy(), pos: 0 }
    mut x = new_shake256()
    discard io.copy(&x, &again)?
    assert(x.sum_len(40) == shake256(text, 40), "a Reader copied into a Shake")
    return Ok(())
}

fn shake(bits: int) -> Shake {
    return if bits == 128 { new_shake128() } else { new_shake256() }
}

fn shake_of(bits: int, data: string, n: size) -> string {
    return if bits == 128 { shake128(data, n) } else { shake256(data, n) }
}

@test fn shake_lengths_around_the_rate() {
    let data = input(600)
    for k in shake128_lengths {
        let got = hex.encode(shake128(data[..k.n], 32))
        assert(got == k.digest, f"SHAKE128 of {k.n} bytes: {got}")
    }
    for k in shake256_lengths {
        let got = hex.encode(shake256(data[..k.n], 32))
        assert(got == k.digest, f"SHAKE256 of {k.n} bytes: {got}")
    }
}

@test fn shake_output_of_any_length() {
    let data = input(1000)
    let streams = [shake128_stream.copy(), shake256_stream.copy()]
    let longs = [shake128_long.copy(), shake256_long.copy()]
    let all_bits = [128, 256]
    for i in 0..size(2) {
        let bits = all_bits[i]
        let stream = hex.decode(streams[i]) or panic("the vector is hex")
        // Every output length is a prefix of the same stream.
        for n in 0..stream.len() + 1 {
            assert(shake_of(bits, data[..100], n) == stream[..n], f"SHAKE{bits}: {n} bytes of output")
        }
        let long = shake_of(bits, data, 100000)
        assert(long.len() == 100000 && hex_sum(long) == longs[i], f"SHAKE{bits}: 100000 bytes of output")
    }
}

@test fn output_read_in_pieces_of_every_size() -> Result[(), Error] {
    let data = input(100)
    let all_bits = [128, 256]
    for bits in all_bits {
        mut x = shake(bits)
        x.update(data)
        let whole = x.sum_len(1200)
        // Pieces of one size, for every size up to past three blocks.
        for piece in size(1)..size(520) {
            mut out = x.xof()
            mut got = strbuf()
            while got.len() < whole.len() {
                let left = whole.len() - got.len()
                got.push(out.take(if piece < left { piece } else { left }))
            }
            assert(out.position() == 1200, "the position counts what was read")
            assert(got.into_string() == whole, f"SHAKE{bits} read {piece} bytes at a time")
        }
        // Pieces of changing sizes, through the io.Reader.
        mut out = x.xof()
        mut got = strbuf()
        mut want: size = 0
        while got.len() < whole.len() {
            let left = whole.len() - got.len()
            let piece = out.read(if want < left { want } else { left })?
            got.push(piece)
            want = want * 3 % 101 + 1
        }
        assert(got.into_string() == whole, f"SHAKE{bits} read through io.Reader")
    }
    return Ok(())
}

@test fn shake_fed_in_any_pieces_and_snapshots() {
    let all_bits = [128, 256]
    for bits in all_bits {
        let rate: size = if bits == 128 { shake128_rate } else { shake256_rate }
        let data = input(3 * rate + 1)
        // The absorbing is the Hasher's, split everywhere above: here
        // every split of the lengths around the rate.
        let sizes = [0, 1, rate - 1, rate, rate + 1, 2 * rate, 3 * rate + 1]
        for n in sizes {
            let whole = shake_of(bits, data[..n], 50)
            for cut in 0..n + 1 {
                mut x = shake(bits)
                x.update(data[..cut])
                x.update(data[cut..n])
                assert(x.sum_len(50) == whole, f"SHAKE{bits}: {n} bytes split at {cut}")
            }
        }
        // An Output is a snapshot: feeding the Shake does not reach it.
        mut x = shake(bits)
        x.update(data[..10])
        mut early = x.xof()
        let head = early.take(7)
        x.update(data[10..20])
        assert(head + early.take(193) == shake_of(bits, data[..10], 200), "the snapshot keeps its stream")
        assert(x.sum_len(200) == shake_of(bits, data[..20], 200), "the Shake goes on")
    }
}

@test fn cshake_vectors_and_domains() {
    let data = input(600)
    for v in cshake_vectors {
        let msg = if v.sample { "\x00\x01\x02\x03" } else { data[..v.n] }
        let want = hex.decode(v.out) or panic("the vector is hex")
        let got = if v.bits == 128 { cshake128(msg, want.len(), v.name, v.custom) } else { cshake256(msg, want.len(), v.name, v.custom) }
        assert(got == want, f"cSHAKE{v.bits} of {msg.len()} bytes: {hex.encode(got)}")
        // Streamed, and read in two pieces.
        mut x = if v.bits == 128 { new_cshake128(v.name, v.custom) } else { new_cshake256(v.name, v.custom) }
        x.update(msg[..msg.len() / 2])
        x.update(msg[msg.len() / 2..])
        mut out = x.xof()
        let head = out.take(want.len() / 3)
        assert(head + out.take(want.len() - head.len()) == want, f"cSHAKE{v.bits} streamed")
    }
    // With neither string it is SHAKE; with either it is not.
    assert(cshake128("abc", 32, "", "") == shake128("abc", 32), "cSHAKE128 without strings is SHAKE128")
    assert(cshake256("abc", 32, "", "") == shake256("abc", 32), "cSHAKE256 without strings is SHAKE256")
    assert(cshake128("abc", 32, "", "a") != shake128("abc", 32), "a customisation string is another function")
    assert(cshake128("abc", 32, "a", "") != cshake128("abc", 32, "", "a"), "the name is not the customisation")
}

@test fn kmac_vectors_and_what_a_tag_binds() {
    let data = input(6000)
    for v in kmac_vectors {
        let key = data[5000..5000 + v.key]
        let msg = data[..v.n]
        let want = hex.decode(v.tag) or panic("the vector is hex")
        let n = want.len()
        let got = if v.bits == 128 { kmac128(key, msg, n, v.custom) } else { kmac256(key, msg, n, v.custom) }
        assert(got == want, f"KMAC{v.bits}, a {v.key}-byte key, {v.n} bytes: {hex.encode(got)}")
        // Streamed; sum does not end it; the stream is KMACXOF.
        mut k = if v.bits == 128 { new_kmac128(key, v.custom) } else { new_kmac256(key, v.custom) }
        k.update(msg[..v.n / 3])
        assert(k.sum(n) == (if v.bits == 128 { kmac128(key, msg[..v.n / 3], n, v.custom) } else { kmac256(key, msg[..v.n / 3], n, v.custom) }), "a tag mid-stream")
        k.update(msg[v.n / 3..])
        assert(k.sum(n) == want, f"KMAC{v.bits} streamed")
        mut out = k.xof()
        let head = out.take(n / 2)
        assert(hex.encode(head + out.take(n - head.len())) == v.xof, f"KMACXOF{v.bits}, a {v.key}-byte key, {v.n} bytes")
    }
    let tag = kmac256("a key of some length", "message", 32, "use")
    assert(tag != kmac256("a key of some lengtH", "message", 32, "use"), "the key counts")
    assert(tag != kmac256("a key of some length", "messagE", 32, "use"), "the message counts")
    assert(tag != kmac256("a key of some length", "message", 32, "usE"), "the customisation counts")
    assert(tag[..16] != kmac256("a key of some length", "message", 16, "use"), "the length of the tag counts")
    assert(tag != kmac128("a key of some length", "message", 32, "use"), "KMAC128 is another function")
}

@bench fn sha3_256_1k(n: int) {
    let data = strings.repeat("x", 1024)
    for _ in 0..n { discard sum(data) }
}

@bench fn sha3_256_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sum(data) }
}

@bench fn sha3_512_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sum512(data) }
}

@bench fn shake128_64k_in_32_out(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard shake128(data, 32) }
}

@bench fn shake256_32_in_64k_out(n: int) {
    let data = strings.repeat("x", 32)
    for _ in 0..n { discard shake256(data, 65536) }
}
