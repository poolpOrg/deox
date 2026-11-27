// The cryptographic corner of the library: a digest from each hash
// package, an extendable output, MACs, the two key derivations over a
// hash of the caller's choice, comparisons in constant time, and the
// operating system's random bytes. The expected output is Python's
// hashlib and openssl's, not this code's.
import "blake3"
import "hash"
import "hex"
import "hkdf"
import "hmac"
import "md5"
import "pbkdf2"
import "rand"
import "sha1"
import "sha256"
import "sha3"
import "sha512"
import "strings"
import "subtle"

// Any hash, fed in two pieces: what the Hash interface is for.
fn fingerprint[H: hash.Hash + copyable](h: H, a: string, b: string) -> string {
    mut state = h.copy()
    state.update(a)
    state.update(b)
    return hex.encode(state.sum())
}

fn main() {
    let msg = "The quick brown fox jumps over the lazy dog"
    print(f"md5 {md5.hex_sum(msg)}")
    print(f"sha1 {sha1.hex_sum(msg)}")
    print(f"sha224 {sha256.hex_sum224(msg)}")
    print(f"sha256 {sha256.hex_sum(msg)}")
    print(f"sha384 {sha512.hex_sum384(msg)}")
    print(f"sha512 {sha512.hex_sum(msg)}")
    print(f"sha512/256 {sha512.hex_sum512_256(msg)}")
    print(f"sha3-256 {sha3.hex_sum(msg)}")
    print(f"sha3-512 {fingerprint(sha3.hash512, "The quick brown fox ", "jumps over the lazy dog")}")
    print(f"blake3 {fingerprint(blake3.hash, "The quick brown fox ", "jumps over the lazy dog")}")

    // An output of any length, at once and as a stream.
    mut x = sha3.new_shake128()
    x.update(msg)
    mut out = x.xof()
    let head = out.take(5)
    let stream = head + out.take(15)
    print(f"shake128 {hex.encode(stream)} {stream == sha3.shake128(msg, 20)}")
    print(f"shake256 {hex.encode(sha3.shake256(msg, 20))}")
    print(f"kmac256 {hex.encode(sha3.kmac256("a key of thirty-two bytes, or so.", msg, 16, "digests"))}")

    // HMAC over the hash named, at once and streamed.
    let key = "key"
    print(f"hmac-sha256 {hex.encode(hmac.sum(sha256.hash, key, msg))}")
    print(f"hmac-sha512 {hmac.hex_sum(sha512.hash, key, msg)}")
    print(f"hmac-sha3-256 {hmac.hex_sum(sha3.hash, key, msg)}")
    mut m = hmac.new(sha1.hash, key)
    m.update("The quick brown fox ")
    m.update("jumps over the lazy dog")
    let tag = m.sum()
    print(f"hmac-sha1 {hex.encode(tag)} {m.verify(tag)} {m.verify(tag[..19])} {hmac.sha1(key, msg) == tag}")

    // Key derivation, and lengths out of range as values.
    match hkdf.derive(sha256.hash, "input keying material", "salt", "info", 42) {
        Ok(okm) => print(f"hkdf-sha256 {hex.encode(okm)}")
        Err(e)  => print(e.message())
    }
    match hkdf.derive(sha512.hash384, "input keying material", "", "", 50) {
        Ok(okm) => print(f"hkdf-sha384 {hex.encode(okm)}")
        Err(e)  => print(e.message())
    }
    match hkdf.expand(sha256.hash, strings.repeat("k", 32), "info", 8161) {
        Ok(okm) => print(f"{okm.len()} bytes")
        Err(e)  => print(e.message())
    }
    match pbkdf2.derive(sha256.hash, "password", "salt", 4096, 40) {
        Ok(k)  => print(f"pbkdf2-sha256 {hex.encode(k)}")
        Err(e) => print(e.message())
    }
    match pbkdf2.derive(sha512.hash, "password", "salt", 100, 20) {
        Ok(k)  => print(f"pbkdf2-sha512 {hex.encode(k)}")
        Err(e) => print(e.message())
    }
    match pbkdf2.derive(sha256.hash, "password", "salt", 0, 32) {
        Ok(k)  => print(f"{k.len()} bytes")
        Err(e) => print(e.message())
    }

    // Constant-time comparison and selection.
    let other = hmac.sum(sha1.hash, key, msg + ".")
    print(f"{subtle.equal(tag, tag.copy())} {subtle.equal(tag, other)} {hmac.equal(tag, tag[..10])}")
    print(f"{hex.encode(subtle.xor("\x0f\xf0\xaa", "\xff\xff\xff") or "")} {subtle.choose(subtle.eq_u64(3, 3), "yes", "no!") or ""}")

    // Random bytes: only what never varies can be printed.
    mut salt = [16]u8{}
    rand.fill(&salt)
    print(f"{rand.bytes(32).len()} {rand.hex(8).len()} {rand.below(1)} {rand.below(6) < 6} {rand.bytes(16) != rand.bytes(16)} {salt.len()}")
}
