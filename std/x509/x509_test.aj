import "ecdsa"
import "ed25519"
import "hex"
import "os"
import "pkey"
import "rsa"
import "sha256"
import "strings"
import "time"

fn kind(e: Error) -> string {
    return match e {
        Encoding(what, _)     => f"encoding: {what}"
        Pem(err)              => err.message()
        Key(err)              => f"key: {err.message()}"
        Library(what, _)      => f"library: {what}"
        Input(what)           => f"input: {what}"
        Expired(_)            => "expired"
        NotYetValid(_)        => "not yet valid"
        UnknownIssuer(_)      => "unknown issuer"
        NameMismatch(_)       => "name mismatch"
        BadSignature(_)       => "bad signature"
        WrongUsage(_)         => "wrong usage"
        Verification(code, _) => f"verification {code}"
    }
}

fn outcome(r: Result[(), Error]) -> string {
    return match r {
        Ok(_)  => "ok"
        Err(e) => kind(e)
    }
}

fn join(xs: List[string]) -> string {
    return strings.join(xs, ",")
}

// A small authority: a root on Ed25519, an intermediate on P-384 and a
// server on P-256.
struct Authority {
    root: Certificate
    root_key: pkey.Key
    mid: Certificate
    mid_key: pkey.Key
    leaf: Certificate
    leaf_key: pkey.Key
}

fn authority() -> Result[Authority, Error] {
    let (seed, _) = ed25519.generate()
    let root_key = ed25519_key(seed)?
    var root_t = ca_template("Test Root", 3650)
    root_t.subject.insert(0, attribute("O", "Aljuna Test"))
    let root = self_signed(root_t, root_key)?
    let mid_key = ecdsa.generate(ecdsa.Curve.P384)?.pkey()
    var mid_t = ca_template("Test Intermediate", 365)
    mid_t.path_length = 0
    let mid = sign(mid_t, mid_key.public_key()?, root, root_key)?
    let leaf_key = ecdsa.generate(ecdsa.Curve.P256)?.pkey()
    var leaf_t = server_template("www.example.test", 30)
    leaf_t.dns_names.push("*.wild.example.test")
    leaf_t.ip_addresses.push("192.0.2.7")
    leaf_t.ip_addresses.push("2001:db8::1")
    let leaf = sign(leaf_t, leaf_key.public_key()?, mid, mid_key)?
    return Ok(Authority{ root: root, root_key: root_key, mid: mid, mid_key: mid_key, leaf: leaf, leaf_key: leaf_key })
}

fn options(a: Authority, name: string) -> VerifyOptions {
    var roots = pool()
    roots.add(a.root)
    var o = verify_options(roots, name)
    o.intermediates.push(parse(a.mid.der()) or panic("the intermediate"))
    return o
}

@test fn what_a_certificate_says() -> Result[(), Error] {
    let a = authority()?
    let c = parse(a.leaf.der())?
    assert(c.version == 3, f"version {c.version}")
    assert(c.subject == "CN=www.example.test" && c.issuer == "CN=Test Intermediate", f"{c.subject} from {c.issuer}")
    assert(a.root.subject == "CN=Test Root,O=Aljuna Test" && a.root.issuer == a.root.subject, a.root.subject)
    assert(a.root.subject_attributes.len() == 2 && a.root.subject_attributes[0].kind == "O" && a.root.subject_attributes[0].value == "Aljuna Test", "attributes in the certificate's order")
    assert(a.root.subject_attributes[1].kind == "CN" && a.root.issuer_attributes[1].value == "Test Root", "the common name")
    assert(c.serial.len() == 32 && c.serial == strings.to_lower(c.serial), f"a serial of 16 bytes: {c.serial}")
    assert(join(c.dns_names) == "www.example.test,*.wild.example.test", join(c.dns_names))
    assert(join(c.ip_addresses) == "192.0.2.7,2001:db8:0:0:0:0:0:1", join(c.ip_addresses))
    assert(c.has_basic_constraints && !c.is_ca && c.path_length == -1, "a leaf")
    assert(a.mid.is_ca && a.mid.path_length == 0 && a.root.is_ca && a.root.path_length == -1, "the authorities")
    assert(join(c.key_usage) == "digitalSignature,keyEncipherment" && join(c.ext_key_usage) == "serverAuth", join(c.key_usage))
    assert(join(a.root.key_usage) == "keyCertSign,cRLSign" && a.root.ext_key_usage.len() == 0, join(a.root.key_usage))
    assert(a.root.signature_algorithm == "ED25519" && a.mid.signature_algorithm == "ED25519", a.root.signature_algorithm)
    assert(c.signature_algorithm == "ecdsa-with-SHA384", c.signature_algorithm)
    // The validity: five minutes ago to thirty days on, to the second.
    let now = time.unix()
    assert(c.not_before.unix() <= now - 299 && c.not_before.unix() >= now - 400, c.not_before.format())
    let span = c.not_after.unix() - c.not_before.unix()
    assert(span == 30 * 86400 + 300, f"valid for {span} seconds")
    // Key identifiers chain, and the fingerprint is of the bytes.
    assert(c.authority_key_id == a.mid.subject_key_id && a.mid.authority_key_id == a.root.subject_key_id, "key identifiers")
    assert(c.subject_key_id.len() == 40 && a.root.authority_key_id == a.root.subject_key_id, "a root names itself")
    assert(c.fingerprint() == sha256.sum(c.der()) && c.fingerprint_hex() == hex.encode(c.fingerprint()), "the fingerprint")
    // The same again from DER and from PEM.
    let again = parse_pem(c.pem())?
    assert(again.der() == c.der() && again.subject == c.subject && again.serial == c.serial, "PEM and back")
    assert(strings.starts_with(c.pem(), "-----BEGIN CERTIFICATE-----\n"), "the label")
    let chain = parse_pem_all(c.pem() + "some text\n" + a.mid.pem() + a.root.pem())?
    assert(chain.len() == 3 && chain[2].subject == a.root.subject, "a chain in one file")
    return Ok(())
}

@test fn public_keys_by_algorithm() -> Result[(), Error] {
    let a = authority()?
    match a.root.public_key()? {
        Ed25519(key) => assert(key.len() == 32, "an Ed25519 key")
        _            => panic("the root's key is Ed25519")
    }
    match a.mid.public_key()? {
        Ecdsa(key) => assert(key.curve().name() == "P-384", key.curve().name())
        _          => panic("the intermediate's key is on P-384")
    }
    let r = rsa.generate(2048)?
    let cert = self_signed(template("rsa", 1), r.pkey())?
    assert(cert.signature_algorithm == "sha256WithRSAEncryption", cert.signature_algorithm)
    match cert.public_key()? {
        Rsa(key) => assert(key.der()? == r.public_key()?.der()? && key.der()? == cert.public_key_der(), "the RSA key of the certificate")
        _        => panic("an RSA key")
    }
    // The certificate's signature is one the key packages verify: the
    // root signed the intermediate with Ed25519 over its TBSCertificate.
    let der = a.mid.der()
    let outer = pkey.tlv(der, 0) or panic("a certificate")
    let tbs = pkey.tlv(der, outer.start) or panic("a TBSCertificate")
    let alg = pkey.tlv(der, tbs.end) or panic("an algorithm")
    let sig = pkey.tlv(der, alg.end) or panic("a signature")
    match a.root.public_key()? {
        Ed25519(key) => assert(ed25519.verify(key, der[outer.start..tbs.end], der[sig.start + 1..sig.end]), "the root's signature, by ed25519")
        _            => panic("the root's key is Ed25519")
    }
    return Ok(())
}

@test fn a_chain_verifies() -> Result[(), Error] {
    let a = authority()?
    for name in [
        "www.example.test",
        "WWW.Example.Test",
        "a.wild.example.test",
        "192.0.2.7",
        "2001:db8::1",
        "2001:DB8:0:0:0:0:0:1",
        "",
    ] {
        assert(outcome(a.leaf.verify(options(a, name))) == "ok", f"{name}: {outcome(a.leaf.verify(options(a, name)))}")
    }
    assert(a.leaf.matches("www.example.test") && a.leaf.matches("x.wild.example.test"), "matches")
    assert(!a.leaf.matches("example.test") && !a.leaf.matches("a.b.wild.example.test") && !a.leaf.matches("wild.example.test"), "a wildcard is one label")
    // The authorities verify too, as what they are.
    var o = options(a, "")
    o.usage = Usage.Any
    assert(outcome(a.mid.verify(o)) == "ok" && outcome(a.root.verify(o)) == "ok", "the authorities")
    // A certificate of the pool ends the chain, root or not.
    var pinned = pool()
    pinned.add(a.mid)
    assert(outcome(a.leaf.verify(verify_options(pinned, "www.example.test"))) == "ok", "the intermediate as the anchor")
    var leaf_only = pool()
    assert(leaf_only.add_pem(a.leaf.pem())? == 1, "one certificate added")
    assert(outcome(a.leaf.verify(verify_options(leaf_only, "www.example.test"))) == "ok", "the certificate itself, pinned")
    return Ok(())
}

@test fn each_failure_is_its_own_error() -> Result[(), Error] {
    let a = authority()?
    // The name.
    for name in [
        "example.test",
        "other.example.test",
        "a.b.wild.example.test",
        "192.0.2.8",
        "2001:db8::2",
    ] {
        assert(outcome(a.leaf.verify(options(a, name))) == "name mismatch", f"{name}: {outcome(a.leaf.verify(options(a, name)))}")
    }
    // The time: a year before and ten years after.
    var early = options(a, "www.example.test")
    early.at = time.unix() - 365 * 86400
    assert(outcome(a.leaf.verify(early)) == "not yet valid", outcome(a.leaf.verify(early)))
    var late = options(a, "www.example.test")
    late.at = time.unix() + 31 * 86400
    assert(outcome(a.leaf.verify(late)) == "expired", outcome(a.leaf.verify(late)))
    // The issuer: no intermediate, another root, no root at all.
    var roots = pool()
    roots.add(a.root)
    assert(outcome(a.leaf.verify(verify_options(roots, "www.example.test"))) == "unknown issuer", "without the intermediate")
    let b = authority()?
    var other = options(b, "www.example.test")
    other.intermediates.push(parse(a.mid.der())?)
    assert(outcome(a.leaf.verify(other)) == "unknown issuer", outcome(a.leaf.verify(other)))
    assert(outcome(a.leaf.verify(verify_options(pool(), "www.example.test"))) == "unknown issuer", "an empty pool")
    assert(outcome(a.root.verify(verify_options(pool(), ""))) == "unknown issuer", "a self-signed certificate nobody trusts")
    // The usage: a server's certificate is not a client's, and the
    // intermediate may not have an authority below it.
    var client = options(a, "")
    client.usage = Usage.ClientAuth
    assert(outcome(a.leaf.verify(client)) == "wrong usage", outcome(a.leaf.verify(client)))
    let sub_key = ecdsa.generate(ecdsa.Curve.P256)?.pkey()
    let sub = sign(ca_template("Too Deep", 30), sub_key.public_key()?, a.mid, a.mid_key)?
    let deep = sign(server_template("deep.example.test", 30), a.leaf_key.public_key()?, sub, sub_key)?
    var long = options(a, "deep.example.test")
    long.intermediates.push(parse(sub.der())?)
    assert(outcome(deep.verify(long)) == "wrong usage", outcome(deep.verify(long)))
    // The signature: one bit of it flipped.
    let der = a.leaf.der()
    var forged = strbuf()
    forged.push(der[0..der.len() - 1])
    forged.push_byte(der[der.len() - 1] ^ 1)
    let bad = parse(forged.into_string())?
    assert(outcome(bad.verify(options(a, "www.example.test"))) == "bad signature", outcome(bad.verify(options(a, "www.example.test"))))
    // And the messages carry the library's words.
    match a.leaf.verify(late) {
        Ok(_)  => panic("expired")
        Err(e) => assert(e.message() == "x509: expired: certificate has expired", e.message())
    }
    return Ok(())
}

@test fn requests() -> Result[(), Error] {
    let a = authority()?
    let key = rsa.generate(2048)?
    var t = server_template("csr.example.test", 0)
    t.subject.insert(0, attribute("O", "Requester"))
    t.email_addresses.push("admin@example.test")
    t.uris.push("https://example.test/id")
    t.ip_addresses.push("::1")
    let req = request(t, key.pkey())?
    assert(req.subject == "CN=csr.example.test,O=Requester", req.subject)
    assert(join(req.dns_names) == "csr.example.test" && join(req.email_addresses) == "admin@example.test", "the names asked for")
    assert(join(req.uris) == "https://example.test/id" && join(req.ip_addresses) == "0:0:0:0:0:0:0:1", join(req.ip_addresses))
    assert(req.public_key_der() == key.public_key()?.der()?, "the key of the request")
    let again = parse_request_pem(req.pem())?
    assert(again.der() == req.der() && strings.starts_with(req.pem(), "-----BEGIN CERTIFICATE REQUEST-----\n"), "PEM and back")
    // The authority signs it: the names are the request's, the rest
    // the signer's.
    var grant = template("ignored", 7)
    grant.ext_key_usage.push("clientAuth")
    grant.serial = "\x01\x02\x03"
    let cert = sign_request(again, grant, a.mid, a.mid_key)?
    assert(cert.subject == req.subject && join(cert.dns_names) == "csr.example.test" && join(cert.uris) == "https://example.test/id", cert.subject)
    assert(cert.serial == "010203" && join(cert.ext_key_usage) == "clientAuth" && cert.public_key_der() == req.public_key_der(), cert.serial)
    var o = options(a, "")
    o.usage = Usage.ClientAuth
    assert(outcome(cert.verify(o)) == "ok", outcome(cert.verify(o)))
    // A request whose signature does not hold is refused when read.
    let der = req.der()
    var forged = strbuf()
    forged.push(der[0..der.len() - 1])
    forged.push_byte(der[der.len() - 1] ^ 1)
    match parse_request(forged.into_string()) {
        Ok(_)  => panic("a forged request was read")
        Err(e) => assert(kind(e) == "bad signature", kind(e))
    }
    match parse_request(a.leaf.der()) {
        Ok(_)  => panic("a certificate read as a request")
        Err(e) => assert(kind(e) == "encoding: a certificate request", kind(e))
    }
    return Ok(())
}

@test fn refusals() -> Result[(), Error] {
    let a = authority()?
    for bad in [
        "",
        "junk",
        a.leaf.der()[0..100].copy(),
        a.leaf.der() + "\x00",
        "\x30\x03\x02\x01\x00",
    ] {
        match parse(bad) {
            Ok(_)  => panic("a malformed certificate was read")
            Err(e) => assert(kind(e) == "encoding: a certificate", kind(e))
        }
    }
    match parse("\x30\x03\x02\x01\x00") {
        Ok(_)  => panic("three bytes")
        Err(e) => assert(strings.starts_with(e.message(), "x509: not a certificate: error:"), e.message())
    }
    match parse_pem("no certificate here") {
        Ok(_)  => panic("no PEM")
        Err(e) => assert(e.message() == "x509: pem: no BEGIN line", e.message())
    }
    match parse_pem(rsa.generate(2048)?.public_key()?.pem()?) {
        Ok(_)  => panic("a key read as a certificate")
        Err(e) => assert(e.message() == "x509: not a PEM certificate: no CERTIFICATE block", e.message())
    }
    // What cannot go into a certificate.
    var t = server_template("x.example.test", 1)
    t.key_usage.push("worldDomination")
    assert(outcome_of(self_signed(t, a.leaf_key)) == "input: worldDomination is not a key usage", outcome_of(self_signed(t, a.leaf_key)))
    t = server_template("x.example.test", 1)
    t.ext_key_usage.push("everything")
    assert(outcome_of(self_signed(t, a.leaf_key)) == "input: everything is not an extended key usage", "an extended key usage")
    t = server_template("x.example.test", 1)
    t.dns_names.push("two names")
    assert(outcome_of(self_signed(t, a.leaf_key)) == "input: two names cannot be a DNS name in a certificate", "a DNS name with a space")
    t = server_template("x.example.test", 1)
    t.ip_addresses.push("300.1.1.1")
    assert(outcome_of(self_signed(t, a.leaf_key)) == "input: 300.1.1.1 is not an IP address", "an address")
    t = server_template("x.example.test", 1)
    t.subject.push(attribute("NOSUCHTHING", "x"))
    assert(strings.starts_with(outcome_of(self_signed(t, a.leaf_key)), "input: the attribute NOSUCHTHING cannot go into a name"), "an attribute")
    t = server_template("x.example.test", 1)
    t.not_after = time.from_unix(t.not_before.unix() - 1)
    assert(outcome_of(self_signed(t, a.leaf_key)) == "input: a validity that ends before it starts", "the validity")
    t = server_template("x.example.test", 1)
    t.serial = strings.repeat("\x01", 21)
    assert(outcome_of(self_signed(t, a.leaf_key)) == "input: a serial number of more than 20 bytes", "the serial")
    // An issuer must be an authority, and its key its own.
    t = server_template("x.example.test", 1)
    assert(outcome_of(sign(t, a.leaf_key, a.leaf, a.leaf_key)) == "input: the issuer's certificate is not a certificate authority", "a leaf as issuer")
    assert(outcome_of(sign(t, a.leaf_key, a.mid, a.leaf_key)) == "input: the key is not the key of the issuer's certificate", "another key")
    assert(outcome_of(sign(t, a.leaf_key, a.mid, a.mid_key.public_key()?)) == "input: signing takes a private key", "a public key")
    return Ok(())
}

fn outcome_of(r: Result[Certificate, Error]) -> string {
    return match r {
        Ok(_)  => "ok"
        Err(e) => kind(e)
    }
}

@test fn addresses() {
    let cases = [
        ("192.0.2.1", "c0000201"),
        ("0.0.0.0", "00000000"),
        ("255.255.255.255", "ffffffff"),
        ("::", "00000000000000000000000000000000"),
        ("::1", "00000000000000000000000000000001"),
        ("2001:db8::1", "20010db8000000000000000000000001"),
        ("2001:DB8:1:2:3:4:5:6", "20010db8000100020003000400050006"),
        ("fe80::", "fe800000000000000000000000000000"),
        ("1::8", "00010000000000000000000000000008"),
    ]
    for (text, want) in cases {
        match ip_bytes(text) {
            Some(b) => assert(hex.encode(b) == want, f"{text}: {hex.encode(b)}")
            None    => panic(f"{text} is an address")
        }
    }
    for bad in [
        "",
        "1.2.3",
        "1.2.3.4.5",
        "256.1.1.1",
        "01.2.3.4",
        "1.2.3.x",
        "1::2::3",
        "1:2:3:4:5:6:7",
        "1:2:3:4:5:6:7:8:9",
        "12345::",
        "g::1",
        "::1.2.3.4",
        "example.com",
    ] {
        match ip_bytes(bad) {
            Some(_) => panic(f"{bad} is not an address")
            None    => { }
        }
    }
}

// The roots this machine trusts, when it has the usual bundle: every
// one parses, and one of them verifies against the system's store.
@test fn system_roots_parse() -> Result[(), Error] {
    let text = match os.read_file("/etc/ssl/certs/ca-certificates.crt") {
        Ok(t)  => t
        Err(_) => {
            print("skipped: no /etc/ssl/certs/ca-certificates.crt")
            return Ok(())
        }
    }
    let roots = parse_pem_all(text)?
    assert(roots.len() > 10, f"{roots.len()} roots")
    var checked = 0
    for r in roots {
        assert(r.subject.len() > 0 && r.serial.len() > 0 && r.not_after.unix() > r.not_before.unix(), r.subject)
        assert(r.fingerprint().len() == 32 && r.public_key_der().len() > 32, r.subject)
        if r.subject == r.issuer && r.is_ca && checked < 5 {
            var o = verify_options(system_roots(), "")
            o.usage = Usage.Any
            // Roots that have expired stay in bundles for a while.
            let got = outcome(r.verify(o))
            assert(got == "ok" || got == "expired", f"{r.subject}: {got}")
            checked += 1
        }
    }
    assert(checked > 0, "no root was verified")
    return Ok(())
}
