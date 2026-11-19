import "hex"
import "strings"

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

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("hex in the vectors")
}

fn checks(r: Result[bool, Error]) -> bool {
    return match r {
        Ok(same) => same
        Err(e)   => panic(e.message())
    }
}

fn refuses[T](r: Result[T, Error], want: string) -> bool {
    return match r {
        Ok(_)  => false
        Err(e) => strings.contains(e.message(), want)
    }
}

@test fn published_hashes() {
    var long: size = 0
    for v in published {
        let password = unhex(v.password)
        if password.len() > max_password {
            // Longer than bcrypt reads: an error unless cutting is asked for.
            assert(refuses(verify(password, v.encoded), "of which bcrypt would use the first 72"), "a long password is refused")
            assert(checks(verify_truncated(password, v.encoded)) == v.verifies, f"{v.source}: {v.encoded}, cut")
            long += 1
            continue
        }
        assert(checks(verify(password, v.encoded)) == v.verifies, f"{v.source}: {v.encoded}")
        if v.verifies && password.len() < max_password && (cost_of(v.encoded) or 31) <= 5 {
            assert(!checks(verify(password + "x", v.encoded)), f"{v.source}: {v.encoded} with another password")
        }
    }
    assert(long >= 1, "the vectors whose password is longer than 72 bytes")
}

@test fn the_scheme_of_the_old_bug_is_refused() {
    assert(refused.len() > 0, "the $2x$ vectors")
    for v in refused {
        assert(refuses(verify(unhex(v.password), v.encoded), "the scheme $2x$"), f"{v.encoded} is refused")
    }
}

@test fn costs_and_lengths() {
    let data = input(3000)
    var sb = strbuf()
    for i in 1000..size(1072) { sb.push_byte(if data[i] == 0 { 0x80 } else { data[i] }) }
    let passwords = sb.into_string()
    for c in grid {
        let password = passwords[..c.password]
        let got = hash_with_salt(password, c.cost, data[c.salt..c.salt + 16]) or ""
        assert(got == c.encoded, f"cost {c.cost}, {c.password} bytes: {got}")
        assert((cost_of(c.encoded) or 0) == c.cost, "the cost read back")
    }
    // Verifying, at the lowest cost.
    for c in grid {
        if c.cost != 4 { continue }
        let password = passwords[..c.password]
        assert(checks(verify(password, c.encoded)), f"{c.password} bytes verify")
        assert(!checks(verify(password[..c.password / 2] + "!", c.encoded)), "another password does not")
        // The same hash under the other two names of the scheme.
        assert(checks(verify(password, "$2a$" + c.encoded[4..])) && checks(verify(password, "$2y$" + c.encoded[4..])), "$2a$ and $2y$")
    }
}

@test fn seventy_two_bytes_and_no_more() {
    let salt = "0123456789abcdef"
    let base = strings.repeat("p", 72)
    let encoded = hash_with_salt(base, 4, salt) or ""
    assert(encoded.len() == 60, "72 bytes are hashed")
    assert(refuses(hash_with_salt(base + "x", 4, salt), "a password of 73 bytes"), "73 bytes are an error")
    assert(refuses(hash(base + "x", 4), "73 bytes") && refuses(verify(base + "x", encoded), "73 bytes"), "to hash and to verify")
    // Cut, every password with those 72 bytes in front is the same.
    assert(checks(verify_truncated(base + "x", encoded)) && checks(verify_truncated(base + "another tail", encoded)), "verify_truncated cuts")
    let cut = hash_truncated(base + "tail", 4) or ""
    assert(checks(verify(base, cut)), "hash_truncated cuts")
    // The byte after the password counts up to there: 71 and 72 differ.
    assert(!checks(verify(base[..71], encoded)), "71 bytes are another password")
    // A zero byte is a byte.
    let zero = hash_with_salt("abc\x00def", 4, salt) or ""
    assert(checks(verify("abc\x00def", zero)) && !checks(verify("abc", zero)) && !checks(verify("abc\x00deg", zero)), "a zero byte does not end the password")
}

@test fn hash_makes_a_fresh_salt() {
    let a = hash("password", 4) or ""
    let b = hash("password", 4) or ""
    assert(a.len() == 60 && strings.starts_with(a, "$2b$04$"), f"the shape of {a}")
    assert(a != b, "two salts")
    assert(checks(verify("password", a)) && checks(verify("password", b)) && !checks(verify("Password", a)), "both verify")
    assert((cost_of(a) or 0) == 4, "the cost")
    assert(default_cost == 12 && min_cost == 4 && max_cost == 31 && salt_size == 16, "the constants")
}

@test fn bad_requests_are_errors() {
    let salt = "0123456789abcdef"
    assert(refuses(hash("pw", 3), "cost of 3") && refuses(hash("pw", 32), "cost of 32"), "costs out of range")
    assert(refuses(hash_with_salt("pw", 4, "short"), "salt of 5") && refuses(hash_with_salt("pw", 4, salt + "x"), "salt of 17"), "salt lengths")
}

@test fn malformed_hashes_are_errors() {
    let good = hash_with_salt("password", 4, "0123456789abcdef") or ""
    assert(checks(verify("password", good)), "the hash to damage")
    assert(refuses(verify("password", ""), "does not begin"), "empty")
    assert(refuses(verify("password", "$2b$"), "60"), "only a scheme")
    assert(refuses(verify("password", good[..59]), "59 characters"), "one short")
    assert(refuses(verify("password", good + "x"), "61 characters"), "one long")
    assert(refuses(verify("password", good + "\n"), "61 characters"), "a newline after")
    assert(refuses(verify("password", "x" + good[1..]), "does not begin"), "no $")
    assert(refuses(verify("password", "$2z$" + good[4..]), "the scheme $2z$"), "another scheme")
    assert(refuses(verify("password", "$2$0" + good[4..]), "the scheme $2$"), "the first scheme of all")
    assert(refuses(verify("password", "$3b$" + good[4..]), "the scheme $3b$"), "another number")
    assert(refuses(verify("password", "$2b$4$" + good[6..]), "two digits"), "a cost of one digit")
    assert(refuses(verify("password", "$2b$03$" + good[7..]), "cost of 3"), "a cost too low")
    assert(refuses(verify("password", "$2b$32$" + good[7..]), "cost of 32"), "a cost too high")
    assert(refuses(verify("password", "$2b$99$" + good[7..]), "cost of 99"), "a cost far too high")
    assert(refuses(verify("password", "$2b$-4$" + good[7..]), "two digits"), "a sign")
    assert(refuses(verify("password", "$2b$04." + good[7..]), "two digits"), "no $ after the cost")
    assert(refuses(verify("password", good[..10] + "!" + good[11..]), "salt"), "a salt outside the alphabet")
    assert(refuses(verify("password", good[..40] + "=" + good[41..]), "hash"), "a hash outside the alphabet")
    assert(refuses(verify("password", good[..40] + "\x00" + good[41..]), "hash"), "a zero byte in the hash")
    // The last character of the hash holds four bits: two are padding.
    assert(refuses(verify("password", good[..59] + "/"), "hash"), "padding bits set in the hash")
    assert(refuses(cost_of("$2b$04$short"), "characters") && refuses(cost_of("$2x$" + good[4..]), "scheme"), "cost_of reports the same")
    // Padding bits set in the salt are ignored, as everywhere.
    let c = good[28]
    let other: u8 = if c == '.' { '/' } else if c == 'O' { 'P' } else if c == 'e' { 'f' } else { 'v' }
    var loose = strbuf()
    loose.push(good[..28])
    loose.push_byte(other)
    loose.push(good[29..])
    assert(checks(verify("password", loose.into_string())), "padding bits set in the salt")
}

@bench fn bcrypt_cost_4(n: int) {
    for _ in 0..n { discard hash_with_salt("password", 4, "0123456789abcdef") }
}

@bench fn bcrypt_cost_8(n: int) {
    for _ in 0..n { discard hash_with_salt("password", 8, "0123456789abcdef") }
}
