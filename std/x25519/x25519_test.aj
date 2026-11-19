import "hex"
import "strings"

fn raw(h: string) -> string {
    return hex.decode(h) or panic(f"not hex: {h}")
}

fn kind(e: Error) -> string {
    return match e {
        KeyLength(got) => f"length {got}"
        LowOrder       => "low order"
        Encoding       => "encoding"
        Pem(err)       => err.message()
    }
}

@test fn rfc7748_function() -> Result[(), Error] {
    for line in rfc_vectors {
        let f = strings.split(line, " ")
        assert(hex.encode(shared(raw(f[0]), raw(f[1]))?) == f[2], f"X25519({f[0]}, {f[1]})")
    }
    return Ok(())
}

// RFC 7748 §5.2: k and u start as 9, and each round the result is the
// next k and the old k the next u.
@test fn rfc7748_thousand_iterations() -> Result[(), Error] {
    var k = raw("0900000000000000000000000000000000000000000000000000000000000000")
    var u = k.copy()
    for _ in 0..1000 {
        let out = shared(k, u)?
        u = k
        k = out
    }
    assert(hex.encode(k) == rfc_iterated[0], f"after 1,000 iterations: {hex.encode(k)}")
    return Ok(())
}

@test fn rfc7748_diffie_hellman() -> Result[(), Error] {
    let f = strings.split(rfc_dh[0], " ")
    assert(hex.encode(public_key(raw(f[0]))?) == f[1], "Alice's public key")
    assert(hex.encode(public_key(raw(f[2]))?) == f[3], "Bob's public key")
    assert(hex.encode(shared(raw(f[0]), raw(f[3]))?) == f[4], "Alice's shared secret")
    assert(hex.encode(shared(raw(f[2]), raw(f[1]))?) == f[4], "Bob's shared secret")
    return Ok(())
}

// Every case of Wycheproof. A "valid" case must give the shared secret
// of the file. An "acceptable" one is a public key a library may
// refuse: on the twist, non-canonical, of low order. RFC 7748 computes
// with all of them, so the answer must be the file's, except where it
// is all zeros, which `shared` refuses as the RFC tells a protocol to.
@test fn wycheproof_cases() {
    var valid = 0
    var acceptable = 0
    var zero = 0
    for line in wycheproof {
        let f = strings.split(line, " ")
        let what = f"case {f[0]} ({f[2]})"
        let all_zero = f[5] == strings.repeat("00", 32)
        assert(f[1] == "valid" || f[1] == "acceptable", f"{what} is {f[1]}")
        assert(!all_zero || f[1] == "acceptable", f"{what}: a valid case with a zero secret")
        match shared(raw(f[3]), raw(f[4])) {
            Ok(got) => assert(hex.encode(got) == f[5], f"{what}: {hex.encode(got)}, not {f[5]}")
            Err(e)  => {
                assert(all_zero && kind(e) == "low order", f"{what}: {kind(e)}")
                zero += 1
            }
        }
        if f[1] == "valid" { valid += 1 } else { acceptable += 1 }
    }
    assert(valid == 264 && acceptable == 254 && zero == 31, f"{valid} valid, {acceptable} acceptable, {zero} refused")
}

@test fn generated_keys_agree() -> Result[(), Error] {
    let (a, pa) = generate()
    let (b, pb) = generate()
    assert(a.len() == 32 && pa.len() == 32 && a != b && pa != pb, "two fresh keys")
    assert(public_key(a)? == pa, "the public key of a generated secret")
    assert(shared(a, pb)? == shared(b, pa)?, "both sides share one secret")
    return Ok(())
}

@test fn lengths_are_errors() {
    for n in [size(0), 1, 31, 33, 64] {
        let s = strings.repeat("\x01", n)
        let good = strings.repeat("\x09", 32)
        match public_key(s) {
            Ok(_)  => panic(f"a secret of {n} bytes")
            Err(e) => assert(kind(e) == f"length {n}", kind(e))
        }
        match shared(s, good) {
            Ok(_)  => panic(f"a secret of {n} bytes")
            Err(e) => assert(kind(e) == f"length {n}", kind(e))
        }
        match shared(good, s) {
            Ok(_)  => panic(f"a public key of {n} bytes")
            Err(e) => assert(kind(e) == f"length {n}", kind(e))
        }
        match private_der(s) {
            Ok(_)  => panic(f"a secret of {n} bytes")
            Err(e) => assert(kind(e) == f"length {n}", kind(e))
        }
    }
    assert(Error.LowOrder.message() == "x25519: the peer's public key is a point of low order", "the message")
}

@test fn low_order_points_are_refused() {
    let secret = strings.repeat("\x55", 32)
    // u = 0, u = 1, and p - 1, p and p + 1.
    let points = [
        "0000000000000000000000000000000000000000000000000000000000000000",
        "0100000000000000000000000000000000000000000000000000000000000000",
        "ecffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
        "edffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
        "eeffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
    ]
    for p in points {
        match shared(secret, raw(p)) {
            Ok(got) => panic(f"{p} gave {hex.encode(got)}")
            Err(e)  => assert(kind(e) == "low order", kind(e))
        }
    }
}

// The keys of RFC 7748 §6.1 as RFC 8410 encodes them; the bytes are
// checked against openssl and Python by the compiler's tests.
@test fn der_and_pem_round_trip() -> Result[(), Error] {
    let f = strings.split(rfc_dh[0], " ")
    let secret = raw(f[0])
    let public = raw(f[1])
    let der = private_der(secret)?
    assert(hex.encode(der) == "302e020100300506032b656e04220420" + f[0], hex.encode(der))
    assert(private_from_der(der)? == secret, "the secret back from DER")
    let spki = public_der(public)?
    assert(hex.encode(spki) == "302a300506032b656e032100" + f[1], hex.encode(spki))
    assert(public_from_der(spki)? == public, "the public key back from DER")
    let text = private_pem(secret)?
    assert(strings.starts_with(text, "-----BEGIN PRIVATE KEY-----\n") && strings.ends_with(text, "-----END PRIVATE KEY-----\n"), text)
    assert(private_from_pem(text)? == secret, "the secret back from PEM")
    let pub_text = public_pem(public)?
    assert(public_from_pem(pub_text)? == public, "the public key back from PEM")
    // A file with both blocks gives each reader its own.
    assert(private_from_pem(pub_text + text)? == secret && public_from_pem(text + pub_text)? == public, "both in one file")
    // An Ed25519 key is not an X25519 key, nor is a truncated one.
    let ed = raw("302e020100300506032b657004220420" + f[0])
    for bad in [ed, der[0..47].copy(), der + "\x00", spki, ""] {
        match private_from_der(bad) {
            Ok(_)  => panic(f"{hex.encode(bad)} read as a secret")
            Err(e) => assert(kind(e) == "encoding", kind(e))
        }
    }
    match public_from_pem(text) {
        Ok(_)  => panic("a private key read as a public one")
        Err(e) => assert(kind(e) == "encoding", kind(e))
    }
    match public_from_pem("no key here") {
        Ok(_)  => panic("no block at all")
        Err(e) => assert(kind(e) == "pem: no BEGIN line", kind(e))
    }
    return Ok(())
}

@bench fn shared_secret(n: int) {
    let (a, _) = generate()
    let (_, pb) = generate()
    for _ in 0..n { discard shared(a, pb) }
}

@bench fn public_key_of_secret(n: int) {
    let (a, _) = generate()
    for _ in 0..n { discard public_key(a) }
}
