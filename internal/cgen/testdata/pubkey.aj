// pubkey: the public-key packages of the standard library behind
// standard input, for the tests that check them against OpenSSL,
// through Python's cryptography module and the openssl command, and
// against the Wycheproof test vectors.
//
// Each line of input is one operation: a package, an operation and its
// arguments, separated by spaces. Bytes are in hex, with - for none; a
// hash is named as libcrypto names it, a curve is P-256, P-384 or
// P-521, a count is decimal, and a list is its items joined by commas.
// The operations are listed where they are run, below.
//
// Each line of output answers one: `ok` and the results, or `err` and
// what was wrong.
import "ecdh"
import "ecdsa"
import "ed25519"
import "hex"
import "os"
import "pem"
import "pkey"
import "rsa"
import "strings"
import "time"
import "x25519"
import "x509"

fn bytes(s: string) -> Result[string, string] {
    if s == "-" { return Ok("") }
    return match hex.decode(s) {
        Some(b) => Ok(b)
        None    => Err(f"a field is not hex: {s}")
    }
}

fn number(s: string) -> Result[int, string] {
    return match strings.parse_int(s) {
        Some(n) => Ok(n)
        None    => Err(f"a field is not a number: {s}")
    }
}

fn out(b: string) -> string {
    if b.len() == 0 { return "ok -" }
    return f"ok {hex.encode(b)}"
}

fn truth(b: bool) -> string {
    return if b { "ok true" } else { "ok false" }
}

fn x_answer(r: Result[string, x25519.Error]) -> string {
    return match r {
        Ok(b)  => out(b)
        Err(e) => f"err {e.message()}"
    }
}

fn ed_answer(r: Result[string, ed25519.Error]) -> string {
    return match r {
        Ok(b)  => out(b)
        Err(e) => f"err {e.message()}"
    }
}

fn answer(r: Result[string, pkey.Error]) -> string {
    return match r {
        Ok(b)  => out(b)
        Err(e) => f"err {e.message()}"
    }
}

fn verdict(r: Result[bool, pkey.Error]) -> string {
    return match r {
        Ok(b)  => truth(b)
        Err(e) => f"err {e.message()}"
    }
}

// A shared secret from keys in DER or PEM, as files carry them.
fn x_shared(pem: bool, private: string, public: string) -> Result[string, x25519.Error] {
    if pem { return x25519.shared(x25519.private_from_pem(private)?, x25519.public_from_pem(public)?) }
    return x25519.shared(x25519.private_from_der(private)?, x25519.public_from_der(public)?)
}

fn run_x25519(f: List[string]) -> Result[string, string] {
    let a = bytes(f[2])?
    return Ok(match f[1] {
        "shared-der"       => x_answer(x_shared(false, a, bytes(f[3])?))
        "shared-pem"       => x_answer(x_shared(true, a, bytes(f[3])?))
        "public"           => x_answer(x25519.public_key(a))
        "shared"           => x_answer(x25519.shared(a, bytes(f[3])?))
        "private-der"      => x_answer(x25519.private_der(a))
        "public-der"       => x_answer(x25519.public_der(a))
        "from-private-der" => x_answer(x25519.private_from_der(a))
        "from-public-der"  => x_answer(x25519.public_from_der(a))
        "from-private-pem" => x_answer(x25519.private_from_pem(a))
        "from-public-pem"  => x_answer(x25519.public_from_pem(a))
        "private-pem"      => x_answer(x25519.private_pem(a))
        "public-pem"       => x_answer(x25519.public_pem(a))
        _                  => return Err(f"x25519 has no {f[1]}")
    })
}

fn run_ed25519(f: List[string]) -> Result[string, string] {
    let a = bytes(f[2])?
    return Ok(match f[1] {
        "public"           => ed_answer(ed25519.public_key(a))
        "sign"             => ed_answer(ed25519.sign(a, bytes(f[3])?))
        "verify"           => truth(ed25519.verify(a, bytes(f[3])?, bytes(f[4])?))
        "sign-ctx"         => ed_answer(ed25519.sign_ctx(a, bytes(f[3])?, bytes(f[4])?))
        "verify-ctx"       => truth(ed25519.verify_ctx(a, bytes(f[3])?, bytes(f[4])?, bytes(f[5])?))
        "sign-ph"          => ed_answer(ed25519.sign_ph(a, bytes(f[3])?, bytes(f[4])?))
        "verify-ph"        => truth(ed25519.verify_ph(a, bytes(f[3])?, bytes(f[4])?, bytes(f[5])?))
        "private-der"      => ed_answer(ed25519.private_der(a))
        "public-der"       => ed_answer(ed25519.public_der(a))
        "from-private-der" => ed_answer(ed25519.private_from_der(a))
        "from-public-der"  => ed_answer(ed25519.public_from_der(a))
        "from-private-pem" => ed_answer(ed25519.private_from_pem(a))
        "from-public-pem"  => ed_answer(ed25519.public_from_pem(a))
        "private-pem"      => ed_answer(ed25519.private_pem(a))
        "public-pem"       => ed_answer(ed25519.public_pem(a))
        _                  => return Err(f"ed25519 has no {f[1]}")
    })
}

fn name(s: string) -> string {
    return if s == "-" { "" } else { s.copy() }
}

fn rsa_sign(f: List[string]) -> Result[string, pkey.Error] {
    if f[1] == "sign-pkcs1" { return rsa.private_from_der(bytes(f[3]) or "")?.sign_pkcs1(f[2], bytes(f[4]) or "") }
    let key = rsa.private_from_der(bytes(f[5]) or "")?
    let salt = number(f[4]) or -1
    if salt < 0 && f[3] == "-" { return key.sign_pss(f[2], bytes(f[6]) or "") }
    return key.sign_pss_with(f[2], bytes(f[6]) or "", salt, name(f[3]))
}

fn rsa_verify(f: List[string]) -> Result[bool, pkey.Error] {
    if f[1] == "verify-pkcs1" {
        return rsa.public_from_der(bytes(f[3]) or "")?.verify_pkcs1(f[2], bytes(f[4]) or "", bytes(f[5]) or "")
    }
    let key = rsa.public_from_der(bytes(f[5]) or "")?
    let salt = number(f[4]) or -1
    if salt < 0 && f[3] == "-" { return key.verify_pss(f[2], bytes(f[6]) or "", bytes(f[7]) or "") }
    return key.verify_pss_with(f[2], bytes(f[6]) or "", bytes(f[7]) or "", salt, name(f[3]))
}

fn rsa_other(f: List[string]) -> Result[string, pkey.Error] {
    let a = bytes(f[2]) or ""
    match f[1] {
        "generate"        => return rsa.generate(number(f[2]) or 0)?.der()
        "public"          => return rsa.private_from_der(a)?.public_key()?.der()
        "recode-private"  => return rsa.private_from_der(a)?.der()
        "recode-public"   => return rsa.public_from_der(a)?.der()
        "from-pkcs1"      => return rsa.public_from_pkcs1_der(a)?.der()
        "encrypted-der"   => return rsa.private_from_der(a)?.encrypted_der(bytes(f[3]) or "")
        "from-encrypted"  => return rsa.private_from_encrypted_der(a, bytes(f[3]) or "")?.der()
        "private-pem"     => return rsa.private_from_der(a)?.pem()
        "encrypted-pem"   => return rsa.private_from_der(a)?.encrypted_pem(bytes(f[3]) or "")
        "public-pem"      => return rsa.public_from_der(a)?.pem()
        "from-pem"        => return rsa.private_from_pem(a, bytes(f[3]) or "")?.der()
        "public-from-pem" => return rsa.public_from_pem(a)?.der()
        "modulus"         => return rsa.public_from_der(a)?.modulus()
        "exponent"        => return rsa.public_from_der(a)?.exponent()
        "from-components" => return rsa.public_from_components(a, bytes(f[3]) or "")?.der()
        "encrypt-oaep"    => return rsa.public_from_der(bytes(f[4]) or "")?.encrypt_oaep_with(f[2], name(f[3]), bytes(f[5]) or "", bytes(f[6]) or "")
        "decrypt-oaep"    => return rsa.private_from_der(bytes(f[4]) or "")?.decrypt_oaep_with(f[2], name(f[3]), bytes(f[5]) or "", bytes(f[6]) or "")
        _                 => return Err(pkey.Error.Input(what: f"rsa has no {f[1]}"))
    }
}

fn curve(s: string) -> ecdsa.Curve {
    return match s {
        "P-384" => ecdsa.Curve.P384
        "P-521" => ecdsa.Curve.P521
        _       => ecdsa.Curve.P256
    }
}

fn dh_curve(s: string) -> ecdh.Curve {
    return match s {
        "P-384" => ecdh.Curve.P384
        "P-521" => ecdh.Curve.P521
        _       => ecdh.Curve.P256
    }
}

fn opt(o: Option[string]) -> Result[string, pkey.Error] {
    return match o {
        Some(s) => Ok(s.copy())
        None    => Err(pkey.Error.Input(what: "not a signature"))
    }
}

fn ecdsa_verify(f: List[string]) -> Result[bool, pkey.Error] {
    let key = ecdsa.public_from_der(bytes(f[3]) or "")?
    if f[1] == "verify-raw" { return key.verify_raw(f[2], bytes(f[4]) or "", bytes(f[5]) or "") }
    return key.verify(f[2], bytes(f[4]) or "", bytes(f[5]) or "")
}

fn ecdsa_other(f: List[string]) -> Result[string, pkey.Error] {
    let a = bytes(f[2]) or ""
    match f[1] {
        "generate"        => return ecdsa.generate(curve(f[2]))?.der()
        "public"          => return ecdsa.private_from_der(a)?.public_key()?.der()
        "recode-private"  => return ecdsa.private_from_der(a)?.der()
        "recode-public"   => return ecdsa.public_from_der(a)?.der()
        "sign"            => return ecdsa.private_from_der(bytes(f[3]) or "")?.sign(f[2], bytes(f[4]) or "")
        "sign-raw"        => return ecdsa.private_from_der(bytes(f[3]) or "")?.sign_raw(f[2], bytes(f[4]) or "")
        "to-raw"          => return opt(ecdsa.signature_to_raw(curve(f[2]), bytes(f[3]) or ""))
        "to-der"          => return opt(ecdsa.signature_to_der(curve(f[2]), bytes(f[3]) or ""))
        "point"           => return ecdsa.public_from_der(a)?.point()
        "compressed"      => return ecdsa.public_from_der(a)?.point_compressed()
        "from-point"      => return ecdsa.public_from_point(curve(f[2]), bytes(f[3]) or "")?.der()
        "from-scalar"     => return ecdsa.private_from_scalar(curve(f[2]), bytes(f[3]) or "")?.der()
        "scalar"          => return ecdsa.private_from_der(a)?.scalar()
        "encrypted-pem"   => return ecdsa.private_from_der(a)?.encrypted_pem(bytes(f[3]) or "")
        "private-pem"     => return ecdsa.private_from_der(a)?.pem()
        "public-pem"      => return ecdsa.public_from_der(a)?.pem()
        "from-pem"        => return ecdsa.private_from_pem(a, bytes(f[3]) or "")?.der()
        "public-from-pem" => return ecdsa.public_from_pem(a)?.der()
        _                 => return Err(pkey.Error.Input(what: f"ecdsa has no {f[1]}"))
    }
}

fn ecdh_run(f: List[string]) -> Result[string, pkey.Error] {
    let a = bytes(f[2]) or ""
    match f[1] {
        "generate"    => return ecdh.generate(dh_curve(f[2]))?.der()
        "public"      => return ecdh.private_from_der(a)?.public_key()
        "shared"      => return ecdh.private_from_scalar(dh_curve(f[2]), bytes(f[3]) or "")?.shared(bytes(f[4]) or "")
        // The peer's key as a SubjectPublicKeyInfo, which must be on
        // the curve of the scalar.
        "shared-spki" => {
            let key = ecdh.private_from_scalar(dh_curve(f[2]), bytes(f[3]) or "")?
            let (on, point) = ecdh.point_from_der(bytes(f[4]) or "")?
            if on.name() != key.curve().name() { return Err(pkey.Error.WrongKey(want: key.curve().name(), got: on.name())) }
            return key.shared(point)
        }
        "shared-der"  => {
            let key = ecdh.private_from_der(a)?
            let (on, point) = ecdh.point_from_der(bytes(f[3]) or "")?
            if on.name() != key.curve().name() { return Err(pkey.Error.WrongKey(want: key.curve().name(), got: on.name())) }
            return key.shared(point)
        }
        "shared-pem"  => {
            let key = ecdh.private_from_pem(a, "")?
            let der = pem.find(bytes(f[3]) or "", "PUBLIC KEY")? or return Err(pkey.Error.Input(what: "no PUBLIC KEY block"))
            let (on, point) = ecdh.point_from_der(der)?
            if on.name() != key.curve().name() { return Err(pkey.Error.WrongKey(want: key.curve().name(), got: on.name())) }
            return key.shared(point)
        }
        _             => return Err(pkey.Error.Input(what: f"ecdh has no {f[1]}"))
    }
}

fn list(s: string) -> List[string] {
    var items = List[string]()
    if s == "-" { return items }
    for part in strings.split(s, ",") { items.push(bytes(part) or "") }
    return items
}

// What a certificate says, as one line of fields joined by |.
fn describe(c: x509.Certificate) -> string {
    let fields = [
        c.serial.copy(),
        c.subject.copy(),
        c.issuer.copy(),
        f"{c.not_before.unix()}",
        f"{c.not_after.unix()}",
        c.fingerprint_hex(),
        strings.join(c.dns_names, ","),
        strings.join(c.ip_addresses, ","),
        strings.join(c.email_addresses, ","),
        strings.join(c.uris, ","),
        if c.is_ca { "ca" } else { "leaf" },
        f"{c.path_length}",
        strings.join(c.key_usage, ","),
        strings.join(c.ext_key_usage, ","),
        c.signature_algorithm.copy(),
        hex.encode(c.public_key_der()),
        f"{c.version}",
    ]
    var sb = strbuf()
    for i in 0..fields.len() {
        if i > 0 { sb.push("|") }
        sb.push(fields[i])
    }
    return sb.into_string()
}

fn template_for(what: string, cn: string, days: int) -> x509.Template {
    return match what {
        "ca"     => x509.ca_template(cn, days)
        "server" => x509.server_template(cn, days)
        _        => x509.template(cn, days)
    }
}

fn x509_run(f: List[string]) -> Result[string, x509.Error] {
    let a = bytes(f[2]) or ""
    match f[1] {
        // x509 parse DER
        "parse"        => return Ok(f"ok {describe(x509.parse(a)?)}")
        // x509 parse-pem TEXT: every certificate, one description each, joined by ;
        "parse-pem"    => {
            var sb = strbuf()
            for c in x509.parse_pem_all(a)? {
                if sb.len() > 0 { sb.push(";") }
                sb.push(describe(c))
            }
            return Ok(f"ok {sb.into_string()}")
        }
        // x509 self-signed KIND NAME DAYS KEY
        "self-signed"  => {
            let key = pkey.private_from_der(bytes(f[5]) or "")?
            return Ok(out(x509.self_signed(template_for(f[2], bytes(f[3]) or "", number(f[4]) or 0), key)?.der()))
        }
        // x509 sign KIND NAME DAYS PUBLIC ISSUER ISSUER-KEY
        "sign"         => {
            let public = pkey.public_from_der(bytes(f[5]) or "")?
            let issuer = x509.parse(bytes(f[6]) or "")?
            let key = pkey.private_from_der(bytes(f[7]) or "")?
            return Ok(out(x509.sign(template_for(f[2], bytes(f[3]) or "", number(f[4]) or 0), public, issuer, key)?.der()))
        }
        // x509 request NAME KEY
        "request"      => {
            let key = pkey.private_from_der(bytes(f[3]) or "")?
            var t = x509.server_template(a, 0)
            t.email_addresses.push("ops@example.test")
            return Ok(out(x509.request(t, key)?.der()))
        }
        // x509 sign-request REQUEST KIND DAYS ISSUER ISSUER-KEY
        "sign-request" => {
            let req = x509.parse_request(a)?
            let issuer = x509.parse(bytes(f[5]) or "")?
            let key = pkey.private_from_der(bytes(f[6]) or "")?
            return Ok(out(x509.sign_request(req, template_for(f[3], "", number(f[4]) or 0), issuer, key)?.der()))
        }
        // x509 read-request DER: the subject and the names
        "read-request" => {
            let req = x509.parse_request(a)?
            let dns = strings.join(req.dns_names, ",")
            let emails = strings.join(req.email_addresses, ",")
            return Ok(f"ok {req.subject}|{dns}|{emails}|{hex.encode(req.public_key_der())}")
        }
        // x509 verify CERT ROOTS INTERMEDIATES NAME AT USAGE: ROOTS may be `system`
        "verify"       => {
            let cert = x509.parse(a)?
            var roots = if f[3] == "system" { x509.system_roots() } else { x509.pool() }
            if f[3] != "system" {
                for der in list(f[3]) { roots.add(x509.parse(der)?) }
            }
            var o = x509.verify_options(roots, bytes(f[5]) or "")
            for der in list(f[4]) { o.intermediates.push(x509.parse(der)?) }
            o.at = number(f[6]) or 0
            o.usage = match f[7] {
                "client" => x509.Usage.ClientAuth
                "any"    => x509.Usage.Any
                _        => x509.Usage.ServerAuth
            }
            cert.verify(o)?
            return Ok("ok")
        }
        _              => return Err(x509.Error.Input(what: f"x509 has no {f[1]}"))
    }
}

fn run(line: string) -> Result[string, string] {
    var f = strings.split(line, " ")
    if f.len() < 3 { return Err(f"not an operation: {line}") }
    // Missing arguments read as empty.
    while f.len() < 9 { f.push("-") }
    match f[0] {
        "x25519"  => return run_x25519(f)
        "ed25519" => return run_ed25519(f)
        "rsa"     => {
            if f[1] == "sign-pkcs1" || f[1] == "sign-pss" { return Ok(answer(rsa_sign(f))) }
            if f[1] == "verify-pkcs1" || f[1] == "verify-pss" { return Ok(verdict(rsa_verify(f))) }
            return Ok(answer(rsa_other(f)))
        }
        "ecdsa"   => {
            if f[1] == "verify" || f[1] == "verify-raw" { return Ok(verdict(ecdsa_verify(f))) }
            return Ok(answer(ecdsa_other(f)))
        }
        "ecdh"    => return Ok(answer(ecdh_run(f)))
        "x509"    => {
            return Ok(match x509_run(f) {
                Ok(a)  => a
                Err(e) => f"err {e.message()}"
            })
        }
        "now"     => return Ok(f"ok {time.unix()}")
        _         => return Err(f"no package {f[0]}")
    }
}

fn main() {
    let input = match os.stdin().read_all() {
        Ok(text) => text
        Err(e)   => {
            eprint(f"pubkey: {e.message()}")
            os.exit(1)
        }
    }
    var answers = strbuf()
    for line in strings.split(input, "\n") {
        if line == "" { continue }
        match run(line) {
            Ok(a)    => {
                answers.push(strings.replace(a, "\n", " "))
                answers.push("\n")
            }
            Err(why) => {
                eprint(f"pubkey: {why}")
                os.exit(1)
            }
        }
    }
    match os.stdout().write(answers.into_string()) {
        Ok(_)  => { }
        Err(e) => {
            eprint(f"pubkey: {e.message()}")
            os.exit(1)
        }
    }
}
