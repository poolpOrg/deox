import "hex"
import "pkey"
import "strings"

fn raw(h: string) -> string {
    if h == "-" { return "" }
    return hex.decode(h) or panic(f"not hex: {h}")
}

fn kind(e: pkey.Error) -> string {
    return match e {
        Library(what, _)  => f"library: {what}"
        Encoding(what, _) => f"encoding: {what}"
        WrongKey(want, _) => f"wrong key: {want}"
        Hash(name)        => f"hash: {name}"
        KeySize(bits)     => f"key size: {bits}"
        Passphrase        => "passphrase"
        Pem(err)          => err.message()
        Decryption        => "decryption"
        Input(what)       => f"input: {what}"
    }
}

let curves: [3]Curve = [Curve.P256, Curve.P384, Curve.P521]

fn hash_for(c: Curve) -> string {
    return match c {
        P256 => "sha256"
        P384 => "sha384"
        P521 => "sha512"
    }
}

// Wycheproof's signatures in DER: every valid one verifies and every
// invalid one does not, which is mostly about what is not DER: long
// forms of a length, leading zeros, trailing bytes, negative numbers.
@test fn wycheproof_der_signatures() -> Result[(), pkey.Error] {
    var valid = 0
    var invalid = 0
    for line in der {
        let f = strings.split(line, " ")
        let key = public_from_der(raw(der_keys[size(strings.parse_int(f[3]) or panic("an index"))]))?
        let got = key.verify("sha256", raw(f[4]), raw(f[5]))?
        if f[1] == "valid" {
            assert(got, f"case {f[0]} ({f[2]}) does not verify")
            // The same signature at fixed width.
            let fixed = signature_to_raw(Curve.P256, raw(f[5])) or panic(f"case {f[0]}: no fixed-width form")
            assert(key.verify_raw("sha256", raw(f[4]), fixed)?, f"case {f[0]} does not verify at fixed width")
            valid += 1
        } else {
            assert(f[1] == "invalid" && !got, f"case {f[0]} ({f[2]}) verifies")
            invalid += 1
        }
    }
    assert(valid == 174 && invalid == 310, f"{valid} valid, {invalid} invalid")
    return Ok(())
}

@test fn wycheproof_fixed_width_signatures() -> Result[(), pkey.Error] {
    var valid = 0
    var invalid = 0
    for line in p1363 {
        let f = strings.split(line, " ")
        let key = public_from_der(raw(p1363_keys[size(strings.parse_int(f[3]) or panic("an index"))]))?
        let got = key.verify_raw("sha256", raw(f[4]), raw(f[5]))?
        if f[1] == "valid" {
            assert(got, f"case {f[0]} ({f[2]}) does not verify")
            let der = signature_to_der(Curve.P256, raw(f[5])) or panic(f"case {f[0]}: no DER form")
            assert(key.verify("sha256", raw(f[4]), der)?, f"case {f[0]} does not verify in DER")
            assert(signature_to_raw(Curve.P256, der) == Some(raw(f[5])), f"case {f[0]} does not convert back")
            valid += 1
        } else {
            assert(f[1] == "invalid" && !got, f"case {f[0]} ({f[2]}) verifies")
            invalid += 1
        }
    }
    assert(valid == 173 && invalid == 89, f"{valid} valid, {invalid} invalid")
    return Ok(())
}

@test fn sign_and_verify_on_every_curve() -> Result[(), pkey.Error] {
    for c in curves {
        let key = generate(c)?
        let public = key.public_key()?
        let hash = hash_for(c)
        let n = c.size()
        assert(key.curve().name() == c.name() && public.curve().name() == c.name(), c.name())
        let sig = key.sign(hash, "message")?
        assert(public.verify(hash, "message", sig)?, f"{c.name()}: DER")
        assert(!public.verify(hash, "massage", sig)? && key.sign(hash, "message")? != sig, f"{c.name()}: randomized")
        let fixed = key.sign_raw(hash, "message")?
        assert(fixed.len() == 2 * n && public.verify_raw(hash, "message", fixed)?, f"{c.name()}: fixed width")
        assert(!public.verify_raw(hash, "massage", fixed)?, f"{c.name()}: another message")
        // Each encoding is refused where the other is wanted.
        assert(!public.verify(hash, "message", fixed)? && !public.verify_raw(hash, "message", sig)?, f"{c.name()}: encodings mixed up")
        // Conversions, both ways.
        let as_raw = signature_to_raw(c, sig) or panic("the library's DER")
        assert(as_raw.len() == 2 * n && public.verify_raw(hash, "message", as_raw)?, f"{c.name()}: DER to fixed")
        let as_der = signature_to_der(c, fixed) or panic("a fixed-width signature")
        assert(public.verify(hash, "message", as_der)? && signature_to_raw(c, as_der) == Some(fixed.copy()), f"{c.name()}: fixed to DER")
        assert(signature_to_der(c, as_raw) == Some(sig.copy()), f"{c.name()}: back to the same DER")
        // Not signatures.
        for bad in [
            "",
            "x",
            fixed[1..].copy(),
            fixed + "\x00",
            sig + "\x00",
            sig[0..sig.len() - 1].copy(),
            strings.repeat("\x00", 2 * n),
        ] {
            assert(!public.verify(hash, "message", bad)? && !public.verify_raw(hash, "message", bad)?, f"{c.name()}: a malformed signature verifies")
        }
        // Another key of the same curve.
        assert(!generate(c)?.public_key()?.verify(hash, "message", sig)?, f"{c.name()}: another key")
    }
    return Ok(())
}

@test fn signature_encodings_are_strict() {
    // r = 1, s = 2 on P-256, and the ways not to write it.
    let good = raw("3006020101020102")
    let one_two = strings.repeat("\x00", 31) + "\x01" + strings.repeat("\x00", 31) + "\x02"
    assert(signature_to_raw(Curve.P256, good) == Some(one_two.copy()), "r = 1, s = 2")
    assert(signature_to_der(Curve.P256, one_two) == Some(good.copy()), "and back")
    let bad = [
        "308106020101020102",      // the length in the long form
        "30060201010201020000",    // bytes after
        "3007020101020102",        // a length past the end
        "300702020001020102",      // a leading zero
        "30060201ff020102",        // a negative number
        "3003020101",              // one number
        "3009020101020102020103",  // three
        "3006030101020102",        // not an INTEGER
        "3106020101020102",        // not a SEQUENCE
        "30050200020102",          // an empty INTEGER
        "",
    ]
    for b in bad {
        match signature_to_raw(Curve.P256, raw(b)) {
            Some(_) => panic(f"{b} read as a signature")
            None    => { }
        }
    }
    // A high bit takes a zero in front, and only then.
    let high = strings.repeat("\xff", 32) + strings.repeat("\x00", 31) + "\x80"
    let der = signature_to_der(Curve.P256, high) or panic("a fixed-width signature")
    assert(hex.encode(der) == "3027022100" + strings.repeat("ff", 32) + "02020080", hex.encode(der))
    assert(signature_to_raw(Curve.P256, der) == Some(high.copy()), "and back")
    // A number too large for the curve, and the wrong width.
    match signature_to_raw(Curve.P256, signature_to_der(Curve.P384, strings.repeat("\x01", 96)) or panic("P-384")) {
        Some(_) => panic("48 bytes in a P-256 signature")
        None    => { }
    }
    match signature_to_der(Curve.P256, strings.repeat("\x01", 63)) {
        Some(_) => panic("63 bytes")
        None    => { }
    }
}

@test fn keys_round_trip() -> Result[(), pkey.Error] {
    for c in curves {
        let key = generate(c)?
        let public = key.public_key()?
        let hash = hash_for(c)
        let n = c.size()
        let sig = key.sign(hash, "m")?
        // The private key: PKCS #8, PEM, encrypted, and its scalar.
        assert(private_from_der(key.der()?)?.public_key()?.der()? == public.der()?, f"{c.name()}: PKCS #8")
        assert(private_from_pem(key.pem()?, "")?.scalar()? == key.scalar()?, f"{c.name()}: PEM")
        assert(private_from_pem(key.encrypted_pem("pw")?, "pw")?.scalar()? == key.scalar()?, f"{c.name()}: encrypted PEM")
        assert(private_from_encrypted_der(key.encrypted_der("pw")?, "pw")?.scalar()? == key.scalar()?, f"{c.name()}: encrypted DER")
        match private_from_pem(key.encrypted_pem("pw")?, "wp") {
            Ok(_)  => panic("opened with the wrong passphrase")
            Err(e) => assert(kind(e) == "passphrase", kind(e))
        }
        let d = key.scalar()?
        assert(d.len() == n, f"{c.name()}: a scalar of {d.len()} bytes")
        let again = private_from_scalar(c, d)?
        assert(again.public_key()?.der()? == public.der()?, f"{c.name()}: the public key of the scalar")
        assert(public.verify(hash, "m", again.sign(hash, "m")?)?, f"{c.name()}: the key of the scalar signs")
        // The public key: SubjectPublicKeyInfo and both forms of the point.
        assert(public_from_der(public.der()?)?.verify(hash, "m", sig)?, f"{c.name()}: SubjectPublicKeyInfo")
        assert(public_from_pem(public.pem()?)?.verify(hash, "m", sig)?, f"{c.name()}: PEM")
        let point = public.point()?
        assert(point.len() == 2 * n + 1 && point[0] == 4, f"{c.name()}: a point of {point.len()} bytes")
        assert(public_from_point(c, point)?.der()? == public.der()?, f"{c.name()}: from the point")
        let short = public.point_compressed()?
        assert(short.len() == n + 1 && (short[0] == 2 || short[0] == 3) && short[1..] == point[1..1 + n], f"{c.name()}: compressed")
        let expanded = public_from_point(c, short)?
        assert(expanded.point()? == point && expanded.verify(hash, "m", sig)?, f"{c.name()}: from the compressed point")
        // The other y is another key.
        var flipped = strbuf()
        flipped.push_byte(short[0] ^ 1)
        flipped.push(short[1..])
        assert(!public_from_point(c, flipped.into_string())?.verify(hash, "m", sig)?, f"{c.name()}: the other root")
    }
    return Ok(())
}

@test fn refusals() -> Result[(), pkey.Error] {
    let key = generate(Curve.P256)?
    let public = key.public_key()?
    let point = public.point()?
    // Not on the curve: y plus one.
    var off = strbuf()
    off.push(point[0..64])
    off.push_byte(point[64] ^ 1)
    for bad in [
        off.into_string(),
        point[0..64].copy(),
        "",
        "\x04",
        strings.repeat("\x00", 65),
        "\x00",
    ] {
        match public_from_point(Curve.P256, bad) {
            Ok(_)  => panic(f"{hex.encode(bad)} is not a point")
            Err(e) => assert(strings.starts_with(kind(e), "encoding: "), kind(e))
        }
    }
    // A point of P-256 is not one of P-384.
    match public_from_point(Curve.P384, point) {
        Ok(_)  => panic("a P-256 point on P-384")
        Err(e) => assert(kind(e) == "encoding: a point of P-384", kind(e))
    }
    // Scalars out of range: zero, the order and all ones.
    let order = raw("ffffffff00000000ffffffffffffffffbce6faada7179e84f3b9cac2fc632551")
    for bad in [strings.repeat("\x00", 32), order, strings.repeat("\xff", 32), "\x01"] {
        match private_from_scalar(Curve.P256, bad) {
            Ok(_)  => panic(f"{hex.encode(bad)} is not a scalar")
            Err(e) => assert(strings.starts_with(kind(e), "encoding: "), kind(e))
        }
    }
    // The order less one is the last scalar.
    let last = raw("ffffffff00000000ffffffffffffffffbce6faada7179e84f3b9cac2fc632550")
    assert(private_from_scalar(Curve.P256, last)?.scalar()? == last, "n - 1")
    assert(private_from_scalar(Curve.P256, strings.repeat("\x00", 31) + "\x01")?.scalar()?.len() == 32, "one, at full width")
    match key.sign("whirlpool-9", "m") {
        Ok(_)  => panic("an unknown hash")
        Err(e) => assert(kind(e) == "hash: whirlpool-9", kind(e))
    }
    match public.verify_raw("whirlpool-9", "m", "short") {
        Ok(_)  => panic("an unknown hash")
        Err(e) => assert(kind(e) == "hash: whirlpool-9", kind(e))
    }
    // A key on a curve that is not one of the three: secp256k1, from
    // its generator.
    let k1 = raw("3056301006072a8648ce3d020106052b8104000a0342000479be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798483ada7726a3c4655da4fbfc0e1108a8fd17b448a68554199c47d08ffb10d4b8")
    match public_from_der(k1) {
        Ok(_)  => panic("secp256k1 read")
        Err(e) => assert(e.message() == "the key is an elliptic-curve key on another curve, not a key on P-256, P-384 or P-521", e.message())
    }
    return Ok(())
}

@bench fn sign_p256(n: int) {
    let key = generate(Curve.P256) or panic("a key")
    for _ in 0..n { discard key.sign("sha256", "message") }
}

@bench fn verify_p256(n: int) {
    let key = generate(Curve.P256) or panic("a key")
    let public = key.public_key() or panic("the public key")
    let sig = key.sign("sha256", "message") or panic("signing")
    for _ in 0..n { discard public.verify("sha256", "message", sig) }
}
