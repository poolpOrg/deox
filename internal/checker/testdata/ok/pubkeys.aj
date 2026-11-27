// The public-key packages over the system's libcrypto: key agreement
// and signatures on the NIST curves, RSA, and a certificate authority
// of two certificates. Everything printed is fixed: the keys are, and
// what is random, an ECDSA or a PSS signature, is only verified.
import "ecdh"
import "ecdsa"
import "hex"
import "pkey"
import "rsa"
import "time"
import "x509"

// A test key, made with `openssl genpkey`: not a secret.
let rsa_key = "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQCxgivDqiX8YhBI\n315ldbODhanAaBBSSjcw+wj4vp+fCt74OTDhEtFlITqOuyBtbjXVHgFkcTzojIIs\nK3BpNQD67B5kt/sA81U7anOm+Ju8Sm1brsyMdjLDr8okogxA6F5+2C4IVtD2vEBx\nULE0ozHUMu3y0JJKXQr/2yXayxD/A2ppi3v3SF/3KhsmhMzvE+r0IIpjXSOCGMRz\nreKMJWZN0I6wqRExoBs6p99IIJSrI0k0nBVWzPU6LMXATBM6gk1a+egc1VyGZhX6\nUYWp9wsvtFuHRfcZH51ljfQ96Dm94eecPl6n/P5nHRQvfo2twLhUojrzsRFErtEd\nfc4oUKqTAgMBAAECggEABNBe7M4vJt+8nqf6y2Lxx14B8zHfShwGeybpC2CVZklz\n2o99KogeyFCqYeHj8z516fMHs/hONTr6R3Bg0A7xQ9zQxjJ8dX4j5ZnxdlRvr3Tl\nRQNB5jKeaygtTJOzJAopOzoUUC2VOoZzHkpDRAYuUm7p0m1Nn66o9F9hG28+ZWwK\nuhxk24uoJdipFOWdKXwxwOs1sr+CReJnA3I8kbi7c+RN1aii20cAGngHd2M2BYSP\nzuVV/Z+3103ds60oiHvuIQaSndRZKHzp3bG2O2oounOngEN+ZejuTL2Oz8KBCAfj\njv/y0PDgpBWg9QJ5IUqOOUYzneLr4ky3CBHTpEEkQQKBgQDZt5XfKoc+cIntA9+Y\n6RzDdT1kkez8C41UkVqd9QpuFX2/GUTK6nGjgKeimW1Hi9MNYPcsOb7C5ffM9BlA\nVYObgmODl7aRMq3P/SYuYuaSkR8z/otpP+0VYxcCmKTRnh/e0efvejWvFdvRwEWP\noA+luC+7fzhgMlLy6Fvj6MrmSwKBgQDQuJ2cbKgET2Q5Pel3wQRSvPjbNqpjwewZ\nlI7M80sBKAjQ2FUHTHvCmw/l9fLbtYHIe+fOwr0iJUsawpF5Kd+XNKtgnwD7BstU\nyP44Yz0yoEGGOb/uoWh3cd97ic2RPcblCZepPcM9s9UtsoWA30LoMWpNs6x7UH8D\nWhL6FJU/2QKBgEduQk/L5j+IMNiAktXadcNzLcdXUUeIisAaSH7WrKtdhbozEiz5\nKnuYdGeWqxH0QDR9gdsSvxG23cxyse43oExfRUMhfZa55+j7h5FkhX3E+1XVx+uq\nO6Dut9f0OO9FT/ONLumVURO2uj5hNPFgdIHMomyD2v1ExY5Iyg1GjXttAoGAXfN8\nHrlaN/Z0qr+Po/QiOgwOCL7mm9jiqfERBnhNPswCi9+VBqAK5WJfGahIFVXygYgk\npBFMiV44HGeQi/WpS6rNqcRo8JXyWMvQgxlIps00MXM1TfkhyQJdEoLJIaOpL9fN\niMTgaZnVT6iYJ5ZXy6TSsP87mJZ3Vc7p0+AH/qECgYEAtYdqPAethwl5/ln5awAG\nosGgRsQuW73GmGOINq7gvImmc3lHLce+H7N7jbSk4jm41LWM7SeF0SssqKDsucxs\nZ7plBz8u9ArXChNfB7+ssHsiyckbLUz2zMr8ETQ07aMjaqqNJU7irjyTc5DaX5vz\nCFKfLx2Yd248OzyPT0I4I58=\n-----END PRIVATE KEY-----\n"

fn raw(h: string) -> string {
    return hex.decode(h) or panic("hex")
}

fn yes(b: bool) -> string {
    return if b { "yes" } else { "no" }
}

// What a verification came to: the kind of failure, without the
// reason, which is the library's own sentence and changes with its
// version.
fn verdict(r: Result[(), x509.Error]) -> string {
    return match r {
        Ok(_)  => "verified"
        Err(e) => match e {
            Expired(_)       => "x509: expired"
            NotYetValid(_)   => "x509: not yet valid"
            UnknownIssuer(_) => "x509: unknown issuer"
            NameMismatch(_)  => "x509: name mismatch"
            _                => e.message()
        }
    }
}

fn main() -> Result[(), Error] {
    // Key agreement on P-256 between two fixed scalars, and on P-384
    // with a compressed point.
    let a = ecdh.private_from_scalar(ecdh.Curve.P256, raw("c9afa9d845ba75166b5c215767b1d6934e50c3db36e89b127b8a622b120f6721"))?
    let b = ecdh.private_from_scalar(ecdh.Curve.P256, raw("0f56db78ca460b055c500064824bed999a25aaf48ebb519ac201537b85479813"))?
    print(hex.encode(a.public_key()?))
    print(hex.encode(b.public_key_compressed()?))
    print(hex.encode(a.shared(b.public_key()?)?))
    print(yes(b.shared(a.public_key_compressed()?)? == a.shared(b.public_key()?)?))
    let c = ecdh.private_from_scalar(ecdh.Curve.P384, raw("6b9d3dad2e1b8c1c05b19875b6659f4de23c3b667bf297ba9aa47740787137d896d5724e4c70a825f872c9ea60d2edf5"))?
    print(hex.encode(c.shared(c.public_key_compressed()?)?))
    match a.shared(c.public_key()?) {
        Ok(s)  => print(hex.encode(s))
        Err(e) => print(e.message())
    }

    // ECDSA: the signature is random, so it is only verified; the two
    // encodings of one are fixed.
    let signer = ecdsa.private_from_scalar(ecdsa.Curve.P256, raw("c9afa9d845ba75166b5c215767b1d6934e50c3db36e89b127b8a622b120f6721"))?
    let public = signer.public_key()?
    print(hex.encode(public.der()?))
    let sig = signer.sign("sha256", "sample")?
    let fixed = signer.sign_raw("sha256", "sample")?
    let hash = "sha256"
    let good = yes(public.verify(hash, "sample", sig)?) + " " + yes(public.verify_raw(hash, "sample", fixed)?)
    print(f"{good} {fixed.len()}")
    print(yes(public.verify(hash, "simple", sig)?) + " " + yes(public.verify(hash, "sample", fixed)?))
    let der = ecdsa.signature_to_der(ecdsa.Curve.P256, raw("0000000000000000000000000000000000000000000000000000000000000001" + "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")) or ""
    print(hex.encode(der))
    match ecdsa.signature_to_raw(ecdsa.Curve.P256, der + "\x00") {
        Some(_) => print("yes")
        None    => print("no")
    }

    // RSA with a fixed key: PKCS #1 v1.5 signs the same bytes every
    // time, PSS and OAEP do not.
    let key = rsa.private_from_pem(rsa_key, "")?
    let rsa_public = key.public_key()?
    print(f"{rsa_public.bits()?} bits, e = {hex.encode(rsa_public.exponent()?)}")
    let v15 = key.sign_pkcs1("sha256", "sample")?
    print(hex.encode(v15))
    let pss = key.sign_pss("sha256", "sample")?
    print(yes(rsa_public.verify_pkcs1(hash, "sample", v15)?) + " " + yes(rsa_public.verify_pss(hash, "sample", pss)?) + " " +
        yes(rsa_public.verify_pss(hash, "sample", v15)?))
    print(key.decrypt_oaep(rsa_public.encrypt_oaep("a session key")?)?)
    match key.decrypt_oaep(v15) {
        Ok(m)  => print(m)
        Err(e) => print(e.message())
    }
    match rsa.generate(1024) {
        Ok(_)  => print("a key of 1024 bits")
        Err(e) => print(e.message())
    }
    match key.sign_pss("sha257", "sample") {
        Ok(_)  => print("signed")
        Err(e) => print(e.message())
    }
    match rsa.private_from_der(signer.der()?) {
        Ok(_)  => print("an EC key as RSA")
        Err(e) => print(e.message())
    }

    // A root on Ed25519 and a server certificate under it. Ed25519
    // signatures are deterministic, so with fixed keys, serial numbers
    // and dates the certificates are the same bytes every time.
    let root_key = x509.ed25519_key(raw("9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60"))?
    mut root_t = x509.ca_template("Example Root", 0)
    root_t.serial = "\x01"
    root_t.not_before = time.datetime(2026, 1, 1, 0, 0, 0)
    root_t.not_after = time.datetime(2036, 1, 1, 0, 0, 0)
    let root = x509.self_signed(root_t, root_key)?
    mut leaf_t = x509.server_template("www.example.test", 0)
    leaf_t.serial = "\x02"
    leaf_t.not_before = time.datetime(2026, 1, 1, 0, 0, 0)
    leaf_t.not_after = time.datetime(2027, 1, 1, 0, 0, 0)
    let leaf = x509.sign(leaf_t, signer.pkey().public_key()?, root, root_key)?
    print(root.fingerprint_hex())
    print(leaf.fingerprint_hex())
    print(f"{leaf.serial} {leaf.subject} <- {leaf.issuer}, {leaf.not_before.format()} to {leaf.not_after.format()}, {leaf.signature_algorithm}")
    let june = time.datetime(2026, 6, 1, 12, 0, 0).unix()
    for (name, at) in [
        ("www.example.test", june),
        ("example.test", june),
        ("www.example.test", june + 365 * 86400),
        ("www.example.test", june - 365 * 86400),
    ] {
        mut roots = x509.pool()
        roots.add(root)
        mut o = x509.verify_options(roots, name)
        o.at = at
        print(verdict(leaf.verify(o)))
    }
    mut nobody = x509.verify_options(x509.pool(), "www.example.test")
    nobody.at = june
    print(verdict(leaf.verify(nobody)))
    return Ok(())
}
