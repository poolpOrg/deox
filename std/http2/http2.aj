// HTTP/2 (RFC 9113) with HPACK (RFC 7541): the same requests,
// responses and handlers as `http`, many at a time over one
// connection. Most programs never name this package: `https` serves
// HTTP/2 to the clients that ask for it and speaks it to the servers
// that offer it, with the handler and the calls of HTTP/1.1. What is
// here is for the rest: a cleartext server, and a connection of a
// client's own.
//
//   http2.serve(net.listen(":8080")?, handler)?      // h2c and HTTP/1.1
//   let cc = http2.connect(net.dial(addr)?, http2.client())
//   let resp = cc.send(http.client().outgoing(req)?, chan ()(1))?
//
// A cleartext server takes HTTP/2 from a client that starts with it
// ("prior knowledge"); there is no upgrade from HTTP/1.1. Server push
// is not implemented: this side turns it off, and a PUSH_PROMISE ends
// the connection. Priorities are read and not acted on.
//
// Bodies are strings held whole, as in http, so flow control is the
// connection's business and not a handler's: what a peer sends is
// taken and its window given back as it arrives, up to the body
// limit, and a handler that is slow, or never looks at its request,
// holds nothing up. A request body past http's max_body is answered
// with 413 and its stream reset; a response waits for the peer's
// window, a frame per stream in turn.
//
// Both ends are written for a peer that means harm, and each bound is
// a field of Limits or of http's settings:
//
// - a header block, however many CONTINUATION frames it comes in, is
//   refused past max_header_list bytes before it is decoded, and the
//   list it decodes to is cut off at the same size, so a few bytes
//   that stand for megabytes cost a few bytes; the request is
//   answered with 431;
// - a client has max_streams requests in progress, and a stream it
//   resets counts until its handler has returned, so resetting
//   streams does not start handlers without end; more than
//   max_resets resets in ten seconds end the connection;
// - PING, SETTINGS and PRIORITY frames past max_control in ten
//   seconds, and empty DATA, HEADERS or CONTINUATION frames past
//   max_empty, end the connection, all with ENHANCE_YOUR_CALM;
// - a window that would pass 2^31-1 is a FLOW_CONTROL_ERROR;
// - a connection without a stream for the server's header timeout is
//   closed, a request not whole after its body timeout is answered
//   with 408, and a response the client's window has not let out
//   after the write timeout is reset; a deadline that passes also
//   ends the connection, once its other requests are done.
//
// The task that owns a connection cannot wait for its peer and for
// its own side at once. A server's waits for its handlers while any
// runs, and a client's for requests, and each looks at the socket in
// between (http.look_again): what a peer sends while a handler runs,
// and a response to a client, are noticed within an eighth of the
// time since something last happened on the connection, a quarter of
// a second at most. A server with no handler running waits for the
// peer alone, and notices at once.
//
// A request that can be read two ways is refused, as http refuses it:
// a header name with a capital letter, a field of an HTTP/1.1
// connection (Connection, Transfer-Encoding and their kin), a
// pseudo-header out of place or twice, a content-length that is not
// the length of the DATA, an :authority and a Host that differ.
import "http"
import "time"

/// The size of a dynamic table when nothing was agreed otherwise, in
/// bytes as RFC 7541 counts them: SETTINGS_HEADER_TABLE_SIZE's default.
pub let default_table_size: size = 4096

/// What a peer may make a connection hold, beyond what http's limits
/// say of one message.
pub struct Limits {
    /// The most streams in progress at once, which for a server is the
    /// most handlers running for one connection; a request past it is
    /// refused with REFUSED_STREAM, which tells a client to send it
    /// again.
    pub max_streams: size
    /// The most a header block may be, in bytes on the wire and again
    /// once decoded, each field counted as RFC 7541 counts it: its name,
    /// its value and 32 bytes.
    pub max_header_list: size
    /// The window of a connection: how much request or response body
    /// the peer may have on its way, over all streams.
    pub window: size
    /// The most RST_STREAM frames taken from a peer in ten seconds.
    pub max_resets: int
    /// The most PING, SETTINGS and PRIORITY frames taken in ten seconds.
    pub max_control: int
    /// The most frames that carry nothing and end nothing taken in ten
    /// seconds.
    pub max_empty: int
}

/// The limits of server() and client(): 100 streams, header blocks of
/// 64 KiB, a window of 1 MiB, and in any ten seconds 200 resets, 1000
/// control frames and 100 empty frames.
pub fn limits() -> Limits {
    return Limits{ max_streams: 100, max_header_list: 65536, window: 1048576, max_resets: 200, max_control: 1000, max_empty: 100 }
}

/// How a server reads and how long it waits.
pub struct Server {
    /// http's settings: the limits of one request, the header timeout,
    /// which is how long a connection may be without a stream, the body
    /// timeout of a request and the write timeout of a response.
    pub http: http.Server
    /// What a connection may hold.
    pub limits: Limits
}

/// The settings serve uses: http.server() and limits().
pub fn server() -> Server {
    return Server{ http: http.server(), limits: limits() }
}

/// How a client's connection reads and how long it waits.
pub struct Client {
    /// How much of a response is read: http's limits, with http's
    /// client's defaults.
    pub limits: http.Limits
    /// What the connection may hold.
    pub h2: Limits
    /// How long the server may take to accept what is written before
    /// the connection is given up. Zero or less is no limit.
    pub write_timeout: time.Duration
    /// How long a connection without a request in progress is kept.
    /// Zero or less keeps it until the server closes it.
    pub idle_timeout: time.Duration
}

/// A client's defaults: the limits of http.client(), limits(), 60
/// seconds for a write and 90 for an idle connection.
pub fn client() -> Client {
    return Client{ limits: http.client().limits, h2: limits(), write_timeout: 60 * time.second, idle_timeout: 90 * time.second }
}

/// Why a request over HTTP/2 failed. A response with an error status
/// is not one of these.
pub enum Error {
    /// What http reports of any exchange: the connection, a limit, a
    /// response that is malformed, a call that was cancelled.
    Http(err: http.Error)
    /// The server did not act on the request, which may be sent again on
    /// another connection: the connection was going away or over, or
    /// the stream was refused.
    Unprocessed
    /// The server reset the request's stream with this error code.
    Reset(code: int)
    /// The connection ended under the request: code is the error code
    /// of the GOAWAY that ended it, sent or received, and what says
    /// more.
    Closed(code: int, what: string)
}

/// The error as one line starting with "http2: ", or http's own.
pub fn (e: Error) message() -> string {
    return match e {
        Http(err)          => err.message()
        Unprocessed        => "http2: the server did not process the request"
        Reset(code)        => f"http2: stream reset: {code_name(code)}"
        Closed(code, what) => f"http2: connection closed: {code_name(code)}: {what}"
    }
}
