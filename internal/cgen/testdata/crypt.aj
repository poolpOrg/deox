// crypt: the ciphers of the standard library behind standard input,
// for the tests that check them against OpenSSL, through Python's
// cryptography module, against libsodium, and against the Wycheproof
// test vectors.
//
// Each line of input is one operation, six fields separated by spaces,
// in hex, with - for an empty one:
//
//   ALGORITHM OPERATION KEY NONCE AAD DATA
//
//   chacha20poly1305 | xchacha20poly1305 | aesgcm    seal | open
//   aesctr                                           xor     NONCE is the counter block
//   aescbc                                           encrypt | decrypt
//   chacha20                                         xor     AAD is the first block's number
//   poly1305                                         sum
//
// Each line of output answers one: `ok` and the result in hex, or
// `err` and the kind of error. The AEADs are run twice, through their
// package's functions and through the common aead.Aead value, and the
// streaming forms in pieces of uneven sizes; crypt fails unless all of
// it agrees.
import "aead"
import "aes"
import "aesgcm"
import "chacha20"
import "chacha20poly1305"
import "hex"
import "os"
import "poly1305"
import "strings"

fn field(s: string) -> Result[string, string] {
    if s == "-" { return Ok("") }
    return match hex.decode(s) {
        Some(b) => Ok(b)
        None    => Err("a field is not hex")
    }
}

fn kind(e: aead.Error) -> string {
    return match e {
        KeyLength(_)   => "err key-length"
        NonceLength(_) => "err nonce-length"
        TooShort(_)    => "err too-short"
        TooLong        => "err too-long"
        Authentication => "err authentication"
    }
}

fn answer(r: Result[string, aead.Error]) -> string {
    return match r {
        Ok(out) => f"ok {hex.encode(out)}"
        Err(e)  => kind(e)
    }
}

fn aes_answer(r: Result[string, aes.Error]) -> string {
    return match r {
        Ok(out) => f"ok {hex.encode(out)}"
        Err(e)  => match e {
            KeyLength(_)   => "err key-length"
            IvLength(_)    => "err nonce-length"
            BlockLength(_) => "err block-length"
            Padding        => "err padding"
        }
    }
}

// The same operation through the value of the common shape, where
// there is one for the lengths of the key and the nonce: the values of
// AES-GCM are AES-256 and AES-128 with a 12-byte nonce, and the
// package's functions take more.
fn through_value(alg: string, key: string, nonce: string) -> Option[aead.Aead] {
    if alg == "chacha20poly1305" { return Some(chacha20poly1305.algorithm()) }
    if alg == "xchacha20poly1305" { return Some(chacha20poly1305.algorithm_x()) }
    if alg != "aesgcm" || nonce.len() != aesgcm.nonce_size { return None }
    if key.len() == 32 { return Some(aesgcm.algorithm()) }
    if key.len() == 16 { return Some(aesgcm.algorithm128()) }
    return None
}

fn run_aead(alg: string, op: string, key: string, nonce: string, aad: string, data: string) -> Result[string, string] {
    let sealing = op == "seal"
    if !sealing && op != "open" { return Err(f"unknown operation {op}") }
    let direct = if alg == "chacha20poly1305" {
        if sealing { chacha20poly1305.seal(key, nonce, data, aad) } else { chacha20poly1305.open(key, nonce, data, aad) }
    } else if alg == "xchacha20poly1305" {
        if sealing { chacha20poly1305.seal_x(key, nonce, data, aad) } else { chacha20poly1305.open_x(key, nonce, data, aad) }
    } else {
        if sealing { aesgcm.seal(key, nonce, data, aad) } else { aesgcm.open(key, nonce, data, aad) }
    }
    let out = answer(direct)
    if let Some(a) = through_value(alg, key, nonce) {
        let again = if sealing { a.seal(key, nonce, data, aad) } else { a.open(key, nonce, data, aad) }
        if answer(again) != out { return Err(f"{a.name} through the aead value gave another answer") }
    }
    return Ok(out)
}

// The sizes of the pieces a streaming form is fed.
fn next_step(step: size) -> size {
    return step * 7 % 131 + 1
}

fn run_chacha20(key: string, nonce: string, counter: string, data: string) -> Result[string, string] {
    let first = strings.parse_int_base(hex.encode(counter), 16) or return Err("the counter is not a number")
    if first < 0 || first > 0xFFFF_FFFF { return Err("the counter is out of range") }
    let whole = match chacha20.xor(key, nonce, u32(first), data) {
        Ok(out) => out
        Err(e)  => return Ok(match e {
            KeyLength(_)    => "err key-length"
            NonceLength(_)  => "err nonce-length"
            CounterOverflow => "err too-long"
        })
    }
    mut c = match chacha20.new(key, nonce, u32(first)) {
        Ok(c)  => c
        Err(_) => return Err("the one-shot form took the key and the streaming form did not")
    }
    mut pieces = strbuf()
    mut at: size = 0
    mut step: size = 1
    while at < data.len() {
        let end = if at + step > data.len() { data.len() } else { at + step }
        match c.xor(data[at..end]) {
            Ok(out) => pieces.push(out)
            Err(_)  => return Err("the streaming form ran out of keystream")
        }
        at = end
        step = next_step(step)
    }
    if pieces.into_string() != whole { return Err("ChaCha20 in pieces gave another output") }
    return Ok(f"ok {hex.encode(whole)}")
}

fn run_poly1305(key: string, data: string) -> Result[string, string] {
    let whole = match poly1305.sum(key, data) {
        Ok(tag) => tag
        Err(_)  => return Ok("err key-length")
    }
    mut m = match poly1305.new(key) {
        Ok(m)  => m
        Err(_) => return Err("the one-shot form took the key and the streaming form did not")
    }
    mut at: size = 0
    mut step: size = 1
    while at < data.len() {
        let end = if at + step > data.len() { data.len() } else { at + step }
        m.update(data[at..end])
        at = end
        step = next_step(step)
    }
    if m.sum() != whole { return Err("Poly1305 in pieces gave another tag") }
    return Ok(f"ok {hex.encode(whole)}")
}

fn run(line: string) -> Result[string, string] {
    let f = strings.split(line, " ")
    if f.len() != 6 { return Err("a line has six fields") }
    let alg = f.get(0) or ""
    let op = f.get(1) or ""
    let key = field(f.get(2) or "")?
    let nonce = field(f.get(3) or "")?
    let aad = field(f.get(4) or "")?
    let data = field(f.get(5) or "")?
    if alg == "chacha20poly1305" || alg == "xchacha20poly1305" || alg == "aesgcm" {
        return run_aead(alg, op, key, nonce, aad, data)
    }
    if alg == "aesctr" && op == "xor" { return Ok(aes_answer(aes.ctr(key, nonce, data))) }
    if alg == "aescbc" && op == "encrypt" { return Ok(aes_answer(aes.cbc_encrypt(key, nonce, data))) }
    if alg == "aescbc" && op == "decrypt" { return Ok(aes_answer(aes.cbc_decrypt(key, nonce, data))) }
    if alg == "chacha20" && op == "xor" { return run_chacha20(key, nonce, aad, data) }
    if alg == "poly1305" && op == "sum" { return run_poly1305(key, data) }
    return Err(f"unknown operation {alg} {op}")
}

fn main() {
    let input = match os.stdin().read_all() {
        Ok(text) => text
        Err(e)   => {
            eprint(f"crypt: {e.message()}")
            os.exit(1)
        }
    }
    mut out = strbuf()
    for line in strings.split(input, "\n") {
        if line == "" { continue }
        match run(line) {
            Ok(a)    => {
                out.push(a)
                out.push("\n")
            }
            Err(why) => {
                eprint(f"crypt: {why}")
                os.exit(1)
            }
        }
    }
    match os.stdout().write(out.into_string()) {
        Ok(_)  => { }
        Err(e) => {
            eprint(f"crypt: {e.message()}")
            os.exit(1)
        }
    }
}
