// HTTP over TLS: the client and the server of `http` with `tls`
// underneath, in a package of their own so that a program that speaks
// plain HTTP imports `http` and links no TLS library. The messages,
// the handlers and the redirect rules are http's; this package makes
// the connections.
//
//   let resp = https.get("https://example.com/")?
//   let c = https.client_with(cfg)?          // other roots, a client certificate
//   https.listen_and_serve_fn(":8443", tls.server_config("cert.pem", "key.pem"), hello)?
//
// The client fetches http:// URLs too, and follows a redirect from one
// scheme to the other; the scheme is part of the origin, so such a
// redirect goes without the request's credentials, as one to another
// host does. It verifies the server's chain and name, and takes the
// end of an HTTP/1.1 body from the peer's close_notify: a server that
// just hangs up in the middle of a body without a length is an error,
// as it has to be.
//
// Both ends speak HTTP/2 (`http2`) when the other does, by ALPN, and
// HTTP/1.1 otherwise; nothing in a handler or a call says which. A
// server gives each HTTP/2 request to the same handler in a task of
// its own. A client keeps one HTTP/2 connection per origin and sends
// its requests over it, any number at a time, from any number of
// tasks; an HTTP/1.1 exchange has a connection to itself, as in http.
// A Config that names its protocols decides instead: alpn of
// "http/1.1" alone keeps either end to HTTP/1.1, and "h2" alone makes
// a client refuse a server that does not speak HTTP/2.
//
// Everything http bounds is bounded here by the same code: the
// client's limits and timeout, the server's limits and its header,
// body and write timeouts, the refusal of a message that can be read
// two ways. A server's header timeout starts when a connection is
// accepted, so it covers the handshake: a client that connects and
// says nothing, or half of a ClientHello, is closed like one that
// sends half a request line.
import "context"
import "http"
import "http2"
import "log"
import "net"
import "sync"
import "time"
import "tls"

/// Why an exchange failed: http's reasons, TLS's own, and HTTP/2's.
pub enum Error {
    /// What http reports: the connection, the URL, the message.
    Http(err: http.Error)
    /// The handshake or the session failed: a certificate that does not
    /// verify, a protocol error, a stream cut short.
    Tls(err: tls.Error)
    /// What only HTTP/2 can report: the server reset the request's
    /// stream, or ended the connection under it.
    Http2(err: http2.Error)
}

/// The error as one line: http's, tls's or http2's message.
pub fn (e: Error) message() -> string {
    return match e {
        Http(err)  => err.message()
        Tls(err)   => err.message()
        Http2(err) => err.message()
    }
}

/// Whether the error is a stop channel's or a context's doing, not the
/// client's own timeout.
pub fn (e: Error) is_cancelled() -> bool {
    return match e {
        Http(err) => http.is_cancelled(err)
        Tls(err)  => err.is_cancelled()
        Http2(_)  => false
    }
}

/// Whether the error is the client's timeout.
pub fn (e: Error) is_timeout() -> bool {
    return match e {
        Http(err) => http.is_timeout(err)
        _         => false
    }
}

// An error of http2's as this package reports it: what is http's own
// stays http's.
fn from_h2(e: own http2.Error) -> Error {
    return match own e {
        Http(err) => Error.Http(err: err)
        other     => Error.Http2(err: other)
    }
}

// ---------------------------------------------------------------------------
// Client

/// A client for https:// and http:// URLs. It copies and crosses
/// tasks; every copy shares the HTTP/2 connections it keeps, one per
/// origin.
pub struct Client {
    /// The redirect limit, the User-Agent, the timeout and the limits, as
    /// http's client has them and with its defaults.
    pub http: http.Client
    ctx: tls.Context
    // The HTTP/2 connections that are open, by "host:port".
    pool: sync.Mutex[Map[string, http2.ClientConn]]
    // Whether HTTP/1.1 is among the protocols offered: when it is
    // not, a server that does not agree on "h2" is not spoken to.
    http1: bool
}

// The protocols this package speaks, most wanted first, for a Config
// that names none.
fn with_alpn(config: tls.Config) -> tls.Config {
    var c = config.copy()
    if c.alpn.len() == 0 {
        c.alpn.push("h2")
        c.alpn.push("http/1.1")
    }
    return c
}

/// A client that trusts the system's roots.
pub fn client() -> Result[Client, Error] {
    return client_with(tls.config())
}

/// A client with its own Config: other roots, a client certificate. The
/// name verified is always the URL's host. "h2" and "http/1.1" are
/// offered, in that order, when the Config names no protocol; one that
/// names "http/1.1" alone, or "h2" alone, keeps the client to that
/// version.
pub fn client_with(config: tls.Config) -> Result[Client, Error] {
    let offered = with_alpn(config)
    let ctx = tls.client_context(offered)?
    return Ok(Client{ http: http.client(), ctx: ctx, pool: sync.mutex(Map[string, http2.ClientConn]()), http1: offered.alpn.contains("http/1.1") })
}

/// Ends the HTTP/2 connections the client keeps, each once its
/// requests in progress are done. A client that is not closed keeps
/// them until they have been idle for a minute and a half.
pub fn (c: Client) close() {
    c.pool.lock(fn(open) {
        for (_, cc) in open { cc.close() }
        open.clear()
    })
}

// The HTTP/2 connection to an origin, if one is open and has not been
// told to go away.
fn (c: Client) pooled(origin: string) -> Option[http2.ClientConn] {
    return c.pool.get(fn(open) -> Option[http2.ClientConn] {
        let cc = (open.get(origin) or return None).copy()
        if cc.usable() { return Some(cc) }
        discard open.remove(origin)
        return None
    })
}

// One exchange, over TLS or not as the scheme says: on the origin's
// HTTP/2 connection when there is one, or on a fresh connection, which
// becomes the origin's when the server takes "h2".
fn (c: Client) exchange(req: http.Request, stop: chan ()) -> Result[http.Response, Error] {
    if req.url.scheme != "https" { return Ok(c.http.exchange(req, stop)?) }
    if req.url.host.len() == 0 { return Err(Error.Http(err: http.Error.Malformed(what: "request without a host"))) }
    // Before the connection: a request that cannot be sent reaches nobody.
    let out = c.http.outgoing(req)?
    let origin = req.url.host_port()
    if let Some(cc) = c.pooled(origin) {
        match cc.send(out, stop) {
            Ok(resp) => return Ok(resp)
            Err(e)   => match e {
                // The connection was on its way out and the request
                // was not acted on: it goes on a new one.
                Unprocessed => { }
                _           => return Err(from_h2(e))
            }
        }
    }
    let tcp = match net.dial_until(origin, stop.copy()) {
        Ok(tcp) => tcp
        Err(e)  => return Err(Error.Http(err: http.Error.Io(err: e)))
    }
    let conn = c.ctx.client(tcp, req.url.host)?
    if (conn.alpn() or "") == "h2" {
        var settings = http2.client()
        settings.limits = c.http.limits.copy()
        let cc = http2.connect(conn, settings)
        let fresh = cc.copy()
        c.pool.lock(fn(open) {
            if let Some(old) = open.get(origin) { old.close() }
            open.insert(origin.copy(), fresh.copy())
        })
        return match cc.send(out, stop) {
            Ok(resp) => Ok(resp)
            Err(e)   => Err(from_h2(e))
        }
    }
    if !c.http1 {
        conn.close()
        return Err(Error.Http(err: http.Error.Unsupported(what: "HTTP/1.1, which is all the server speaks: the client's Config names h2 alone")))
    }
    let (outcome, used) = c.http.exchange_on(conn, out)
    match own outcome {
        Ok(resp) => {
            used.close()
            return Ok(resp)
        }
        Err(e)   => {
            // What http saw as a failed read may be TLS's to explain.
            return match used.last_error() {
                Some(cause) => Err(Error.Tls(err: cause))
                None        => Err(Error.Http(err: e))
            }
        }
    }
}

// The exchanges of one call: the request, then each redirect, by
// http's rules.
fn (c: Client) follow(req: own http.Request, stop: chan ()) -> Result[http.Response, Error] {
    var current = req
    var hops = 0
    loop {
        let resp = c.exchange(current, stop)?
        let next = http.redirected(current, resp)? or return Ok(resp)
        if hops >= c.http.max_redirects { return Err(Error.Http(err: http.Error.TooManyRedirects)) }
        hops += 1
        current = next
    }
}

/// Sends the request and follows redirects by http's rules, across
/// schemes as well: a redirect to another scheme, host or port goes
/// without the request's Authorization, Proxy-Authorization, Cookie
/// and Host. The whole call ends with http's Timeout once the client's
/// timeout has passed.
pub fn (c: Client) send(req: own http.Request) -> Result[http.Response, Error] {
    return c.send_until(req, chan ()(1))
}

/// send, given up once ctx is done.
pub fn (c: Client) send_ctx(ctx: context.Context, req: own http.Request) -> Result[http.Response, Error] {
    return c.send_until(req, ctx.done())
}

/// send, given up once stop receives or closes.
pub fn (c: Client) send_until(req: own http.Request, stop: own chan ()) -> Result[http.Response, Error] {
    let limit = c.http.deadline(stop)
    let out = c.follow(req, limit.stop())
    let late = limit.finish()
    return match own out {
        Ok(resp) => Ok(resp)
        Err(e)   => if late && e.is_cancelled() { Err(Error.Http(err: http.Error.Timeout)) } else { Err(e) }
    }
}

/// Sends a GET for an absolute URL and follows redirects. Every call
/// opens a connection and closes it after the response.
pub fn (c: Client) get(target: string) -> Result[http.Response, Error] {
    return c.send(http.request("GET", target, "")?)
}

/// GET, given up once ctx is done.
pub fn (c: Client) get_ctx(ctx: context.Context, target: string) -> Result[http.Response, Error] {
    return c.send_ctx(ctx, http.request("GET", target, "")?)
}

/// Sends a HEAD and follows redirects.
pub fn (c: Client) head(target: string) -> Result[http.Response, Error] {
    return c.send(http.request("HEAD", target, "")?)
}

/// Sends a POST of body under the given Content-Type and follows
/// redirects.
pub fn (c: Client) post(target: string, content_type: string, body: string) -> Result[http.Response, Error] {
    var req = http.request("POST", target, body)?
    req.headers.set("Content-Type", content_type)
    return c.send(req)
}

/// POST, given up once ctx is done.
pub fn (c: Client) post_ctx(ctx: context.Context, target: string, content_type: string, body: string) -> Result[http.Response, Error] {
    var req = http.request("POST", target, body)?
    req.headers.set("Content-Type", content_type)
    return c.send_ctx(ctx, req)
}

/// GET with a client that trusts the system's roots. The roots are
/// loaded and a connection made on every call: for more than a few,
/// make a client(), which also keeps its HTTP/2 connections.
pub fn get(target: string) -> Result[http.Response, Error] {
    let c = client()?
    let outcome = c.get(target)
    c.close()
    return outcome
}

/// POST with a client that trusts the system's roots.
pub fn post(target: string, content_type: string, body: string) -> Result[http.Response, Error] {
    let c = client()?
    let outcome = c.post(target, content_type, body)
    c.close()
    return outcome
}

/// GET with a client that trusts the system's roots, given up once ctx
/// is done.
pub fn get_ctx(ctx: context.Context, target: string) -> Result[http.Response, Error] {
    let c = client()?
    let outcome = c.get_ctx(ctx, target)
    c.close()
    return outcome
}

// ---------------------------------------------------------------------------
// Server

/// How a server reads and how long it waits: http's settings, which
/// serve applies to every connection from the moment it is accepted.
pub struct Server {
    /// The limits and the header, body and write timeouts, as http's
    /// server has them and with its defaults. The header timeout is
    /// also the time the TLS handshake has, and the time an HTTP/2
    /// connection may be without a request.
    pub http: http.Server
    /// What an HTTP/2 connection may hold, as http2's server has it and
    /// with its defaults.
    pub http2: http2.Limits
}

/// The settings serve uses: those of http.server() and
/// http2.limits().
pub fn server() -> Server {
    return Server{ http: http.server(), http2: http2.limits() }
}

// One connection: the handshake, the requests in the protocol the
// handshake agreed on, and a goodbye. The session waits on the channel
// of its Watch, which is the channel of the connection under it: a
// deadline that passes ends the handshake or the request in progress.
fn connection[H: http.Handler + shareable + copyable](conn: own tls.Conn, h: own H, cfg: own Server, w: own http.Watch) {
    var c = conn
    c.set_stop(w.stop())
    // The handshake first, within the time a request's head has: what
    // it agreed on says who serves the connection.
    if !w.arm(cfg.http.header_timeout) { return }
    let shaken = c.handshake()
    let in_time = w.disarm()
    let sound = match shaken {
        Ok(_)  => true
        Err(_) => false
    }
    if !in_time || !sound {
        w.finish()
        return
    }
    if (c.alpn() or "") == "h2" {
        let h2 = http2.Server{ http: cfg.http.copy(), limits: cfg.http2.copy() }
        h2.serve_conn(c, h, w, "")
    } else {
        cfg.http.serve_conn(c, h, w)
    }
}

/// Listens on "host:port" for HTTPS: tls.listen, with "h2" and
/// "http/1.1" as the protocols when the Config names none.
pub fn listen(addr: string, config: tls.Config) -> Result[tls.Listener, Error] {
    return Ok(tls.listen(addr, with_alpn(config))?)
}

/// Accepts connections until accept fails for good; each one is a task
/// that does the handshake and serves requests with a copy of the
/// handler, under these limits and timeouts. A temporary failure is
/// logged as a warning and waited out, as http's serve does. When
/// accept fails otherwise, as it does once the listener's stop channel
/// fires, every connection's next wait ends too.
pub fn (s: Server) serve[H: http.Handler + shareable + copyable](l: own tls.Listener, h: own H) -> Result[(), Error] {
    let keeper = s.http.keeper()
    var pause = time.Duration(0)
    loop {
        let conn = match l.accept() {
            Ok(c)  => c
            Err(e) => {
                if e.is_temporary() {
                    pause = net.retry_pause(pause)
                    log.warn(f"https: accept: {e.message()}; trying again in {pause.format()}")
                    time.sleep(pause)
                    continue
                }
                keeper.stop()
                return Err(Error.Tls(err: e))
            }
        }
        pause = time.Duration(0)
        spawn connection(conn, h.copy(), s.copy(), keeper.watch())
    }
}

/// serve until ctx is done: accept stops, the listener closes, and
/// every connection's next wait ends. Returns Ok then.
pub fn (s: Server) serve_ctx[H: http.Handler + shareable + copyable](l: own tls.Listener, h: own H, ctx: own context.Context) -> Result[(), Error] {
    var stopping = l
    stopping.set_stop(ctx.done())
    return match s.serve(stopping, h) {
        Ok(_)  => Ok(())
        Err(e) => if e.is_cancelled() { Ok(()) } else { Err(e) }
    }
}

/// Accepts connections until accept fails, with the limits and
/// timeouts of server().
pub fn serve[H: http.Handler + shareable + copyable](l: own tls.Listener, h: own H) -> Result[(), Error] {
    return server().serve(l, h)
}

/// Listens on "host:port" with the Config's certificate and serves.
pub fn listen_and_serve[H: http.Handler + shareable + copyable](addr: string, config: tls.Config, h: own H) -> Result[(), Error] {
    let l = listen(addr, config)?
    return serve(l, h)
}

/// serve until ctx is done: accept stops, the listener closes, and
/// every connection's next wait ends. Returns Ok then.
pub fn serve_ctx[H: http.Handler + shareable + copyable](l: own tls.Listener, h: own H, ctx: own context.Context) -> Result[(), Error] {
    return server().serve_ctx(l, h, ctx)
}

/// serve with a function as the handler.
pub fn serve_fn[F: fn(http.Request) -> http.Response + shareable + copyable](l: own tls.Listener, f: own F) -> Result[(), Error] {
    return serve(l, http.fn_handler(f))
}

/// listen_and_serve with a function as the handler.
pub fn listen_and_serve_fn[F: fn(http.Request) -> http.Response + shareable + copyable](addr: string, config: tls.Config, f: own F) -> Result[(), Error] {
    let l = listen(addr, config)?
    return serve_fn(l, f)
}
