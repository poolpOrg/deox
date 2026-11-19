// HTTP/1.1 over net: a client that follows redirects and reads
// Content-Length, chunked and close-delimited bodies, and a server
// that keeps connections alive and hands each request to a Handler.
// Bodies are strings held whole; there is no TLS.
//
//   let resp = http.get("http://example.com/")?
//   if resp.ok() { print(resp.body) }
//   http.listen_and_serve_fn("127.0.0.1:8080", hello)?
import "context"
import "io"
import "net"
import "strings"
import "url"

/// Why an exchange failed. A response with an error status, 404 or
/// 500, is not one of these: it is an Ok response whose ok() is false.
pub enum Error {
    /// The connection failed: the host was not found or refused, the peer
    /// went away, or a stop channel ended the wait (is_cancelled).
    Io(err: io.Error)
    /// The target, or the Location of a redirect, is not a URL.
    Url(err: url.Error)
    /// The peer sent something that is not HTTP, or the request names no
    /// host; what says which part.
    Malformed(what: string)
    /// A scheme other than http, https included, or a transfer encoding
    /// other than chunked.
    Unsupported(what: string)
    /// The redirects went on past the client's max_redirects.
    TooManyRedirects
}

/// The error as one line starting with "http: ".
pub fn (e: Error) message() -> string {
    return match e {
        Io(err)           => f"http: {err.message()}"
        Url(err)          => f"http: {err.message()}"
        Malformed(what)   => f"http: malformed {what}"
        Unsupported(what) => f"http: unsupported {what}"
        TooManyRedirects  => "http: too many redirects"
    }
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

/// Appends a field, keeping any under the same name.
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
    /// The protocol version on the request line: "HTTP/1.1".
    pub proto: string
    /// The header fields. Sending adds Host, and Content-Length when there
    /// is a body.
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
}

/// A response with the standard reason phrase for the status.
pub fn response(status: int, body: string) -> Response {
    return Response{ status: status, reason: reason(status), headers: headers(), body: body.copy() }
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

fn read_line[R: io.Reader](r: inout io.BufReader[R]) -> Result[Option[string], Error] {
    let line = r.read_line()?
    return match line {
        Some(l) => Ok(Some(strings.trim_suffix(l, "\r").copy()))
        None    => Ok(None)
    }
}

/// Header lines up to the empty one.
fn read_headers[R: io.Reader](r: inout io.BufReader[R]) -> Result[Headers, Error] {
    var h = headers()
    loop {
        let line = read_line(&r)? or return Err(Error.Malformed(what: "headers: unexpected end"))
        if line.len() == 0 { break }
        let colon = strings.index(line, ":") or return Err(Error.Malformed(what: f"header line {line}"))
        if colon == 0 { return Err(Error.Malformed(what: f"header line {line}")) }
        h.add(line[..colon], strings.trim_space(line[colon + 1..]))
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

fn read_chunked[R: io.Reader](r: inout io.BufReader[R]) -> Result[string, Error] {
    var sb = strbuf()
    loop {
        let line = read_line(&r)? or return Err(Error.Malformed(what: "chunked body ended early"))
        let size_text = match strings.index(line, ";") {
            Some(i) => strings.trim_space(line[..i])
            None    => strings.trim_space(line)
        }
        let n = strings.parse_int_base(size_text, 16) or return Err(Error.Malformed(what: f"chunk size {line}"))
        if n < 0 { return Err(Error.Malformed(what: f"chunk size {line}")) }
        if n == 0 { break }
        sb.push(read_exact(&r, size(n))?)
        let crlf = read_line(&r)? or return Err(Error.Malformed(what: "chunked body ended early"))
        if crlf.len() != 0 { return Err(Error.Malformed(what: "chunk without its CRLF")) }
    }
    // Trailers, up to the empty line.
    loop {
        let line = read_line(&r)? or break
        if line.len() == 0 { break }
    }
    return Ok(sb.into_string())
}

/// The body the headers announce: chunked, Content-Length, or, when
/// until_close, the rest of the stream.
fn read_body[R: io.Reader](r: inout io.BufReader[R], h: Headers, until_close: bool) -> Result[string, Error] {
    match h.get("Transfer-Encoding") {
        Some(te) => {
            if same(strings.trim_space(te), "chunked") { return read_chunked(&r) }
            return Err(Error.Unsupported(what: f"transfer encoding {te}"))
        }
        None => { }
    }
    match h.get("Content-Length") {
        Some(cl) => {
            let n = strings.parse_int(strings.trim_space(cl)) or return Err(Error.Malformed(what: f"content length {cl}"))
            if n < 0 { return Err(Error.Malformed(what: f"content length {cl}")) }
            return read_exact(&r, size(n))
        }
        None => { }
    }
    if until_close {
        return Ok(r.read_all()?)
    }
    return Ok("")
}

/// Reads one request; None when the peer closed before sending one.
pub fn read_request[R: io.Reader](r: inout io.BufReader[R]) -> Result[Option[Request], Error] {
    var first = ""
    loop {
        let line = read_line(&r)? or return Ok(None)
        if line.len() > 0 { first = line; break }
    }
    let words = strings.split_n(first, " ", 3)
    if words.len() != 3 { return Err(Error.Malformed(what: f"request line {first}")) }
    let method = (words.get(0) or "").copy()
    let target = words.get(1) or ""
    let proto = (words.get(2) or "").copy()
    if !strings.starts_with(proto, "HTTP/1.") { return Err(Error.Malformed(what: f"protocol {proto}")) }
    let u = url.parse(target)?
    let h = read_headers(&r)?
    let body = read_body(&r, h, false)?
    return Ok(Some(Request{ method: method, url: u, proto: proto, headers: h, body: body }))
}

/// Reads one response; for a HEAD request, or a status without a body,
/// the body is empty whatever the headers say.
pub fn read_response[R: io.Reader](r: inout io.BufReader[R], head: bool) -> Result[Response, Error] {
    let first = read_line(&r)? or return Err(Error.Malformed(what: "response: no status line"))
    let words = strings.split_n(first, " ", 3)
    if words.len() < 2 || !strings.starts_with(words.get(0) or "", "HTTP/1.") {
        return Err(Error.Malformed(what: f"status line {first}"))
    }
    let status = strings.parse_int(words.get(1) or "") or return Err(Error.Malformed(what: f"status line {first}"))
    let phrase = (words.get(2) or "").copy()
    let h = read_headers(&r)?
    var body = ""
    if !head && status != 204 && status != 304 && !(status >= 100 && status < 200) {
        body = read_body(&r, h, true)?
    }
    return Ok(Response{ status: status, reason: phrase, headers: h, body: body })
}

// ---------------------------------------------------------------------------
// Writing messages

fn needs_body(method: string) -> bool {
    return method == "POST" || method == "PUT" || method == "PATCH"
}

/// The request on the wire: the request line, Host first, the headers,
/// Content-Length when there is a body, and the body.
pub fn format_request(req: Request) -> string {
    var sb = strbuf()
    sb.push(req.method)
    sb.push(" ")
    sb.push(req.url.request_uri())
    sb.push(" HTTP/1.1\r\n")
    if !req.headers.contains("Host") {
        sb.push("Host: ")
        sb.push(req.url.host)
        if req.url.port != 0 && !(req.url.scheme == "http" && req.url.port == 80) {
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

/// Writes format_request(req).
pub fn write_request[W: io.Writer](w: inout W, req: Request) -> Result[(), Error] {
    w.write(format_request(req))?
    return Ok(())
}

/// The response on the wire, with Content-Length always and a
/// text/plain Content-Type when there is a body and no type; head
/// leaves the body out, as a HEAD request wants.
pub fn format_response(resp: Response, head: bool) -> string {
    var sb = strbuf()
    sb.push(f"HTTP/1.1 {resp.status} {resp.reason}\r\n")
    resp.headers.write_to(&sb)
    if !resp.headers.contains("Content-Length") && resp.status != 204 && resp.status != 304 {
        sb.push(f"Content-Length: {resp.body.len()}\r\n")
    }
    if resp.body.len() > 0 && !resp.headers.contains("Content-Type") {
        sb.push("Content-Type: text/plain; charset=utf-8\r\n")
    }
    sb.push("\r\n")
    if !head && resp.status != 204 && resp.status != 304 { sb.push(resp.body) }
    return sb.into_string()
}

/// Writes format_response(resp, head).
pub fn write_response[W: io.Writer](w: inout W, resp: Response, head: bool) -> Result[(), Error] {
    w.write(format_response(resp, head))?
    return Ok(())
}

// ---------------------------------------------------------------------------
// Client

/// A client: how many redirects it follows and what it calls itself.
pub struct Client {
    /// How many redirects one request may follow; one more fails with
    /// TooManyRedirects, so 0 refuses them all.
    pub max_redirects: int
    /// The User-Agent sent when the request sets none; "" sends none.
    pub user_agent: string
}

/// A client that follows up to 10 redirects and calls itself
/// "aljuna-http/0.1".
pub fn client() -> Client {
    return Client{ max_redirects: 10, user_agent: "aljuna-http/0.1" }
}

/// Whether an error is the stop channel's doing.
pub fn is_cancelled(e: Error) -> bool {
    return match e {
        Io(err) => match err {
            Cancelled => true
            _         => false
        }
        _ => false
    }
}

/// One exchange on a fresh connection, closed afterwards; stop ends
/// it with Cancelled.
fn (c: Client) exchange(req: Request, stop: chan ()) -> Result[Response, Error] {
    if req.url.scheme != "http" { return Err(Error.Unsupported(what: f"scheme {req.url.scheme}")) }
    if req.url.host.len() == 0 { return Err(Error.Malformed(what: "request without a host")) }
    var conn = net.dial_until(req.url.host_port(), stop)?
    var out = Request{ method: req.method.copy(), url: req.url.copy(), proto: req.proto.copy(), headers: req.headers.copy(), body: req.body.copy() }
    if !out.headers.contains("User-Agent") && c.user_agent.len() > 0 { out.headers.add("User-Agent", c.user_agent) }
    if !out.headers.contains("Connection") { out.headers.add("Connection", "close") }
    write_request(&conn, out)?
    var r = io.buffered(conn)
    return read_response(&r, req.method == "HEAD")
}

/// Sends the request and follows redirects: 301, 302 and 303 turn a
/// POST into a GET without its body; 307 and 308 repeat it as it was.
pub fn (c: Client) send(req: own Request) -> Result[Response, Error] {
    return c.send_until(req, chan ()(1))
}

/// send, given up with Cancelled once ctx is done.
pub fn (c: Client) send_ctx(ctx: context.Context, req: own Request) -> Result[Response, Error] {
    return c.send_until(req, ctx.done())
}

/// send, given up with Cancelled once stop receives or closes.
pub fn (c: Client) send_until(req: own Request, stop: own chan ()) -> Result[Response, Error] {
    var current = req
    var hops = 0
    loop {
        let resp = c.exchange(current, stop)?
        let is_redirect = resp.status == 301 || resp.status == 302 || resp.status == 303 || resp.status == 307 || resp.status == 308
        if !is_redirect { return Ok(resp) }
        let location = resp.headers.get("Location") or return Ok(resp)
        if hops >= c.max_redirects { return Err(Error.TooManyRedirects) }
        hops += 1
        let next = current.url.resolve(location)?
        if resp.status == 303 || ((resp.status == 301 || resp.status == 302) && current.method == "POST") {
            current.method = "GET"
            current.body = ""
            current.headers.remove("Content-Length")
            current.headers.remove("Content-Type")
        }
        current.url = next
    }
}

/// Sends a GET for an absolute http:// URL and follows redirects.
/// Every call opens a connection and closes it after the response.
/// There is no timeout: for one, get_ctx.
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

/// Whether the peer wants the connection closed after this exchange.
fn wants_close(req: Request) -> bool {
    match req.headers.get("Connection") {
        Some(v) => {
            if same(strings.trim_space(v), "close") { return true }
            if same(strings.trim_space(v), "keep-alive") { return false }
        }
        None => { }
    }
    return req.proto == "HTTP/1.0"
}

fn connection[H: Handler + shareable + copyable](conn: own net.Conn, h: own H) {
    var r = io.buffered(conn)
    loop {
        let got = match read_request(&r) {
            Ok(got) => got
            Err(e)  => {
                // A stopped connection ends quietly; a bad request is told.
                if is_cancelled(e) { break }
                var bad = response(400, "bad request\n")
                bad.headers.set("Connection", "close")
                discard r.source().write(format_response(bad, false))
                break
            }
        }
        let req = got or break
        let close = wants_close(req)
        var resp = h.handle(req)
        if close { resp.headers.set("Connection", "close") }
        r.source().write(format_response(resp, req.method == "HEAD")) or break
        if close { break }
    }
}

/// Accepts connections until accept fails; each one is a task that
/// serves requests with a copy of the handler.
pub fn serve[H: Handler + shareable + copyable](l: own net.Listener, h: own H) -> Result[(), Error] {
    loop {
        let conn = l.accept()?
        spawn connection(conn, h.copy())
    }
}

/// Listens on "host:port" and serves.
pub fn listen_and_serve[H: Handler + shareable + copyable](addr: string, h: own H) -> Result[(), Error] {
    let l = net.listen(addr)?
    return serve(l, h)
}

/// serve until ctx is done: accept stops, the listener closes, and
/// every connection's next wait ends. Returns Ok then.
pub fn serve_ctx[H: Handler + shareable + copyable](l: own net.Listener, h: own H, ctx: own context.Context) -> Result[(), Error] {
    var stopping = l
    stopping.set_stop(ctx.done())
    return match serve(stopping, h) {
        Ok(_)  => Ok(())
        Err(e) => if is_cancelled(e) { Ok(()) } else { Err(e) }
    }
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
