// WebSocket (RFC 6455): messages in both directions over one
// connection that starts as an HTTP request. A server upgrades a
// request inside an `http` handler; a client dials a ws:// URL. Like
// `http`, this package links no TLS library: a server behind `https`
// upgrades the same way, and `wss` dials wss:// URLs.
//
//   // server: in the handler, for the path that speaks WebSocket
//   return websocket.upgrade(req, websocket.options(), chat)
//   fn chat(conn: own websocket.Conn) { ... }
//
//   // client
//   var conn = websocket.dial("ws://127.0.0.1:8080/chat", websocket.options())?
//   conn.write_text("hello")?
//   match conn.read()? {
//       Text(s)   => print(s)
//       Binary(b) => print(f"{b.len()} bytes")
//   }
//   conn.close(websocket.normal, "")?
//
// A Conn belongs to one task, which reads. sender() gives a handle
// that copies and crosses tasks: any number of tasks may write
// messages, ping and start the close through it while the owner
// reads, and each message goes out whole. Pings are answered and
// close frames are taken care of inside read, so a connection must be
// read for either to happen. A write goes out at once; what the peer
// sends is looked for between writes (http.Raw), so a message that
// arrives after a silence is read within an eighth of the silence, a
// quarter of a second at most.
//
// Both ends are written for a peer that means harm. A message longer
// than Options.max_message, 1 MiB unless set otherwise, or a frame
// longer than max_frame, ends the connection with TooLarge and the
// close code 1009 before it is held in memory; the limit holds for a
// compressed message's size once decompressed. Text that is not UTF-8
// ends it with 1007; a reserved bit or opcode, a control frame that is
// fragmented or longer than 125 bytes, a frame masked the wrong way
// round, a length not in its shortest form or a close code that may
// not be sent end it with 1002. A write that the peer does not take
// within write_timeout, 30 seconds, closes the connection; the closing
// handshake waits close_timeout, 5 seconds, for the peer; a client's
// handshake has handshake_timeout, 30 seconds.
//
// A server checks the Origin header: a browser's request is accepted
// only from the page's own host, unless Options.origins lists the
// origin or any_origin is set. A request without an Origin, which is
// what a program that is not a browser sends, is accepted.
//
// permessage-deflate (RFC 7692) is used when both sides ask for it:
// set Options.compression. Messages shorter than compress_min go out
// as they are. The window is always DEFLATE's 32 KiB: an offer that
// asks this side to compress with a smaller one is declined, and the
// connection goes on without compression.
import "base64"
import "context"
import "http"
import "io"
import "net"
import "rand"
import "sha1"
import "strings"
import "sync"
import "time"
import "url"

/// The close code of an ordinary end.
pub let normal: int = 1000
/// The close code of an endpoint that is going away: a server shutting
/// down, a page being left.
pub let going_away: int = 1001
/// The close code for a peer that broke the protocol.
pub let protocol_error: int = 1002
/// The close code for a kind of data the endpoint cannot take.
pub let unsupported_data: int = 1003
/// What Closed carries when the peer's close frame held no code. It is
/// never sent: close(no_status, "") sends a close frame without one.
pub let no_status: int = 1005
/// What Closed carries when the connection ended without a close
/// frame. It is never sent.
pub let abnormal: int = 1006
/// The close code for text that is not UTF-8.
pub let invalid_payload: int = 1007
/// The close code for a message that breaks the endpoint's policy.
pub let policy_violation: int = 1008
/// The close code for a message too big to take.
pub let too_big: int = 1009
/// The close code of a server that met something it did not expect.
pub let internal_error: int = 1011

/// Why a call failed.
pub enum Error {
    /// The connection failed underneath: the host was not found or
    /// refused, the peer went away, a write was not taken in time.
    Io(err: io.Error)
    /// The target is not a WebSocket URL, or is a wss:// one given to
    /// dial, which the `wss` package dials.
    Url(what: string)
    /// The opening handshake failed. From accept, status is what to
    /// answer the request with (response() makes the answer); from
    /// dial, it is the status the server answered with, or 0 when the
    /// answer was not HTTP or was a 101 that does not hold up.
    Handshake(status: int, what: string)
    /// accept refused the request's Origin; answered with 403.
    Origin(origin: string)
    /// The peer broke the protocol; the connection was closed with
    /// 1002.
    Protocol(what: string)
    /// A text message, or the reason of a close, is not UTF-8; from
    /// read, the connection was closed with 1007.
    InvalidUtf8
    /// A message or a frame is longer than limit bytes; the connection
    /// was closed with 1009.
    TooLarge(limit: size)
    /// The connection is closed. code and reason are the peer's close
    /// frame's: no_status when it held none, abnormal when the
    /// connection ended without one.
    Closed(code: int, reason: string)
    /// A close frame was sent from this side: nothing more can be
    /// written.
    Closing
    /// The call asked for what cannot be sent: a close code that is not
    /// one to send, a reason or a ping longer than a control frame
    /// holds, a message while another is being written in parts.
    Invalid(what: string)
    /// The time allowed ran out: a client's handshake, or the wait for
    /// the peer's close frame.
    Timeout
    /// The stop channel or the context given to the call ended it. A
    /// read that ends so has lost nothing and may be made again.
    Cancelled
}

/// The error as one line starting with "websocket: ".
pub fn (e: Error) message() -> string {
    return match e {
        Io(err)                 => f"websocket: {err.message()}"
        Url(what)               => f"websocket: {what}"
        Handshake(status, what) => if status == 0 { f"websocket: handshake: {what}" } else { f"websocket: handshake: {what} (status {status})" }
        Origin(origin)          => f"websocket: origin {origin} is not allowed"
        Protocol(what)          => f"websocket: protocol error: {what}"
        InvalidUtf8             => "websocket: text that is not UTF-8"
        TooLarge(limit)         => f"websocket: message or frame longer than {limit} bytes"
        Closed(code, reason)    => if reason.len() == 0 { f"websocket: closed ({code})" } else { f"websocket: closed ({code}: {reason})" }
        Closing                 => "websocket: a close frame was sent"
        Invalid(what)           => f"websocket: {what}"
        Timeout                 => "websocket: timeout"
        Cancelled               => "websocket: cancelled"
    }
}

/// The response that answers a request accept refused: 403 for an
/// Origin that is not allowed, 426 with the version this package
/// speaks for another version, 400 otherwise.
pub fn (e: Error) response() -> http.Response {
    return match e {
        Handshake(status, what) => {
            var r = http.response(if status == 0 { 400 } else { status }, what + "\n")
            if status == 426 {
                r.reason = "Upgrade Required"
                r.headers.set("Upgrade", "websocket")
                r.headers.set("Connection", "Upgrade")
                r.headers.set("Sec-WebSocket-Version", "13")
            }
            r
        }
        Origin(_)               => http.response(403, "origin not allowed\n")
        _                       => http.response(400, "bad request\n")
    }
}

/// One message.
pub enum Message {
    /// A text message: UTF-8, checked on the way in and on the way out.
    Text(data: string)
    /// A binary message: any bytes.
    Binary(data: string)
}

/// What a connection is set up with. options() gives the defaults; set
/// fields from there. A field for one side is ignored by the other.
pub struct Options {
    /// Server: the origins a browser's request is accepted from besides
    /// the request's own host, each as the Origin header spells it,
    /// "https://app.example.com"; compared without case.
    pub origins: List[string]
    /// Server: accept a request whatever its Origin. Any page on the
    /// web may then open a connection with its visitor's cookies.
    pub any_origin: bool
    /// The subprotocols, most wanted first. A client offers them and
    /// refuses an answer that names another; a server picks the first of
    /// its own that the client offers, and none when there is none.
    pub subprotocols: List[string]
    /// Client: header fields to send with the handshake, a Cookie, an
    /// Authorization or an Origin. The fields of the handshake itself
    /// cannot be set here.
    pub headers: http.Headers
    /// Ask for permessage-deflate, and use it when the peer asks too.
    pub compression: bool
    /// With compression: ask that neither side keeps its window from
    /// one message to the next, which costs ratio and saves the memory
    /// of a window per connection and direction.
    pub no_context_takeover: bool
    /// The level messages are compressed at, as flate.deflater takes it.
    pub compression_level: int
    /// Messages shorter than this go out uncompressed.
    pub compress_min: size
    /// The longest message read, after decompression; past it the
    /// connection ends with TooLarge.
    pub max_message: size
    /// The longest frame read; past it the connection ends with
    /// TooLarge. A message may still come in any number of frames.
    pub max_frame: size
    /// A message longer than this is written as several frames of this
    /// size; 0 writes every message as one frame.
    pub frame_size: size
    /// How long the peer may take to accept what is written before the
    /// connection is closed. Zero or less is no limit.
    pub write_timeout: time.Duration
    /// How long close waits for the peer's close frame.
    pub close_timeout: time.Duration
    /// Client: how long the connection and the handshake may take.
    /// Zero or less is no limit but the context's.
    pub handshake_timeout: time.Duration
}

/// The defaults: same-origin only, no subprotocol, no compression,
/// messages and frames of up to 1 MiB, every message written as one
/// frame, 30 seconds for a write and for a client's handshake, 5 for
/// the peer's close frame. With compression set: level 6, context
/// kept, messages under 64 bytes left as they are.
pub fn options() -> Options {
    return Options{
        origins: List[string](),
        any_origin: false,
        subprotocols: List[string](),
        headers: http.headers(),
        compression: false,
        no_context_takeover: false,
        compression_level: 6,
        compress_min: 64,
        max_message: 1048576,
        max_frame: 1048576,
        frame_size: 0,
        write_timeout: 30 * time.second,
        close_timeout: 5 * time.second,
        handshake_timeout: 30 * time.second,
    }
}

// ---------------------------------------------------------------------------
// Writing

// What the writers of one connection share behind a lock.
struct Outbox {
    // The compressor, and whether the extension is on.
    packer: Packer
    packing: bool
    // A message is being written in parts: no other may start.
    streaming: bool
}

/// The writing side of a connection: messages, pings and the start of
/// the close. A Sender copies and crosses tasks, and every copy writes
/// to the same connection; a message from one task is never cut by
/// another's. Its calls return once the peer's system has taken the
/// bytes, so a slow peer slows its writers down.
pub struct Sender {
    raw: http.Raw
    box: sync.Mutex[Outbox]
    // 1 once a close frame went out from this side.
    closing: sync.AtomicInt
    // Whether frames are masked: a client's are.
    client: bool
    frame_size: size
    compress_min: size
    // A channel nothing is ever sent on, for sends without a stop.
    never: chan ()
}

fn (s: Sender) key() -> Option[[4]u8] {
    if !s.client { return None }
    var k = [4]u8{}
    rand.fill(&k)
    return Some(k)
}

// Writes one frame.
fn (s: Sender) frame(opcode: u8, fin: bool, rsv1: bool, payload: string) -> Result[(), Error] {
    return match s.raw.send(encode(opcode, fin, rsv1, payload, s.key()), s.never) {
        Ok(_)  => Ok(())
        Err(e) => Err(Error.Io(err: e))
    }
}

// Writes a message whose payload is ready, in as many frames as
// frame_size asks for.
fn (s: Sender) frames(opcode: u8, rsv1: bool, payload: string) -> Result[(), Error] {
    if s.frame_size == 0 || payload.len() <= s.frame_size { return s.frame(opcode, true, rsv1, payload) }
    var at: size = 0
    while at < payload.len() {
        let end = if payload.len() - at > s.frame_size { at + s.frame_size } else { payload.len() }
        s.frame(if at == 0 { opcode } else { op_continuation }, end == payload.len(), rsv1 && at == 0, payload[at..end])?
        at = end
    }
    return Ok(())
}

fn (s: Sender) message(opcode: u8, data: string) -> Result[(), Error] {
    if s.closing.load() != 0 { return Err(Error.Closing) }
    return s.box.get(fn(b) {
        if b.streaming { return Err(Error.Invalid(what: "a message is being written in parts")) }
        if b.packing && data.len() >= s.compress_min {
            let packed = b.packer.message(data)
            return s.frames(opcode, true, packed)
        }
        return s.frames(opcode, false, data)
    })
}

/// Writes a text message; InvalidUtf8, and nothing written, when data
/// is not UTF-8.
pub fn (s: Sender) write_text(data: string) -> Result[(), Error] {
    if !valid_utf8(data) { return Err(Error.InvalidUtf8) }
    return s.message(op_text, data)
}

/// Writes a binary message.
pub fn (s: Sender) write_binary(data: string) -> Result[(), Error] {
    return s.message(op_binary, data)
}

/// Writes a message of either kind.
pub fn (s: Sender) write(m: Message) -> Result[(), Error] {
    return match m {
        Text(data)   => s.write_text(data)
        Binary(data) => s.write_binary(data)
    }
}

fn (s: Sender) control(opcode: u8, data: string) -> Result[(), Error] {
    if data.len() > control_max { return Err(Error.Invalid(what: "control frame longer than 125 bytes")) }
    return s.frame(opcode, true, false, data)
}

/// Sends a ping carrying data, 125 bytes at most. The peer's pong is
/// taken in by the task that reads, and counted: Conn.pongs.
pub fn (s: Sender) ping(data: string) -> Result[(), Error] {
    return s.control(op_ping, data)
}

/// Sends a pong nobody asked for, which a peer may use as a sign of
/// life. Pings are answered without this.
pub fn (s: Sender) pong(data: string) -> Result[(), Error] {
    return s.control(op_pong, data)
}

// Whether a close code may be given to close: what an application may
// say, which leaves out the codes the protocol keeps for itself.
fn sendable(code: int) -> bool {
    return code == no_status || code == 1000 || code == 1001 || code == 1002 || code == 1003 || (code >= 1007 && code <= 1014) || (code >= 3000 && code <= 4999)
}

fn check_close(code: int, reason: string) -> Result[(), Error] {
    if !sendable(code) { return Err(Error.Invalid(what: f"close code {code}")) }
    if reason.len() > control_max - 2 { return Err(Error.Invalid(what: "close reason longer than 123 bytes")) }
    if code == no_status && reason.len() > 0 { return Err(Error.Invalid(what: "a close reason without a code")) }
    if !valid_utf8(reason) { return Err(Error.InvalidUtf8) }
    return Ok(())
}

// Sends the close frame unless one went out already.
fn (s: Sender) say_close(code: int, reason: string) -> Result[(), Error] {
    if !s.closing.compare_swap(0, 1) { return Ok(()) }
    return s.frame(op_close, true, false, close_payload(code, reason))
}

/// Starts the closing handshake: sends a close frame with code and
/// reason, after which nothing more can be written. The task that
/// reads sees the peer's answer as Closed and the connection ends
/// there. code is normal, going_away, another code an endpoint may
/// send, one of 3000 to 4999, or no_status for a frame without one;
/// reason is UTF-8 of 123 bytes at most. A second call does nothing.
pub fn (s: Sender) close(code: int, reason: string) -> Result[(), Error] {
    check_close(code, reason)?
    return s.say_close(code, reason)
}

/// A message written a part at a time, each part a frame: for a
/// message that is not held whole. Between its first write and its
/// close no other message can be written on the connection; pings and
/// the close can.
pub struct MessageWriter {
    tx: Sender
    opcode: u8
    packed: bool
    started: bool
    text: Utf8
}

fn (s: Sender) writer(opcode: u8) -> Result[MessageWriter, Error] {
    if s.closing.load() != 0 { return Err(Error.Closing) }
    let packed = s.box.get(fn(b) -> Result[bool, Error] {
        if b.streaming { return Err(Error.Invalid(what: "a message is being written in parts")) }
        b.streaming = true
        return Ok(b.packing)
    })?
    return Ok(MessageWriter{ tx: s.copy(), opcode: opcode, packed: packed, started: false, text: utf8() })
}

/// Starts a text message written in parts.
pub fn (s: Sender) text_writer() -> Result[MessageWriter, Error] {
    return s.writer(op_text)
}

/// Starts a binary message written in parts.
pub fn (s: Sender) binary_writer() -> Result[MessageWriter, Error] {
    return s.writer(op_binary)
}

// Sends one frame of the message; last ends it.
fn (w: inout MessageWriter) part(data: string, last: bool) -> Result[(), Error] {
    if w.opcode == op_text && (!w.text.feed(data) || (last && !w.text.complete())) { return Err(Error.InvalidUtf8) }
    let opcode = if w.started { op_continuation } else { w.opcode }
    let rsv1 = w.packed && !w.started
    let packed = w.packed
    let tx = w.tx.copy()
    let sent = tx.box.get(fn(b) -> Result[bool, Error] {
        var payload = data.copy()
        if packed {
            payload = b.packer.part(data)
            if last { payload = payload + b.packer.finish() }
        }
        if last { b.streaming = false }
        // A part that compressed to nothing yet has nothing to send.
        if payload.len() == 0 && !last { return Ok(false) }
        tx.frame(opcode, last, rsv1, payload)?
        return Ok(true)
    })?
    if sent { w.started = true }
    return Ok(())
}

/// Writes the next part of the message as one frame. A text message's
/// parts may cut a character in two; the whole must be UTF-8.
pub fn (w: inout MessageWriter) write(data: string) -> Result[(), Error] {
    return w.part(data, false)
}

/// Ends the message. A writer that is dropped without it leaves the
/// message unfinished, and the connection of no use for another.
pub fn (w: own MessageWriter) close() -> Result[(), Error] {
    var last = w
    return last.part("", true)
}

// ---------------------------------------------------------------------------
// Reading

/// One end of a WebSocket connection. The task that owns it reads;
/// writing goes through it too, or through sender() from other tasks.
/// Dropping it closes the connection without a closing handshake:
/// close() is the polite end.
pub struct Conn {
    raw: http.Raw
    tx: Sender
    // Whether this is the server's end: it reads masked frames.
    server: bool
    max_message: size
    max_frame: size
    close_timeout: time.Duration
    proto: string
    compressed: bool
    // Bytes received and not yet parsed, from pos on.
    buf: string
    pos: size
    // The frame whose payload is being read, when reading is true: its
    // header, and its payload so far.
    reading: bool
    head: Header
    pieces: List[string]
    got: size
    // The message being put together: its opcode, 0 between messages,
    // whether it is compressed, its frames so far.
    kind: u8
    packed: bool
    frags: List[string]
    held: size
    text: Utf8
    unpacker: Unpacker
    // Why the connection is over, once it is.
    failed: Option[Error]
    pong_count: sync.AtomicInt
}

// Closes a connection whose write has waited too long for its peer.
fn watchdog(raw: own http.Raw, limit: time.Duration) {
    var tick = time.nanoseconds(limit.nanos() / 4)
    if tick < 5 * time.millisecond { tick = 5 * time.millisecond }
    if tick > 2 * time.second { tick = 2 * time.second }
    loop {
        time.sleep(tick)
        if raw.is_done() { return }
        if raw.stalled() > limit {
            raw.close()
            return
        }
    }
}

// A connection over raw, the handshake done.
fn connect(raw: own http.Raw, server: bool, opts: Options, proto: string, agreed: Option[Agreed]) -> Conn {
    var pack = packer(opts.compression_level, true)
    var unpack = unpacker(true)
    var compressed = false
    if let Some(a) = agreed {
        compressed = true
        pack.takeover = if server { !a.server_no_takeover } else { !a.client_no_takeover }
        unpack.takeover = if server { !a.client_no_takeover } else { !a.server_no_takeover }
    }
    if opts.write_timeout > time.Duration(0) { spawn watchdog(raw.copy(), opts.write_timeout) }
    let tx = Sender{
        raw: raw.copy(),
        box: sync.mutex(Outbox{ packer: pack, packing: compressed, streaming: false }),
        closing: sync.atomic(0),
        client: !server,
        frame_size: opts.frame_size,
        compress_min: opts.compress_min,
        never: chan ()(),
    }
    return Conn{
        raw: raw,
        tx: tx,
        server: server,
        max_message: opts.max_message,
        max_frame: opts.max_frame,
        close_timeout: opts.close_timeout,
        proto: proto.copy(),
        compressed: compressed,
        buf: "",
        pos: 0,
        reading: false,
        head: no_header(),
        pieces: List[string](),
        got: 0,
        kind: 0,
        packed: false,
        frags: List[string](),
        held: 0,
        text: utf8(),
        unpacker: unpack,
        failed: None,
        pong_count: sync.atomic(0),
    }
}

/// Runs when a Conn goes out of scope: the connection is closed.
pub fn (c: own Conn) drop() {
    c.raw.close()
}

/// The subprotocol the handshake agreed on; "" for none.
pub fn (c: Conn) subprotocol() -> string {
    return c.proto.copy()
}

/// Whether the handshake agreed on permessage-deflate.
pub fn (c: Conn) is_compressed() -> bool {
    return c.compressed
}

/// How many pongs the peer has sent, as far as read has seen.
pub fn (c: Conn) pongs() -> int {
    return c.pong_count.load()
}

/// The writing side as a handle of its own, for the tasks that write
/// while this one reads.
pub fn (c: Conn) sender() -> Sender {
    return c.tx.copy()
}

/// Writes a text message: Sender.write_text.
pub fn (c: Conn) write_text(data: string) -> Result[(), Error] {
    return c.tx.write_text(data)
}

/// Writes a binary message: Sender.write_binary.
pub fn (c: Conn) write_binary(data: string) -> Result[(), Error] {
    return c.tx.write_binary(data)
}

/// Writes a message of either kind.
pub fn (c: Conn) write(m: Message) -> Result[(), Error] {
    return c.tx.write(m)
}

/// Sends a ping: Sender.ping.
pub fn (c: Conn) ping(data: string) -> Result[(), Error] {
    return c.tx.ping(data)
}

/// Starts a text message written in parts: Sender.text_writer.
pub fn (c: Conn) text_writer() -> Result[MessageWriter, Error] {
    return c.tx.text_writer()
}

/// Starts a binary message written in parts: Sender.binary_writer.
pub fn (c: Conn) binary_writer() -> Result[MessageWriter, Error] {
    return c.tx.binary_writer()
}

// More bytes from the peer, behind what is not parsed yet.
fn (c: inout Conn) fill(stop: chan ()) -> Result[(), Error] {
    let chunk = match c.raw.recv(stop) {
        Ok(chunk) => chunk
        Err(e)    => return Err(match e {
            Cancelled => Error.Cancelled
            _         => Error.Io(err: e)
        })
    }
    if chunk.len() == 0 { return Err(Error.Closed(code: abnormal, reason: "")) }
    if c.pos >= c.buf.len() {
        c.buf = chunk
    } else {
        c.buf = c.buf[c.pos..] + chunk
    }
    c.pos = 0
    return Ok(())
}

// The next frame, whole and unmasked. Its length is checked against
// the limits before a byte of its payload is kept. A stop leaves what
// was read so far in place, and the next call goes on from there.
fn (c: inout Conn) next_frame(stop: chan ()) -> Result[(Header, string), Error] {
    if !c.reading {
        loop {
            match parse_header(c.buf, c.pos) {
                Ok(found) => {
                    if let Some(h) = found {
                        c.head = h.copy()
                        break
                    }
                }
                Err(what) => return Err(Error.Protocol(what: what.copy()))
            }
            c.fill(stop)?
        }
        if c.head.masked != c.server {
            return Err(Error.Protocol(what: if c.server { "a frame from a client without a mask" } else { "a masked frame from a server" }))
        }
        if c.head.len > c.max_frame { return Err(Error.TooLarge(limit: c.max_frame)) }
        if !c.head.is_control() && c.held + c.head.len > c.max_message { return Err(Error.TooLarge(limit: c.max_message)) }
        c.pos += c.head.size
        c.reading = true
        c.got = 0
        c.pieces.clear()
    }
    while c.got < c.head.len {
        if c.pos >= c.buf.len() { c.fill(stop)? }
        let avail = c.buf.len() - c.pos
        let n = if avail < c.head.len - c.got { avail } else { c.head.len - c.got }
        let piece = c.buf[c.pos..c.pos + n]
        if c.head.masked {
            c.pieces.push(mask(piece, c.head.key, c.got))
        } else {
            c.pieces.push(piece.copy())
        }
        c.pos += n
        c.got += n
    }
    c.reading = false
    let payload = if c.pieces.len() == 1 { (c.pieces.get(0) or "").copy() } else { strings.join(c.pieces, "") }
    c.pieces.clear()
    return Ok((c.head.copy(), payload))
}

// The close code that tells the peer of an error, or 0 when there is
// nothing to tell or nobody to tell it to.
fn code_for(e: Error) -> int {
    return match e {
        Protocol(_) => protocol_error
        InvalidUtf8 => invalid_payload
        TooLarge(_) => too_big
        _           => 0
    }
}

// Ends the connection for e and remembers it: a close frame that says
// why, when the error is the peer's doing and none went out yet, and
// then the connection itself. A read that was only stopped ends
// nothing.
fn (c: inout Conn) fail(e: own Error) -> Error {
    match e {
        Cancelled => return e
        _         => { }
    }
    let code = code_for(e)
    if code != 0 { discard c.tx.say_close(code, "") }
    c.raw.close()
    c.failed = Some(e.copy())
    return e
}

// What is left to do once both close frames have passed: the server
// closes the connection; the client gives the server close_timeout to
// do so, as the protocol asks, and then closes it itself.
fn (c: inout Conn) hang_up() {
    if !c.server {
        let limit = time.after(c.close_timeout)
        loop {
            let chunk = c.raw.recv(limit) or break
            if chunk.len() == 0 { break }
        }
    }
    c.raw.close()
}

// The peer's close frame: it is answered unless this side spoke first,
// and the connection ends. The result is the error read reports.
fn (c: inout Conn) closed_by_peer(payload: string) -> Error {
    let (code, reason) = match parse_close(payload) {
        Ok(said) => said
        Err(e)   => return c.fail(e)
    }
    discard c.tx.say_close(if code == no_status { normal } else { code }, "")
    c.hang_up()
    let e = Error.Closed(code: code, reason: reason)
    c.failed = Some(e.copy())
    return e
}

// One frame taken into the message in progress; the message when the
// frame completes one.
fn (c: inout Conn) take(h: Header, payload: string) -> Result[Option[Message], Error] {
    if h.opcode == op_ping {
        // A pong that cannot be sent shows at the next read.
        discard c.tx.control(op_pong, payload)
        return Ok(None)
    }
    if h.opcode == op_pong {
        discard c.pong_count.add(1)
        return Ok(None)
    }
    if h.opcode == op_continuation {
        if c.kind == 0 { return Err(Error.Protocol(what: "a continuation frame without a message to continue")) }
        if h.rsv1 { return Err(Error.Protocol(what: "a reserved bit is set on a continuation frame")) }
    } else {
        if c.kind != 0 { return Err(Error.Protocol(what: "a new message inside a fragmented one")) }
        if h.rsv1 && !c.compressed { return Err(Error.Protocol(what: "a reserved bit is set")) }
        c.kind = h.opcode
        c.packed = h.rsv1
        c.text = utf8()
    }
    // A text message is checked as its frames come, so that one that
    // goes wrong ends there and not megabytes later.
    if c.kind == op_text && !c.packed && !c.text.feed(payload) { return Err(Error.InvalidUtf8) }
    c.held += payload.len()
    c.frags.push(payload.copy())
    if !h.fin { return Ok(None) }
    var data = if c.frags.len() == 1 { (c.frags.get(0) or "").copy() } else { strings.join(c.frags, "") }
    c.frags.clear()
    c.held = 0
    let kind = c.kind
    c.kind = 0
    if c.packed {
        data = c.unpacker.message(data, c.max_message)?
        if kind == op_text && !valid_utf8(data) { return Err(Error.InvalidUtf8) }
    } else if kind == op_text && !c.text.complete() {
        return Err(Error.InvalidUtf8)
    }
    if kind == op_text { return Ok(Some(Message.Text(data: data))) }
    return Ok(Some(Message.Binary(data: data)))
}

/// The next message, waiting for it. Pings met on the way are
/// answered and pongs counted. The peer's close frame is answered,
/// the connection ends, and the result is Closed with the peer's code
/// and reason; a connection that ends without one is Closed with
/// abnormal. What breaks the protocol or the limits ends the
/// connection with a close frame that says so. Once a read has failed
/// for any of these, every later one fails the same way.
pub fn (c: inout Conn) read() -> Result[Message, Error] {
    let never = c.tx.never.copy()
    return c.read_until(never)
}

/// read, given up with Cancelled once ctx is done. Nothing is lost:
/// the next read goes on where this one stopped.
pub fn (c: inout Conn) read_ctx(ctx: context.Context) -> Result[Message, Error] {
    return c.read_until(ctx.done())
}

/// read, given up with Cancelled once stop receives or closes.
pub fn (c: inout Conn) read_until(stop: chan ()) -> Result[Message, Error] {
    if let Some(e) = c.failed { return Err(e.copy()) }
    loop {
        let (h, payload) = match c.next_frame(stop) {
            Ok(frame) => frame
            Err(e)    => return Err(c.fail(e))
        }
        if h.opcode == op_close { return Err(c.closed_by_peer(payload)) }
        match c.take(h, payload) {
            Ok(done) => {
                if let Some(m) = done { return Ok(m.copy()) }
            }
            Err(e)   => return Err(c.fail(e))
        }
    }
}

/// The closing handshake, from this side: sends a close frame with
/// code and reason (see Sender.close for what they may be), waits up
/// to close_timeout for the peer's, dropping any message that arrives
/// before it, and closes the connection. Ok when the peer answered;
/// Timeout when it did not in time; the connection is closed either
/// way. On a connection that is over already it does nothing.
pub fn (c: own Conn) close(code: int, reason: string) -> Result[(), Error] {
    var conn = c
    match conn.failed {
        Some(_) => return Ok(())
        None    => { }
    }
    check_close(code, reason)?
    conn.tx.say_close(code, reason)?
    let limit = time.after(conn.close_timeout)
    loop {
        match conn.next_frame(limit) {
            Ok((h, _)) => {
                if h.opcode == op_close { break }
            }
            Err(e)     => return Err(match e {
                Cancelled => Error.Timeout
                _         => e
            })
        }
    }
    conn.hang_up()
    return Ok(())
}

// ---------------------------------------------------------------------------
// The handshake

let guid = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// The Sec-WebSocket-Accept that answers a Sec-WebSocket-Key.
fn accept_key(key: string) -> string {
    return base64.encode(sha1.sum(key + guid))
}

// The members of a header that is a comma-separated list, across its
// repetitions, in lower case.
fn list_of(h: http.Headers, name: string) -> List[string] {
    var out = List[string]()
    for value in h.get_all(name) {
        for item in strings.split(value, ",") {
            let word = strings.trim(item, " \t")
            if word.len() > 0 { out.push(strings.to_lower(word)) }
        }
    }
    return out
}

fn refused(status: int, what: string) -> Error {
    return Error.Handshake(status: status, what: what.copy())
}

// Whether an Origin may open a connection: the request's own host
// may, and whatever the options list.
fn origin_allowed(origin: string, host: string, opts: Options) -> bool {
    if opts.any_origin { return true }
    let low = strings.to_lower(origin)
    for allowed in opts.origins {
        if strings.to_lower(allowed) == low { return true }
    }
    let u = url.parse(origin) or return false
    if u.host.len() == 0 { return false }
    let authority = if u.port == 0 { u.host.copy() } else { f"{u.host}:{u.port}" }
    return authority == strings.to_lower(host)
}

/// A connection that accept agreed to, waiting for the server to hand
/// it over: wait() gives the Conn.
pub struct Pending {
    taking: http.Taking
    opts: Options
    proto: string
    agreed: Option[Agreed]
}

/// The connection, once the server has sent the response accept made;
/// None when it could not: the client went away, or the server is not
/// one that hands connections over (http.Response.take_over). It
/// waits for the response to be returned from the handler, so the
/// handler gives the Pending to another task and returns.
pub fn (p: own Pending) wait() -> Option[Conn] {
    let raw = p.taking.wait()?
    return Some(connect(raw, true, p.opts, p.proto, p.agreed.copy()))
}

/// Checks that req asks for a WebSocket connection that opts allows,
/// and makes the 101 response that agrees to it. The handler returns
/// the response and hands the Pending to the task that will speak:
///
///   let (resp, pending) = match websocket.accept(req, opts) {
///       Ok(agreed) => agreed
///       Err(e)     => return e.response()
///   }
///   spawn chat(pending)
///   return resp
///
/// upgrade does all of this. The request must be a GET of HTTP/1.1
/// with the handshake's headers, version 13, and an Origin that is
/// allowed; the errors are Handshake and Origin, whose response() is
/// the answer to give instead. The subprotocol is the first of
/// opts.subprotocols that the client offers.
pub fn accept(req: http.Request, opts: Options) -> Result[(http.Response, Pending), Error] {
    if req.method != "GET" { return Err(refused(400, "a WebSocket handshake is a GET")) }
    if req.proto != "HTTP/1.1" { return Err(refused(400, "a WebSocket handshake needs HTTP/1.1")) }
    if !list_of(req.headers, "Upgrade").contains("websocket") || !list_of(req.headers, "Connection").contains("upgrade") {
        return Err(refused(426, "not a WebSocket handshake"))
    }
    let versions = req.headers.get_all("Sec-WebSocket-Version")
    if versions.len() != 1 || strings.trim(versions.get(0) or "", " \t") != "13" {
        return Err(refused(426, "unsupported WebSocket version"))
    }
    let keys = req.headers.get_all("Sec-WebSocket-Key")
    let key = strings.trim(keys.get(0) or "", " \t")
    if keys.len() != 1 || (base64.decode(key) or "").len() != 16 {
        return Err(refused(400, "bad Sec-WebSocket-Key"))
    }
    let origins = req.headers.get_all("Origin")
    if origins.len() > 1 { return Err(refused(400, "more than one Origin")) }
    if let Some(origin) = origins.get(0) {
        if !origin_allowed(origin, req.headers.get("Host") or "", opts) { return Err(Error.Origin(origin: origin.copy())) }
    }
    var resp = http.response(101, "")
    resp.headers.set("Upgrade", "websocket")
    resp.headers.set("Connection", "Upgrade")
    resp.headers.set("Sec-WebSocket-Accept", accept_key(key))
    var proto = ""
    let offered = list_of_exact(req.headers, "Sec-WebSocket-Protocol")
    for mine in opts.subprotocols {
        if offered.contains(mine) {
            proto = mine.copy()
            break
        }
    }
    if proto.len() > 0 { resp.headers.set("Sec-WebSocket-Protocol", proto) }
    var agreed: Option[Agreed] = None
    if opts.compression {
        let offers = parse_extensions(req.headers.get_all("Sec-WebSocket-Extensions")) or return Err(refused(400, "bad Sec-WebSocket-Extensions"))
        for offer in offers {
            if offer.name != extension_name { continue }
            if let Some(a) = accept_offer(offer, opts.no_context_takeover) {
                resp.headers.set("Sec-WebSocket-Extensions", a.header())
                agreed = Some(a)
                break
            }
        }
    }
    let taking = resp.take_over()
    return Ok((resp, Pending{ taking: taking, opts: opts.copy(), proto: proto, agreed: agreed }))
}

// list_of, keeping case: subprotocol names are compared as written.
fn list_of_exact(h: http.Headers, name: string) -> List[string] {
    var out = List[string]()
    for value in h.get_all(name) {
        for item in strings.split(value, ",") {
            let word = strings.trim(item, " \t")
            if word.len() > 0 { out.push(word) }
        }
    }
    return out
}

fn serve_with[F: fn(own Conn) + shareable + copyable](p: own Pending, f: own F) {
    let conn = p.wait() or return
    f(conn)
}

/// The response to a request that asks for a WebSocket connection:
/// the 101 that accept makes, with a new task that calls f with the
/// connection once the server has handed it over; or the refusal, when
/// accept refuses the request. f is a named function, or a closure
/// without captures. It owns the connection: when it returns without
/// close, the connection is dropped.
pub fn upgrade[F: fn(own Conn) + shareable + copyable](req: http.Request, opts: Options, f: own F) -> http.Response {
    match accept(req, opts) {
        Ok((resp, pending)) => {
            spawn serve_with(pending, f)
            return resp
        }
        Err(e)              => return e.response()
    }
}

// The header fields of the handshake, which Options.headers may not
// set.
fn reserved(name: string) -> bool {
    let low = strings.to_lower(name)
    return low == "host" || low == "upgrade" || low == "connection" || low == "content-length" || low == "transfer-encoding" || strings.starts_with(low, "sec-websocket-")
}

/// A client's handshake over a stream that is already connected to the
/// target's host, for a transport other than dial's: a tls.Conn, which
/// is how `wss` dials. The stream is closed when the connection is.
/// target is the ws:// or wss:// URL, of which the host and the path
/// are sent. The stream's own stop channel bounds the handshake, and
/// opts.handshake_timeout does not.
pub fn client[S: http.Stream + shareable](stream: own S, target: string, opts: Options) -> Result[Conn, Error] {
    let u = parse_target(target)?
    return shake(stream, u, opts)
}

// The target as a URL, its scheme checked.
fn parse_target(target: string) -> Result[url.Url, Error] {
    let u = match url.parse(target) {
        Ok(u)  => u
        Err(e) => return Err(Error.Url(what: e.message()))
    }
    if u.scheme != "ws" && u.scheme != "wss" { return Err(Error.Url(what: f"scheme {u.scheme}: a WebSocket URL starts with ws:// or wss://")) }
    if u.host.len() == 0 { return Err(Error.Url(what: "a WebSocket URL without a host")) }
    if u.fragment.len() > 0 { return Err(Error.Url(what: "a WebSocket URL has no fragment")) }
    return Ok(u)
}

fn port_of(u: url.Url) -> int {
    if u.port != 0 { return u.port }
    return if u.scheme == "wss" { 443 } else { 80 }
}

fn handshake_failed(e: http.Error) -> Error {
    return match e {
        Io(err) => match err {
            Cancelled => Error.Cancelled
            _         => Error.Io(err: err)
        }
        _       => Error.Handshake(status: 0, what: e.message())
    }
}

// The opening handshake of a client on stream, and the connection.
fn shake[S: http.Stream + shareable](stream: own S, u: url.Url, opts: Options) -> Result[Conn, Error] {
    // The request goes out through http, which refuses a header that
    // could be read as two.
    var as_http = u.copy()
    as_http.scheme = if u.scheme == "wss" { "https" } else { "http" }
    as_http.fragment = ""
    let key = base64.encode(rand.bytes(16))
    var headers = http.headers()
    headers.add("Upgrade", "websocket")
    headers.add("Connection", "Upgrade")
    headers.add("Sec-WebSocket-Key", key)
    headers.add("Sec-WebSocket-Version", "13")
    for p in opts.subprotocols {
        if !is_token(p) { return Err(Error.Invalid(what: f"subprotocol {p}")) }
    }
    if opts.subprotocols.len() > 0 { headers.add("Sec-WebSocket-Protocol", strings.join(opts.subprotocols, ", ")) }
    if opts.compression { headers.add("Sec-WebSocket-Extensions", offer_header(opts.no_context_takeover)) }
    let extra = opts.headers.copy()
    var bad = ""
    extra.each(fn(name, value) {
        if reserved(name) { bad = name.copy() }
    })
    if bad.len() > 0 { return Err(Error.Invalid(what: f"header {bad} belongs to the handshake")) }
    for name in header_names(extra) {
        for value in extra.get_all(name) { headers.add(name, value) }
    }
    let req = http.Request{ method: "GET", url: as_http, proto: "HTTP/1.1", headers: headers, body: "" }
    var s = stream
    match http.write_request(&s, req) {
        Ok(_)  => { }
        Err(e) => return Err(handshake_failed(e))
    }
    var r = io.buffered(s)
    let resp = match http.read_response_with(&r, true, http.limits()) {
        Ok(resp) => resp
        Err(e)   => return Err(handshake_failed(e))
    }
    if resp.status != 101 { return Err(Error.Handshake(status: resp.status, what: f"the server answered {resp.status} {resp.reason}")) }
    if !list_of(resp.headers, "Upgrade").contains("websocket") || !list_of(resp.headers, "Connection").contains("upgrade") {
        return Err(refused(0, "a 101 that does not switch to websocket"))
    }
    let accepts = resp.headers.get_all("Sec-WebSocket-Accept")
    if accepts.len() != 1 || strings.trim(accepts.get(0) or "", " \t") != accept_key(key) {
        return Err(refused(0, "wrong Sec-WebSocket-Accept"))
    }
    let protos = list_of_exact(resp.headers, "Sec-WebSocket-Protocol")
    var proto = ""
    if protos.len() > 1 { return Err(refused(0, "more than one subprotocol")) }
    if let Some(p) = protos.get(0) {
        if !opts.subprotocols.contains(p) { return Err(refused(0, f"a subprotocol that was not offered: {p}")) }
        proto = p.copy()
    }
    var agreed: Option[Agreed] = None
    let answers = parse_extensions(resp.headers.get_all("Sec-WebSocket-Extensions")) or return Err(refused(0, "bad Sec-WebSocket-Extensions"))
    for answer in answers {
        let fresh = match agreed {
            Some(_) => false
            None    => true
        }
        if answer.name != extension_name || !opts.compression || !fresh { return Err(refused(0, f"an extension that was not offered: {answer.name}")) }
        agreed = Some(match check_answer(answer, opts.no_context_takeover) {
            Ok(a)     => a
            Err(what) => return Err(refused(0, what))
        })
    }
    let first = r.buffered()
    let raw = http.take(r.into_source(), first)
    return Ok(connect(raw, false, opts, proto, agreed))
}

// The distinct names of a set of headers, in order.
fn header_names(h: http.Headers) -> List[string] {
    var names = List[string]()
    h.each(fn(name, value) {
        let low = strings.to_lower(name)
        if !names.contains(low) { names.push(low) }
    })
    return names
}

/// Connects to a ws:// URL and does the opening handshake, with what
/// opts says of headers, subprotocols and compression; the whole
/// within opts.handshake_timeout, past which it fails with Timeout. A
/// wss:// URL is refused with an error that names the `wss` package,
/// whose dial takes both schemes.
pub fn dial(target: string, opts: Options) -> Result[Conn, Error] {
    return dial_ctx(context.background(), target, opts)
}

/// dial, given up with Cancelled once ctx is done.
pub fn dial_ctx(ctx: context.Context, target: string, opts: Options) -> Result[Conn, Error] {
    let u = parse_target(target)?
    if u.scheme == "wss" { return Err(Error.Url(what: "scheme wss: the wss package dials it")) }
    // Whose deadline comes first: the handshake's own is reported as
    // Timeout, the context's as the context's doing.
    let at = time.unix_nanos() + opts.handshake_timeout.nanos()
    let mine = opts.handshake_timeout > time.Duration(0) && match ctx.deadline() {
        Some(theirs) => theirs > at
        None         => true
    }
    let limit = if mine { context.with_deadline(ctx, at) } else { context.with_cancel(ctx) }
    let outcome = dial_within(limit, u, opts)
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
        Err(e)   => match e {
            Cancelled => if late { Err(Error.Timeout) } else { Err(e) }
            _         => Err(e)
        }
    }
}

fn dial_within(limit: context.Context, u: url.Url, opts: Options) -> Result[Conn, Error] {
    let addr = f"{u.host}:{port_of(u)}"
    let tcp = match net.dial_until(addr, limit.done()) {
        Ok(tcp) => tcp
        Err(e)  => return Err(match e {
            Cancelled => Error.Cancelled
            _         => Error.Io(err: e)
        })
    }
    return shake(tcp, u, opts)
}
