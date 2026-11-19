// One end of an HTTP/2 connection as a machine without I/O: bytes
// from the peer go in through feed, bytes for the peer come out
// through take_output, and what the frames add up to comes out as
// requests to serve (a server's) or responses to deliver (a
// client's). The tasks that own a socket are in server.aj and
// client.aj; everything the protocol decides is decided here.

import "binary"
import "http"
import "strings"
import "time"
import "url"

// How much output is made ahead of the socket: past this, DATA waits
// for what is queued to be written.
let out_ahead: size = 262144

// How long the counts of a flood are kept before they start again.
let flood_window: time.Duration = 10 * time.second

// How many closed streams are remembered, to tell a frame for one of
// them from a frame for a stream that never was.
let closed_kept: size = 256

// One stream.
struct Stream {
    id: u32
    // The peer has sent END_STREAM: nothing more comes.
    recv_closed: bool
    // This side has: nothing more goes.
    send_closed: bool
    // How much this side may still send, and the peer.
    send_window: int
    recv_avail: int
    // Received and not yet given back to the peer as window.
    credit: int
    // The message coming in: its head, once got_head, and its body so
    // far. declared is its content-length, -1 for none.
    got_head: bool
    method: string
    target: url.Url
    status: int
    headers: http.Headers
    body: List[string]
    body_len: size
    declared: int
    // The peer's message is of no interest any more: what arrives of
    // it is dropped.
    dropped: bool
    // The body going out, and how much of it has gone.
    out: string
    out_pos: size
    // A server's: the handler is running. A client's: the request was
    // a HEAD.
    handling: bool
    head_only: bool
    // When the request must be whole (a server's), and when the
    // response must be sent, by time.now(); 0 for no limit.
    recv_deadline: int
    send_deadline: int
}

fn new_stream(id: u32, send_window: int) -> Stream {
    return Stream{
        id: id,
        recv_closed: false,
        send_closed: false,
        send_window: send_window,
        recv_avail: default_window,
        credit: 0,
        got_head: false,
        method: "",
        target: url.Url{ scheme: "", user: "", host: "", port: 0, path: "", query: "", fragment: "" },
        status: 0,
        headers: http.headers(),
        body: List[string](),
        body_len: 0,
        declared: -1,
        dropped: false,
        out: "",
        out_pos: 0,
        handling: false,
        head_only: false,
        recv_deadline: 0,
        send_deadline: 0,
    }
}

// What a peer did in the current flood window.
struct Flood {
    since: int
    resets: int
    control: int
    empty: int
}

struct Core {
    server: bool
    http: http.Limits
    lim: Limits
    header_timeout: time.Duration
    body_timeout: time.Duration
    write_timeout: time.Duration
    // The time, by time.now(), as of the call in progress: the task
    // that drives the machine sets it.
    now: int

    // Input not yet parsed, from inpos on.
    inbuf: string
    inpos: size
    // A server's: how much of the client's preface is still to come.
    preface_left: size
    got_settings: bool

    // Output not yet taken.
    outq: List[string]
    out_bytes: size

    dec: Decoder
    enc: Encoder

    // The peer's settings.
    peer_frame: size
    peer_window: int
    peer_streams: size

    // The connection's windows: what this side may send, what the peer
    // may, and what was received and not yet given back.
    send_window: int
    conn_avail: int
    conn_credit: int

    streams: Map[u32, Stream]
    // The highest stream the peer opened, and the next this side
    // opens.
    last_peer: u32
    next_id: u32
    // A server's: handlers still running for streams that are gone.
    lingering: size
    // Streams that were closed, the last closed_kept of them: true
    // for one this side reset, whose late frames are let pass.
    closed: Map[u32, bool]
    closed_order: Deque[u32]
    // Streams with a body waiting for window.
    sendq: List[u32]

    // The header block in progress: its stream, 0 for none.
    cont_stream: u32
    cont_parts: List[string]
    cont_len: size
    cont_end: bool
    cont_selfish: bool

    // Why the connection is over, once it is.
    dead: bool
    dead_code: int
    dead_why: string
    // No new streams: a GOAWAY went out, or came in.
    goaway_sent: bool
    goaway_recv: bool
    // When the last stream ended, 0 while there is one.
    idle_since: int
    drain_until: int

    flood: Flood

    // A server's requests ready for a handler, and a client's streams
    // that have their outcome.
    ready: Deque[(u32, http.Request)]
    done: Deque[(u32, Result[http.Response, Error])]
}

fn new_core(server: bool, cfg: Server) -> Core {
    return Core{
        server: server,
        http: cfg.http.limits.copy(),
        lim: cfg.limits.copy(),
        header_timeout: cfg.http.header_timeout,
        body_timeout: cfg.http.body_timeout,
        write_timeout: cfg.http.write_timeout,
        now: time.now(),
        inbuf: "",
        inpos: 0,
        preface_left: if server { preface.len() } else { 0 },
        got_settings: false,
        outq: List[string](),
        out_bytes: 0,
        dec: decoder(default_table_size),
        enc: encoder(default_table_size),
        peer_frame: default_frame_size,
        peer_window: default_window,
        peer_streams: 100,
        send_window: default_window,
        conn_avail: default_window,
        conn_credit: 0,
        streams: Map[u32, Stream](),
        last_peer: 0,
        next_id: 1,
        lingering: 0,
        closed: Map[u32, bool](),
        closed_order: Deque[u32](),
        sendq: List[u32](),
        cont_stream: 0,
        cont_parts: List[string](),
        cont_len: 0,
        cont_end: false,
        cont_selfish: false,
        dead: false,
        dead_code: 0,
        dead_why: "",
        goaway_sent: false,
        goaway_recv: false,
        idle_since: time.now(),
        drain_until: 0,
        flood: Flood{ since: time.now(), resets: 0, control: 0, empty: 0 },
        ready: Deque[(u32, http.Request)](),
        done: Deque[(u32, Result[http.Response, Error])](),
    }
}

// ---------------------------------------------------------------------------
// Output

fn (c: inout Core) put(data: own string) {
    c.out_bytes += data.len()
    c.outq.push(data)
}

fn (c: Core) has_output() -> bool {
    return c.outq.len() > 0
}

// What is to be written, all of it; the caller writes it and calls
// pump for more.
fn (c: inout Core) take_output() -> string {
    let data = strings.join(c.outq, "")
    c.outq.clear()
    c.out_bytes = 0
    return data
}

// The first bytes of a connection: a client's preface, the settings
// of this side, and a connection window of lim.window.
fn (c: inout Core) start() {
    if !c.server { c.put(preface.copy()) }
    var pairs = List[(u16, u32)]()
    pairs.push((setting_enable_push, 0))
    if c.server { pairs.push((setting_max_concurrent_streams, u32(c.lim.max_streams))) }
    pairs.push((setting_max_header_list_size, u32(c.lim.max_header_list)))
    c.put(settings_frame(pairs))
    let more = int(c.lim.window) - default_window
    if more > 0 {
        c.put(frame(frame_window_update, 0, 0, u32_payload(u32(more))))
        c.conn_avail += more
    }
}

// Ends the connection for an error of this side's finding: a GOAWAY
// that says which, and nothing after it.
fn (c: inout Core) die(code: int, why: string) {
    if c.dead { return }
    c.put(goaway_frame(c.last_peer, code, why))
    c.goaway_sent = true
    c.fail(code, why)
}

// The connection is over, without a word more to the peer.
fn (c: inout Core) fail(code: int, why: string) {
    if c.dead { return }
    c.dead = true
    c.dead_code = code
    c.dead_why = why.copy()
    if !c.server {
        for id in c.streams.keys() {
            c.done.push_back((id, Err(Error.Closed(code: code, what: why.copy()))))
        }
    }
    c.streams.clear()
    c.sendq.clear()
}

fn (c: inout Core) rst(id: u32, code: int) {
    c.put(frame(frame_rst_stream, 0, id, u32_payload(u32(code))))
}

// Counts one frame of the kinds a peer can send without end at no
// cost to itself; past the limit the connection is over.
fn (c: inout Core) count(kind: int) {
    if c.now - c.flood.since > flood_window.nanos() { c.flood = Flood{ since: c.now, resets: 0, control: 0, empty: 0 } }
    if kind == 0 {
        c.flood.resets += 1
        if c.flood.resets > c.lim.max_resets { c.die(enhance_your_calm, "too many streams reset") }
    } else if kind == 1 {
        c.flood.control += 1
        if c.flood.control > c.lim.max_control { c.die(enhance_your_calm, "too many control frames") }
    } else {
        c.flood.empty += 1
        if c.flood.empty > c.lim.max_empty { c.die(enhance_your_calm, "too many empty frames") }
    }
}

// ---------------------------------------------------------------------------
// Streams

// Whether a stream number was never used: one the peer opens that is
// past the last it opened, or one this side opens that it has not.
fn (c: Core) is_idle(id: u32) -> bool {
    let peers = (id % 2 == 1) == c.server
    if peers { return id > c.last_peer }
    return id >= c.next_id
}

// How many streams the peer has open.
fn (c: Core) open_streams() -> size {
    return c.streams.len()
}

// A stream is over: it is counted out and remembered as closed.
// by_us says that this side reset it, so that what the peer sent
// before it knew is let pass.
fn (c: inout Core) retire(st: own Stream, by_us: bool) {
    if c.server && st.handling { c.lingering += 1 }
    c.remember(st.id, by_us)
    if c.streams.len() == 0 { c.idle_since = c.now }
}

// Notes a stream as closed, and forgets the oldest noted past
// closed_kept.
fn (c: inout Core) remember(id: u32, by_us: bool) {
    if !c.closed.contains(id) { c.closed_order.push_back(id) }
    c.closed.insert(id, by_us)
    while c.closed_order.len() > closed_kept {
        let old = c.closed_order.pop_front() or break
        discard c.closed.remove(old)
    }
}

// A stream error: the stream is reset and forgotten, the connection
// goes on.
fn (c: inout Core) stream_error(id: u32, code: int) {
    c.rst(id, code)
    if let Some(st) = c.streams.remove(id) {
        if !c.server { c.done.push_back((id, Err(Error.Reset(code: code)))) }
        c.retire(st, true)
    } else {
        c.remember(id, true)
    }
}

// Sends a header block for a stream: HEADERS, and CONTINUATION when
// it is longer than the peer's frames.
fn (c: inout Core) send_headers(id: u32, fields: List[Field], end_stream: bool) {
    let block = c.enc.encode(fields)
    var at: size = 0
    var first = true
    loop {
        let end = if block.len() - at > c.peer_frame { at + c.peer_frame } else { block.len() }
        var flags: u8 = 0
        if end == block.len() { flags |= flag_end_headers }
        if first && end_stream { flags |= flag_end_stream }
        c.put(frame(if first { frame_headers } else { frame_continuation }, flags, id, block[at..end]))
        first = false
        at = end
        if at >= block.len() { break }
    }
}

// Whether a field must stay out of the compression tables: what
// authenticates, and a cookie short enough to be guessed a byte at a
// time.
fn sensitive(name: string, value: string) -> bool {
    return name == "authorization" || name == "proxy-authorization" || (name == "cookie" && value.len() < 20)
}

// The header fields that belong to one HTTP/1.1 connection and have
// no place in HTTP/2 (RFC 9113 §8.2.2).
fn hop_by_hop(name: string) -> bool {
    return name == "connection" || name == "keep-alive" || name == "proxy-connection" || name == "transfer-encoding" || name == "upgrade"
}

// A message's headers as fields to send, names in lower case, without
// those of a connection.
fn push_headers(fields: inout List[Field], h: http.Headers) {
    h.each(fn(name, value) {
        let low = strings.to_lower(name)
        if !hop_by_hop(low) && low != "host" && !(low == "te" && strings.to_lower(value) != "trailers") {
            fields.push(Field{ name: low.copy(), value: value.copy(), sensitive: sensitive(low, value) })
        }
    })
}

// Sends what it can of the bodies that wait, a frame for each stream
// in turn, within the stream's window, the connection's and the
// peer's frame size, and no further ahead of the socket than
// out_ahead.
fn (c: inout Core) pump() {
    var moved = true
    while moved && c.out_bytes < out_ahead && c.send_window > 0 && c.sendq.len() > 0 {
        moved = false
        var i: size = 0
        while i < c.sendq.len() {
            let id = c.sendq.get(i) or break
            var st = match c.streams.remove(id) {
                Some(st) => st
                None     => {
                    discard c.sendq.remove(i)
                    continue
                }
            }
            var n = st.out.len() - st.out_pos
            if n > c.peer_frame { n = c.peer_frame }
            if st.send_window <= 0 || c.send_window <= 0 {
                n = 0
            } else {
                if n > size(st.send_window) { n = size(st.send_window) }
                if n > size(c.send_window) { n = size(c.send_window) }
            }
            if n == 0 {
                c.streams.insert(id, st)
                i += 1
                continue
            }
            let last = st.out_pos + n == st.out.len()
            c.put(frame(frame_data, if last { flag_end_stream } else { 0 }, id, st.out[st.out_pos..st.out_pos + n]))
            st.out_pos += n
            st.send_window -= int(n)
            c.send_window -= int(n)
            moved = true
            if last {
                discard c.sendq.remove(i)
                st.out = ""
                c.sent_all(st)
            } else {
                c.streams.insert(id, st)
                i += 1
            }
            if c.out_bytes >= out_ahead || c.send_window <= 0 { break }
        }
    }
}

// This side has said all it has to say on a stream that is out of
// the table. A server that answered before the request was whole
// tells the client to stop sending it; otherwise the stream stays
// until the peer is done too.
fn (c: inout Core) sent_all(st: own Stream) {
    var s = st
    s.send_closed = true
    s.send_deadline = 0
    if s.recv_closed {
        c.retire(s, false)
    } else if c.server {
        c.rst(s.id, no_error)
        c.retire(s, true)
    } else {
        c.streams.insert(s.id, s)
    }
}

// ---------------------------------------------------------------------------
// Input

// Takes bytes from the peer and acts on every whole frame in them.
fn (c: inout Core) feed(data: string) {
    if c.dead { return }
    if c.inpos >= c.inbuf.len() {
        c.inbuf = data.copy()
    } else {
        c.inbuf = c.inbuf[c.inpos..] + data
    }
    c.inpos = 0
    if c.preface_left > 0 {
        let avail = c.inbuf.len()
        let n = if avail < c.preface_left { avail } else { c.preface_left }
        let from = preface.len() - c.preface_left
        if c.inbuf[..n] != preface[from..from + n] {
            c.die(protocol_error, "not the preface of an HTTP/2 client")
            return
        }
        c.inpos = n
        c.preface_left -= n
        if c.preface_left > 0 { return }
    }
    loop {
        if c.dead { return }
        let avail = c.inbuf.len() - c.inpos
        if avail < frame_head { break }
        let at = c.inpos
        let length = size(c.inbuf[at]) << 16 | size(c.inbuf[at + 1]) << 8 | size(c.inbuf[at + 2])
        // Refused by its length alone, before its payload is waited for.
        if length > default_frame_size {
            c.die(frame_size_error, f"a frame of {length} bytes")
            return
        }
        if avail < frame_head + length { break }
        let kind = c.inbuf[at + 3]
        let flags = c.inbuf[at + 4]
        let id = binary.u32_be(c.inbuf, at + 5) & 0x7fffffff
        let payload = c.inbuf[at + frame_head..at + frame_head + length].copy()
        c.inpos = at + frame_head + length
        c.handle(kind, flags, id, payload)
    }
}

fn (c: inout Core) handle(kind: u8, flags: u8, id: u32, payload: string) {
    if !c.got_settings {
        if kind != frame_settings || flags & flag_ack != 0 {
            c.die(protocol_error, "the first frame is not SETTINGS")
            return
        }
        c.got_settings = true
    }
    // A header block is not interrupted, by anything.
    if c.cont_stream != 0 && (kind != frame_continuation || id != c.cont_stream) {
        c.die(protocol_error, "a frame inside a header block")
        return
    }
    if kind == frame_data {
        c.on_data(flags, id, payload)
    } else if kind == frame_headers {
        c.on_headers(flags, id, payload)
    } else if kind == frame_priority {
        c.on_priority(id, payload)
    } else if kind == frame_rst_stream {
        c.on_rst(id, payload)
    } else if kind == frame_settings {
        c.on_settings(flags, id, payload)
    } else if kind == frame_push_promise {
        // Push is off: this side said so, and a server takes none.
        c.die(protocol_error, "PUSH_PROMISE")
    } else if kind == frame_ping {
        c.on_ping(flags, id, payload)
    } else if kind == frame_goaway {
        c.on_goaway(id, payload)
    } else if kind == frame_window_update {
        c.on_window_update(id, payload)
    } else if kind == frame_continuation {
        c.on_continuation(flags, id, payload)
    }
    // A frame of a kind nobody knows is ignored (§4.1).
}

// Gives the connection's window back once half of it is used.
fn (c: inout Core) refill() {
    if c.conn_credit * 2 < int(c.lim.window) || c.dead { return }
    c.put(frame(frame_window_update, 0, 0, u32_payload(u32(c.conn_credit))))
    c.conn_avail += c.conn_credit
    c.conn_credit = 0
}

fn (c: inout Core) on_data(flags: u8, id: u32, payload: string) {
    if id == 0 {
        c.die(protocol_error, "DATA on stream 0")
        return
    }
    // The whole frame counts against the connection's window, padding
    // included, whatever becomes of it; and all of it is given back,
    // since nothing waits here for a handler to read.
    let n = int(payload.len())
    if n > c.conn_avail {
        c.die(flow_control_error, "more DATA than the connection's window")
        return
    }
    c.conn_avail -= n
    c.conn_credit += n
    var data = payload.copy()
    if flags & flag_padded != 0 {
        if payload.len() == 0 || size(payload[0]) >= payload.len() {
            c.die(protocol_error, "padding longer than its frame")
            return
        }
        data = payload[1..payload.len() - size(payload[0])].copy()
    }
    let end = flags & flag_end_stream != 0
    var st = match c.streams.remove(id) {
        Some(st) => st
        None     => {
            if c.is_idle(id) {
                c.die(protocol_error, "DATA on an idle stream")
                return
            }
            // A closed stream. What this side reset may still have
            // been on its way; anything else is told so.
            if !(c.closed.get(id) or false) {
                c.rst(id, stream_closed)
                c.count(1)
            }
            c.refill()
            return
        }
    }
    if st.recv_closed || !st.got_head {
        // After the end of the peer's message, or before its head.
        let code = if st.recv_closed { stream_closed } else { protocol_error }
        c.streams.insert(id, st)
        c.stream_error(id, code)
        c.refill()
        return
    }
    if n > st.recv_avail {
        c.streams.insert(id, st)
        c.stream_error(id, flow_control_error)
        c.refill()
        return
    }
    st.recv_avail -= n
    st.credit += n
    if data.len() == 0 && !end { c.count(2) }
    if !st.dropped {
        if st.body_len + data.len() > c.http.max_body {
            if c.server {
                c.answer(st, http.response(413, "payload too large\n"))
            } else {
                c.rst(id, cancel)
                c.done.push_back((id, Err(Error.Http(err: http.Error.BodyTooLarge(limit: c.http.max_body)))))
                c.retire(st, true)
            }
            c.refill()
            return
        }
        st.body_len += data.len()
        if data.len() > 0 { st.body.push(data) }
    }
    if end {
        c.message_end(st)
    } else {
        if st.credit * 2 >= default_window {
            c.put(frame(frame_window_update, 0, id, u32_payload(u32(st.credit))))
            st.recv_avail += st.credit
            st.credit = 0
        }
        c.streams.insert(id, st)
    }
    c.refill()
}

// The peer has finished its message on a stream that is out of the
// table: a server's request is ready for a handler, a client's
// response for its caller.
fn (c: inout Core) message_end(st: own Stream) {
    var s = st
    s.recv_closed = true
    s.recv_deadline = 0
    if s.dropped {
        if s.send_closed { c.retire(s, false) } else { c.streams.insert(s.id, s) }
        return
    }
    let whole = s.declared < 0 || size(s.declared) == s.body_len || (!c.server && (s.head_only || s.status == 304))
    if !whole {
        // A length that is not the body's: two readings of one message.
        let id = s.id
        c.streams.insert(id, s)
        c.stream_error(id, protocol_error)
        return
    }
    let body = if s.body.len() == 1 { (s.body.get(0) or "").copy() } else { strings.join(s.body, "") }
    s.body.clear()
    if c.server {
        s.handling = true
        c.ready.push_back((s.id, http.Request{ method: s.method.copy(), url: s.target.copy(), proto: "HTTP/2", headers: s.headers.copy(), body: body }))
        c.streams.insert(s.id, s)
        return
    }
    var resp = http.response(s.status, body)
    resp.headers = s.headers.copy()
    c.done.push_back((s.id, Ok(resp)))
    if s.send_closed {
        c.retire(s, false)
    } else {
        // Answered before the request was all sent: the rest is not
        // wanted.
        c.rst(s.id, cancel)
        c.retire(s, true)
    }
}

fn (c: inout Core) on_headers(flags: u8, id: u32, payload: string) {
    if id == 0 {
        c.die(protocol_error, "HEADERS on stream 0")
        return
    }
    var from: size = 0
    var pad: size = 0
    if flags & flag_padded != 0 {
        if payload.len() == 0 {
            c.die(protocol_error, "padding longer than its frame")
            return
        }
        from = 1
        pad = size(payload[0])
    }
    c.cont_selfish = false
    if flags & flag_priority != 0 {
        if payload.len() < from + 5 {
            c.die(frame_size_error, "HEADERS too short for its priority")
            return
        }
        // Priorities are not acted on (RFC 9113 §5.3), but a stream
        // that depends on itself is still an error.
        c.cont_selfish = binary.u32_be(payload, from) & 0x7fffffff == id
        from += 5
    }
    if pad > payload.len() - from {
        c.die(protocol_error, "padding longer than its frame")
        return
    }
    let to = payload.len() - pad
    c.cont_stream = id
    c.cont_end = flags & flag_end_stream != 0
    c.cont_parts.clear()
    c.cont_len = 0
    c.fragment(payload[from..to], flags & flag_end_headers != 0)
}

fn (c: inout Core) on_continuation(flags: u8, id: u32, payload: string) {
    if c.cont_stream == 0 || id != c.cont_stream {
        c.die(protocol_error, "CONTINUATION without a header block to continue")
        return
    }
    c.fragment(payload, flags & flag_end_headers != 0)
}

// One more piece of the header block in progress. The block is
// bounded as it is gathered: nothing is decoded, and little is held,
// of one that goes on and on.
fn (c: inout Core) fragment(piece: string, last: bool) {
    if piece.len() == 0 && !last {
        c.count(2)
        if c.dead { return }
    }
    c.cont_len += piece.len()
    if c.cont_len > c.lim.max_header_list {
        c.die(enhance_your_calm, f"a header block of more than {c.lim.max_header_list} bytes")
        return
    }
    c.cont_parts.push(piece.copy())
    if !last { return }
    let id = c.cont_stream
    c.cont_stream = 0
    let block = strings.join(c.cont_parts, "")
    c.cont_parts.clear()
    let fields = match c.dec.decode(block, c.lim.max_header_list) {
        Ok(fields) => fields
        Err(why)   => {
            c.die(compression_error, why)
            return
        }
    }
    if c.server {
        c.request_head(id, fields, c.cont_end, c.dec.overflow, c.cont_selfish)
    } else {
        c.response_head(id, fields, c.cont_end, c.dec.overflow)
    }
}

fn (c: inout Core) on_priority(id: u32, payload: string) {
    if id == 0 {
        c.die(protocol_error, "PRIORITY on stream 0")
        return
    }
    if payload.len() != 5 {
        c.stream_error(id, frame_size_error)
        return
    }
    c.count(1)
    if binary.u32_be(payload, 0) & 0x7fffffff == id { c.stream_error(id, protocol_error) }
}

fn (c: inout Core) on_rst(id: u32, payload: string) {
    if payload.len() != 4 {
        c.die(frame_size_error, "RST_STREAM that is not 4 bytes")
        return
    }
    if id == 0 || c.is_idle(id) {
        c.die(protocol_error, "RST_STREAM on a stream that is not open")
        return
    }
    let code = int(binary.u32_be(payload, 0))
    c.count(0)
    let st = c.streams.remove(id) or return
    if !c.server {
        // A stream the server refused was not acted on.
        let e = if code == refused_stream { Error.Unprocessed } else { Error.Reset(code: code) }
        c.done.push_back((id, Err(e)))
    }
    c.retire(st, false)
}

fn (c: inout Core) on_settings(flags: u8, id: u32, payload: string) {
    if id != 0 {
        c.die(protocol_error, "SETTINGS on a stream")
        return
    }
    if flags & flag_ack != 0 {
        if payload.len() != 0 { c.die(frame_size_error, "a SETTINGS acknowledgement with a payload") }
        return
    }
    if payload.len() % 6 != 0 {
        c.die(frame_size_error, "SETTINGS that is not a multiple of 6 bytes")
        return
    }
    c.count(1)
    if c.dead { return }
    var at: size = 0
    while at < payload.len() {
        let key = binary.u16_be(payload, at)
        let value = binary.u32_be(payload, at + 2)
        at += 6
        if key == setting_header_table_size {
            // This side's table is never larger than the default.
            c.enc.resize(if size(value) < default_table_size { size(value) } else { default_table_size })
        } else if key == setting_enable_push {
            if value > 1 || (value == 1 && !c.server) {
                c.die(protocol_error, "SETTINGS_ENABLE_PUSH that is not allowed")
                return
            }
        } else if key == setting_max_concurrent_streams {
            c.peer_streams = size(value)
        } else if key == setting_initial_window_size {
            if value > 0x7fffffff {
                c.die(flow_control_error, "SETTINGS_INITIAL_WINDOW_SIZE past 2^31-1")
                return
            }
            // Every stream's window moves by the difference (§6.9.2).
            let delta = int(value) - c.peer_window
            c.peer_window = int(value)
            for sid in c.streams.keys() {
                if c.streams[sid].send_window + delta > max_window {
                    c.die(flow_control_error, "a window past 2^31-1")
                    return
                }
                c.streams[sid].send_window += delta
            }
        } else if key == setting_max_frame_size {
            if value < 16384 || value > 16777215 {
                c.die(protocol_error, "SETTINGS_MAX_FRAME_SIZE out of range")
                return
            }
            c.peer_frame = size(value)
        }
        // SETTINGS_MAX_HEADER_LIST_SIZE is advice, and a setting nobody
        // knows is ignored.
    }
    c.put(frame(frame_settings, flag_ack, 0, ""))
    c.pump()
}

fn (c: inout Core) on_ping(flags: u8, id: u32, payload: string) {
    if id != 0 {
        c.die(protocol_error, "PING on a stream")
        return
    }
    if payload.len() != 8 {
        c.die(frame_size_error, "PING that is not 8 bytes")
        return
    }
    if flags & flag_ack != 0 { return }
    c.count(1)
    if c.dead { return }
    c.put(frame(frame_ping, flag_ack, 0, payload))
}

fn (c: inout Core) on_goaway(id: u32, payload: string) {
    if id != 0 {
        c.die(protocol_error, "GOAWAY on a stream")
        return
    }
    if payload.len() < 8 {
        c.die(frame_size_error, "GOAWAY shorter than 8 bytes")
        return
    }
    let last = binary.u32_be(payload, 0) & 0x7fffffff
    let code = int(binary.u32_be(payload, 4))
    c.goaway_recv = true
    if c.server { return }
    // What the server did not get to may be sent again elsewhere; an
    // error ends the rest as well.
    for sid in c.streams.keys() {
        if sid > last {
            let st = c.streams.remove(sid) or continue
            c.done.push_back((sid, Err(Error.Unprocessed)))
            c.retire(st, false)
        }
    }
    if code != no_error { c.fail(code, f"the server went away: {code_name(code)} {payload[8..]}") }
}

fn (c: inout Core) on_window_update(id: u32, payload: string) {
    if payload.len() != 4 {
        c.die(frame_size_error, "WINDOW_UPDATE that is not 4 bytes")
        return
    }
    let more = int(binary.u32_be(payload, 0) & 0x7fffffff)
    if id == 0 {
        if more == 0 {
            c.die(protocol_error, "WINDOW_UPDATE of 0")
            return
        }
        if c.send_window + more > max_window {
            c.die(flow_control_error, "the connection's window past 2^31-1")
            return
        }
        c.send_window += more
        c.pump()
        return
    }
    if c.is_idle(id) {
        c.die(protocol_error, "WINDOW_UPDATE on an idle stream")
        return
    }
    if !c.streams.contains(id) {
        if more == 0 { c.count(1) }
        return
    }
    if more == 0 {
        c.stream_error(id, protocol_error)
        return
    }
    if c.streams[id].send_window + more > max_window {
        c.stream_error(id, flow_control_error)
        return
    }
    c.streams[id].send_window += more
    c.pump()
}

// ---------------------------------------------------------------------------
// Messages

// Whether name may be a field's name in HTTP/2: a token without a
// capital letter (§8.2.1).
fn valid_name(name: string) -> bool {
    if name.len() == 0 { return false }
    for i in 0..name.len() {
        let b = name[i]
        let ok = (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || strings.contains("!#$%&'*+-.^_`|~", name[i..i + 1])
        if !ok { return false }
    }
    return true
}

// Whether value may be a field's value: no control character but the
// tab, and no space at either end.
fn valid_value(value: string) -> bool {
    for i in 0..value.len() {
        let b = value[i]
        if (b < 0x20 && b != '\t') || b == 0x7f { return false }
    }
    if value.len() == 0 { return true }
    let first = value[0]
    let last = value[value.len() - 1]
    return first != ' ' && first != '\t' && last != ' ' && last != '\t'
}

// A content-length: digits, not so many that they could overflow.
fn parse_length(s: string) -> Option[int] {
    if s.len() == 0 || s.len() > 18 { return None }
    var n = 0
    for i in 0..s.len() {
        if s[i] < '0' || s[i] > '9' { return None }
        n = n * 10 + int(s[i] - '0')
    }
    return Some(n)
}

// The head of a message out of a header block's fields, or what makes
// the message malformed (§8.1.1): the ordinary fields as headers, the
// pseudo-fields by name, and the content-length.
struct Head {
    headers: http.Headers
    pseudo: Map[string, string]
    declared: int
}

fn read_head(fields: List[Field], lim: http.Limits, allowed: string) -> Result[Head, string] {
    var h = http.headers()
    var pseudo = Map[string, string]()
    var declared = -1
    var regular = false
    var cookies = List[string]()
    for f in fields {
        if f.name.len() + f.value.len() > lim.max_line { return Err("a header field longer than a line may be") }
        if !valid_value(f.value) { return Err(f"the value of {f.name}") }
        if strings.starts_with(f.name, ":") {
            // Pseudo-fields come first, once each, and only those the
            // message's kind has.
            if regular { return Err(f"{f.name} after a header field") }
            if !strings.contains(allowed, " " + f.name + " ") { return Err(f"pseudo-header {f.name}") }
            if pseudo.contains(f.name) { return Err(f"{f.name} twice") }
            pseudo.insert(f.name.copy(), f.value.copy())
            continue
        }
        regular = true
        if !valid_name(f.name) { return Err("a header name that is not a lower-case token") }
        if hop_by_hop(f.name) { return Err(f"the connection header {f.name}") }
        if f.name == "te" && f.value != "trailers" { return Err("te other than trailers") }
        if f.name == "content-length" {
            if declared >= 0 { return Err("more than one content-length") }
            declared = parse_length(f.value) or return Err("a content-length that is not a number")
        }
        if f.name == "cookie" {
            // Cookies may come a crumb to a field, and go to a handler
            // as the one field HTTP/1.1 has (§8.2.3).
            cookies.push(f.value.copy())
            continue
        }
        if h.len() >= lim.max_headers { return Err("too many header fields") }
        h.add(f.name, f.value)
    }
    if cookies.len() > 0 { h.add("cookie", strings.join(cookies, "; ")) }
    return Ok(Head{ headers: h, pseudo: pseudo, declared: declared })
}

// Whether s can be an authority: one word with nothing that belongs
// to another part of a URL.
fn is_host(s: string) -> bool {
    if s.len() == 0 { return false }
    for i in 0..s.len() {
        let b = s[i]
        if b <= 0x20 || b >= 0x7f || strings.contains("/?#@\\\"<>,", s[i..i + 1]) { return false }
    }
    return true
}

// A server's: the header block that opens, or ends, a request.
fn (c: inout Core) request_head(id: u32, fields: List[Field], end: bool, overflow: bool, selfish: bool) {
    if id % 2 == 0 {
        c.die(protocol_error, "a client's stream with an even number")
        return
    }
    if c.streams.contains(id) {
        c.trailers(id, fields, end)
        return
    }
    if id <= c.last_peer {
        // Closed, or passed over. What this side reset is let pass; a
        // stream that ended is not reopened; and numbers only go up.
        match c.closed.get(id) {
            Some(by_us) => {
                if !by_us { c.die(stream_closed, "HEADERS on a closed stream") }
            }
            None        => c.die(protocol_error, "a stream number that is not above the last")
        }
        return
    }
    // After a GOAWAY nothing new is taken, and nothing is said of it.
    if c.goaway_sent || c.goaway_recv { return }
    c.last_peer = id
    if selfish {
        c.stream_error(id, protocol_error)
        return
    }
    // A handler still running for a stream the client reset holds its
    // place: resetting streams does not make room for more.
    if c.streams.len() + c.lingering >= c.lim.max_streams {
        c.stream_error(id, refused_stream)
        return
    }
    var st = new_stream(id, c.peer_window)
    st.got_head = true
    c.idle_since = 0
    st.recv_closed = end
    if overflow {
        st.dropped = true
        c.answer(st, http.response(431, "request header fields too large\n"))
        return
    }
    let head = match read_head(fields, c.http, " :method :scheme :path :authority ") {
        Ok(head) => head
        Err(_)   => {
            c.stream_error(id, protocol_error)
            return
        }
    }
    match fill_request(&st, head) {
        Ok(_)       => { }
        Err(status) => {
            if status == 0 {
                c.stream_error(id, protocol_error)
            } else {
                st.dropped = true
                c.answer(st, http.response(status, strings.to_lower(http.reason(status)) + "\n"))
            }
            return
        }
    }
    if size(if st.declared < 0 { 0 } else { st.declared }) > c.http.max_body {
        st.dropped = true
        c.answer(st, http.response(413, "payload too large\n"))
        return
    }
    st.recv_closed = false
    if end {
        c.message_end(st)
    } else {
        if c.body_timeout > time.Duration(0) { st.recv_deadline = c.now + c.body_timeout.nanos() }
        c.streams.insert(id, st)
    }
}

// Sets a stream's request from its head. An Err is the status to
// answer with, or 0 for a request that is malformed and gets none.
fn fill_request(st: inout Stream, head: Head) -> Result[(), int] {
    let method = (head.pseudo.get(":method") or "").copy()
    if !valid_name(strings.to_lower(method)) { return Err(0) }
    // CONNECT has another shape, and is not served.
    if method == "CONNECT" { return Err(501) }
    let scheme = head.pseudo.get(":scheme") or ""
    let path = head.pseudo.get(":path") or ""
    if scheme.len() == 0 || path.len() == 0 { return Err(0) }
    if !strings.starts_with(path, "/") && !(path == "*" && method == "OPTIONS") { return Err(0) }
    for i in 0..path.len() {
        if path[i] <= 0x20 || path[i] == 0x7f { return Err(0) }
    }
    // Which host is asked for must not depend on which field is read.
    let hosts = head.headers.get_all("host")
    if hosts.len() > 1 { return Err(0) }
    var authority = (head.pseudo.get(":authority") or "").copy()
    if let Some(host) = hosts.get(0) {
        if authority.len() > 0 && strings.to_lower(authority) != strings.to_lower(host) { return Err(0) }
        authority = host.copy()
    }
    if !is_host(authority) { return Err(0) }
    st.head_only = method == "HEAD"
    st.method = method
    st.target = url.parse(path) or return Err(0)
    st.headers = head.headers.copy()
    st.headers.set("Host", authority)
    st.declared = head.declared
    return Ok(())
}

// A header block on a stream that has its head: the trailers, which
// end the message and are otherwise dropped, as http drops those of
// a chunked body.
fn (c: inout Core) trailers(id: u32, fields: List[Field], end: bool) {
    var st = c.streams.remove(id) or return
    if st.recv_closed {
        c.streams.insert(id, st)
        c.stream_error(id, stream_closed)
        return
    }
    var sound = end
    for f in fields {
        if strings.starts_with(f.name, ":") || !valid_name(f.name) || !valid_value(f.value) { sound = false }
    }
    if !sound {
        c.streams.insert(id, st)
        c.stream_error(id, protocol_error)
        return
    }
    c.message_end(st)
}

// A client's: the header block of a response, or its trailers.
fn (c: inout Core) response_head(id: u32, fields: List[Field], end: bool, overflow: bool) {
    var st = match c.streams.remove(id) {
        Some(st) => st
        None     => {
            if id % 2 == 0 || c.is_idle(id) { c.die(protocol_error, "HEADERS on a stream that was not opened") }
            return
        }
    }
    if st.recv_closed {
        c.die(stream_closed, "HEADERS after the end of a stream")
        return
    }
    if st.got_head {
        c.streams.insert(id, st)
        c.trailers(id, fields, end)
        return
    }
    if overflow {
        c.rst(id, cancel)
        c.done.push_back((id, Err(Error.Http(err: http.Error.HeadersTooLarge(what: f"a header list of more than {c.lim.max_header_list} bytes")))))
        c.retire(st, true)
        return
    }
    let head = match read_head(fields, c.http, " :status ") {
        Ok(head)  => head
        Err(what) => {
            c.rst(id, protocol_error)
            c.done.push_back((id, Err(Error.Http(err: http.Error.Malformed(what: "response: " + what)))))
            c.retire(st, true)
            return
        }
    }
    let code = head.pseudo.get(":status") or ""
    let status = if code.len() == 3 { parse_length(code) or 0 } else { 0 }
    if status < 100 || status == 101 || (status < 200 && end) {
        c.rst(id, protocol_error)
        c.done.push_back((id, Err(Error.Http(err: http.Error.Malformed(what: f"response status {code}")))))
        c.retire(st, true)
        return
    }
    if status < 200 {
        // An interim response: the real one follows.
        c.streams.insert(id, st)
        return
    }
    st.got_head = true
    st.status = status
    st.headers = head.headers.copy()
    st.declared = head.declared
    if st.declared > 0 && size(st.declared) > c.http.max_body && !st.head_only {
        c.rst(id, cancel)
        c.done.push_back((id, Err(Error.Http(err: http.Error.BodyTooLarge(limit: c.http.max_body)))))
        c.retire(st, true)
        return
    }
    if end {
        c.message_end(st)
    } else {
        c.streams.insert(id, st)
    }
}

// A server's: the response of a stream that is out of the table. One
// that the server makes itself, before the request is whole, also
// ends the client's sending.
fn (c: inout Core) answer(st: own Stream, resp: http.Response) {
    var s = st
    var r = resp.copy()
    // What cannot go on the wire as one response does not go.
    let sound = match http.check_response(r) {
        Ok(_)  => r.status >= 200
        Err(_) => false
    }
    if r.refuse_take_over() || !sound { r = http.response(500, "internal server error\n") }
    var fields = List[Field]()
    fields.push(Field{ name: ":status", value: f"{r.status}", sensitive: false })
    push_headers(&fields, r.headers)
    let bodiless = r.status == 204 || r.status == 304
    if !r.headers.contains("Content-Length") && !bodiless { fields.push(Field{ name: "content-length", value: f"{r.body.len()}", sensitive: false }) }
    if r.body.len() > 0 && !r.headers.contains("Content-Type") { fields.push(Field{ name: "content-type", value: "text/plain; charset=utf-8", sensitive: false }) }
    let empty = r.body.len() == 0 || bodiless || s.head_only
    c.send_headers(s.id, fields, empty)
    if empty {
        c.sent_all(s)
        return
    }
    s.out = r.body.copy()
    s.out_pos = 0
    if c.write_timeout > time.Duration(0) { s.send_deadline = c.now + c.write_timeout.nanos() }
    c.sendq.push(s.id)
    c.streams.insert(s.id, s)
    c.pump()
}

// A server's: a handler has returned.
fn (c: inout Core) respond(id: u32, resp: http.Response) {
    var st = match c.streams.remove(id) {
        Some(st) => st
        None     => {
            // The stream went away while the handler ran.
            if c.lingering > 0 { c.lingering -= 1 }
            return
        }
    }
    st.handling = false
    c.answer(st, resp)
}

// A client's: opens a stream for a request and returns its number.
// The request is one http checked (Client.outgoing).
fn (c: inout Core) request(req: http.Request) -> Result[u32, Error] {
    if c.dead || c.goaway_recv || c.goaway_sent || c.next_id > 0x7fffffff { return Err(Error.Unprocessed) }
    let id = c.next_id
    c.next_id += 2
    var authority = (req.headers.get("Host") or "").copy()
    if authority.len() == 0 {
        let standard = (req.url.scheme == "http" && req.url.port == 80) || (req.url.scheme == "https" && req.url.port == 443)
        authority = if req.url.port != 0 && !standard { f"{req.url.host}:{req.url.port}" } else { req.url.host.copy() }
    }
    var fields = List[Field]()
    fields.push(Field{ name: ":method", value: req.method.copy(), sensitive: false })
    fields.push(Field{ name: ":scheme", value: if req.url.scheme == "http" { "http" } else { "https" }, sensitive: false })
    fields.push(Field{ name: ":authority", value: authority, sensitive: false })
    fields.push(Field{ name: ":path", value: req.url.request_uri(), sensitive: false })
    push_headers(&fields, req.headers)
    let has_body = req.body.len() > 0
    if (has_body || req.method == "POST" || req.method == "PUT" || req.method == "PATCH") && !req.headers.contains("Content-Length") {
        fields.push(Field{ name: "content-length", value: f"{req.body.len()}", sensitive: false })
    }
    var st = new_stream(id, c.peer_window)
    st.head_only = req.method == "HEAD"
    c.idle_since = 0
    c.send_headers(id, fields, !has_body)
    if !has_body {
        st.send_closed = true
        c.streams.insert(id, st)
        return Ok(id)
    }
    st.out = req.body.copy()
    c.sendq.push(id)
    c.streams.insert(id, st)
    c.pump()
    return Ok(id)
}

// A client's: the caller no longer waits for a stream.
fn (c: inout Core) cancel(id: u32) {
    let st = c.streams.remove(id) or return
    c.rst(id, cancel)
    c.retire(st, true)
}

// Whether a client may open another stream now.
fn (c: Core) can_open() -> bool {
    return !c.dead && !c.goaway_recv && c.streams.len() < c.peer_streams && c.streams.len() < c.lim.max_streams
}

// ---------------------------------------------------------------------------
// Time, and the end

// Starts a graceful end: the peer is told the last stream that will
// be served, those in progress go on to their end, and until is when
// the patience for that runs out.
fn (c: inout Core) shutdown(until: int) {
    if c.goaway_sent || c.dead { return }
    c.put(goaway_frame(c.last_peer, no_error, ""))
    c.goaway_sent = true
    c.drain_until = until
}

// Whether there is nothing left to do but close: an error, or a
// graceful end with every stream over.
fn (c: Core) finished() -> bool {
    if c.dead { return true }
    return c.goaway_sent && c.streams.len() == 0 && c.lingering == 0
}

// What time has made due: a client that does not send its preface, a
// connection with no stream for header_timeout, a request that is not
// whole after body_timeout, a response not taken after write_timeout.
fn (c: inout Core) tick() {
    if c.dead { return }
    if c.drain_until != 0 && c.now > c.drain_until {
        c.fail(no_error, "shut down")
        return
    }
    if !c.server { return }
    if c.header_timeout > time.Duration(0) {
        let idle = c.idle_since != 0 && c.streams.len() == 0 && c.lingering == 0 && c.now - c.idle_since > c.header_timeout.nanos()
        if idle {
            if c.preface_left > 0 || !c.got_settings {
                c.fail(no_error, "no preface")
            } else {
                c.shutdown(c.now)
            }
            return
        }
    }
    for id in c.streams.keys() {
        let recv_due = c.streams[id].recv_deadline
        let send_due = c.streams[id].send_deadline
        if recv_due != 0 && c.now > recv_due {
            var st = c.streams.remove(id) or continue
            st.dropped = true
            st.recv_deadline = 0
            c.answer(st, http.response(408, "request timeout\n"))
        } else if send_due != 0 && c.now > send_due {
            // A client that opened a window too small to take the
            // response in time does not get to hold it for ever.
            c.stream_error(id, cancel)
        }
    }
}

// How long a server's connection may wait for its peer before
// something is due: the end of its idleness, a request's body, a
// response's way out. Zero when nothing is.
fn (c: Core) patience() -> time.Duration {
    var due = 0
    if c.header_timeout > time.Duration(0) && c.streams.len() == 0 && c.idle_since != 0 { due = c.idle_since + c.header_timeout.nanos() }
    for (_, st) in c.streams {
        if st.recv_deadline != 0 && (due == 0 || st.recv_deadline < due) { due = st.recv_deadline }
        if st.send_deadline != 0 && (due == 0 || st.send_deadline < due) { due = st.send_deadline }
    }
    if due == 0 { return time.Duration(0) }
    let left = due - c.now
    if left < 1000000 { return time.millisecond }
    return time.nanoseconds(left)
}
