import "hex"
import "strings"

fn raw(h: string) -> string {
    if h == "-" { return "" }
    return hex.decode(h) or panic(f"not hex: {h}")
}

fn kind(e: Error) -> string {
    return match e {
        KeyLength(got)     => f"length {got}"
        Mismatch           => "mismatch"
        ContextLength(got) => f"context {got}"
        Encoding           => "encoding"
        Pem(err)           => err.message()
    }
}

// RFC 8032 §7.1 to §7.3: the public key of each seed, the signature,
// and that it verifies under its own variant and context only.
@test fn rfc8032_vectors() -> Result[(), Error] {
    var plain = 0
    var ctx = 0
    var ph = 0
    for line in rfc_vectors {
        let f = strings.split(line, " ")
        let what = f"test vector {f[0]} ({f[1]})"
        let seed = raw(f[2])
        let public = raw(f[3])
        let msg = raw(f[4])
        let context = raw(f[5])
        let sig = raw(f[6])
        assert(public_key(seed)? == public, f"{what}: the public key")
        if f[1] == "Ed25519" {
            plain += 1
            assert(sign(seed, msg)? == sig, f"{what}: the signature")
            assert(sign(seed + public, msg)? == sig, f"{what}: the signature of the long key")
            assert(verify(public, msg, sig), f"{what} does not verify")
            assert(!verify_ph(public, msg, sig, "") && !verify_ctx(public, msg, sig, "x"), f"{what} verifies as a variant")
        } else if f[1] == "Ed25519ctx" {
            ctx += 1
            assert(sign_ctx(seed, msg, context)? == sig, f"{what}: the signature")
            assert(verify_ctx(public, msg, sig, context), f"{what} does not verify")
            assert(!verify_ctx(public, msg, sig, context + "x") && !verify(public, msg, sig), f"{what} verifies elsewhere")
            assert(!verify_ph(public, msg, sig, context), f"{what} verifies as Ed25519ph")
        } else {
            assert(f[1] == "Ed25519ph", what)
            ph += 1
            assert(sign_ph(seed, msg, context)? == sig, f"{what}: the signature")
            assert(verify_ph(public, msg, sig, context), f"{what} does not verify")
            assert(!verify_ph(public, msg, sig, "x") && !verify(public, msg, sig), f"{what} verifies elsewhere")
        }
    }
    assert(plain == 5 && ctx == 4 && ph == 1, f"{plain} Ed25519, {ctx} Ed25519ctx, {ph} Ed25519ph")
    return Ok(())
}

// The vectors of the Ed25519 paper: messages of 0 to 127 bytes.
@test fn paper_vectors_sign_and_verify() -> Result[(), Error] {
    for line in paper_vectors {
        let f = strings.split(line, " ")
        let seed = raw(f[0])
        let public = raw(f[1])
        let msg = raw(f[2])
        let s = signer(seed)?
        assert(s.public_key() == public, f"the public key of {f[0]}")
        let sig = s.sign(msg)
        assert(hex.encode(sig) == f[3], f"the signature of {f[2]} under {f[0]}")
        assert(verify(public, msg, sig), f"the signature of {f[2]} under {f[0]} does not verify")
        // A flipped bit anywhere is refused.
        assert(!verify(public, msg + "x", sig), "another message")
        for at in [size(0), 31, 32, 63] {
            var changed = strbuf()
            for i in 0..sig.len() { changed.push_byte(if i == at { sig[i] ^ 1 } else { sig[i] }) }
            assert(!verify(public, msg, changed.into_string()), f"bit flipped in byte {at}")
        }
    }
    return Ok(())
}

// Every case of Wycheproof, which only verifies. "valid" must verify
// and "invalid" must not. The "acceptable" cases are signatures under
// public keys of small order and of mixed order, on which the file
// takes no side; the rule set of the overview refuses every key of
// small order, and takes a key of mixed order exactly when the
// equation without the cofactor holds.
@test fn wycheproof_cases() {
    var valid = 0
    var invalid = 0
    var small_refused = 0
    var mixed_accepted = 0
    var mixed_refused = 0
    for line in wycheproof {
        let f = strings.split(line, " ")
        let what = f"case {f[0]} ({f[2]})"
        let got = verify(raw(f[3]), raw(f[4]), raw(f[5]))
        if f[1] == "valid" {
            assert(got, f"{what} does not verify")
            valid += 1
        } else if f[1] == "invalid" {
            assert(!got, f"{what} verifies")
            invalid += 1
        } else {
            assert(f[1] == "acceptable", what)
            if f[2] == "SmallOrderPublicKey" {
                assert(!got, f"{what} verifies")
                small_refused += 1
            } else {
                assert(f[2] == "MixedOrderPublicKey", what)
                if got { mixed_accepted += 1 } else { mixed_refused += 1 }
            }
        }
    }
    let counts = f"{valid} valid, {invalid} invalid, {small_refused} small, {mixed_accepted}+{mixed_refused} mixed"
    assert(counts == "117 valid, 64 invalid, 8 small, 21+0 mixed", counts)
}

// The twelve cases of ed25519-speccheck, with the verdict of the rule
// set of the overview on each. They are the verdicts of libsodium and
// of dalek's verify_strict in the table of that repository.
//
//  0  S = 0, small-order A and R              refused: A is of small order
//  1  small-order A, mixed-order R            refused: A is of small order
//  2  mixed-order A, small-order R            refused: R is of small order
//  3  mixed-order A and R, both equations     accepted
//  4  holds with the cofactor only            refused: no cofactor here
//  5  the same, with R of full order          refused
//  6  S above L                               refused: S is not canonical
//  7  S far above L                           refused: S is not canonical
//  8  non-canonical R, reduced for the hash   refused: R is not canonical
//  9  non-canonical R, hashed as given        refused: R is not canonical
// 10  non-canonical A, reduced for the hash   refused: A is not canonical
// 11  non-canonical A, hashed as given        refused: A is not canonical
@test fn speccheck_verdicts() {
    var got = strbuf()
    for line in speccheck {
        let f = strings.split(line, " ")
        got.push_byte(if verify(raw(f[1]), raw(f[0]), raw(f[2])) { 'V' } else { 'X' })
    }
    let verdicts = got.into_string()
    assert(verdicts == "XXXVXXXXXXXX", verdicts)
}

@test fn generated_keys_sign() -> Result[(), Error] {
    let (seed, public) = generate()
    let (other, other_public) = generate()
    assert(seed.len() == 32 && public.len() == 32 && seed != other, "two fresh keys")
    assert(public_key(seed)? == public, "the public key of a generated seed")
    let sig = sign(seed, "attack at dawn")?
    assert(sig.len() == 64 && sign(seed, "attack at dawn")? == sig, "deterministic")
    assert(verify(public, "attack at dawn", sig), "a fresh signature")
    assert(!verify(public, "attack at dusk", sig) && !verify(other_public, "attack at dawn", sig), "another message, another key")
    assert(!verify(public, "attack at dawn", sig[0..63]) && !verify(public[0..31], "attack at dawn", sig), "truncated")
    assert(!verify("", "", "") && !verify(public, "attack at dawn", sig + "\x00"), "wrong sizes")
    return Ok(())
}

@test fn key_forms() -> Result[(), Error] {
    let f = strings.split(rfc_vectors[0], " ")
    let s = raw(f[2])
    let public = raw(f[3])
    let long = private_key(s)?
    assert(long == s + public && long.len() == private_key_size, "seed followed by public key")
    assert(seed(long)? == s && seed(s)? == s, "the seed of either form")
    assert(public_key(long)? == public, "the public key of the long form")
    // A long key whose halves do not belong together is refused, not used.
    let (_, stranger) = generate()
    for call in [0, 1, 2] {
        let r = match call {
            0 => sign(s + stranger, "m")
            1 => public_key(s + stranger)
            _ => seed(s + stranger)
        }
        match r {
            Ok(_)  => panic("a mismatched private key was used")
            Err(e) => assert(kind(e) == "mismatch", kind(e))
        }
    }
    for n in [size(0), 31, 33, 63, 65] {
        match sign(strings.repeat("k", n), "m") {
            Ok(_)  => panic(f"a private key of {n} bytes")
            Err(e) => assert(kind(e) == f"length {n}", kind(e))
        }
    }
    match private_key(long) {
        Ok(_)  => panic("a long key as a seed")
        Err(e) => assert(kind(e) == "length 64", kind(e))
    }
    return Ok(())
}

@test fn contexts() -> Result[(), Error] {
    let (seed, public) = generate()
    let long = strings.repeat("c", 255)
    let sig = sign_ctx(seed, "m", long)?
    assert(verify_ctx(public, "m", sig, long) && !verify_ctx(public, "m", sig, long[0..254]), "a context of 255 bytes")
    for bad in ["", long + "c"] {
        match sign_ctx(seed, "m", bad) {
            Ok(_)  => panic(f"a context of {bad.len()} bytes")
            Err(e) => assert(kind(e) == f"context {bad.len()}", kind(e))
        }
        assert(!verify_ctx(public, "m", sig, bad), "a context out of range verifies")
    }
    let ph = sign_ph(seed, "m", "")?
    assert(verify_ph(public, "m", ph, "") && !verify_ph(public, "m", ph, "c") && !verify(public, "m", ph), "an empty context")
    match sign_ph(seed, "m", long + "c") {
        Ok(_)  => panic("a context of 256 bytes")
        Err(e) => assert(kind(e) == "context 256", kind(e))
    }
    return Ok(())
}

// The first key of RFC 8032 as RFC 8410 encodes it; the bytes are
// checked against openssl and Python by the compiler's tests.
@test fn der_and_pem_round_trip() -> Result[(), Error] {
    let f = strings.split(rfc_vectors[0], " ")
    let s = raw(f[2])
    let public = raw(f[3])
    let der = private_der(s)?
    assert(hex.encode(der) == "302e020100300506032b657004220420" + f[2], hex.encode(der))
    assert(private_der(s + public)? == der, "the long form writes the same")
    assert(private_from_der(der)? == s, "the seed back from DER")
    let spki = public_der(public)?
    assert(hex.encode(spki) == "302a300506032b6570032100" + f[3], hex.encode(spki))
    assert(public_from_der(spki)? == public, "the public key back from DER")
    assert(private_from_pem(private_pem(s)?)? == s, "the seed back from PEM")
    assert(public_from_pem(public_pem(public)?)? == public, "the public key back from PEM")
    let x = raw("302e020100300506032b656e04220420" + f[2])
    for bad in [x, der[0..47].copy(), der + "\x00", spki, ""] {
        match private_from_der(bad) {
            Ok(_)  => panic(f"{hex.encode(bad)} read as a seed")
            Err(e) => assert(kind(e) == "encoding", kind(e))
        }
    }
    match public_from_pem(private_pem(s)?) {
        Ok(_)  => panic("a private key read as a public one")
        Err(e) => assert(kind(e) == "encoding", kind(e))
    }
    match private_from_pem("-----BEGIN PRIVATE KEY-----\n!!!\n-----END PRIVATE KEY-----\n") {
        Ok(_)  => panic("bad base64")
        Err(e) => assert(kind(e) == "pem: line 2: not a line of base64", kind(e))
    }
    return Ok(())
}

@bench fn sign_64_bytes(n: int) {
    let (seed, _) = generate()
    let s = signer(seed) or panic("a fresh seed")
    let msg = strings.repeat("m", 64)
    for _ in 0..n { discard s.sign(msg) }
}

@bench fn sign_from_seed(n: int) {
    let (seed, _) = generate()
    let msg = strings.repeat("m", 64)
    for _ in 0..n { discard sign(seed, msg) }
}

@bench fn verify_64_bytes(n: int) {
    let (seed, public) = generate()
    let msg = strings.repeat("m", 64)
    let sig = sign(seed, msg) or panic("a fresh seed")
    for _ in 0..n { discard verify(public, msg, sig) }
}

@bench fn key_generation(n: int) {
    for _ in 0..n { discard generate() }
}
