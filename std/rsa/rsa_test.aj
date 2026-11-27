import "ecdsa"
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

// One key for the tests that need any key: making one takes a moment.
fn test_key() -> PrivateKey {
    return generate(2048) or panic("generating a key")
}

// Wycheproof's PKCS #1 v1.5 signatures: every valid one verifies and
// every invalid one does not. The one "acceptable" case is a signature
// whose DigestInfo leaves out the NULL parameters of the hash, which
// old signers wrote; OpenSSL refuses it, and so does this.
@test fn wycheproof_pkcs1_signatures() -> Result[(), pkey.Error] {
    mut counts = [0, 0, 0, 0]
    for line in pkcs1 {
        let f = strings.split(line, " ")
        let key = public_from_der(raw(pkcs1_keys[size(strings.parse_int(f[3]) or panic("an index"))]))?
        let got = key.verify_pkcs1("sha256", raw(f[4]), raw(f[5]))?
        if f[1] == "valid" {
            assert(got, f"case {f[0]} ({f[2]}) does not verify")
            counts[0] += 1
        } else if f[1] == "invalid" {
            assert(!got, f"case {f[0]} ({f[2]}) verifies")
            counts[1] += 1
        } else if got {
            counts[2] += 1
        } else {
            assert(f[2] == "MissingNull", f"case {f[0]} ({f[2]}) is {f[1]}")
            counts[3] += 1
        }
    }
    assert(counts[0] == 9 && counts[1] == 249 && counts[2] == 0 && counts[3] == 1, f"{counts[0]} valid, {counts[1]} invalid, {counts[2]} acceptable taken, {counts[3]} refused")
    return Ok(())
}

@test fn wycheproof_pss_signatures() -> Result[(), pkey.Error] {
    mut valid = 0
    mut invalid = 0
    let key = public_from_der(raw(pss_keys[0]))?
    for line in pss {
        let f = strings.split(line, " ")
        let got = key.verify_pss("sha256", raw(f[4]), raw(f[5]))?
        assert(got == key.verify_pss_with("sha256", raw(f[4]), raw(f[5]), 32, "sha256")?, f"case {f[0]}: the two forms disagree")
        if f[1] == "valid" {
            assert(got, f"case {f[0]} ({f[2]}) does not verify")
            // The salt is 32 bytes, and no other length will do.
            assert(!key.verify_pss_with("sha256", raw(f[4]), raw(f[5]), 20, "")?, f"case {f[0]} verifies with a salt of 20")
            valid += 1
        } else {
            assert(f[1] == "invalid" && !got, f"case {f[0]} ({f[2]}) verifies")
            invalid += 1
        }
    }
    assert(valid == 63 && invalid == 45, f"{valid} valid, {invalid} invalid")
    return Ok(())
}

@test fn wycheproof_oaep_decryption() -> Result[(), pkey.Error] {
    mut valid = 0
    mut invalid = 0
    let key = private_from_der(raw(oaep_keys[0]))?
    for line in oaep {
        let f = strings.split(line, " ")
        let r = key.decrypt_oaep_with("sha256", "sha256", raw(f[6]), raw(f[5]))
        if f[1] == "valid" {
            match r {
                Ok(msg) => assert(hex.encode(msg) == hex.encode(raw(f[4])), f"case {f[0]}: another message")
                Err(e)  => panic(f"case {f[0]} ({f[2]}): {kind(e)}")
            }
            valid += 1
        } else {
            assert(f[1] == "invalid", f"case {f[0]} is {f[1]}")
            match r {
                Ok(_)  => panic(f"case {f[0]} ({f[2]}) decrypts")
                Err(e) => assert(kind(e) == "decryption", f"case {f[0]}: {kind(e)}")
            }
            invalid += 1
        }
    }
    assert(valid == 18 && invalid == 19, f"{valid} valid, {invalid} invalid")
    return Ok(())
}

@test fn sign_and_verify() -> Result[(), pkey.Error] {
    let key = test_key()
    let public = key.public_key()?
    assert(public.bits()? == 2048 && public.size()? == 256, f"{public.bits()?} bits")
    assert(hex.encode(public.exponent()?) == "010001", hex.encode(public.exponent()?))
    let msg = "the quick brown fox"
    for hash in ["sha256", "sha384", "sha512", "sha1", "sha3-256"] {
        let pss = key.sign_pss(hash, msg)?
        assert(pss.len() == 256 && public.verify_pss(hash, msg, pss)?, f"PSS with {hash}")
        assert(key.sign_pss(hash, msg)? != pss, "PSS is randomized")
        assert(!public.verify_pss(hash, msg + "!", pss)? && !public.verify_pkcs1(hash, msg, pss)?, f"PSS with {hash}, misused")
        let v15 = key.sign_pkcs1(hash, msg)?
        assert(v15.len() == 256 && public.verify_pkcs1(hash, msg, v15)?, f"PKCS #1 v1.5 with {hash}")
        assert(key.sign_pkcs1(hash, msg)? == v15, "PKCS #1 v1.5 is deterministic")
        assert(!public.verify_pkcs1(hash, msg + "!", v15)? && !public.verify_pss(hash, msg, v15)?, f"PKCS #1 v1.5 with {hash}, misused")
    }
    assert(!public.verify_pss("sha512", msg, key.sign_pss("sha256", msg)?)?, "another hash")
    // Other parameters, and exactly those.
    let odd = key.sign_pss_with("sha256", msg, 20, "sha1")?
    assert(public.verify_pss_with("sha256", msg, odd, 20, "sha1")?, "a salt of 20 and MGF1 over SHA-1")
    assert(!public.verify_pss("sha256", msg, odd)? && !public.verify_pss_with("sha256", msg, odd, 20, "")?, "other parameters verify")
    assert(!public.verify_pss_with("sha256", msg, odd, 21, "sha1")?, "another salt length verifies")
    // Malformed signatures are not signatures.
    for bad in ["", "short", strings.repeat("\x00", 256), strings.repeat("\xff", 256), odd + "\x00"] {
        assert(!public.verify_pss("sha256", msg, bad)? && !public.verify_pkcs1("sha256", msg, bad)?, "a malformed signature verifies")
    }
    return Ok(())
}

@test fn encrypt_and_decrypt() -> Result[(), pkey.Error] {
    let key = test_key()
    let public = key.public_key()?
    for msg in ["", "k", strings.repeat("x", 190)] {
        let ct = public.encrypt_oaep(msg)?
        assert(ct.len() == 256 && public.encrypt_oaep(msg)? != ct, "randomized, at the size of the key")
        assert(key.decrypt_oaep(ct)? == msg, f"a message of {msg.len()} bytes")
    }
    // One byte more than OAEP over SHA-256 holds in 2048 bits.
    match public.encrypt_oaep(strings.repeat("x", 191)) {
        Ok(_)  => panic("191 bytes encrypted")
        Err(e) => {
            assert(kind(e) == "library: encrypting", kind(e))
            assert(strings.contains(e.message(), "error:") && strings.contains(e.message(), "too large"), e.message())
        }
    }
    let ct = public.encrypt_oaep_with("sha1", "", "label", "m")?
    assert(key.decrypt_oaep_with("sha1", "", "label", ct)? == "m", "SHA-1 and a label")
    assert(key.decrypt_oaep_with("sha1", "sha1", "label", ct)? == "m", "the MGF1 hash named")
    for (hash, label) in [("sha1", "other"), ("sha1", ""), ("sha256", "label")] {
        match key.decrypt_oaep_with(hash, "", label, ct) {
            Ok(_)  => panic(f"decrypted with {hash} and the label {label}")
            Err(e) => assert(kind(e) == "decryption" && e.message() == "decryption failed", e.message())
        }
    }
    let other = test_key()
    for bad in [ct[0..255].copy(), ct + "\x00", "", strings.repeat("\x00", 256)] {
        match key.decrypt_oaep_with("sha1", "", "label", bad) {
            Ok(_)  => panic("a malformed ciphertext decrypted")
            Err(e) => assert(kind(e) == "decryption", kind(e))
        }
    }
    match other.decrypt_oaep_with("sha1", "", "label", ct) {
        Ok(_)  => panic("another key decrypted")
        Err(e) => assert(kind(e) == "decryption", kind(e))
    }
    return Ok(())
}

@test fn refusals() -> Result[(), pkey.Error] {
    for bits in [0, 512, 1024, 2047, 16385, -1] {
        match generate(bits) {
            Ok(_)  => panic(f"a key of {bits} bits")
            Err(e) => assert(kind(e) == f"key size: {bits}", kind(e))
        }
    }
    assert(pkey.Error.KeySize(bits: 1024).message() == "rsa keys below 2048 bits are refused; 1024 asked", "the message")
    let key = test_key()
    let public = key.public_key()?
    for hash in ["sha257", "", "md5-sha1x", "sha\x00256"] {
        match key.sign_pss(hash, "m") {
            Ok(_)  => panic(f"signed with {hash}")
            Err(e) => assert(kind(e) == f"hash: {hash}", kind(e))
        }
        match public.verify_pkcs1(hash, "m", "s") {
            Ok(_)  => panic(f"verified with {hash}")
            Err(e) => assert(kind(e) == f"hash: {hash}", kind(e))
        }
        match public.encrypt_oaep_with(hash, "", "", "m") {
            Ok(_)  => panic(f"encrypted with {hash}")
            Err(e) => assert(kind(e) == f"hash: {hash}", kind(e))
        }
    }
    match key.sign_pss_with("sha256", "m", -2, "") {
        Ok(_)  => panic("a negative salt")
        Err(e) => assert(kind(e) == "input: a salt length below zero", kind(e))
    }
    // A salt that does not fit the key is the library's to refuse.
    match key.sign_pss_with("sha512", "m", 300, "") {
        Ok(_)  => panic("a salt of 300 bytes in 2048 bits")
        Err(e) => assert(strings.starts_with(kind(e), "library: ") && strings.contains(e.message(), "error:"), e.message())
    }
    // An elliptic-curve key is not an RSA key.
    let ec = ecdsa.generate(ecdsa.Curve.P256)?
    match private_from_der(ec.der()?) {
        Ok(_)  => panic("an EC key read as RSA")
        Err(e) => assert(e.message() == "the key is an elliptic-curve key, not an RSA key", e.message())
    }
    match public_from_pem(ec.public_key()?.pem()?) {
        Ok(_)  => panic("an EC key read as RSA")
        Err(e) => assert(kind(e) == "wrong key: an RSA key", kind(e))
    }
    return Ok(())
}

@test fn keys_round_trip() -> Result[(), pkey.Error] {
    let key = test_key()
    let public = key.public_key()?
    let sig = key.sign_pkcs1("sha256", "m")?
    // The private key, four ways.
    let der = key.der()?
    assert(private_from_der(der)?.sign_pkcs1("sha256", "m")? == sig, "PKCS #8 DER")
    let text = key.pem()?
    assert(strings.starts_with(text, "-----BEGIN PRIVATE KEY-----\n"), text[0..30])
    assert(private_from_pem(text, "")?.sign_pkcs1("sha256", "m")? == sig, "PKCS #8 PEM")
    assert(private_from_pem(text, "ignored")?.sign_pkcs1("sha256", "m")? == sig, "a passphrase nobody needs")
    let locked = key.encrypted_pem("correct horse")?
    assert(strings.starts_with(locked, "-----BEGIN ENCRYPTED PRIVATE KEY-----\n") && !strings.contains(locked, text[40..80]), "encrypted")
    assert(private_from_pem(locked, "correct horse")?.sign_pkcs1("sha256", "m")? == sig, "encrypted PEM")
    assert(private_from_encrypted_der(key.encrypted_der("pw")?, "pw")?.sign_pkcs1("sha256", "m")? == sig, "encrypted DER")
    for wrong in ["", "incorrect horse", "correct horse ", "a\x00b"] {
        match private_from_pem(locked, wrong) {
            Ok(_)  => panic(f"opened with {wrong}")
            Err(e) => assert(kind(e) == "passphrase", kind(e))
        }
    }
    match key.encrypted_pem("") {
        Ok(_)  => panic("encrypted under nothing")
        Err(e) => assert(kind(e) == "passphrase", kind(e))
    }
    // The public key, as SubjectPublicKeyInfo, PKCS #1 and numbers.
    let spki = public.der()?
    assert(public_from_der(spki)?.verify_pkcs1("sha256", "m", sig)?, "SubjectPublicKeyInfo DER")
    assert(public_from_pem(public.pem()?)?.der()? == spki, "SubjectPublicKeyInfo PEM")
    let n = public.modulus()?
    let e = public.exponent()?
    assert(n.len() == 256 && n[0] & 0x80 != 0, "a modulus of 2048 bits")
    assert(public_from_components(n, e)?.der()? == spki, "from n and e")
    assert(public_from_components("\x00\x00" + n, "\x00" + e)?.der()? == spki, "with leading zeros")
    assert(private_from_der(der)?.public_key()?.der()? == spki, "the public half of the private key")
    // Not keys.
    for bad in ["", "junk", der[0..der.len() - 1].copy(), der + "\x00", spki.copy()] {
        match private_from_der(bad) {
            Ok(_)  => panic("a malformed private key was read")
            Err(e) => assert(strings.starts_with(kind(e), "encoding: "), kind(e))
        }
    }
    for bad in ["", spki[0..spki.len() - 1].copy(), spki + "\x00", der] {
        match public_from_der(bad) {
            Ok(_)  => panic("a malformed public key was read")
            Err(e) => assert(strings.starts_with(kind(e), "encoding: "), kind(e))
        }
    }
    match private_from_pem(public.pem()?, "") {
        Ok(_)  => panic("a public key read as private")
        Err(e) => assert(e.message() == "not a PEM private key: no PRIVATE KEY block", e.message())
    }
    match public_from_pem("nothing") {
        Ok(_)  => panic("no PEM at all")
        Err(e) => assert(e.message() == "pem: no BEGIN line", e.message())
    }
    return Ok(())
}

@bench fn sign_pss_2048(n: int) {
    let key = test_key()
    for _ in 0..n { discard key.sign_pss("sha256", "message") }
}

@bench fn verify_pss_2048(n: int) {
    let key = test_key()
    let public = key.public_key() or panic("the public key")
    let sig = key.sign_pss("sha256", "message") or panic("signing")
    for _ in 0..n { discard public.verify_pss("sha256", "message", sig) }
}
