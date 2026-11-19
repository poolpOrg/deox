import "hex"
import "strings"

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("hex in the vectors")
}

// Small parameters, so that a test costs a millisecond.
fn small() -> Params {
    return Params{ memory_kib: 64, time: 1, parallelism: 2, salt_size: 16, hash_size: 32 }
}

// Limits just wide enough for the stored strings of vectors_test.aj.
fn tight() -> Limits {
    return Limits{ memory_kib: 1024, time: 3, parallelism: 4, bcrypt_cost: 6, pbkdf2_rounds: 1000, bcrypt_truncate: false }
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

@test fn hashes_made_by_other_libraries_verify() {
    var schemes = Map[string, int]()
    for v in stored {
        let pw = unhex(v.password)
        assert(checks(verify_within(pw, v.encoded, tight())), f"{v.scheme}: {v.encoded}")
        if v.scheme != "bcrypt" || pw.len() < 72 {
            assert(!checks(verify_within(pw + "x", v.encoded, tight())), f"{v.scheme}: {v.encoded} with another password")
        }
        assert(needs_rehash(v.encoded, defaults()), f"{v.scheme}: a hash from elsewhere is one to replace")
        schemes[v.scheme.copy()] = 1
    }
    assert(schemes.len() == 7, "Argon2id, Argon2i, Argon2d, scrypt, bcrypt and the two PBKDF2")
}

@test fn hash_and_verify_with_small_parameters() {
    let a = hash_with("correct horse", small()) or ""
    let b = hash_with("correct horse", small()) or ""
    assert(strings.starts_with(a, "$argon2id$v=19$m=64,t=1,p=2$"), f"the shape of {a}")
    // 22 characters of salt and 43 of hash.
    assert(a.len() == 28 + 22 + 1 + 43, f"the length of {a}")
    assert(a != b, "two salts, two strings")
    assert(checks(verify("correct horse", a)) && checks(verify("correct horse", b)), "both verify")
    assert(!checks(verify("correct horsf", a)) && !checks(verify("", a)) && !checks(verify("correct horse ", a)), "another password does not")
    let empty = hash_with("", small()) or ""
    assert(checks(verify("", empty)) && !checks(verify("x", empty)), "an empty password is a password")
    let bytes = hash_with("\x00\xff\x80 pass", small()) or ""
    assert(checks(verify("\x00\xff\x80 pass", bytes)) && !checks(verify("\x00\xff\x80 pasS", bytes)), "any bytes")
    var p = small()
    p.salt_size = 8
    p.hash_size = 64
    let wide = hash_with("pw", p) or ""
    assert(wide.len() == 28 + 11 + 1 + 86 && checks(verify("pw", wide)), f"other sizes: {wide}")
}

@test fn the_defaults_hash_and_verify() {
    // The one test at the real cost: 64 MiB, three passes, twice.
    let d = defaults()
    assert(d.memory_kib == 65536 && d.time == 3 && d.parallelism == 4 && d.salt_size == 16 && d.hash_size == 32, "the second option of RFC 9106")
    let stored = hash("correct horse battery staple") or ""
    assert(strings.starts_with(stored, "$argon2id$v=19$m=65536,t=3,p=4$") && stored.len() == 97, f"the shape of {stored}")
    assert(checks(verify("correct horse battery staple", stored)), "the password verifies")
    assert(!needs_rehash(stored, defaults()), "a fresh hash is current")
}

@test fn needs_rehash_follows_the_parameters() {
    let stored = hash_with("pw", small()) or ""
    assert(!needs_rehash(stored, small()), "the same parameters")
    assert(needs_rehash(stored, defaults()), "other parameters")
    var p = small()
    p.memory_kib = 128
    assert(needs_rehash(stored, p), "more memory wanted")
    p = small()
    p.memory_kib = 32
    assert(needs_rehash(stored, p), "less memory wanted is a change too")
    p = small()
    p.time = 2
    assert(needs_rehash(stored, p), "more passes wanted")
    p = small()
    p.parallelism = 1
    assert(needs_rehash(stored, p), "other lanes wanted")
    p = small()
    p.salt_size = 32
    assert(needs_rehash(stored, p), "another salt size wanted")
    p = small()
    p.hash_size = 24
    assert(needs_rehash(stored, p), "another hash size wanted")
    assert(needs_rehash("", small()) && needs_rehash("not a hash", small()) && needs_rehash(stored[..40], small()), "what cannot be read is replaced")
    assert(needs_rehash("$argon2i$" + stored[10..], small()) && needs_rehash("$argon2d$" + stored[10..], small()), "the other kinds of Argon2")
}

// An Argon2id string with these parameters and a salt and hash that
// decode, for testing what is refused before any work.
fn argon(m: string, t: string, p: string) -> string {
    return f"$argon2id$v=19$m={m},t={t},p={p}$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaA"
}

@test fn a_stored_string_cannot_ask_for_more_than_the_limits() {
    let l = tight()
    // At each cap the work is done; one beyond, it is refused.
    assert(!checks(verify_within("pw", argon("1024", "1", "1"), l)), "memory at the cap")
    assert(refuses(verify_within("pw", argon("1025", "1", "1"), l), "1025 KiB of memory, and the limit is 1024"), "memory beyond the cap")
    assert(!checks(verify_within("pw", argon("64", "3", "1"), l)), "passes at the cap")
    assert(refuses(verify_within("pw", argon("64", "4", "1"), l), "4 passes, and the limit is 3"), "passes beyond the cap")
    assert(!checks(verify_within("pw", argon("64", "1", "4"), l)), "lanes at the cap")
    assert(refuses(verify_within("pw", argon("64", "1", "5"), l), "5 lanes, and the limit is 4"), "lanes beyond the cap")
    // What the default limits refuse, without allocating it: 4 GiB,
    // a billion passes.
    assert(refuses(verify("pw", argon("4194304", "1", "1")), "4194304 KiB of memory, and the limit is 1048576"), "4 GiB")
    assert(refuses(verify("pw", argon("1048577", "1", "1")), "KiB of memory"), "a kilobyte over a gigabyte")
    assert(refuses(verify("pw", argon("4294967295", "1", "1")), "KiB of memory"), "all the memory the format can name")
    assert(refuses(verify("pw", argon("64", "17", "1")), "17 passes, and the limit is 16"), "17 passes")
    assert(refuses(verify("pw", argon("64", "4294967295", "1")), "passes"), "four billion passes")
    assert(refuses(verify("pw", argon("1024", "1", "17")), "17 lanes, and the limit is 16"), "17 lanes")
    // scrypt: 128 r N bytes of table within the memory.
    let tail = "$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaA"
    assert(!checks(verify_within("pw", "$scrypt$ln=10,r=8,p=1" + tail, l)), "scrypt at the cap: 1 MiB")
    assert(refuses(verify_within("pw", "$scrypt$ln=11,r=8,p=1" + tail, l), "KiB of memory, and the limit is 1024"), "scrypt beyond the cap")
    assert(refuses(verify_within("pw", "$scrypt$ln=4,r=8,p=5" + tail, l), "5 runs of scrypt, and the limit is 4"), "scrypt runs beyond the cap")
    assert(refuses(verify("pw", "$scrypt$ln=21,r=8,p=1" + tail), "KiB of memory"), "scrypt asking for 2 GiB")
    assert(refuses(verify("pw", "$scrypt$ln=63,r=4294967295,p=1" + tail), "password:"), "scrypt asking for everything")
    // bcrypt and PBKDF2.
    let b = "$2b$07$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyzABCDC"
    assert(refuses(verify_within("pw", b, l), "7 as a bcrypt cost, and the limit is 6"), "a bcrypt cost beyond the cap")
    assert(refuses(verify("pw", "$2b$17$" + b[7..]), "17 as a bcrypt cost, and the limit is 16"), "a bcrypt cost beyond the default cap")
    assert(refuses(verify("pw", "$2b$31$" + b[7..]), "31 as a bcrypt cost"), "the highest bcrypt cost")
    let k = "$c2FsdA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
    assert(!checks(verify_within("pw", "$pbkdf2-sha256$1000" + k, l)), "PBKDF2 at the cap")
    assert(refuses(verify_within("pw", "$pbkdf2-sha256$1001" + k, l), "1001 rounds of PBKDF2, and the limit is 1000"), "PBKDF2 beyond the cap")
    assert(refuses(verify("pw", "$pbkdf2-sha256$10000001" + k), "rounds of PBKDF2"), "PBKDF2 beyond the default cap")
    assert(refuses(verify("pw", "$pbkdf2-sha256$4294967295" + k), "rounds of PBKDF2"), "four billion rounds")
    let d = limits()
    assert(d.memory_kib == 1048576 && d.time == 16 && d.parallelism == 16 && d.bcrypt_cost == 16 && d.pbkdf2_rounds == 10000000 && !d.bcrypt_truncate, "the default limits")
}

@test fn malformed_strings_are_errors() {
    let good = hash_with("pw", small()) or ""
    assert(checks(verify("pw", good)), "the string to damage")
    let f = strings.split(good, "$")
    let salt = f[4]
    let tag = f[5]
    assert(refuses(verify("pw", ""), "does not begin with a $"), "empty")
    assert(refuses(verify("pw", "$"), "does not begin with a $"), "a lone $")
    assert(refuses(verify("pw", "pw"), "does not begin with a $"), "the password itself")
    assert(refuses(verify("pw", "$argon2id"), "no field after"), "only a name")
    assert(refuses(verify("pw", "$md5$abc$def"), "the scheme $md5$"), "a scheme not read")
    assert(refuses(verify("pw", "$1$abc$def"), "the scheme $1$") && refuses(verify("pw", "$6$abc$def"), "the scheme $6$"), "the crypt schemes")
    assert(refuses(verify("pw", "$argon2$v=19$m=64,t=1,p=2$" + salt + "$" + tag), "the scheme $argon2$"), "argon2 without a kind")
    assert(refuses(verify("pw", "$ARGON2ID$v=19$m=64,t=1,p=2$" + salt + "$" + tag), "the scheme $ARGON2ID$"), "another case")
    assert(refuses(verify("pw", "$2x$04$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyzABCDC"), "the scheme $2x$"), "bcrypt's bug scheme")
    assert(refuses(verify("pw", "$pbkdf2$7$c2FsdA$AAAA"), "the scheme $pbkdf2$"), "PBKDF2 over SHA-1")
    // Truncated, at every length.
    for n in 0..good.len() {
        let cut = good[..n]
        match verify("pw", cut) {
            Ok(same) => assert(!same && n > 51, f"cut to {n}: {cut}")
            Err(_)   => { }
        }
    }
    // A cut inside the hash may still decode, to a shorter hash that
    // is not the password's: the length of an Argon2 hash is hashed.
    assert(!checks(verify("pw", good[..good.len() - 3])), "a shorter hash does not verify")
    // Trailing data.
    assert(refuses(verify("pw", good + "$"), "five fields"), "a trailing $")
    assert(refuses(verify("pw", good + "$extra"), "five fields"), "an extra field")
    assert(refuses(verify("pw", good + "\n"), "hash is not base 64"), "a trailing newline")
    assert(refuses(verify("pw", good + " "), "hash is not base 64"), "a trailing space")
    assert(refuses(verify("pw", good + "="), "hash is not base 64"), "padding")
    assert(refuses(verify("pw", good + "\x00"), "hash is not base 64"), "a trailing zero byte")
    assert(refuses(verify("pw", " " + good), "does not begin"), "a leading space")
    // Versions.
    assert(refuses(verify("pw", "$argon2id$v=16$m=64,t=1,p=2$" + salt + "$" + tag), "Argon2 version v=16"), "version 1.0")
    assert(refuses(verify("pw", "$argon2id$v=20$m=64,t=1,p=2$" + salt + "$" + tag), "Argon2 version v=20"), "a version to come")
    assert(refuses(verify("pw", "$argon2id$v=019$m=64,t=1,p=2$" + salt + "$" + tag), "Argon2 version"), "a version with a zero")
    assert(refuses(verify("pw", "$argon2id$m=64,t=1,p=2$" + salt + "$" + tag), "five fields"), "no version, as 1.0 wrote it")
    assert(refuses(verify("pw", "$argon2id$$m=64,t=1,p=2$" + salt + "$" + tag), "not v=19"), "an empty version")
    // Parameters.
    let bad = [
        "m=64,t=1", "m=64,t=1,p=2,", "m=64,t=1,p=2,p=2", "m=64,m=64,t=1,p=2", "t=1,m=64,p=2", "m=64,p=2,t=1", "m=64,t=1,p=2,keyid=AAAA",
        "m=64,t=1,p=2,data=AAAA", "m=64, t=1, p=2", "m=64;t=1;p=2", "M=64,t=1,p=2", "m=064,t=1,p=2", "m=+64,t=1,p=2", "m=-64,t=1,p=2",
        "m=6 4,t=1,p=2", "m=0x40,t=1,p=2", "m=64.0,t=1,p=2", "m=,t=1,p=2", "m,t=1,p=2", "=64,t=1,p=2", "m=64,t=,p=2",
        "m=64,t=1,p=", "m=4294967296,t=1,p=2", "m=64,t=4294967296,p=2", "m=64,t=1,p=4294967296", "m=99999999999999999999,t=1,p=2",
        "m=18446744073709551616,t=1,p=2", "m=64,t=18446744073709551617,p=2", "m=64,t=1,p=340282366920938463463374607431768211456",
        "m=64,t=1,p=2\x00", "", ",,",
    ]
    for params in bad {
        let s = f"$argon2id$v=19${params}${salt}${tag}"
        assert(refuses(verify("pw", s), "parameters are not m=N,t=N,p=N"), f"the parameters {params}")
    }
    // Parameters that parse and that Argon2 does not take.
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=0,p=2${salt}${tag}"), "0 passes"), "no passes")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=1,p=0${salt}${tag}"), "0 lanes"), "no lanes")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=7,t=1,p=1${salt}${tag}"), "7 KiB"), "too little memory")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=15,t=1,p=2${salt}${tag}"), "15 KiB of memory for 2 lanes"), "too little memory per lane")
    // Base 64.
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=1,p=2${salt}=${tag}"), "salt is not base 64"), "a padded salt")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=1,p=2$c2FsdHNhbHQ*${tag}"), "salt is not base 64"), "a salt outside the alphabet")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=1,p=2$c2FsdHNhbHQ.${tag}"), "salt is not base 64"), "passlib's dot in an Argon2 salt")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=1,p=2$c2FsdHNhbHRzY${tag}"), "salt is not base 64"), "a length no encoder writes")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=1,p=2$c2FsdHNhbHR${tag}"), "salt is not base 64"), "stray bits after the last byte")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=1,p=2$c2FsdA${tag}"), "salt of 4 bytes"), "a salt too short")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=1,p=2$${tag}"), "salt of 0 bytes"), "no salt")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=1,p=2${salt}$"), "hash of 0 bytes"), "no hash")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=1,p=2${salt}$AAAA"), "hash of 3 bytes"), "a hash too short")
    assert(refuses(verify("pw", f"$argon2id$v=19$m=64,t=1,p=2${salt}${tag}_"), "hash is not base 64"), "the URL alphabet")
    // Too long to be a stored hash.
    assert(refuses(verify("pw", good + strings.repeat("A", 1024)), "more than 1024"), "a kilobyte of hash")
    assert(refuses(verify("pw", strings.repeat("$", 5000)), "more than 1024"), "five thousand $")
    // The other schemes.
    let tail = "$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaA"
    assert(refuses(verify("pw", "$scrypt$ln=4,r=8" + tail), "ln=N,r=N,p=N"), "scrypt with a parameter missing")
    assert(refuses(verify("pw", "$scrypt$n=16,r=8,p=1" + tail), "ln=N,r=N,p=N"), "scrypt with N and not its logarithm")
    assert(refuses(verify("pw", "$scrypt$ln=4,r=8,p=1" + tail + "$"), "four fields"), "scrypt with a trailing $")
    assert(refuses(verify("pw", "$scrypt$ln=4,r=8,p=1$c2Fs.A$aGFzaA"), "salt is not base 64"), "scrypt with passlib's dot")
    assert(refuses(verify("pw", "$scrypt$ln=0,r=8,p=1" + tail), "ln = 0"), "scrypt with N of one")
    assert(refuses(verify("pw", "$scrypt$ln=64,r=8,p=1" + tail), "ln = 64"), "scrypt with N beyond the machine")
    assert(refuses(verify("pw", "$scrypt$ln=4,r=0,p=1" + tail), "r is zero"), "scrypt with r of zero")
    assert(refuses(verify("pw", "$scrypt$ln=4,r=8,p=0" + tail), "p = 0"), "scrypt with p of zero")
    assert(refuses(verify("pw", "$scrypt$ln=16,r=1,p=1" + tail), "N = 65536"), "scrypt with N too large for r")
    assert(refuses(verify("pw", "$scrypt$ln=4,r=8,p=1$c2FsdA$"), "hash of 0 bytes"), "scrypt with no hash")
    assert(refuses(verify("pw", "$scrypt$ln=4,r=8,p=1$c2FsdA$aGFzaGhhc2hoYXNoaGFz"), "hash of 15 bytes, where at least 16"), "scrypt with a short hash")
    assert(refuses(verify("pw", "$2b$04$short"), "60"), "a short bcrypt string")
    assert(refuses(verify("pw", "$2b$04$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyzABCDC$"), "61"), "bcrypt with a trailing $")
    assert(refuses(verify("pw", "$2b$03$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyzABCDC"), "cost of 3"), "a bcrypt cost too low")
    let k = "$c2FsdA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
    assert(refuses(verify("pw", "$pbkdf2-sha256$0" + k), "iteration count is zero"), "PBKDF2 with no rounds")
    assert(refuses(verify("pw", "$pbkdf2-sha256$07" + k), "rounds are not"), "PBKDF2 rounds with a zero in front")
    assert(refuses(verify("pw", "$pbkdf2-sha256$" + k), "rounds are not"), "PBKDF2 with empty rounds")
    assert(refuses(verify("pw", "$pbkdf2-sha256$7$c2Fs+A$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"), "salt is not passlib's"), "PBKDF2 with a plus")
    assert(refuses(verify("pw", "$pbkdf2-sha256$7$c2FsdA$AAAA"), "hash of 3 bytes"), "PBKDF2 with a short hash")
    assert(refuses(verify("pw", "$pbkdf2-sha512$7" + k), "hash of 32 bytes, where this PBKDF2 has 64"), "the hash of the other PBKDF2")
    assert(refuses(verify("pw", "$pbkdf2-sha256$7" + k + "$"), "four fields"), "PBKDF2 with a trailing $")
}

@test fn bcrypt_reads_seventy_two_bytes() {
    var hashed = ""
    for v in stored {
        if v.scheme == "bcrypt" && unhex(v.password).len() == 72 { hashed = v.encoded.copy() }
    }
    assert(hashed.len() == 60, "a stored bcrypt hash of a 72-byte password")
    var pw = ""
    for v in stored {
        if v.encoded == hashed { pw = unhex(v.password) }
    }
    assert(checks(verify_within(pw, hashed, tight())), "72 bytes verify")
    assert(refuses(verify_within(pw + "tail", hashed, tight()), "76 bytes against a bcrypt hash"), "a longer attempt is an error")
    var l = tight()
    l.bcrypt_truncate = true
    assert(checks(verify_within(pw + "tail", hashed, l)), "unless cutting is asked for")
    assert(!checks(verify_within("x" + pw, hashed, l)), "and then the first 72 bytes still count")
}

@test fn parameters_out_of_range_are_errors_when_hashing() {
    var p = small()
    p.memory_kib = 4
    assert(refuses(hash_with("pw", p), "4 KiB"), "too little memory")
    p = small()
    p.time = 0
    assert(refuses(hash_with("pw", p), "0 passes"), "no passes")
    p = small()
    p.parallelism = 0
    assert(refuses(hash_with("pw", p), "0 lanes"), "no lanes")
    p = small()
    p.salt_size = 7
    assert(refuses(hash_with("pw", p), "salt of 7 bytes"), "a salt too short")
    p = small()
    p.hash_size = 15
    assert(refuses(hash_with("pw", p), "hash of 15 bytes"), "a hash too short")
    p = small()
    p.hash_size = 65
    assert(refuses(hash_with("pw", p), "hash of 65 bytes"), "a hash too long")
}

// A xorshift generator: the fuzzing below must be the same every run.
struct Rng { x: u64 }

fn (r: inout Rng) next() -> u64 {
    r.x = r.x ^ (r.x << 13)
    r.x = r.x ^ (r.x >> 7)
    r.x = r.x ^ (r.x << 17)
    return r.x
}

fn (r: inout Rng) below(n: size) -> size {
    return size(r.next() % u64(n))
}

// A byte that means something to a parser, or any byte.
fn (r: inout Rng) byte() -> u8 {
    let special = "$,=+./-0123456789mtpvlnr \x00\xff"
    if r.below(3) == 0 { return u8.truncate(r.next()) }
    return special[r.below(special.len())]
}

// One mutation of s.
fn mutate(s: string, r: inout Rng) -> string {
    let numbers = [
        "0",
        "00",
        "4294967295",
        "4294967296",
        "18446744073709551616",
        "99999999999999999999999999",
        "-1",
        "+1",
        "1e9",
        "0x10",
        "",
    ]
    var out = strbuf()
    let at = r.below(s.len() + 1)
    let kind = r.below(8)
    if kind == 0 && at < s.len() {
        // A byte replaced.
        out.push(s[..at])
        out.push_byte(r.byte())
        out.push(s[at + 1..])
    } else if kind == 1 && at < s.len() {
        // A byte removed.
        out.push(s[..at])
        out.push(s[at + 1..])
    } else if kind == 2 {
        // A byte put in.
        out.push(s[..at])
        out.push_byte(r.byte())
        out.push(s[at..])
    } else if kind == 3 {
        // Cut short.
        out.push(s[..at])
    } else if kind == 4 {
        // A piece said twice.
        let end = at + r.below(s.len() - at + 1)
        out.push(s[..end])
        out.push(s[at..])
    } else if kind == 5 {
        // A run of digits replaced by a number that is not one, or is
        // too large.
        var a = at
        while a < s.len() && (s[a] < '0' || s[a] > '9') { a += 1 }
        var b = a
        while b < s.len() && s[b] >= '0' && s[b] <= '9' { b += 1 }
        out.push(s[..a])
        out.push(numbers[r.below(numbers.len())])
        out.push(s[b..])
    } else if kind == 6 {
        // Two fields changed places.
        let f = strings.split(s, "$")
        let i = r.below(f.len())
        let j = r.below(f.len())
        for k in 0..f.len() {
            if k > 0 { out.push_byte('$') }
            out.push(if k == i { f[j] } else if k == j { f[i] } else { f[k] })
        }
    } else {
        // A bit flipped.
        if s.len() == 0 { return "" }
        let i = at % s.len()
        out.push(s[..i])
        out.push_byte(s[i] ^ (u8(1) << u8(r.below(8))))
        out.push(s[i + 1..])
    }
    return out.into_string()
}

// A string from nothing: pieces that stored hashes are made of, in any
// order.
fn generate(r: inout Rng) -> string {
    let pieces = [
        "$", "$", "$", "argon2id", "argon2i", "argon2d", "scrypt", "2b", "2a", "2y", "pbkdf2-sha256", "pbkdf2-sha512", "v=19", "v=16", "m=", "t=", "p=",
        "ln=", "r=", ",", ",", "=", "64", "1", "2", "4", "0", "04", "4294967295", "4294967296", "c2FsdHNhbHRzYWx0",
        "aGFzaGhhc2hoYXNoaGFzaA", "abcdefghijklmnopqrstuu", "abcdefghijklmnopqrstuvwxyzABCDC", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", ".",
        "+", "/", "\x00",
    ]
    var out = strbuf()
    let n = r.below(14)
    for _ in 0..n { out.push(pieces[r.below(pieces.len())]) }
    return out.into_string()
}

// Whether a mutated string may verify all the same: it is the string
// again; or a scrypt string in which only the hash differs, since a
// shorter output of scrypt is the beginning of a longer one, so that
// a hash cut short is the right hash of its length, and so is, once
// in 256, a hash with one byte more; or a bcrypt string that differs
// where bcrypt does not look, in the letter of its scheme or the
// spare bits of its salt.
fn may_verify(original: string, mutated: string) -> bool {
    if mutated == original { return true }
    if strings.starts_with(original, "$scrypt$") {
        let a = strings.split(original, "$")
        let b = strings.split(mutated, "$")
        return b.len() == 5 && a[2] == b[2] && a[3] == b[3]
    }
    if !strings.starts_with(original, "$2") || mutated.len() != original.len() { return false }
    for i in 0..original.len() {
        if mutated[i] != original[i] && i != 2 && i != 28 { return false }
    }
    return true
}

@test fn the_parser_survives_mutations_and_noise() {
    // Limits that keep every accepted string cheap, since a mutation
    // may leave a string valid at another cost.
    let l = Limits{ memory_kib: 128, time: 2, parallelism: 4, bcrypt_cost: 4, pbkdf2_rounds: 100, bcrypt_truncate: false }
    var seeds = List[string]()
    var passwords = List[string]()
    for v in stored {
        match verify_within(unhex(v.password), v.encoded, l) {
            Ok(same) => {
                assert(same, "a stored string within the limits verifies")
                seeds.push(v.encoded.copy())
                passwords.push(unhex(v.password))
            }
            Err(_)   => { }
        }
    }
    assert(seeds.len() >= 20, f"{seeds.len()} stored strings within the fuzzing limits")
    var r = Rng{ x: 0x2026_1119_0BAD_5EED }
    var errors: size = 0
    var wrong: size = 0
    var right: size = 0
    for round in 0..size(4000) {
        let i = r.below(seeds.len())
        var s = mutate(seeds[i], &r)
        // Sometimes a second mutation on top.
        if r.below(4) == 0 { s = mutate(s, &r) }
        match verify_within(passwords[i], s, l) {
            Ok(true)  => {
                assert(may_verify(seeds[i], s), f"round {round}: {s} verifies, a mutation of {seeds[i]}")
                right += 1
            }
            Ok(false) => wrong += 1
            Err(_)    => errors += 1
        }
        discard needs_rehash(s, small())
    }
    for _ in 0..size(4000) {
        let s = generate(&r)
        match verify_within("pw", s, l) {
            Ok(true)  => panic(f"noise verifies: {s}")
            Ok(false) => wrong += 1
            Err(_)    => errors += 1
        }
        discard needs_rehash(s, small())
    }
    // Most damage is an error, some leaves a string that is another
    // hash, and both happened.
    assert(errors > 4000 && wrong > 100, f"{errors} errors, {wrong} wrong, {right} unchanged")
}

@bench fn hash_with_one_megabyte(n: int) {
    let p = Params{ memory_kib: 1024, time: 1, parallelism: 1, salt_size: 16, hash_size: 32 }
    for _ in 0..n { discard hash_with("correct horse battery staple", p) }
}

@bench fn verify_a_malformed_string(n: int) {
    for _ in 0..n { discard verify("pw", "$argon2id$v=19$m=65536,t=3,p=4,p=4$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaA") }
}
