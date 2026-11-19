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
// host does. It verifies the server's chain and name, offers
// "http/1.1" by ALPN, and takes the end of a body from the peer's
// close_notify: a server that just hangs up in the middle of a body
// without a length is an error, as it has to be.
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
import "log"
import "net"
import "time"
import "tls"

/// Why an exchange failed: http's reasons, and TLS's own.
pub enum Error {
    /// What http reports: the connection, the URL, the message.
    Http(err: http.Error)
    /// The handshake or the session failed: a certificate that does not
    /// verify, a protocol error, a stream cut short.
    Tls(err: tls.Error)
}

/// The error as one line: http's or tls's message.
pub fn (e: Error) message() -> string {
    return match e {
        Http(err) => err.message()
        Tls(err)  => err.message()
    }
}

/// Whether the error is a stop channel's or a context's doing, not the
/// client's own timeout.
pub fn (e: Error) is_cancelled() -> bool {
    return match e {
        Http(err) => http.is_cancelled(err)
        Tls(err)  => err.is_cancelled()
    }
}

/// Whether the error is the client's timeout.
pub fn (e: Error) is_timeout() -> bool {
    return match e {
        Http(err) => http.is_timeout(err)
        Tls(_)    => false
    }
}

// ---------------------------------------------------------------------------
// Client

/// A client for https:// and http:// URLs.
pub struct Client {
    /// The redirect limit, the User-Agent, the timeout and the limits, as
    /// http's client has them and with its defaults.
    pub http: http.Client
    ctx: tls.Context
}

// The protocols this package speaks, for a Config that names none.
fn with_alpn(config: tls.Config) -> tls.Config {
    var c = config.copy()
    if c.alpn.len() == 0 { c.alpn.push("http/1.1") }
    return c
}

/// A client that trusts the system's roots.
pub fn client() -> Result[Client, Error] {
    return client_with(tls.config())
}

/// A client with its own Config: other roots, a client certificate. The
/// name verified is always the URL's host; "http/1.1" is offered when
/// the Config names no protocol.
pub fn client_with(config: tls.Config) -> Result[Client, Error] {
    let ctx = tls.client_context(with_alpn(config))?
    return Ok(Client{ http: http.client(), ctx: ctx })
}

// One exchange on a fresh connection, over TLS or not as the scheme
// says.
fn (c: Client) exchange(req: http.Request, stop: chan ()) -> Result[http.Response, Error] {
    if req.url.scheme != "https" { return Ok(c.http.exchange(req, stop)?) }
    if req.url.host.len() == 0 { return Err(Error.Http(err: http.Error.Malformed(what: "request without a host"))) }
    // Before the connection: a request that cannot be sent reaches nobody.
    let out = c.http.outgoing(req)?
    let tcp = match net.dial_until(req.url.host_port(), stop.copy()) {
        Ok(tcp) => tcp
        Err(e)  => return Err(Error.Http(err: http.Error.Io(err: e)))
    }
    let conn = c.ctx.client(tcp, req.url.host)?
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
/// loaded on every call: for more than a few, make a client().
pub fn get(target: string) -> Result[http.Response, Error] {
    return client()?.get(target)
}

/// POST with a client that trusts the system's roots.
pub fn post(target: string, content_type: string, body: string) -> Result[http.Response, Error] {
    return client()?.post(target, content_type, body)
}

/// GET with a client that trusts the system's roots, given up once ctx
/// is done.
pub fn get_ctx(ctx: context.Context, target: string) -> Result[http.Response, Error] {
    return client()?.get_ctx(ctx, target)
}

// ---------------------------------------------------------------------------
// Server

/// How a server reads and how long it waits: http's settings, which
/// serve applies to every connection from the moment it is accepted.
pub struct Server {
    /// The limits and the header, body and write timeouts, as http's
    /// server has them and with its defaults. The header timeout covers
    /// the TLS handshake.
    pub http: http.Server
}

/// The settings serve uses: those of http.server().
pub fn server() -> Server {
    return Server{ http: http.server() }
}

// One connection: the handshake, the requests, and a goodbye. The
// session waits on the channel of its Watch, which is the channel of
// the connection under it: a deadline that passes ends the handshake
// or the request in progress.
fn connection[H: http.Handler + shareable + copyable](conn: own tls.Conn, h: own H, cfg: own http.Server, w: own http.Watch) {
    var c = conn
    c.set_stop(w.stop())
    let served = cfg.serve_stream(c, h, w)
    served.close()
}

/// Listens on "host:port" for HTTPS: tls.listen, with "http/1.1" as
/// the protocol when the Config names none.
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
        spawn connection(conn, h.copy(), s.http.copy(), keeper.watch())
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
