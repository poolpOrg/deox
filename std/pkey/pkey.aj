// The key handle of the system's libcrypto (OpenSSL's EVP_PKEY) and
// the operations on it, as `rsa`, `ecdsa`, `ecdh` and `x509` share
// them: the binding those packages are written over.
//
// Most programs do not want this package. They want `rsa`, `ecdsa` or
// `ecdh`, whose key types say what a key is for and whose functions
// take only the choices that make sense for it; and before those,
// `ed25519` and `x25519`, which need no library at all. What a program
// does meet from here is `pkey.Error`, the error of all four packages:
//
//   match rsa.generate(1024) {
//       Ok(key) => ...
//       Err(e)  => print(e.message())      // "rsa keys below 2048 bits are refused; 1024 asked"
//   }
//
// A Key owns one EVP_PKEY and frees it when it is dropped. Every call
// into the library that fails becomes an Error that carries the
// library's own reason, such as "error:1E08010C:DECODER
// routines::unsupported"; nothing aborts. A program that imports this
// package, or one built on it, links libcrypto; one that does not,
// does not.
//
// Written against OpenSSL 3.x through the EVP layer, with calls that
// OpenSSL 1.1.1 and LibreSSL also have wherever there is a choice:
// where 3.0 renamed a function (EVP_PKEY_id, EVP_PKEY_bits,
// EVP_PKEY_size) or turned a macro into one
// (EVP_PKEY_CTX_set_rsa_padding and its kin), the package goes around
// it, by EVP_PKEY_CTX_ctrl and by reading the SubjectPublicKeyInfo the
// library writes. The two places with no way around are marked where
// the C functions are declared: the label of OAEP and the expansion of
// a compressed point. The few lines of DER that
// takes are read here, in the language; they are the library's own
// output, never bytes from outside.
//
// What is promised about time and memory is the library's promise, not
// this package's: OpenSSL's RSA and elliptic-curve code is written to
// run in constant time and wipes its own key material. The copies of
// keys that pass through strings here (a DER export, a passphrase) are
// not wiped.
import "ffi"
import "pem"

link "crypto"

// ---------------------------------------------------------------------------
// The C side. Types the library keeps opaque are empty here and only
// ever met through pointers.

@c struct EVP_PKEY { }
@c struct EVP_PKEY_CTX { }
@c struct EVP_MD { }
@c struct EVP_MD_CTX { }
@c struct EVP_CIPHER { }
@c struct BIO { }

extern "c" fn ERR_get_error() -> ffi.c_ulong
extern "c" fn ERR_error_string_n(code: ffi.c_ulong, buf: *mut ffi.c_char, len: ffi.c_size_t)
extern "c" fn ERR_clear_error()

extern "c" fn EVP_PKEY_free(key: *mut EVP_PKEY)
extern "c" fn EVP_PKEY_up_ref(key: *mut EVP_PKEY) -> ffi.c_int
extern "c" fn EVP_PKEY_CTX_new(key: *mut EVP_PKEY, engine: *ffi.c_void) -> *mut EVP_PKEY_CTX
extern "c" fn EVP_PKEY_CTX_new_id(id: ffi.c_int, engine: *ffi.c_void) -> *mut EVP_PKEY_CTX
extern "c" fn EVP_PKEY_CTX_free(ctx: *mut EVP_PKEY_CTX)
// What EVP_PKEY_CTX_set_rsa_padding, _set_rsa_keygen_bits,
// _set_ec_paramgen_curve_nid and the like are macros over in 1.1.1 and
// LibreSSL, and functions beside in 3.x.
extern "c" fn EVP_PKEY_CTX_ctrl(ctx: *mut EVP_PKEY_CTX, keytype: ffi.c_int, optype: ffi.c_int, cmd: ffi.c_int, p1: ffi.c_int, p2: *ffi.c_void) -> ffi.c_int
// A macro over EVP_PKEY_CTX_ctrl before 3.0 and in LibreSSL, where the
// context keeps the label and frees it; the control itself, in 3.x,
// copies the label and frees nothing, so only this function hands the
// label over the same way everywhere it exists.
extern "c" fn EVP_PKEY_CTX_set0_rsa_oaep_label(ctx: *mut EVP_PKEY_CTX, label: *ffi.c_void, len: ffi.c_int) -> ffi.c_int
extern "c" fn EVP_PKEY_keygen_init(ctx: *mut EVP_PKEY_CTX) -> ffi.c_int
extern "c" fn EVP_PKEY_keygen(ctx: *mut EVP_PKEY_CTX, out: *mut *mut EVP_PKEY) -> ffi.c_int
extern "c" fn EVP_PKEY_encrypt_init(ctx: *mut EVP_PKEY_CTX) -> ffi.c_int
extern "c" fn EVP_PKEY_encrypt(ctx: *mut EVP_PKEY_CTX, out: *ffi.c_void, outlen: *mut ffi.c_size_t, data: *ffi.c_void, len: ffi.c_size_t) -> ffi.c_int
extern "c" fn EVP_PKEY_decrypt_init(ctx: *mut EVP_PKEY_CTX) -> ffi.c_int
extern "c" fn EVP_PKEY_decrypt(ctx: *mut EVP_PKEY_CTX, out: *ffi.c_void, outlen: *mut ffi.c_size_t, data: *ffi.c_void, len: ffi.c_size_t) -> ffi.c_int
extern "c" fn EVP_PKEY_derive_init(ctx: *mut EVP_PKEY_CTX) -> ffi.c_int
extern "c" fn EVP_PKEY_derive_set_peer(ctx: *mut EVP_PKEY_CTX, peer: *mut EVP_PKEY) -> ffi.c_int
extern "c" fn EVP_PKEY_derive(ctx: *mut EVP_PKEY_CTX, out: *ffi.c_void, outlen: *mut ffi.c_size_t) -> ffi.c_int

extern "c" fn EVP_get_digestbyname(name: *ffi.c_char) -> *EVP_MD
extern "c" fn EVP_MD_CTX_new() -> *mut EVP_MD_CTX
extern "c" fn EVP_MD_CTX_free(ctx: *mut EVP_MD_CTX)
extern "c" fn EVP_DigestSignInit(ctx: *mut EVP_MD_CTX, pctx: *mut *mut EVP_PKEY_CTX, md: *EVP_MD, engine: *ffi.c_void, key: *mut EVP_PKEY) -> ffi.c_int
extern "c" fn EVP_DigestSign(ctx: *mut EVP_MD_CTX, sig: *ffi.c_void, siglen: *mut ffi.c_size_t, data: *ffi.c_void, len: ffi.c_size_t) -> ffi.c_int
extern "c" fn EVP_DigestVerifyInit(ctx: *mut EVP_MD_CTX, pctx: *mut *mut EVP_PKEY_CTX, md: *EVP_MD, engine: *ffi.c_void, key: *mut EVP_PKEY) -> ffi.c_int
extern "c" fn EVP_DigestVerify(ctx: *mut EVP_MD_CTX, sig: *ffi.c_void, siglen: ffi.c_size_t, data: *ffi.c_void, len: ffi.c_size_t) -> ffi.c_int
extern "c" fn EVP_aes_256_cbc() -> *EVP_CIPHER

extern "c" fn d2i_PUBKEY(out: *ffi.c_void, pp: *mut *ffi.c_void, len: ffi.c_long) -> *mut EVP_PKEY
extern "c" fn i2d_PUBKEY(key: *mut EVP_PKEY, pp: *mut *ffi.c_void) -> ffi.c_int
extern "c" fn d2i_AutoPrivateKey(out: *ffi.c_void, pp: *mut *ffi.c_void, len: ffi.c_long) -> *mut EVP_PKEY
// With a NULL callback the last argument is the passphrase, as a C
// string; with both NULL the library would ask the terminal, so it is
// never NULL here.
extern "c" fn d2i_PKCS8PrivateKey_bio(bio: *mut BIO, out: *ffi.c_void, cb: *ffi.c_void, passphrase: *ffi.c_char) -> *mut EVP_PKEY
extern "c" fn i2d_PKCS8PrivateKey_bio(bio: *mut BIO, key: *mut EVP_PKEY, cipher: *EVP_CIPHER, kstr: *ffi.c_char, klen: ffi.c_int, cb: *ffi.c_void, u: *ffi.c_void) -> ffi.c_int

extern "c" fn BIO_s_mem() -> *ffi.c_void
extern "c" fn BIO_new(method: *ffi.c_void) -> *mut BIO
extern "c" fn BIO_new_mem_buf(data: *ffi.c_void, len: ffi.c_int) -> *mut BIO
extern "c" fn BIO_free(bio: *mut BIO) -> ffi.c_int
extern "c" fn BIO_read(bio: *mut BIO, buf: *ffi.c_void, n: ffi.c_int) -> ffi.c_int

// OPENSSL_malloc: the label of OAEP is handed to the library, which
// frees it with its own allocator.
extern "c" fn CRYPTO_malloc(n: ffi.c_size_t, file: *ffi.c_char, line: ffi.c_int) -> *ffi.c_void
extern "c" fn malloc(n: size) -> *ffi.c_void
extern "c" fn free(p: *ffi.c_void)
extern "c" fn memcpy(dst: *ffi.c_void, src: *ffi.c_void, n: size) -> *ffi.c_void

let evp_pkey_rsa = 6
let evp_pkey_ec = 408
// EVP_PKEY_ALG_CTRL is 0x1000, and the controls of RSA and EC count
// from it; EVP_PKEY_OP_* changed values in 3.0, so the operation is
// always given as -1, any.
let ctrl_rsa_padding = 0x1001
let ctrl_rsa_pss_saltlen = 0x1002
let ctrl_rsa_keygen_bits = 0x1003
let ctrl_rsa_mgf1_md = 0x1005
let ctrl_rsa_oaep_md = 0x1009
let ctrl_ec_paramgen_curve_nid = 0x1001
let rsa_pkcs1_oaep_padding = 4
let rsa_pkcs1_pss_padding = 6

// ---------------------------------------------------------------------------
// Errors

/// Why an operation on a key failed: the error type of `rsa`, `ecdsa`,
/// `ecdh` and of the keys of `x509`.
pub enum Error {
    /// The library refused. `what` says what was being done and
    /// `detail` is the library's error queue, oldest first, such as
    /// "error:0200006E:rsa routines::data too large for key size".
    Library(what: string, detail: string)
    /// The bytes are not a key in the encoding wanted, or hold more
    /// than one. `what` names the encoding and `detail` is the
    /// library's reason, when it gave one.
    Encoding(what: string, detail: string)
    /// The key is of another algorithm than the one wanted: an EC key
    /// given to `rsa`, a P-384 key where P-256 was asked.
    WrongKey(want: string, got: string)
    /// The library does not know a hash by this name.
    Hash(name: string)
    /// An RSA key of this many bits was asked for; 2048 is the least
    /// and 16384 the most.
    KeySize(bits: int)
    /// The key is encrypted and the passphrase is wrong or missing, or
    /// a passphrase holds a zero byte, which the library cannot take.
    Passphrase
    /// The text is not PEM.
    Pem(err: pem.Error)
    /// The ciphertext does not decrypt under this key and label. No
    /// reason is given, on purpose: saying how a ciphertext is wrong
    /// is what padding-oracle attacks feed on.
    Decryption
    /// An argument is out of range; `what` says which: a message too
    /// long for the key, a signature of the wrong size.
    Input(what: string)
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        Library(what, detail)  => if detail.len() == 0 { what.copy() } else { f"{what}: {detail}" }
        Encoding(what, detail) => if detail.len() == 0 { f"not {what}" } else { f"not {what}: {detail}" }
        WrongKey(want, got)    => f"the key is {got}, not {want}"
        Hash(name)             => f"no hash named {name} in the system's libcrypto"
        KeySize(bits)          => f"rsa keys below 2048 bits are refused; {bits} asked"
        Passphrase             => "the key is encrypted and the passphrase does not open it"
        Pem(err)               => err.message()
        Decryption             => "decryption failed"
        Input(what)            => what.copy()
    }
}

/// The library's error queue as text, oldest first, leaving it empty.
/// The queue belongs to the thread, so this runs right after the call
/// that failed. For the packages built on this one.
pub fn drain_errors() -> string {
    var out = strbuf()
    unsafe {
        var buf = [256]ffi.c_char{}
        loop {
            let code = ERR_get_error()
            if code == ffi.c_ulong(0) { break }
            ERR_error_string_n(code, &buf[0], 256)
            if out.len() > 0 { out.push("; ") }
            out.push(ffi.from_cstring(&buf[0]))
        }
    }
    return out.into_string()
}

fn library(what: string) -> Error {
    return Error.Library(what: what.copy(), detail: drain_errors())
}

fn encoding(what: string) -> Error {
    return Error.Encoding(what: what.copy(), detail: drain_errors())
}

// ---------------------------------------------------------------------------
// Owned handles: each frees what it holds, once, when dropped.

/// A key of the system's libcrypto, private or public, of any
/// algorithm: an EVP_PKEY, freed when the Key is dropped. The library
/// counts and locks it, so it may be used from any task.
@shareable
pub struct Key {
    raw: *mut EVP_PKEY
    private: bool
}

fn (k: own Key) drop() {
    unsafe {
        if k.raw != nil { EVP_PKEY_free(k.raw) }
    }
}

struct PkeyCtx {
    raw: *mut EVP_PKEY_CTX
}

fn (c: own PkeyCtx) drop() {
    unsafe {
        if c.raw != nil { EVP_PKEY_CTX_free(c.raw) }
    }
}

struct MdCtx {
    raw: *mut EVP_MD_CTX
}

fn (c: own MdCtx) drop() {
    unsafe {
        if c.raw != nil { EVP_MD_CTX_free(c.raw) }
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

// What the BIO holds, as a string.
fn (b: MemBio) take() -> string {
    var out = strbuf()
    unsafe {
        var buf = [512]u8{}
        loop {
            let n = BIO_read(b.raw, ffi.as_void[u8](&buf[0]), 512)
            if n <= ffi.c_int(0) { break }
            out.push(ffi.string_from(ffi.as_void[u8](&buf[0]), size(n)))
        }
        ERR_clear_error()
    }
    return out.into_string()
}

// C memory for what the library writes.
struct Buf {
    p: *ffi.c_void
}

fn buf(n: size) -> Result[Buf, Error] {
    unsafe {
        let p = malloc(if n == 0 { 1 } else { n })
        if p == nil { return Err(Error.Library(what: "out of memory", detail: "")) }
        return Ok(Buf{ p: p })
    }
}

fn (b: own Buf) drop() {
    unsafe { free(b.p) }
}

// ---------------------------------------------------------------------------
// A little DER, for the library's own output.

/// One element of DER: its tag, and where its contents start and end
/// in the string it was read from.
pub struct Tlv {
    /// The identifier octet: 0x30 for a SEQUENCE, 0x02 for an INTEGER.
    pub tag: u8
    /// The offset of the first byte of the contents.
    pub start: size
    /// The offset after the last byte of the contents: where the next
    /// element starts.
    pub end: size
}

/// The element of s that starts at `at`, under DER's rules for the
/// length (definite, and in the fewest bytes), or None when there is
/// none or it runs past the end of s. Tags above 30 are not read.
pub fn tlv(s: string, at: size) -> Option[Tlv] {
    if at + 2 > s.len() { return None }
    let tag = s[at]
    if tag & 0x1F == 0x1F { return None }
    let first = s[at + 1]
    var start = at + 2
    var n: size = 0
    if first < 0x80 {
        n = size(first)
    } else {
        let count = size(first & 0x7F)
        if count == 0 || count > 4 || start + count > s.len() { return None }
        for i in 0..count { n = (n << 8) | size(s[start + i]) }
        start += count
        if n < 0x80 || s[at + 2] == 0 { return None }
    }
    if n > s.len() - start { return None }
    return Some(Tlv{ tag: tag, start: start, end: start + n })
}

/// The DER of an element: the tag, the length in the fewest bytes and
/// the contents.
pub fn der(tag: u8, contents: string) -> string {
    var sb = strbuf()
    sb.push_byte(tag)
    let n = contents.len()
    if n < 0x80 {
        sb.push_byte(u8.truncate(n))
    } else {
        var count: size = 1
        while count < 8 && (n >> (8 * count)) != 0 { count += 1 }
        sb.push_byte(0x80 | u8.truncate(count))
        for i in 0..count { sb.push_byte(u8.truncate(n >> (8 * (count - 1 - i)))) }
    }
    sb.push(contents)
    return sb.into_string()
}

// Whether s is exactly one element with the tag: no bytes after it.
fn single(s: string, tag: u8) -> bool {
    match tlv(s, 0) {
        Some(t) => return t.tag == tag && t.end == s.len()
        None    => return false
    }
}

/// What a SubjectPublicKeyInfo says: the algorithm, its parameters
/// and the key.
pub struct Spki {
    /// The contents of the algorithm's OBJECT IDENTIFIER.
    pub algorithm: string
    /// The parameters of the algorithm as one whole element, or ""
    /// when there are none: for an EC key, the OBJECT IDENTIFIER of
    /// its curve.
    pub parameters: string
    /// The contents of the BIT STRING, without the count of unused
    /// bits: for an EC key the point, for an RSA key a SEQUENCE of the
    /// modulus and the exponent.
    pub key: string
}

/// The parts of a SubjectPublicKeyInfo, or None when the bytes are not
/// one.
pub fn spki(der: string) -> Option[Spki] {
    let outer = tlv(der, 0)?
    if outer.tag != 0x30 || outer.end != der.len() { return None }
    let alg = tlv(der, outer.start)?
    if alg.tag != 0x30 { return None }
    let oid = tlv(der, alg.start)?
    if oid.tag != 0x06 || oid.end > alg.end { return None }
    let bits = tlv(der, alg.end)?
    if bits.tag != 0x03 || bits.end != outer.end || bits.start == bits.end || der[bits.start] != 0 { return None }
    return Some(Spki{
        algorithm: der[oid.start..oid.end].copy(),
        parameters: der[oid.end..alg.end].copy(),
        key: der[bits.start + 1..bits.end].copy(),
    })
}

/// The kind of key a Key is, by the algorithm of its
/// SubjectPublicKeyInfo.
pub enum Kind {
    /// RSA (rsaEncryption).
    Rsa
    /// RSA restricted to PSS (id-RSASSA-PSS).
    RsaPss
    /// An elliptic-curve key (id-ecPublicKey); the curve is in the
    /// parameters.
    Ec
    /// Ed25519.
    Ed25519
    /// X25519.
    X25519
    /// Anything else.
    Other
}

/// The name of the kind, as error messages give it.
pub fn (k: Kind) name() -> string {
    return match k {
        Rsa     => "an RSA key"
        RsaPss  => "an RSA-PSS key"
        Ec      => "an elliptic-curve key"
        Ed25519 => "an Ed25519 key"
        X25519  => "an X25519 key"
        Other   => "a key of another algorithm"
    }
}

/// The kind of key a SubjectPublicKeyInfo holds.
pub fn (s: Spki) kind() -> Kind {
    if s.algorithm == "\x2a\x86\x48\x86\xf7\x0d\x01\x01\x01" { return Kind.Rsa }
    if s.algorithm == "\x2a\x86\x48\x86\xf7\x0d\x01\x01\x0a" { return Kind.RsaPss }
    if s.algorithm == "\x2a\x86\x48\xce\x3d\x02\x01" { return Kind.Ec }
    if s.algorithm == "\x2b\x65\x70" { return Kind.Ed25519 }
    if s.algorithm == "\x2b\x65\x6e" { return Kind.X25519 }
    return Kind.Other
}

// ---------------------------------------------------------------------------
// Keys in and out

/// The Key that owns an EVP_PKEY the caller got from the library
/// itself, as `x509` does from a certificate. None for a null pointer.
pub fn adopt(handle: *ffi.c_void, private: bool) -> Option[Key] {
    unsafe {
        if handle == nil { return None }
        return Some(Key{ raw: ffi.as_ptr[EVP_PKEY](handle), private: private })
    }
}

/// The EVP_PKEY itself, for a package that hands it to the library.
/// It is the Key's: valid while the Key lives, and not to be freed.
pub fn (k: Key) handle() -> *ffi.c_void {
    unsafe { return ffi.as_void[EVP_PKEY](k.raw) }
}

/// Whether the Key holds a private key.
pub fn (k: Key) is_private() -> bool {
    return k.private
}

/// Another Key for the same key: the library counts its holders.
pub fn (k: Key) clone() -> Key {
    unsafe {
        discard EVP_PKEY_up_ref(k.raw)
        return Key{ raw: k.raw, private: k.private }
    }
}

/// The public key as DER: a SubjectPublicKeyInfo.
pub fn (k: Key) public_der() -> Result[string, Error] {
    unsafe {
        let n = i2d_PUBKEY(k.raw, nil)
        if n <= ffi.c_int(0) { return Err(library("encoding the public key")) }
        let b = buf(size(n))?
        var p = b.p
        if i2d_PUBKEY(k.raw, &p) != n { return Err(library("encoding the public key")) }
        return Ok(ffi.string_from(b.p, size(n)))
    }
}

/// What the key's SubjectPublicKeyInfo says.
pub fn (k: Key) spki() -> Result[Spki, Error] {
    let der = k.public_der()?
    return Ok(spki(der) or return Err(Error.Encoding(what: "a SubjectPublicKeyInfo", detail: "")))
}

/// The kind of key.
pub fn (k: Key) kind() -> Result[Kind, Error] {
    return Ok(k.spki()?.kind())
}

/// A Key that holds the public half only.
pub fn (k: Key) public_key() -> Result[Key, Error] {
    return public_from_der(k.public_der()?)
}

/// The public key of a SubjectPublicKeyInfo in DER. The bytes must be
/// exactly one such structure, and its one encoding: the library reads
/// some of what DER forbids, a length in a longer form or of
/// indefinite extent, and a key that does not come back as the bytes
/// it was read from is refused.
pub fn public_from_der(der: string) -> Result[Key, Error] {
    if !single(der, 0x30) || der.len() > 0x7FFFFFFF { return Err(Error.Encoding(what: "a SubjectPublicKeyInfo", detail: "")) }
    unsafe {
        var p = ffi.string_data(der)
        let key = Key{ raw: d2i_PUBKEY(nil, &p, ffi.c_long(der.len())), private: false }
        if key.raw == nil { return Err(encoding("a SubjectPublicKeyInfo")) }
        ERR_clear_error()
        if key.public_der()? != der { return Err(Error.Encoding(what: "a SubjectPublicKeyInfo", detail: "it is not in DER")) }
        return Ok(key)
    }
}

/// The private key of DER that is not encrypted: PKCS #8, or the older
/// encoding of its algorithm, PKCS #1 for RSA ("RSA PRIVATE KEY") and
/// SEC 1 for an EC key ("EC PRIVATE KEY"). The bytes must be exactly
/// one such structure.
pub fn private_from_der(der: string) -> Result[Key, Error] {
    if !single(der, 0x30) || der.len() > 0x7FFFFFFF { return Err(Error.Encoding(what: "a private key", detail: "")) }
    unsafe {
        var p = ffi.string_data(der)
        let raw = d2i_AutoPrivateKey(nil, &p, ffi.c_long(der.len()))
        if raw == nil { return Err(encoding("a private key")) }
        ERR_clear_error()
        return Ok(Key{ raw: raw, private: true })
    }
}

fn has_zero(s: string) -> bool {
    for i in 0..s.len() {
        if s[i] == 0 { return true }
    }
    return false
}

/// The private key of an encrypted PKCS #8 structure in DER
/// (EncryptedPrivateKeyInfo), opened with the passphrase.
pub fn private_from_encrypted_der(der: string, passphrase: string) -> Result[Key, Error] {
    if !single(der, 0x30) || der.len() > 0x7FFFFFFF { return Err(Error.Encoding(what: "an encrypted private key", detail: "")) }
    if has_zero(passphrase) || passphrase.len() == 0 { return Err(Error.Passphrase) }
    let pass = ffi.to_cstring(passphrase)
    unsafe {
        let bio = MemBio{ raw: BIO_new_mem_buf(ffi.string_data(der), ffi.c_int(der.len())) }
        if bio.raw == nil { return Err(library("out of memory")) }
        let raw = d2i_PKCS8PrivateKey_bio(bio.raw, nil, nil, pass.ptr())
        if raw == nil {
            ERR_clear_error()
            return Err(Error.Passphrase)
        }
        ERR_clear_error()
        return Ok(Key{ raw: raw, private: true })
    }
}

/// The private key as DER: PKCS #8, not encrypted.
pub fn (k: Key) private_der() -> Result[string, Error] {
    if !k.private { return Err(Error.Input(what: "a public key has no private encoding")) }
    unsafe {
        let bio = MemBio{ raw: BIO_new(BIO_s_mem()) }
        if bio.raw == nil { return Err(library("out of memory")) }
        if i2d_PKCS8PrivateKey_bio(bio.raw, k.raw, nil, nil, ffi.c_int(0), nil, nil) != ffi.c_int(1) {
            return Err(library("encoding the private key"))
        }
        return Ok(bio.take())
    }
}

/// The private key as DER, encrypted under a passphrase: PKCS #8
/// EncryptedPrivateKeyInfo with PBES2, PBKDF2 and AES-256-CBC, the
/// library's defaults for `openssl pkcs8 -topk8`. The passphrase is at
/// least one byte and holds no zero byte.
pub fn (k: Key) private_encrypted_der(passphrase: string) -> Result[string, Error] {
    if !k.private { return Err(Error.Input(what: "a public key has no private encoding")) }
    if has_zero(passphrase) || passphrase.len() == 0 || passphrase.len() > 1024 { return Err(Error.Passphrase) }
    let pass = ffi.to_cstring(passphrase)
    unsafe {
        let bio = MemBio{ raw: BIO_new(BIO_s_mem()) }
        if bio.raw == nil { return Err(library("out of memory")) }
        if i2d_PKCS8PrivateKey_bio(bio.raw, k.raw, EVP_aes_256_cbc(), pass.ptr(), ffi.c_int(passphrase.len()), nil, nil) != ffi.c_int(1) {
            return Err(library("encrypting the private key"))
        }
        return Ok(bio.take())
    }
}

/// The private key of a PEM text: its first block labelled "PRIVATE
/// KEY" (PKCS #8), "ENCRYPTED PRIVATE KEY", which the passphrase
/// opens, "RSA PRIVATE KEY" or "EC PRIVATE KEY". The passphrase is
/// not looked at for a key that is not encrypted.
pub fn private_from_pem(text: string, passphrase: string) -> Result[Key, Error] {
    let blocks = pem.decode_all(text)?
    for b in blocks {
        if b.label == "ENCRYPTED PRIVATE KEY" { return private_from_encrypted_der(b.data, passphrase) }
        if b.label == "PRIVATE KEY" || b.label == "RSA PRIVATE KEY" || b.label == "EC PRIVATE KEY" {
            return private_from_der(b.data)
        }
    }
    return Err(Error.Encoding(what: "a PEM private key", detail: "no PRIVATE KEY block"))
}

/// The public key of a PEM text: its first "PUBLIC KEY" block.
pub fn public_from_pem(text: string) -> Result[Key, Error] {
    let der = pem.find(text, "PUBLIC KEY")? or return Err(Error.Encoding(what: "a PEM public key", detail: "no PUBLIC KEY block"))
    return public_from_der(der)
}

/// The private key as PEM: a "PRIVATE KEY" block, or an "ENCRYPTED
/// PRIVATE KEY" block under the passphrase when it is not empty.
pub fn (k: Key) private_pem(passphrase: string) -> Result[string, Error] {
    if passphrase.len() == 0 { return Ok(pem.encode("PRIVATE KEY", k.private_der()?)?) }
    return Ok(pem.encode("ENCRYPTED PRIVATE KEY", k.private_encrypted_der(passphrase)?)?)
}

/// The public key as PEM: a "PUBLIC KEY" block.
pub fn (k: Key) public_pem() -> Result[string, Error] {
    return Ok(pem.encode("PUBLIC KEY", k.public_der()?)?)
}

// ---------------------------------------------------------------------------
// Making keys

fn keygen(id: int, cmd: int, arg: int, what: string) -> Result[Key, Error] {
    unsafe {
        let ctx = PkeyCtx{ raw: EVP_PKEY_CTX_new_id(ffi.c_int(id), nil) }
        if ctx.raw == nil { return Err(library(what)) }
        if EVP_PKEY_keygen_init(ctx.raw) != ffi.c_int(1) { return Err(library(what)) }
        if EVP_PKEY_CTX_ctrl(ctx.raw, ffi.c_int(id), ffi.c_int(-1), ffi.c_int(cmd), ffi.c_int(arg), nil) <= ffi.c_int(0) {
            return Err(library(what))
        }
        var raw: *mut EVP_PKEY = nil
        if EVP_PKEY_keygen(ctx.raw, &raw) != ffi.c_int(1) || raw == nil { return Err(library(what)) }
        return Ok(Key{ raw: raw, private: true })
    }
}

/// A fresh RSA key of the given size, with the public exponent 65537.
/// `KeySize` below 2048 bits and above 16384.
pub fn generate_rsa(bits: int) -> Result[Key, Error] {
    if bits < 2048 || bits > 16384 { return Err(Error.KeySize(bits: bits)) }
    return keygen(evp_pkey_rsa, ctrl_rsa_keygen_bits, bits, "generating an RSA key")
}

/// A fresh key on the curve the library numbers `nid`: 415 for P-256,
/// 715 for P-384, 716 for P-521.
pub fn generate_ec(nid: int) -> Result[Key, Error] {
    return keygen(evp_pkey_ec, ctrl_ec_paramgen_curve_nid, nid, "generating an EC key")
}

// ---------------------------------------------------------------------------
// Signing

/// How RSA pads a signature. PKCS #1 v1.5 has no parameters.
pub struct Pss {
    /// The length of the salt in bytes, or -1 for the length of the
    /// digest, which is what nearly everything uses.
    pub salt_length: int
    /// The name of the hash of the mask generation function MGF1, or
    /// "" for the hash that signs.
    pub mgf1_hash: string
}

fn digest(name: string) -> Result[*EVP_MD, Error] {
    if has_zero(name) || name.len() == 0 { return Err(Error.Hash(name: name.copy())) }
    let c = ffi.to_cstring(name)
    unsafe {
        let md = EVP_get_digestbyname(c.ptr())
        if md == nil {
            ERR_clear_error()
            return Err(Error.Hash(name: name.copy()))
        }
        return Ok(md)
    }
}

fn set_pss(pctx: *mut EVP_PKEY_CTX, pss: Pss) -> Result[(), Error] {
    unsafe {
        if EVP_PKEY_CTX_ctrl(pctx, ffi.c_int(-1), ffi.c_int(-1), ffi.c_int(ctrl_rsa_padding), ffi.c_int(rsa_pkcs1_pss_padding), nil) <= ffi.c_int(0) {
            return Err(library("choosing PSS"))
        }
        if pss.salt_length < -1 { return Err(Error.Input(what: "a salt length below zero")) }
        if EVP_PKEY_CTX_ctrl(pctx, ffi.c_int(-1), ffi.c_int(-1), ffi.c_int(ctrl_rsa_pss_saltlen), ffi.c_int(pss.salt_length), nil) <= ffi.c_int(0) {
            return Err(library("setting the salt length"))
        }
        if pss.mgf1_hash.len() > 0 {
            let md = digest(pss.mgf1_hash)?
            if EVP_PKEY_CTX_ctrl(pctx, ffi.c_int(-1), ffi.c_int(-1), ffi.c_int(ctrl_rsa_mgf1_md), ffi.c_int(0), ffi.as_void[EVP_MD](md)) <= ffi.c_int(0) {
                return Err(library("setting the MGF1 hash"))
            }
        }
    }
    return Ok(())
}

/// The signature of msg under a private key, hashed with the hash the
/// library knows by `hash` ("sha256", "sha384", "sha512", "sha3-256"):
/// for an RSA key PKCS #1 v1.5, or PSS when `pss` is given; for an EC
/// key ECDSA, as the DER of its two numbers.
pub fn (k: Key) sign(hash: string, msg: string, pss: Option[Pss]) -> Result[string, Error] {
    if !k.private { return Err(Error.Input(what: "signing takes a private key")) }
    let md = digest(hash)?
    unsafe {
        let ctx = MdCtx{ raw: EVP_MD_CTX_new() }
        if ctx.raw == nil { return Err(library("out of memory")) }
        var pctx: *mut EVP_PKEY_CTX = nil
        if EVP_DigestSignInit(ctx.raw, &pctx, md, nil, k.raw) != ffi.c_int(1) { return Err(library("starting a signature")) }
        if let Some(p) = pss { set_pss(pctx, p)? }
        var n = ffi.c_size_t(0)
        if EVP_DigestSign(ctx.raw, nil, &n, ffi.string_data(msg), ffi.c_size_t(msg.len())) != ffi.c_int(1) {
            return Err(library("signing"))
        }
        let b = buf(size(n))?
        if EVP_DigestSign(ctx.raw, b.p, &n, ffi.string_data(msg), ffi.c_size_t(msg.len())) != ffi.c_int(1) {
            return Err(library("signing"))
        }
        return Ok(ffi.string_from(b.p, size(n)))
    }
}

/// Whether sig is the signature of msg under the key, with the same
/// choices as `sign`. A signature that does not verify, malformed or
/// not, is Ok(false); an Err is a hash the library does not know or a
/// key that cannot verify. With PSS the salt must have the length
/// given: the library's own default would take any.
pub fn (k: Key) verify(hash: string, msg: string, sig: string, pss: Option[Pss]) -> Result[bool, Error] {
    let md = digest(hash)?
    unsafe {
        let ctx = MdCtx{ raw: EVP_MD_CTX_new() }
        if ctx.raw == nil { return Err(library("out of memory")) }
        var pctx: *mut EVP_PKEY_CTX = nil
        if EVP_DigestVerifyInit(ctx.raw, &pctx, md, nil, k.raw) != ffi.c_int(1) { return Err(library("starting a verification")) }
        if let Some(p) = pss { set_pss(pctx, p)? }
        let rc = EVP_DigestVerify(ctx.raw, ffi.string_data(sig), ffi.c_size_t(sig.len()), ffi.string_data(msg), ffi.c_size_t(msg.len()))
        ERR_clear_error()
        return Ok(rc == ffi.c_int(1))
    }
}

// ---------------------------------------------------------------------------
// RSA encryption (OAEP)

fn oaep(k: Key, hash: string, mgf1_hash: string, label: string, encrypt: bool) -> Result[PkeyCtx, Error] {
    let md = digest(hash)?
    let mgf = digest(if mgf1_hash.len() == 0 { hash } else { mgf1_hash })?
    unsafe {
        let ctx = PkeyCtx{ raw: EVP_PKEY_CTX_new(k.raw, nil) }
        if ctx.raw == nil { return Err(library("out of memory")) }
        let rc = if encrypt { EVP_PKEY_encrypt_init(ctx.raw) } else { EVP_PKEY_decrypt_init(ctx.raw) }
        if rc != ffi.c_int(1) { return Err(library("starting RSA-OAEP")) }
        if EVP_PKEY_CTX_ctrl(ctx.raw, ffi.c_int(-1), ffi.c_int(-1), ffi.c_int(ctrl_rsa_padding), ffi.c_int(rsa_pkcs1_oaep_padding), nil) <= ffi.c_int(0) {
            return Err(library("choosing OAEP"))
        }
        if EVP_PKEY_CTX_ctrl(ctx.raw, ffi.c_int(-1), ffi.c_int(-1), ffi.c_int(ctrl_rsa_oaep_md), ffi.c_int(0), ffi.as_void[EVP_MD](md)) <= ffi.c_int(0) {
            return Err(library("setting the OAEP hash"))
        }
        if EVP_PKEY_CTX_ctrl(ctx.raw, ffi.c_int(-1), ffi.c_int(-1), ffi.c_int(ctrl_rsa_mgf1_md), ffi.c_int(0), ffi.as_void[EVP_MD](mgf)) <= ffi.c_int(0) {
            return Err(library("setting the MGF1 hash"))
        }
        if label.len() > 0 {
            if label.len() > 0x7FFFFFFF { return Err(Error.Input(what: "an OAEP label too long")) }
            // The library takes the copy and frees it.
            let copy = CRYPTO_malloc(ffi.c_size_t(label.len()), ffi.to_cstring("pkey").ptr(), ffi.c_int(0))
            if copy == nil { return Err(library("out of memory")) }
            discard memcpy(copy, ffi.string_data(label), label.len())
            if EVP_PKEY_CTX_set0_rsa_oaep_label(ctx.raw, copy, ffi.c_int(label.len())) <= ffi.c_int(0) {
                // Refused, so still ours.
                CRYPTO_free(copy, ffi.to_cstring("pkey").ptr(), ffi.c_int(0))
                return Err(library("setting the OAEP label"))
            }
        }
        return Ok(ctx)
    }
}

/// msg encrypted to an RSA key with OAEP (RFC 8017 §7.1) under the
/// named hash, an MGF1 hash ("" for the same) and a label, usually
/// empty. The message can be at most the size of the key less twice
/// the digest less two bytes.
pub fn (k: Key) oaep_encrypt(hash: string, mgf1_hash: string, label: string, msg: string) -> Result[string, Error] {
    let ctx = oaep(k, hash, mgf1_hash, label, true)?
    unsafe {
        var n = ffi.c_size_t(0)
        if EVP_PKEY_encrypt(ctx.raw, nil, &n, ffi.string_data(msg), ffi.c_size_t(msg.len())) != ffi.c_int(1) {
            return Err(library("encrypting"))
        }
        let b = buf(size(n))?
        if EVP_PKEY_encrypt(ctx.raw, b.p, &n, ffi.string_data(msg), ffi.c_size_t(msg.len())) != ffi.c_int(1) {
            return Err(library("encrypting"))
        }
        return Ok(ffi.string_from(b.p, size(n)))
    }
}

/// The message of an OAEP ciphertext, with the hash, MGF1 hash and
/// label it was encrypted under. `Decryption`, and nothing more, when
/// it does not decrypt.
pub fn (k: Key) oaep_decrypt(hash: string, mgf1_hash: string, label: string, ciphertext: string) -> Result[string, Error] {
    if !k.private { return Err(Error.Input(what: "decrypting takes a private key")) }
    let ctx = oaep(k, hash, mgf1_hash, label, false)?
    unsafe {
        var n = ffi.c_size_t(0)
        if EVP_PKEY_decrypt(ctx.raw, nil, &n, ffi.string_data(ciphertext), ffi.c_size_t(ciphertext.len())) != ffi.c_int(1) {
            ERR_clear_error()
            return Err(Error.Decryption)
        }
        let b = buf(size(n))?
        if EVP_PKEY_decrypt(ctx.raw, b.p, &n, ffi.string_data(ciphertext), ffi.c_size_t(ciphertext.len())) != ffi.c_int(1) {
            ERR_clear_error()
            return Err(Error.Decryption)
        }
        return Ok(ffi.string_from(b.p, size(n)))
    }
}

// ---------------------------------------------------------------------------
// Key agreement

/// What a private key and a peer's public key of the same kind and
/// curve share: for EC keys, the x coordinate of the shared point. The
/// library checks that the peer's key is a point of the curve.
pub fn (k: Key) derive(peer: Key) -> Result[string, Error] {
    if !k.private { return Err(Error.Input(what: "key agreement takes a private key")) }
    unsafe {
        let ctx = PkeyCtx{ raw: EVP_PKEY_CTX_new(k.raw, nil) }
        if ctx.raw == nil { return Err(library("out of memory")) }
        if EVP_PKEY_derive_init(ctx.raw) != ffi.c_int(1) { return Err(library("starting a key agreement")) }
        if EVP_PKEY_derive_set_peer(ctx.raw, peer.raw) != ffi.c_int(1) { return Err(library("taking the peer's key")) }
        var n = ffi.c_size_t(0)
        if EVP_PKEY_derive(ctx.raw, nil, &n) != ffi.c_int(1) { return Err(library("deriving the shared secret")) }
        let b = buf(size(n))?
        if EVP_PKEY_derive(ctx.raw, b.p, &n) != ffi.c_int(1) { return Err(library("deriving the shared secret")) }
        return Ok(ffi.string_from(b.p, size(n)))
    }
}

// ---------------------------------------------------------------------------
// Elliptic-curve keys, for `ecdsa` and `ecdh`

extern "c" fn EVP_PKEY_check(ctx: *mut EVP_PKEY_CTX) -> ffi.c_int

/// One of the NIST prime curves.
pub enum Curve {
    /// P-256: secp256r1, prime256v1.
    P256
    /// P-384: secp384r1.
    P384
    /// P-521: secp521r1.
    P521
}

/// The name of the curve: "P-256".
pub fn (c: Curve) name() -> string {
    return match c {
        P256 => "P-256"
        P384 => "P-384"
        P521 => "P-521"
    }
}

/// The size in bytes of a coordinate and of a scalar: 32, 48 or 66.
pub fn (c: Curve) size() -> size {
    return match c {
        P256 => 32
        P384 => 48
        P521 => 66
    }
}

// The number the library knows the curve by.
fn (c: Curve) nid() -> int {
    return match c {
        P256 => 415
        P384 => 715
        P521 => 716
    }
}

// The curve's OBJECT IDENTIFIER, as a whole element: 1.2.840.10045.3.1.7,
// 1.3.132.0.34 and 1.3.132.0.35.
fn (c: Curve) oid() -> string {
    return match c {
        P256 => "\x06\x08\x2a\x86\x48\xce\x3d\x03\x01\x07"
        P384 => "\x06\x05\x2b\x81\x04\x00\x22"
        P521 => "\x06\x05\x2b\x81\x04\x00\x23"
    }
}

/// A fresh private key on the curve.
pub fn generate_on(curve: Curve) -> Result[Key, Error] {
    return generate_ec(curve.nid())
}

/// The curve of an EC key; `WrongKey` for a key that is not one, is on
/// another curve, or spells its curve out instead of naming it.
pub fn (k: Key) curve() -> Result[Curve, Error] {
    let s = k.spki()?
    match s.kind() {
        Ec => { }
        _  => return Err(Error.WrongKey(want: "an elliptic-curve key", got: s.kind().name()))
    }
    for c in [Curve.P256, Curve.P384, Curve.P521] {
        if s.parameters == c.oid() { return Ok(c) }
    }
    return Err(Error.WrongKey(want: "a key on P-256, P-384 or P-521", got: "an elliptic-curve key on another curve"))
}

// EVP_PKEY_get1_tls_encodedpoint before 3.0; LibreSSL has neither, and
// there a key that was read in the compressed form has no `point`.
extern "c" fn EVP_PKEY_get1_encoded_public_key(key: *mut EVP_PKEY, out: *mut *ffi.c_void) -> ffi.c_size_t
// OPENSSL_free. One argument in LibreSSL, which ignores the others.
extern "c" fn CRYPTO_free(p: *ffi.c_void, file: *ffi.c_char, line: ffi.c_int)

/// The public point of an EC key in the uncompressed form of SEC 1:
/// 0x04, then x and y, each the size of the curve. A key that was read
/// in the compressed form is expanded by the library.
pub fn (k: Key) point() -> Result[string, Error] {
    let c = k.curve()?
    let s = k.spki()?
    let want = 2 * c.size() + 1
    if s.key.len() == want && s.key[0] == 4 { return Ok(s.key.copy()) }
    unsafe {
        var p: *ffi.c_void = nil
        let n = size(EVP_PKEY_get1_encoded_public_key(k.raw, &p))
        if p == nil || n == 0 { return Err(library("expanding a compressed point")) }
        let out = ffi.string_from(p, n)
        CRYPTO_free(p, ffi.to_cstring("pkey").ptr(), ffi.c_int(0))
        if out.len() != want || out[0] != 4 { return Err(Error.Encoding(what: "an uncompressed point", detail: "")) }
        return Ok(out)
    }
}

/// The public key of a point of the curve in the form of SEC 1,
/// uncompressed (0x04, x, y) or compressed (0x02 or 0x03, x). The
/// library checks that the point is on the curve.
pub fn public_from_point(curve: Curve, point: string) -> Result[Key, Error] {
    let n = curve.size()
    let uncompressed = point.len() == 2 * n + 1 && point[0] == 4
    let compressed = point.len() == n + 1 && (point[0] == 2 || point[0] == 3)
    if !uncompressed && !compressed { return Err(Error.Encoding(what: f"a point of {curve.name()}", detail: "")) }
    let alg = der(0x30, "\x06\x07\x2a\x86\x48\xce\x3d\x02\x01" + curve.oid())
    return public_from_der(der(0x30, alg + der(0x03, "\x00" + point)))
}

/// The compressed form of an uncompressed point: 0x02 or 0x03 by the
/// parity of y, then x. None when the point is not uncompressed.
pub fn compress(point: string) -> Option[string] {
    if point.len() < 3 || point.len() % 2 != 1 || point[0] != 4 { return None }
    let n = (point.len() - 1) / 2
    let lead = if point[point.len() - 1] & 1 == 1 { "\x03" } else { "\x02" }
    return Some(lead + point[1..1 + n])
}

/// Whether the library finds the key sound: for a private EC key, a
/// scalar in range whose public point is the one the key carries.
pub fn (k: Key) check() -> bool {
    unsafe {
        let ctx = PkeyCtx{ raw: EVP_PKEY_CTX_new(k.raw, nil) }
        if ctx.raw == nil {
            ERR_clear_error()
            return false
        }
        let ok = EVP_PKEY_check(ctx.raw) == ffi.c_int(1)
        ERR_clear_error()
        return ok
    }
}

/// The private key of a scalar of the curve, as big-endian bytes of
/// the curve's size: what JOSE calls "d". The public key is computed.
/// A scalar that is zero or not below the order of the curve is
/// refused.
pub fn private_from_scalar(curve: Curve, scalar: string) -> Result[Key, Error] {
    if scalar.len() != curve.size() { return Err(Error.Encoding(what: f"a scalar of {curve.name()}", detail: "")) }
    // ECPrivateKey of RFC 5915, without the optional public key.
    let key = private_from_der(der(0x30, "\x02\x01\x01" + der(0x04, scalar) + der(0xA0, curve.oid())))?
    if !key.check() { return Err(Error.Encoding(what: f"a scalar of {curve.name()}", detail: "out of range")) }
    return Ok(key)
}

fn bad_pkcs8() -> Error {
    return Error.Encoding(what: "a PKCS #8 EC key", detail: "")
}

/// The scalar of a private EC key, as big-endian bytes of the curve's
/// size.
pub fn (k: Key) scalar() -> Result[string, Error] {
    let c = k.curve()?
    let p8 = k.private_der()?
    // PrivateKeyInfo { version, algorithm, OCTET STRING { ECPrivateKey
    // { version, OCTET STRING scalar, ... } } }
    let outer = tlv(p8, 0) or return Err(bad_pkcs8())
    let version = tlv(p8, outer.start) or return Err(bad_pkcs8())
    let alg = tlv(p8, version.end) or return Err(bad_pkcs8())
    let wrapped = tlv(p8, alg.end) or return Err(bad_pkcs8())
    if wrapped.tag != 0x04 { return Err(bad_pkcs8()) }
    let inner = tlv(p8, wrapped.start) or return Err(bad_pkcs8())
    let one = tlv(p8, inner.start) or return Err(bad_pkcs8())
    let d = tlv(p8, one.end) or return Err(bad_pkcs8())
    if inner.tag != 0x30 || d.tag != 0x04 || d.end - d.start > c.size() { return Err(bad_pkcs8()) }
    // Left-padded: the scalar is of the curve's size whatever its value.
    var sb = strbuf()
    for _ in 0..c.size() - (d.end - d.start) { sb.push_byte(0) }
    sb.push(p8[d.start..d.end])
    return Ok(sb.into_string())
}

/// The fixed-width form of an ECDSA signature, r then s, each the
/// size of the curve, as JOSE and WebCrypto carry one, from its DER
/// form, which X.509 and TLS carry. None when the bytes are not the
/// DER of two positive integers that fit the curve, written the one
/// way DER allows.
pub fn signature_to_raw(curve: Curve, sig: string) -> Option[string] {
    let n = curve.size()
    let outer = tlv(sig, 0)?
    if outer.tag != 0x30 || outer.end != sig.len() { return None }
    var out = strbuf()
    var at = outer.start
    for _ in 0..2 {
        let t = tlv(sig, at)?
        if t.tag != 0x02 || t.end > outer.end || t.start == t.end { return None }
        var from = t.start
        // Not negative, and no zero in front that the sign does not need.
        if sig[from] & 0x80 != 0 { return None }
        if sig[from] == 0 && t.end - from > 1 {
            if sig[from + 1] & 0x80 == 0 { return None }
            from += 1
        }
        if t.end - from > n { return None }
        for _ in 0..n - (t.end - from) { out.push_byte(0) }
        out.push(sig[from..t.end])
        at = t.end
    }
    if at != outer.end { return None }
    return Some(out.into_string())
}

/// The DER form of an ECDSA signature from its fixed-width form. None
/// when the bytes are not two numbers of the curve's size.
pub fn signature_to_der(curve: Curve, sig: string) -> Option[string] {
    let n = curve.size()
    if sig.len() != 2 * n { return None }
    var body = strbuf()
    for half in 0..size(2) {
        var from = half * n
        let end = from + n
        while from + 1 < end && sig[from] == 0 { from += 1 }
        let lead = if sig[from] & 0x80 != 0 { "\x00" } else { "" }
        body.push(der(0x02, lead + sig[from..end]))
    }
    return Some(der(0x30, body.into_string()))
}
