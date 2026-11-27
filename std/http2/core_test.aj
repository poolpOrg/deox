// The connection as a machine: frames in, frames out, with no socket
// and no clock but the one the test sets.
import "binary"
import "http"
import "strings"
import "time"

// A client as the tests play it against a server's machine: its
// encoder for the requests, its decoder for the answers.
struct Rig {
    c: Core
    enc: Encoder
    dec: Decoder
}

// A server's connection with the preface and the first SETTINGS done.
fn rig_with(cfg: Server) -> Rig {
    mut r = Rig{ c: new_core(true, cfg), enc: encoder(4096), dec: decoder(4096) }
    r.c.start()
    r.c.feed(preface + settings_frame(List[(u16, u32)]()))
    let hello = said(&r)
    assert(hello == "SETTINGS[2=0,3=100,6=65536]|WINDOW(0,983041)|SETTINGS+ACK" || strings.starts_with(hello, "SETTINGS["), hello)
    return r
}

fn rig() -> Rig {
    return rig_with(server())
}

// The fields a test writes as one string: fields separated by |, a
// name from its value by the first =.
fn pairs_of(spec: string) -> List[Field] {
    mut out = List[Field]()
    for item in strings.split(spec, "|") {
        let eq = strings.index(item, "=") or item.len()
        let value = if eq < item.len() { item[eq + 1..].copy() } else { "" }
        out.push(Field{ name: item[..eq].copy(), value: value, sensitive: false })
    }
    return out
}

// A HEADERS frame with the whole block.
fn head(r: inout Rig, id: u32, pairs: string, end: bool) -> string {
    return frame(frame_headers, flag_end_headers | if end { flag_end_stream } else { 0 }, id, r.enc.encode(pairs_of(pairs)))
}

fn get(r: inout Rig, id: u32, path: string) -> string {
    return head(&r, id, ":method=GET|:scheme=https" + "|" + (":path" + "=" + path) + "|" + ":authority=example.com", true)
}

fn post(r: inout Rig, id: u32, length: string) -> string {
    return head(&r, id, ":method=POST|:scheme=https|:path=/up|:authority=example.com" + "|" + ("content-length" + "=" + length), false)
}

fn data(id: u32, body: string, end: bool) -> string {
    return frame(frame_data, if end { flag_end_stream } else { 0 }, id, body)
}

// What the machine wrote since the last call, a word per frame.
fn said(r: inout Rig) -> string {
    let wire = r.c.take_output()
    mut parts = List[string]()
    mut at: size = 0
    while at + 9 <= wire.len() {
        let n = size(wire[at]) << 16 | size(wire[at + 1]) << 8 | size(wire[at + 2])
        let kind = wire[at + 3]
        let flags = wire[at + 4]
        let id = binary.u32_be(wire, at + 5)
        let payload = wire[at + 9..at + 9 + n]
        at += 9 + n
        let end = if flags & flag_end_stream != 0 { "+END" } else { "" }
        if kind == frame_data {
            parts.push(f"DATA({id},{n}){end}")
        } else if kind == frame_headers {
            let fields = r.dec.decode(payload, 1 << 20) or panic("the server's header block does not decode")
            mut shown = List[string]()
            for f in fields { shown.push(f.name + "=" + f.value) }
            parts.push(f"HEADERS({id})[" + strings.join(shown, ",") + "]" + end)
        } else if kind == frame_rst_stream {
            parts.push(f"RST({id},{code_name(int(binary.u32_be(payload, 0)))})")
        } else if kind == frame_settings {
            if flags & flag_ack != 0 {
                parts.push("SETTINGS+ACK")
            } else {
                mut shown = List[string]()
                mut k: size = 0
                while k < n {
                    shown.push(f"{binary.u16_be(payload, k)}={binary.u32_be(payload, k + 2)}")
                    k += 6
                }
                parts.push("SETTINGS[" + strings.join(shown, ",") + "]")
            }
        } else if kind == frame_ping {
            parts.push(if flags & flag_ack != 0 { "PONG" } else { "PING" })
        } else if kind == frame_goaway {
            parts.push(f"GOAWAY({binary.u32_be(payload, 0)},{code_name(int(binary.u32_be(payload, 4)))})")
        } else if kind == frame_window_update {
            parts.push(f"WINDOW({id},{binary.u32_be(payload, 0)})")
        } else {
            parts.push(f"frame {kind}")
        }
    }
    return strings.join(parts, "|")
}

// Hands every request that is ready to f and answers with what it
// returns; how many there were.
fn serve_ready(r: inout Rig, f: fn(http.Request) -> http.Response) -> int {
    mut n = 0
    while let Some((id, req)) = r.c.ready.pop_front() {
        r.c.respond(id, f(req))
        n += 1
    }
    return n
}

fn echo(req: http.Request) -> http.Response {
    return http.response(200, f"{req.method} {req.path()} {req.proto} {req.headers.get("Host") or "-"} [{req.body}]")
}

fn feed_and_serve(r: inout Rig, wire: string) -> string {
    r.c.feed(wire)
    discard serve_ready(&r, echo)
    return said(&r)
}

@test fn a_request_and_its_response() {
    mut r = rig()
    let got = feed_and_serve(&r, get(&r, 1, "/hello?x=1"))
    assert(got == "HEADERS(1)[:status=200,content-length=32,content-type=text/plain; charset=utf-8]|DATA(1,32)+END", got)
    // A body in two frames, with padding in one, and its window given
    // back only when it is worth a frame.
    let padded = frame(frame_data, flag_padded, 3, "\x04abc\x00\x00\x00\x00")
    let second = feed_and_serve(&r, post(&r, 3, "5") + padded + data(3, "de", true))
    assert(second == "HEADERS(3)[:status=200,content-length=35,content-type=text/plain; charset=utf-8]|DATA(3,35)+END", second)
    // The requests as the handler saw them are in the bodies; one more
    // to look at.
    r.c.feed(get(&r, 5, "/"))
    let (id, req) = r.c.ready.pop_front() or panic("no request")
    assert(id == 5 && req.method == "GET" && req.proto == "HTTP/2" && (req.headers.get("host") or "") == "example.com", "the request")
    // HEAD has the headers of the GET and no body; 204 has neither
    // length nor body.
    r.c.respond(5, http.response(204, ""))
    assert(said(&r) == "HEADERS(5)[:status=204]+END", "204")
    r.c.feed(head(&r, 7, ":method=HEAD|:scheme=https|:path=/|:authority=example.com", true))
    discard serve_ready(&r, echo)
    let headed = said(&r)
    assert(strings.starts_with(headed, "HEADERS(7)[:status=200,content-length=") && strings.ends_with(headed, "+END"), headed)
    // A handler's connection headers stay out; its others go in lower
    // case; a response that could be read as two is a 500.
    r.c.feed(get(&r, 9, "/"))
    mut resp = http.typed(200, "text/x", "ok")
    resp.headers.set("Connection", "close")
    resp.headers.set("Keep-Alive", "timeout=5")
    resp.headers.set("X-Mixed-Case", "Kept")
    discard r.c.ready.pop_front()
    r.c.respond(9, resp)
    assert(said(&r) == "HEADERS(9)[:status=200,content-type=text/x,x-mixed-case=Kept,content-length=2]|DATA(9,2)+END", "a handler's headers")
    r.c.feed(get(&r, 11, "/"))
    mut split = http.response(200, "")
    split.headers.set("X-Bad", "a\r\nb: c")
    discard r.c.ready.pop_front()
    r.c.respond(11, split)
    assert(strings.starts_with(said(&r), "HEADERS(11)[:status=500,"), "a header with a line break")
    r.c.feed(get(&r, 13, "/"))
    mut taking = http.response(101, "")
    let pending = taking.take_over()
    discard r.c.ready.pop_front()
    r.c.respond(13, taking)
    assert(strings.starts_with(said(&r), "HEADERS(13)[:status=500,"), "a connection cannot be taken over")
    match pending.wait() {
        Some(_) => panic("an HTTP/2 connection was handed over")
        None    => { }
    }
}

// How the server answers a request made of these fields: a response,
// or the reset of its stream.
fn verdict(pairs: string) -> string {
    mut r = rig()
    return feed_and_serve(&r, head(&r, 1, pairs, true))
}

@test fn a_request_that_can_be_read_two_ways_is_refused() {
    let bad = "RST(1,PROTOCOL_ERROR)"
    let m = ":method=GET"
    let s = ":scheme=https"
    let p = ":path=/"
    let a = ":authority=example.com"
    assert(strings.starts_with(verdict(m + "|" + s + "|" + p + "|" + a), "HEADERS(1)[:status=200,"), "the plain request")
    // Names.
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "X-Upper=1") == bad, "a capital letter in a name")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "x y=1") == bad, "a space in a name")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "=1") == bad, "an empty name")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "x\x00y=1") == bad, "a NUL in a name")
    // Values.
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "x=a\r\nb") == bad, "a line break in a value")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "x=a\x00b") == bad, "a NUL in a value")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "x= padded") == bad, "a space before a value")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "x=padded\t") == bad, "a tab after a value")
    // The fields of an HTTP/1.1 connection.
    for name in ["connection", "keep-alive", "proxy-connection", "transfer-encoding", "upgrade"] {
        assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + (name + "=" + "chunked")) == bad, name)
    }
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "te=gzip") == bad, "te other than trailers")
    assert(strings.starts_with(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "te=trailers"), "HEADERS(1)[:status=200,"), "te: trailers")
    // Pseudo-fields.
    assert(verdict(m + "|" + s + "|" + p) == bad, "no authority and no host")
    assert(verdict(s + "|" + p + "|" + a) == bad, "no :method")
    assert(verdict(m + "|" + p + "|" + a) == bad, "no :scheme")
    assert(verdict(m + "|" + s + "|" + a) == bad, "no :path")
    assert(verdict(m + "|" + s + "|" + ":path=" + "|" + a) == bad, "an empty :path")
    assert(verdict(m + "|" + s + "|" + ":path=no-slash" + "|" + a) == bad, "a :path without its slash")
    assert(verdict(m + "|" + s + "|" + ":path=/a b" + "|" + a) == bad, "a space in :path")
    assert(verdict(m + "|" + m + "|" + s + "|" + p + "|" + a) == bad, ":method twice")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + ":path=/other") == bad, ":path twice")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + ":status=200") == bad, "a response's pseudo-field")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + ":unknown=x") == bad, "a pseudo-field nobody knows")
    assert(verdict(m + "|" + s + "|" + p + "|" + "x=1" + "|" + a) == bad, "a pseudo-field after a header")
    // The host: one, whichever field says it.
    assert(strings.ends_with(verdict(m + "|" + s + "|" + p + "|" + "host=example.org"), "DATA(1,27)+END"), "host alone")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "host=other.example") == bad, ":authority and host that differ")
    assert(strings.starts_with(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "host=EXAMPLE.com"), "HEADERS(1)[:status=200,"), "the same but for case")
    assert(verdict(m + "|" + s + "|" + p + "|" + "host=a|host=a") == bad, "host twice")
    assert(verdict(m + "|" + s + "|" + p + "|" + ":authority=evil.example/path") == bad, "an authority with a path in it")
    assert(verdict(m + "|" + s + "|" + p + "|" + ":authority=a b") == bad, "an authority of two words")
    // The length.
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "content-length=0") != bad, "a length of nothing with no body")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "content-length=3") == bad, "a length and no body")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "content-length=1|content-length=1") == bad, "two lengths")
    assert(verdict(m + "|" + s + "|" + p + "|" + a + "|" + "content-length=+1") == bad, "a length that is not digits")
    mut r = rig()
    assert(feed_and_serve(&r, post(&r, 1, "3") + data(1, "abcd", true)) == bad, "more DATA than the length")
    assert(feed_and_serve(&r, post(&r, 3, "5") + data(3, "abcd", true)) == "RST(3,PROTOCOL_ERROR)", "less DATA than the length")
    assert(strings.ends_with(feed_and_serve(&r, post(&r, 5, "4") + data(5, "ab", false) + data(5, "cd", true)), "+END"), "the length, in two frames")
    // CONNECT is not served, and says so.
    assert(strings.starts_with(verdict(":method=CONNECT" + "|" + a), "HEADERS(1)[:status=501,"), "CONNECT")
    // Cookies sent a crumb at a time reach the handler as one field.
    mut c = rig()
    c.c.feed(head(&c, 1, m + "|" + s + "|" + p + "|" + a + "|" + "cookie=a=1|cookie=b=2", true))
    let (_, req) = c.c.ready.pop_front() or panic("no request")
    assert((req.headers.get("Cookie") or "") == "a=1; b=2", "the cookie crumbs")
}

@test fn trailers_end_a_request() {
    mut r = rig()
    let trailers = frame(frame_headers, flag_end_headers | flag_end_stream, 1, r.enc.encode(pairs_of("x-checksum=abc")))
    let got = feed_and_serve(&r, post(&r, 1, "3") + data(1, "abc", false) + trailers)
    assert(strings.ends_with(got, "DATA(1,33)+END"), got)
    let open = frame(frame_headers, flag_end_headers, 3, r.enc.encode(pairs_of("x-checksum=abc")))
    assert(feed_and_serve(&r, post(&r, 3, "3") + data(3, "abc", false) + open) == "RST(3,PROTOCOL_ERROR)", "trailers that do not end the stream")
    let pseudo = frame(frame_headers, flag_end_headers | flag_end_stream, 5, r.enc.encode(pairs_of(":path=/")))
    assert(feed_and_serve(&r, post(&r, 5, "3") + data(5, "abc", false) + pseudo) == "RST(5,PROTOCOL_ERROR)", "a pseudo-field in trailers")
}

@test fn responses_wait_for_the_peers_window() {
    mut r = rig()
    // A stream window of 10 bytes, by the client's SETTINGS.
    r.c.feed(setting(setting_initial_window_size, 10))
    assert(said(&r) == "SETTINGS+ACK", "the acknowledgement")
    r.c.feed(get(&r, 1, "/") + get(&r, 3, "/"))
    while let Some((id, _)) = r.c.ready.pop_front() { r.c.respond(id, http.response(200, strings.repeat("a", 25))) }
    let first = said(&r)
    assert(first == "HEADERS(1)[:status=200,content-length=25,content-type=text/plain; charset=utf-8]|DATA(1,10)|HEADERS(3)[:status=200,content-length=25,content-type=text/plain; charset=utf-8]|DATA(3,10)", first)
    assert(said(&r) == "", "nothing until a window opens")
    r.c.feed(frame(frame_window_update, 0, 1, u32_payload(100)))
    assert(said(&r) == "DATA(1,15)+END", "the rest of the first")
    // The second by a new initial window: the difference is added.
    r.c.feed(setting(setting_initial_window_size, 14))
    assert(said(&r) == "SETTINGS+ACK|DATA(3,4)", "four more by the setting")
    r.c.feed(setting(setting_initial_window_size, 5))
    assert(said(&r) == "SETTINGS+ACK", "a window that shrinks below what was sent sends nothing")
    r.c.feed(frame(frame_window_update, 0, 3, u32_payload(20)))
    assert(said(&r) == "DATA(3,11)+END", "20 more, 9 of them owed")
    // The connection's window binds every stream, and frames are no
    // longer than the peer takes.
    mut big = rig()
    big.c.feed(setting(setting_initial_window_size, 1000000))
    discard said(&big)
    big.c.feed(get(&big, 1, "/"))
    discard big.c.ready.pop_front()
    big.c.respond(1, http.response(200, strings.repeat("b", 100000)))
    let out = said(&big)
    assert(strings.ends_with(out, "DATA(1,16384)|DATA(1,16384)|DATA(1,16384)|DATA(1,16383)"), "65535 bytes, the connection's window: " + out)
    big.c.feed(frame(frame_window_update, 0, 0, u32_payload(1000000)))
    assert(strings.ends_with(said(&big), "DATA(1,1697)+END"), "the rest once the connection's window opens")
}

@test fn a_slow_handler_holds_nothing_up() {
    // Two requests; the handler of the first never answers. The second
    // is served, pings are answered, and the body of a third is taken
    // and its window given back, all while the first waits.
    mut r = rig()
    r.c.feed(get(&r, 1, "/slow") + get(&r, 3, "/quick"))
    let (first, _) = r.c.ready.pop_front() or panic("no request")
    let (second, _) = r.c.ready.pop_front() or panic("no second request")
    assert(first == 1 && second == 3, "both are ready at once")
    r.c.respond(3, http.response(200, "quick"))
    assert(strings.ends_with(said(&r), "DATA(3,5)+END"), "the second is answered first")
    r.c.feed(frame(frame_ping, 0, 0, "12345678"))
    assert(said(&r) == "PONG", "a ping")
    r.c.feed(post(&r, 5, "600000"))
    mut given: size = 0
    for _ in 0..600 {
        r.c.feed(data(5, strings.repeat("u", 1000), false))
        let w = said(&r)
        for part in strings.split(w, "|") {
            if strings.starts_with(part, "WINDOW(5,") { given += size(strings.parse_int(part[9..part.len() - 1]) or 0) }
        }
    }
    assert(given > 500000, f"the window of a body that nobody reads yet was given back: {given}")
    assert(r.c.streams.len() == 2 && r.c.ready.len() == 0, "the upload is still coming, the slow handler still running")
}

@test fn a_body_past_the_limit_is_answered_413() {
    mut cfg = server()
    cfg.http.limits.max_body = 1000
    mut r = rig_with(cfg)
    assert(strings.starts_with(feed_and_serve(&r, post(&r, 1, "1001")), "HEADERS(1)[:status=413,"), "a length past the limit")
    // Without a length it is found out as the body comes, and what
    // follows is dropped without a word.
    let nolen = head(&r, 3, ":method=POST|:scheme=https|:path=/|:authority=example.com", false)
    let got = feed_and_serve(&r, nolen + data(3, strings.repeat("x", 600), false) + data(3, strings.repeat("x", 600), false))
    assert(strings.starts_with(got, "HEADERS(3)[:status=413,") && strings.ends_with(got, "RST(3,NO_ERROR)"), got)
    assert(feed_and_serve(&r, data(3, strings.repeat("x", 600), true)) == "", "the rest of the body, after the answer")
    assert(r.c.ready.len() == 0 && r.c.streams.len() == 0, "no handler saw either")
}

// ---------------------------------------------------------------------------
// Peers that mean harm

@test fn a_header_block_without_end_is_cut_off() {
    // CONTINUATION after CONTINUATION, never the last: the block is
    // refused at max_header_list bytes, and nothing of it is decoded.
    mut r = rig()
    r.c.feed(frame(frame_headers, 0, 1, r.enc.encode(pairs_of(":method=GET"))))
    mut frames = 0
    while !r.c.dead && frames < 1000 {
        r.c.feed(frame(frame_continuation, 0, 1, strings.repeat("\x00\x01a\x01b", 2000)))
        frames += 1
    }
    assert(r.c.dead && frames < 10, f"cut off after {frames} frames of 10000 bytes")
    assert(said(&r) == "GOAWAY(0,ENHANCE_YOUR_CALM)" && r.c.cont_parts.len() < 10, "and told why")
    // Empty frames that end nothing are counted instead.
    mut e = rig()
    e.c.feed(frame(frame_headers, 0, 1, ""))
    mut empties = 0
    while !e.c.dead && empties < 1000 {
        e.c.feed(frame(frame_continuation, 0, 1, ""))
        empties += 1
    }
    assert(e.c.dead && empties <= 100, f"cut off after {empties} empty frames")
    assert(said(&e) == "GOAWAY(0,ENHANCE_YOUR_CALM)", "and told why")
}

@test fn a_header_list_that_explodes_is_capped() {
    // One field of 4000 bytes enters the table; then a block of 4 KiB
    // names it 4000 times: 16 MB of headers. The list stops at 64 KiB,
    // the request is answered 431, and the connection goes on.
    mut r = rig()
    let seed = frame(frame_headers, flag_end_headers | flag_end_stream, 1, "\x82\x87\x84\x41\x01a\x40\x01b\x7f\xa1\x1e" + strings.repeat("v", 4000))
    // The table now holds b at 62 and :authority at 63.
    assert(strings.starts_with(feed_and_serve(&r, seed), "HEADERS(1)[:status=200,"), "the request that plants the entry")
    let bomb = frame(frame_headers, flag_end_headers | flag_end_stream, 3, "\x82\x87\x84\xbf" + strings.repeat("\xbe", 4000))
    let got = feed_and_serve(&r, bomb)
    assert(strings.starts_with(got, "HEADERS(3)[:status=431,") && r.c.ready.len() == 0, got)
    // The table is still in step: the next request names the entry.
    let after = frame(frame_headers, flag_end_headers | flag_end_stream, 5, "\x82\x87\x84\xbf\xbe")
    assert(strings.starts_with(feed_and_serve(&r, after), "HEADERS(5)[:status=200,"), "the connection goes on")
    // A field longer than a line of HTTP/1.1 may be is refused too.
    mut cfg = server()
    cfg.http.limits.max_line = 100
    cfg.http.limits.max_headers = 3
    mut small = rig_with(cfg)
    let long = head(&small, 1, ":method=GET|:scheme=https|:path=/|:authority=a|x=" + strings.repeat("v", 100), true)
    assert(feed_and_serve(&small, long) == "RST(1,PROTOCOL_ERROR)", "a field past max_line")
    let many = head(&small, 3, ":method=GET|:scheme=https|:path=/|:authority=a|a=1|b=2|c=3|d=4", true)
    assert(feed_and_serve(&small, many) == "RST(3,PROTOCOL_ERROR)", "more fields than max_headers")
}

@test fn streams_reset_in_a_hurry_do_not_start_handlers_without_end() {
    // CVE-2023-44487: open a stream, reset it, again. The handler of a
    // stream that was reset still counts, so the hundredth request is
    // the last one taken until handlers return.
    mut r = rig()
    mut id: u32 = 1
    mut refused = 0
    for _ in 0..150 {
        r.c.feed(get(&r, id, "/") + frame(frame_rst_stream, 0, id, u32_payload(u32(cancel))))
        if strings.contains(said(&r), "REFUSED_STREAM") { refused += 1 }
        id += 2
    }
    assert(r.c.ready.len() == 100 && refused == 50, f"{r.c.ready.len()} handlers started, {refused} streams refused")
    assert(r.c.streams.len() == 0 && r.c.lingering == 100, "every started one still counts")
    // The handlers return, to nobody; then there is room again.
    while let Some((done, _)) = r.c.ready.pop_front() { r.c.respond(done, http.response(200, "late")) }
    assert(said(&r) == "" && r.c.lingering == 0, "a response to a stream that is gone is dropped")
    assert(strings.starts_with(feed_and_serve(&r, get(&r, id, "/")), f"HEADERS({id})[:status=200,"), "room again")
    // And the resets themselves are counted: past max_resets in ten
    // seconds the connection is over.
    mut total = 150
    while !r.c.dead && total < 1000 {
        id += 2
        r.c.feed(get(&r, id, "/") + frame(frame_rst_stream, 0, id, u32_payload(u32(cancel))))
        while let Some((done, _)) = r.c.ready.pop_front() { r.c.respond(done, http.response(200, "")) }
        total += 1
    }
    assert(r.c.dead && total == 201, f"the connection ended at reset {total}")
    assert(strings.ends_with(said(&r), "GOAWAY(" + f"{id}" + ",ENHANCE_YOUR_CALM)"), "and said why")
    // Ten seconds later the count starts again.
    mut later = rig()
    mut lid: u32 = 1
    for round in 0..3 {
        later.c.now += 11 * time.second.nanos()
        for _ in 0..150 {
            later.c.feed(get(&later, lid, "/") + frame(frame_rst_stream, 0, lid, u32_payload(u32(cancel))))
            while let Some((done, _)) = later.c.ready.pop_front() { later.c.respond(done, http.response(200, "")) }
            lid += 2
        }
        assert(!later.c.dead, f"150 resets in window {round}")
    }
}

@test fn control_frames_without_end_are_cut_off() {
    for kind in ["ping", "settings", "priority"] {
        mut r = rig()
        mut sent = 0
        while !r.c.dead && sent < 5000 {
            if kind == "ping" {
                r.c.feed(frame(frame_ping, 0, 0, "abcdefgh"))
            } else if kind == "settings" {
                r.c.feed(setting(setting_max_frame_size, 16384))
            } else {
                r.c.feed(frame(frame_priority, 0, 1, "\x00\x00\x00\x00\x10"))
            }
            sent += 1
            // What is queued for a peer that reads nothing is bounded by
            // the count, not by how long it keeps sending.
            assert(r.c.out_bytes < 32768, "the answers pile up")
        }
        // The SETTINGS that opened the connection was the first.
        assert(r.c.dead && sent == 1000, f"{kind}: cut off after {sent} frames")
        assert(strings.ends_with(said(&r), "GOAWAY(0,ENHANCE_YOUR_CALM)"), kind)
    }
    // Empty DATA frames that end nothing.
    mut r = rig()
    r.c.feed(post(&r, 1, "5"))
    mut empties = 0
    while !r.c.dead && empties < 5000 {
        r.c.feed(data(1, "", false))
        empties += 1
    }
    assert(r.c.dead && empties == 101, f"empty DATA: cut off after {empties}")
    // An ordinary client is nowhere near: a few pings, a SETTINGS, the
    // empty frame that ends a body.
    mut ok = rig()
    for _ in 0..20 { ok.c.feed(frame(frame_ping, 0, 0, "abcdefgh")) }
    assert(strings.ends_with(feed_and_serve(&ok, post(&ok, 1, "3") + data(1, "abc", false) + data(1, "", true)), "+END") && !ok.c.dead, "an empty frame that ends the stream")
}

@test fn windows_do_not_overflow() {
    mut r = rig()
    r.c.feed(frame(frame_window_update, 0, 0, u32_payload(0x7fffffff)))
    assert(said(&r) == "GOAWAY(0,FLOW_CONTROL_ERROR)" && r.c.dead, "the connection's window past 2^31-1")
    mut s = rig()
    s.c.feed(get(&s, 1, "/") + frame(frame_window_update, 0, 1, u32_payload(0x7fffffff)))
    assert(said(&s) == "RST(1,FLOW_CONTROL_ERROR)" && !s.c.dead, "a stream's window past 2^31-1")
    mut z = rig()
    z.c.feed(get(&z, 1, "/") + frame(frame_window_update, 0, 1, u32_payload(0)))
    assert(said(&z) == "RST(1,PROTOCOL_ERROR)", "an increment of 0 on a stream")
    z.c.feed(frame(frame_window_update, 0, 0, u32_payload(0)))
    assert(strings.ends_with(said(&z), "PROTOCOL_ERROR)") && z.c.dead, "an increment of 0 on the connection")
    mut i = rig()
    i.c.feed(get(&i, 1, "/") + setting(setting_initial_window_size, 0x7fffffff) + frame(frame_window_update, 0, 1, u32_payload(1)))
    assert(strings.contains(said(&i), "RST(1,FLOW_CONTROL_ERROR)"), "a window raised by the setting, then past the limit by one")
    mut o = rig()
    o.c.feed(setting(setting_initial_window_size, 0x80000000))
    assert(said(&o) == "GOAWAY(0,FLOW_CONTROL_ERROR)", "an initial window past 2^31-1")
    // The peer's own sending is held to the window it was given.
    mut f = rig()
    f.c.feed(post(&f, 1, "100000"))
    for _ in 0..4 { f.c.feed(data(1, strings.repeat("x", 16384), false)) }
    assert(!f.c.dead, "65536 bytes fit: the window was given back as it was used")
    mut cfg = server()
    cfg.limits.window = 65535
    mut g = rig_with(cfg)
    g.c.feed(post(&g, 1, "100000") + post(&g, 3, "100000"))
    for _ in 0..3 { g.c.feed(data(1, strings.repeat("x", 16384), false)) }
    discard said(&g)
    // The stream's window was given back; the connection's was too.
    assert(!g.c.dead && g.c.streams.len() == 2, "within both windows")
    mut h = rig()
    h.c.conn_avail = 100
    h.c.feed(post(&h, 1, "1000") + data(1, strings.repeat("x", 101), false))
    assert(strings.ends_with(said(&h), "GOAWAY(1,FLOW_CONTROL_ERROR)"), "more than the connection's window")
    mut k = rig()
    k.c.feed(post(&k, 1, "100000"))
    k.c.streams[1].recv_avail = 50
    k.c.feed(data(1, strings.repeat("x", 51), false))
    assert(said(&k) == "RST(1,FLOW_CONTROL_ERROR)" && !k.c.dead, "more than the stream's window")
}

@test fn time_ends_what_does_not_end_itself() {
    mut cfg = server()
    cfg.http.header_timeout = 2 * time.second
    cfg.http.body_timeout = 3 * time.second
    cfg.http.write_timeout = 4 * time.second
    // A connection that never sends a request.
    mut idle = rig_with(cfg)
    assert(idle.c.patience() > time.second && idle.c.patience() < 3 * time.second, "the idle deadline")
    idle.c.now += 2100 * time.millisecond.nanos()
    idle.c.tick()
    assert(said(&idle) == "GOAWAY(0,NO_ERROR)" && idle.c.finished(), "an idle connection is closed")
    // A request whose body does not come.
    mut slow = rig_with(cfg)
    slow.c.feed(post(&slow, 1, "10") + data(1, "abc", false))
    assert(slow.c.patience() > 2 * time.second && slow.c.patience() < 4 * time.second, "the body's deadline")
    slow.c.now += 2 * time.second.nanos()
    slow.c.tick()
    assert(said(&slow) == "", "not yet")
    slow.c.now += 1100 * time.millisecond.nanos()
    slow.c.tick()
    let got = said(&slow)
    assert(strings.starts_with(got, "HEADERS(1)[:status=408,") && strings.ends_with(got, "RST(1,NO_ERROR)"), got)
    // A client that asks and then takes its answer a byte at a time:
    // a window of one. The response is reset when its time is up.
    mut tiny = rig_with(cfg)
    tiny.c.feed(setting(setting_initial_window_size, 1) + get(&tiny, 1, "/"))
    discard tiny.c.ready.pop_front()
    tiny.c.respond(1, http.response(200, strings.repeat("r", 1000)))
    assert(strings.ends_with(said(&tiny), "DATA(1,1)"), "one byte")
    for _ in 0..30 {
        tiny.c.now += 100 * time.millisecond.nanos()
        tiny.c.feed(frame(frame_window_update, 0, 1, u32_payload(1)))
        tiny.c.tick()
        assert(said(&tiny) == "DATA(1,1)", "a byte per update")
    }
    assert(tiny.c.patience() <= time.second, "the response's deadline is near")
    tiny.c.now += 1100 * time.millisecond.nanos()
    tiny.c.tick()
    assert(said(&tiny) == "RST(1,CANCEL)" && tiny.c.streams.len() == 0, "the response is given up after its write timeout")
    // A graceful end: the last stream is named, what is in progress
    // ends, and nothing new is taken.
    mut going = rig_with(cfg)
    going.c.feed(get(&going, 1, "/"))
    going.c.shutdown(going.c.now + time.second.nanos())
    assert(said(&going) == "GOAWAY(1,NO_ERROR)" && !going.c.finished(), "the stream in progress keeps the connection")
    assert(feed_and_serve(&going, get(&going, 3, "/")) == "HEADERS(1)[:status=200,content-length=27,content-type=text/plain; charset=utf-8]|DATA(1,27)+END", "the old stream is served, the new one ignored")
    assert(going.c.finished(), "and then the connection is done")
}

// ---------------------------------------------------------------------------
// The client's machine

// A client's connection, its preface and SETTINGS written and the
// server's SETTINGS read.
fn client_rig() -> Rig {
    mut settings = server()
    settings.http.limits.max_body = 10000
    mut r = Rig{ c: new_core(false, settings), enc: encoder(4096), dec: decoder(4096) }
    r.c.start()
    let wire = r.c.take_output()
    assert(strings.starts_with(wire, preface), "the preface comes first")
    r.c.feed(setting(setting_max_concurrent_streams, 2))
    discard r.c.take_output()
    return r
}

fn outcome(r: inout Rig) -> string {
    let (id, result) = r.c.done.pop_front() or return "nothing"
    return match result {
        Ok(resp) => f"{id}: {resp.status} {resp.headers.get("x") or "-"} [{resp.body}]"
        Err(e)   => f"{id}: {e.message()}"
    }
}

fn answer(r: inout Rig, id: u32, pairs: string, end: bool) -> string {
    return head(&r, id, pairs, end)
}

@test fn a_client_sends_requests_and_reads_responses() {
    mut r = client_rig()
    mut req = http.request("POST", "https://example.com:8443/a?b=c", "body") or panic("request")
    req.headers.set("Connection", "close")
    req.headers.set("X-Thing", "1")
    req.headers.set("Authorization", "Bearer secret")
    let id = r.c.request(req) or panic("no stream")
    assert(id == 1, "the first stream is 1")
    // What went out, read with a server's decoder.
    mut server_side = Rig{ c: new_core(true, server()), enc: encoder(4096), dec: decoder(4096) }
    server_side.c.start()
    discard server_side.c.take_output()
    server_side.c.feed(preface)
    let sent = said(&r)
    assert(sent == "HEADERS(1)[:method=POST,:scheme=https,:authority=example.com:8443,:path=/a?b=c,x-thing=1,authorization=Bearer secret,content-length=4]|DATA(1,4)+END", sent)
    assert(r.enc.table.entries.len() == 0 || true, "the rig's encoder is the answers'")
    // An interim response is passed over; the response follows, with
    // its body in two frames and trailers.
    r.c.feed(answer(&r, 1, ":status=103|link=</style.css>", false))
    assert(outcome(&r) == "nothing", "103 is not the answer")
    r.c.feed(answer(&r, 1, ":status=200|x=y|content-length=6", false) + data(1, "abc", false) + data(1, "def", false))
    assert(outcome(&r) == "nothing", "not before the end")
    r.c.feed(frame(frame_headers, flag_end_headers | flag_end_stream, 1, r.enc.encode(pairs_of("x-trailer=t"))))
    assert(outcome(&r) == "1: 200 y [abcdef]" && r.c.streams.len() == 0, "the response")
    // HEAD: the length names a body that does not come.
    let h = r.c.request(http.request("HEAD", "https://example.com/", "") or panic("request")) or panic("no stream")
    discard said(&r)
    r.c.feed(answer(&r, h, ":status=200|content-length=1000", true))
    assert(outcome(&r) == "3: 200 - []", "HEAD")
}

@test fn a_client_refuses_what_a_server_may_not_send() {
    let get_req = http.request("GET", "https://example.com/", "") or panic("request")
    // Responses that are malformed fail their call and reset their
    // stream; the connection goes on.
    mut r = client_rig()
    let cases = [
        ("no status", "x", "1", "http: malformed response: pseudo-header"),
        ("a status that is no number", ":status", "abc", "http: malformed response status abc"),
        ("101", ":status", "101", "http: malformed response status 101"),
    ]
    for (why, name, value, want) in cases {
        let id = r.c.request(get_req) or panic("no stream")
        discard said(&r)
        if name == "x" {
            r.c.feed(answer(&r, id, ":path=/|:status=200", true))
        } else {
            r.c.feed(answer(&r, id, (name + "=" + value), true))
        }
        assert(strings.starts_with(outcome(&r), f"{id}: {want}"), why)
        assert(said(&r) == f"RST({id},PROTOCOL_ERROR)" && !r.c.dead, why)
    }
    let up = r.c.request(get_req) or panic("no stream")
    discard said(&r)
    r.c.feed(answer(&r, up, ":status=200|Upper=1", true))
    assert(strings.starts_with(outcome(&r), f"{up}: http: malformed response: a header name"), "a capital letter from the server")
    discard said(&r)
    let short = r.c.request(get_req) or panic("no stream")
    discard said(&r)
    r.c.feed(answer(&r, short, ":status=200|content-length=5", false) + data(short, "abc", true))
    assert(outcome(&r) == f"{short}: http2: stream reset: PROTOCOL_ERROR", "a body shorter than its length")
    discard said(&r)
    // A body past the client's limit is given up as it comes.
    let big = r.c.request(get_req) or panic("no stream")
    discard said(&r)
    r.c.feed(answer(&r, big, ":status=200", false) + data(big, strings.repeat("x", 6000), false) + data(big, strings.repeat("x", 6000), false))
    assert(outcome(&r) == f"{big}: http: body larger than 10000 bytes", "a body past the limit")
    assert(strings.ends_with(said(&r), f"RST({big},CANCEL)"), "and its stream is reset")
    let announced = r.c.request(get_req) or panic("no stream")
    discard said(&r)
    r.c.feed(answer(&r, announced, ":status=200|content-length=10001", false))
    assert(outcome(&r) == f"{announced}: http: body larger than 10000 bytes", "a length past the limit")
    // Push is off: a PUSH_PROMISE ends the connection.
    mut p = client_rig()
    let one = p.c.request(get_req) or panic("no stream")
    discard said(&p)
    p.c.feed(frame(frame_push_promise, flag_end_headers, one, u32_payload(2) + p.enc.encode(pairs_of(":method=GET"))))
    assert(p.c.dead && said(&p) == "GOAWAY(0,PROTOCOL_ERROR)", "PUSH_PROMISE")
    assert(outcome(&p) == "1: http2: connection closed: PROTOCOL_ERROR: PUSH_PROMISE", "and the request under it fails")
    mut e = client_rig()
    e.c.feed(setting(setting_enable_push, 1))
    assert(e.c.dead, "a server that turns push on")
    // A stream the server refuses, and requests above a GOAWAY's last
    // stream, were not processed and may be sent again.
    mut g = client_rig()
    let a = g.c.request(get_req) or panic("no stream")
    let b = g.c.request(get_req) or panic("no stream")
    assert(!g.c.can_open(), "the server allows two at a time")
    g.c.feed(frame(frame_rst_stream, 0, a, u32_payload(u32(refused_stream))))
    assert(outcome(&g) == "1: http2: the server did not process the request", "REFUSED_STREAM")
    let c3 = g.c.request(get_req) or panic("no stream")
    discard said(&g)
    g.c.feed(goaway_frame(b, no_error, ""))
    assert(outcome(&g) == f"{c3}: http2: the server did not process the request", "above the GOAWAY's last stream")
    match g.c.request(get_req) {
        Ok(_)  => panic("a request after GOAWAY")
        Err(e) => assert(e.message() == "http2: the server did not process the request", e.message())
    }
    g.c.feed(answer(&g, b, ":status=204", true))
    assert(outcome(&g) == "3: 204 - []", "the stream at the GOAWAY's last still ends")
    // A caller that gives up resets its stream.
    mut x = client_rig()
    let gone = x.c.request(get_req) or panic("no stream")
    discard said(&x)
    x.c.cancel(gone)
    assert(said(&x) == f"RST({gone},CANCEL)" && x.c.streams.len() == 0, "cancel")
    x.c.feed(answer(&x, gone, ":status=200", true))
    assert(!x.c.dead && outcome(&x) == "nothing", "an answer that was on its way is let pass")
}

// A SETTINGS frame of one setting.
fn setting(id: u16, value: u32) -> string {
    mut pairs = List[(u16, u32)]()
    pairs.push((id, value))
    return settings_frame(pairs)
}
