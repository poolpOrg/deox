// Storing and checking the passwords of users: the one package an
// application should call for it.
//
//   // when a user sets a password: keep the string
//   let stored = password.hash(pw)?
//
//   // when a user logs in
//   if password.verify(attempt, stored)? {
//       if password.needs_rehash(stored, password.defaults()) {
//           save(user, password.hash(attempt)?)      // upgrade an old hash while the password is at hand
//       }
//       ...
//   }
//
// Never store a password, and never store a plain hash of one: SHA-256
// of a password, salted or not, falls to a graphics card at billions
// of guesses a second. `hash` runs Argon2id, which makes every guess
// cost tens of megabytes of memory and a noticeable time, under a
// fresh random salt of 16 bytes, and returns one string that holds
// the algorithm, its parameters, the salt and the hash:
//
//   $argon2id$v=19$m=65536,t=3,p=4$c2FsdHNhbHRzYWx0c2FsdA$...
//
// That string is all there is to store. `verify` reads the parameters
// back out of it, computes the hash of the attempt and compares in
// time that does not depend on where the two differ.
//
// The parameters are a cost, and the cost is tuned to the hardware.
// `defaults()` is the second recommended option of RFC 9106, section
// 4: 64 MiB of memory, 3 passes, 4 lanes, about a tenth of a second
// on a current machine. Measure it on the machine that will serve
// logins, raise the memory as far as the login can bear, and pass the
// result to `hash_with`: a login that takes 100 ms costs an attacker
// the same for each guess, with the same memory. Lower them only when
// measured load demands it, and not below OWASP's minimum of 19 MiB
// and 2 passes. When the parameters change, `needs_rehash` says which
// stored hashes are older, so that each is replaced at the next login
// of its user.
//
// `verify` also takes the hashes an application already has, so that
// a user table can move here without a reset: Argon2i and Argon2d in
// the same form; scrypt as `$scrypt$ln=16,r=8,p=1$salt$hash`, which
// is what Python's passlib writes and the PHC string format too, ln
// being the logarithm of N; bcrypt as `$2b$`, `$2a$` and `$2y$`; and
// PBKDF2 as passlib's `$pbkdf2-sha256$rounds$salt$hash` and
// `$pbkdf2-sha512$`, in passlib's base 64, which writes `.` for `+`.
// For each of these `needs_rehash` is true.
//
// What a verify can cost. A stored string decides how much work
// verifying it takes, so a string that is not the application's own,
// or a database someone else could write to, could ask for 4 GiB or
// for hours. `verify` therefore refuses, with an error and before
// allocating anything, what is beyond `limits()`: 1 GiB of memory, 16
// passes and 16 lanes for Argon2, the same memory for scrypt, a
// bcrypt cost of 16, ten million rounds of PBKDF2. Within them a
// verify of the default hash fills 64 MiB for a tenth of a second,
// and the worst string still accepted fills 1 GiB sixteen times. An
// application that knows its own parameters should pass tighter ones
// to `verify_within`, and a server should bound how many verifies run
// at once: memory-hard means each one holds its memory.
//
// One thing a stored string can lose without `verify` noticing: the
// end of a scrypt hash. A shorter output of scrypt is the beginning
// of a longer one, and the string does not say how long the hash was
// meant to be, so a scrypt string cut short by a column too narrow
// still verifies its password, against fewer bytes; under 16 bytes
// of hash it is refused. An Argon2 hash cut short does not verify,
// since its length is hashed, and the hashes of bcrypt and PBKDF2
// have one length.
//
// Parsing is strict. Anything that is not exactly a hash string of
// one of the forms above is an error, never a guess: an unknown
// scheme, a missing or repeated or reordered parameter, a number with
// a sign, a leading zero or too many digits, a version of Argon2
// other than 19, base 64 with padding or stray bits, trailing data, a
// string of more than 1024 bytes.
//
// bcrypt reads only the first 72 bytes of a password. An attempt
// longer than that against a bcrypt hash is an error, unless
// `Limits.bcrypt_truncate` is set, which cuts the attempt as the
// library that made the hash did.
//
// What is wiped from memory: what `argon2`, `scrypt` and `bcrypt` wipe,
// which is their working memory. What is not: the password and the
// attempt, which are strings the caller owns and which are immutable,
// and the hash that was computed for the comparison.
import "argon2"
import "bcrypt"
import "pbkdf2"
import "rand"
import "scrypt"
import "sha256"
import "sha512"
import "strings"
import "subtle"

/// The parameters `hash` works with: the cost of Argon2id and the
/// sizes of the salt and of the hash.
pub struct Params {
    /// The memory Argon2id fills, in KiB.
    pub memory_kib: size
    /// The number of passes over the memory.
    pub time: size
    /// The number of lanes, computed by as many tasks.
    pub parallelism: size
    /// The size of the random salt in bytes, at least 8.
    pub salt_size: size
    /// The size of the hash in bytes, at least 16.
    pub hash_size: size
}

/// The parameters `hash` uses: Argon2id over 64 MiB with 3 passes and
/// 4 lanes, a salt of 16 bytes and a hash of 32.
pub fn defaults() -> Params {
    // The second recommended option of RFC 9106, section 4 (Argon2id,
    // t = 3, p = 4, m = 2^16 KiB, a 128-bit salt and a 256-bit tag),
    // the one "for memory-constrained environments" and the default
    // of the reference binding argon2-cffi. It is above every row of
    // the minimum configurations in OWASP's Password Storage Cheat
    // Sheet, whose first is m = 47104, t = 1, p = 1 and whose
    // preferred is m = 19456, t = 2, p = 1. Both as read on
    // 2026-11-19.
    return Params{ memory_kib: 65536, time: 3, parallelism: 4, salt_size: 16, hash_size: 32 }
}

/// The most that verifying a stored string may cost. A string that
/// asks for more is refused with an error before anything is
/// allocated.
pub struct Limits {
    /// The most memory a verify may fill, in KiB: the memory of
    /// Argon2, and for scrypt the 128 r N bytes of its table.
    pub memory_kib: size
    /// The most passes of Argon2.
    pub time: size
    /// The most lanes of Argon2, and the most runs p of scrypt.
    pub parallelism: size
    /// The highest cost of bcrypt: 2^cost key setups.
    pub bcrypt_cost: size
    /// The most rounds of PBKDF2.
    pub pbkdf2_rounds: size
    /// Whether an attempt longer than 72 bytes against a bcrypt hash
    /// is cut to 72, as the libraries that made such hashes did, and
    /// not refused.
    pub bcrypt_truncate: bool
}

/// The limits `verify` works within: 1 GiB of memory, 16 passes, 16
/// lanes, a bcrypt cost of 16, ten million rounds of PBKDF2, and an
/// attempt too long for bcrypt refused.
pub fn limits() -> Limits {
    return Limits{ memory_kib: 1 << 20, time: 16, parallelism: 16, bcrypt_cost: 16, pbkdf2_rounds: 10000000, bcrypt_truncate: false }
}

/// The longest stored string that is read, in bytes.
pub let max_encoded: size = 1024

/// Why a password could not be hashed or a stored string not verified.
/// A wrong password is not one of these: it is `Ok(false)`.
pub enum Error {
    /// The stored string is not a hash string of any form this
    /// package reads; `why` says what was found.
    Malformed(why: string)
    /// The stored string names a scheme this package does not read;
    /// `scheme` is what stood between its first two `$`.
    UnknownScheme(scheme: string)
    /// An Argon2 string of another version than 19 (1.3); `got` is
    /// what it says.
    Version(got: string)
    /// The stored string asks for more work than the limits allow:
    /// `got` of the thing `what` names, where `max` is the limit.
    TooCostly(what: string, got: size, max: size)
    /// A parameter is outside what the algorithm takes; `why` is the
    /// algorithm's own message.
    Parameter(why: string)
    /// An attempt longer than 72 bytes against a bcrypt hash, which
    /// reads only the first 72.
    PasswordTooLong(got: size)
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        Malformed(why)            => f"password: not a stored hash: {why}"
        UnknownScheme(scheme)     => f"password: the scheme ${scheme}$ is not one this package reads"
        Version(got)              => f"password: Argon2 version {got}, where only v=19 is read"
        TooCostly(what, got, max) => f"password: the stored hash asks for {got} {what}, and the limit is {max}"
        Parameter(why)            => f"password: {why}"
        PasswordTooLong(got)      => f"password: a password of {got} bytes against a bcrypt hash, which reads the first 72"
    }
}

fn malformed[T](why: string) -> Result[T, Error] {
    return Err(Error.Malformed(why: why.copy()))
}

// ---------------------------------------------------------------- text

let b64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// Base 64 without padding, as the PHC string format writes salts and
// hashes.
fn encode64(data: string) -> string {
    var out = strbuf()
    var bits: u32 = 0
    var held: u32 = 0
    for i in 0..data.len() {
        bits = ((bits << 8) | u32(data[i])) & 0xFFFF
        held += 8
        while held >= 6 {
            held -= 6
            out.push_byte(b64[size((bits >> held) & 63)])
        }
    }
    if held > 0 { out.push_byte(b64[size((bits << (6 - held)) & 63)]) }
    return out.into_string()
}

// The bytes of base 64 without padding, or None when text is not
// exactly that: a character outside the alphabet, padding, a length
// no encoder produces, or bits set after the last whole byte. The
// character for 62 is `+`, or `.` as passlib writes it, each only
// where it is allowed.
fn decode64(text: string, plus: bool, dot: bool) -> Option[string] {
    if text.len() % 4 == 1 { return None }
    var out = strbuf()
    var bits: u32 = 0
    var held: u32 = 0
    for i in 0..text.len() {
        let c = text[i]
        var v: u32 = 0
        match c {
            'A'..='Z' => v = u32(c - 'A')
            'a'..='z' => v = u32(c - 'a') + 26
            '0'..='9' => v = u32(c - '0') + 52
            '/'       => v = 63
            '+'       => {
                if !plus { return None }
                v = 62
            }
            '.'       => {
                if !dot { return None }
                v = 62
            }
            _         => return None
        }
        bits = ((bits << 6) | v) & 0xFFFF
        held += 6
        if held >= 8 {
            held -= 8
            out.push_byte(u8.truncate(bits >> held))
        }
    }
    if bits & ((u32(1) << held) - 1) != 0 { return None }
    return Some(out.into_string())
}

// A decimal number as a strict encoder writes one: digits only, no
// sign, no leading zero, and small enough to be a 32-bit count. None
// otherwise, which is also how a number too large to hold is
// refused before it is computed.
fn number(text: string) -> Option[size] {
    if text.len() == 0 || text.len() > 10 { return None }
    if text[0] == '0' && text.len() > 1 { return None }
    var n: size = 0
    for i in 0..text.len() {
        let c = text[i]
        if c < '0' || c > '9' { return None }
        n = n * 10 + size(c - '0')
    }
    if n > 0xFFFF_FFFF { return None }
    return Some(n)
}

// The value of `name=value`, when text is exactly that.
fn named(text: string, name: string) -> Option[size] {
    if text.len() <= name.len() + 1 || !strings.starts_with(text, name) || text[name.len()] != '=' { return None }
    return number(text[name.len() + 1..])
}

// The three numbers of a parameter field such as `m=65536,t=3,p=4`:
// exactly these names, once each and in this order.
fn triple(text: string, a: string, b: string, c: string) -> Option[(size, size, size)] {
    let parts = strings.split(text, ",")
    if parts.len() != 3 { return None }
    return Some((named(parts[0], a)?, named(parts[1], b)?, named(parts[2], c)?))
}

// ---------------------------------------------------------------- hashing

/// A stored hash of pw: Argon2id with the parameters of `defaults()`
/// under a fresh random salt, as one string to keep. It fills 64 MiB
/// for about a tenth of a second.
pub fn hash(pw: string) -> Result[string, Error] {
    return hash_with(pw, defaults())
}

/// hash with parameters the application has chosen, usually
/// `defaults()` with more memory. Parameters Argon2 does not take, a
/// salt under 8 bytes or a hash under 16 are an error.
pub fn hash_with(pw: string, p: Params) -> Result[string, Error] {
    if p.salt_size < 8 || p.salt_size > 64 { return Err(Error.Parameter(why: f"a salt of {p.salt_size} bytes, where 8 to 64 can be asked for")) }
    if p.hash_size < 16 || p.hash_size > 64 { return Err(Error.Parameter(why: f"a hash of {p.hash_size} bytes, where 16 to 64 can be asked for")) }
    let salt = rand.bytes(p.salt_size)
    let a = argon2.params(argon2.Kind.Id, p.time, p.memory_kib, p.parallelism)
    let tag = match argon2.derive(a, pw, salt, p.hash_size) {
        Ok(tag) => tag
        Err(e)  => return Err(Error.Parameter(why: e.message()))
    }
    return Ok(f"$argon2id$v=19$m={p.memory_kib},t={p.time},p={p.parallelism}${encode64(salt)}${encode64(tag)}")
}

// ---------------------------------------------------------------- stored strings

// A stored Argon2 string, taken apart.
struct Argon {
    kind: argon2.Kind
    memory_kib: size
    time: size
    parallelism: size
    salt: string
    tag: string
}

fn parse_argon(kind: argon2.Kind, f: List[string]) -> Result[Argon, Error] {
    if f.len() != 6 { return malformed(f"an Argon2 string has five fields after the first $, not {f.len() - 1}") }
    if f[2] != "v=19" {
        if strings.starts_with(f[2], "v=") { return Err(Error.Version(got: f[2].copy())) }
        return malformed("the field after the name is not v=19")
    }
    let (m, t, p) = triple(f[3], "m", "t", "p") or return malformed("the parameters are not m=N,t=N,p=N in decimal")
    let salt = decode64(f[4], true, false) or return malformed("the salt is not base 64 without padding")
    let tag = decode64(f[5], true, false) or return malformed("the hash is not base 64 without padding")
    if salt.len() < 8 { return malformed(f"a salt of {salt.len()} bytes, where at least 8 are needed") }
    if tag.len() < 4 { return malformed(f"a hash of {tag.len()} bytes, where at least 4 are needed") }
    return Ok(Argon{ kind: kind, memory_kib: m, time: t, parallelism: p, salt: salt, tag: tag })
}

fn verify_argon(pw: string, a: Argon, l: Limits) -> Result[bool, Error] {
    if a.memory_kib > l.memory_kib { return Err(Error.TooCostly(what: "KiB of memory", got: a.memory_kib, max: l.memory_kib)) }
    if a.time > l.time { return Err(Error.TooCostly(what: "passes", got: a.time, max: l.time)) }
    if a.parallelism > l.parallelism { return Err(Error.TooCostly(what: "lanes", got: a.parallelism, max: l.parallelism)) }
    let p = argon2.params(a.kind, a.time, a.memory_kib, a.parallelism)
    let tag = match argon2.derive(p, pw, a.salt, a.tag.len()) {
        Ok(tag) => tag
        Err(e)  => return Err(Error.Parameter(why: e.message()))
    }
    return Ok(subtle.equal(tag, a.tag))
}

fn verify_scrypt(pw: string, f: List[string], l: Limits) -> Result[bool, Error] {
    if f.len() != 5 { return malformed(f"a scrypt string has four fields after the first $, not {f.len() - 1}") }
    let (ln, r, p) = triple(f[2], "ln", "r", "p") or return malformed("the parameters are not ln=N,r=N,p=N in decimal")
    let salt = decode64(f[3], true, false) or return malformed("the salt is not base 64 without padding")
    let key = decode64(f[4], true, false) or return malformed("the hash is not base 64 without padding")
    // A shorter output of scrypt is the beginning of a longer one, so
    // a hash that storage cut short would go on verifying: below 16
    // bytes it is refused.
    if key.len() < 16 { return malformed(f"a hash of {key.len()} bytes, where at least 16 are needed") }
    if ln < 1 || ln > 63 { return Err(Error.Parameter(why: f"scrypt: ln = {ln}, where 1 to 63 can be asked for")) }
    if p > l.parallelism { return Err(Error.TooCostly(what: "runs of scrypt", got: p, max: l.parallelism)) }
    let n = size(1) << ln
    // The table of scrypt within the limit, and a megabyte for the
    // blocks beside it.
    let cap = size.saturating_add(size.saturating_mul(l.memory_kib, 1024), 1 << 20)
    let got = match scrypt.derive_within(pw, salt, n, r, p, key.len(), cap) {
        Ok(got) => got
        Err(e)  => match e {
            Memory(needed, _) => return Err(Error.TooCostly(what: "KiB of memory", got: needed / 1024, max: l.memory_kib))
            _                 => return Err(Error.Parameter(why: e.message()))
        }
    }
    return Ok(subtle.equal(got, key))
}

fn verify_bcrypt(pw: string, encoded: string, l: Limits) -> Result[bool, Error] {
    let cost = match bcrypt.cost_of(encoded) {
        Ok(cost) => cost
        Err(e)   => return malformed(e.message())
    }
    if cost > l.bcrypt_cost { return Err(Error.TooCostly(what: "as a bcrypt cost", got: cost, max: l.bcrypt_cost)) }
    if pw.len() > bcrypt.max_password && !l.bcrypt_truncate { return Err(Error.PasswordTooLong(got: pw.len())) }
    return match bcrypt.verify_truncated(pw, encoded) {
        Ok(same) => Ok(same)
        Err(e)   => malformed(e.message())
    }
}

fn verify_pbkdf2(pw: string, f: List[string], wide: bool, l: Limits) -> Result[bool, Error] {
    if f.len() != 5 { return malformed(f"a PBKDF2 string has four fields after the first $, not {f.len() - 1}") }
    let rounds = number(f[2]) or return malformed("the rounds are not a decimal number")
    // passlib's alphabet: `.` for 62, never `+`.
    let salt = decode64(f[3], false, true) or return malformed("the salt is not passlib's base 64")
    let key = decode64(f[4], false, true) or return malformed("the hash is not passlib's base 64")
    let want: size = if wide { 64 } else { 32 }
    if key.len() != want { return malformed(f"a hash of {key.len()} bytes, where this PBKDF2 has {want}") }
    if rounds < 1 { return Err(Error.Parameter(why: "pbkdf2: the iteration count is zero")) }
    if rounds > l.pbkdf2_rounds { return Err(Error.TooCostly(what: "rounds of PBKDF2", got: rounds, max: l.pbkdf2_rounds)) }
    let got = if wide { pbkdf2.derive(sha512.hash, pw, salt, rounds, want) } else { pbkdf2.derive(sha256.hash, pw, salt, rounds, want) }
    return match got {
        Ok(k)  => Ok(subtle.equal(k, key))
        Err(e) => Err(Error.Parameter(why: e.message()))
    }
}

// The fields of a stored string, cut at each `$`: the first is empty.
fn fields(encoded: string) -> Result[List[string], Error] {
    if encoded.len() > max_encoded { return malformed(f"it is {encoded.len()} bytes long, more than {max_encoded}") }
    if encoded.len() < 2 || encoded[0] != '$' { return malformed("it does not begin with a $ and the name of a scheme") }
    let f = strings.split(encoded, "$")
    if f.len() < 3 { return malformed("it has no field after the name of the scheme") }
    return Ok(f)
}

fn argon_kind(scheme: string) -> Option[argon2.Kind] {
    return match scheme {
        "argon2id" => Some(argon2.Kind.Id)
        "argon2i"  => Some(argon2.Kind.I)
        "argon2d"  => Some(argon2.Kind.D)
        _          => None
    }
}

/// Whether pw is the password that the stored string encoded was made
/// from, within `limits()`. `Ok(false)` is a wrong password; an error
/// is a string that is not a stored hash, or one that asks for more
/// work than the limits allow. The hashes are compared in time that
/// does not depend on where they differ. Reads Argon2id, Argon2i and
/// Argon2d, scrypt, bcrypt and passlib's PBKDF2 strings.
pub fn verify(pw: string, encoded: string) -> Result[bool, Error] {
    return verify_within(pw, encoded, limits())
}

/// verify within limits the application has chosen: tighter where
/// its own parameters are known, wider for hashes it made at a higher
/// cost.
pub fn verify_within(pw: string, encoded: string, l: Limits) -> Result[bool, Error] {
    let f = fields(encoded)?
    let scheme = f[1]
    if let Some(kind) = argon_kind(scheme) {
        return verify_argon(pw, parse_argon(kind, f)?, l)
    }
    return match scheme {
        "scrypt"           => verify_scrypt(pw, f, l)
        "2a" | "2b" | "2y" => verify_bcrypt(pw, encoded, l)
        "pbkdf2-sha256"    => verify_pbkdf2(pw, f, false, l)
        "pbkdf2-sha512"    => verify_pbkdf2(pw, f, true, l)
        _                  => Err(Error.UnknownScheme(scheme: scheme[..if scheme.len() < 32 { scheme.len() } else { 32 }].copy()))
    }
}

/// Whether the stored string encoded should be replaced by a fresh
/// `hash_with(pw, p)` at the next login of its user: true unless it is
/// an Argon2id string of version 19 with exactly the memory, passes,
/// lanes, salt size and hash size of p. So true for every scrypt,
/// bcrypt and PBKDF2 hash, for a hash made with other parameters,
/// weaker or stronger, and for a string that cannot be read.
pub fn needs_rehash(encoded: string, p: Params) -> bool {
    let f = fields(encoded) or return true
    if f[1] != "argon2id" { return true }
    let a = parse_argon(argon2.Kind.Id, f) or return true
    return a.memory_kib != p.memory_kib || a.time != p.time || a.parallelism != p.parallelism || a.salt.len() != p.salt_size ||
        a.tag.len() != p.hash_size
}
