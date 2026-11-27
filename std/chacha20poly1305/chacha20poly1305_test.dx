import "aead"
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

// s with one bit flipped.
fn flip(s: string, bit: size) -> string {
    mut sb = strbuf()
    for j in 0..s.len() { sb.push_byte(if j == bit / 8 { s[j] ^ (u8(1) << u8(bit % 8)) } else { s[j] }) }
    return sb.into_string()
}

fn must(r: Result[string, aead.Error]) -> string {
    return match r {
        Ok(s)  => s.copy()
        Err(e) => panic(e.message())
    }
}

fn rejected(r: Result[string, aead.Error]) -> bool {
    return match r {
        Err(Authentication) => true
        _                   => false
    }
}

// The two ciphers, by the length of the nonce.
fn seal_any(key: string, nonce: string, plaintext: string, aad: string, x: bool) -> Result[string, aead.Error] {
    if x { return seal_x(key, nonce, plaintext, aad) }
    return seal(key, nonce, plaintext, aad)
}

fn open_any(key: string, nonce: string, sealed: string, aad: string, x: bool) -> Result[string, aead.Error] {
    if x { return open_x(key, nonce, sealed, aad) }
    return open(key, nonce, sealed, aad)
}

// Runs every case of a Wycheproof file and returns how many valid
// cases were accepted and how many invalid ones rejected. A valid case
// must seal to the ciphertext and tag given and open to the plaintext;
// an invalid one must not open, with the error that says why.
fn run_wycheproof(cases: []string, x: bool) -> (int, int) {
    let nonce_len = if x { nonce_size_x } else { nonce_size }
    mut accepted = 0
    mut refused = 0
    for i in 0..cases.len() {
        let f = strings.split(cases[i], " ")
        let id = f[0]
        let key = unhex(f[3])
        let nonce = unhex(f[4])
        let aad = unhex(f[5])
        let msg = unhex(f[6])
        let sealed = unhex(f[7]) + unhex(f[8])
        if f[1] == "valid" {
            assert(must(seal_any(key, nonce, msg, aad, x)) == sealed, f"case {id} ({f[2]}) seals to something else")
            assert(must(open_any(key, nonce, sealed, aad, x)) == msg, f"case {id} ({f[2]}) does not open")
            accepted += 1
            continue
        }
        assert(f[1] == "invalid", f"case {id} is neither valid nor invalid")
        if nonce.len() != nonce_len {
            match open_any(key, nonce, sealed, aad, x) {
                Err(NonceLength(got)) => assert(got == nonce.len(), f"case {id}: the nonce length is reported")
                _                     => panic(f"case {id}: a nonce of {nonce.len()} bytes must be NonceLength")
            }
            match seal_any(key, nonce, msg, aad, x) {
                Err(NonceLength(_)) => { }
                _                   => panic(f"case {id}: a nonce of {nonce.len()} bytes must not seal")
            }
        } else {
            assert(rejected(open_any(key, nonce, sealed, aad, x)), f"case {id} ({f[2]}) must not open")
        }
        refused += 1
    }
    return (accepted, refused)
}

@test fn wycheproof_chacha20_poly1305() {
    let (accepted, refused) = run_wycheproof(wycheproof, false)
    assert(accepted == 256 && refused == 69, f"{accepted} valid accepted and {refused} invalid rejected, of 256 and 69")
}

@test fn wycheproof_xchacha20_poly1305() {
    let (accepted, refused) = run_wycheproof(wycheproof_x, true)
    assert(accepted == 246 && refused == 69, f"{accepted} valid accepted and {refused} invalid rejected, of 246 and 69")
}

@test fn boringssl_vectors() {
    for i in 0..boringssl.len() {
        let f = strings.split(boringssl[i], " ")
        let key = unhex(f[0])
        let nonce = unhex(f[1])
        let aad = unhex(f[2])
        let sealed = unhex(f[4]) + unhex(f[5])
        assert(must(seal(key, nonce, unhex(f[3]), aad)) == sealed, f"BoringSSL vector {i} seals to something else")
        assert(must(open(key, nonce, sealed, aad)) == unhex(f[3]), f"BoringSSL vector {i} does not open")
    }
    // The first is RFC 8439 §2.8.2.
    let first = strings.split(boringssl[0], " ")
    assert(strings.starts_with(unhex(first[3]), "Ladies and Gentlemen of the class of '99"), "the sunscreen vector leads")
}

let key = "\x80\x81\x82\x83\x84\x85\x86\x87\x88\x89\x8a\x8b\x8c\x8d\x8e\x8f\x90\x91\x92\x93\x94\x95\x96\x97\x98\x99\x9a\x9b\x9c\x9d\x9e\x9f"

@test fn every_length_round_trips() {
    for n in 0..size(301) {
        let msg = noise(u64(n), n)
        let aad = noise(u64(n) + 1000, n % 37)
        for v in 0..2 {
            let x = v == 1
            let nonce = noise(u64(n) + 2000, if x { nonce_size_x } else { nonce_size })
            let sealed = must(seal_any(key, nonce, msg, aad, x))
            assert(sealed.len() == n + overhead, f"{n} bytes seal to {sealed.len()}")
            if n >= 8 { assert(sealed[..n] != msg, f"{n} bytes came out unchanged") }
            assert(must(open_any(key, nonce, sealed, aad, x)) == msg, f"{n} bytes, there and back")
        }
    }
}

// Around the boundaries of the blocks of both primitives, 16 and 64
// bytes, up to a few megabytes.
@test fn block_boundaries_round_trip() {
    let around: [9]size = [
        1 << 10, 1 << 12, 1 << 14, 1 << 16, 1 << 17,
        1 << 18, 1 << 20, 1 << 21, 3 << 20,
    ]
    let all = noise(77, (3 << 20) + 2)
    let aad = noise(78, 21)
    for i in 0..around.len() {
        for d in 0..size(3) {
            let n = around[i] + d - 1
            let x = (i + d) % 2 == 0
            let nonce = noise(u64(n), if x { nonce_size_x } else { nonce_size })
            let sealed = must(seal_any(key, nonce, all[..n], aad, x))
            assert(must(open_any(key, nonce, sealed, aad, x)) == all[..n], f"{n} bytes, there and back")
            // One flipped bit at the very end of the ciphertext.
            if d == 1 { assert(rejected(open_any(key, nonce, flip(sealed, 8 * n - 1), aad, x)), f"{n} bytes with the last bit flipped") }
        }
    }
}

// Every single bit of a short message: ciphertext, tag, nonce,
// associated data and key.
@test fn every_flipped_bit_is_rejected() {
    let msg = noise(1, 41)
    let aad = noise(2, 13)
    for v in 0..2 {
        let x = v == 1
        let nonce = noise(3, if x { nonce_size_x } else { nonce_size })
        let sealed = must(seal_any(key, nonce, msg, aad, x))
        assert(must(open_any(key, nonce, sealed, aad, x)) == msg, "the message opens untouched")
        for bit in 0..8 * sealed.len() {
            assert(rejected(open_any(key, nonce, flip(sealed, bit), aad, x)), f"bit {bit} of the sealed message")
        }
        for bit in 0..8 * nonce.len() {
            assert(rejected(open_any(key, flip(nonce, bit), sealed, aad, x)), f"bit {bit} of the nonce")
        }
        for bit in 0..8 * aad.len() {
            assert(rejected(open_any(key, nonce, sealed, flip(aad, bit), x)), f"bit {bit} of the associated data")
        }
        for bit in 0..8 * key.len() {
            assert(rejected(open_any(flip(key, bit), nonce, sealed, aad, x)), f"bit {bit} of the key")
        }
        // The associated data is not the plaintext and not optional.
        assert(rejected(open_any(key, nonce, sealed, "", x)), "without the associated data")
        assert(rejected(open_any(key, nonce, sealed, aad + "\x00", x)), "with a byte more of associated data")
        assert(rejected(open_any(key, nonce, sealed[1..], aad, x)), "without its first byte")
        assert(rejected(open_any(key, nonce, sealed + "\x00", aad, x)), "with a byte added")
        assert(rejected(open_any(key, nonce, sealed[..sealed.len() - 1], aad, x)), "without its last byte")
    }
}

@test fn errors_are_distinct() {
    let nonce = noise(4, nonce_size)
    let nonce_x = noise(4, nonce_size_x)
    let sealed = must(seal(key, nonce, "attack at dawn", "header"))
    let key_lengths: [5]size = [0, 16, 31, 33, 64]
    for i in 0..key_lengths.len() {
        let n = key_lengths[i]
        match seal(noise(5, n), nonce, "text", "") {
            Err(KeyLength(got)) => assert(got == n, "the key length is reported")
            _                   => panic(f"a key of {n} bytes must be KeyLength")
        }
        match open(noise(5, n), nonce, sealed, "header") {
            Err(KeyLength(_)) => { }
            _                 => panic(f"a key of {n} bytes must be KeyLength")
        }
        match seal_x(noise(5, n), nonce_x, "text", "") {
            Err(KeyLength(_)) => { }
            _                 => panic(f"a key of {n} bytes must be KeyLength")
        }
        match open_x(noise(5, n), nonce_x, sealed, "header") {
            Err(KeyLength(_)) => { }
            _                 => panic(f"a key of {n} bytes must be KeyLength")
        }
    }
    let nonce_lengths: [6]size = [0, 8, 11, 13, 16, 32]
    for i in 0..nonce_lengths.len() {
        let n = nonce_lengths[i]
        match seal(key, noise(6, n), "text", "") {
            Err(NonceLength(got)) => assert(got == n, "the nonce length is reported")
            _                     => panic(f"a nonce of {n} bytes must be NonceLength")
        }
        match open(key, noise(6, n), sealed, "header") {
            Err(NonceLength(_)) => { }
            _                   => panic(f"a nonce of {n} bytes must be NonceLength")
        }
        match seal_x(key, noise(6, n), "text", "") {
            Err(NonceLength(_)) => { }
            _                   => panic(f"an XChaCha20 nonce of {n} bytes must be NonceLength")
        }
        match open_x(key, noise(6, n), sealed, "header") {
            Err(NonceLength(_)) => { }
            _                   => panic(f"an XChaCha20 nonce of {n} bytes must be NonceLength")
        }
    }
    // The nonce of one cipher is the wrong length for the other.
    match seal(key, nonce_x, "text", "") {
        Err(NonceLength(got)) => assert(got == 24, "the nonce length is reported")
        _                     => panic("a 24-byte nonce is not a ChaCha20-Poly1305 nonce")
    }
    match seal_x(key, nonce, "text", "") {
        Err(NonceLength(got)) => assert(got == 12, "the nonce length is reported")
        _                     => panic("a 12-byte nonce is not an XChaCha20-Poly1305 nonce")
    }
    // Anything shorter than a tag was never sealed.
    for n in 0..overhead {
        match open(key, nonce, sealed[..n], "header") {
            Err(TooShort(got)) => assert(got == n, "the length is reported")
            _                  => panic(f"{n} bytes must be TooShort")
        }
        match open_x(key, nonce_x, sealed[..n], "header") {
            Err(TooShort(_)) => { }
            _                => panic(f"{n} bytes must be TooShort")
        }
    }
    // A tag alone is long enough, and wrong.
    assert(rejected(open(key, nonce, sealed[..overhead], "header")), "sixteen bytes that are not a tag")
    // An empty message is a tag and nothing else.
    let empty = must(seal(key, nonce, "", ""))
    assert(empty.len() == overhead && must(open(key, nonce, empty, "")) == "", "the empty message")
}

@test fn the_common_shape() {
    let a = algorithm()
    assert(a.name == "ChaCha20-Poly1305" && a.key_size == 32 && a.nonce_size == 12 && a.overhead == 16, "the sizes of ChaCha20-Poly1305")
    let b = algorithm_x()
    assert(b.name == "XChaCha20-Poly1305" && b.key_size == 32 && b.nonce_size == 24 && b.overhead == 16, "the sizes of XChaCha20-Poly1305")
    assert(key_size == 32 && nonce_size == 12 && nonce_size_x == 24 && overhead == 16, "the constants")
    let msg = noise(8, 100)
    let both: [2]aead.Aead = [a, b]
    for i in 0..both.len() {
        let c = both[i]
        let nonce = noise(9, c.nonce_size)
        let sealed = must(c.seal(key, nonce, msg, "aad"))
        assert(sealed == must(seal_any(key, nonce, msg, "aad", i == 1)), f"{c.name} through the value seals the same")
        assert(sealed.len() == msg.len() + c.overhead, "overhead is the growth")
        assert(must(c.open(key, nonce, sealed, "aad")) == msg, f"{c.name} through the value opens")
        assert(rejected(c.open(key, nonce, sealed, "other")), f"{c.name} through the value rejects")
    }
}

// The two ciphers do not open each other's messages, and the same
// message under two nonces has nothing in common.
@test fn nonces_and_ciphers_separate() {
    let msg = noise(10, 64)
    let a = must(seal(key, noise(11, 12), msg, ""))
    let b = must(seal(key, noise(12, 12), msg, ""))
    assert(a != b && a[..16] != b[..16], "two nonces, two ciphertexts")
    let nonce_x = noise(13, 24)
    let x = must(seal_x(key, nonce_x, msg, ""))
    assert(rejected(open(key, nonce_x[12..], x, "")), "XChaCha20 is not ChaCha20 under half the nonce")
    assert(must(seal(key, noise(11, 12), msg, "")) == a, "sealing is deterministic")
}

@bench fn seal_64k(n: int) {
    let data = strings.repeat("x", 65536)
    let nonce = noise(1, nonce_size)
    for _ in 0..n { discard seal(key, nonce, data, "") }
}

@bench fn open_64k(n: int) {
    let nonce = noise(1, nonce_size)
    let sealed = must(seal(key, nonce, strings.repeat("x", 65536), ""))
    for _ in 0..n { discard open(key, nonce, sealed, "") }
}

@bench fn seal_x_64(n: int) {
    let data = strings.repeat("x", 64)
    let nonce = noise(1, nonce_size_x)
    for _ in 0..n { discard seal_x(key, nonce, data, "") }
}
