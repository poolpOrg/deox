import "hex"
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

fn must(r: Result[string, Error]) -> string {
    return match r {
        Ok(s)  => s.copy()
        Err(e) => panic(e.message())
    }
}

fn cipher(key: string, nonce: string, counter: u32) -> Cipher {
    return new(key, nonce, counter) or panic("the key and the nonce have the right lengths")
}

let key = "\x80\x81\x82\x83\x84\x85\x86\x87\x88\x89\x8a\x8b\x8c\x8d\x8e\x8f\x90\x91\x92\x93\x94\x95\x96\x97\x98\x99\x9a\x9b\x9c\x9d\x9e\x9f"
let nonce = "\x07\x00\x00\x00\x40\x41\x42\x43\x44\x45\x46\x47"

@test fn published_vectors() {
    for i in 0..stream_vectors.len() {
        let f = strings.split(stream_vectors[i], " ")
        let k = unhex(f[1])
        let n = unhex(f[2])
        let counter = u32(strings.parse_int(f[3]) or panic("the counter is a number"))
        let input = unhex(f[4])
        let output = unhex(f[5])
        assert(must(xor(k, n, counter, input)) == output, f"vector {i} ({f[0]}), encrypting")
        assert(must(xor(k, n, counter, output)) == input, f"vector {i} ({f[0]}), decrypting")
    }
}

@test fn published_xchacha20_vectors() {
    for i in 0..xchacha_vectors.len() {
        let f = strings.split(xchacha_vectors[i], " ")
        let counter = u32(strings.parse_int(f[2]) or panic("the counter is a number"))
        assert(must(xor_x(unhex(f[0]), unhex(f[1]), counter, unhex(f[3]))) == unhex(f[4]), f"XChaCha20 vector {i}")
    }
    let f = strings.split(hchacha_vectors[0], " ")
    assert(must(hchacha20(unhex(f[0]), unhex(f[1]))) == unhex(f[2]), "the HChaCha20 vector")
}

@test fn block_is_the_keystream() {
    let zeros = strings.repeat("\x00", 200)
    let stream = must(xor(key, nonce, 7, zeros))
    assert(must(block(key, nonce, 7)) == stream[..64], "block 7")
    assert(must(block(key, nonce, 8)) == stream[64..128], "block 8")
    mut c = cipher(key, nonce, 7)
    assert(must(c.keystream(200)) == stream, "keystream is xor of zeros")
    assert(must(block(key, nonce, 7)).len() == block_size, "a block is 64 bytes")
}

// Every way of cutting a message of a few blocks in two, with an
// empty piece at the cut.
@test fn every_split_gives_the_same_stream() {
    let data = noise(1, 261)
    let whole = must(xor(key, nonce, 1, data))
    assert(whole.len() == data.len(), "as long as the data")
    for cut in 0..data.len() + 1 {
        mut c = cipher(key, nonce, 1)
        let a = must(c.xor(data[..cut]))
        let b = must(c.xor(""))
        let d = must(c.xor(data[cut..]))
        assert(a + b + d == whole, f"cut at {cut}")
    }
}

@test fn pieces_of_uneven_sizes() {
    let data = noise(2, 70001)
    let whole = must(xor_x(key, noise(3, 24), 0, data))
    mut c = new_x(key, noise(3, 24), 0) or panic("the lengths are right")
    mut out = strbuf()
    mut at: size = 0
    mut step: size = 1
    while at < data.len() {
        let end = if at + step > data.len() { data.len() } else { at + step }
        out.push(must(c.xor(data[at..end])))
        at = end
        step = step * 7 % 263 + 1
    }
    assert(out.into_string() == whole, "XChaCha20 in pieces")
}

@test fn every_length_round_trips() {
    for n in 0..size(301) {
        let data = noise(u64(n), n)
        let ct = must(xor(key, nonce, 1, data))
        assert(ct.len() == n, f"{n} bytes in, {ct.len()} out")
        if n >= 8 { assert(ct != data, f"{n} bytes came out unchanged") }
        assert(must(xor(key, nonce, 1, ct)) == data, f"{n} bytes, there and back")
        // A longer message starts with the same ciphertext.
        let longer = must(xor(key, nonce, 1, data + "tail"))
        assert(longer[..n] == ct, f"{n} bytes are a prefix")
    }
}

@test fn megabytes_round_trip() {
    let sizes: [5]size = [65535, 65536, 65537, 1048576, 3145745]
    for i in 0..sizes.len() {
        let data = noise(u64(i) + 40, sizes[i])
        let ct = must(xor(key, nonce, 0, data))
        assert(must(xor(key, nonce, 0, ct)) == data, f"{sizes[i]} bytes, there and back")
        // The end of the stream, reached by seeking, agrees.
        let from = (sizes[i] / 64 - 1) * 64
        mut c = cipher(key, nonce, 0)
        c.seek(u32(from / 64))
        assert(must(c.xor(data[from..])) == ct[from..], f"{sizes[i]} bytes, the last block by seek")
    }
}

@test fn seek_moves_to_a_block() {
    let data = noise(5, 500)
    mut c = cipher(key, nonce, 0)
    discard must(c.xor(data[..77]))
    c.seek(1000)
    assert(must(c.xor(data)) == must(xor(key, nonce, 1000, data)), "seek forward")
    c.seek(3)
    assert(must(c.xor(data)) == must(xor(key, nonce, 3, data)), "seek back")
    // The stream from block b is the stream from block 0, 64 * b in.
    let from_zero = must(xor(key, nonce, 0, strings.repeat("\x00", 64 * 5)))
    assert(must(block(key, nonce, 4)) == from_zero[256..], "block 4 is at offset 256")
}

// One key and nonce give 2^32 blocks. The last one can be used to its
// last byte, and one byte more is an error, not block zero again.
@test fn the_counter_does_not_wrap() {
    let last: u32 = 0xFFFF_FFFF
    let data = noise(6, 64)
    let ct = must(xor(key, nonce, last, data))
    assert(ct != must(xor(key, nonce, 0, data)), "the last block is not block zero")
    match xor(key, nonce, last, data + "x") {
        Err(CounterOverflow) => { }
        _                    => panic("65 bytes from the last block must be CounterOverflow")
    }
    // Two blocks from the one before the last.
    let two = must(xor(key, nonce, last - 1, data + data))
    assert(two[64..] == ct, "the block before the last, then the last")
    match xor(key, nonce, last - 1, data + data + "x") {
        Err(CounterOverflow) => { }
        _                    => panic("129 bytes from the block before the last must be CounterOverflow")
    }
    // The streaming form refuses the byte that does not fit and stays
    // where it was.
    mut c = cipher(key, nonce, last)
    assert(must(c.xor(data[..60])) == ct[..60], "the start of the last block")
    match c.xor(data[60..] + "x") {
        Err(CounterOverflow) => { }
        _                    => panic("five bytes do not fit in four")
    }
    assert(must(c.xor(data[60..])) == ct[60..], "the end of the last block, after a refusal")
    assert(must(c.xor("")) == "", "nothing still fits")
    match c.xor("x") {
        Err(CounterOverflow) => { }
        _                    => panic("the keystream is used up")
    }
    match c.keystream(1) {
        Err(CounterOverflow) => { }
        _                    => panic("the keystream is used up")
    }
    c.seek(last)
    assert(must(c.xor(data)) == ct, "seek brings the last block back")
    // XChaCha20 has the same limit.
    let nonce_x = noise(7, 24)
    assert(must(xor_x(key, nonce_x, last, data)).len() == 64, "the last block of XChaCha20")
    match xor_x(key, nonce_x, last, data + "x") {
        Err(CounterOverflow) => { }
        _                    => panic("XChaCha20 must not wrap either")
    }
}

@test fn wrong_lengths_are_errors() {
    let lengths: [6]size = [0, 1, 16, 31, 33, 64]
    for i in 0..lengths.len() {
        let n = lengths[i]
        match xor(noise(8, n), nonce, 0, "data") {
            Err(KeyLength(got)) => assert(got == n, "the key length is reported")
            _                   => panic(f"a key of {n} bytes must be KeyLength")
        }
        match new_x(noise(8, n), noise(9, 24), 0) {
            Err(KeyLength(got)) => assert(got == n, "the key length is reported")
            _                   => panic(f"a key of {n} bytes must be KeyLength")
        }
        match hchacha20(noise(8, n), noise(9, 16)) {
            Err(KeyLength(_)) => { }
            _                 => panic(f"a key of {n} bytes must be KeyLength")
        }
    }
    let nonces: [7]size = [0, 8, 11, 13, 16, 24, 32]
    for i in 0..nonces.len() {
        let n = nonces[i]
        match xor(key, noise(9, n), 0, "data") {
            Err(NonceLength(got)) => assert(got == n, "the nonce length is reported")
            _                     => panic(f"a nonce of {n} bytes must be NonceLength")
        }
        match block(key, noise(9, n), 0) {
            Err(NonceLength(_)) => { }
            _                   => panic(f"a nonce of {n} bytes must be NonceLength")
        }
        if n != 24 {
            match xor_x(key, noise(9, n), 0, "data") {
                Err(NonceLength(_)) => { }
                _                   => panic(f"an XChaCha20 nonce of {n} bytes must be NonceLength")
            }
        }
        if n != 16 {
            match hchacha20(key, noise(9, n)) {
                Err(NonceLength(_)) => { }
                _                   => panic(f"an HChaCha20 nonce of {n} bytes must be NonceLength")
            }
        }
    }
    assert(Error.KeyLength(got: 5).message() == "a ChaCha20 key is 32 bytes, not 5", "the message of KeyLength")
    assert(strings.contains(Error.NonceLength(got: 5).message(), "not 5"), "the message of NonceLength")
    assert(strings.contains(Error.CounterOverflow.message(), "last block"), "the message of CounterOverflow")
}

// The nonce and the key both matter, bit by bit.
@test fn every_bit_of_key_and_nonce_changes_the_stream() {
    let base = must(block(key, nonce, 0))
    for i in 0..8 * key_size {
        mut k = strbuf()
        for j in 0..key_size { k.push_byte(if j == i / 8 { key[j] ^ (u8(1) << u8(i % 8)) } else { key[j] }) }
        assert(must(block(k.into_string(), nonce, 0)) != base, f"bit {i} of the key")
    }
    for i in 0..8 * nonce_size {
        mut n = strbuf()
        for j in 0..nonce_size { n.push_byte(if j == i / 8 { nonce[j] ^ (u8(1) << u8(i % 8)) } else { nonce[j] }) }
        assert(must(block(key, n.into_string(), 0)) != base, f"bit {i} of the nonce")
    }
}

@bench fn xor_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard xor(key, nonce, 1, data) }
}

@bench fn xor_64(n: int) {
    let data = strings.repeat("x", 64)
    for _ in 0..n { discard xor(key, nonce, 1, data) }
}
