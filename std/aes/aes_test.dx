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

fn cipher(key: string) -> Cipher {
    return new(key) or panic("the key is 16, 24 or 32 bytes")
}

// The product of two elements of GF(2^8) modulo x^8 + x^4 + x^3 + x + 1,
// the slow way.
fn gmul(a: u32, b: u32) -> u32 {
    mut p: u32 = 0
    mut x = a
    mut y = b
    for _ in 0..8 {
        if y & 1 == 1 { p = p ^ x }
        x = x << 1
        if x & 0x100 != 0 { x = x ^ 0x11B }
        y = y >> 1
    }
    return p
}

// The S-box from its definition in FIPS 197 §5.1.1: the inverse in the
// field, then the affine map.
fn sbox_by_definition(b: u32) -> u32 {
    mut inv: u32 = 0
    for c in 1..u32(256) {
        if gmul(b, c) == 1 { inv = c }
    }
    mut s = inv
    for r in 1..u32(5) { s = s ^ ((inv << r) | (inv >> (8 - r))) }
    return (s ^ 0x63) & 0xFF
}

// The circuit against the definition, for every byte, in every one of
// the four byte positions of a word, and its inverse against it.
@test fn the_sbox_circuit_is_the_sbox() {
    assert(sbox_by_definition(0x00) == 0x63 && sbox_by_definition(0x53) == 0xED, "the definition, at the standard's examples")
    for b in 0..u32(256) {
        let want = sbox_by_definition(b)
        let word = b | ((b ^ 0xFF) << 8) | (((b + 1) & 0xFF) << 16) | (((b * 7) & 0xFF) << 24)
        let got = sub_word(word)
        assert(got & 0xFF == want, f"S-box of {b}: {got & 0xFF}, not {want}")
        assert((got >> 8) & 0xFF == sbox_by_definition(b ^ 0xFF), f"S-box of {b ^ 0xFF} in the second byte")
        assert((got >> 16) & 0xFF == sbox_by_definition((b + 1) & 0xFF), f"S-box of {(b + 1) & 0xFF} in the third byte")
        assert(got >> 24 == sbox_by_definition((b * 7) & 0xFF), f"S-box of {(b * 7) & 0xFF} in the fourth byte")
        // The inverse circuit undoes it.
        mut q = [8]u64{}
        q[0] = u64(word) | (u64(word) << 32)
        ortho(&q)
        sbox(&q)
        inv_sbox(&q)
        ortho(&q)
        assert(q[0] == u64(word) | (u64(word) << 32), f"the inverse S-box on {b}")
    }
}

fn check_blocks(name: string, lines: []string) {
    for i in 0..lines.len() {
        let f = strings.split(lines[i], " ")
        let c = cipher(unhex(f[0]))
        let all_pt = unhex(f[1])
        let all_ct = unhex(f[2])
        assert(all_pt.len() > 0 && all_pt.len() % 16 == 0 && all_ct.len() == all_pt.len(), f"{name} vector {i} is whole blocks")
        // Some lines hold several blocks, each encrypted on its own.
        for b in 0..all_pt.len() / 16 {
            let pt = all_pt[16 * b..16 * b + 16]
            let ct = all_ct[16 * b..16 * b + 16]
            assert(must(c.encrypt_block(pt)) == ct, f"{name} vector {i}: encrypts to {hex.encode(must(c.encrypt_block(pt)))}")
            assert(must(c.decrypt_block(ct)) == pt, f"{name} vector {i}: decrypts to {hex.encode(must(c.decrypt_block(ct)))}")
        }
    }
}

@test fn fips_197_examples() {
    check_blocks("FIPS 197", fips197)
    assert(fips197.len() == 3, "one example for each key size")
}

@test fn sp800_38a_blocks_agree() {
    check_blocks("SP 800-38A", sp800_38a_blocks)
}

@test fn nist_known_answers() {
    check_blocks("AESAVS", cavp_blocks)
}

@test fn ctr_vectors_agree() {
    for i in 0..ctr_vectors.len() {
        let f = strings.split(ctr_vectors[i], " ")
        let key = unhex(f[0])
        let iv = unhex(f[1])
        let pt = unhex(f[2])
        let ct = unhex(f[3])
        assert(must(ctr(key, iv, pt)) == ct, f"CTR vector {i}, encrypting")
        assert(must(ctr(key, iv, ct)) == pt, f"CTR vector {i}, decrypting")
        assert(must(cipher(key).ctr(iv, pt)) == ct, f"CTR vector {i}, with a kept cipher")
    }
}

// The counter is one 128-bit big-endian number: it carries from the low
// half into the high half and from the last value to zero. Each block
// of keystream is the encryption of its counter block, which
// encrypt_block gives independently.
@test fn the_counter_carries() {
    let key = noise(1, 32)
    let c = cipher(key)
    let zeros = strings.repeat("\x00", 16 * 6)
    let starts: [4]string = [
        "fffffffffffffffffffffffffffffffd",
        "0000000000000000fffffffffffffffe",
        "00000000fffffffffffffffffffffffc",
        "000102030405060708090a0b0cfffffe",
    ]
    for i in 0..starts.len() {
        let stream = must(c.ctr(unhex(starts[i]), zeros))
        mut counter = unhex(starts[i])
        for b in 0..size(6) {
            assert(stream[16 * b..16 * b + 16] == must(c.encrypt_block(counter)), f"block {b} from {starts[i]}")
            // Add one, by hand, a byte at a time from the right.
            mut next = [16]u8{}
            mut carry: u32 = 1
            for j in 0..size(16) {
                let v = u32(counter[15 - j]) + carry
                next[15 - j] = u8.truncate(v)
                carry = v >> 8
            }
            mut sb = strbuf()
            for j in 0..size(16) { sb.push_byte(next[j]) }
            counter = sb.into_string()
        }
    }
}

@test fn ctr_of_every_length() {
    let iv = noise(2, 16)
    let key_sizes: [3]size = [16, 24, 32]
    for k in 0..key_sizes.len() {
        let c = cipher(noise(3, key_sizes[k]))
        let all = noise(4, 300)
        let whole = must(c.ctr(iv, all))
        for n in 0..size(301) {
            let ct = must(c.ctr(iv, all[..n]))
            assert(ct.len() == n, f"{n} bytes in, {ct.len()} out")
            assert(ct == whole[..n], f"{n} bytes are a prefix of the stream")
            assert(must(c.ctr(iv, ct)) == all[..n], f"{n} bytes, there and back")
        }
    }
    let big = noise(5, (1 << 20) + 17)
    let c = cipher(noise(6, 32))
    let ct = must(c.ctr(iv, big))
    assert(ct != big && must(c.ctr(iv, ct)) == big, "a megabyte, there and back")
}

// The unpadded vectors, through the padded mode: the ciphertext of a
// whole number of blocks is those blocks encrypted and then one block
// of padding.
fn check_cbc(name: string, lines: []string) {
    for i in 0..lines.len() {
        let f = strings.split(lines[i], " ")
        let key = unhex(f[0])
        let iv = unhex(f[1])
        let pt = unhex(f[2])
        let ct = unhex(f[3])
        let padded = must(cbc_encrypt(key, iv, pt))
        assert(padded.len() == ct.len() + 16, f"{name} vector {i}: one block of padding")
        assert(padded[..ct.len()] == ct, f"{name} vector {i}, encrypting")
        assert(must(cbc_decrypt(key, iv, padded)) == pt, f"{name} vector {i}, decrypting")
    }
}

@test fn sp800_38a_cbc_agrees() {
    check_cbc("SP 800-38A", sp800_38a_cbc)
}

@test fn nist_cbc_messages() {
    check_cbc("AESAVS", cavp_cbc)
}

// Every case of the Wycheproof file. A valid one encrypts to the
// ciphertext given and decrypts to the plaintext; an invalid one, whose
// padding is wrong in one of many ways, is the one error Padding.
@test fn wycheproof_cbc_pkcs5() {
    mut accepted = 0
    mut refused = 0
    for i in 0..wycheproof_cbc.len() {
        let f = strings.split(wycheproof_cbc[i], " ")
        let id = f[0]
        let key = unhex(f[3])
        let iv = unhex(f[4])
        let msg = unhex(f[5])
        let ct = unhex(f[6])
        if f[1] == "valid" {
            assert(must(cbc_encrypt(key, iv, msg)) == ct, f"case {id} ({f[2]}) encrypts to something else")
            assert(must(cbc_decrypt(key, iv, ct)) == msg, f"case {id} ({f[2]}) does not decrypt")
            accepted += 1
            continue
        }
        assert(f[1] == "invalid", f"case {id} is neither valid nor invalid")
        match cbc_decrypt(key, iv, ct) {
            Err(Padding)        => refused += 1
            Err(BlockLength(_)) => {
                // Only a ciphertext that is not blocks can be told apart.
                assert(ct.len() == 0 || ct.len() % 16 != 0, f"case {id}: BlockLength for {ct.len()} bytes")
                refused += 1
            }
            _                   => panic(f"case {id} ({f[2]}) must not decrypt")
        }
    }
    assert(accepted == 72 && refused == 144, f"{accepted} valid accepted and {refused} invalid rejected, of 72 and 144")
}

@test fn cbc_of_every_length() {
    let iv = noise(7, 16)
    let key_sizes: [3]size = [16, 24, 32]
    for k in 0..key_sizes.len() {
        let c = cipher(noise(8, key_sizes[k]))
        for n in 0..size(301) {
            let msg = noise(u64(n) + 9, n)
            let ct = must(c.cbc_encrypt(iv, msg))
            assert(ct.len() == (n / 16 + 1) * 16, f"{n} bytes pad to {ct.len()}")
            assert(must(c.cbc_decrypt(iv, ct)) == msg, f"{n} bytes, there and back")
        }
    }
    let big = noise(10, (1 << 18) + 5)
    let c = cipher(noise(11, 16))
    assert(must(c.cbc_decrypt(iv, must(c.cbc_encrypt(iv, big)))) == big, "a quarter megabyte, there and back")
}

// Each way a padding can be wrong gives the same error. The plaintext
// is built by hand and encrypted block by block, so that it need not
// be padded rightly.
@test fn every_wrong_padding_is_one_error() {
    let c = cipher(noise(12, 32))
    let iv = noise(13, 16)
    let endings: [9]string = [
        "00",
        "11",
        "ff",
        "0102",
        "0302",
        "030303" + "02",
        "0f0f0f0f0f0f0f0f0f0f0f0f0f0f0e0f",
        "10101010101010101010101010101011",
        "20202020202020202020202020202020",
    ]
    for i in 0..endings.len() {
        let end = unhex(endings[i])
        let plain = noise(u64(i), 32 - end.len()) + end
        // CBC by hand: each block XORed with the one before, encrypted.
        mut prev = iv.copy()
        mut ct = strbuf()
        for b in 0..size(2) {
            mut x = strbuf()
            for j in 0..size(16) { x.push_byte(plain[16 * b + j] ^ prev[j]) }
            prev = must(c.encrypt_block(x.into_string()))
            ct.push(prev)
        }
        match c.cbc_decrypt(iv, ct.into_string()) {
            Err(Padding) => { }
            Ok(_)        => panic(f"a plaintext ending in {endings[i]} is not padded")
            Err(e)       => panic(f"a plaintext ending in {endings[i]}: {e.message()}")
        }
    }
    // And the right ones are taken off: one byte to a whole block.
    for p in 1..size(17) {
        let msg = noise(u64(p), 32 - p)
        assert(must(c.cbc_decrypt(iv, must(c.cbc_encrypt(iv, msg)))) == msg, f"{p} bytes of padding")
    }
}

@test fn wrong_lengths_are_errors() {
    let key_lengths: [7]size = [0, 1, 15, 17, 31, 33, 64]
    for i in 0..key_lengths.len() {
        let n = key_lengths[i]
        match new(noise(14, n)) {
            Err(KeyLength(got)) => assert(got == n, "the key length is reported")
            _                   => panic(f"a key of {n} bytes must be KeyLength")
        }
        match ctr(noise(14, n), noise(15, 16), "data") {
            Err(KeyLength(_)) => { }
            _                 => panic(f"a key of {n} bytes must be KeyLength")
        }
        match cbc_encrypt(noise(14, n), noise(15, 16), "data") {
            Err(KeyLength(_)) => { }
            _                 => panic(f"a key of {n} bytes must be KeyLength")
        }
        match cbc_decrypt(noise(14, n), noise(15, 16), noise(16, 16)) {
            Err(KeyLength(_)) => { }
            _                 => panic(f"a key of {n} bytes must be KeyLength")
        }
    }
    let c = cipher(noise(17, 16))
    let iv_lengths: [5]size = [0, 12, 15, 17, 32]
    for i in 0..iv_lengths.len() {
        let n = iv_lengths[i]
        match c.ctr(noise(18, n), "data") {
            Err(IvLength(got)) => assert(got == n, "the IV length is reported")
            _                  => panic(f"a counter block of {n} bytes must be IvLength")
        }
        match c.cbc_encrypt(noise(18, n), "data") {
            Err(IvLength(_)) => { }
            _                => panic(f"an IV of {n} bytes must be IvLength")
        }
        match c.cbc_decrypt(noise(18, n), noise(19, 16)) {
            Err(IvLength(_)) => { }
            _                => panic(f"an IV of {n} bytes must be IvLength")
        }
    }
    let block_lengths: [5]size = [0, 1, 15, 17, 32]
    for i in 0..block_lengths.len() {
        let n = block_lengths[i]
        match c.encrypt_block(noise(20, n)) {
            Err(BlockLength(got)) => assert(got == n, "the length is reported")
            _                     => panic(f"{n} bytes are not a block")
        }
        match c.decrypt_block(noise(20, n)) {
            Err(BlockLength(_)) => { }
            _                   => panic(f"{n} bytes are not a block")
        }
    }
    let ct_lengths: [5]size = [0, 1, 15, 17, 47]
    for i in 0..ct_lengths.len() {
        let n = ct_lengths[i]
        match c.cbc_decrypt(noise(21, 16), noise(22, n)) {
            Err(BlockLength(got)) => assert(got == n, "the length is reported")
            _                     => panic(f"{n} bytes are not a CBC ciphertext")
        }
    }
    assert(Error.KeyLength(got: 5).message() == "an AES key is 16, 24 or 32 bytes, not 5", "the message of KeyLength")
    assert(strings.contains(Error.IvLength(got: 5).message(), "not 5"), "the message of IvLength")
    assert(strings.contains(Error.BlockLength(got: 5).message(), "5 bytes"), "the message of BlockLength")
    assert(strings.contains(Error.Padding.message(), "padding"), "the message of Padding")
}

// Four blocks go through the cipher at once; each must come out as it
// does alone, wherever it sits among the four.
@test fn four_blocks_at_once_are_four_blocks() {
    let c = cipher(noise(23, 24))
    let iv = "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"
    let stream = must(c.ctr(iv, strings.repeat("\x00", 16 * 9)))
    for b in 0..size(9) {
        mut counter = strbuf()
        for _ in 0..15 { counter.push_byte(0) }
        counter.push_byte(u8.truncate(b))
        assert(stream[16 * b..16 * b + 16] == must(c.encrypt_block(counter.into_string())), f"block {b} of the keystream")
    }
}

@bench fn ctr_64k(n: int) {
    let c = cipher(noise(1, 32))
    let iv = noise(2, 16)
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard c.ctr(iv, data) }
}

@bench fn cbc_encrypt_64k(n: int) {
    let c = cipher(noise(1, 32))
    let iv = noise(2, 16)
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard c.cbc_encrypt(iv, data) }
}

@bench fn cbc_decrypt_64k(n: int) {
    let c = cipher(noise(1, 32))
    let iv = noise(2, 16)
    let data = must(c.cbc_encrypt(iv, strings.repeat("x", 65536)))
    for _ in 0..n { discard c.cbc_decrypt(iv, data) }
}

@bench fn key_schedule_256(n: int) {
    let key = noise(1, 32)
    for _ in 0..n { discard new(key) }
}
