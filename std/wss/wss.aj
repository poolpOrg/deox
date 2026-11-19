// WebSocket over TLS: a client for wss:// URLs, which is `websocket`
// with `tls` underneath, in a package of its own so that a program
// that serves WebSocket or dials ws:// imports `websocket` and links
// no TLS library. The connection, its messages, its limits and its
// options are websocket's; this package makes the TLS session.
//
//   var conn = wss.dial("wss://example.com/feed", websocket.options())?
//   let c = wss.dial_with(target, opts, cfg)?     // other roots, a client certificate
//
// The server's chain and name are verified as `https` verifies them,
// and "http/1.1" is offered by ALPN. A ws:// URL is dialed too, as
// websocket.dial dials it, so one call takes either scheme. A server
// needs nothing from here: a handler under https.serve upgrades with
// websocket.upgrade as one under http.serve does.
import "context"
import "net"
import "time"
import "tls"
import "url"
import "websocket"

/// Why a dial failed: websocket's reasons, and TLS's own.
pub enum Error {
    /// What websocket reports: the URL, the connection, the handshake.
    WebSocket(err: websocket.Error)
    /// The TLS handshake failed: a certificate that does not verify, a
    /// protocol error.
    Tls(err: tls.Error)
}

/// The error as one line: websocket's or tls's message.
pub fn (e: Error) message() -> string {
    return match e {
        WebSocket(err) => err.message()
        Tls(err)       => err.message()
    }
}

/// Connects to a wss:// or ws:// URL and does the opening handshake,
/// trusting the system's roots; the whole within
/// opts.handshake_timeout, past which it fails with websocket's
/// Timeout.
pub fn dial(target: string, opts: websocket.Options) -> Result[websocket.Conn, Error] {
    return dial_ctx(context.background(), target, opts, tls.config())
}

/// dial with a Config of the caller's: other roots, a client
/// certificate. The name verified is the URL's host unless the Config
/// names one.
pub fn dial_with(target: string, opts: websocket.Options, config: tls.Config) -> Result[websocket.Conn, Error] {
    return dial_ctx(context.background(), target, opts, config)
}

/// dial_with, given up with websocket's Cancelled once ctx is done.
pub fn dial_ctx(ctx: context.Context, target: string, opts: websocket.Options, config: tls.Config) -> Result[websocket.Conn, Error] {
    let u = match url.parse(target) {
        Ok(u)  => u
        Err(e) => return Err(Error.WebSocket(err: websocket.Error.Url(what: e.message())))
    }
    if u.scheme != "wss" { return Ok(websocket.dial_ctx(ctx, target, opts)?) }
    if u.host.len() == 0 { return Err(Error.WebSocket(err: websocket.Error.Url(what: "a WebSocket URL without a host"))) }
    // Whose deadline comes first: the handshake's own is reported as
    // Timeout, the context's as the context's doing.
    let at = time.unix_nanos() + opts.handshake_timeout.nanos()
    let mine = opts.handshake_timeout > time.Duration(0) && match ctx.deadline() {
        Some(theirs) => theirs > at
        None         => true
    }
    let limit = if mine { context.with_deadline(ctx, at) } else { context.with_cancel(ctx) }
    let outcome = dial_within(limit, u, target, opts, config)
    let late = mine && match limit.err() {
        Some(why) => match why {
            DeadlineExceeded => true
            Cancelled        => false
        }
        None      => false
    }
    limit.cancel()
    return match own outcome {
        Ok(conn) => Ok(conn)
        Err(e)   => if late && cancelled(e) { Err(Error.WebSocket(err: websocket.Error.Timeout)) } else { Err(e) }
    }
}

// Whether an error is a stop channel's doing.
fn cancelled(e: Error) -> bool {
    return match e {
        WebSocket(err) => match err {
            Cancelled => true
            _         => false
        }
        Tls(err)       => err.is_cancelled()
    }
}

fn dial_within(limit: context.Context, u: url.Url, target: string, opts: websocket.Options, config: tls.Config) -> Result[websocket.Conn, Error] {
    let addr = f"{u.host}:{if u.port != 0 { u.port } else { 443 }}"
    // The connection keeps watching the limit through the two
    // handshakes; the WebSocket connection replaces it afterwards.
    let tcp = match net.dial_until(addr, limit.done()) {
        Ok(tcp) => tcp
        Err(e)  => return Err(Error.WebSocket(err: match e {
            Cancelled => websocket.Error.Cancelled
            _         => websocket.Error.Io(err: e)
        }))
    }
    var cfg = config.copy()
    if cfg.alpn.len() == 0 { cfg.alpn.push("http/1.1") }
    let name = if cfg.server_name.len() > 0 { cfg.server_name.copy() } else { u.host.copy() }
    let secure = match tls.client(tcp, cfg, name) {
        Ok(c)  => c
        Err(e) => return Err(if e.is_cancelled() { Error.WebSocket(err: websocket.Error.Cancelled) } else { Error.Tls(err: e) })
    }
    return Ok(websocket.client(secure, target, opts)?)
}
