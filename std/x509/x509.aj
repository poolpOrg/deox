// X.509 certificates, through the system's libcrypto: reading one,
// verifying a chain, and making certificates and signing requests,
// enough for a private certificate authority.
//
//   let cert = x509.parse_pem(text)?
//   cert.verify(x509.verify_options(x509.system_roots(), "example.com"))?
//   let own = x509.self_signed(x509.server_template("localhost", 30), key.pkey())?
//
// Reading. `parse` takes DER and `parse_pem` the first CERTIFICATE
// block of a text (`parse_pem_all` every one, a chain or a bundle). A
// Certificate is plain data: names, as RFC 4514 strings ("CN=host,O=org",
// most specific first) and as lists of attributes in the order of the
// certificate; the serial number in hex; the validity as `time.Date`
// values in UTC; the names of the subjectAltName extension; key usage,
// extended key usage and the basic constraints; the name of the
// signature algorithm; and the public key, which `public_key` hands
// over as an `rsa`, `ecdsa` or `ed25519` key. `fingerprint` is the
// SHA-256 of the DER.
//
// Verifying. `verify` builds a chain from the certificate through the
// intermediates given to a root of the Pool and checks every signature
// and validity period on the way, the basic constraints and key usage
// of each issuer, the intended usage, and that the certificate is for
// the name asked. The roots are the system's store (`system_roots`)
// or certificates given explicitly (`pool` and `add`), and a
// certificate in the Pool is trusted whether it is self-signed or not.
// Each way to fail is its own error: `Expired`, `NotYetValid`,
// `UnknownIssuer`, `NameMismatch`, `BadSignature`, `WrongUsage`, and
// `Verification` with the library's code and text for the rest. A
// name is matched against the subjectAltName only, never the common
// name, and a wildcard covers one whole label. What is not checked:
// revocation. No CRL is read and no OCSP responder asked; a program
// that needs it must do it.
//
// Making. A Template says what goes into a certificate; `template`,
// `server_template` and `ca_template` fill one with sound defaults.
// `self_signed` signs it with its own key, `sign` with an issuer's
// certificate and key, and `request` makes a signing request (PKCS #10)
// that `sign_request` turns into a certificate after `parse_request`
// has checked its signature. Keys are `pkey.Key` values: `pkey()` of an
// `rsa` or `ecdsa` private key, or `ed25519_key(seed)`. The signature
// hash follows the key: SHA-256 for RSA and P-256, SHA-384 for P-384,
// SHA-512 for P-521, and none to choose for Ed25519. Serial numbers
// are 16 random bytes unless the template gives one.
//
// With `tls`: write `cert.pem()` and the key's PEM to files and name
// them in `tls.server_config`; `tls` takes paths, not values.
//
// The parsing, the path building and the signature checks are
// OpenSSL's, which is the point: this is the code attackers aim at,
// and it is not rewritten here. Written against OpenSSL 3.x; the few
// places where 1.1.1 or LibreSSL differ are marked where the C
// functions are declared. Errors carry the library's own reason.
import "ed25519"
import "ecdsa"
import "ffi"
import "hex"
import "pem"
import "pkey"
import "rand"
import "rsa"
import "sha1"
import "sha256"
import "strings"
import "time"

link "crypto"

// ---------------------------------------------------------------------------
// The C side. Types the library keeps opaque are empty here and only
// ever met through pointers.

@c struct X509 { }
@c struct X509_NAME { }
@c struct X509_NAME_ENTRY { }
@c struct X509_REQ { }
@c struct X509_EXTENSION { }
@c struct X509_PUBKEY { }
@c struct X509_STORE { }
@c struct X509_STORE_CTX { }
@c struct X509_VERIFY_PARAM { }
// ASN1_INTEGER, ASN1_TIME, ASN1_OCTET_STRING and the string types are
// all this one structure.
@c struct ASN1_STRING { }
@c struct ASN1_OBJECT { }
@c struct EVP_PKEY { }
@c struct EVP_MD { }
@c struct BIO { }

// struct tm as glibc, musl, the BSDs and macOS lay it out.
@c struct Tm {
    sec: ffi.c_int
    min: ffi.c_int
    hour: ffi.c_int
    mday: ffi.c_int
    mon: ffi.c_int
    year: ffi.c_int
    wday: ffi.c_int
    yday: ffi.c_int
    isdst: ffi.c_int
    gmtoff: ffi.c_long
    zone: *ffi.c_char
}

extern "c" fn ERR_clear_error()

extern "c" fn d2i_X509(out: *ffi.c_void, pp: *mut *ffi.c_void, len: ffi.c_long) -> *mut X509
extern "c" fn i2d_X509(cert: *mut X509, pp: *mut *ffi.c_void) -> ffi.c_int
extern "c" fn X509_new() -> *mut X509
extern "c" fn X509_free(cert: *mut X509)
extern "c" fn X509_get_version(cert: *mut X509) -> ffi.c_long
extern "c" fn X509_set_version(cert: *mut X509, version: ffi.c_long) -> ffi.c_int
extern "c" fn X509_get_subject_name(cert: *mut X509) -> *mut X509_NAME
extern "c" fn X509_get_issuer_name(cert: *mut X509) -> *mut X509_NAME
extern "c" fn X509_set_subject_name(cert: *mut X509, name: *mut X509_NAME) -> ffi.c_int
extern "c" fn X509_set_issuer_name(cert: *mut X509, name: *mut X509_NAME) -> ffi.c_int
extern "c" fn X509_get0_serialNumber(cert: *mut X509) -> *ASN1_STRING
extern "c" fn X509_get_serialNumber(cert: *mut X509) -> *mut ASN1_STRING
extern "c" fn X509_get0_notBefore(cert: *mut X509) -> *ASN1_STRING
extern "c" fn X509_get0_notAfter(cert: *mut X509) -> *ASN1_STRING
extern "c" fn X509_getm_notBefore(cert: *mut X509) -> *mut ASN1_STRING
extern "c" fn X509_getm_notAfter(cert: *mut X509) -> *mut ASN1_STRING
extern "c" fn X509_get_X509_PUBKEY(cert: *mut X509) -> *mut X509_PUBKEY
extern "c" fn i2d_X509_PUBKEY(key: *mut X509_PUBKEY, pp: *mut *ffi.c_void) -> ffi.c_int
extern "c" fn X509_set_pubkey(cert: *mut X509, key: *mut EVP_PKEY) -> ffi.c_int
extern "c" fn X509_get_signature_nid(cert: *mut X509) -> ffi.c_int
extern "c" fn X509_get_ext_d2i(cert: *mut X509, nid: ffi.c_int, crit: *ffi.c_void, idx: *ffi.c_void) -> *ffi.c_void
extern "c" fn X509_get_extension_flags(cert: *mut X509) -> u32
extern "c" fn X509_get_key_usage(cert: *mut X509) -> u32
extern "c" fn X509_get_extended_key_usage(cert: *mut X509) -> u32
extern "c" fn X509_get_pathlen(cert: *mut X509) -> ffi.c_long
extern "c" fn X509_get0_subject_key_id(cert: *mut X509) -> *ASN1_STRING
extern "c" fn X509_get0_authority_key_id(cert: *mut X509) -> *ASN1_STRING
extern "c" fn X509_add_ext(cert: *mut X509, ext: *mut X509_EXTENSION, loc: ffi.c_int) -> ffi.c_int
extern "c" fn X509_sign(cert: *mut X509, key: *mut EVP_PKEY, md: *EVP_MD) -> ffi.c_int

extern "c" fn X509_NAME_new() -> *mut X509_NAME
extern "c" fn X509_NAME_free(name: *mut X509_NAME)
extern "c" fn X509_NAME_add_entry_by_txt(name: *mut X509_NAME, field: *ffi.c_char, kind: ffi.c_int, bytes: *ffi.c_void, len: ffi.c_int, loc: ffi.c_int, set: ffi.c_int) -> ffi.c_int
extern "c" fn X509_NAME_print_ex(out: *mut BIO, name: *mut X509_NAME, indent: ffi.c_int, flags: ffi.c_ulong) -> ffi.c_int
extern "c" fn X509_NAME_entry_count(name: *mut X509_NAME) -> ffi.c_int
extern "c" fn X509_NAME_get_entry(name: *mut X509_NAME, loc: ffi.c_int) -> *X509_NAME_ENTRY
extern "c" fn X509_NAME_ENTRY_get_object(entry: *X509_NAME_ENTRY) -> *ASN1_OBJECT
extern "c" fn X509_NAME_ENTRY_get_data(entry: *X509_NAME_ENTRY) -> *ASN1_STRING
extern "c" fn OBJ_obj2nid(obj: *ASN1_OBJECT) -> ffi.c_int
extern "c" fn OBJ_nid2sn(nid: ffi.c_int) -> *ffi.c_char
extern "c" fn OBJ_nid2ln(nid: ffi.c_int) -> *ffi.c_char
extern "c" fn OBJ_obj2txt(buf: *mut ffi.c_char, len: ffi.c_int, obj: *ASN1_OBJECT, no_name: ffi.c_int) -> ffi.c_int

extern "c" fn ASN1_STRING_get0_data(s: *ASN1_STRING) -> *ffi.c_void
extern "c" fn ASN1_STRING_length(s: *ASN1_STRING) -> ffi.c_int
extern "c" fn ASN1_STRING_type(s: *ASN1_STRING) -> ffi.c_int
extern "c" fn ASN1_STRING_set(s: *mut ASN1_STRING, data: *ffi.c_void, len: ffi.c_int) -> ffi.c_int
extern "c" fn ASN1_STRING_to_UTF8(out: *mut *ffi.c_void, s: *ASN1_STRING) -> ffi.c_int
extern "c" fn ASN1_TIME_to_tm(t: *ASN1_STRING, tm: *mut Tm) -> ffi.c_int
extern "c" fn ASN1_TIME_set(t: *mut ASN1_STRING, at: ffi.c_long) -> *mut ASN1_STRING
extern "c" fn ASN1_OCTET_STRING_new() -> *mut ASN1_STRING
extern "c" fn ASN1_OCTET_STRING_free(s: *mut ASN1_STRING)
extern "c" fn ASN1_OCTET_STRING_set(s: *mut ASN1_STRING, data: *ffi.c_void, len: ffi.c_int) -> ffi.c_int
extern "c" fn X509_EXTENSION_create_by_NID(out: *ffi.c_void, nid: ffi.c_int, critical: ffi.c_int, data: *mut ASN1_STRING) -> *mut X509_EXTENSION
extern "c" fn X509_EXTENSION_free(ext: *mut X509_EXTENSION)
// OPENSSL_free. One argument in LibreSSL, which ignores the others.
extern "c" fn CRYPTO_free(p: *ffi.c_void, file: *ffi.c_char, line: ffi.c_int)

// sk_num, sk_value, sk_new_null, sk_push and sk_free in LibreSSL.
extern "c" fn OPENSSL_sk_num(stack: *ffi.c_void) -> ffi.c_int
extern "c" fn OPENSSL_sk_value(stack: *ffi.c_void, i: ffi.c_int) -> *ffi.c_void
extern "c" fn OPENSSL_sk_new_null() -> *ffi.c_void
extern "c" fn OPENSSL_sk_push(stack: *ffi.c_void, item: *ffi.c_void) -> ffi.c_int
extern "c" fn OPENSSL_sk_free(stack: *ffi.c_void)
extern "c" fn GENERAL_NAME_get0_value(name: *ffi.c_void, kind: *mut ffi.c_int) -> *ffi.c_void
extern "c" fn GENERAL_NAMES_free(names: *ffi.c_void)
extern "c" fn X509V3_get_d2i(exts: *ffi.c_void, nid: ffi.c_int, crit: *ffi.c_void, idx: *ffi.c_void) -> *ffi.c_void

extern "c" fn X509_REQ_new() -> *mut X509_REQ
extern "c" fn X509_REQ_free(req: *mut X509_REQ)
extern "c" fn d2i_X509_REQ(out: *ffi.c_void, pp: *mut *ffi.c_void, len: ffi.c_long) -> *mut X509_REQ
extern "c" fn i2d_X509_REQ(req: *mut X509_REQ, pp: *mut *ffi.c_void) -> ffi.c_int
extern "c" fn X509_REQ_set_version(req: *mut X509_REQ, version: ffi.c_long) -> ffi.c_int
extern "c" fn X509_REQ_set_subject_name(req: *mut X509_REQ, name: *mut X509_NAME) -> ffi.c_int
extern "c" fn X509_REQ_get_subject_name(req: *mut X509_REQ) -> *mut X509_NAME
extern "c" fn X509_REQ_set_pubkey(req: *mut X509_REQ, key: *mut EVP_PKEY) -> ffi.c_int
extern "c" fn X509_REQ_get_pubkey(req: *mut X509_REQ) -> *mut EVP_PKEY
extern "c" fn X509_REQ_add_extensions(req: *mut X509_REQ, exts: *ffi.c_void) -> ffi.c_int
extern "c" fn X509_REQ_get_extensions(req: *mut X509_REQ) -> *ffi.c_void
extern "c" fn X509_REQ_sign(req: *mut X509_REQ, key: *mut EVP_PKEY, md: *EVP_MD) -> ffi.c_int
extern "c" fn X509_REQ_verify(req: *mut X509_REQ, key: *mut EVP_PKEY) -> ffi.c_int

extern "c" fn X509_STORE_new() -> *mut X509_STORE
extern "c" fn X509_STORE_free(store: *mut X509_STORE)
extern "c" fn X509_STORE_set_default_paths(store: *mut X509_STORE) -> ffi.c_int
extern "c" fn X509_STORE_add_cert(store: *mut X509_STORE, cert: *mut X509) -> ffi.c_int
extern "c" fn X509_STORE_CTX_new() -> *mut X509_STORE_CTX
extern "c" fn X509_STORE_CTX_free(ctx: *mut X509_STORE_CTX)
extern "c" fn X509_STORE_CTX_init(ctx: *mut X509_STORE_CTX, store: *mut X509_STORE, cert: *mut X509, untrusted: *ffi.c_void) -> ffi.c_int
extern "c" fn X509_STORE_CTX_get0_param(ctx: *mut X509_STORE_CTX) -> *mut X509_VERIFY_PARAM
extern "c" fn X509_STORE_CTX_get_error(ctx: *mut X509_STORE_CTX) -> ffi.c_int
extern "c" fn X509_VERIFY_PARAM_set_time(param: *mut X509_VERIFY_PARAM, at: ffi.c_long)
extern "c" fn X509_VERIFY_PARAM_set_flags(param: *mut X509_VERIFY_PARAM, flags: ffi.c_ulong) -> ffi.c_int
extern "c" fn X509_VERIFY_PARAM_set_purpose(param: *mut X509_VERIFY_PARAM, purpose: ffi.c_int) -> ffi.c_int
extern "c" fn X509_VERIFY_PARAM_set1_host(param: *mut X509_VERIFY_PARAM, name: *ffi.c_char, len: ffi.c_size_t) -> ffi.c_int
extern "c" fn X509_VERIFY_PARAM_set_hostflags(param: *mut X509_VERIFY_PARAM, flags: ffi.c_uint)
extern "c" fn X509_VERIFY_PARAM_set1_ip(param: *mut X509_VERIFY_PARAM, ip: *ffi.c_void, len: ffi.c_size_t) -> ffi.c_int
extern "c" fn X509_verify_cert(ctx: *mut X509_STORE_CTX) -> ffi.c_int
extern "c" fn X509_verify_cert_error_string(code: ffi.c_long) -> *ffi.c_char

extern "c" fn EVP_PKEY_free(key: *mut EVP_PKEY)
extern "c" fn EVP_get_digestbyname(name: *ffi.c_char) -> *EVP_MD
extern "c" fn BIO_s_mem() -> *ffi.c_void
extern "c" fn BIO_new(method: *ffi.c_void) -> *mut BIO
extern "c" fn BIO_free(bio: *mut BIO) -> ffi.c_int
extern "c" fn BIO_read(bio: *mut BIO, buf: *ffi.c_void, n: ffi.c_int) -> ffi.c_int
extern "c" fn malloc(n: size) -> *ffi.c_void
extern "c" fn free(p: *ffi.c_void)

// XN_FLAG_RFC2253: a name as "CN=host,O=org", most specific first.
let xn_flag_rfc2253 = 0x1110317
let mbstring_utf8 = 0x1000
let nid_subject_key_identifier = 82
let nid_key_usage = 83
let nid_subject_alt_name = 85
let nid_basic_constraints = 87
let nid_authority_key_identifier = 90
let nid_ext_key_usage = 126
let gen_email = 1
let gen_dns = 2
let gen_uri = 6
let gen_ipadd = 7
let exflag_bcons: u32 = 0x1
let exflag_kusage: u32 = 0x2
let exflag_xkusage: u32 = 0x4
let exflag_ca: u32 = 0x10
let v_asn1_neg_integer = 0x102
let x509_check_flag_no_partial_wildcards = 4
// A certificate of the pool ends a chain whether it is a root or not.
let x509_v_flag_partial_chain = 0x80000
let x509_purpose_ssl_client = 1
let x509_purpose_ssl_server = 2

// ---------------------------------------------------------------------------
// Errors

/// Why a certificate could not be read, verified or made.
pub enum Error {
    /// The bytes are not a certificate or a request; `detail` is the
    /// library's reason, such as "error:068000A8:asn1 encoding
    /// routines::wrong tag".
    Encoding(what: string, detail: string)
    /// The text is not PEM, or holds no block of the kind wanted.
    Pem(err: pem.Error)
    /// A key could not be used; the error is that of the key packages.
    Key(err: pkey.Error)
    /// The library refused; `what` says what was being done and
    /// `detail` is its error queue.
    Library(what: string, detail: string)
    /// Something asked for cannot go into a certificate; `what` says
    /// what: a name that is not one, a usage nobody knows.
    Input(what: string)
    /// A certificate of the chain is past its notAfter at the time
    /// asked.
    Expired(reason: string)
    /// A certificate of the chain is before its notBefore at the time
    /// asked.
    NotYetValid(reason: string)
    /// No chain leads to a certificate of the pool: the issuer is not
    /// among the roots or the intermediates, or the certificate is
    /// self-signed and not trusted.
    UnknownIssuer(reason: string)
    /// The certificate is not for the name or address asked.
    NameMismatch(reason: string)
    /// A signature in the chain does not verify under its issuer's
    /// key, or a request's does not under its own.
    BadSignature(reason: string)
    /// A certificate may not be used this way: an issuer that is not
    /// a CA or may not sign certificates, a chain longer than a path
    /// length allows, a certificate not meant for the usage asked.
    WrongUsage(reason: string)
    /// Any other failure of the verification, with the library's code
    /// (X509_V_ERR_*) and text.
    Verification(code: int, reason: string)
}

/// The error as one line starting with "x509: ".
pub fn (e: Error) message() -> string {
    return match e {
        Encoding(what, detail)     => if detail.len() == 0 { f"x509: not {what}" } else { f"x509: not {what}: {detail}" }
        Pem(err)                   => f"x509: {err.message()}"
        Key(err)                   => f"x509: {err.message()}"
        Library(what, detail)      => if detail.len() == 0 { f"x509: {what}" } else { f"x509: {what}: {detail}" }
        Input(what)                => f"x509: {what}"
        Expired(reason)            => f"x509: expired: {reason}"
        NotYetValid(reason)        => f"x509: not yet valid: {reason}"
        UnknownIssuer(reason)      => f"x509: unknown issuer: {reason}"
        NameMismatch(reason)       => f"x509: name mismatch: {reason}"
        BadSignature(reason)       => f"x509: bad signature: {reason}"
        WrongUsage(reason)         => f"x509: wrong usage: {reason}"
        Verification(code, reason) => f"x509: verification failed ({code}): {reason}"
    }
}

fn library(what: string) -> Error {
    return Error.Library(what: what.copy(), detail: pkey.drain_errors())
}

// ---------------------------------------------------------------------------
// Owned handles: each frees what it holds, once, when dropped.

struct Cert {
    raw: *mut X509
}

fn (c: own Cert) drop() {
    unsafe {
        if c.raw != nil { X509_free(c.raw) }
    }
}

struct Req {
    raw: *mut X509_REQ
}

fn (r: own Req) drop() {
    unsafe {
        if r.raw != nil { X509_REQ_free(r.raw) }
    }
}

struct NameHandle {
    raw: *mut X509_NAME
}

fn (n: own NameHandle) drop() {
    unsafe {
        if n.raw != nil { X509_NAME_free(n.raw) }
    }
}

struct AltNames {
    raw: *ffi.c_void
}

fn (n: own AltNames) drop() {
    unsafe {
        if n.raw != nil { GENERAL_NAMES_free(n.raw) }
    }
}

// A stack of pointers that belong to someone else.
struct Stack {
    raw: *ffi.c_void
}

fn (s: own Stack) drop() {
    unsafe {
        if s.raw != nil { OPENSSL_sk_free(s.raw) }
    }
}

// The extensions of a request, which X509_REQ_get_extensions hands
// over with their stack.
struct Extensions {
    raw: *ffi.c_void
}

fn (e: own Extensions) drop() {
    unsafe {
        if e.raw == nil { return }
        let n = int(OPENSSL_sk_num(e.raw))
        for i in 0..n { X509_EXTENSION_free(ffi.as_ptr[X509_EXTENSION](OPENSSL_sk_value(e.raw, ffi.c_int(i)))) }
        OPENSSL_sk_free(e.raw)
    }
}

struct Ext {
    raw: *mut X509_EXTENSION
}

fn (e: own Ext) drop() {
    unsafe {
        if e.raw != nil { X509_EXTENSION_free(e.raw) }
    }
}

struct Octets {
    raw: *mut ASN1_STRING
}

fn (o: own Octets) drop() {
    unsafe {
        if o.raw != nil { ASN1_OCTET_STRING_free(o.raw) }
    }
}

struct Store {
    raw: *mut X509_STORE
}

fn (s: own Store) drop() {
    unsafe {
        if s.raw != nil { X509_STORE_free(s.raw) }
    }
}

struct StoreCtx {
    raw: *mut X509_STORE_CTX
}

fn (s: own StoreCtx) drop() {
    unsafe {
        if s.raw != nil { X509_STORE_CTX_free(s.raw) }
    }
}

struct PublicHandle {
    raw: *mut EVP_PKEY
}

fn (p: own PublicHandle) drop() {
    unsafe {
        if p.raw != nil { EVP_PKEY_free(p.raw) }
    }
}

struct MemBio {
    raw: *mut BIO
}

fn (b: own MemBio) drop() {
    unsafe {
        if b.raw != nil { discard BIO_free(b.raw) }
    }
}

fn (b: MemBio) take() -> string {
    var out = strbuf()
    unsafe {
        var buf = [256]u8{}
        loop {
            let n = BIO_read(b.raw, ffi.as_void[u8](&buf[0]), 256)
            if n <= ffi.c_int(0) { break }
            out.push(ffi.string_from(ffi.as_void[u8](&buf[0]), size(n)))
        }
        ERR_clear_error()
    }
    return out.into_string()
}

struct Buf {
    p: *ffi.c_void
}

fn (b: own Buf) drop() {
    unsafe { free(b.p) }
}

// Exactly one SEQUENCE and nothing after it.
fn one_sequence(der: string) -> bool {
    match pkey.tlv(der, 0) {
        Some(t) => return t.tag == 0x30 && t.end == der.len() && der.len() <= 0x7FFFFFFF
        None    => return false
    }
}

fn load(der: string) -> Result[Cert, Error] {
    if !one_sequence(der) { return Err(Error.Encoding(what: "a certificate", detail: "")) }
    unsafe {
        var p = ffi.string_data(der)
        let raw = d2i_X509(nil, &p, ffi.c_long(der.len()))
        if raw == nil { return Err(Error.Encoding(what: "a certificate", detail: pkey.drain_errors())) }
        ERR_clear_error()
        return Ok(Cert{ raw: raw })
    }
}

// ---------------------------------------------------------------------------
// Names

/// One attribute of a name: its type and its value.
pub struct Attribute {
    /// The type by its short name, "CN", "O", "OU", "C", "L", "ST",
    /// "emailAddress", "DC", or as a dotted object identifier when the
    /// library has no name for it.
    pub kind: string
    /// The value, as UTF-8.
    pub value: string
}

/// An attribute, for a Template: `x509.attribute("O", "Example Ltd")`.
pub fn attribute(kind: string, value: string) -> Attribute {
    return Attribute{ kind: kind.copy(), value: value.copy() }
}

fn asn1_bytes(s: *ASN1_STRING) -> string {
    unsafe {
        if s == nil { return "" }
        let n = ASN1_STRING_length(s)
        if n <= ffi.c_int(0) { return "" }
        return ffi.string_from(ASN1_STRING_get0_data(s), size(n))
    }
}

fn name_text(name: *mut X509_NAME) -> string {
    unsafe {
        let bio = MemBio{ raw: BIO_new(BIO_s_mem()) }
        if bio.raw == nil { return "" }
        if X509_NAME_print_ex(bio.raw, name, ffi.c_int(0), ffi.c_ulong(xn_flag_rfc2253)) < ffi.c_int(0) {
            ERR_clear_error()
            return ""
        }
        return bio.take()
    }
}

fn name_attributes(name: *mut X509_NAME) -> List[Attribute] {
    var out = List[Attribute]()
    unsafe {
        let n = int(X509_NAME_entry_count(name))
        for i in 0..n {
            let entry = X509_NAME_get_entry(name, ffi.c_int(i))
            if entry == nil { continue }
            let obj = X509_NAME_ENTRY_get_object(entry)
            let nid = OBJ_obj2nid(obj)
            var kind = ""
            if nid != ffi.c_int(0) {
                kind = ffi.from_cstring(OBJ_nid2sn(nid))
            } else {
                var buf = [128]ffi.c_char{}
                discard OBJ_obj2txt(&buf[0], ffi.c_int(128), obj, ffi.c_int(1))
                kind = ffi.from_cstring(&buf[0])
            }
            var utf8: *ffi.c_void = nil
            let len = ASN1_STRING_to_UTF8(&utf8, X509_NAME_ENTRY_get_data(entry))
            var value = ""
            if utf8 != nil {
                if len > ffi.c_int(0) { value = ffi.string_from(utf8, size(len)) }
                CRYPTO_free(utf8, ffi.to_cstring("x509").ptr(), ffi.c_int(0))
            }
            out.push(Attribute{ kind: kind, value: value })
        }
        ERR_clear_error()
    }
    return out
}

fn has_zero(s: string) -> bool {
    for i in 0..s.len() {
        if s[i] == 0 { return true }
    }
    return false
}

fn build_name(attributes: List[Attribute]) -> Result[NameHandle, Error] {
    unsafe {
        let name = NameHandle{ raw: X509_NAME_new() }
        if name.raw == nil { return Err(library("out of memory")) }
        for a in attributes {
            if a.kind.len() == 0 || has_zero(a.kind) || a.value.len() == 0 || a.value.len() > 0x7FFF {
                return Err(Error.Input(what: f"the attribute {a.kind} of a name is empty or too long"))
            }
            let field = ffi.to_cstring(a.kind)
            if X509_NAME_add_entry_by_txt(name.raw, field.ptr(), ffi.c_int(mbstring_utf8), ffi.string_data(a.value), ffi.c_int(a.value.len()), ffi.c_int(-1), ffi.c_int(0)) != ffi.c_int(1) {
                return Err(Error.Input(what: f"the attribute {a.kind} cannot go into a name: {pkey.drain_errors()}"))
            }
        }
        return Ok(name)
    }
}

// ---------------------------------------------------------------------------
// Addresses

fn ip_text(raw: string) -> string {
    if raw.len() == 4 { return f"{raw[0]}.{raw[1]}.{raw[2]}.{raw[3]}" }
    var sb = strbuf()
    var i: size = 0
    while i + 1 < raw.len() {
        if i > 0 { sb.push(":") }
        sb.push(f"{int(raw[i]) << 8 | int(raw[i + 1]):x}")
        i += 2
    }
    return sb.into_string()
}

fn ipv4_bytes(text: string) -> Option[string] {
    let parts = strings.split(text, ".")
    if parts.len() != 4 { return None }
    var sb = strbuf()
    for p in parts {
        if p.len() == 0 || p.len() > 3 || (p.len() > 1 && p[0] == '0') { return None }
        for i in 0..p.len() {
            if p[i] < '0' || p[i] > '9' { return None }
        }
        let v = strings.parse_int(p)?
        if v > 255 { return None }
        sb.push_byte(u8.truncate(v))
    }
    return Some(sb.into_string())
}

// The groups of one side of a "::", or of a whole address.
fn ipv6_groups(text: string) -> Option[List[int]] {
    var out = List[int]()
    if text.len() == 0 { return Some(out) }
    for g in strings.split(text, ":") {
        if g.len() == 0 || g.len() > 4 { return None }
        out.push(strings.parse_int_base(g, 16)?)
    }
    return Some(out)
}

/// The bytes of an IP address from its text: 4 for "192.0.2.1", 16
/// for "2001:db8::1". None when the text is not an address.
pub fn ip_bytes(text: string) -> Option[string] {
    if !strings.contains(text, ":") { return ipv4_bytes(text) }
    for i in 0..text.len() {
        let b = text[i]
        let hex_digit = (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
        if !hex_digit && b != ':' { return None }
    }
    var groups = List[int]()
    match strings.index(text, "::") {
        Some(at) => {
            let head = ipv6_groups(text[0..at])?
            let tail = ipv6_groups(text[at + 2..])?
            if head.len() + tail.len() > 7 { return None }
            for g in head { groups.push(g) }
            for _ in 0..8 - head.len() - tail.len() { groups.push(0) }
            for g in tail { groups.push(g) }
        }
        None     => groups = ipv6_groups(text)?
    }
    if groups.len() != 8 { return None }
    var sb = strbuf()
    for g in groups {
        sb.push_byte(u8.truncate(g >> 8))
        sb.push_byte(u8.truncate(g))
    }
    return Some(sb.into_string())
}

// ---------------------------------------------------------------------------
// Certificates

/// The public key of a certificate or a request.
pub enum PublicKey {
    /// An RSA key.
    Rsa(key: rsa.PublicKey)
    /// An EC key on P-256, P-384 or P-521.
    Ecdsa(key: ecdsa.PublicKey)
    /// An Ed25519 key: its 32 bytes, as `ed25519.verify` takes them.
    Ed25519(key: string)
}

/// What a certificate says.
pub struct Certificate {
    /// The version: 3 for anything current.
    pub version: int
    /// The serial number in lowercase hex, two digits a byte, as the
    /// certificate holds it; "-" in front of a negative one.
    pub serial: string
    /// The subject's name as RFC 4514 writes it: "CN=localhost,O=Test",
    /// most specific first.
    pub subject: string
    /// The issuer's name, in the same form.
    pub issuer: string
    /// The subject's attributes, in the order of the certificate: most
    /// general first.
    pub subject_attributes: List[Attribute]
    /// The issuer's attributes, in the order of the certificate.
    pub issuer_attributes: List[Attribute]
    /// The start of the validity, UTC.
    pub not_before: time.Date
    /// The end of the validity, UTC.
    pub not_after: time.Date
    /// The DNS names of the subjectAltName extension.
    pub dns_names: List[string]
    /// Its IP addresses: IPv4 dotted, IPv6 as eight groups of hex
    /// digits with none left out.
    pub ip_addresses: List[string]
    /// Its e-mail addresses.
    pub email_addresses: List[string]
    /// Its URIs.
    pub uris: List[string]
    /// Whether the certificate has a basicConstraints extension.
    pub has_basic_constraints: bool
    /// Whether it says the subject is a certificate authority.
    pub is_ca: bool
    /// How many intermediate authorities may follow this one, or -1
    /// when the certificate sets no limit.
    pub path_length: int
    /// The key usages the certificate allows, by the names of RFC
    /// 5280: "digitalSignature", "keyCertSign", "cRLSign" and so on.
    /// Empty when the certificate has no keyUsage extension, which
    /// allows all.
    pub key_usage: List[string]
    /// The extended key usages the library knows by name:
    /// "serverAuth", "clientAuth", "codeSigning", "emailProtection",
    /// "timeStamping", "OCSPSigning", "anyExtendedKeyUsage". Empty
    /// when the certificate has no such extension.
    pub ext_key_usage: List[string]
    /// The algorithm of the certificate's signature, by the library's
    /// name for it: "sha256WithRSAEncryption", "ecdsa-with-SHA256",
    /// "ED25519".
    pub signature_algorithm: string
    /// The subjectKeyIdentifier in lowercase hex, or "".
    pub subject_key_id: string
    /// The key identifier of the authorityKeyIdentifier in lowercase
    /// hex, or "".
    pub authority_key_id: string
    spki: string
    raw: string
}

fn date_of(t: *ASN1_STRING) -> time.Date {
    unsafe {
        var tm = Tm{
            sec: ffi.c_int(0),
            min: ffi.c_int(0),
            hour: ffi.c_int(0),
            mday: ffi.c_int(1),
            mon: ffi.c_int(0),
            year: ffi.c_int(70),
            wday: ffi.c_int(0),
            yday: ffi.c_int(0),
            isdst: ffi.c_int(0),
            gmtoff: ffi.c_long(0),
            zone: nil,
        }
        if t == nil || ASN1_TIME_to_tm(t, &tm) != ffi.c_int(1) { ERR_clear_error() }
        return time.datetime(int(tm.year) + 1900, int(tm.mon) + 1, int(tm.mday), int(tm.hour), int(tm.min), int(tm.sec))
    }
}

// The names of a decoded subjectAltName, sorted into their kinds.
fn alt_names(names: AltNames, dns: inout List[string], ips: inout List[string], emails: inout List[string], uris: inout List[string]) {
    unsafe {
        if names.raw == nil { return }
        let count = int(OPENSSL_sk_num(names.raw))
        for i in 0..count {
            var kind = ffi.c_int(0)
            let value = GENERAL_NAME_get0_value(OPENSSL_sk_value(names.raw, ffi.c_int(i)), &kind)
            if value == nil { continue }
            let k = int(kind)
            if k != gen_dns && k != gen_ipadd && k != gen_email && k != gen_uri { continue }
            let text = asn1_bytes(ffi.as_ptr[ASN1_STRING](value))
            if k == gen_dns {
                dns.push(text)
            } else if k == gen_ipadd {
                ips.push(ip_text(text))
            } else if k == gen_email {
                emails.push(text)
            } else {
                uris.push(text)
            }
        }
    }
}

let key_usage_names: [9]string = [
    "digitalSignature", "nonRepudiation", "keyEncipherment", "dataEncipherment", "keyAgreement", "keyCertSign",
    "cRLSign", "encipherOnly", "decipherOnly",
]

// The library's bit for each, in the order above: the first byte of
// the BIT STRING, then the top bit of the second.
let key_usage_bits: [9]u32 = [0x80, 0x40, 0x20, 0x10, 0x08, 0x04, 0x02, 0x01, 0x8000]

let ext_key_usage_names: [7]string = [
    "serverAuth", "clientAuth", "emailProtection", "codeSigning", "OCSPSigning", "timeStamping", "anyExtendedKeyUsage",
]
let ext_key_usage_bits: [7]u32 = [0x1, 0x2, 0x4, 0x8, 0x20, 0x40, 0x100]

/// The certificate of DER: exactly one certificate, with nothing
/// after it.
pub fn parse(der: string) -> Result[Certificate, Error] {
    let cert = load(der)?
    unsafe {
        let x = cert.raw
        let subject = X509_get_subject_name(x)
        let issuer = X509_get_issuer_name(x)
        let serial = X509_get0_serialNumber(x)
        var serial_text = hex.encode(asn1_bytes(serial))
        if serial_text.len() == 0 { serial_text = "00" }
        if serial != nil && int(ASN1_STRING_type(serial)) == v_asn1_neg_integer { serial_text = "-" + serial_text }
        var dns = List[string]()
        var ips = List[string]()
        var emails = List[string]()
        var uris = List[string]()
        alt_names(AltNames{ raw: X509_get_ext_d2i(x, ffi.c_int(nid_subject_alt_name), nil, nil) }, &dns, &ips, &emails, &uris)
        let flags = X509_get_extension_flags(x)
        var usage = List[string]()
        if flags & exflag_kusage != 0 {
            let bits = X509_get_key_usage(x)
            for i in 0..size(9) {
                if bits & key_usage_bits[i] != 0 { usage.push(key_usage_names[i].copy()) }
            }
        }
        var ext_usage = List[string]()
        if flags & exflag_xkusage != 0 {
            let bits = X509_get_extended_key_usage(x)
            for i in 0..size(7) {
                if bits & ext_key_usage_bits[i] != 0 { ext_usage.push(ext_key_usage_names[i].copy()) }
            }
        }
        let nid = X509_get_signature_nid(x)
        var algorithm = "unknown"
        if nid != ffi.c_int(0) {
            let ln = OBJ_nid2ln(nid)
            if ln != nil { algorithm = ffi.from_cstring(ln) }
        }
        // The key as the certificate encodes it, whatever its algorithm.
        let pubkey = X509_get_X509_PUBKEY(x)
        let n = i2d_X509_PUBKEY(pubkey, nil)
        if n <= ffi.c_int(0) { return Err(library("reading the public key")) }
        let b = Buf{ p: malloc(size(n)) }
        if b.p == nil { return Err(library("out of memory")) }
        var p = b.p
        if i2d_X509_PUBKEY(pubkey, &p) != n { return Err(library("reading the public key")) }
        let spki = ffi.string_from(b.p, size(n))
        let out = Certificate{
            version: int(X509_get_version(x)) + 1,
            serial: serial_text,
            subject: name_text(subject),
            issuer: name_text(issuer),
            subject_attributes: name_attributes(subject),
            issuer_attributes: name_attributes(issuer),
            not_before: date_of(X509_get0_notBefore(x)),
            not_after: date_of(X509_get0_notAfter(x)),
            dns_names: dns,
            ip_addresses: ips,
            email_addresses: emails,
            uris: uris,
            has_basic_constraints: flags & exflag_bcons != 0,
            is_ca: flags & exflag_ca != 0,
            path_length: int(X509_get_pathlen(x)),
            key_usage: usage,
            ext_key_usage: ext_usage,
            signature_algorithm: algorithm,
            subject_key_id: hex.encode(asn1_bytes(X509_get0_subject_key_id(x))),
            authority_key_id: hex.encode(asn1_bytes(X509_get0_authority_key_id(x))),
            spki: spki,
            raw: der.copy(),
        }
        ERR_clear_error()
        return Ok(out)
    }
}

/// Every certificate of a PEM text, in order: its CERTIFICATE blocks.
/// Blocks of other kinds, a key for instance, are passed over; a text
/// without a certificate is an error.
pub fn parse_pem_all(text: string) -> Result[List[Certificate], Error] {
    var out = List[Certificate]()
    for b in pem.decode_all(text)? {
        if b.label == "CERTIFICATE" { out.push(parse(b.data)?) }
    }
    if out.len() == 0 { return Err(Error.Encoding(what: "a PEM certificate", detail: "no CERTIFICATE block")) }
    return Ok(out)
}

/// The first certificate of a PEM text.
pub fn parse_pem(text: string) -> Result[Certificate, Error] {
    let der = pem.find(text, "CERTIFICATE")? or return Err(Error.Encoding(what: "a PEM certificate", detail: "no CERTIFICATE block"))
    return parse(der)
}

/// The certificate as DER, byte for byte as it was read or made.
pub fn (c: Certificate) der() -> string {
    return c.raw.copy()
}

/// The certificate as PEM: a CERTIFICATE block.
pub fn (c: Certificate) pem() -> string {
    return pem.encode("CERTIFICATE", c.raw) or panic("CERTIFICATE is a label")
}

/// The SHA-256 of the certificate's DER, as 32 bytes: what a pin or a
/// "fingerprint" names.
pub fn (c: Certificate) fingerprint() -> string {
    return sha256.sum(c.raw)
}

/// The fingerprint in lowercase hex.
pub fn (c: Certificate) fingerprint_hex() -> string {
    return sha256.hex_sum(c.raw)
}

/// The public key as DER: the SubjectPublicKeyInfo of the certificate.
pub fn (c: Certificate) public_key_der() -> string {
    return c.spki.copy()
}

fn typed_key(spki: string) -> Result[PublicKey, Error] {
    let parts = pkey.spki(spki) or return Err(Error.Encoding(what: "a SubjectPublicKeyInfo", detail: ""))
    match parts.kind() {
        Ed25519      => {
            if parts.key.len() != 32 { return Err(Error.Encoding(what: "an Ed25519 key", detail: "")) }
            return Ok(PublicKey.Ed25519(key: parts.key.copy()))
        }
        Rsa | RsaPss => return Ok(PublicKey.Rsa(key: rsa.public_from_der(spki)?))
        Ec           => return Ok(PublicKey.Ecdsa(key: ecdsa.public_from_der(spki)?))
        other        => return Err(Error.Key(err: pkey.Error.WrongKey(want: "an RSA, EC or Ed25519 key", got: other.name())))
    }
}

/// The public key, as a key of the package of its algorithm. A key of
/// another algorithm is the error `Key`; `public_key_der` still has
/// its bytes.
pub fn (c: Certificate) public_key() -> Result[PublicKey, Error] {
    return typed_key(c.spki)
}

/// Whether the certificate is for the DNS name, by its subjectAltName
/// alone: a wildcard stands for one whole label, the leftmost. The
/// comparison ignores case. `verify` does this, and the library's own
/// matching, when given a name; this is for a look without a chain.
pub fn (c: Certificate) matches(name: string) -> bool {
    let want = strings.to_lower(name)
    for n in c.dns_names {
        let have = strings.to_lower(n)
        if have == want { return true }
        if strings.starts_with(have, "*.") {
            match strings.index(want, ".") {
                Some(dot) => {
                    if dot > 0 && want[dot..] == have[1..] { return true }
                }
                None      => { }
            }
        }
    }
    return false
}

// ---------------------------------------------------------------------------
// Verification

/// A set of trusted certificates.
pub struct Pool {
    system: bool
    certs: List[string]
}

/// The roots the system trusts: the library's default store, which
/// SSL_CERT_FILE and SSL_CERT_DIR move, and on Windows the system's
/// own store of root certificates as well. More can be added to it.
pub fn system_roots() -> Pool {
    return Pool{ system: true, certs: List[string]() }
}

/// An empty Pool, for roots given explicitly.
pub fn pool() -> Pool {
    return Pool{ system: false, certs: List[string]() }
}

/// Adds a certificate to the trusted ones.
pub fn (p: inout Pool) add(cert: Certificate) {
    p.certs.push(cert.raw.copy())
}

/// Adds every certificate of a PEM text, and says how many there
/// were.
pub fn (p: inout Pool) add_pem(text: string) -> Result[size, Error] {
    let all = parse_pem_all(text)?
    for c in all { p.certs.push(c.raw.copy()) }
    return Ok(all.len())
}

/// What a certificate is to be used for.
pub enum Usage {
    /// A TLS server's certificate.
    ServerAuth
    /// A TLS client's certificate.
    ClientAuth
    /// No particular usage: the extended key usage is not looked at.
    Any
}

/// What to verify a certificate against.
pub struct VerifyOptions {
    /// The trusted certificates.
    pub roots: Pool
    /// Certificates that may stand between the one verified and a
    /// root: the rest of the chain a peer sent. They are not trusted.
    pub intermediates: List[Certificate]
    /// The DNS name or the IP address the certificate must be for, or
    /// "" to check none.
    pub name: string
    /// The time to verify at, in Unix seconds, or 0 for now.
    pub at: int
    /// The usage the certificate must allow.
    pub usage: Usage
}

/// Options that verify a server's certificate for a name, now, against
/// the roots. The fields may be changed afterwards.
pub fn verify_options(roots: own Pool, name: string) -> VerifyOptions {
    return VerifyOptions{ roots: roots, intermediates: List[Certificate](), name: name.copy(), at: 0, usage: Usage.ServerAuth }
}

fn verdict(code: int) -> Error {
    var reason = ""
    unsafe {
        let text = X509_verify_cert_error_string(ffi.c_long(code))
        if text != nil { reason = ffi.from_cstring(text) }
    }
    return match code {
        10                     => Error.Expired(reason: reason)
        9                      => Error.NotYetValid(reason: reason)
        2 | 18 | 19 | 20 | 21  => Error.UnknownIssuer(reason: reason)
        62 | 63 | 64           => Error.NameMismatch(reason: reason)
        7                      => Error.BadSignature(reason: reason)
        24 | 25 | 26 | 32 | 79 => Error.WrongUsage(reason: reason)
        _                      => Error.Verification(code: code, reason: reason)
    }
}

/// Verifies the certificate: a chain of valid signatures from it,
/// through the intermediates, to a certificate of the roots, every
/// certificate within its validity at the time asked, every issuer
/// allowed to issue, the usage allowed, and the name matched. Ok when
/// all of it holds; otherwise the error says which part did not.
/// Revocation is not checked.
pub fn (c: Certificate) verify(options: VerifyOptions) -> Result[(), Error] {
    if has_zero(options.name) { return Err(Error.Input(what: "a name with a zero byte")) }
    let leaf = load(c.raw)?
    unsafe {
        let store = Store{ raw: X509_STORE_new() }
        if store.raw == nil { return Err(library("out of memory")) }
        if options.roots.system && !add_system_roots(store.raw) {
            return Err(library("loading the system's roots"))
        }
        for der in options.roots.certs {
            let root = load(der)?
            // The store counts the certificate; ours goes with `root`.
            if X509_STORE_add_cert(store.raw, root.raw) != ffi.c_int(1) { return Err(library("adding a root")) }
        }
        var held = List[Cert]()
        let untrusted = Stack{ raw: OPENSSL_sk_new_null() }
        if untrusted.raw == nil { return Err(library("out of memory")) }
        for i in options.intermediates {
            let cert = load(i.raw)?
            if OPENSSL_sk_push(untrusted.raw, ffi.as_void[X509](cert.raw)) <= ffi.c_int(0) { return Err(library("out of memory")) }
            held.push(cert)
        }
        let ctx = StoreCtx{ raw: X509_STORE_CTX_new() }
        if ctx.raw == nil { return Err(library("out of memory")) }
        if X509_STORE_CTX_init(ctx.raw, store.raw, leaf.raw, untrusted.raw) != ffi.c_int(1) {
            return Err(library("starting the verification"))
        }
        let param = X509_STORE_CTX_get0_param(ctx.raw)
        discard X509_VERIFY_PARAM_set_flags(param, ffi.c_ulong(x509_v_flag_partial_chain))
        if options.at != 0 { X509_VERIFY_PARAM_set_time(param, ffi.c_long(options.at)) }
        let purpose = match options.usage {
            ServerAuth => x509_purpose_ssl_server
            ClientAuth => x509_purpose_ssl_client
            Any        => 0
        }
        if purpose != 0 && X509_VERIFY_PARAM_set_purpose(param, ffi.c_int(purpose)) != ffi.c_int(1) {
            return Err(library("setting the usage"))
        }
        if options.name.len() > 0 {
            match ip_bytes(options.name) {
                Some(ip) => {
                    if X509_VERIFY_PARAM_set1_ip(param, ffi.string_data(ip), ffi.c_size_t(ip.len())) != ffi.c_int(1) {
                        return Err(library("setting the address to verify"))
                    }
                }
                None     => {
                    let name = ffi.to_cstring(options.name)
                    if X509_VERIFY_PARAM_set1_host(param, name.ptr(), ffi.c_size_t(options.name.len())) != ffi.c_int(1) {
                        return Err(library("setting the name to verify"))
                    }
                    X509_VERIFY_PARAM_set_hostflags(param, ffi.c_uint(x509_check_flag_no_partial_wildcards))
                }
            }
        }
        let rc = X509_verify_cert(ctx.raw)
        let code = int(X509_STORE_CTX_get_error(ctx.raw))
        ERR_clear_error()
        if rc == ffi.c_int(1) { return Ok(()) }
        return Err(verdict(code))
    }
}

// ---------------------------------------------------------------------------
// Making certificates

/// What goes into a certificate that is made here.
pub struct Template {
    /// The subject's name, most general attribute first: C, O, then
    /// CN. `attribute` makes one.
    pub subject: List[Attribute]
    /// The serial number as big-endian bytes, at most 20, or "" for 16
    /// random ones.
    pub serial: string
    /// The start of the validity.
    pub not_before: time.Date
    /// The end of the validity.
    pub not_after: time.Date
    /// The DNS names of the subjectAltName.
    pub dns_names: List[string]
    /// Its IP addresses, as text: "192.0.2.1", "2001:db8::1".
    pub ip_addresses: List[string]
    /// Its e-mail addresses.
    pub email_addresses: List[string]
    /// Its URIs.
    pub uris: List[string]
    /// Whether the subject is a certificate authority.
    pub is_ca: bool
    /// For an authority, how many intermediate authorities may follow
    /// it, or -1 for no limit.
    pub path_length: int
    /// The key usages, by the names of RFC 5280; none leaves the
    /// extension out.
    pub key_usage: List[string]
    /// The extended key usages, by name: "serverAuth", "clientAuth",
    /// "codeSigning", "emailProtection", "timeStamping", "OCSPSigning".
    pub ext_key_usage: List[string]
}

/// A Template for a subject with this common name, valid from five
/// minutes ago, for clocks that disagree, to `days` days from now, and
/// allowed to sign.
pub fn template(common_name: string, days: int) -> Template {
    let now = time.unix()
    var subject = List[Attribute]()
    subject.push(attribute("CN", common_name))
    var usage = List[string]()
    usage.push("digitalSignature")
    return Template{
        subject: subject,
        serial: "",
        not_before: time.from_unix(now - 300),
        not_after: time.from_unix(now + days * 86400),
        dns_names: List[string](),
        ip_addresses: List[string](),
        email_addresses: List[string](),
        uris: List[string](),
        is_ca: false,
        path_length: -1,
        key_usage: usage,
        ext_key_usage: List[string](),
    }
}

/// A Template for a TLS server reached under `name`, a DNS name or an
/// IP address: it is the common name and the subjectAltName, and the
/// usages are a server's.
pub fn server_template(name: string, days: int) -> Template {
    var t = template(name, days)
    match ip_bytes(name) {
        Some(_) => t.ip_addresses.push(name.copy())
        None    => t.dns_names.push(name.copy())
    }
    t.key_usage.push("keyEncipherment")
    t.ext_key_usage.push("serverAuth")
    return t
}

/// A Template for a certificate authority: it may sign certificates
/// and revocation lists, and nothing else.
pub fn ca_template(common_name: string, days: int) -> Template {
    var t = template(common_name, days)
    t.is_ca = true
    t.key_usage.clear()
    t.key_usage.push("keyCertSign")
    t.key_usage.push("cRLSign")
    return t
}

/// The key of an Ed25519 seed, to sign certificates with.
pub fn ed25519_key(seed: string) -> Result[pkey.Key, Error] {
    let der = match ed25519.private_der(seed) {
        Ok(d)  => d
        Err(e) => return Err(Error.Input(what: e.message()))
    }
    return Ok(pkey.private_from_der(der)?)
}

// One extension: the library's number for it, whether it is critical,
// and its value in DER.
struct Extension {
    nid: int
    critical: bool
    value: string
}

fn ia5(s: string) -> bool {
    if s.len() == 0 { return false }
    for i in 0..s.len() {
        if s[i] < 0x21 || s[i] > 0x7E { return false }
    }
    return true
}

// The subjectAltName of a template, or None when it names nothing.
fn alt_names_extension(t: Template) -> Result[Option[Extension], Error] {
    var body = strbuf()
    for e in t.email_addresses {
        if !ia5(e) { return Err(Error.Input(what: f"{e} cannot be an e-mail address in a certificate")) }
        body.push(pkey.der(0x81, e))
    }
    for d in t.dns_names {
        if !ia5(d) { return Err(Error.Input(what: f"{d} cannot be a DNS name in a certificate")) }
        body.push(pkey.der(0x82, d))
    }
    for u in t.uris {
        if !ia5(u) { return Err(Error.Input(what: f"{u} cannot be a URI in a certificate")) }
        body.push(pkey.der(0x86, u))
    }
    for ip in t.ip_addresses {
        let raw = ip_bytes(ip) or return Err(Error.Input(what: f"{ip} is not an IP address"))
        body.push(pkey.der(0x87, raw))
    }
    if body.len() == 0 { return Ok(None) }
    // Critical when the subject is empty, as RFC 5280 §4.2.1.6 asks.
    return Ok(Some(Extension{ nid: nid_subject_alt_name, critical: t.subject.len() == 0, value: pkey.der(0x30, body.into_string()) }))
}

// The extensions of a template that do not depend on keys.
fn usage_extensions(t: Template) -> Result[List[Extension], Error] {
    var out = List[Extension]()
    var constraints = ""
    if t.is_ca {
        constraints = "\x01\x01\xff"
        if t.path_length >= 0 {
            if t.path_length > 127 { return Err(Error.Input(what: "a path length above 127")) }
            var n = strbuf()
            n.push_byte(u8.truncate(t.path_length))
            constraints = constraints + pkey.der(0x02, n.into_string())
        }
    }
    out.push(Extension{ nid: nid_basic_constraints, critical: true, value: pkey.der(0x30, constraints) })
    if t.key_usage.len() > 0 {
        var bits: u32 = 0
        for name in t.key_usage {
            var known = false
            for i in 0..size(9) {
                if key_usage_names[i] == name {
                    bits = bits | key_usage_bits[i]
                    known = true
                }
            }
            if !known { return Err(Error.Input(what: f"{name} is not a key usage")) }
        }
        let first = u8.truncate(bits)
        var value = strbuf()
        if bits & 0x8000 != 0 {
            value.push_byte(7)
            value.push_byte(first)
            value.push_byte(0x80)
        } else {
            var unused: u8 = 0
            while unused < 7 && (first >> unused) & 1 == 0 { unused += 1 }
            value.push_byte(unused)
            value.push_byte(first)
        }
        out.push(Extension{ nid: nid_key_usage, critical: true, value: pkey.der(0x03, value.into_string()) })
    }
    if t.ext_key_usage.len() > 0 {
        var body = strbuf()
        for name in t.ext_key_usage {
            // id-kp, 1.3.6.1.5.5.7.3, and the number of the purpose.
            let last = match name {
                "serverAuth"      => "\x01"
                "clientAuth"      => "\x02"
                "codeSigning"     => "\x03"
                "emailProtection" => "\x04"
                "timeStamping"    => "\x08"
                "OCSPSigning"     => "\x09"
                _                 => return Err(Error.Input(what: f"{name} is not an extended key usage"))
            }
            body.push(pkey.der(0x06, "\x2b\x06\x01\x05\x05\x07\x03" + last))
        }
        out.push(Extension{ nid: nid_ext_key_usage, critical: false, value: pkey.der(0x30, body.into_string()) })
    }
    return Ok(out)
}

fn make_extension(e: Extension) -> Result[Ext, Error] {
    unsafe {
        let octets = Octets{ raw: ASN1_OCTET_STRING_new() }
        if octets.raw == nil { return Err(library("out of memory")) }
        if ASN1_OCTET_STRING_set(octets.raw, ffi.string_data(e.value), ffi.c_int(e.value.len())) != ffi.c_int(1) {
            return Err(library("out of memory"))
        }
        let ext = Ext{ raw: X509_EXTENSION_create_by_NID(nil, ffi.c_int(e.nid), ffi.c_int(if e.critical { 1 } else { 0 }), octets.raw) }
        if ext.raw == nil { return Err(library("making an extension")) }
        return Ok(ext)
    }
}

// The hash a key signs certificates with, or "" for a key that brings
// its own.
fn signing_hash(key: pkey.Key) -> Result[string, Error] {
    if !key.is_private() { return Err(Error.Input(what: "signing takes a private key")) }
    match key.kind()? {
        Rsa     => return Ok("sha256")
        Ed25519 => return Ok("")
        Ec      => {
            return Ok(match key.curve()? {
                P256 => "sha256"
                P384 => "sha384"
                P521 => "sha512"
            })
        }
        other   => return Err(Error.Key(err: pkey.Error.WrongKey(want: "an RSA, EC or Ed25519 key", got: other.name())))
    }
}

fn digest_of(name: string) -> Result[*EVP_MD, Error] {
    unsafe {
        if name.len() == 0 { return Ok(nil) }
        let md = EVP_get_digestbyname(ffi.to_cstring(name).ptr())
        if md == nil { return Err(library(f"no hash named {name}")) }
        return Ok(md)
    }
}

// The key identifier RFC 5280 §4.2.1.2 suggests: the SHA-1 of the
// subjectPublicKey.
fn key_id(spki: string) -> Result[string, Error] {
    let parts = pkey.spki(spki) or return Err(Error.Encoding(what: "a SubjectPublicKeyInfo", detail: ""))
    return Ok(sha1.sum(parts.key))
}

// What signing needs of an issuer's certificate.
struct Issuer {
    der: string
    spki: string
    is_ca: bool
    subject_key_id: string
}

fn issuer_of(c: Certificate) -> Issuer {
    return Issuer{ der: c.raw.copy(), spki: c.spki.copy(), is_ca: c.is_ca, subject_key_id: c.subject_key_id.copy() }
}

// Builds and signs a certificate. `issuer` is the issuer's
// certificate, or None for a self-signed one.
fn issue(t: Template, subject: List[Attribute], alt: Option[Extension], public: pkey.Key, issuer: Option[Issuer], issuer_key: pkey.Key) -> Result[Certificate, Error] {
    let hash = signing_hash(issuer_key)?
    let md = digest_of(hash)?
    let spki = public.public_der()?
    let name = build_name(subject)?
    if t.serial.len() > 20 { return Err(Error.Input(what: "a serial number of more than 20 bytes")) }
    var serial = t.serial.copy()
    if serial.len() == 0 {
        // Positive and of full length: the top bit clear, the next set.
        let r = rand.bytes(16)
        var sb = strbuf()
        sb.push_byte((r[0] & 0x7F) | 0x40)
        sb.push(r[1..])
        serial = sb.into_string()
    }
    var from: size = 0
    while from + 1 < serial.len() && serial[from] == 0 { from += 1 }
    serial = serial[from..].copy()
    if t.not_after.unix() < t.not_before.unix() { return Err(Error.Input(what: "a validity that ends before it starts")) }
    var extensions = usage_extensions(t)?
    if let Some(e) = alt { extensions.push(Extension{ nid: e.nid, critical: e.critical, value: e.value.copy() }) }
    let own_id = key_id(spki)?
    extensions.push(Extension{ nid: nid_subject_key_identifier, critical: false, value: pkey.der(0x04, own_id) })
    var authority_id = own_id.copy()
    if let Some(ca) = issuer {
        if issuer_key.public_der()? != ca.spki { return Err(Error.Input(what: "the key is not the key of the issuer's certificate")) }
        if !ca.is_ca { return Err(Error.Input(what: "the issuer's certificate is not a certificate authority")) }
        authority_id = if ca.subject_key_id.len() > 0 { hex.decode(ca.subject_key_id) or "" } else { key_id(ca.spki)? }
    }
    extensions.push(Extension{ nid: nid_authority_key_identifier, critical: false, value: pkey.der(0x30, pkey.der(0x80, authority_id)) })
    unsafe {
        let cert = Cert{ raw: X509_new() }
        if cert.raw == nil { return Err(library("out of memory")) }
        let x = cert.raw
        if X509_set_version(x, ffi.c_long(2)) != ffi.c_int(1) { return Err(library("setting the version")) }
        if ASN1_STRING_set(X509_get_serialNumber(x), ffi.string_data(serial), ffi.c_int(serial.len())) != ffi.c_int(1) {
            return Err(library("setting the serial number"))
        }
        if ASN1_TIME_set(X509_getm_notBefore(x), ffi.c_long(t.not_before.unix())) == nil { return Err(library("setting the validity")) }
        if ASN1_TIME_set(X509_getm_notAfter(x), ffi.c_long(t.not_after.unix())) == nil { return Err(library("setting the validity")) }
        if X509_set_subject_name(x, name.raw) != ffi.c_int(1) { return Err(library("setting the subject")) }
        match issuer {
            Some(ca) => {
                let parent = load(ca.der)?
                if X509_set_issuer_name(x, X509_get_subject_name(parent.raw)) != ffi.c_int(1) { return Err(library("setting the issuer")) }
            }
            None     => {
                if X509_set_issuer_name(x, name.raw) != ffi.c_int(1) { return Err(library("setting the issuer")) }
            }
        }
        if X509_set_pubkey(x, ffi.as_ptr[EVP_PKEY](public.handle())) != ffi.c_int(1) { return Err(library("setting the public key")) }
        for e in extensions {
            let ext = make_extension(e)?
            if X509_add_ext(x, ext.raw, ffi.c_int(-1)) != ffi.c_int(1) { return Err(library("adding an extension")) }
        }
        if X509_sign(x, ffi.as_ptr[EVP_PKEY](issuer_key.handle()), md) <= ffi.c_int(0) { return Err(library("signing the certificate")) }
        let n = i2d_X509(x, nil)
        if n <= ffi.c_int(0) { return Err(library("encoding the certificate")) }
        let b = Buf{ p: malloc(size(n)) }
        if b.p == nil { return Err(library("out of memory")) }
        var p = b.p
        if i2d_X509(x, &p) != n { return Err(library("encoding the certificate")) }
        return parse(ffi.string_from(b.p, size(n)))
    }
}

/// A certificate for the template, signed with its own key: a root of
/// a private authority when the template says CA, a certificate to pin
/// or to test with otherwise.
pub fn self_signed(t: Template, key: pkey.Key) -> Result[Certificate, Error] {
    return issue(t, t.subject, alt_names_extension(t)?, key, None, key)
}

/// A certificate for the template and the subject's public key, signed
/// by an issuer: its certificate, which must be an authority's, and
/// the private key that goes with it.
pub fn sign(t: Template, public: pkey.Key, issuer: Certificate, issuer_key: pkey.Key) -> Result[Certificate, Error] {
    return issue(t, t.subject, alt_names_extension(t)?, public, Some(issuer_of(issuer)), issuer_key)
}

// ---------------------------------------------------------------------------
// Signing requests (PKCS #10)

/// A certificate signing request: a subject, names and a public key,
/// signed with the private key to show that the requester holds it.
pub struct Request {
    /// The subject's name as RFC 4514 writes it.
    pub subject: string
    /// The subject's attributes, in the order of the request.
    pub subject_attributes: List[Attribute]
    /// The DNS names asked for in a subjectAltName.
    pub dns_names: List[string]
    /// The IP addresses asked for.
    pub ip_addresses: List[string]
    /// The e-mail addresses asked for.
    pub email_addresses: List[string]
    /// The URIs asked for.
    pub uris: List[string]
    spki: string
    raw: string
}

fn request_der(req: *mut X509_REQ) -> Result[string, Error] {
    unsafe {
        let n = i2d_X509_REQ(req, nil)
        if n <= ffi.c_int(0) { return Err(library("encoding the request")) }
        let b = Buf{ p: malloc(size(n)) }
        if b.p == nil { return Err(library("out of memory")) }
        var p = b.p
        if i2d_X509_REQ(req, &p) != n { return Err(library("encoding the request")) }
        return Ok(ffi.string_from(b.p, size(n)))
    }
}

/// The request of DER. Its signature is checked against the key it
/// carries; a request that fails is `BadSignature`.
pub fn parse_request(der: string) -> Result[Request, Error] {
    if !one_sequence(der) { return Err(Error.Encoding(what: "a certificate request", detail: "")) }
    unsafe {
        var p = ffi.string_data(der)
        let req = Req{ raw: d2i_X509_REQ(nil, &p, ffi.c_long(der.len())) }
        if req.raw == nil { return Err(Error.Encoding(what: "a certificate request", detail: pkey.drain_errors())) }
        let handle = PublicHandle{ raw: X509_REQ_get_pubkey(req.raw) }
        if handle.raw == nil { return Err(Error.Encoding(what: "a certificate request", detail: pkey.drain_errors())) }
        if X509_REQ_verify(req.raw, handle.raw) != ffi.c_int(1) {
            ERR_clear_error()
            return Err(Error.BadSignature(reason: "the request is not signed by its own key"))
        }
        // The Key takes the reference over.
        let raw_key = handle.raw
        var given = handle
        given.raw = nil
        let key = pkey.adopt(ffi.as_void[EVP_PKEY](raw_key), false) or return Err(library("reading the public key"))
        var dns = List[string]()
        var ips = List[string]()
        var emails = List[string]()
        var uris = List[string]()
        let exts = Extensions{ raw: X509_REQ_get_extensions(req.raw) }
        if exts.raw != nil {
            alt_names(AltNames{ raw: X509V3_get_d2i(exts.raw, ffi.c_int(nid_subject_alt_name), nil, nil) }, &dns, &ips, &emails, &uris)
        }
        let subject = X509_REQ_get_subject_name(req.raw)
        let out = Request{
            subject: name_text(subject),
            subject_attributes: name_attributes(subject),
            dns_names: dns,
            ip_addresses: ips,
            email_addresses: emails,
            uris: uris,
            spki: key.public_der()?,
            raw: der.copy(),
        }
        ERR_clear_error()
        return Ok(out)
    }
}

/// The request of a PEM text: its first "CERTIFICATE REQUEST" block.
pub fn parse_request_pem(text: string) -> Result[Request, Error] {
    let der = pem.find(text, "CERTIFICATE REQUEST")? or return Err(Error.Encoding(what: "a PEM certificate request", detail: "no CERTIFICATE REQUEST block"))
    return parse_request(der)
}

/// A request for the subject and the names of the template, carrying
/// the public half of the key and signed with it. The other fields of
/// the template are for whoever signs.
pub fn request(t: Template, key: pkey.Key) -> Result[Request, Error] {
    let md = digest_of(signing_hash(key)?)?
    let name = build_name(t.subject)?
    let alt = alt_names_extension(t)?
    unsafe {
        let req = Req{ raw: X509_REQ_new() }
        if req.raw == nil { return Err(library("out of memory")) }
        if X509_REQ_set_version(req.raw, ffi.c_long(0)) != ffi.c_int(1) { return Err(library("setting the version")) }
        if X509_REQ_set_subject_name(req.raw, name.raw) != ffi.c_int(1) { return Err(library("setting the subject")) }
        if X509_REQ_set_pubkey(req.raw, ffi.as_ptr[EVP_PKEY](key.handle())) != ffi.c_int(1) { return Err(library("setting the public key")) }
        if let Some(e) = alt {
            let ext = make_extension(Extension{ nid: e.nid, critical: e.critical, value: e.value.copy() })?
            let stack = Stack{ raw: OPENSSL_sk_new_null() }
            if stack.raw == nil || OPENSSL_sk_push(stack.raw, ffi.as_void[X509_EXTENSION](ext.raw)) <= ffi.c_int(0) {
                return Err(library("out of memory"))
            }
            // The request copies them.
            if X509_REQ_add_extensions(req.raw, stack.raw) != ffi.c_int(1) { return Err(library("adding the names")) }
        }
        if X509_REQ_sign(req.raw, ffi.as_ptr[EVP_PKEY](key.handle()), md) <= ffi.c_int(0) { return Err(library("signing the request")) }
        return parse_request(request_der(req.raw)?)
    }
}

/// The request as DER.
pub fn (r: Request) der() -> string {
    return r.raw.copy()
}

/// The request as PEM: a "CERTIFICATE REQUEST" block.
pub fn (r: Request) pem() -> string {
    return pem.encode("CERTIFICATE REQUEST", r.raw) or panic("CERTIFICATE REQUEST is a label")
}

/// The public key the request asks a certificate for.
pub fn (r: Request) public_key() -> Result[PublicKey, Error] {
    return typed_key(r.spki)
}

/// The public key as DER: SubjectPublicKeyInfo.
pub fn (r: Request) public_key_der() -> string {
    return r.spki.copy()
}

/// A certificate for a request, signed by an issuer. The subject, the
/// names and the public key are the request's, exactly; the validity,
/// the serial number, the usages and whether it is an authority are
/// the template's, whose own subject and names are not looked at. It
/// is the caller's to decide that the requester may have those names:
/// nothing here checks it.
pub fn sign_request(r: Request, t: Template, issuer: Certificate, issuer_key: pkey.Key) -> Result[Certificate, Error] {
    var names = template("", 0)
    for n in r.dns_names { names.dns_names.push(n.copy()) }
    for n in r.email_addresses { names.email_addresses.push(n.copy()) }
    for n in r.uris { names.uris.push(n.copy()) }
    for n in r.ip_addresses { names.ip_addresses.push(n.copy()) }
    names.subject.clear()
    for a in r.subject_attributes { names.subject.push(attribute(a.kind, a.value)) }
    let public = pkey.public_from_der(r.spki)?
    return issue(t, r.subject_attributes, alt_names_extension(names)?, public, Some(issuer_of(issuer)), issuer_key)
}
