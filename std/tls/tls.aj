// TLS over a net.Conn, as a binding to the system's OpenSSL: the
// protocol is the library's, this package is the ownership, the
// scheduling and the errors around it. A program that imports it links
// libssl and libcrypto; one that does not, does not.
//
//   let conn = tls.dial("example.com:443", tls.config())?
//   let l = tls.listen(":8443", tls.server_config("cert.pem", "key.pem"))?
//   let c = tls.client(net.dial(addr)?, cfg, "example.com")?
//
// A client verifies the server's chain against the roots and its name
// against the certificate, always, unless the Config says
// insecure_skip_verify. A Conn is an io.Reader and an io.Writer; the
// end of the stream is the peer's close_notify, and a connection that
// ends without one is an error, not an end. The library never touches
// the socket: it reads and writes memory, and the bytes move through
// net.Conn, so a task waiting for the peer parks like any other and
// the connection's stop channel cancels a handshake or a read.
//
// Written against OpenSSL 3.x. The few places where 1.1.1 or LibreSSL
// differ are marked where the C functions are declared.

import "context"
import "ffi"
import "io"
import "net"
import "strings"

link "ssl"
link "crypto"

// ---------------------------------------------------------------------------
// The C side. Types the library keeps opaque are empty here and only
// ever met through pointers.

@c struct SSL_METHOD { }
@c struct SSL_CTX { }
@c struct SSL { }
@c struct SSL_CIPHER { }
@c struct BIO_METHOD { }
@c struct BIO { }
@c struct X509 { }
@c struct X509_NAME { }
@c struct X509_VERIFY_PARAM { }
@c struct ASN1_TIME { }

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

extern "c" fn TLS_client_method() -> *SSL_METHOD
extern "c" fn TLS_server_method() -> *SSL_METHOD
extern "c" fn SSL_CTX_new(method: *SSL_METHOD) -> *mut SSL_CTX
extern "c" fn SSL_CTX_free(ctx: *mut SSL_CTX)
// SSL_CTX_set_min_proto_version is a macro over this in OpenSSL and a
// function in LibreSSL, which also takes the control.
extern "c" fn SSL_CTX_ctrl(ctx: *mut SSL_CTX, cmd: ffi.c_int, larg: ffi.c_long, parg: *ffi.c_void) -> ffi.c_long
// uint64_t since 3.0, unsigned long in 1.1.1: the same on LP64. A macro
// over SSL_CTX_ctrl(ctx, SSL_CTRL_OPTIONS = 32, ...) in LibreSSL.
extern "c" fn SSL_CTX_set_options(ctx: *mut SSL_CTX, options: u64) -> u64
extern "c" fn SSL_CTX_set_default_verify_paths(ctx: *mut SSL_CTX) -> ffi.c_int
extern "c" fn SSL_CTX_load_verify_locations(ctx: *mut SSL_CTX, file: *ffi.c_char, dir: *ffi.c_char) -> ffi.c_int
extern "c" fn SSL_CTX_use_certificate_chain_file(ctx: *mut SSL_CTX, file: *ffi.c_char) -> ffi.c_int
extern "c" fn SSL_CTX_use_PrivateKey_file(ctx: *mut SSL_CTX, file: *ffi.c_char, kind: ffi.c_int) -> ffi.c_int
extern "c" fn SSL_CTX_check_private_key(ctx: *mut SSL_CTX) -> ffi.c_int
extern "c" fn SSL_CTX_set_verify(ctx: *mut SSL_CTX, mode: ffi.c_int, callback: *ffi.c_void)
extern "c" fn SSL_CTX_set_session_id_context(ctx: *mut SSL_CTX, sid: *ffi.c_void, len: ffi.c_uint) -> ffi.c_int
// Returns 0 when it worked, unlike its neighbours.
extern "c" fn SSL_CTX_set_alpn_protos(ctx: *mut SSL_CTX, protos: *ffi.c_void, len: ffi.c_uint) -> ffi.c_int
extern "c" fn SSL_CTX_set_alpn_select_cb(ctx: *mut SSL_CTX, cb: extern "c" fn(*SSL, *ffi.c_void, *ffi.c_void, *ffi.c_void, ffi.c_uint, *ffi.c_void) -> ffi.c_int, arg: *ffi.c_void)
extern "c" fn SSL_select_next_proto(out: *ffi.c_void, outlen: *ffi.c_void, server: *ffi.c_void, server_len: ffi.c_uint, client: *ffi.c_void, client_len: ffi.c_uint) -> ffi.c_int

extern "c" fn SSL_new(ctx: *mut SSL_CTX) -> *mut SSL
extern "c" fn SSL_free(ssl: *mut SSL)
extern "c" fn SSL_set_bio(ssl: *mut SSL, rbio: *mut BIO, wbio: *mut BIO)
extern "c" fn SSL_set_connect_state(ssl: *mut SSL)
extern "c" fn SSL_set_accept_state(ssl: *mut SSL)
// SSL_set_tlsext_host_name is a macro over this.
extern "c" fn SSL_ctrl(ssl: *mut SSL, cmd: ffi.c_int, larg: ffi.c_long, parg: *ffi.c_void) -> ffi.c_long
extern "c" fn SSL_set1_host(ssl: *mut SSL, name: *ffi.c_char) -> ffi.c_int
extern "c" fn SSL_set_hostflags(ssl: *mut SSL, flags: ffi.c_uint)
extern "c" fn SSL_get0_param(ssl: *mut SSL) -> *mut X509_VERIFY_PARAM
extern "c" fn X509_VERIFY_PARAM_set1_ip_asc(param: *mut X509_VERIFY_PARAM, ip: *ffi.c_char) -> ffi.c_int
extern "c" fn SSL_do_handshake(ssl: *mut SSL) -> ffi.c_int
extern "c" fn SSL_read(ssl: *mut SSL, buf: *ffi.c_void, n: ffi.c_int) -> ffi.c_int
extern "c" fn SSL_write(ssl: *mut SSL, buf: *ffi.c_void, n: ffi.c_int) -> ffi.c_int
extern "c" fn SSL_shutdown(ssl: *mut SSL) -> ffi.c_int
extern "c" fn SSL_get_error(ssl: *mut SSL, rc: ffi.c_int) -> ffi.c_int
extern "c" fn SSL_key_update(ssl: *mut SSL, kind: ffi.c_int) -> ffi.c_int
extern "c" fn SSL_get_verify_result(ssl: *mut SSL) -> ffi.c_long
extern "c" fn X509_verify_cert_error_string(code: ffi.c_long) -> *ffi.c_char
extern "c" fn SSL_get_version(ssl: *mut SSL) -> *ffi.c_char
extern "c" fn SSL_get_current_cipher(ssl: *mut SSL) -> *SSL_CIPHER
extern "c" fn SSL_CIPHER_get_name(cipher: *SSL_CIPHER) -> *ffi.c_char
extern "c" fn SSL_get0_alpn_selected(ssl: *mut SSL, data: *mut *ffi.c_void, len: *mut ffi.c_uint)
// SSL_get_peer_certificate before 3.0 and in LibreSSL.
extern "c" fn SSL_get1_peer_certificate(ssl: *mut SSL) -> *mut X509
extern "c" fn X509_free(cert: *mut X509)

extern "c" fn BIO_s_mem() -> *BIO_METHOD
extern "c" fn BIO_new(method: *BIO_METHOD) -> *mut BIO
extern "c" fn BIO_free(bio: *mut BIO) -> ffi.c_int
extern "c" fn BIO_read(bio: *mut BIO, buf: *ffi.c_void, n: ffi.c_int) -> ffi.c_int
extern "c" fn BIO_write(bio: *mut BIO, buf: *ffi.c_void, n: ffi.c_int) -> ffi.c_int
extern "c" fn BIO_ctrl_pending(bio: *mut BIO) -> ffi.c_size_t

extern "c" fn ERR_get_error() -> ffi.c_ulong
extern "c" fn ERR_error_string_n(code: ffi.c_ulong, buf: *mut ffi.c_char, len: ffi.c_size_t)
extern "c" fn ERR_clear_error()

extern "c" fn X509_get_subject_name(cert: *mut X509) -> *X509_NAME
extern "c" fn X509_get_issuer_name(cert: *mut X509) -> *X509_NAME
extern "c" fn X509_NAME_print_ex(out: *mut BIO, name: *X509_NAME, indent: ffi.c_int, flags: ffi.c_ulong) -> ffi.c_int
extern "c" fn X509_get0_notBefore(cert: *mut X509) -> *ASN1_TIME
extern "c" fn X509_get0_notAfter(cert: *mut X509) -> *ASN1_TIME
extern "c" fn ASN1_TIME_to_tm(t: *ASN1_TIME, tm: *mut Tm) -> ffi.c_int
extern "c" fn X509_get_ext_d2i(cert: *mut X509, nid: ffi.c_int, crit: *ffi.c_void, idx: *ffi.c_void) -> *ffi.c_void
// sk_num and sk_value in LibreSSL.
extern "c" fn OPENSSL_sk_num(stack: *ffi.c_void) -> ffi.c_int
extern "c" fn OPENSSL_sk_value(stack: *ffi.c_void, i: ffi.c_int) -> *ffi.c_void
extern "c" fn GENERAL_NAME_get0_value(name: *ffi.c_void, kind: *mut ffi.c_int) -> *ffi.c_void
extern "c" fn GENERAL_NAMES_free(names: *ffi.c_void)
extern "c" fn ASN1_STRING_get0_data(s: *ffi.c_void) -> *ffi.c_void
extern "c" fn ASN1_STRING_length(s: *ffi.c_void) -> ffi.c_int

extern "c" fn malloc(n: size) -> *ffi.c_void
extern "c" fn free(p: *ffi.c_void)
extern "c" fn strlen(s: *ffi.c_void) -> ffi.c_size_t

let ssl_error_ssl = 1
let ssl_error_want_read = 2
let ssl_error_want_write = 3
let ssl_error_syscall = 5
let ssl_error_zero_return = 6

let ssl_verify_none = 0
let ssl_verify_peer = 1
let ssl_verify_fail_if_no_peer_cert = 2

let ssl_ctrl_set_tlsext_hostname = 55
let ssl_ctrl_set_min_proto_version = 123
let ssl_filetype_pem = 1
let ssl_key_update_requested = 1
// Renegotiation is refused: TLS 1.3 has none, and in 1.2 it is only
// ever a way in.
let ssl_op_no_renegotiation: u64 = 0x40000000
let x509_check_flag_no_partial_wildcards = 4
// XN_FLAG_RFC2253: a name as "CN=host,O=org", most specific first.
let xn_flag_rfc2253 = 0x1110317
let nid_subject_alt_name = 85
let gen_dns = 2
let gen_ipadd = 7
let openssl_npn_negotiated = 1
let ssl_tlsext_err_ok = 0
let ssl_tlsext_err_alert_fatal = 2

// One TLS record carries at most 16384 bytes; the scratch buffer holds
// two, so one read of the socket's side drains a full record with its
// framing.
let record_max: size = 16384
let scratch_size: size = 32768

// ---------------------------------------------------------------------------
// Errors

/// Why a TLS operation failed.
pub enum Error {
    /// The socket under the connection failed, or its stop channel ended
    /// a wait (io.Error.Cancelled).
    Io(err: io.Error)
    /// The peer ended the session cleanly, with a close_notify, where
    /// more was required: in the middle of a handshake.
    Closed
    /// The connection ended without a close_notify, or was reset: the
    /// peer went away, or someone cut the stream. What was read before
    /// it may be incomplete.
    Truncated
    /// The peer's certificate was refused: reason is the library's text,
    /// "certificate has expired", "hostname mismatch", "self-signed
    /// certificate", "unable to get local issuer certificate".
    Certificate(reason: string)
    /// The handshake or the record layer failed: detail is the library's
    /// error queue, oldest first, such as "error:0A00010B:SSL
    /// routines::wrong version number".
    Protocol(detail: string)
    /// The Config cannot be used: a file that does not load, a key that
    /// does not match its certificate, no name to verify. detail says
    /// which, with the library's text when it has one.
    Config(detail: string)
}

/// The error as one line starting with "tls: ".
pub fn (e: Error) message() -> string {
    return match e {
        Io(err)             => f"tls: {err.message()}"
        Closed              => "tls: closed by the peer"
        Truncated           => "tls: connection ended without close_notify"
        Certificate(reason) => f"tls: certificate verification failed: {reason}"
        Protocol(detail)    => f"tls: {detail}"
        Config(detail)      => f"tls: configuration: {detail}"
    }
}

/// Whether the error is a stop channel's doing.
pub fn (e: Error) is_cancelled() -> bool {
    return match e {
        Io(err) => match err {
            Cancelled => true
            _         => false
        }
        _       => false
    }
}

/// Whether the error is the socket's and temporary, as
/// io.Error.is_temporary says: a loop that accepts pauses and goes on.
pub fn (e: Error) is_temporary() -> bool {
    return match e {
        Io(err) => err.is_temporary()
        _       => false
    }
}

// The error as io's interfaces can carry it; last_error() keeps the
// rest.
fn (e: Error) as_io() -> io.Error {
    return match e {
        Io(err)   => err.copy()
        Truncated => io.Error.Other(code: econnreset)
        _         => io.Error.Other(code: eproto)
    }
}

// The library's error queue as text, oldest first, leaving it empty.
// The queue belongs to the worker thread and a task changes threads
// when it parks, so this runs right after the call that failed, before
// anything that can wait.
fn drain_errors() -> string {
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

fn config_error(what: string) -> Error {
    let detail = drain_errors()
    if detail.len() == 0 { return Error.Config(detail: what.copy()) }
    return Error.Config(detail: f"{what}: {detail}")
}

// ---------------------------------------------------------------------------
// Owned handles: each frees what it holds, once, when dropped.

// An SSL_CTX. The library locks what it shares, so a configured one
// may be used from any task.
@shareable
struct SslCtx {
    raw: *mut SSL_CTX
}

fn (c: own SslCtx) drop() {
    unsafe {
        if c.raw != nil { SSL_CTX_free(c.raw) }
    }
}

// A memory BIO not yet given to an SSL.
struct MemBio {
    raw: *mut BIO
}

fn mem_bio() -> Option[MemBio] {
    unsafe {
        let p = BIO_new(BIO_s_mem())
        if p == nil { return None }
        return Some(MemBio{ raw: p })
    }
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
        var buf = [256]u8{}
        loop {
            let n = BIO_read(b.raw, ffi.as_void[u8](&buf[0]), 256)
            if n <= ffi.c_int(0) { break }
            out.push(ffi.string_from(ffi.as_void[u8](&buf[0]), size(n)))
        }
    }
    return out.into_string()
}

// An SSL and the two memory BIOs it owns: the library reads the
// peer's records from rbio and leaves its own in wbio. It may move
// between tasks; nothing lets two use it at once.
@shareable
struct Ssl {
    raw: *mut SSL
    rbio: *mut BIO
    wbio: *mut BIO
}

fn (s: own Ssl) drop() {
    unsafe {
        // Frees both BIOs with it.
        if s.raw != nil { SSL_free(s.raw) }
    }
}

fn new_ssl(ctx: SslCtx) -> Result[Ssl, Error] {
    var rbio = mem_bio() or return Err(config_error("out of memory"))
    var wbio = mem_bio() or return Err(config_error("out of memory"))
    unsafe {
        let p = SSL_new(ctx.raw)
        if p == nil { return Err(config_error("creating the session")) }
        // The SSL owns the BIOs from here on.
        let r = rbio.raw
        let w = wbio.raw
        rbio.raw = nil
        wbio.raw = nil
        SSL_set_bio(p, r, w)
        return Ok(Ssl{ raw: p, rbio: r, wbio: w })
    }
}

// The peer's certificate, counted by the library.
struct Cert {
    raw: *mut X509
}

fn (c: own Cert) drop() {
    unsafe {
        if c.raw != nil { X509_free(c.raw) }
    }
}

// A decoded subjectAltName extension.
struct AltNames {
    raw: *ffi.c_void
}

fn (n: own AltNames) drop() {
    unsafe {
        if n.raw != nil { GENERAL_NAMES_free(n.raw) }
    }
}

// C memory the library decrypts into and encrypted records pass
// through.
@shareable
struct Scratch {
    p: *ffi.c_void
}

fn scratch() -> Option[Scratch] {
    unsafe {
        let p = malloc(scratch_size)
        if p == nil { return None }
        return Some(Scratch{ p: p })
    }
}

fn (s: own Scratch) drop() {
    unsafe { free(s.p) }
}

// ---------------------------------------------------------------------------
// Configuration

/// A protocol version.
pub enum Version {
    /// TLS 1.0. The system's library may refuse it whatever is asked.
    Tls10
    /// TLS 1.1. The system's library may refuse it whatever is asked.
    Tls11
    /// TLS 1.2.
    Tls12
    /// TLS 1.3.
    Tls13
}

fn (v: Version) wire() -> int {
    return match v {
        Tls10 => 0x0301
        Tls11 => 0x0302
        Tls12 => 0x0303
        Tls13 => 0x0304
    }
}

/// What a client or a server needs to know before a handshake. config()
/// and server_config() give the defaults; set fields from there.
pub struct Config {
    /// A PEM file of the certificate authorities to trust; "" for none.
    pub roots_file: string
    /// A directory of them, hashed as `openssl rehash` leaves it; "" for
    /// none. With neither a file nor a directory the system's default
    /// store is used; with either, only what they hold.
    pub roots_dir: string
    /// A PEM file with this side's certificate, then the chain above it;
    /// "" for none, which only a client may say.
    pub cert_file: string
    /// The PEM file with the private key of cert_file.
    pub key_file: string
    /// The lowest protocol version accepted; Tls12 by default.
    pub min_version: Version
    /// The application protocols, most wanted first: a client offers
    /// them, a server picks the first of its own that the client offers
    /// and refuses a client that offers none of them. Empty for no ALPN.
    pub alpn: List[string]
    /// The name a client verifies and sends, when the call names none:
    /// dial takes it from here before the address.
    pub server_name: string
    /// A server asks for a client certificate and refuses a client
    /// without one that the roots vouch for.
    pub require_client_cert: bool
    /// DO NOT set outside tests. The peer's certificate is not verified
    /// at all: not its chain, not its name, not its dates. Anyone on the
    /// path can be the peer.
    pub insecure_skip_verify: bool
}

/// A client's defaults: the system's roots, TLS 1.2 or later,
/// verification on.
pub fn config() -> Config {
    return Config{
        roots_file: "",
        roots_dir: "",
        cert_file: "",
        key_file: "",
        min_version: Version.Tls12,
        alpn: List[string](),
        server_name: "",
        require_client_cert: false,
        insecure_skip_verify: false,
    }
}

/// A server's defaults with its certificate chain and key, both PEM
/// files.
pub fn server_config(cert_file: string, key_file: string) -> Config {
    var c = config()
    c.cert_file = cert_file.copy()
    c.key_file = key_file.copy()
    return c
}

// The protocols in the form the wire and the library want: each name
// behind its length.
fn alpn_wire(names: List[string]) -> Result[string, Error] {
    var sb = strbuf()
    for name in names {
        if name.len() == 0 || name.len() > 255 { return Err(Error.Config(detail: f"ALPN protocol of {name.len()} bytes")) }
        for i in 0..name.len() {
            if name[i] == 0 { return Err(Error.Config(detail: "ALPN protocol with a NUL in it")) }
        }
        sb.push_byte(u8(name.len()))
        sb.push(name)
    }
    return Ok(sb.into_string())
}

// The library calls this in a server's handshake with the client's
// protocols; arg is the server's own list, NUL-terminated, which the
// Context keeps alive.
fn select_alpn(ssl: *SSL, out: *ffi.c_void, outlen: *ffi.c_void, offered: *ffi.c_void, offered_len: ffi.c_uint, arg: *ffi.c_void) -> ffi.c_int {
    unsafe {
        let n = ffi.c_uint(strlen(arg))
        if SSL_select_next_proto(out, outlen, arg, n, offered, offered_len) == ffi.c_int(openssl_npn_negotiated) {
            return ffi.c_int(ssl_tlsext_err_ok)
        }
        return ffi.c_int(ssl_tlsext_err_alert_fatal)
    }
}

// What every connection of a Context shares.
@shareable
struct Shared {
    ctx: SslCtx
    // A server's protocols in wire form; C reads it during handshakes.
    alpn: ffi.cstring
    server: bool
    verify: bool
}

/// A Config made ready: the roots, the certificate and the key loaded
/// once, for any number of connections. A Context copies and crosses
/// tasks; every copy is the same context.
pub struct Context {
    inner: ref Shared
}

fn build(config: Config, server: bool) -> Result[Context, Error] {
    let wire = alpn_wire(config.alpn)?
    let alpn = ffi.to_cstring(wire)
    var verify = !config.insecure_skip_verify
    if server { verify = config.require_client_cert }
    if server && config.cert_file.len() == 0 { return Err(Error.Config(detail: "a server needs a certificate")) }
    if (config.cert_file.len() == 0) != (config.key_file.len() == 0) {
        return Err(Error.Config(detail: "a certificate and its key go together"))
    }
    let roots_file = ffi.to_cstring(config.roots_file)
    let roots_dir = ffi.to_cstring(config.roots_dir)
    let cert_file = ffi.to_cstring(config.cert_file)
    let key_file = ffi.to_cstring(config.key_file)
    unsafe {
        ERR_clear_error()
        let raw = SSL_CTX_new(if server { TLS_server_method() } else { TLS_client_method() })
        if raw == nil { return Err(config_error("creating the context")) }
        let ctx = SslCtx{ raw: raw }
        if SSL_CTX_ctrl(raw, ffi.c_int(ssl_ctrl_set_min_proto_version), ffi.c_long(config.min_version.wire()), nil) != ffi.c_long(1) {
            return Err(config_error("setting the minimum version"))
        }
        discard SSL_CTX_set_options(raw, ssl_op_no_renegotiation)
        if config.roots_file.len() == 0 && config.roots_dir.len() == 0 {
            if !load_system_roots(raw) { return Err(config_error("loading the system's roots")) }
        } else {
            var file: *ffi.c_char = nil
            var dir: *ffi.c_char = nil
            if config.roots_file.len() > 0 { file = roots_file.ptr() }
            if config.roots_dir.len() > 0 { dir = roots_dir.ptr() }
            if SSL_CTX_load_verify_locations(raw, file, dir) != ffi.c_int(1) {
                return Err(config_error(f"loading the roots {config.roots_file}{config.roots_dir}"))
            }
        }
        if config.cert_file.len() > 0 {
            if SSL_CTX_use_certificate_chain_file(raw, cert_file.ptr()) != ffi.c_int(1) {
                return Err(config_error(f"loading the certificate {config.cert_file}"))
            }
            if SSL_CTX_use_PrivateKey_file(raw, key_file.ptr(), ffi.c_int(ssl_filetype_pem)) != ffi.c_int(1) {
                return Err(config_error(f"loading the key {config.key_file}"))
            }
            if SSL_CTX_check_private_key(raw) != ffi.c_int(1) {
                return Err(config_error(f"the key {config.key_file} is not the certificate's"))
            }
        }
        var mode = ssl_verify_none
        if verify { mode = ssl_verify_peer }
        if server && verify { mode = ssl_verify_peer | ssl_verify_fail_if_no_peer_cert }
        SSL_CTX_set_verify(raw, ffi.c_int(mode), nil)
        if server {
            // A server that verifies clients must name its sessions, or
            // the library refuses to resume them.
            let sid = "aljuna"
            if SSL_CTX_set_session_id_context(raw, ffi.string_data(sid), ffi.c_uint(sid.len())) != ffi.c_int(1) {
                return Err(config_error("naming the sessions"))
            }
            if wire.len() > 0 {
                SSL_CTX_set_alpn_select_cb(raw, select_alpn, ffi.as_void[ffi.c_char](alpn.ptr()))
            }
        } else if wire.len() > 0 {
            if SSL_CTX_set_alpn_protos(raw, ffi.string_data(wire), ffi.c_uint(wire.len())) != ffi.c_int(0) {
                return Err(config_error("setting the ALPN protocols"))
            }
        }
        return Ok(Context{ inner: ref Shared{ ctx: ctx, alpn: alpn, server: server, verify: verify } })
    }
}

/// A Config made ready for clients.
pub fn client_context(config: Config) -> Result[Context, Error] {
    return build(config, false)
}

/// A Config made ready for a server: it must name a certificate and
/// its key.
pub fn server_context(config: Config) -> Result[Context, Error] {
    return build(config, true)
}

// ---------------------------------------------------------------------------
// Connections

/// A TLS session over a TCP connection; both end when it is dropped.
/// Dropping does not say goodbye: the peer sees a truncated stream
/// unless close() ran. One task uses a Conn at a time; it may be moved
/// to another.
pub struct Conn {
    ssl: Ssl
    conn: net.Conn
    // Keeps what C reads during a handshake alive.
    ctx: Context
    buf: Scratch
    shaken: bool
    eof: bool
    // Why the session is dead, once it is.
    err: Option[Error]
    // Why nothing more can be sent, though what the peer sent may still
    // be read: a record was lost on its way out.
    werr: Option[Error]
}

// Whether a name is an address: an IPv6 one holds a colon, an IPv4
// one is digits and dots. An address is verified against the
// certificate's IP addresses and is not sent as a server name.
fn is_ip(name: string) -> bool {
    if strings.contains(name, ":") { return true }
    if name.len() == 0 { return false }
    for i in 0..name.len() {
        let b = name[i]
        if !(b >= '0' && b <= '9') && b != '.' { return false }
    }
    return true
}

// The name as the certificate is asked about it: an IPv6 address
// comes out of the brackets a URL or a "host:port" keeps it in.
fn bare_name(name: string) -> string {
    if name.len() >= 2 && name[0] == '[' && name[name.len() - 1] == ']' && strings.contains(name, ":") {
        return name[1..name.len() - 1].copy()
    }
    return name.copy()
}

fn attach(ctx: Context, conn: own net.Conn, given_name: string) -> Result[Conn, Error] {
    let server_name = bare_name(given_name)
    let ssl = new_ssl(ctx.inner.ctx)?
    let buf = scratch() or return Err(Error.Config(detail: "out of memory"))
    if ctx.inner.server {
        unsafe { SSL_set_accept_state(ssl.raw) }
    } else {
        if ctx.inner.verify && server_name.len() == 0 {
            return Err(Error.Config(detail: "no server name to verify the certificate against"))
        }
        for i in 0..server_name.len() {
            if server_name[i] == 0 { return Err(Error.Config(detail: "server name with a NUL in it")) }
        }
        let name = ffi.to_cstring(server_name)
        unsafe {
            SSL_set_connect_state(ssl.raw)
            if server_name.len() > 0 && is_ip(server_name) {
                // An address is matched against the certificate's IP
                // names and is not sent as a server name (RFC 6066).
                // SSL_set1_host does this itself since 3.0; before, it
                // would look for the address among the DNS names.
                if ctx.inner.verify && X509_VERIFY_PARAM_set1_ip_asc(SSL_get0_param(ssl.raw), name.ptr()) != ffi.c_int(1) {
                    return Err(config_error(f"server address {server_name}"))
                }
            } else if server_name.len() > 0 {
                if SSL_ctrl(ssl.raw, ffi.c_int(ssl_ctrl_set_tlsext_hostname), ffi.c_long(0), ffi.as_void[ffi.c_char](name.ptr())) != ffi.c_long(1) {
                    return Err(config_error(f"server name {server_name}"))
                }
                if ctx.inner.verify {
                    SSL_set_hostflags(ssl.raw, ffi.c_uint(x509_check_flag_no_partial_wildcards))
                    if SSL_set1_host(ssl.raw, name.ptr()) != ffi.c_int(1) {
                        return Err(config_error(f"server name {server_name}"))
                    }
                }
            }
        }
    }
    return Ok(Conn{ ssl: ssl, conn: conn, ctx: ctx.copy(), buf: buf, shaken: false, eof: false, err: None, werr: None })
}

/// A client's session over conn, the handshake done: the server's
/// chain is verified against the context's roots and server_name
/// against its certificate, and server_name is sent so the server can
/// pick one (an IP address is verified and not sent; an IPv6 one may
/// be in brackets, "[::1]", or not). conn's stop
/// channel, if it has one, ends the handshake.
pub fn (ctx: Context) client(conn: own net.Conn, server_name: string) -> Result[Conn, Error] {
    if ctx.inner.server { return Err(Error.Config(detail: "a server's context cannot make a client")) }
    var c = attach(ctx, conn, server_name)?
    c.handshake()?
    return Ok(c)
}

/// A server's session over an accepted conn, the handshake done.
pub fn (ctx: Context) server(conn: own net.Conn) -> Result[Conn, Error] {
    var c = ctx.accepted(conn)?
    c.handshake()?
    return Ok(c)
}

/// A server's session over an accepted conn, the handshake left for
/// handshake() or the first read or write: for a loop that accepts and
/// hands the connection to a task, which a slow client must not hold
/// up.
pub fn (ctx: Context) accepted(conn: own net.Conn) -> Result[Conn, Error] {
    if !ctx.inner.server { return Err(Error.Config(detail: "a client's context cannot make a server")) }
    return attach(ctx, conn, "")
}

/// A client's session over conn: client_context(config), then its
/// client(). For many connections make the context once.
pub fn client(conn: own net.Conn, config: Config, server_name: string) -> Result[Conn, Error] {
    return client_context(config)?.client(conn, server_name)
}

/// A server's session over an accepted conn: server_context(config),
/// then its server(). For many connections make the context once, or
/// listen().
pub fn server(conn: own net.Conn, config: Config) -> Result[Conn, Error] {
    return server_context(config)?.server(conn)
}

// The host of "host:port", an IPv6 address without its brackets; ""
// for what net.dial refuses anyway.
fn host_of(addr: string) -> string {
    return match net.split_host_port(addr) {
        Some((host, _)) => host
        None            => ""
    }
}

fn dial_name(addr: string, config: Config) -> string {
    if config.server_name.len() > 0 { return config.server_name.copy() }
    return host_of(addr)
}

/// Connects to "host:port" and does a client's handshake, verifying
/// the certificate against config.server_name, or against the host
/// when that is empty.
pub fn dial(addr: string, config: Config) -> Result[Conn, Error] {
    let ctx = client_context(config)?
    let conn = net.dial(addr)?
    return ctx.client(conn, dial_name(addr, config))
}

/// dial, given up with Cancelled once stop receives or closes; the
/// connection keeps watching stop.
pub fn dial_until(addr: string, config: Config, stop: chan ()) -> Result[Conn, Error] {
    let ctx = client_context(config)?
    let conn = net.dial_until(addr, stop.copy())?
    return ctx.client(conn, dial_name(addr, config))
}

/// dial_until with a context's done channel.
pub fn dial_ctx(addr: string, config: Config, ctx: context.Context) -> Result[Conn, Error] {
    return dial_until(addr, config, ctx.done())
}

// Remembers why the connection is dead; every later call answers the
// same.
fn (c: inout Conn) fail(e: own Error) -> Error {
    c.err = Some(e.copy())
    return e
}

// Sends what the library left in wbio. A failure here leaves part of a
// record on the wire, so nothing can be sent after it, whatever the
// reason.
fn (c: inout Conn) flush() -> Result[(), Error] {
    if let Some(e) = c.werr { return Err(e.copy()) }
    loop {
        var data = ""
        unsafe {
            if BIO_ctrl_pending(c.ssl.wbio) == ffi.c_size_t(0) { break }
            let n = BIO_read(c.ssl.wbio, c.buf.p, ffi.c_int(scratch_size))
            if n <= ffi.c_int(0) { break }
            data = ffi.string_from(c.buf.p, size(n))
        }
        match c.conn.write(data) {
            Ok(_)  => { }
            Err(e) => {
                c.werr = Some(Error.Io(err: e.copy()))
                return Err(Error.Io(err: e))
            }
        }
    }
    return Ok(())
}

// What to do after a call into the library returned rc <= 0: true to
// call it again, false when the peer's close_notify ended the stream.
// The library's verdict and its error queue are read first, on the
// thread the call ran on; only then does the task wait for the socket.
fn (c: inout Conn) after(rc: ffi.c_int) -> Result[bool, Error] {
    var code = 0
    var detail = ""
    var verdict = 0
    unsafe {
        code = int(SSL_get_error(c.ssl.raw, rc))
        if code == ssl_error_ssl || code == ssl_error_syscall {
            detail = drain_errors()
            verdict = int(SSL_get_verify_result(c.ssl.raw))
        }
    }
    if code == ssl_error_want_read {
        if c.shaken {
            // What waits to go out is an answer to something read, a
            // key update; a peer that has stopped listening does not
            // make what it sent unreadable.
            discard c.flush()
        } else {
            c.flush()?
        }
        let chunk = match c.conn.read(scratch_size) {
            Ok(chunk) => chunk
            Err(e)    => match e {
                // Nothing was taken from the stream: the session is
                // whole and the call may be made again.
                Cancelled   => return Err(Error.Io(err: e))
                // A reset is the stream cut short under another
                // name: the peer went away without a close_notify
                // and its system said so with a reset instead of an
                // end, as it does when the peer left something
                // unread (Windows and macOS more readily than Linux).
                Other(code) => {
                    if code == econnreset { return Err(c.fail(Error.Truncated)) }
                    return Err(c.fail(Error.Io(err: e)))
                }
                _           => return Err(c.fail(Error.Io(err: e)))
            }
        }
        if chunk.len() == 0 { return Err(c.fail(Error.Truncated)) }
        unsafe {
            if BIO_write(c.ssl.rbio, ffi.string_data(chunk), ffi.c_int(chunk.len())) != ffi.c_int(chunk.len()) {
                return Err(c.fail(Error.Protocol(detail: "out of memory")))
            }
        }
        return Ok(true)
    }
    if code == ssl_error_want_write {
        c.flush()?
        return Ok(true)
    }
    if code == ssl_error_zero_return { return Ok(false) }
    var e = Error.Protocol(detail: if detail.len() > 0 { detail } else { f"the library failed with code {code}" })
    if !c.shaken && c.ctx.inner.verify && verdict != 0 {
        unsafe { e = Error.Certificate(reason: ffi.from_cstring(X509_verify_cert_error_string(ffi.c_long(verdict)))) }
    }
    let dead = c.fail(e)
    // The library has queued an alert that tells the peer why.
    discard c.flush()
    return Err(dead)
}

/// Does the handshake if it is not done yet; read and write do it
/// themselves. A client's fails with Certificate when the server's
/// chain or name does not verify.
pub fn (c: inout Conn) handshake() -> Result[(), Error] {
    if let Some(e) = c.err { return Err(e.copy()) }
    if c.shaken { return Ok(()) }
    loop {
        var rc = ffi.c_int(0)
        unsafe {
            ERR_clear_error()
            rc = SSL_do_handshake(c.ssl.raw)
        }
        if rc == ffi.c_int(1) { break }
        if !c.after(rc)? { return Err(c.fail(Error.Closed)) }
    }
    c.flush()?
    if c.ctx.inner.verify {
        // The library has already refused a chain or a name that does
        // not verify; this is the same question asked once more, so
        // that no path through it ends in an unverified session.
        var verdict = 0
        var present = false
        unsafe {
            verdict = int(SSL_get_verify_result(c.ssl.raw))
            let cert = Cert{ raw: SSL_get1_peer_certificate(c.ssl.raw) }
            present = cert.raw != nil
        }
        if verdict != 0 {
            var reason = ""
            unsafe { reason = ffi.from_cstring(X509_verify_cert_error_string(ffi.c_long(verdict))) }
            return Err(c.fail(Error.Certificate(reason: reason)))
        }
        if !present { return Err(c.fail(Error.Certificate(reason: "the peer sent no certificate"))) }
    }
    c.shaken = true
    return Ok(())
}

/// Up to max bytes of what the peer sent, waiting until at least one
/// is there. An empty string is the end of the stream, said by the
/// peer's close_notify; a connection that just ends is Truncated. A
/// read ended by the stop channel fails with Io(Cancelled) and may be
/// made again. A max of 0 reads nothing: "" at once, whatever state
/// the session is in, without a handshake and without touching the
/// connection.
pub fn (c: inout Conn) recv(max: size) -> Result[string, Error] {
    if max == 0 { return Ok("") }
    c.handshake()?
    if c.eof { return Ok("") }
    let want = if max < scratch_size { max } else { scratch_size }
    loop {
        var rc = ffi.c_int(0)
        var data = ""
        var pending = false
        unsafe {
            ERR_clear_error()
            rc = SSL_read(c.ssl.raw, c.buf.p, ffi.c_int(want))
            if rc > ffi.c_int(0) {
                data = ffi.string_from(c.buf.p, size(rc))
                pending = BIO_ctrl_pending(c.ssl.wbio) != ffi.c_size_t(0)
            }
        }
        if rc > ffi.c_int(0) {
            // Reading can make the library answer: a key update. If the
            // answer cannot be sent, what was read is no less read.
            if pending { discard c.flush() }
            return Ok(data)
        }
        if !c.after(rc)? {
            c.eof = true
            return Ok("")
        }
    }
}

/// Sends all of data, parking the task while the peer is slow to take
/// it.
pub fn (c: inout Conn) send(data: string) -> Result[(), Error] {
    c.handshake()?
    if let Some(e) = c.werr { return Err(e.copy()) }
    var off: size = 0
    while off < data.len() {
        var n = data.len() - off
        if n > record_max { n = record_max }
        loop {
            var rc = ffi.c_int(0)
            var pending: size = 0
            unsafe {
                ERR_clear_error()
                rc = SSL_write(c.ssl.raw, ffi.string_data(data[off..off + n]), ffi.c_int(n))
                pending = size(BIO_ctrl_pending(c.ssl.wbio))
            }
            if rc > ffi.c_int(0) {
                // A few records go out in one write to the socket.
                if pending >= 4 * record_max { c.flush()? }
                break
            }
            if !c.after(rc)? { return Err(c.fail(Error.Closed)) }
        }
        off += n
    }
    return c.flush()
}

/// recv, with the error as io.Reader carries it: a truncated stream is
/// the system's "connection reset", any other failure of TLS its
/// "protocol error", and last_error() has the whole of it. As for
/// every Reader, a max of 0 is "" at once.
pub fn (c: inout Conn) read(max: size) -> Result[string, io.Error] {
    return match c.recv(max) {
        Ok(data) => Ok(data)
        Err(e)   => Err(e.as_io())
    }
}

/// send, with the error as io.Writer carries it; see read.
pub fn (c: inout Conn) write(data: string) -> Result[(), io.Error] {
    return match c.send(data) {
        Ok(_)  => Ok(())
        Err(e) => Err(e.as_io())
    }
}

/// The error that ended the session, or its sending side, if one did:
/// what read and write could only report as an io.Error.
pub fn (c: Conn) last_error() -> Option[Error] {
    if let Some(e) = c.err { return Some(e.copy()) }
    if let Some(e) = c.werr { return Some(e.copy()) }
    return None
}

/// From now on a handshake, read or write that would wait fails with
/// Io(Cancelled) once stop receives or closes.
pub fn (c: inout Conn) set_stop(stop: chan ()) {
    c.conn.set_stop(stop.copy())
}

/// Changes this side's traffic keys and asks the peer to change its
/// own, which TLS 1.3 does without a new handshake. Fails with
/// Protocol on an older version, and leaves the session as it was.
pub fn (c: inout Conn) key_update() -> Result[(), Error] {
    c.handshake()?
    if let Some(e) = c.werr { return Err(e.copy()) }
    var ok = false
    var detail = ""
    unsafe {
        ERR_clear_error()
        ok = SSL_key_update(c.ssl.raw, ffi.c_int(ssl_key_update_requested)) == ffi.c_int(1)
        if !ok { detail = drain_errors() }
    }
    if !ok { return Err(Error.Protocol(detail: detail)) }
    // The library sends the message with its next record, or now if
    // asked to go on with its handshake.
    loop {
        var rc = ffi.c_int(0)
        unsafe {
            ERR_clear_error()
            rc = SSL_do_handshake(c.ssl.raw)
        }
        if rc == ffi.c_int(1) { break }
        if !c.after(rc)? { return Err(c.fail(Error.Closed)) }
    }
    return c.flush()
}

/// Ends this side's sending: close_notify goes out, so the peer reads
/// a clean end, and the connection's sending half is closed
/// (net.Conn's close_write). What the peer still sends arrives; TLS
/// 1.3 lets it be read, an older version does not, and either way
/// close() takes it off the socket.
pub fn (c: inout Conn) close_write() {
    let sound = match (c.err, c.werr) {
        (None, None) => true
        _            => false
    }
    if c.shaken && sound {
        unsafe {
            ERR_clear_error()
            discard SSL_shutdown(c.ssl.raw)
            ERR_clear_error()
        }
        discard c.flush()
    }
    c.conn.close_write()
}

/// Ends the session: sends close_notify, so the peer reads a clean
/// end, and closes the connection. It does not wait for the peer's
/// answer, nor for a peer that has stopped reading. Like any TCP
/// connection, one closed while the peer is still sending may lose the
/// end of what it sent itself: when both sides talk, the side that
/// reads last closes last.
pub fn (c: own Conn) close() {
    var closing = c
    let sound = match (closing.err, closing.werr) {
        (None, None) => true
        _            => false
    }
    if !closing.shaken || !sound { return }
    unsafe {
        ERR_clear_error()
        discard SSL_shutdown(closing.ssl.raw)
        ERR_clear_error()
    }
    // A closed stop channel turns a read or write that would wait into
    // one that fails: the goodbye is sent if the socket takes it now.
    let now = chan ()(1)
    close(now)
    closing.conn.set_stop(now)
    discard closing.flush()
    // What the peer sent and nobody read, a session ticket say, is
    // taken off the socket: the system answers a close over unread
    // bytes with a reset, and a reset can overtake the goodbye.
    for _ in 0..64 {
        let unread = closing.conn.read(scratch_size) or break
        if unread.len() == 0 { break }
    }
}

/// The protocol version in use, as the library names it: "TLSv1.3".
pub fn (c: Conn) version() -> string {
    unsafe { return ffi.from_cstring(SSL_get_version(c.ssl.raw)) }
}

/// The cipher suite in use, as the library names it:
/// "TLS_AES_256_GCM_SHA384"; "" before the handshake.
pub fn (c: Conn) cipher() -> string {
    unsafe {
        let cipher = SSL_get_current_cipher(c.ssl.raw)
        if cipher == nil { return "" }
        return ffi.from_cstring(SSL_CIPHER_get_name(cipher))
    }
}

/// The application protocol the handshake agreed on, or None when ALPN
/// was not used.
pub fn (c: Conn) alpn() -> Option[string] {
    unsafe {
        var data: *ffi.c_void = nil
        var n = ffi.c_uint(0)
        SSL_get0_alpn_selected(c.ssl.raw, &data, &n)
        if data == nil || n == ffi.c_uint(0) { return None }
        return Some(ffi.string_from(data, size(n)))
    }
}

// ---------------------------------------------------------------------------
// Certificates

/// What a peer's certificate says about itself.
pub struct Certificate {
    /// The subject's name as RFC 2253 writes it: "CN=localhost,O=Test".
    pub subject: string
    /// The issuer's name, in the same form.
    pub issuer: string
    /// The start of the validity, UTC, as RFC 3339: "2026-01-31T00:00:00Z".
    pub not_before: string
    /// The end of the validity, in the same form.
    pub not_after: string
    /// The DNS names of the subjectAltName extension.
    pub dns_names: List[string]
    /// Its IP addresses: IPv4 dotted, IPv6 as eight groups of hex digits
    /// with none left out.
    pub ip_addresses: List[string]
}

fn name_text(name: *X509_NAME) -> string {
    let bio = mem_bio() or return ""
    unsafe {
        if X509_NAME_print_ex(bio.raw, name, ffi.c_int(0), ffi.c_ulong(xn_flag_rfc2253)) < ffi.c_int(0) {
            ERR_clear_error()
            return ""
        }
    }
    return bio.take()
}

fn time_text(t: *ASN1_TIME) -> string {
    unsafe {
        var tm = Tm{
            sec: ffi.c_int(0),
            min: ffi.c_int(0),
            hour: ffi.c_int(0),
            mday: ffi.c_int(0),
            mon: ffi.c_int(0),
            year: ffi.c_int(0),
            wday: ffi.c_int(0),
            yday: ffi.c_int(0),
            isdst: ffi.c_int(0),
            gmtoff: ffi.c_long(0),
            zone: nil,
        }
        if ASN1_TIME_to_tm(t, &tm) != ffi.c_int(1) {
            ERR_clear_error()
            return ""
        }
        return f"{int(tm.year) + 1900:04}-{int(tm.mon) + 1:02}-{int(tm.mday):02}T{int(tm.hour):02}:{int(tm.min):02}:{int(tm.sec):02}Z"
    }
}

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

/// The certificate the peer presented, or None when it sent none: a
/// client that was not asked for one, or a session before its
/// handshake. Verified, unless the Config said not to.
pub fn (c: Conn) peer_certificate() -> Option[Certificate] {
    var out = Certificate{
        subject: "",
        issuer: "",
        not_before: "",
        not_after: "",
        dns_names: List[string](),
        ip_addresses: List[string](),
    }
    unsafe {
        let cert = Cert{ raw: SSL_get1_peer_certificate(c.ssl.raw) }
        if cert.raw == nil { return None }
        out.subject = name_text(X509_get_subject_name(cert.raw))
        out.issuer = name_text(X509_get_issuer_name(cert.raw))
        out.not_before = time_text(X509_get0_notBefore(cert.raw))
        out.not_after = time_text(X509_get0_notAfter(cert.raw))
        let names = AltNames{ raw: X509_get_ext_d2i(cert.raw, ffi.c_int(nid_subject_alt_name), nil, nil) }
        if names.raw != nil {
            let count = int(OPENSSL_sk_num(names.raw))
            for i in 0..count {
                var kind = ffi.c_int(0)
                let value = GENERAL_NAME_get0_value(OPENSSL_sk_value(names.raw, ffi.c_int(i)), &kind)
                if value == nil { continue }
                if int(kind) != gen_dns && int(kind) != gen_ipadd { continue }
                let text = ffi.string_from(ASN1_STRING_get0_data(value), size(ASN1_STRING_length(value)))
                if int(kind) == gen_dns {
                    out.dns_names.push(text)
                } else {
                    out.ip_addresses.push(ip_text(text))
                }
            }
        }
        ERR_clear_error()
    }
    return Some(out)
}

// ---------------------------------------------------------------------------
// Listening

/// A listening socket whose connections are TLS sessions.
pub struct Listener {
    l: net.Listener
    ctx: Context
}

/// Listens on "host:port" for TLS clients; config names the server's
/// certificate and key.
pub fn listen(addr: string, config: Config) -> Result[Listener, Error] {
    let ctx = server_context(config)?
    let l = net.listen(addr)?
    return Ok(Listener{ l: l, ctx: ctx })
}

/// A net.Listener as a TLS one.
pub fn (ctx: Context) listener(l: own net.Listener) -> Listener {
    return Listener{ l: l, ctx: ctx.copy() }
}

/// Waits for a connection. The handshake is not done here but by the
/// connection's handshake(), or its first read or write, so that the
/// task that accepts is not held up by a slow client: an Err from
/// accept is the listener's, never one client's.
pub fn (l: Listener) accept() -> Result[Conn, Error] {
    let conn = l.l.accept()?
    return l.ctx.accepted(conn)
}

/// The address the listener is bound to, as net's addr().
pub fn (l: Listener) addr() -> string {
    return l.l.addr()
}

/// From now on accept() fails with Io(Cancelled) once stop receives or
/// closes; accepted connections watch it too.
pub fn (l: inout Listener) set_stop(stop: chan ()) {
    l.l.set_stop(stop.copy())
}
