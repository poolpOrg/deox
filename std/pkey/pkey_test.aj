import "hex"
import "strings"

fn raw(h: string) -> string {
    return hex.decode(h) or panic(f"not hex: {h}")
}

@test fn der_elements() {
    for n in [size(0), 1, 127, 128, 255, 256, 65535, 65536, 70000] {
        let body = strings.repeat("x", n)
        let d = der(0x04, body)
        let t = tlv(d, 0) or panic(f"{n} bytes do not read back")
        assert(t.tag == 0x04 && t.end == d.len() && d[t.start..t.end] == body, f"{n} bytes")
    }
    assert(hex.encode(der(0x30, "")) == "3000" && hex.encode(der(0x02, "\x01")) == "020101", "short forms")
    assert(hex.encode(der(0x04, strings.repeat("\x00", 128))[0..3]) == "048180", "the first long form")
    assert(hex.encode(der(0x04, strings.repeat("\x00", 256))[0..4]) == "04820100", "two bytes of length")
    // Not DER: a long form where the short one fits, a length with a
    // zero in front, the indefinite form, a length past the end, a
    // tag in several bytes.
    for bad in [
        "",
        "30",
        "308100",
        "30810100",
        "3082008000",
        "3080",
        "300201",
        "3085000000000100",
        "1f8101",
    ] {
        match tlv(raw(bad), 0) {
            Some(_) => panic(f"{bad} read as an element")
            None    => { }
        }
    }
    // An element inside a string, and where the next one starts.
    let two = raw("020105040268690500")
    let a = tlv(two, 0) or panic("the first")
    let b = tlv(two, a.end) or panic("the second")
    let c = tlv(two, b.end) or panic("the third")
    assert(two[b.start..b.end] == "hi" && c.tag == 0x05 && c.start == c.end && c.end == two.len(), "three in a row")
}

@test fn kinds_of_keys() -> Result[(), Error] {
    let rsa = generate_rsa(2048)?
    let ec = generate_on(Curve.P384)?
    // An Ed25519 and an X25519 public key, as RFC 8410 writes them.
    let ed = public_from_der(raw("302a300506032b65700321007d4d0e7f6153a69b6242b522abbee685fda4420f8834b108c3bdae369ef549fa"))?
    let x = public_from_der(raw("302a300506032b656e0321008520f0098930a754748b7ddcb43ef75a0dbf3a0d26381af4eba4a98eaa9b4e6a"))?
    assert(rsa.kind()?.name() == "an RSA key" && ec.kind()?.name() == "an elliptic-curve key", "RSA and EC")
    assert(ed.kind()?.name() == "an Ed25519 key" && x.kind()?.name() == "an X25519 key", "the two of curve25519")
    assert(rsa.is_private() && !ed.is_private() && !rsa.public_key()?.is_private(), "private and public")
    assert(ec.curve()?.name() == "P-384" && ec.curve()?.size() == 48, "the curve of a key")
    match rsa.curve() {
        Ok(_)  => panic("an RSA key on a curve")
        Err(e) => assert(e.message() == "the key is an RSA key, not an elliptic-curve key", e.message())
    }
    // A clone is the same key and outlives the original.
    let copy = rsa.clone()
    let der = rsa.public_der()?
    assert(copy.public_der()? == der && copy.is_private(), "a clone")
    let s = spki(der) or panic("a SubjectPublicKeyInfo")
    assert(hex.encode(s.algorithm) == "2a864886f70d010101" && hex.encode(s.parameters) == "0500" && s.key[0] == 0x30, "its parts")
    match rsa.public_key()?.private_der() {
        Ok(_)  => panic("the private encoding of a public key")
        Err(e) => assert(e.message() == "a public key has no private encoding", e.message())
    }
    match ed.sign("sha256", "m", None) {
        Ok(_)  => panic("signed with a public key")
        Err(e) => assert(e.message() == "signing takes a private key", e.message())
    }
    return Ok(())
}

@test fn errors_carry_the_library_reason() {
    match public_from_der(raw("3003020100")) {
        Ok(_)  => panic("three bytes of nothing")
        Err(e) => {
            assert(strings.starts_with(e.message(), "not a SubjectPublicKeyInfo: error:"), e.message())
            // The queue was emptied into the error.
            assert(drain_errors() == "", "errors left in the queue")
        }
    }
    match private_from_der(raw("3003020100")) {
        Ok(_)  => panic("three bytes of nothing")
        Err(e) => assert(strings.starts_with(e.message(), "not a private key"), e.message())
    }
    match generate_ec(1) {
        Ok(_)  => panic("a curve numbered 1")
        Err(e) => assert(strings.starts_with(e.message(), "generating an EC key: error:"), e.message())
    }
    assert(Error.Hash(name: "x").message() == "no hash named x in the system's libcrypto", "the message")
    assert(Error.Decryption.message() == "decryption failed", "the message")
}
