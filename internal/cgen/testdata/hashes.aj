// hashes: every hash, MAC and key derivation of the standard library
// over one file, for the test that checks them against Python's
// hashlib and openssl(1).
//
//   hashes FILE KEYHEX
//
// It prints one line per algorithm, a name and lowercase hex:
//
//   sha256 ...            the digest of the file, for each hash
//   shake128 ...          100 bytes of output
//   hmac-sha256 ...       under the key that KEYHEX spells
//   kmac128 ...           a 32-byte tag under that key, customised "interop"
//   hkdf-sha256 ...       100 bytes from the first 200 bytes of the file,
//                         with the key as salt and the info "interop"
//   pbkdf2-sha256 ...     70 bytes from the same 200 as the password, the
//                         key as salt, 7 iterations
//
// Each digest is computed twice, at once and in pieces of uneven sizes,
// and the program fails unless the two agree.
import "blake3"
import "hash"
import "hex"
import "hkdf"
import "hmac"
import "md5"
import "os"
import "pbkdf2"
import "sha1"
import "sha256"
import "sha3"
import "sha512"

struct Problem {
    why: string
}

fn problem[T](why: own string) -> Result[T, Problem] {
    return Err(Problem{ why: why })
}

// The lines for one hash: its digest, and what is built on it.
fn lines[H: hash.Hash + copyable](h: H, name: string, data: string, key: string) -> Result[(), Problem] {
    var whole = h.copy()
    whole.update(data)
    var pieces = h.copy()
    var mac = hmac.new(h, key)
    var at: size = 0
    var step: size = 1
    while at < data.len() {
        let end = if at + step > data.len() { data.len() } else { at + step }
        pieces.update(data[at..end])
        mac.update(data[at..end])
        at = end
        step = step * 7 % 4099 + 1
    }
    let digest = whole.sum()
    if pieces.sum() != digest { return problem(f"{name}: hashing in pieces gave another digest") }
    let tag = hmac.sum(h, key, data)
    if !mac.verify(tag) { return problem(f"hmac-{name}: the streamed tag is another") }
    print(f"{name} {hex.encode(digest)}")
    print(f"hmac-{name} {hex.encode(tag)}")
    let secret = if data.len() > 200 { data[..200] } else { data }
    match hkdf.derive(h, secret, key, "interop", 100) {
        Ok(okm) => print(f"hkdf-{name} {hex.encode(okm)}")
        Err(e)  => return problem(e.message())
    }
    match pbkdf2.derive(h, secret, key, 7, 70) {
        Ok(k)  => print(f"pbkdf2-{name} {hex.encode(k)}")
        Err(e) => return problem(e.message())
    }
    return Ok(())
}

fn shake(x: own sha3.Shake, name: string, data: string) -> Result[(), Problem] {
    var whole = x.copy()
    whole.update(data)
    var pieces = x
    var at: size = 0
    var step: size = 1
    while at < data.len() {
        let end = if at + step > data.len() { data.len() } else { at + step }
        pieces.update(data[at..end])
        at = end
        step = step * 5 % 1009 + 1
    }
    let out = whole.sum_len(100)
    // The same hundred bytes, read from the stream seven at a time.
    var stream = pieces.xof()
    var read = strbuf()
    while read.len() < 100 {
        let left = 100 - read.len()
        read.push(stream.take(if left < 7 { left } else { 7 }))
    }
    if read.into_string() != out { return problem(f"{name}: reading the output in pieces gave another") }
    print(f"{name} {hex.encode(out)}")
    return Ok(())
}

fn run(args: List[string]) -> Result[(), Problem] {
    if args.len() != 3 { return problem("usage: hashes FILE KEYHEX") }
    let data = match os.read_file(args.get(1) or "") {
        Ok(d)  => d
        Err(e) => return problem(e.message())
    }
    let key = hex.decode(args.get(2) or "") or return problem("the key is not hex")
    lines(md5.hash, "md5", data, key)?
    lines(sha1.hash, "sha1", data, key)?
    lines(sha256.hash224, "sha224", data, key)?
    lines(sha256.hash, "sha256", data, key)?
    lines(sha512.hash384, "sha384", data, key)?
    lines(sha512.hash, "sha512", data, key)?
    lines(sha512.hash512_224, "sha512-224", data, key)?
    lines(sha512.hash512_256, "sha512-256", data, key)?
    lines(sha3.hash224, "sha3-224", data, key)?
    lines(sha3.hash, "sha3-256", data, key)?
    lines(sha3.hash384, "sha3-384", data, key)?
    lines(sha3.hash512, "sha3-512", data, key)?
    lines(blake3.hash, "blake3", data, key)?
    shake(sha3.new_shake128(), "shake128", data)?
    shake(sha3.new_shake256(), "shake256", data)?
    print(f"kmac128 {hex.encode(sha3.kmac128(key, data, 32, "interop"))}")
    print(f"kmac256 {hex.encode(sha3.kmac256(key, data, 32, "interop"))}")
    return Ok(())
}

fn main() {
    match run(os.args()) {
        Ok(_)  => { }
        Err(e) => {
            eprint(f"hashes: {e.why}")
            os.exit(1)
        }
    }
}
