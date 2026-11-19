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

// A scalar as Wycheproof writes one, the contents of an INTEGER, at
// the width of the curve.
fn scalar(h: string, n: size) -> string {
    var s = raw(h)
    while s.len() > n && s[0] == 0 { s = s[1..].copy() }
    return strings.repeat("\x00", n - s.len()) + s
}

// Wycheproof's points: every valid case gives the shared secret of the
// file, and every invalid one, a point that is not on the curve or not
// a point at all, is an error. The one "acceptable" case is a
// compressed point, which this takes.
@test fn wycheproof_points() -> Result[(), pkey.Error] {
    var valid = 0
    var invalid = 0
    var acceptable = 0
    for line in ecpoint {
        let f = strings.split(line, " ")
        let what = f"case {f[0]} ({f[2]})"
        let key = private_from_scalar(Curve.P256, scalar(f[3], 32))?
        let r = key.shared(raw(f[4]))
        if f[1] == "invalid" {
            match r {
                Ok(_)  => panic(f"{what}: a secret from a bad point")
                Err(e) => assert(strings.starts_with(kind(e), "encoding: ") || strings.starts_with(kind(e), "library: "), kind(e))
            }
            invalid += 1
        } else {
            match r {
                Ok(got) => assert(hex.encode(got) == f[5], f"{what}: {hex.encode(got)}")
                Err(e)  => panic(f"{what}: {e.message()}")
            }
            if f[1] == "valid" {
                valid += 1
            } else {
                assert(f[2] == "CompressedPoint" || strings.contains(f[2], "Compressed"), what)
                acceptable += 1
            }
        }
    }
    assert(valid == 330 && invalid == 24 && acceptable == 1, f"{valid} valid, {invalid} invalid, {acceptable} acceptable")
    return Ok(())
}

@test fn both_sides_agree_on_every_curve() -> Result[(), pkey.Error] {
    for c in [Curve.P256, Curve.P384, Curve.P521] {
        let a = generate(c)?
        let b = generate(c)?
        let n = c.size()
        let pa = a.public_key()?
        let pb = b.public_key()?
        assert(pa.len() == 2 * n + 1 && pa[0] == 4 && pa != pb, f"{c.name()}: a point of {pa.len()} bytes")
        let s = a.shared(pb)?
        assert(s.len() == n && b.shared(pa)? == s, f"{c.name()}: one secret of {s.len()} bytes")
        // The compressed forms name the same points.
        let ca = a.public_key_compressed()?
        assert(ca.len() == n + 1 && b.shared(ca)? == s, f"{c.name()}: compressed")
        // And the key comes back from every form it is written in.
        assert(private_from_der(a.der()?)?.shared(pb)? == s, f"{c.name()}: PKCS #8")
        assert(private_from_pem(a.pem("")?, "")?.shared(pb)? == s, f"{c.name()}: PEM")
        assert(private_from_pem(a.pem("pw")?, "pw")?.shared(pb)? == s, f"{c.name()}: encrypted PEM")
        assert(private_from_scalar(c, a.scalar()?)?.shared(pb)? == s, f"{c.name()}: the scalar")
        let (on, point) = point_from_der(a.public_der()?)?
        assert(on.name() == c.name() && point == pa, f"{c.name()}: SubjectPublicKeyInfo")
        assert(a.curve().name() == c.name(), c.name())
    }
    return Ok(())
}

@test fn bad_peers_are_errors() -> Result[(), pkey.Error] {
    let key = generate(Curve.P256)?
    let other = generate(Curve.P384)?
    let point = generate(Curve.P256)?.public_key()?
    var off = strbuf()
    off.push(point[0..64])
    off.push_byte(point[64] ^ 1)
    for bad in [
        off.into_string(),
        "",
        point[0..64].copy(),
        point + "\x00",
        other.public_key()?,
        strings.repeat("\x00", 65),
        "\x00",
    ] {
        match key.shared(bad) {
            Ok(_)  => panic(f"a secret from {hex.encode(bad)}")
            Err(e) => assert(strings.starts_with(kind(e), "encoding: "), kind(e))
        }
    }
    // The library says why.
    match key.shared(strings.repeat("\x04", 65)) {
        Ok(_)  => panic("a secret from a point off the curve")
        Err(e) => assert(strings.contains(e.message(), "error:"), e.message())
    }
    return Ok(())
}

@bench fn shared_p256(n: int) {
    let a = generate(Curve.P256) or panic("a key")
    let b = generate(Curve.P256) or panic("a key")
    let pb = b.public_key() or panic("a point")
    for _ in 0..n { discard a.shared(pb) }
}
