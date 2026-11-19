// PostgreSQL, as a driver for `sql`: the server's wire protocol,
// version 3, written here over `net` and `tls`. No C library is
// linked but the OpenSSL that tls binds.
//
//   let db = postgres.open("postgres://app:secret@db.example.com/shop?sslmode=verify-full")?
//   let row = db.query_row("select name, price from item where id = $1", [sql.int(7)])?
//   print(f"{row.text(0)?} {row.decimal(1)?}")
//
// What `open` returns is a sql.Conn. Parameters are `$1`, `$2`, ...;
// they are sent beside the statement by the extended query protocol,
// never inside its text, and the server decides their types from the
// statement (write `$1::text` where it cannot). Results come back by
// column type: bool as Bool; int2, int4, int8 and oid as Int; float4
// and float8 as Float; numeric as Decimal when it fits 38 digits;
// bytea as Blob; date, timestamp and timestamptz as Time; text,
// varchar, uuid, json, jsonb and everything else as Text, as the
// server writes it. The session runs in UTC with ISO dates.
//
// The password is proved with SCRAM-SHA-256, in which it never leaves
// the program and the server proves that it knows it too. The older
// MD5 and cleartext methods are refused unless the Options allow
// them. sslmode is "disable", "require" (encrypted, the certificate
// not checked) or "verify-full" (the chain and the name checked, as
// tls does); "verify-full" is what a connection over a network wants.
//
// A statement's rows are all read before the first is returned, as
// libpq does: a result too large for memory wants a LIMIT or a
// cursor. A _ctx call is stopped by a cancel request sent on a
// connection of its own when the context is done, and fails with an
// error of kind Cancelled. What the server sends is read as hostile:
// a message longer than Options.max_message, or one that ends before
// what it announces, is an error and never a panic.
//
// Not here yet: LISTEN and NOTIFY, COPY, binary result formats,
// arrays as lists, a pool, SCRAM with channel binding, and passwords
// outside ASCII (SASLprep).

import "base64"
import "binary"
import "context"
import "decimal"
import "hex"
import "hmac"
import "md5"
import "net"
import "pbkdf2"
import "rand"
import "sha256"
import "sql"
import "strings"
import "time"
import "tls"
import "url"

/// How to reach a server and who to be there.
pub struct Options {
    /// The server's host name or address.
    pub host: string
    /// Its port; 5432 unless set.
    pub port: int
    /// The role to connect as.
    pub user: string
    /// Its password.
    pub password: string
    /// The database; the user's name when "".
    pub database: string
    /// "disable", "require" or "verify-full".
    pub sslmode: string
    /// A PEM file of the authorities to trust for verify-full; the
    /// system's when "".
    pub sslrootcert: string
    /// Answer a server that asks for the password hashed with MD5.
    pub allow_md5: bool
    /// Answer a server that asks for the password itself. Only over
    /// TLS that verifies the server, if ever.
    pub allow_cleartext: bool
    /// The longest message taken from the server, in bytes: a row, in
    /// practice. 64 MiB unless set.
    pub max_message: size
}

/// Options for a server on this machine: localhost, port 5432, no
/// TLS, SCRAM only.
pub fn options() -> Options {
    return Options{ host: "localhost", port: 5432, user: "", password: "", database: "", sslmode: "disable", sslrootcert: "", allow_md5: false, allow_cleartext: false, max_message: 64 * 1024 * 1024 }
}

fn fail(kind: sql.Kind, text: string) -> sql.Error {
    return sql.error(kind, text)
}

/// The Options a connection URL names:
/// `postgres://user:password@host:port/database?sslmode=verify-full&sslrootcert=/path/ca.pem`.
/// The scheme is postgres or postgresql; the port, the database and
/// the query are optional, and a password with special characters is
/// percent-encoded.
pub fn parse_url(dsn: string) -> Result[Options, sql.Error] {
    let u = match url.parse(dsn) {
        Ok(v)  => v
        Err(e) => return Err(fail(sql.Kind.Arguments, f"not a connection URL: {e.message()}"))
    }
    if u.scheme != "postgres" && u.scheme != "postgresql" { return Err(fail(sql.Kind.Arguments, "the URL's scheme is not postgres")) }
    var o = options()
    if u.host.len() > 0 { o.host = u.host.copy() }
    if u.port > 0 { o.port = u.port }
    match strings.index(u.user, ":") {
        Some(i) => {
            o.user = u.user[..i].copy()
            o.password = u.user[i + 1..].copy()
        }
        None    => o.user = u.user.copy()
    }
    if u.path.len() > 1 { o.database = u.path[1..].copy() }
    for pair in u.query_pairs() {
        if pair.0 == "sslmode" {
            o.sslmode = pair.1.copy()
        } else if pair.0 == "sslrootcert" {
            o.sslrootcert = pair.1.copy()
        } else {
            return Err(fail(sql.Kind.Arguments, f"the URL has a parameter this driver does not know: {pair.0}"))
        }
    }
    return Ok(o)
}

/// Connects to the server a URL names (see parse_url).
pub fn open(dsn: string) -> Result[sql.Conn, sql.Error] {
    return open_with(parse_url(dsn)?)
}

// ---------------------------------------------------------------------
// The wire

enum Transport {
    Plain(c: net.Conn)
    // A handle, so that the session can be driven through a borrow.
    Secure(c: ref mut tls.Conn)
    Gone
}

// One connection: the transport, what was read and not yet consumed,
// and the session's identity for a cancel request.
struct Wire {
    transport: Transport
    pending: string
    max_message: size
    pid: u32
    secret: u32
    addr: string
    next_name: int
    // Statements dropped since the last exchange, to close with the
    // next one.
    closing: List[string]
    broken: bool
}

fn io_failed(what: string, e: string) -> sql.Error {
    return fail(sql.Kind.Connection, f"{what}: {e}")
}

fn (w: inout Wire) send(data: string) -> Result[(), sql.Error] {
    let r = match w.transport {
        Plain(c)  => c.write(data)
        Secure(c) => c.write(data)
        Gone      => return Err(fail(sql.Kind.Connection, "the connection is closed"))
    }
    return match r {
        Ok(_)  => Ok(())
        Err(e) => {
            w.broken = true
            Err(io_failed("writing to the server", e.message()))
        }
    }
}

// Reads until at least n bytes are pending.
fn (w: inout Wire) fill(n: size) -> Result[(), sql.Error] {
    while w.pending.len() < n {
        let r = match w.transport {
            Plain(c)  => c.read(65536)
            Secure(c) => c.read(65536)
            Gone      => return Err(fail(sql.Kind.Connection, "the connection is closed"))
        }
        let chunk = match r {
            Ok(s)  => s
            Err(e) => {
                w.broken = true
                return Err(io_failed("reading from the server", e.message()))
            }
        }
        if chunk.len() == 0 {
            w.broken = true
            return Err(fail(sql.Kind.Connection, "the server closed the connection"))
        }
        w.pending = w.pending + chunk
    }
    return Ok(())
}

// One message: its type and its body. Memory follows what has
// arrived, never what a length announces.
fn (w: inout Wire) message() -> Result[(u8, string), sql.Error] {
    w.fill(5)?
    let kind = w.pending[0]
    let len = size(binary.u32_be(w.pending, 1))
    if len < 4 || len - 4 > w.max_message {
        w.broken = true
        return Err(fail(sql.Kind.Connection, f"the server sent a message of {len} bytes, which is not one or is over the limit"))
    }
    w.fill(1 + len)?
    let body = w.pending[5..1 + len].copy()
    w.pending = w.pending[1 + len..].copy()
    return Ok((kind, body))
}

// A message to send: its type, then the length of what follows.
fn frame(kind: u8, body: string) -> string {
    var sb = strbuf()
    sb.push_byte(kind)
    binary.push_u32_be(&sb, u32(body.len() + 4))
    sb.push(body)
    return sb.into_string()
}

fn push_cstr(sb: inout strbuf, s: string) {
    sb.push(s)
    sb.push_byte(0)
}

// A body being read. A read past the end returns nothing and sets
// bad, which the caller asks once at the end.
struct Body {
    s: string
    at: size
    bad: bool
}

fn (b: inout Body) byte() -> u8 {
    if b.at >= b.s.len() {
        b.bad = true
        return 0
    }
    b.at += 1
    return b.s[b.at - 1]
}

fn (b: inout Body) u16() -> size {
    if b.at + 2 > b.s.len() {
        b.bad = true
        return 0
    }
    b.at += 2
    return size(binary.u16_be(b.s, b.at - 2))
}

fn (b: inout Body) u32() -> u32 {
    if b.at + 4 > b.s.len() {
        b.bad = true
        return 0
    }
    b.at += 4
    return binary.u32_be(b.s, b.at - 4)
}

fn (b: inout Body) bytes(n: size) -> string {
    if n > b.s.len() - b.at {
        b.bad = true
        return ""
    }
    b.at += n
    return b.s[b.at - n..b.at].copy()
}

fn (b: inout Body) cstr() -> string {
    var end = b.at
    while end < b.s.len() && b.s[end] != 0 { end += 1 }
    if end >= b.s.len() {
        b.bad = true
        return ""
    }
    let out = b.s[b.at..end].copy()
    b.at = end + 1
    return out
}

// The error an ErrorResponse describes.
fn server_error(body: string) -> sql.Error {
    var b = Body{ s: body.copy(), at: 0, bad: false }
    var state = ""
    var text = ""
    loop {
        let field = b.byte()
        if field == 0 || b.bad { break }
        let value = b.cstr()
        if field == 'C' { state = value.copy() }
        if field == 'M' { text = value.copy() }
    }
    if text.len() == 0 { text = "the server reported an error it did not describe" }
    var kind = sql.Kind.Database
    if strings.starts_with(state, "23") {
        kind = sql.Kind.Constraint
    } else if state == "57014" {
        kind = sql.Kind.Cancelled
    } else if strings.starts_with(state, "08") || strings.starts_with(state, "28") || state == "57P01" {
        kind = sql.Kind.Connection
    } else if state == "40001" || state == "40P01" || state == "55P03" {
        kind = sql.Kind.Busy
    }
    return sql.Error{ kind: kind, code: 0, state: state, text: text }
}

fn malformed(what: string) -> sql.Error {
    return fail(sql.Kind.Connection, f"the server sent a malformed {what}")
}

// ---------------------------------------------------------------------
// Authentication

fn xor_bytes(a: string, b: string) -> string {
    var sb = strbuf()
    for i in 0..a.len() { sb.push_byte(a[i] ^ b[i]) }
    return sb.into_string()
}

// The part of a SCRAM message after `key=`, or "".
fn scram_field(msg: string, key: u8) -> string {
    for part in strings.split(msg, ",") {
        if part.len() >= 2 && part[0] == key && part[1] == '=' { return part[2..].copy() }
    }
    return ""
}

// The client's last message and the signature the server must answer
// with (RFC 5802, RFC 7677), for the server's first message.
fn scram_final(password: string, client_nonce: string, client_first_bare: string, server_first: string) -> Result[(string, string), sql.Error] {
    let nonce = scram_field(server_first, 'r')
    let salt = base64.decode(scram_field(server_first, 's')) or return Err(malformed("SCRAM salt"))
    let rounds = strings.parse_int(scram_field(server_first, 'i')) or return Err(malformed("SCRAM iteration count"))
    // The nonce must extend ours, or the answer is to another exchange;
    // the iteration count is the server's to choose, within reason.
    if !strings.starts_with(nonce, client_nonce) || nonce.len() <= client_nonce.len() { return Err(malformed("SCRAM nonce")) }
    if rounds < 1 || rounds > 10000000 || salt.len() == 0 { return Err(malformed("SCRAM challenge")) }
    let salted = match pbkdf2.derive(sha256.new(), password, salt, size(rounds), 32) {
        Ok(k)  => k
        Err(e) => return Err(fail(sql.Kind.Connection, f"deriving the SCRAM key: {e.message()}"))
    }
    let client_key = hmac.sha256(salted, "Client Key")
    let stored_key = sha256.sum(client_key)
    let without_proof = f"c=biws,r={nonce}"
    let auth = f"{client_first_bare},{server_first},{without_proof}"
    let proof = xor_bytes(client_key, hmac.sha256(stored_key, auth))
    let server_signature = hmac.sha256(hmac.sha256(salted, "Server Key"), auth)
    return Ok((f"{without_proof},p={base64.encode(proof)}", server_signature))
}

fn (w: inout Wire) authenticate(o: Options) -> Result[(), sql.Error] {
    var client_nonce = ""
    var client_first_bare = ""
    var server_signature = ""
    var proved = false
    var asked = false
    loop {
        let (kind, body) = w.message()?
        if kind == 'E' { return Err(server_error(body)) }
        if kind != 'R' { return Err(malformed("authentication request")) }
        var b = Body{ s: body, at: 0, bad: false }
        let code = b.u32()
        if b.bad { return Err(malformed("authentication request")) }
        if code == 0 {
            // A server that asked for SCRAM must have proved itself.
            if asked && !proved { return Err(fail(sql.Kind.Connection, "the server ended SCRAM without proving that it knows the password")) }
            return Ok(())
        } else if code == 3 {
            if !o.allow_cleartext { return Err(fail(sql.Kind.Connection, "the server asks for the password in clear, which the options do not allow")) }
            var sb = strbuf()
            push_cstr(&sb, o.password)
            w.send(frame('p', sb.into_string()))?
        } else if code == 5 {
            if !o.allow_md5 { return Err(fail(sql.Kind.Connection, "the server asks for the password hashed with MD5, which the options do not allow")) }
            let salt = b.bytes(4)
            if b.bad { return Err(malformed("MD5 challenge")) }
            var sb = strbuf()
            push_cstr(&sb, "md5" + md5.hex_sum(md5.hex_sum(o.password + o.user) + salt))
            w.send(frame('p', sb.into_string()))?
        } else if code == 10 {
            var offered = false
            loop {
                let mech = b.cstr()
                if b.bad || mech.len() == 0 { break }
                if mech == "SCRAM-SHA-256" { offered = true }
            }
            if !offered { return Err(fail(sql.Kind.Connection, "the server offers no SCRAM-SHA-256")) }
            asked = true
            client_nonce = base64.encode(rand.bytes(18))
            client_first_bare = f"n=,r={client_nonce}"
            let first = "n,," + client_first_bare
            var sb = strbuf()
            push_cstr(&sb, "SCRAM-SHA-256")
            binary.push_u32_be(&sb, u32(first.len()))
            sb.push(first)
            w.send(frame('p', sb.into_string()))?
        } else if code == 11 {
            if !asked { return Err(malformed("SCRAM exchange")) }
            let (last, signature) = scram_final(o.password, client_nonce, client_first_bare, b.bytes(b.s.len() - b.at))?
            server_signature = signature
            w.send(frame('p', last))?
        } else if code == 12 {
            let final_msg = b.bytes(b.s.len() - b.at)
            let v = base64.decode(scram_field(final_msg, 'v')) or return Err(malformed("SCRAM signature"))
            if server_signature.len() == 0 || !hmac.equal(v, server_signature) { return Err(fail(sql.Kind.Connection, "the server does not know the password: its SCRAM signature is wrong")) }
            proved = true
        } else {
            return Err(fail(sql.Kind.Connection, f"the server asks for an authentication method this driver does not have ({code})"))
        }
    }
}

/// Connects as the options say.
pub fn open_with(o: Options) -> Result[sql.Conn, sql.Error] {
    if o.sslmode != "disable" && o.sslmode != "require" && o.sslmode != "verify-full" { return Err(fail(sql.Kind.Arguments, f"sslmode is {o.sslmode}: not disable, require or verify-full")) }
    if o.user.len() == 0 { return Err(fail(sql.Kind.Arguments, "no user to connect as")) }
    let addr = net.join_host_port(o.host, o.port)
    let conn = match net.dial(addr) {
        Ok(c)  => c
        Err(e) => return Err(io_failed(f"connecting to {addr}", e.message()))
    }
    var transport = Transport.Gone
    if o.sslmode == "disable" {
        transport = Transport.Plain(conn)
    } else {
        // SSLRequest: the server answers one byte, S or N, in clear.
        var req = strbuf()
        binary.push_u32_be(&req, 8)
        binary.push_u32_be(&req, 80877103)
        match conn.write(req.into_string()) {
            Ok(_)  => { }
            Err(e) => return Err(io_failed("asking for TLS", e.message()))
        }
        let answer = match conn.read(1) {
            Ok(s)  => s
            Err(e) => return Err(io_failed("asking for TLS", e.message()))
        }
        if answer != "S" { return Err(fail(sql.Kind.Connection, "the server does not offer TLS and sslmode asks for it")) }
        var cfg = tls.config()
        if o.sslmode == "require" { cfg.insecure_skip_verify = true }
        if o.sslrootcert.len() > 0 { cfg.roots_file = o.sslrootcert.copy() }
        transport = match tls.client(conn, cfg, o.host) {
            Ok(c)  => Transport.Secure(ref mut c)
            Err(e) => return Err(io_failed("the TLS handshake", e.message()))
        }
    }
    var w = Wire{ transport: transport, pending: "", max_message: o.max_message, pid: 0, secret: 0, addr: addr, next_name: 0, closing: List[string](), broken: false }
    var start = strbuf()
    binary.push_u32_be(&start, 196608)
    let database = if o.database.len() > 0 { o.database.copy() } else { o.user.copy() }
    let settings: [12]string = [
        "user",
        o.user.copy(),
        "database",
        database,
        "client_encoding",
        "UTF8",
        "DateStyle",
        "ISO",
        "TimeZone",
        "UTC",
        "application_name",
        "aljuna",
    ]
    for i in 0..settings.len() { push_cstr(&start, settings[i]) }
    start.push_byte(0)
    let body = start.into_string()
    var framed = strbuf()
    binary.push_u32_be(&framed, u32(body.len() + 4))
    framed.push(body)
    w.send(framed.into_string())?
    w.authenticate(o)?
    // Parameter statuses, the key for cancel requests, then ready.
    loop {
        let (kind, msg) = w.message()?
        if kind == 'E' { return Err(server_error(msg)) }
        if kind == 'K' {
            var b = Body{ s: msg, at: 0, bad: false }
            w.pid = b.u32()
            w.secret = b.u32()
            if b.bad { return Err(malformed("key message")) }
        }
        if kind == 'Z' { break }
    }
    return Ok(sql.connect(Connection{ wire: ref mut w }))
}

// ---------------------------------------------------------------------
// Statements

struct Connection {
    wire: ref mut Wire
}

struct Column {
    name: string
    oid: u32
}

struct Statement {
    wire: ref mut Wire
    name: string
    params: size
    columns: List[Column]
    bound: List[Option[string]]
    // The rows of the last execution, all read, and the next to give.
    rows: List[List[Option[string]]]
    at: size
    ran: bool
    affected: i64
}

fn (s: own Statement) drop() {
    // The server forgets the statement with the next exchange.
    s.wire.closing.push(s.name.copy())
}

fn (w: inout Wire) closes(out: inout strbuf) {
    for i in 0..w.closing.len() {
        var c = strbuf()
        c.push_byte('S')
        push_cstr(&c, w.closing[i])
        out.push(frame('C', c.into_string()))
    }
    w.closing.clear()
}

fn (c: inout Connection) prepare(query: string) -> Result[sql.DriverStmt, sql.Error] {
    if c.wire.broken { return Err(fail(sql.Kind.Connection, "the connection is broken")) }
    for i in 0..query.len() {
        if query[i] == 0 { return Err(fail(sql.Kind.Arguments, "the query holds a NUL byte")) }
    }
    c.wire.next_name += 1
    let name = f"aj_{c.wire.next_name}"
    var out = strbuf()
    c.wire.closes(&out)
    var parse = strbuf()
    push_cstr(&parse, name)
    push_cstr(&parse, query)
    binary.push_u16_be(&parse, 0)
    out.push(frame('P', parse.into_string()))
    var describe = strbuf()
    describe.push_byte('S')
    push_cstr(&describe, name)
    out.push(frame('D', describe.into_string()))
    out.push(frame('S', ""))
    c.wire.send(out.into_string())?
    var params: size = 0
    var columns = List[Column]()
    var failure: Option[sql.Error] = None
    loop {
        let (kind, body) = c.wire.message()?
        var b = Body{ s: body.copy(), at: 0, bad: false }
        if kind == 'E' && failure == None {
            failure = Some(server_error(body))
        } else if kind == 't' {
            params = b.u16()
        } else if kind == 'T' {
            let n = b.u16()
            for _ in 0..n {
                let col = b.cstr()
                // Table, attribute, type, size, modifier, format.
                discard b.bytes(6)
                let oid = b.u32()
                discard b.bytes(8)
                if b.bad { break }
                columns.push(Column{ name: col, oid: oid })
            }
        }
        if b.bad && failure == None { failure = Some(malformed("statement description")) }
        if kind == 'Z' { break }
    }
    if let Some(e) = failure { return Err(e.copy()) }
    var bound = List[Option[string]]()
    for _ in 0..params { bound.push(None) }
    return Ok(Statement{ wire: c.wire.copy(), name: name, params: params, columns: columns, bound: bound, rows: List[List[Option[string]]](), at: 0, ran: false, affected: 0 })
}

fn (s: Statement) param_count() -> size {
    return s.params
}

// `$name` is not PostgreSQL's: parameters there are numbered. A name
// that is a number, "1" for $1, is its position.
fn (s: Statement) param_index(name: string) -> Option[size] {
    let n = strings.parse_int(name)?
    if n < 1 || size(n) > s.params { return None }
    return Some(size(n) - 1)
}

fn (s: inout Statement) bind(i: size, v: sql.Value) -> Result[(), sql.Error] {
    if i >= s.bound.len() { return Err(fail(sql.Kind.Arguments, "no such parameter")) }
    s.bound[i] = match v {
        Null       => None
        Bool(b)    => Some(if b { "t" } else { "f" })
        Int(n)     => Some(f"{n}")
        Float(f)   => Some(f"{f:.17g}")
        Text(t)    => Some(t.copy())
        Blob(b)    => Some("\\x" + hex.encode(b))
        Decimal(d) => Some(f"{d}")
        Time(t)    => Some(t.format())
    }
    if let Text(t) = v {
        for k in 0..t.len() {
            if t[k] == 0 { return Err(fail(sql.Kind.Arguments, "a text with a NUL byte, which PostgreSQL does not store")) }
        }
    }
    return Ok(())
}

// Sends a cancel request for the session when the context is done
// before the statement is.
fn cancel_when_done(addr: own string, pid: u32, secret: u32, cancelled: own chan (), finished: own chan ()) {
    select {
        case <-cancelled:
            if let Ok(c) = net.dial(addr) {
                var req = strbuf()
                binary.push_u32_be(&req, 16)
                binary.push_u32_be(&req, 80877102)
                binary.push_u32_be(&req, pid)
                binary.push_u32_be(&req, secret)
                discard c.write(req.into_string())
                c.close()
            }
        case <-finished:
            discard 0
    }
}

fn (s: inout Statement) execute(ctx: Option[context.Context]) -> Result[(), sql.Error] {
    if s.wire.broken { return Err(fail(sql.Kind.Connection, "the connection is broken")) }
    var out = strbuf()
    s.wire.closes(&out)
    var bind = strbuf()
    push_cstr(&bind, "")
    push_cstr(&bind, s.name)
    // Every parameter and every result in the text format.
    binary.push_u16_be(&bind, 0)
    binary.push_u16_be(&bind, u16(s.bound.len()))
    for i in 0..s.bound.len() {
        match s.bound[i] {
            Some(text) => {
                binary.push_u32_be(&bind, u32(text.len()))
                bind.push(text)
            }
            None       => binary.push_u32_be(&bind, 0xFFFFFFFF)
        }
    }
    binary.push_u16_be(&bind, 0)
    out.push(frame('B', bind.into_string()))
    var exec = strbuf()
    push_cstr(&exec, "")
    binary.push_u32_be(&exec, 0)
    out.push(frame('E', exec.into_string()))
    out.push(frame('S', ""))
    let finished = chan ()()
    if let Some(c) = ctx {
        if c.is_done() { return Err(fail(sql.Kind.Cancelled, "the context was done before the statement ran")) }
        spawn cancel_when_done(s.wire.addr.copy(), s.wire.pid, s.wire.secret, c.done(), finished.copy())
    }
    s.wire.send(out.into_string())?
    s.rows.clear()
    s.at = 0
    s.affected = 0
    var failure: Option[sql.Error] = None
    var io_error: Option[sql.Error] = None
    loop {
        let (kind, body) = match s.wire.message() {
            Ok(m)  => m
            Err(e) => {
                io_error = Some(e)
                break
            }
        }
        if kind == 'D' {
            var b = Body{ s: body, at: 0, bad: false }
            let n = b.u16()
            var row = List[Option[string]]()
            for _ in 0..n {
                let len = b.u32()
                if len == 0xFFFFFFFF {
                    row.push(None)
                } else {
                    row.push(Some(b.bytes(size(len))))
                }
                if b.bad { break }
            }
            if b.bad || row.len() != s.columns.len() {
                if failure == None { failure = Some(malformed("row")) }
            } else {
                s.rows.push(row)
            }
        } else if kind == 'C' {
            // "INSERT 0 5", "UPDATE 3", "SELECT 2": the count is last.
            let words = strings.split(strings.trim_right(body, "\x00"), " ")
            s.affected = i64(strings.parse_int(words[words.len() - 1]) or 0)
        } else if kind == 'E' {
            if failure == None { failure = Some(server_error(body)) }
        } else if kind == 'Z' {
            break
        }
    }
    close(finished)
    if let Some(e) = io_error { return Err(e.copy()) }
    if let Some(e) = failure {
        s.rows.clear()
        return Err(e.copy())
    }
    s.ran = true
    return Ok(())
}

fn (s: inout Statement) step(ctx: Option[context.Context]) -> Result[bool, sql.Error] {
    if !s.ran { s.execute(ctx)? }
    if s.at < s.rows.len() {
        s.at += 1
        return Ok(true)
    }
    return Ok(false)
}

fn (s: Statement) column_count() -> size {
    return s.columns.len()
}

fn (s: Statement) column_name(i: size) -> string {
    return s.columns[i].name.copy()
}

// "2026-11-19 18:30:15.5+00" as RFC 3339; a timestamp without a zone
// is taken in UTC, which is the session's.
fn rfc3339(text: string, oid: u32) -> string {
    if oid == 1082 { return text.copy() }
    var s = strings.replace(text, " ", "T")
    if oid == 1114 { return s + "Z" }
    // The offset is +HH, +HH:MM or +HH:MM:SS; RFC 3339 wants +HH:MM.
    var i = s.len()
    while i > 11 && s[i - 1] != '+' && s[i - 1] != '-' { i -= 1 }
    if i <= 11 { return s }
    let offset = s[i..].copy()
    if offset.len() == 2 { return s + ":00" }
    if offset.len() > 5 { return s[..i + 5].copy() }
    return s
}

fn (s: Statement) column(i: size) -> sql.Value {
    if s.at == 0 || s.at > s.rows.len() || i >= s.columns.len() { return sql.Value.Null }
    let text = match s.rows[s.at - 1][i] {
        Some(t) => t.copy()
        None    => return sql.Value.Null
    }
    let oid = s.columns[i].oid
    if oid == 16 { return sql.Value.Bool(text == "t") }
    if oid == 20 || oid == 21 || oid == 23 || oid == 26 {
        return match strings.parse_int(text) {
            Some(n) => sql.Value.Int(i64(n))
            None    => sql.Value.Text(text)
        }
    }
    if oid == 700 || oid == 701 {
        if text == "NaN" { return sql.Value.Float(0.0 / 0.0) }
        if text == "Infinity" { return sql.Value.Float(1.0e308 * 10.0) }
        if text == "-Infinity" { return sql.Value.Float(-1.0e308 * 10.0) }
        return match strings.parse_float(text) {
            Some(f) => sql.Value.Float(f)
            None    => sql.Value.Text(text)
        }
    }
    if oid == 1700 {
        // NaN, or more digits than a Decimal holds: the text itself.
        return match decimal.parse(text) {
            Ok(d)  => sql.Value.Decimal(d)
            Err(_) => sql.Value.Text(text)
        }
    }
    if oid == 17 && strings.starts_with(text, "\\x") {
        return match hex.decode(text[2..]) {
            Some(b) => sql.Value.Blob(b)
            None    => sql.Value.Text(text)
        }
    }
    if oid == 1082 || oid == 1114 || oid == 1184 {
        // infinity, or a year past 9999: the text itself.
        return match time.parse(rfc3339(text, oid)) {
            Some(t) => sql.Value.Time(t)
            None    => sql.Value.Text(text)
        }
    }
    return sql.Value.Text(text)
}

fn (s: inout Statement) reset() {
    s.rows.clear()
    s.at = 0
    s.ran = false
    for i in 0..s.bound.len() { s.bound[i] = None }
}

fn (s: Statement) result() -> sql.ExecResult {
    return sql.ExecResult{ rows_affected: s.affected, last_insert_id: 0 }
}
