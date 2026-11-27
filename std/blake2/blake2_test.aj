import "hex"
import "hmac"
import "io"
import "strings"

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

// Either of the two functions, with all of its parameters.
fn digest(variant: string, p: Params, data: string) -> string {
    if variant == "b" {
        mut h = new_b_with(p) or panic("BLAKE2b parameters in range")
        h.update(data)
        return h.sum()
    }
    mut h = new_s_with(p) or panic("BLAKE2s parameters in range")
    h.update(data)
    return h.sum()
}

fn plain(variant: string, data: string) -> string {
    return digest(variant, params(if variant == "b" { 64 } else { 32 }), data)
}

@test fn named_messages() {
    let messages = [
        "",
        "abc",
        "The quick brown fox jumps over the lazy dog",
        strings.repeat("a", 1000000),
    ]
    for i in 0..messages.len() {
        assert(hex_sum_b(messages[i]) == named_b[i], f"BLAKE2b of message {i}: {hex_sum_b(messages[i])}")
        assert(hex_sum_s(messages[i]) == named_s[i], f"BLAKE2s of message {i}: {hex_sum_s(messages[i])}")
    }
    assert(sum_b("abc").len() == digest_size_b && sum_s("abc").len() == digest_size_s, "raw digest sizes")
    assert(sum_b256("abc").len() == 32 && sum_b256("abc") != sum_b("abc")[..32], "BLAKE2b-256 is not half of BLAKE2b-512")
    assert(hex_sum_b256("abc") == hex.encode(sum_b_len("abc", 32) or ""), "the two spellings of BLAKE2b-256")
    assert(hash_b512.digest_size() == 64 && hash_b384.digest_size() == 48 && hash_b256.digest_size() == 32, "the BLAKE2b descriptors")
    assert(hash_s256.digest_size() == 32 && hash_s224.digest_size() == 28, "the BLAKE2s descriptors")
    assert(hash_b512.block_size() == block_size_b && hash_s256.block_size() == block_size_s, "the block sizes")
    mut h = hash_b512.copy()
    h.update("abc")
    assert(h.hex_sum() == named_b[1] && hash_b512.hex_sum() == named_b[0], "a descriptor is a fresh hasher")
}

@test fn lengths_around_the_block() {
    let data = input(400)
    for k in lengths_b {
        let got = hex_sum_b(data[..k.n])
        assert(got == k.digest, f"BLAKE2b of {k.n} bytes: {got}")
    }
    for k in lengths_s {
        let got = hex_sum_s(data[..k.n])
        assert(got == k.digest, f"BLAKE2s of {k.n} bytes: {got}")
    }
}

@test fn every_length_up_to_three_blocks() {
    let data = input(3 * block_size_b + 1)
    mut chain_b = hash_b512.copy()
    for n in 0..3 * block_size_b + 2 { chain_b.update(sum_b(data[..n])) }
    assert(chain_b.hex_sum() == every_b, f"BLAKE2b: the digest of the digests is {chain_b.hex_sum()}")
    mut chain_s = hash_s256.copy()
    for n in 0..3 * block_size_s + 2 { chain_s.update(sum_s(data[..n])) }
    assert(chain_s.hex_sum() == every_s, f"BLAKE2s: the digest of the digests is {chain_s.hex_sum()}")
}

@test fn megabytes_whole_and_in_pieces() {
    let data = input(big_size)
    assert(hex_sum_b(data) == big_b, "BLAKE2b of the megabytes")
    assert(hex_sum_s(data) == big_s, "BLAKE2s of the megabytes")
    mut b = hash_b512.copy()
    mut s = hash_s256.copy()
    mut at: size = 0
    mut step: size = 1
    while at < data.len() {
        let end = if at + step > data.len() { data.len() } else { at + step }
        b.update(data[at..end])
        s.update(data[at..end])
        at = end
        step = step * 7 % 4099 + 1
    }
    assert(b.hex_sum() == big_b && s.hex_sum() == big_s, "the megabytes in pieces")
}

// A List of the numbers: a loop over one is a loop in the program,
// where one over an array of a few elements is unrolled, and five of
// those nested are a thousand copies of the body.
fn list(xs: []size) -> List[size] {
    mut out = List[size]()
    for x in xs { out.push(x) }
    return out
}

// The grid of the script: every digest length and key length at the
// message lengths around the block.
fn grid(variant: string, block: size, dmax: size, kmax: size, data: string) -> string {
    mut acc = hash_b512.copy()
    let ns = list([0, 1, block - 1, block, block + 1, 2 * block, 2 * block + 1])
    for d in 1..dmax + 1 {
        for k in 0..kmax + 1 {
            for n in ns {
                let p = Params{ size: d, key: data[5000..5000 + k].copy(), salt: "", person: "" }
                let out = digest(variant, p, data[..n])
                assert(out.len() == d, "the digest length asked for")
                acc.update(out)
            }
        }
    }
    return acc.hex_sum()
}

@test fn every_digest_length_and_key_length() {
    let data = input(8000)
    let b = grid("b", 128, 64, 64, data)
    assert(b == grid_b, f"the grid of BLAKE2b: {b}")
    let s = grid("s", 64, 32, 32, data)
    assert(s == grid_s, f"the grid of BLAKE2s: {s}")
}

fn salted(variant: string, block: size, dmax: size, kmax: size, smax: size, data: string) -> string {
    mut acc = hash_b512.copy()
    let ds = list([1, dmax / 2 - 1, dmax])
    let ks = list([0, 1, kmax / 2 + 1, kmax])
    let ss = list([0, 1, smax / 2 + 1, smax])
    let ns = list([0, 1, block, block + 1, 2 * block + 5])
    for d in ds {
        for k in ks {
            for s in ss {
                for person in ss {
                    for n in ns {
                        let p = Params{
                            size: d,
                            key: data[5000..5000 + k].copy(),
                            salt: data[6000..6000 + s].copy(),
                            person: data[7000..7000 + person].copy(),
                        }
                        acc.update(digest(variant, p, data[..n]))
                    }
                }
            }
        }
    }
    return acc.hex_sum()
}

@test fn salts_and_personalisations() {
    let data = input(8000)
    let b = salted("b", 128, 64, 64, 16, data)
    assert(b == salted_b, f"the salted grid of BLAKE2b: {b}")
    let s = salted("s", 64, 32, 32, 8, data)
    assert(s == salted_s, f"the salted grid of BLAKE2s: {s}")
    for c in cases {
        let p = Params{
            size: c.size,
            key: data[5000..5000 + c.key].copy(),
            salt: data[6000..6000 + c.salt].copy(),
            person: data[7000..7000 + c.person].copy(),
        }
        let got = hex.encode(digest(c.variant, p, data[..c.n]))
        assert(got == c.digest, f"BLAKE2{c.variant} size {c.size} key {c.key} salt {c.salt} person {c.person} of {c.n} bytes: {got}")
    }
}

@test fn keyed_is_a_mac() {
    let data = input(8000)
    let key = data[5000..5032]
    let tag = keyed_b(key, "message", 32) or panic("a key in range")
    mut h = new_b_keyed(key, 32) or panic("a key in range")
    h.update("mess")
    h.update("age")
    assert(h.sum() == tag, "the streamed tag")
    assert(tag != (sum_b_len("message", 32) or ""), "a key changes the digest")
    assert((keyed_b("", "message", 32) or "") == (sum_b_len("message", 32) or "x"), "an empty key is the plain hash")
    let tag_s = keyed_s(key, "message", 16) or panic("a key in range")
    mut hs = new_s_keyed(key, 16) or panic("a key in range")
    hs.update("message")
    assert(hs.sum() == tag_s && tag_s.len() == 16, "the BLAKE2s tag")
    // HMAC takes the descriptors like any other hash.
    assert(hmac.sum(hash_b512, key, "message").len() == 64 && hmac.sum(hash_s256, key, "message").len() == 32, "HMAC over BLAKE2")
}

fn refused[T](r: Result[T, Error], want: string) -> bool {
    return match r {
        Ok(_)  => false
        Err(e) => strings.contains(e.message(), want)
    }
}

@test fn parameters_out_of_range_are_errors() {
    assert(refused(new_b(0), "digest of 0") && refused(new_b(65), "digest of 65"), "BLAKE2b digest sizes")
    assert(refused(new_s(0), "digest of 0") && refused(new_s(33), "digest of 33"), "BLAKE2s digest sizes")
    assert(refused(sum_b_len("x", 65), "digest") && refused(sum_s_len("x", 33), "digest"), "the one-shot sizes")
    let long = strings.repeat("k", 65)
    assert(refused(new_b_keyed(long, 64), "key of 65") && refused(new_s_keyed(long[..33], 32), "key of 33"), "key lengths")
    assert(refused(keyed_b(long, "x", 64), "key") && refused(keyed_s(long, "x", 32), "key"), "the one-shot keys")
    mut p = params(32)
    p.salt = long[..17].copy()
    assert(refused(new_b_with(p), "salt of 17") && refused(new_s_with(p), "salt of 17"), "salt lengths")
    p.salt = ""
    p.person = long[..9].copy()
    assert(refused(new_s_with(p), "personalisation of 9"), "the personalisation of BLAKE2s")
    p.person = long[..17].copy()
    assert(refused(new_b_with(p), "personalisation of 17"), "the personalisation of BLAKE2b")
    assert(!refused(new_b(1), "") && !refused(new_b(64), "") && !refused(new_s(32), ""), "the edges are in range")
}

@test fn every_split_point() {
    let data = input(2 * block_size_b + 3)
    for n in 0..data.len() + 1 {
        let whole_b = sum_b(data[..n])
        let whole_s = sum_s(data[..n])
        for cut in 0..n + 1 {
            mut b = hash_b512.copy()
            b.update(data[..cut])
            b.update(data[cut..n])
            assert(b.sum() == whole_b, f"BLAKE2b: {n} bytes split at {cut}")
            mut s = hash_s256.copy()
            s.update(data[..cut])
            s.update(data[cut..n])
            assert(s.sum() == whole_s, f"BLAKE2s: {n} bytes split at {cut}")
        }
    }
}

@test fn sum_does_not_end_the_hash() {
    let data = input(1000)
    mut b = hash_b512.copy()
    mut s = hash_s256.copy()
    mut at: size = 0
    mut step: size = 1
    while at < data.len() {
        let end = if at + step > data.len() { data.len() } else { at + step }
        b.update(data[at..end])
        s.update(data[at..end])
        at = end
        assert(b.sum() == sum_b(data[..at]) && s.sum() == sum_s(data[..at]), f"the digest after {at} bytes")
        assert(b.sum() == b.sum(), "sum twice")
        step = step * 3 % 97 + 1
    }
    mut fork = b.copy()
    fork.update("!")
    assert(b.sum() == sum_b(data) && fork.sum() == sum_b(data + "!"), "a copy is independent")
}

@test fn arrays_in_and_out() {
    let data = input(2 * block_size_b + 3)
    mut raw = List[u8]()
    for i in 0..data.len() { raw.push(data[i]) }
    for n in 0..data.len() + 1 {
        let cut = n * 5 / 7
        let whole_b = sum_b_len(data[..n], 37) or ""
        mut b = new_b(37) or panic("in range")
        b.update_bytes(raw[..cut])
        b.update(data[cut..cut])
        b.update_bytes(raw[cut..n])
        assert(b.sum() == whole_b, f"BLAKE2b: {n} bytes from slices")
        mut out = [64]u8{}
        for i in 0..size(64) { out[i] = 0xA5 }
        b.sum_into(&out)
        for i in 0..size(64) {
            let want: u8 = if i < 37 { whole_b[i] } else { 0xA5 }
            assert(out[i] == want, f"BLAKE2b: byte {i} of sum_into after {n} bytes")
        }
        let whole_s = sum_s_len(data[..n], 19) or ""
        mut s = new_s(19) or panic("in range")
        s.update(data[..cut])
        s.update_bytes(raw[cut..n])
        assert(s.sum() == whole_s, f"BLAKE2s: {n} bytes, a slice from {cut}")
        for i in 0..size(64) { out[i] = 0xA5 }
        s.sum_into(&out)
        for i in 0..size(64) {
            let want: u8 = if i < 19 { whole_s[i] } else { 0xA5 }
            assert(out[i] == want, f"BLAKE2s: byte {i} of sum_into after {n} bytes")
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

@test fn a_reader_copied_into_the_hasher() -> Result[(), io.Error] {
    let text = strings.repeat("The quick brown fox jumps over the lazy dog. ", 50)
    mut src = Chunks{ data: text.copy(), pos: 0 }
    mut w = hash_b512.copy()
    let n = io.copy(&w, &src)?
    assert(n == text.len() && w.hex_sum() == hex_sum_b(text), "a Reader copied into the hasher")
    return Ok(())
}

@bench fn blake2b_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sum_b(data) }
}

@bench fn blake2s_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sum_s(data) }
}

@bench fn blake2b_64_bytes(n: int) {
    let data = strings.repeat("x", 64)
    for _ in 0..n { discard sum_b(data) }
}
