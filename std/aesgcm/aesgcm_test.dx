import "aead"
import "aes"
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

fn wrong_nonce(r: Result[string, aead.Error], n: size) -> bool {
    return match r {
        Err(NonceLength(got)) => got == n
        _                     => false
    }
}

// Every case of the Wycheproof file. A valid one must seal to the
// ciphertext and tag given and open to the plaintext; an invalid one
// must not open: a modified tag is Authentication, and an empty nonce,
// which the standard forbids, is NonceLength. The valid cases include
// nonces of one byte to 257 and the ones chosen so that the 32-bit
// count wraps in the middle of the message.
@test fn wycheproof_aes_gcm() {
    mut accepted = 0
    mut refused = 0
    mut other_nonce = 0
    for i in 0..wycheproof.len() {
        let f = strings.split(wycheproof[i], " ")
        let id = f[0]
        let key = unhex(f[3])
        let nonce = unhex(f[4])
        let aad = unhex(f[5])
        let msg = unhex(f[6])
        let sealed = unhex(f[7]) + unhex(f[8])
        if nonce.len() != nonce_size { other_nonce += 1 }
        if f[1] == "valid" {
            assert(must(seal(key, nonce, msg, aad)) == sealed, f"case {id} ({f[2]}) seals to something else")
            assert(must(open(key, nonce, sealed, aad)) == msg, f"case {id} ({f[2]}) does not open")
            accepted += 1
            continue
        }
        assert(f[1] == "invalid", f"case {id} is neither valid nor invalid")
        if nonce.len() == 0 {
            assert(wrong_nonce(open(key, nonce, sealed, aad), 0), f"case {id}: an empty nonce must be NonceLength")
            assert(wrong_nonce(seal(key, nonce, msg, aad), 0), f"case {id}: an empty nonce must not seal")
        } else {
            assert(rejected(open(key, nonce, sealed, aad)), f"case {id} ({f[2]}) must not open")
        }
        refused += 1
    }
    assert(accepted == 229 && refused == 87, f"{accepted} valid accepted and {refused} invalid rejected, of 229 and 87")
    assert(other_nonce == 119, f"{other_nonce} cases with a nonce that is not 12 bytes, of 119")
}

// A line of key, nonce, aad, plaintext, ciphertext, tag, where the
// plaintext FAIL marks a message that must not open.
fn check(name: string, lines: []string) -> (int, int, int) {
    mut accepted = 0
    mut refused = 0
    mut other_nonce = 0
    for i in 0..lines.len() {
        let f = strings.split(lines[i], " ")
        let key = unhex(f[0])
        let nonce = unhex(f[1])
        let aad = unhex(f[2])
        let sealed = unhex(f[4]) + unhex(f[5])
        if nonce.len() != nonce_size { other_nonce += 1 }
        if f[3] == "FAIL" {
            assert(rejected(open(key, nonce, sealed, aad)), f"{name} vector {i} must not open")
            refused += 1
        } else {
            let msg = unhex(f[3])
            assert(must(seal(key, nonce, msg, aad)) == sealed, f"{name} vector {i} seals to {hex.encode(must(seal(key, nonce, msg, aad)))}")
            assert(must(open(key, nonce, sealed, aad)) == msg, f"{name} vector {i} does not open")
            accepted += 1
        }
    }
    return (accepted, refused, other_nonce)
}

// The eighteen test cases of the GCM specification. Six of them, 5, 6,
// 11, 12, 17 and 18, use nonces of 64 and 480 bits.
@test fn gcm_specification_test_cases() {
    let (accepted, refused, other_nonce) = check("GCM specification", gcm_spec)
    assert(accepted == 18 && refused == 0 && other_nonce == 6, f"{accepted} accepted, {other_nonce} of them with another nonce length, of 18 and 6")
}

@test fn nist_validation_vectors() {
    let (accepted, refused, other_nonce) = check("GCMVS", cavp)
    assert(accepted + refused == 300 && other_nonce == 0, "300 vectors with 96-bit nonces")
    assert(refused > 50 && accepted > 200, f"{accepted} accepted and {refused} rejected")
}

@test fn every_length_round_trips() {
    let key_sizes: [3]size = [16, 24, 32]
    for n in 0..size(301) {
        let key = noise(u64(n) + 3000, key_sizes[n % 3])
        let msg = noise(u64(n), n)
        let aad = noise(u64(n) + 1000, n % 37)
        let nonce = noise(u64(n) + 2000, nonce_size)
        let sealed = must(seal(key, nonce, msg, aad))
        assert(sealed.len() == n + overhead, f"{n} bytes seal to {sealed.len()}")
        if n >= 8 { assert(sealed[..n] != msg, f"{n} bytes came out unchanged") }
        assert(must(open(key, nonce, sealed, aad)) == msg, f"{n} bytes, there and back")
    }
}

// Around the boundaries of the 16-byte blocks and of the four blocks
// the cipher runs at once, up to a few megabytes.
@test fn block_boundaries_round_trip() {
    let around: [7]size = [1 << 10, 1 << 12, 1 << 14, 1 << 16, 1 << 18, 1 << 20, 3 << 20]
    let all = noise(77, (3 << 20) + 2)
    let aad = noise(78, 21)
    let c = new(noise(79, 32)) or panic("the key is 32 bytes")
    for i in 0..around.len() {
        for d in 0..size(3) {
            let n = around[i] + d - 1
            let nonce = noise(u64(n), nonce_size)
            let sealed = must(c.seal(nonce, all[..n], aad))
            assert(must(c.open(nonce, sealed, aad)) == all[..n], f"{n} bytes, there and back")
            // One flipped bit at the very end of the ciphertext.
            if d == 1 { assert(rejected(c.open(nonce, flip(sealed, 8 * n - 1), aad)), f"{n} bytes with the last bit flipped") }
        }
    }
}

// Every single bit of a short message: ciphertext, tag, nonce,
// associated data and key.
@test fn every_flipped_bit_is_rejected() {
    let msg = noise(1, 41)
    let aad = noise(2, 13)
    let nonce = noise(3, nonce_size)
    let key_sizes: [3]size = [16, 24, 32]
    for k in 0..key_sizes.len() {
        let key = noise(4, key_sizes[k])
        let sealed = must(seal(key, nonce, msg, aad))
        assert(must(open(key, nonce, sealed, aad)) == msg, "the message opens untouched")
        for bit in 0..8 * sealed.len() {
            assert(rejected(open(key, nonce, flip(sealed, bit), aad)), f"bit {bit} of the sealed message")
        }
        for bit in 0..8 * nonce.len() {
            assert(rejected(open(key, flip(nonce, bit), sealed, aad)), f"bit {bit} of the nonce")
        }
        for bit in 0..8 * aad.len() {
            assert(rejected(open(key, nonce, sealed, flip(aad, bit))), f"bit {bit} of the associated data")
        }
        for bit in 0..8 * key.len() {
            assert(rejected(open(flip(key, bit), nonce, sealed, aad)), f"bit {bit} of the key")
        }
        assert(rejected(open(key, nonce, sealed, "")), "without the associated data")
        assert(rejected(open(key, nonce, sealed, aad + "\x00")), "with a byte more of associated data")
        assert(rejected(open(key, nonce, sealed[1..], aad)), "without its first byte")
        assert(rejected(open(key, nonce, sealed + "\x00", aad)), "with a byte added")
        assert(rejected(open(key, nonce, sealed[..sealed.len() - 1], aad)), "without its last byte")
    }
}

@test fn errors_are_distinct() {
    let key = noise(5, 32)
    let nonce = noise(6, nonce_size)
    let sealed = must(seal(key, nonce, "attack at dawn", "header"))
    let key_lengths: [7]size = [0, 1, 15, 17, 31, 33, 64]
    for i in 0..key_lengths.len() {
        let n = key_lengths[i]
        match seal(noise(7, n), nonce, "text", "") {
            Err(KeyLength(got)) => assert(got == n, "the key length is reported")
            _                   => panic(f"a key of {n} bytes must be KeyLength")
        }
        match open(noise(7, n), nonce, sealed, "header") {
            Err(KeyLength(_)) => { }
            _                 => panic(f"a key of {n} bytes must be KeyLength")
        }
        match new(noise(7, n)) {
            Err(KeyLength(_)) => { }
            _                 => panic(f"a key of {n} bytes must be KeyLength")
        }
    }
    // No nonce at all is an error. Any other length is a nonce, though
    // not the same one: a message does not open under a nonce that is
    // its own cut short or padded with zeros.
    assert(wrong_nonce(seal(key, "", "text", ""), 0), "an empty nonce must be NonceLength")
    assert(wrong_nonce(open(key, "", sealed, "header"), 0), "an empty nonce must be NonceLength")
    let nonce_lengths: [8]size = [1, 8, 11, 13, 16, 17, 24, 100]
    for i in 0..nonce_lengths.len() {
        let n = nonce_lengths[i]
        let other = noise(8, n)
        let s = must(seal(key, other, "text", "aad"))
        assert(must(open(key, other, s, "aad")) == "text", f"a nonce of {n} bytes, there and back")
        assert(rejected(open(key, nonce, s, "aad")), f"a nonce of {n} bytes is not another nonce")
    }
    assert(rejected(open(key, nonce[..11], sealed, "header")), "the nonce cut short")
    assert(rejected(open(key, nonce + "\x00", sealed, "header")), "the nonce with a zero added")
    assert(rejected(open(key, nonce + "\x00\x00\x00\x01", sealed, "header")), "the nonce spelled as its counter block")
    for n in 0..overhead {
        match open(key, nonce, sealed[..n], "header") {
            Err(TooShort(got)) => assert(got == n, "the length is reported")
            _                  => panic(f"{n} bytes must be TooShort")
        }
    }
    assert(rejected(open(key, nonce, sealed[..overhead], "header")), "sixteen bytes that are not a tag")
    let empty = must(seal(key, nonce, "", ""))
    assert(empty.len() == overhead && must(open(key, nonce, empty, "")) == "", "the empty message")
}

@test fn a_kept_cipher_agrees() {
    let key_sizes: [3]size = [16, 24, 32]
    for k in 0..key_sizes.len() {
        let key = noise(9, key_sizes[k])
        let c = new(key) or panic("the key has an AES length")
        for n in 0..size(70) {
            let nonce = noise(u64(n) + 10, nonce_size)
            let msg = noise(u64(n) + 11, n)
            let sealed = must(c.seal(nonce, msg, "aad"))
            assert(sealed == must(seal(key, nonce, msg, "aad")), f"{n} bytes: the kept cipher seals the same")
            assert(must(c.open(nonce, sealed, "aad")) == msg, f"{n} bytes: the kept cipher opens")
        }
    }
}

// The tag is GHASH of the message XORed with the encryption of the
// first counter block, and the hash key is the encryption of zero: for
// an empty message that leaves the tag equal to that one block, which
// the block cipher gives independently.
@test fn the_tag_of_nothing_is_one_block() {
    let key = noise(12, 32)
    let nonce = noise(13, nonce_size)
    let block = aes.new(key) or panic("the key is 32 bytes")
    let j0 = nonce + "\x00\x00\x00\x01"
    let want = block.encrypt_block(j0) or panic("a block is 16 bytes")
    assert(must(seal(key, nonce, "", "")) == want, "the tag of the empty message")
}

@test fn the_common_shape() {
    let a = algorithm()
    assert(a.name == "AES-256-GCM" && a.key_size == 32 && a.nonce_size == 12 && a.overhead == 16, "the sizes of AES-256-GCM")
    let b = algorithm128()
    assert(b.name == "AES-128-GCM" && b.key_size == 16 && b.nonce_size == 12 && b.overhead == 16, "the sizes of AES-128-GCM")
    assert(key_size == 32 && nonce_size == 12 && overhead == 16, "the constants")
    let msg = noise(14, 100)
    let both: [2]aead.Aead = [a, b]
    for i in 0..both.len() {
        let c = both[i]
        let key = noise(15, c.key_size)
        let nonce = noise(16, c.nonce_size)
        let sealed = must(c.seal(key, nonce, msg, "aad"))
        assert(sealed == must(seal(key, nonce, msg, "aad")), f"{c.name} through the value seals the same")
        assert(must(c.open(key, nonce, sealed, "aad")) == msg, f"{c.name} through the value opens")
        assert(rejected(c.open(key, nonce, sealed, "other")), f"{c.name} through the value rejects")
        // The value is one cipher: a nonce of another length, which the
        // functions would take, is not its nonce, and the other AES
        // sizes are not its keys.
        assert(wrong_nonce(c.seal(key, noise(16, 16), msg, ""), 16), f"{c.name} must not take a nonce of 16 bytes")
        assert(wrong_nonce(c.open(key, noise(16, 8), sealed, "aad"), 8), f"{c.name} must not take a nonce of 8 bytes")
        let other = noise(17, 48 - c.key_size)
        match c.seal(other, nonce, msg, "") {
            Err(KeyLength(got)) => assert(got == other.len(), "the key length is reported")
            _                   => panic(f"{c.name} must not take a key of {other.len()} bytes")
        }
        match c.open(noise(17, 24), nonce, sealed, "aad") {
            Err(KeyLength(_)) => { }
            _                 => panic(f"{c.name} must not take a key of 24 bytes")
        }
    }
}

@bench fn seal_64k(n: int) {
    let c = new(noise(1, 32)) or panic("the key is 32 bytes")
    let nonce = noise(2, nonce_size)
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard c.seal(nonce, data, "") }
}

@bench fn open_64k(n: int) {
    let c = new(noise(1, 32)) or panic("the key is 32 bytes")
    let nonce = noise(2, nonce_size)
    let sealed = must(c.seal(nonce, strings.repeat("x", 65536), ""))
    for _ in 0..n { discard c.open(nonce, sealed, "") }
}

@bench fn seal_64(n: int) {
    let key = noise(1, 32)
    let nonce = noise(2, nonce_size)
    let data = strings.repeat("x", 64)
    for _ in 0..n { discard seal(key, nonce, data, "") }
}
