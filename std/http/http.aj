// HTTP/1.1 over net: a client that follows redirects and reads
// Content-Length, chunked and close-delimited bodies, and a server
// that keeps connections alive and hands each request to a Handler.
// Bodies are strings held whole. This package speaks http:// only and
// links nothing; `https` is the same client and server over TLS, built
// from what is exported here for any transport: outgoing, exchange_on,
// redirected and deadline for a client, keeper and serve_stream for a
// server.
//
//   let resp = http.get("http://example.com/")?
//   if resp.ok() { print(resp.body) }
//   http.listen_and_serve_fn("127.0.0.1:8080", hello)?
//
// Both ends are written for a peer that means harm. What a peer may
// make the process hold is bounded by Limits: the length of a line,
// the number of header fields, the size of a body; past one, reading
// fails with HeadersTooLarge, UriTooLong or BodyTooLarge, and the
// server answers 431, 414 or 413 and closes. Time is bounded too. A
// client gives up on a request after its timeout, 30 seconds unless
// it is set otherwise, with the error Timeout. A server gives a
// connection header_timeout to send a request's head, counted from
// the moment it starts to wait for one, body_timeout for the body and
// write_timeout to take the response, answers 408 where it still can,
// and closes. The defaults are client() and server(); change the
// fields of what they return.
//
// A message that can be read two ways is refused, not guessed at,
// since two readings are how a request is smuggled past a proxy: both
// Content-Length and Transfer-Encoding, more than one Content-Length
// or one that is not plain digits, a transfer encoding other than
// chunked alone, a chunk size that is not plain hex, a line that ends
// without a carriage return, a folded header line, a space before the
// colon, a control character anywhere in the head, a version other
// than HTTP/1.0 or 1.1, a request without exactly one Host under 1.1.
// The server answers 400 to these and 501 to the encoding. Nothing
// goes out that could be read two ways either: a method, a header
// name or value, or a target that holds a line break or does not have
// the right shape is an error before a byte is sent, from the client
// and from a handler's response alike, and a redirect to another
// origin does not carry Authorization, Cookie or Proxy-Authorization
// along.
//
// A handler that wants the connection for another protocol, as an
// upgrade to WebSocket does, calls take_over() on its response: once
// the response is written the connection is a Raw, bytes in both
// directions, that one task may read while others write. take makes
// the same of a connection a client dialed.
import "context"
import "io"
import "log"
import "net"
import "strings"
import "sync"
import "time"
import "url"

/// Why an exchange failed. A response with an error status, 404 or
/// 500, is not one of these: it is an Ok response whose ok() is false.
pub enum Error {
    /// The connection failed: the host was not found or refused, the peer
    /// went away, or a stop channel ended the wait (is_cancelled).
    Io(err: io.Error)
    /// The target, or the Location of a redirect, is not a URL.
    Url(err: url.Error)
    /// The peer sent something that is not HTTP or that can be read two
    /// ways, the request names no host, or a message to send holds what
    /// cannot be sent; what says which part.
    Malformed(what: string)
    /// A scheme other than http, or a transfer encoding other than
    /// chunked. https is the `https` package's: this one does not link
    /// a TLS library.
    Unsupported(what: string)
    /// The redirects went on past the client's max_redirects.
    TooManyRedirects
    /// A status line or a header line is longer than Limits.max_line, or
    /// there are more header fields than Limits.max_headers; what says
    /// which. The server answers 431.
    HeadersTooLarge(what: string)
    /// The request line is longer than limit bytes, Limits.max_line. The
    /// server answers 414.
    UriTooLong(limit: size)
    /// The body is, or announces itself as, longer than limit bytes,
    /// Limits.max_body. The server answers 413.
    BodyTooLarge(limit: size)
    /// The client's timeout passed before the response was complete.
    Timeout
}

/// The error as one line starting with "http: ".
pub fn (e: Error) message() -> string {
    return match e {
        Io(err)               => f"http: {err.message()}"
        Url(err)              => f"http: {err.message()}"
        Malformed(what)       => f"http: malformed {what}"
        Unsupported(what)     => f"http: unsupported {what}"
        TooManyRedirects      => "http: too many redirects"
        HeadersTooLarge(what) => f"http: {what}"
        UriTooLong(limit)     => f"http: request line longer than {limit} bytes"
        BodyTooLarge(limit)   => f"http: body larger than {limit} bytes"
        Timeout               => "http: timeout"
    }
}

/// How much of one message a reader accepts from its peer.
pub struct Limits {
    /// The longest request line, status line, header line or chunk-size
    /// line, in bytes without its line ending.
    pub max_line: size
    /// The most header fields in a message, and the most trailer fields
    /// after a chunked body.
    pub max_headers: size
    /// The largest body, in bytes, after decoding from chunks.
    pub max_body: size
}

/// The limits of server(): lines of 8192 bytes, 100 header fields, and
/// a body of 1 MiB. A message at its limits is under 2 MiB held.
pub fn limits() -> Limits {
    return Limits{ max_line: 8192, max_headers: 100, max_body: 1048576 }
}

// text cut to what fits an error message.
fn shown(text: string) -> string {
    if text.len() <= 60 { return text.copy() }
    return text[..60].copy() + "..."
}

// ---------------------------------------------------------------------------
// Headers

/// Header fields in order. Names compare without case; values keep
/// theirs.
pub struct Headers {
    names: List[string]
    values: List[string]
}

/// An empty set of header fields.
pub fn headers() -> Headers {
    return Headers{ names: List[string](), values: List[string]() }
}

fn same(a: string, b: string) -> bool {
    if a.len() != b.len() { return false }
    for i in 0..a.len() {
        if strings.rune_lower(rune(a[i])) != strings.rune_lower(rune(b[i])) { return false }
    }
    return true
}

/// The first value under name.
pub fn (h: Headers) get(name: string) -> Option[string] {
    for i in 0..h.names.len() {
        if same(h.names.get(i) or "", name) { return Some((h.values.get(i) or "").copy()) }
    }
    return None
}

/// Every value under name, in order.
pub fn (h: Headers) get_all(name: string) -> List[string] {
    var out = List[string]()
    for i in 0..h.names.len() {
        if same(h.names.get(i) or "", name) { out.push((h.values.get(i) or "").copy()) }
    }
    return out
}

/// Whether a field is present under name, whatever its case.
pub fn (h: Headers) contains(name: string) -> bool {
    for i in 0..h.names.len() {
        if same(h.names.get(i) or "", name) { return true }
    }
    return false
}

/// Appends a field, keeping any under the same name. Nothing is
/// checked here: a name or a value that cannot go on the wire is an
/// error when the message is written.
pub fn (h: inout Headers) add(name: string, value: string) {
    h.names.push(name.copy())
    h.values.push(value.copy())
}

/// Replaces every field under name with one.
pub fn (h: inout Headers) set(name: string, value: string) {
    h.remove(name)
    h.add(name, value)
}

/// Removes every field under name; nothing happens when there is none.
pub fn (h: inout Headers) remove(name: string) {
    var i: size = 0
    while i < h.names.len() {
        if same(h.names.get(i) or "", name) {
            discard h.names.remove(i)
            discard h.values.remove(i)
        } else {
            i += 1
        }
    }
}

/// The number of fields, a name that repeats counting each time.
pub fn (h: Headers) len() -> size {
    return h.names.len()
}

/// Calls f with every name and value, in order.
pub fn (h: Headers) each(f: fn(string, string)) {
    for i in 0..h.names.len() {
        f(h.names.get(i) or "", h.values.get(i) or "")
    }
}

fn (h: Headers) write_to(sb: inout strbuf) {
    for i in 0..h.names.len() {
        sb.push(h.names.get(i) or "")
        sb.push(": ")
        sb.push(h.values.get(i) or "")
        sb.push("\r\n")
    }
}

// Whether s is a token of RFC 9110: what a method and a header name
// are made of. Not empty, and no space, colon or control character.
fn is_token(s: string) -> bool {
    if s.len() == 0 { return false }
    for i in 0..s.len() {
        let b = s[i]
        let alnum = (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
        if !alnum && !strings.contains("!#$%&'*+-.^_`|~", s[i..i + 1]) { return false }
    }
    return true
}

// Whether s can stand in a line of a head: no control character but
// the tab, so nothing that ends the line.
fn is_text(s: string) -> bool {
    for i in 0..s.len() {
        let b = s[i]
        if (b < 0x20 && b != '\t') || b == 0x7f { return false }
    }
    return true
}

// Whether s can be a Host: one word with nothing that belongs to
// another part of a URL. Empty is not a host.
fn is_host(s: string) -> bool {
    if s.len() == 0 { return false }
    for i in 0..s.len() {
        let b = s[i]
        if b <= 0x20 || b >= 0x7f || strings.contains("/?#@\\\"<>,", s[i..i + 1]) { return false }
    }
    return true
}

// A Content-Length: digits and nothing else, not so many that they
// could overflow.
fn parse_length(s: string) -> Option[size] {
    if s.len() == 0 || s.len() > 18 { return None }
    var n: size = 0
    for i in 0..s.len() {
        if s[i] < '0' || s[i] > '9' { return None }
        n = n * 10 + size(s[i] - '0')
    }
    return Some(n)
}

// A chunk size: hex digits and nothing else, no sign, prefix or
// underscore, and not so many that they could overflow.
fn parse_chunk_size(s: string) -> Option[size] {
    if s.len() == 0 || s.len() > 15 { return None }
    var n: size = 0
    for i in 0..s.len() {
        let b = s[i]
        var d: size = 0
        if b >= '0' && b <= '9' { d = size(b - '0') }
        else if b >= 'a' && b <= 'f' { d = size(b - 'a') + 10 }
        else if b >= 'A' && b <= 'F' { d = size(b - 'A') + 10 }
        else { return None }
        n = n * 16 + d
    }
    return Some(n)
}

// The headers of a message to send: names that are tokens, values
// without a line break.
fn check_headers(h: Headers) -> Result[(), Error] {
    for i in 0..h.names.len() {
        let name = h.names.get(i) or ""
        if !is_token(name) { return Err(Error.Malformed(what: f"header name {shown(name)}")) }
        if !is_text(h.values.get(i) or "") { return Err(Error.Malformed(what: f"value of header {name}: control character")) }
    }
    return Ok(())
}

// ---------------------------------------------------------------------------
// Messages

/// A request: the method, the target as a URL (the path and query
/// alone on the server side, unless the client sent an absolute one),
/// the protocol the peer spoke, headers and the body.
pub struct Request {
    /// The method in capitals: "GET", "POST".
    pub method: string
    /// The target. A client needs it absolute; a server sees the path and
    /// query only, unless the client sent an absolute one.
    pub url: url.Url
    /// The protocol version on the request line: "HTTP/1.1" or "HTTP/1.0".
    pub proto: string
    /// The header fields. Sending adds Host, and Content-Length when there
    /// is a body. One read by the server holds exactly one Host when the
    /// protocol is HTTP/1.1.
    pub headers: Headers
    /// The body, whole and decoded from chunks; "" for none.
    pub body: string
}

/// A request to send: the target is an absolute URL.
pub fn request(method: string, target: string, body: string) -> Result[Request, Error] {
    let u = url.parse(target)?
    return Ok(Request{ method: strings.to_upper(method), url: u, proto: "HTTP/1.1", headers: headers(), body: body.copy() })
}

/// The decoded path of the target.
pub fn (r: Request) path() -> string {
    if r.url.path.len() == 0 { return "/" }
    return r.url.path.copy()
}

/// The first value of a query key.
pub fn (r: Request) query(key: string) -> Option[string] {
    return r.url.query_get(key)
}

/// A response: the status, its reason phrase, headers and the body.
pub struct Response {
    /// The status code: 200, 404.
    pub status: int
    /// The phrase that goes with the status: "OK", "Not Found".
    pub reason: string
    /// The header fields.
    pub headers: Headers
    /// The body, whole and decoded from chunks; "" for none.
    pub body: string
    // Who waits for the connection once this response is written:
    // take_over sets it.
    taker: Option[chan Raw]
}

/// A response with the standard reason phrase for the status.
pub fn response(status: int, body: string) -> Response {
    return Response{ status: status, reason: reason(status), headers: headers(), body: body.copy(), taker: None }
}

/// A response carrying a Content-Type.
pub fn typed(status: int, content_type: string, body: string) -> Response {
    var r = response(status, body)
    r.headers.set("Content-Type", content_type)
    return r
}

/// A redirect to location with the given status (301, 302, 303, 307 or 308).
pub fn redirect(status: int, location: string) -> Response {
    var r = response(status, "")
    r.headers.set("Location", location)
    return r
}

/// Whether the status is 2xx.
pub fn (r: Response) ok() -> bool {
    return r.status >= 200 && r.status < 300
}

/// The standard reason phrase for a status, or "Unknown".
pub fn reason(status: int) -> string {
    return match status {
        100 => "Continue"
        101 => "Switching Protocols"
        200 => "OK"
        201 => "Created"
        202 => "Accepted"
        204 => "No Content"
        206 => "Partial Content"
        301 => "Moved Permanently"
        302 => "Found"
        303 => "See Other"
        304 => "Not Modified"
        307 => "Temporary Redirect"
        308 => "Permanent Redirect"
        400 => "Bad Request"
        401 => "Unauthorized"
        403 => "Forbidden"
        404 => "Not Found"
        405 => "Method Not Allowed"
        408 => "Request Timeout"
        409 => "Conflict"
        410 => "Gone"
        411 => "Length Required"
        413 => "Payload Too Large"
        414 => "URI Too Long"
        415 => "Unsupported Media Type"
        429 => "Too Many Requests"
        431 => "Request Header Fields Too Large"
        500 => "Internal Server Error"
        501 => "Not Implemented"
        502 => "Bad Gateway"
        503 => "Service Unavailable"
        504 => "Gateway Timeout"
        _   => "Unknown"
    }
}

// ---------------------------------------------------------------------------
// Reading messages

// One line of a message head without its CRLF, or None when the input
// ends before a byte of it. No more than max bytes and the line ending
// are read; a line that ends in a bare line feed is refused, and so is
// one that holds a control character other than the tab, a lone
// carriage return among them.
fn read_line[R: io.Reader](r: inout io.BufReader[R], max: size, what: string) -> Result[Option[string], Error] {
    let (text, found) = r.read_until('\n', max + 2)?
    if !found {
        if text.len() == 0 { return Ok(None) }
        if text.len() >= max + 2 { return Err(Error.HeadersTooLarge(what: f"{what} longer than {max} bytes")) }
        return Err(Error.Malformed(what: f"{what}: unexpected end"))
    }
    if text.len() == 0 || text[text.len() - 1] != '\r' {
        return Err(Error.Malformed(what: f"{what}: line ending without a carriage return"))
    }
    let line = text[..text.len() - 1].copy()
    if !is_text(line) { return Err(Error.Malformed(what: f"{what}: control character")) }
    return Ok(Some(line))
}

// s without the spaces and tabs around it: the optional white space of
// a header value, and nothing else.
fn trim_ows(s: string) -> string {
    return strings.trim(s, " \t")
}

/// Header lines up to the empty one.
fn read_headers[R: io.Reader](r: inout io.BufReader[R], lim: Limits) -> Result[Headers, Error] {
    var h = headers()
    loop {
        let line = read_line(&r, lim.max_line, "header line")? or return Err(Error.Malformed(what: "headers: unexpected end"))
        if line.len() == 0 { break }
        if h.len() >= lim.max_headers { return Err(Error.HeadersTooLarge(what: f"more than {lim.max_headers} header fields")) }
        // A line that starts with white space continues the one before
        // it for some readers and not for others.
        if line[0] == ' ' || line[0] == '\t' { return Err(Error.Malformed(what: f"header line {shown(line)}: folded")) }
        let colon = strings.index(line, ":") or return Err(Error.Malformed(what: f"header line {shown(line)}"))
        // No space before the colon either: is_token has none.
        if !is_token(line[..colon]) { return Err(Error.Malformed(what: f"header line {shown(line)}")) }
        h.add(line[..colon], trim_ows(line[colon + 1..]))
    }
    return Ok(h)
}

fn read_exact[R: io.Reader](r: inout io.BufReader[R], n: size) -> Result[string, Error] {
    var sb = strbuf()
    var got: size = 0
    while got < n {
        let chunk = r.read(n - got)?
        if chunk.len() == 0 { return Err(Error.Malformed(what: "body ended early")) }
        got += chunk.len()
        sb.push(chunk)
    }
    return Ok(sb.into_string())
}

fn read_chunked[R: io.Reader](r: inout io.BufReader[R], lim: Limits) -> Result[string, Error] {
    var sb = strbuf()
    loop {
        let line = read_line(&r, lim.max_line, "chunk size")? or return Err(Error.Malformed(what: "chunked body ended early"))
        // An extension after a semicolon is read and ignored; white
        // space may stand before the semicolon and nowhere else.
        let size_text = match strings.index(line, ";") {
            Some(i) => strings.trim_right(line[..i], " \t")
            None    => line.copy()
        }
        let n = parse_chunk_size(size_text) or return Err(Error.Malformed(what: f"chunk size {shown(line)}"))
        if n == 0 { break }
        if n > lim.max_body || sb.len() + n > lim.max_body { return Err(Error.BodyTooLarge(limit: lim.max_body)) }
        sb.push(read_exact(&r, n)?)
        // Exactly the two bytes that end a chunk: one more byte of
        // data than the size said is not looked for further on.
        var end = ""
        while end.len() < 2 {
            let piece = r.read(2 - end.len())?
            if piece.len() == 0 { return Err(Error.Malformed(what: "chunked body ended early")) }
            end = end + piece
        }
        if end != "\r\n" { return Err(Error.Malformed(what: "chunk without its CRLF")) }
    }
    // Trailers, up to the empty line that ends the message: read under
    // the limits of headers, checked as headers are, and dropped.
    discard match read_headers(&r, lim) {
        Ok(trailers) => trailers
        Err(e)       => return Err(match e {
            Malformed(what) => if what == "headers: unexpected end" { Error.Malformed(what: "chunked body ended early") } else { Error.Malformed(what: what.copy()) }
            _               => e
        })
    }
    return Ok(sb.into_string())
}

// The rest of the stream, as far as the limit allows.
fn read_to_close[R: io.Reader](r: inout io.BufReader[R], lim: Limits) -> Result[string, Error] {
    var sb = strbuf()
    loop {
        let chunk = r.read(65536)?
        if chunk.len() == 0 { break }
        if sb.len() + chunk.len() > lim.max_body { return Err(Error.BodyTooLarge(limit: lim.max_body)) }
        sb.push(chunk)
    }
    return Ok(sb.into_string())
}

// How the headers say the body is delimited.
enum Framing {
    Empty
    Length(n: size)
    Chunked
    ToClose
}

// The one way to read the body that the headers allow, or an error
// when they allow two. to_close is what the absence of both headers
// means: the rest of the stream for a response, no body for a request.
fn framing(h: Headers, lim: Limits, to_close: bool) -> Result[Framing, Error] {
    let encodings = h.get_all("Transfer-Encoding")
    let lengths = h.get_all("Content-Length")
    if encodings.len() > 0 {
        if lengths.len() > 0 { return Err(Error.Malformed(what: "message with both Content-Length and Transfer-Encoding")) }
        let te = encodings.get(0) or ""
        if encodings.len() != 1 || !same(te, "chunked") { return Err(Error.Unsupported(what: f"transfer encoding {shown(te)}")) }
        return Ok(Framing.Chunked)
    }
    if lengths.len() > 1 { return Err(Error.Malformed(what: "message with more than one Content-Length")) }
    if lengths.len() == 1 {
        let cl = lengths.get(0) or ""
        let n = parse_length(cl) or return Err(Error.Malformed(what: f"content length {shown(cl)}"))
        if n > lim.max_body { return Err(Error.BodyTooLarge(limit: lim.max_body)) }
        return Ok(Framing.Length(n: n))
    }
    return Ok(if to_close { Framing.ToClose } else { Framing.Empty })
}

fn read_framed[R: io.Reader](r: inout io.BufReader[R], f: Framing, lim: Limits) -> Result[string, Error] {
    return match f {
        Empty     => Ok("")
        Length(n) => read_exact(&r, n)
        Chunked   => read_chunked(&r, lim)
        ToClose   => read_to_close(&r, lim)
    }
}

// The request line: the first line that is not empty, of the two a
// client may put in front of it. None when the peer closed instead.
fn read_request_line[R: io.Reader](r: inout io.BufReader[R], lim: Limits) -> Result[Option[string], Error] {
    for _ in 0..3 {
        let got = read_line(&r, lim.max_line, "request line")
        match own got {
            Ok(line) => {
                let text = line or return Ok(None)
                if text.len() > 0 { return Ok(Some(text)) }
            }
            Err(e)   => return Err(match e {
                HeadersTooLarge(_) => Error.UriTooLong(limit: lim.max_line)
                _                  => e
            })
        }
    }
    return Err(Error.Malformed(what: "request line: empty lines only"))
}

// A request up to the end of its headers, its body still unread, and
// how the body is to be read.
fn read_request_head[R: io.Reader](r: inout io.BufReader[R], lim: Limits) -> Result[Option[(Request, Framing)], Error] {
    let first = read_request_line(&r, lim)? or return Ok(None)
    // Three words with one space between: a tab is not a space, and a
    // second space is a fourth word.
    let words = strings.split(first, " ")
    if words.len() != 3 || strings.contains(first, "\t") { return Err(Error.Malformed(what: f"request line {shown(first)}")) }
    let method = (words.get(0) or "").copy()
    let target = words.get(1) or ""
    let proto = (words.get(2) or "").copy()
    if !is_token(method) { return Err(Error.Malformed(what: f"request line {shown(first)}")) }
    if proto != "HTTP/1.1" && proto != "HTTP/1.0" { return Err(Error.Malformed(what: f"protocol {shown(proto)}")) }
    let u = url.parse(target)?
    // A path, an absolute http URL, or the asterisk of OPTIONS.
    if !strings.starts_with(target, "/") && target != "*" {
        if (u.scheme != "http" && u.scheme != "https") || u.host.len() == 0 { return Err(Error.Malformed(what: f"request target {shown(target)}")) }
    }
    let h = read_headers(&r, lim)?
    // Which host is asked for must not depend on which Host is read.
    let hosts = h.get_all("Host")
    if hosts.len() > 1 { return Err(Error.Malformed(what: "request with more than one Host")) }
    if proto == "HTTP/1.1" && hosts.len() == 0 { return Err(Error.Malformed(what: "request without a Host")) }
    let host = hosts.get(0) or ""
    if host.len() > 0 && !is_host(host) { return Err(Error.Malformed(what: f"Host {shown(host)}")) }
    // Chunks came with 1.1: a 1.0 peer that names them is not one.
    if proto == "HTTP/1.0" && h.contains("Transfer-Encoding") { return Err(Error.Malformed(what: "Transfer-Encoding in an HTTP/1.0 request")) }
    let f = framing(h, lim, false)?
    return Ok(Some((Request{ method: method, url: u, proto: proto, headers: h, body: "" }, f)))
}

/// Reads one request under limits(); None when the peer closed before
/// sending one. What can be read two ways is an error (see the
/// package overview).
pub fn read_request[R: io.Reader](r: inout io.BufReader[R]) -> Result[Option[Request], Error] {
    return read_request_with(&r, limits())
}

/// read_request under limits of the caller's.
pub fn read_request_with[R: io.Reader](r: inout io.BufReader[R], lim: Limits) -> Result[Option[Request], Error] {
    let (head, f) = read_request_head(&r, lim)? or return Ok(None)
    var req = head
    req.body = read_framed(&r, f, lim)?
    return Ok(Some(req))
}

/// Reads one response under the limits of client(); for a HEAD
/// request, or a status without a body, the body is empty whatever the
/// headers say.
pub fn read_response[R: io.Reader](r: inout io.BufReader[R], head: bool) -> Result[Response, Error] {
    return read_response_with(&r, head, client().limits)
}

/// read_response under limits of the caller's.
pub fn read_response_with[R: io.Reader](r: inout io.BufReader[R], head: bool, lim: Limits) -> Result[Response, Error] {
    let first = read_line(&r, lim.max_line, "status line")? or return Err(Error.Malformed(what: "response: no status line"))
    let words = strings.split_n(first, " ", 3)
    let proto = words.get(0) or ""
    let code = words.get(1) or ""
    if words.len() < 2 || (proto != "HTTP/1.1" && proto != "HTTP/1.0") || code.len() != 3 {
        return Err(Error.Malformed(what: f"status line {shown(first)}"))
    }
    let status = int(parse_length(code) or return Err(Error.Malformed(what: f"status line {shown(first)}")))
    let phrase = (words.get(2) or "").copy()
    let h = read_headers(&r, lim)?
    var body = ""
    if !head && status != 204 && status != 304 && !(status >= 100 && status < 200) {
        body = read_framed(&r, framing(h, lim, true)?, lim)?
    }
    return Ok(Response{ status: status, reason: phrase, headers: h, body: body, taker: None })
}

// ---------------------------------------------------------------------------
// Writing messages

fn needs_body(method: string) -> bool {
    return method == "POST" || method == "PUT" || method == "PATCH"
}

/// The request on the wire: the request line, Host first, the headers,
/// Content-Length when there is a body, and the body. It writes what
/// it is given: check_request says whether that is fit to send, and
/// write_request asks it first.
pub fn format_request(req: Request) -> string {
    var sb = strbuf()
    sb.push(req.method)
    sb.push(" ")
    sb.push(req.url.request_uri())
    sb.push(" HTTP/1.1\r\n")
    if !req.headers.contains("Host") {
        sb.push("Host: ")
        sb.push(req.url.host)
        let default_port = (req.url.scheme == "http" && req.url.port == 80) || (req.url.scheme == "https" && req.url.port == 443)
        if req.url.port != 0 && !default_port {
            sb.push(f":{req.url.port}")
        }
        sb.push("\r\n")
    }
    req.headers.write_to(&sb)
    if (req.body.len() > 0 || needs_body(req.method)) && !req.headers.contains("Content-Length") {
        sb.push(f"Content-Length: {req.body.len()}\r\n")
    }
    sb.push("\r\n")
    sb.push(req.body)
    return sb.into_string()
}

/// Whether a request can be sent as one request and nothing else: a
/// method and header names that are tokens, no control character in a
/// value, a host that is one word, a target without a space, no
/// Transfer-Encoding (a body goes out with its length), and no
/// Content-Length other than the length of the body.
pub fn check_request(req: Request) -> Result[(), Error] {
    if !is_token(req.method) { return Err(Error.Malformed(what: f"method {shown(req.method)}")) }
    check_headers(req.headers)?
    if req.headers.contains("Transfer-Encoding") { return Err(Error.Unsupported(what: "Transfer-Encoding on a request to send")) }
    let lengths = req.headers.get_all("Content-Length")
    if lengths.len() > 1 || (lengths.len() == 1 && (parse_length(lengths.get(0) or "") or req.body.len() + 1) != req.body.len()) {
        return Err(Error.Malformed(what: "Content-Length that is not the length of the body"))
    }
    let hosts = req.headers.get_all("Host")
    if hosts.len() > 1 || (hosts.len() == 1 && !is_host(hosts.get(0) or "")) { return Err(Error.Malformed(what: "Host header")) }
    if hosts.len() == 0 && !is_host(req.url.host) { return Err(Error.Malformed(what: "request without a host")) }
    let target = req.url.request_uri()
    for i in 0..target.len() {
        if target[i] <= 0x20 || target[i] == 0x7f { return Err(Error.Malformed(what: "request target: space or control character")) }
    }
    return Ok(())
}

/// Writes format_request(req), once check_request has passed it.
pub fn write_request[W: io.Writer](w: inout W, req: Request) -> Result[(), Error] {
    check_request(req)?
    w.write(format_request(req))?
    return Ok(())
}

/// The response on the wire, with Content-Length always and a
/// text/plain Content-Type when there is a body and no type; head
/// leaves the body out, as a HEAD request wants. A status that has no
/// body, 204, 304 or one below 200, goes without a length and without
/// the body. It writes what it is given: check_response says whether
/// that is fit to send.
pub fn format_response(resp: Response, head: bool) -> string {
    var sb = strbuf()
    sb.push(f"HTTP/1.1 {resp.status} {resp.reason}\r\n")
    resp.headers.write_to(&sb)
    let bodiless = resp.status == 204 || resp.status == 304 || resp.status < 200
    if !resp.headers.contains("Content-Length") && !bodiless {
        sb.push(f"Content-Length: {resp.body.len()}\r\n")
    }
    if resp.body.len() > 0 && !resp.headers.contains("Content-Type") {
        sb.push("Content-Type: text/plain; charset=utf-8\r\n")
    }
    sb.push("\r\n")
    if !head && !bodiless { sb.push(resp.body) }
    return sb.into_string()
}

/// Whether a response can be sent as one response and nothing else: a
/// status of three digits, no control character in the reason or in a
/// header, names that are tokens, no Transfer-Encoding, and a
/// Content-Length, if the handler set one, that is a number.
pub fn check_response(resp: Response) -> Result[(), Error] {
    if resp.status < 100 || resp.status > 999 { return Err(Error.Malformed(what: f"status {resp.status}")) }
    if !is_text(resp.reason) { return Err(Error.Malformed(what: "reason phrase: control character")) }
    check_headers(resp.headers)?
    if resp.headers.contains("Transfer-Encoding") { return Err(Error.Unsupported(what: "Transfer-Encoding on a response to send")) }
    let lengths = resp.headers.get_all("Content-Length")
    if lengths.len() > 1 { return Err(Error.Malformed(what: "more than one Content-Length")) }
    if lengths.len() == 1 {
        discard parse_length(lengths.get(0) or "") or return Err(Error.Malformed(what: "Content-Length that is not a number"))
    }
    return Ok(())
}

/// Writes format_response(resp, head), once check_response has passed
/// it.
pub fn write_response[W: io.Writer](w: inout W, resp: Response, head: bool) -> Result[(), Error] {
    check_response(resp)?
    w.write(format_response(resp, head))?
    return Ok(())
}

// ---------------------------------------------------------------------------
// Client

/// A client: how many redirects it follows, what it calls itself, how
/// long it waits and how much it reads.
pub struct Client {
    /// How many redirects one request may follow; one more fails with
    /// TooManyRedirects, so 0 refuses them all.
    pub max_redirects: int
    /// The User-Agent sent when the request sets none; "" sends none.
    pub user_agent: string
    /// How long one call may take from its first connection to the end of
    /// its last response, redirects included; then it fails with Timeout.
    /// Zero or less is no timeout: the call ends only with the stop
    /// channel or the context it was given, if any.
    pub timeout: time.Duration
    /// How much of a response is read: past these the call fails with
    /// HeadersTooLarge or BodyTooLarge.
    pub limits: Limits
}

/// A client that follows up to 10 redirects, calls itself
/// "aljuna-http/0.1", gives up after 30 seconds, and reads responses
/// with lines of 8192 bytes, 100 header fields and a body of 64 MiB.
pub fn client() -> Client {
    return Client{ max_redirects: 10, user_agent: "aljuna-http/0.1", timeout: 30 * time.second, limits: Limits{ max_line: 8192, max_headers: 100, max_body: 67108864 } }
}

/// Whether an error is the stop channel's doing: the channel or the
/// context given to the call, not the client's own timeout.
pub fn is_cancelled(e: Error) -> bool {
    return match e {
        Io(err) => match err {
            Cancelled => true
            _         => false
        }
        _       => false
    }
}

/// Whether an error is the client's timeout.
pub fn is_timeout(e: Error) -> bool {
    return match e {
        Timeout => true
        _       => false
    }
}

/// The request as this client sends it: with the client's User-Agent
/// and "Connection: close" where the request sets neither, and checked
/// by check_request, so that a request that cannot be sent is an error
/// before anybody is connected to.
pub fn (c: Client) outgoing(req: Request) -> Result[Request, Error] {
    var out = Request{ method: req.method.copy(), url: req.url.copy(), proto: req.proto.copy(), headers: req.headers.copy(), body: req.body.copy() }
    if !out.headers.contains("User-Agent") && c.user_agent.len() > 0 { out.headers.add("User-Agent", c.user_agent) }
    if !out.headers.contains("Connection") { out.headers.add("Connection", "close") }
    check_request(out)?
    return Ok(out)
}

/// One exchange over a stream that is already connected to the
/// request's host, with no redirect followed: out, which outgoing made,
/// is written, and the response is read within the client's limits.
/// The stream comes back with the outcome, for its owner to close.
/// This is what a transport other than TCP builds on.
pub fn (c: Client) exchange_on[S: io.Reader + io.Writer](stream: own S, out: Request) -> (Result[Response, Error], S) {
    var conn = stream
    match write_request(&conn, out) {
        Ok(_)  => { }
        Err(e) => return (Err(e), conn)
    }
    var r = io.buffered(conn)
    let resp = read_response_with(&r, out.method == "HEAD", c.limits)
    return (resp, r.into_source())
}

/// One exchange over http:// on a fresh connection, closed afterwards,
/// with no redirect followed and no timeout but stop, which ends it
/// with Cancelled.
pub fn (c: Client) exchange(req: Request, stop: chan ()) -> Result[Response, Error] {
    if req.url.scheme != "http" {
        if req.url.scheme == "https" { return Err(Error.Unsupported(what: "scheme https: the https package fetches it")) }
        return Err(Error.Unsupported(what: f"scheme {req.url.scheme}"))
    }
    if req.url.host.len() == 0 { return Err(Error.Malformed(what: "request without a host")) }
    // Before the connection: a request that cannot be sent reaches nobody.
    let out = c.outgoing(req)?
    let conn = net.dial_until(req.url.host_port(), stop)?
    let (resp, _) = c.exchange_on(conn, out)
    return resp
}

// Whether two URLs name the same origin: scheme, host and port.
fn same_origin(a: url.Url, b: url.Url) -> bool {
    return a.scheme == b.scheme && same(a.host, b.host) && a.effective_port() == b.effective_port()
}

/// The request that follows req when resp redirects it, or None when
/// resp is the answer: 301, 302 and 303 turn a POST into a GET without
/// its body; 307 and 308 repeat it as it was. A redirect to another
/// origin, which is another scheme, host or port, goes without the
/// request's Authorization, Proxy-Authorization, Cookie and Host:
/// what was meant for one origin is not handed to another on a
/// server's say-so.
pub fn redirected(req: Request, resp: Response) -> Result[Option[Request], Error] {
    let is_redirect = resp.status == 301 || resp.status == 302 || resp.status == 303 || resp.status == 307 || resp.status == 308
    if !is_redirect { return Ok(None) }
    let location = resp.headers.get("Location") or return Ok(None)
    var next = Request{ method: req.method.copy(), url: req.url.resolve(location)?, proto: req.proto.copy(), headers: req.headers.copy(), body: req.body.copy() }
    if resp.status == 303 || ((resp.status == 301 || resp.status == 302) && req.method == "POST") {
        next.method = "GET"
        next.body = ""
        next.headers.remove("Content-Length")
        next.headers.remove("Content-Type")
    }
    if !same_origin(req.url, next.url) {
        next.headers.remove("Authorization")
        next.headers.remove("Proxy-Authorization")
        next.headers.remove("Cookie")
        next.headers.remove("Host")
    }
    return Ok(Some(next))
}

// The exchanges of one call: the request, then each redirect.
fn (c: Client) follow(req: own Request, stop: chan ()) -> Result[Response, Error] {
    var current = req
    var hops = 0
    loop {
        let resp = c.exchange(current, stop)?
        let next = redirected(current, resp)? or return Ok(resp)
        if hops >= c.max_redirects { return Err(Error.TooManyRedirects) }
        hops += 1
        current = next
    }
}

// Ends ctx when stop receives or closes, and itself when ctx is done.
fn relay(stop: own chan (), ctx: own context.Context) {
    select {
        case <-stop:
            ctx.cancel()
        case <-ctx.done():
            { }
    }
}

// Ends ctx at the monotonic time at, marking late; it sleeps in short
// pieces so that it is gone soon after the call it guards.
fn expire(ctx: own context.Context, late: own sync.AtomicInt, at: int) {
    loop {
        if ctx.is_done() { return }
        let left = at - time.now()
        if left <= 0 {
            late.store(1)
            ctx.cancel()
            return
        }
        time.sleep(time.nanoseconds(if left < 50000000 { left } else { 50000000 }))
    }
}

/// The time limit of one call: the channel its connections watch, and
/// whether it was the clock that closed it. A client's deadline() makes
/// one; send does this itself, and a client over another transport
/// does the same around its own exchanges.
pub struct Deadline {
    watched: chan ()
    ctx: context.Context
    late: sync.AtomicInt
    timed: bool
}

/// Starts the client's timeout: the result's stop() is done when stop
/// receives or closes, or when the timeout passes. Without a timeout
/// it is stop itself.
pub fn (c: Client) deadline(stop: own chan ()) -> Deadline {
    let late = sync.atomic(0)
    if c.timeout <= time.Duration(0) {
        return Deadline{ watched: stop, ctx: context.background(), late: late, timed: false }
    }
    // One channel for the connections to watch, ended by the caller's
    // or by the clock.
    let ctx = context.with_cancel(context.background())
    spawn relay(stop, ctx.copy())
    spawn expire(ctx.copy(), late.copy(), time.now() + c.timeout.nanos())
    return Deadline{ watched: ctx.done(), ctx: ctx, late: late, timed: true }
}

/// The channel to give every connection of the call.
pub fn (d: Deadline) stop() -> chan () {
    return d.watched.copy()
}

/// Ends the deadline, which the call must do when it is over; true
/// when the timeout had passed, so that a Cancelled the call ended
/// with is to be reported as Timeout.
pub fn (d: Deadline) finish() -> bool {
    if d.timed { d.ctx.cancel() }
    return d.late.load() == 1
}

/// Sends the request and follows redirects: 301, 302 and 303 turn a
/// POST into a GET without its body; 307 and 308 repeat it as it was.
/// A redirect to another scheme, host or port goes without the
/// request's Authorization, Proxy-Authorization, Cookie and Host. The
/// whole call ends with Timeout once the client's timeout has passed.
pub fn (c: Client) send(req: own Request) -> Result[Response, Error] {
    return c.send_until(req, chan ()(1))
}

/// send, given up with Cancelled once ctx is done.
pub fn (c: Client) send_ctx(ctx: context.Context, req: own Request) -> Result[Response, Error] {
    return c.send_until(req, ctx.done())
}

/// send, given up with Cancelled once stop receives or closes.
pub fn (c: Client) send_until(req: own Request, stop: own chan ()) -> Result[Response, Error] {
    let limit = c.deadline(stop)
    let out = c.follow(req, limit.stop())
    let late = limit.finish()
    return match own out {
        Ok(resp) => Ok(resp)
        Err(e)   => if late && is_cancelled(e) { Err(Error.Timeout) } else { Err(e) }
    }
}

/// Sends a GET for an absolute http:// URL and follows redirects.
/// Every call opens a connection and closes it after the response, and
/// fails with Timeout after the client's timeout.
pub fn (c: Client) get(target: string) -> Result[Response, Error] {
    return c.send(request("GET", target, "")?)
}

/// GET, given up once ctx is done.
pub fn (c: Client) get_ctx(ctx: context.Context, target: string) -> Result[Response, Error] {
    return c.send_ctx(ctx, request("GET", target, "")?)
}

/// POST, given up once ctx is done.
pub fn (c: Client) post_ctx(ctx: context.Context, target: string, content_type: string, body: string) -> Result[Response, Error] {
    var req = request("POST", target, body)?
    req.headers.set("Content-Type", content_type)
    return c.send_ctx(ctx, req)
}

/// Sends a HEAD and follows redirects: the status and headers a GET
/// would answer with, and an empty body.
pub fn (c: Client) head(target: string) -> Result[Response, Error] {
    return c.send(request("HEAD", target, "")?)
}

/// Sends a POST of body under the given Content-Type and follows
/// redirects; a 301, 302 or 303 turns it into a GET without the body.
pub fn (c: Client) post(target: string, content_type: string, body: string) -> Result[Response, Error] {
    var req = request("POST", target, body)?
    req.headers.set("Content-Type", content_type)
    return c.send(req)
}

/// GET with the default client.
pub fn get(target: string) -> Result[Response, Error] {
    return client().get(target)
}

/// POST with the default client.
pub fn post(target: string, content_type: string, body: string) -> Result[Response, Error] {
    return client().post(target, content_type, body)
}

/// GET with the default client, given up once ctx is done.
pub fn get_ctx(ctx: context.Context, target: string) -> Result[Response, Error] {
    return client().get_ctx(ctx, target)
}

// ---------------------------------------------------------------------------
// Server

/// What a server calls with each request.
pub interface Handler {
    /// The response to one request. The server calls it from a task per
    /// connection, on its own copy of the handler, so several calls may
    /// run at once.
    fn handle(req: Request) -> Response
}

/// How a server reads and how long it waits: the settings of serve.
pub struct Server {
    /// How much of a request is read; past these the server answers 431,
    /// 414 or 413 and closes the connection.
    pub limits: Limits
    /// How long a connection has to send the request line and the headers,
    /// from the moment the server starts to wait for a request: the time
    /// an idle connection is kept, and the time a slow one is given. Past
    /// it the server answers 408 and closes. Zero or less is no limit.
    pub header_timeout: time.Duration
    /// How long the body may take to arrive once the headers have.
    pub body_timeout: time.Duration
    /// How long the peer may take to accept the response.
    pub write_timeout: time.Duration
}

/// The settings serve uses: limits(), 10 seconds for a request's head,
/// 60 for its body and 60 for the peer to take the response. A timeout
/// is noticed within an eighth of the shortest one, a quarter of a
/// second at most.
pub fn server() -> Server {
    return Server{ limits: limits(), header_timeout: 10 * time.second, body_timeout: 60 * time.second, write_timeout: 60 * time.second }
}

/// Whether the peer wants the connection closed after this exchange.
fn wants_close(req: Request) -> bool {
    match req.headers.get("Connection") {
        Some(v) => {
            if same(strings.trim_space(v), "close") { return true }
            if same(strings.trim_space(v), "keep-alive") { return false }
        }
        None    => { }
    }
    return req.proto == "HTTP/1.0"
}

// A Watch's state is 0 when no deadline is set, the monotonic time of the
// deadline when one is, and below zero once the connection is over:
// -1 it ended by itself, -2 its deadline passed, -3 the server stopped.
// The channel is closed in the last two cases, by whoever moved state
// there, so it is closed once.

/// One connection's deadline, and the channel its reads and writes
/// watch: a Keeper hands one out for each connection, and serve_stream
/// keeps it.
pub struct Watch {
    state: sync.AtomicInt
    kick: chan ()
    // Never closed: receives for nudge, and when kick closes.
    wake: chan ()
}

/// The channel the connection must watch (set_stop) before it is
/// served: it closes when a deadline passes or the server stops, and
/// that is the only way either ends a wait.
pub fn (w: Watch) stop() -> chan () {
    return w.kick.copy()
}

/// The channel for a read by a task that must also wake for its own
/// side, a response that is ready to be written say, while it waits
/// for the peer: nudge makes it receive once, and so does whatever
/// closes stop(). It never closes, so a read that it ended says
/// nothing about the connection: the task asks arm or disarm whether
/// that is over. Only reads may watch it, since a write that is ended
/// half way leaves a stream nobody can read.
pub fn (w: Watch) reading() -> chan () {
    return w.wake.copy()
}

/// Ends the read that waits on reading(), or the next one if none
/// does now, with Cancelled. Any task may call it, at any time, also
/// once the connection is over.
pub fn (w: Watch) nudge() {
    select {
        case w.wake <- (): { }
        default:           { }
    }
}

fn watch() -> Watch {
    return Watch{ state: sync.atomic(0), kick: chan ()(1), wake: chan ()(1) }
}

/// Sets a deadline d from now for what the connection does next, when
/// it has none: once it passes, the channel of stop() closes and the
/// connection is over. False when the connection is over already. A d
/// of zero or less sets none. For a server over a transport of its
/// own that waits where serve_stream does not, a handshake say.
pub fn (w: Watch) arm(d: time.Duration) -> bool {
    if d <= time.Duration(0) { return w.state.load() >= 0 }
    return w.state.compare_swap(0, time.now() + d.nanos())
}

/// Clears the deadline; false when it passed first, or the server
/// stopped: the connection is then over.
pub fn (w: Watch) disarm() -> bool {
    loop {
        let v = w.state.load()
        if v < 0 { return false }
        if w.state.compare_swap(v, 0) { return true }
    }
}

/// Says that the connection is over, so that the keeper forgets it:
/// what serve_stream and serve_conn do themselves, and what a server
/// that speaks another protocol on the connection must do when it is
/// done. Later calls do nothing.
pub fn (w: Watch) finish() {
    w.end(-1)
}

/// Whether the connection is over because a deadline passed.
pub fn (w: Watch) timed_out() -> bool {
    return w.state.load() == -2
}

// Ends the connection for reason, a state below zero, unless it is
// over already; kick is closed for -2 and -3, and a read on wake ends.
fn (w: Watch) end(reason: int) {
    loop {
        let v = w.state.load()
        if v < 0 { return }
        if w.state.compare_swap(v, reason) {
            if reason != -1 {
                close(w.kick)
                w.nudge()
            }
            return
        }
    }
}

// Ends the connections whose deadline has passed, forgets those that
// are over, and returns the channel of the next tick.
fn sweep(watches: inout List[Watch], tick: time.Duration) -> chan () {
    let now = time.now()
    var live = List[Watch]()
    for w in watches {
        let v = w.state.load()
        if v > 0 && v <= now && w.state.compare_swap(v, -2) {
            close(w.kick)
            w.nudge()
        }
        if w.state.load() >= 0 { live.push(w.copy()) }
    }
    watches = live
    return time.after(tick)
}

// The one task that keeps the deadlines of a server's connections: it
// learns of each connection from incoming, sweeps them every tick, and
// ends them all when shutdown closes.
fn reap(incoming: own chan Watch, shutdown: own chan (), tick: time.Duration) {
    var watches = List[Watch]()
    // Without a timeout there is nothing to tick for.
    var timer = if tick > time.Duration(0) { time.after(tick) } else { chan ()() }
    loop {
        select {
            case w := <-incoming:
                watches.push(w or break)
            case <-shutdown:
                break
            case <-timer:
                timer = sweep(&watches, tick)
        }
    }
    // The connections accepted last may still be on their way here;
    // nothing is sent once shutdown has closed.
    loop {
        select {
            case w := <-incoming:
                watches.push(w or break)
            default:
                break
        }
    }
    for w in watches { w.end(-3) }
}

// The status that answers a request that could not be read, or 0 when
// there is nobody to answer: the peer left, or the server is stopping.
fn refusal(e: Error, w: Watch) -> int {
    return match e {
        Io(_)              => if w.state.load() == -2 { 408 } else { 0 }
        Url(_)             => 400
        Malformed(_)       => 400
        Unsupported(_)     => 501
        HeadersTooLarge(_) => 431
        UriTooLong(_)      => 414
        BodyTooLarge(_)    => 413
        Timeout            => 408
        TooManyRedirects   => 500
    }
}

// Answers with a bare status and asks for the close that follows:
// Last when something was said, Done when there was nobody to say it
// to.
fn refuse[S: io.Reader + io.Writer](r: inout io.BufReader[S], status: int) -> Next {
    if status == 0 { return Next.Done }
    var bad = response(status, strings.to_lower(reason(status)) + "\n")
    bad.headers.set("Connection", "close")
    io.write_source(&r, format_response(bad, false)) or return Next.Done
    return Next.Last
}

// What follows a request that was served.
enum Next {
    // Another request may come on the connection.
    Again
    // The connection is to be closed.
    Done
    // The response that was written is the last one, and the peer may
    // not have finished talking: the connection is closed as hang_up
    // closes one.
    Last
    // The response handed the connection to whoever waits on to.
    Taken(to: chan Raw)
}

// One request and its response, and what follows. can_take says
// whether the caller is able to hand the connection over: where it is
// not, a response that asks for it is answered with 500 instead.
fn serve_one[S: io.Reader + io.Writer, H: Handler](r: inout io.BufReader[S], h: H, cfg: Server, w: Watch, can_take: bool) -> Next {
    // The head, within its time: this is also how long an idle
    // connection is kept.
    if !w.arm(cfg.header_timeout) { return Next.Done }
    let head = read_request_head(&r, cfg.limits)
    let in_time = w.disarm()
    let (first, f) = match own head {
        Ok(got) => got or return Next.Done
        Err(e)  => return refuse(&r, refusal(e, w))
    }
    if !in_time { return refuse(&r, if w.state.load() == -2 { 408 } else { 0 }) }
    // The body, within its own.
    if !w.arm(cfg.body_timeout) { return Next.Done }
    let body = read_framed(&r, f, cfg.limits)
    let body_in_time = w.disarm()
    var req = first
    match own body {
        Ok(text) => req.body = text
        Err(e)   => return refuse(&r, refusal(e, w))
    }
    if !body_in_time { return refuse(&r, if w.state.load() == -2 { 408 } else { 0 }) }
    var close = wants_close(req)
    let head_only = req.method == "HEAD"
    var resp = h.handle(req)
    // A handler that put a line break in a header, perhaps from the
    // request, does not get to write two responses; and one that asks
    // for a connection that cannot be given does not get half of what
    // it asked for.
    var sound = match check_response(resp) {
        Ok(_)  => true
        Err(_) => false
    }
    if !can_take && resp.wants_take_over() { sound = false }
    if !sound {
        discard resp.refuse_take_over()
        resp = response(500, "internal server error\n")
        close = true
    }
    let taken = resp.wants_take_over()
    if close && !taken { resp.headers.set("Connection", "close") }
    if !w.arm(cfg.write_timeout) {
        discard resp.refuse_take_over()
        return Next.Done
    }
    let sent = io.write_source(&r, format_response(resp, head_only))
    let written = w.disarm() && match sent {
        Ok(_)  => true
        Err(_) => false
    }
    if taken {
        if !written {
            discard resp.refuse_take_over()
            return Next.Done
        }
        if let Some(to) = resp.taker { return Next.Taken(to: to.copy()) }
    }
    if !written { return Next.Done }
    return if close { Next.Last } else { Next.Again }
}

/// Serves the requests of one connection with h, under the server's
/// limits and timeouts, until the peer is done, asks for the connection
/// to be closed, sends what cannot be served, or runs out of time. The
/// stream must already watch w.stop(); it comes back for its owner to
/// close, which hang_up does without losing the last response. A
/// server over a transport of its own calls this; it cannot hand the
/// stream to a handler, so a response that asks for it (take_over) is
/// answered with 500. serve_conn is the one that can.
pub fn (s: Server) serve_stream[S: io.Reader + io.Writer, H: Handler](stream: own S, h: H, w: own Watch) -> S {
    var r = io.buffered(stream)
    loop {
        match serve_one(&r, h, s, w, false) {
            Again => continue
            _     => break
        }
    }
    w.end(-1)
    return r.into_source()
}

/// serve_stream for a connection that a handler may take over, which
/// is what serve does with every connection it accepts: the requests
/// are served as serve_stream serves them, and the stream is closed
/// when they are over, as hang_up closes one after a response that is
/// the last. When a response asks for the connection
/// (take_over), it is written, the server's timeouts end there, and
/// the bytes of the stream move through the Raw that the handler's
/// side waits for until that side closes it, the peer goes away or the
/// server stops. The stream must already watch w.stop().
pub fn (s: Server) serve_conn[S: Stream, H: Handler](stream: own S, h: H, w: own Watch) {
    var r = io.buffered(stream)
    loop {
        match serve_one(&r, h, s, w, true) {
            Again     => continue
            Done      => break
            Last      => {
                w.end(-1)
                hang_up(r.into_source())
                return
            }
            Taken(to) => {
                let first = r.buffered()
                let raw = new_raw()
                // The server's stop ends this connection as it ends the
                // others; nothing else of the server's reaches it now.
                spawn relay_stop(w.stop(), raw.copy())
                to <- raw.copy()
                pump(r.into_source(), first, raw)
                w.end(-1)
                return
            }
        }
    }
    w.end(-1)
    r.into_source().close()
}

fn connection[H: Handler + shareable + copyable](conn: own net.Conn, h: own H, cfg: own Server, w: own Watch) {
    var c = conn
    // The connection waits on its own channel: the server's keeper of
    // deadlines closes it when a deadline passes or the server stops.
    c.set_stop(w.stop())
    cfg.serve_conn(c, h, w)
}

// ---------------------------------------------------------------------------
// Connections taken over

/// What a connection must be for a handler to take it over, or for one
/// task to read it while others write: a net.Conn is one, and so is a
/// tls.Conn.
pub interface Stream {
    /// Up to max bytes, waiting for at least one; "" at the end. A read
    /// that the stop channel ends fails with Cancelled and takes
    /// nothing, so that it can be made again.
    fn read(inout, max: size) -> Result[string, io.Error]
    /// Writes all of data, or fails.
    fn write(inout, data: string) -> Result[(), io.Error]
    /// The channel that ends a read or a write that would wait.
    fn set_stop(inout, stop: chan ())
    /// Says that this side has no more to send, as far as the transport
    /// can say it, and goes on reading: net.Conn's close_write.
    fn close_write(inout)
    /// Says goodbye, if the transport has a goodbye, and closes.
    fn close(own)
}

/// Closes a stream this side has said its last word on while the peer
/// may still be talking: a request refused on its first line, with
/// megabytes of it on their way. The sending half is closed first, so
/// the peer reads the answer and then the end; what the peer sent and
/// nobody read is taken off the stream until the peer closes, for
/// half a second or a megabyte at most; then the stream is closed. A
/// plain close over unread bytes makes the system reset the
/// connection, and a reset can destroy the answer before the peer has
/// read it.
pub fn hang_up[S: Stream](stream: own S) {
    var s = stream
    s.set_stop(time.after(500 * time.millisecond))
    s.close_write()
    var taken: size = 0
    while taken <= 1048576 {
        let piece = s.read(65536) or break
        if piece.len() == 0 { break }
        taken += piece.len()
    }
    s.close()
}

// A piece to write and where to say how it went.
struct Outgoing {
    data: string
    done: chan Result[(), io.Error]
}

/// A connection as bytes in both directions, for a protocol other than
/// HTTP: what a handler gets when it takes a connection over, and what
/// take makes of a connection a client dialed. One task owns the stream
/// and does all of its reading and writing, so that one task may recv
/// while any number send, which a stream by itself does not allow. A
/// Raw copies and crosses tasks; every copy is the same connection.
///
/// The task waits in a read of the stream, which a send ends: what
/// the peer sends is passed on as it arrives, and a send goes out at
/// once.
///
/// While a piece is being written to a peer that is slow to take it,
/// nothing is read: what the peer sends meanwhile waits in the
/// system's buffers. A send therefore takes a stop channel, and the
/// caller a timeout.
pub struct Raw {
    incoming: chan Result[string, io.Error]
    outgoing: chan Outgoing
    // Ends the stream's read when there is something to write.
    kick: chan ()
    // Closed when the connection is over, by whoever ended it first.
    quit: chan ()
    over: sync.AtomicInt
    // When the write in progress began, by time.now(); 0 for none.
    writing: sync.AtomicInt
}

fn new_raw() -> Raw {
    return Raw{ incoming: chan Result[string, io.Error](4), outgoing: chan Outgoing(16), kick: chan ()(1), quit: chan ()(1), over: sync.atomic(0), writing: sync.atomic(0) }
}

// What a send on a connection that is over fails with: the system's
// "broken pipe", which has this number wherever the runtime runs.
fn gone() -> io.Error {
    return io.Error.Other(code: 32)
}

/// The next bytes the peer sent, as many as arrived together, 65536 at
/// most; "" once the peer has closed its side or the connection is
/// over. Fails with Cancelled when stop receives or closes first, and
/// nothing is lost: the next recv returns what this one would have.
/// One task receives at a time.
pub fn (r: Raw) recv(stop: chan ()) -> Result[string, io.Error] {
    select {
        case got := <-r.incoming:
            return match own got {
                Some(piece) => piece
                None        => Ok("")
            }
        case <-stop:
            return Err(io.Error.Cancelled)
    }
}

/// Writes all of data, as one piece that no other send cuts into, and
/// returns once the stream has taken it. Any number of tasks may send.
/// When stop receives or closes before the piece is on its way, the
/// send fails with Cancelled and nothing was written; when it does
/// while the piece is half written, the connection is closed, since
/// what follows half a piece cannot be read.
pub fn (r: Raw) send(data: string, stop: chan ()) -> Result[(), io.Error] {
    if r.over.load() != 0 { return Err(gone()) }
    let done = chan Result[(), io.Error](1)
    select {
        case r.outgoing <- Outgoing{ data: data.copy(), done: done.copy() }:
            { }
        case <-r.quit:
            return Err(gone())
        case <-stop:
            return Err(io.Error.Cancelled)
    }
    select {
        case r.kick <- (): { }
        default:           { }
    }
    select {
        case outcome := <-done:
            return outcome or Err(gone())
        case <-r.quit:
            return Err(gone())
        case <-stop:
            r.close()
            return Err(io.Error.Cancelled)
    }
}

/// Ends the connection: the stream says its goodbye and closes, a
/// send in progress fails, and recv returns "". Later calls do
/// nothing.
pub fn (r: Raw) close() {
    if !r.over.compare_swap(0, 1) { return }
    close(r.quit)
    select {
        case r.kick <- (): { }
        default:           { }
    }
}

/// The channel that closes when the connection is over, whoever ended
/// it: a select arm.
pub fn (r: Raw) done() -> chan () {
    return r.quit.copy()
}

/// Whether the connection is over.
pub fn (r: Raw) is_done() -> bool {
    return r.over.load() != 0
}

/// How long the piece being written has been waiting for the peer to
/// take it; zero when nothing is being written. What a task that
/// keeps a write timeout for the connection looks at, to close it.
pub fn (r: Raw) stalled() -> time.Duration {
    let since = r.writing.load()
    if since == 0 { return time.Duration(0) }
    return time.since(since)
}

// Writes one piece and tells its sender how it went; false when the
// stream is of no more use.
fn (r: Raw) put[S: Stream](s: inout S, o: own Outgoing) -> bool {
    s.set_stop(r.quit)
    r.writing.store(time.now())
    let outcome = s.write(o.data)
    r.writing.store(0)
    let ok = match outcome {
        Ok(_)  => true
        Err(_) => false
    }
    o.done <- outcome
    return ok
}

// The task that owns the stream of a Raw. It writes what is queued,
// then reads, and a send kicks it out of a read that waits: the
// stream's stop channel is the kick while it reads and the end of the
// connection while it writes, so a kick never cuts a write short.
// first is what was read from the stream before the Raw was made.
fn pump[S: Stream](stream: own S, first: own string, r: own Raw) {
    var s = stream
    var held = first
    var open = true
    loop {
        if r.over.load() != 0 { break }
        if held.len() > 0 {
            // The reader may be slow; the writers are served meanwhile.
            select {
                case r.incoming <- Ok(held.copy()):
                    held = ""
                case o := <-r.outgoing:
                    if !r.put(&s, o or break) { break }
                case <-r.quit:
                    break
            }
            continue
        }
        if !open {
            // The peer is done sending and may still be listening.
            select {
                case o := <-r.outgoing:
                    if !r.put(&s, o or break) { break }
                case <-r.quit:
                    break
            }
            continue
        }
        var sound = true
        loop {
            select {
                case o := <-r.outgoing:
                    sound = r.put(&s, o or break)
                    if !sound { break }
                default:
                    break
            }
        }
        if !sound { break }
        s.set_stop(r.kick)
        match s.read(65536) {
            Ok(chunk) => {
                if chunk.len() == 0 {
                    open = false
                    close(r.incoming)
                } else {
                    held = chunk
                }
            }
            Err(e)    => match e {
                Cancelled => { }
                _         => {
                    select {
                        case r.incoming <- Err(e): { }
                        case <-r.quit:             { }
                    }
                    break
                }
            }
        }
    }
    if r.over.compare_swap(0, 1) { close(r.quit) }
    if open { close(r.incoming) }
    s.close()
}

// Ends a connection that was taken over when the server stops.
fn relay_stop(stop: own chan (), r: own Raw) {
    select {
        case <-stop:   r.close()
        case <-r.quit: { }
    }
}

/// A Raw over a stream the caller connected, with a task of its own
/// that owns the stream from now on and closes it when the Raw is
/// closed or the peer is gone. first is what was already read from the
/// stream and not used, the buffered() of an io.BufReader for one; it
/// is what the first recv returns.
pub fn take[S: Stream + shareable](stream: own S, first: string) -> Raw {
    let r = new_raw()
    spawn pump(stream, first.copy(), r.copy())
    return r
}

/// The connection a response asked for, on its way: see take_over.
pub struct Taking {
    ch: chan Raw
}

/// Asks the server for the connection itself, once this response has
/// been written: the way into a protocol that starts as an HTTP
/// request, as WebSocket does with a 101. The handler returns the
/// response as usual and gives the Taking to the task that will speak
/// the other protocol, whose wait() returns the connection. The server
/// serves no further request on it and applies no timeout to it; a
/// "Connection: close" is not added to the response.
///
/// Only a connection of HTTP/1.1 that serve accepted can be taken
/// over. Elsewhere the response is replaced by a 500 and wait()
/// returns None.
pub fn (r: inout Response) take_over() -> Taking {
    if let Some(ch) = r.taker { return Taking{ ch: ch.copy() } }
    let ch = chan Raw(1)
    r.taker = Some(ch.copy())
    return Taking{ ch: ch }
}

/// Whether the response asks for the connection (take_over).
pub fn (r: Response) wants_take_over() -> bool {
    return match r.taker {
        Some(_) => true
        None    => false
    }
}

/// Tells whoever waits for the connection of this response that there
/// will be none, wait() returning None, and whether anybody did. For
/// a server that cannot hand its connection over, which then answers
/// with something else.
pub fn (r: inout Response) refuse_take_over() -> bool {
    let ch = (r.taker or return false).copy()
    r.taker = None
    close(ch)
    return true
}

/// The connection, once the server has written the response; None
/// when it could not be handed over: the response could not be
/// written, or the server is not one that hands connections over. It
/// waits for as long as the response is on its way, so a response
/// that is never returned to a server is waited for without end:
/// wait_until bounds that.
pub fn (t: Taking) wait() -> Option[Raw] {
    return <-t.ch
}

/// wait, given up with None once stop receives or closes.
pub fn (t: Taking) wait_until(stop: chan ()) -> Option[Raw] {
    select {
        case got := <-t.ch:
            return got
        case <-stop:
            return None
    }
}

/// The one task that keeps the deadlines of a server's connections,
/// seen from the loop that accepts them.
pub struct Keeper {
    incoming: chan Watch
    shutdown: chan ()
}

/// Starts the task that keeps deadlines for the connections of one
/// listener: a loop that accepts asks it for a Watch per connection,
/// and calls its stop() when accepting ends.
pub fn (s: Server) keeper() -> Keeper {
    let k = Keeper{ incoming: chan Watch(64), shutdown: chan ()(1) }
    spawn reap(k.incoming.copy(), k.shutdown.copy(), s.tick())
    return k
}

/// A Watch for a connection just accepted.
pub fn (k: Keeper) watch() -> Watch {
    let w = watch()
    k.incoming <- w.copy()
    return w
}

/// Ends the keeping: every connection's next wait ends. Call it once.
pub fn (k: Keeper) stop() {
    close(k.shutdown)
}

// How often deadlines are looked at: an eighth of the shortest
// timeout, between 5 ms and 250 ms; 0 when there is none to keep.
fn (s: Server) tick() -> time.Duration {
    var least = time.Duration(0)
    for d in [s.header_timeout, s.body_timeout, s.write_timeout] {
        if d > time.Duration(0) && (least == time.Duration(0) || d < least) { least = d }
    }
    if least == time.Duration(0) { return least }
    var t = time.nanoseconds(least.nanos() / 8)
    if t < 5 * time.millisecond { t = 5 * time.millisecond }
    if t > 250 * time.millisecond { t = 250 * time.millisecond }
    return t
}

/// Accepts connections until accept fails for good; each one is a task
/// that serves requests with a copy of the handler, under these limits
/// and timeouts. A temporary failure (io.Error.is_temporary: no file
/// descriptor left, no memory) does not end the server: it is logged
/// as a warning, and accept is tried again after 5 ms, then twice as
/// long each time up to a second, until a connection is accepted. When
/// accept fails otherwise, as it does once the listener's stop channel
/// fires, every connection's next wait ends too.
pub fn (s: Server) serve[H: Handler + shareable + copyable](l: own net.Listener, h: own H) -> Result[(), Error] {
    let keeper = s.keeper()
    var pause = time.Duration(0)
    loop {
        let conn = match l.accept() {
            Ok(c)  => c
            Err(e) => {
                if e.is_temporary() {
                    pause = net.retry_pause(pause)
                    log.warn(f"http: accept: {e.message()}; trying again in {pause.format()}")
                    time.sleep(pause)
                    continue
                }
                keeper.stop()
                return Err(Error.Io(err: e))
            }
        }
        pause = time.Duration(0)
        spawn connection(conn, h.copy(), s.copy(), keeper.watch())
    }
}

/// serve until ctx is done: accept stops, the listener closes, and
/// every connection's next wait ends. Returns Ok then.
pub fn (s: Server) serve_ctx[H: Handler + shareable + copyable](l: own net.Listener, h: own H, ctx: own context.Context) -> Result[(), Error] {
    var stopping = l
    stopping.set_stop(ctx.done())
    return match s.serve(stopping, h) {
        Ok(_)  => Ok(())
        Err(e) => if is_cancelled(e) { Ok(()) } else { Err(e) }
    }
}

/// Accepts connections until accept fails; each one is a task that
/// serves requests with a copy of the handler, with the limits and
/// timeouts of server().
pub fn serve[H: Handler + shareable + copyable](l: own net.Listener, h: own H) -> Result[(), Error] {
    return server().serve(l, h)
}

/// Listens on "host:port" and serves.
pub fn listen_and_serve[H: Handler + shareable + copyable](addr: string, h: own H) -> Result[(), Error] {
    let l = net.listen(addr)?
    return serve(l, h)
}

/// serve until ctx is done: accept stops, the listener closes, and
/// every connection's next wait ends. Returns Ok then.
pub fn serve_ctx[H: Handler + shareable + copyable](l: own net.Listener, h: own H, ctx: own context.Context) -> Result[(), Error] {
    return server().serve_ctx(l, h, ctx)
}

/// A Handler over a function value: a named function, or a closure
/// without captures, since the server copies it into every
/// connection's task.
pub struct FnHandler[F: fn(Request) -> Response + shareable + copyable] {
    f: F
}

/// Calls the function with the request.
pub fn (h: FnHandler[F]) handle(req: Request) -> Response {
    return (h.f)(req)
}

/// A function as a Handler, for serve and serve_ctx.
pub fn fn_handler[F: fn(Request) -> Response + shareable + copyable](f: own F) -> FnHandler[F] {
    return FnHandler[F]{ f: f }
}

/// serve with a function as the handler.
pub fn serve_fn[F: fn(Request) -> Response + shareable + copyable](l: own net.Listener, f: own F) -> Result[(), Error] {
    return serve(l, fn_handler(f))
}

/// listen_and_serve with a function as the handler.
pub fn listen_and_serve_fn[F: fn(Request) -> Response + shareable + copyable](addr: string, f: own F) -> Result[(), Error] {
    let l = net.listen(addr)?
    return serve_fn(l, f)
}
