import "hex"
import "sha256"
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

// A List of the numbers, so that the loops over them are not unrolled.
fn list(xs: []size) -> List[size] {
    mut out = List[size]()
    for x in xs { out.push(x) }
    return out
}

fn key_of(password: string, salt: string, n: size, r: size, p: size, len: size) -> string {
    return match derive(password, salt, n, r, p, len) {
        Ok(key) => key
        Err(e)  => panic(e.message())
    }
}

@test fn rfc_7914_vectors() {
    for v in rfc {
        let got = hex.encode(key_of(v.password, v.salt, v.n, v.r, v.p, 64))
        assert(got == v.key, f"RFC 7914, N={v.n} r={v.r} p={v.p}: {got}")
    }
}

@test fn the_grid() {
    let data = input(3000)
    let again = list([0, 1, 2])
    mut acc = sha256.new()
    mut i: size = 0
    for n in list([2, 16, 1024]) {
        for r in list([1, 2, 8]) {
            for p in list([1, 2, 4]) {
                for _ in again {
                    let len = 1 + (i * 13) % 70
                    let key = key_of(data[1000..1000 + (i * 7) % 71], data[2000..2000 + (i * 5) % 34], n, r, p, len)
                    assert(key.len() == len, "the length asked for")
                    acc.update(key)
                    i += 1
                }
            }
        }
    }
    assert(acc.hex_sum() == grid, f"the grid: {acc.hex_sum()}")
}

@test fn cases_up_to_sixteen_megabytes() {
    let data = input(3000)
    for c in cases {
        let got = hex.encode(key_of(data[1000..1000 + c.password], data[2000..2000 + c.salt], c.n, c.r, c.p, c.len))
        assert(got == c.key, f"N={c.n} r={c.r} p={c.p} len={c.len}: {got}")
    }
}

fn refused(r: Result[string, Error], want: string) -> bool {
    return match r {
        Ok(_)  => false
        Err(e) => strings.contains(e.message(), want)
    }
}

@test fn parameters_out_of_range_are_errors() {
    assert(refused(derive("pw", "salt", 0, 8, 1, 32), "N = 0"), "N of zero")
    assert(refused(derive("pw", "salt", 1, 8, 1, 32), "N = 1"), "N of one")
    assert(refused(derive("pw", "salt", 3, 8, 1, 32), "N = 3"), "N that is not a power of two")
    assert(refused(derive("pw", "salt", 1000, 8, 1, 32), "N = 1000"), "N that is nearly one")
    assert(refused(derive("pw", "salt", 65536, 1, 1, 32), "N = 65536"), "N too large for r = 1")
    assert(!refused(derive("pw", "salt", 32768, 1, 1, 32), ""), "the largest N for r = 1")
    assert(refused(derive("pw", "salt", 16, 0, 1, 32), "r is zero"), "r of zero")
    assert(refused(derive("pw", "salt", 16, 8, 0, 32), "p = 0"), "p of zero")
    assert(refused(derive("pw", "salt", 16, 0x4000_0000, 1, 32), "r = 1073741824"), "r * p of 2^30")
    assert(refused(derive("pw", "salt", 16, 0x8000, 0x8000, 32), "r = 32768 and p = 32768"), "r * p of 2^30, the other way")
    assert(refused(derive("pw", "salt", 16, 0x7FFF_FFFF_FFFF_FFFF, 0x7FFF_FFFF_FFFF_FFFF, 32), "r ="), "r * p that overflows")
    assert(refused(derive("pw", "salt", 16, 8, 1, 0), "output of 0"), "no output")
    assert(refused(derive("pw", "salt", 16, 8, 1, 32 * 0xFFFF_FFFF + 1), "output of 137438953441"), "too much output")
    assert(!refused(derive("", "", 2, 1, 1, 1), ""), "the smallest request is in range")
}

@test fn memory_is_capped() {
    // N = 2^20 and r = 8 is 1 GiB and a little, within the default cap;
    // twice that is not.
    assert(match check(1 << 20, 8, 1, 32, default_max_memory) { Ok(_) => true, Err(_) => false }, "N = 2^20 at r = 8 is within the default cap")
    assert(refused(derive("pw", "salt", 1 << 21, 8, 1, 32), "bytes of memory"), "over the default cap")
    assert(refused(derive("pw", "salt", 1 << 20, 16, 1, 32), "bytes of memory"), "over the default cap by r")
    assert(refused(derive("pw", "salt", size(1) << 62, 8, 1, 32), "bytes of memory"), "a cost that overflows")
    assert(refused(derive_within("pw", "salt", 1024, 8, 1, 32, 1 << 20), "1052672 bytes of memory, and the cap is 1048576"), "over a cap given")
    assert(!refused(derive_within("pw", "salt", 1024, 8, 1, 32, 1052672), ""), "exactly a cap given")
    assert(memory(1024, 8, 1) == 1024 * (1024 + 4) && memory(16384, 8, 1) == 1024 * (16384 + 4), "the memory of the usual parameters")
    assert(memory(size(1) << 62, 1 << 20, 4) == 0xFFFF_FFFF_FFFF_FFFF, "memory saturates")
    assert(match check(16, 8, 1, 32, default_max_memory) { Ok(_) => true, Err(_) => false }, "check accepts what derive would")
    assert(match check(16, 8, 1, 32, 100) { Ok(_) => false, Err(_) => true }, "check refuses what derive would")
    assert(derive_within("pw", "salt", 16, 8, 1, 32, 1 << 20) == derive("pw", "salt", 16, 8, 1, 32), "the cap changes nothing else")
}

@test fn every_input_counts() {
    let base = key_of("password", "salt", 16, 2, 2, 32)
    assert(key_of("password", "salt", 16, 2, 2, 32) == base, "the same inputs give the same key")
    assert(key_of("passwore", "salt", 16, 2, 2, 32) != base, "the password")
    assert(key_of("password", "salu", 16, 2, 2, 32) != base, "the salt")
    assert(key_of("password", "salt", 32, 2, 2, 32) != base, "N")
    assert(key_of("password", "salt", 16, 3, 2, 32) != base, "r")
    assert(key_of("password", "salt", 16, 2, 3, 32) != base, "p")
    assert(key_of("password", "salt", 16, 2, 2, 64)[..32] == base, "a longer output starts the same, as PBKDF2's does")
}

@bench fn scrypt_n_1024_r_8(n: int) {
    for _ in 0..n { discard derive("password", "0123456789abcdef", 1024, 8, 1, 32) }
}

@bench fn scrypt_n_16_r_1(n: int) {
    for _ in 0..n { discard derive("password", "0123456789abcdef", 16, 1, 1, 32) }
}
