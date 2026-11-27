// The ciphers of the standard library: ChaCha20, Poly1305 and AES on
// their own, the AEADs built from them, and one picked at run time
// through the common shape.
import "aead"
import "aes"
import "aesgcm"
import "chacha20"
import "chacha20poly1305"
import "hex"
import "poly1305"

// The bytes from..from+n-1.
fn count(from: int, n: int) -> string {
    mut sb = strbuf()
    for i in 0..n { sb.push_byte(u8.truncate(from + i)) }
    return sb.into_string()
}

fn show(what: string, r: Result[string, aead.Error]) {
    match r {
        Ok(out) => print(f"{what}: {hex.encode(out)}")
        Err(e)  => print(f"{what}: {e.message()}")
    }
}

fn main() -> Result[(), Error] {
    let text = "Ladies and Gentlemen of the class of '99: If I could offer you only one tip for the future, sunscreen would be it."

    // RFC 8439 §2.3.2, the block function, and §2.6.2, the Poly1305 key
    // that is the start of block 0.
    let block = chacha20.block(count(0, 32), hex.decode("000000090000004a00000000") or "", 1) or ""
    print(hex.encode(block))
    let key = count(0x80, 32)
    let one_time = chacha20.block(key, hex.decode("000000000001020304050607") or "", 0) or ""
    print(hex.encode(one_time[..32]))
    print(hex.encode(poly1305.sum(one_time[..32], text) or ""))
    match chacha20.xor(key, "short", 0, text) {
        Ok(_)  => print("a five-byte nonce went through")
        Err(e) => print(e.message())
    }

    // §2.8.2, the AEAD, and the same message under XChaCha20.
    let nonce = hex.decode("070000004041424344454647") or ""
    let header = hex.decode("50515253c0c1c2c3c4c5c6c7") or ""
    let sealed = chacha20poly1305.seal(key, nonce, text, header)?
    print(hex.encode(sealed))
    print(chacha20poly1305.open(key, nonce, sealed, header)?)
    show("another header", chacha20poly1305.open(key, nonce, sealed, "other"))
    show("a short key", chacha20poly1305.seal("short", nonce, text, header))
    show("half a tag", chacha20poly1305.open(key, nonce, sealed[..8], header))
    show("xchacha20", chacha20poly1305.seal_x(key, count(0x40, 24), text[..18], header))

    // AES: one block of FIPS 197, then CTR and CBC over the text.
    let c = aes.new(count(0, 32)) or panic("a 32-byte key")
    print(hex.encode(c.encrypt_block(hex.decode("00112233445566778899aabbccddeeff") or "") or ""))
    let iv = count(0xf0, 16)
    print(hex.encode(c.ctr(iv, text[..40]) or ""))
    let cbc = c.cbc_encrypt(iv, text[..40]) or ""
    print(hex.encode(cbc))
    print(c.cbc_decrypt(iv, cbc) or "")
    match c.cbc_decrypt(iv, cbc[..32]) {
        Ok(_)  => print("a ciphertext without its last block went through")
        Err(e) => print(e.message())
    }

    // AES-GCM, with each key size.
    show("aes-128-gcm", aesgcm.seal(count(0, 16), nonce, text[..18], header))
    show("aes-192-gcm", aesgcm.seal(count(0, 24), nonce, text[..18], header))
    show("aes-256-gcm", aesgcm.seal(count(0, 32), nonce, text[..18], header))
    show("a flipped bit", aesgcm.open(count(0, 32), nonce, "x" + (aesgcm.seal(count(0, 32), nonce, text, header)?)[1..], header))

    // One picked at run time.
    let all: [4]aead.Aead = [
        chacha20poly1305.algorithm(),
        chacha20poly1305.algorithm_x(),
        aesgcm.algorithm(),
        aesgcm.algorithm128(),
    ]
    for i in 0..all.len() {
        let a = all[i]
        let k = count(1, int(a.key_size))
        let n = count(2, int(a.nonce_size))
        let s = a.seal(k, n, "hello", "")?
        print(f"{a.name}: key {a.key_size}, nonce {a.nonce_size}, +{a.overhead}: {hex.encode(s)} {a.open(k, n, s, "")?}")
    }
    return Ok(())
}
