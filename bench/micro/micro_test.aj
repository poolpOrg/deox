// Micro-benchmarks of the library's hot paths, run with
// `aljuna test -bench bench/micro` or `python3 bench/suite.py --only micro`.
// Each @bench function runs its body n times; the runner reports ns/op.
import "aes"
import "aesgcm"
import "argon2"
import "bcrypt"
import "blake2"
import "blake3"
import "chacha20poly1305"
import "ed25519"
import "hex"
import "hmac"
import "json"
import "md5"
import "password"
import "pbkdf2"
import "regex"
import "scrypt"
import "sha1"
import "sha256"
import "sha3"
import "sha512"
import "strings"
import "x25519"

fn words(n: int) -> List[string] {
    var out = List[string]()
    for i in 0..n { out.push(f"word{i % 97}") }
    return out
}

@bench fn sha256_1k(n: int) {
    let data = strings.repeat("x", 1024)
    for _ in 0..n { discard sha256.sum(data) }
}

@bench fn md5_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard md5.sum(data) }
}

@bench fn sha1_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sha1.sum(data) }
}

@bench fn sha256_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sha256.sum(data) }
}

@bench fn sha512_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sha512.sum(data) }
}

@bench fn sha3_256_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sha3.sum(data) }
}

@bench fn hmac_sha256_64_bytes(n: int) {
    let msg = strings.repeat("x", 64)
    for _ in 0..n { discard hmac.sum(sha256.hash, "a key of some length", msg) }
}

@bench fn pbkdf2_sha256_1000_iterations(n: int) {
    for _ in 0..n { discard pbkdf2.derive(sha256.hash, "password", "salt", 1000, 32) }
}

@bench fn blake3_1k(n: int) {
    let data = strings.repeat("x", 1024)
    for _ in 0..n { discard blake3.sum(data) }
}

@bench fn blake3_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard blake3.sum(data) }
}

@bench fn blake2b_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard blake2.sum_b(data) }
}

@bench fn blake2s_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard blake2.sum_s(data) }
}

// The password hashes at small costs: a real one is 64 times this
// Argon2, 32 times this scrypt and 16 times this bcrypt.
@bench fn argon2id_1_mib_3_passes(n: int) {
    for _ in 0..n { discard argon2.id("password", "0123456789abcdef", 3, 1024, 1, 32) }
}

@bench fn argon2id_1_mib_3_passes_4_lanes(n: int) {
    for _ in 0..n { discard argon2.id("password", "0123456789abcdef", 3, 1024, 4, 32) }
}

@bench fn scrypt_n_1024_r_8(n: int) {
    for _ in 0..n { discard scrypt.derive("password", "0123456789abcdef", 1024, 8, 1, 32) }
}

@bench fn bcrypt_cost_8(n: int) {
    for _ in 0..n { discard bcrypt.hash_with_salt("password", 8, "0123456789abcdef") }
}

@bench fn password_verify_refused(n: int) {
    for _ in 0..n { discard password.verify("pw", "$argon2id$v=19$m=4194304,t=3,p=4$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaA") }
}

@bench fn hex_encode_1k(n: int) {
    let data = strings.repeat("\x7f", 1024)
    for _ in 0..n { discard hex.encode(data) }
}

@bench fn split_join_100(n: int) {
    let line = strings.join(words(100), ",")
    for _ in 0..n { discard strings.join(strings.split(line, ","), ";") }
}

@bench fn to_upper_1k(n: int) {
    let text = strings.repeat("mixed Case text ", 64)
    for _ in 0..n { discard strings.to_upper(text) }
}

@bench fn map_insert_get_1k(n: int) {
    let ws = words(1000)
    for _ in 0..n {
        var m = Map[string, int]()
        for i in 0..ws.len() { m.insert((ws.get(i) or "").copy(), int(i)) }
        var hits = 0
        for i in 0..ws.len() { if m.contains(ws.get(i) or "") { hits += 1 } }
        if size(hits) != ws.len() { panic("map") }
    }
}

@bench fn list_sort_1k(n: int) {
    for _ in 0..n {
        var xs = List[int]()
        var v = 12345
        for _ in 0..1000 {
            v = (v * 1103515245 + 12345) % 2147483648
            xs.push(v)
        }
        xs.sort(fn(a, b) => a < b)
    }
}

@bench fn regex_find_all_1k(n: int) {
    let re = regex.compile("[a-z]+[0-9]+") or panic("regex")
    let text = strings.join(words(200), " ")
    for _ in 0..n { if re.find_all(text).len() != 200 { panic("regex") } }
}

@bench fn json_parse_1k(n: int) {
    var sb = strbuf()
    sb.push("[")
    for i in 0..60 {
        if i > 0 { sb.push(",") }
        sb.push(f"{{\"id\": {i}, \"name\": \"item{i}\", \"ok\": true}}")
    }
    sb.push("]")
    let text = sb.into_string()
    for _ in 0..n { discard json.parse(text) or panic("json") }
}

// The ciphers over 64 KiB under kept keys: MiB/s is 62.5e6 / (ns/op).
let cipher_key = "0123456789abcdef0123456789abcdef"

@bench fn chacha20poly1305_seal_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard chacha20poly1305.seal(cipher_key, "0123456789ab", data, "") }
}

@bench fn aes256gcm_seal_64k(n: int) {
    let c = aesgcm.new(cipher_key) or panic("aesgcm")
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard c.seal("0123456789ab", data, "") }
}

@bench fn aes256_ctr_64k(n: int) {
    let c = aes.new(cipher_key) or panic("aes")
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard c.ctr("0123456789abcdef", data) }
}

// Curve25519 under fixed keys: operations per second is 1e9 / (ns/op).
let curve_secret = "0123456789abcdef0123456789abcdef"

@bench fn x25519_shared(n: int) {
    let peer = x25519.public_key("fedcba9876543210fedcba9876543210") or panic("x25519")
    for _ in 0..n { discard x25519.shared(curve_secret, peer) }
}

@bench fn ed25519_sign_64_bytes(n: int) {
    let s = ed25519.signer(curve_secret) or panic("ed25519")
    let msg = strings.repeat("x", 64)
    for _ in 0..n { discard s.sign(msg) }
}

@bench fn ed25519_verify_64_bytes(n: int) {
    let s = ed25519.signer(curve_secret) or panic("ed25519")
    let msg = strings.repeat("x", 64)
    let sig = s.sign(msg)
    let public = s.public_key()
    for _ in 0..n { discard ed25519.verify(public, msg, sig) }
}
