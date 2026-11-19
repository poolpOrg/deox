import "context"
import "http"
import "io"
import "net"
import "strings"
import "sync"
import "time"

// ---------------------------------------------------------------------------
// A server and its handlers

// Sends back what it reads until the connection ends.
fn echo(conn: own Conn) {
    var c = conn
    loop {
        let m = c.read() or break
        c.write(m) or break
    }
}

struct Echo : http.Handler {
    opts: Options
}

fn (e: Echo) handle(req: http.Request) -> http.Response {
    if req.path() != "/echo" { return http.response(404, "no such path\n") }
    return upgrade(req, e.opts, echo)
}

// A server on a free port that echoes on /echo until the context it
// returns is cancelled.
fn serve_echo(opts: Options) -> Result[(string, context.Context), Error] {
    let ctx = context.with_cancel(context.background())
    let l = match net.listen("127.0.0.1:0") {
        Ok(l)  => l
        Err(e) => return Err(Error.Io(err: e))
    }
    let addr = l.addr()
    spawn serve_until(l, Echo{ opts: opts.copy() }, ctx.copy())
    return Ok((addr, ctx))
}

fn serve_until(l: own net.Listener, h: own Echo, ctx: own context.Context) {
    discard http.serve_ctx(l, h, ctx)
}

fn text_of(m: Message) -> string {
    return match m {
        Text(s)   => "T:" + s
        Binary(b) => "B:" + b
    }
}

fn kind(e: Error) -> string {
    return e.message()
}

// ---------------------------------------------------------------------------
// End to end

@test fn echoes_text_and_binary() -> Result[(), Error] {
    let (addr, ctx) = serve_echo(options())?
    var c = dial(f"ws://{addr}/echo", options())?
    assert(c.subprotocol() == "" && !c.is_compressed(), "nothing negotiated by default")
    c.write_text("hello")?
    assert(text_of(c.read()?) == "T:hello", "text")
    c.write_binary("\x00\xff\x80 bytes")?
    assert(text_of(c.read()?) == "B:\x00\xff\x80 bytes", "binary")
    c.write_text("")?
    assert(text_of(c.read()?) == "T:", "an empty message")
    c.write_text("κόσμε \u{1F600}")?
    assert(text_of(c.read()?) == "T:κόσμε \u{1F600}", "text past ASCII")
    // Sizes around the three forms of a length.
    for n in [125, 126, 127, 65535, 65536, 300000] {
        let data = strings.repeat("a", size(n))
        c.write(Message.Binary(data: data.copy()))?
        match c.read()? {
            Binary(b) => assert(b == data, f"{n} bytes came back as {b.len()}")
            Text(_)   => panic("binary came back as text")
        }
    }
    match c.write_text("\xc3\x28") {
        Ok(_)  => panic("sent text that is not UTF-8")
        Err(e) => assert(kind(e) == "websocket: text that is not UTF-8", kind(e))
    }
    c.ping("are you there")?
    c.write_text("after the ping")?
    assert(text_of(c.read()?) == "T:after the ping" && c.pongs() == 1, f"the pong was counted: {c.pongs()}")
    c.close(normal, "done")?
    ctx.cancel()
    return Ok(())
}

@test fn the_closing_handshake_carries_code_and_reason() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let seen = chan string(4)
    spawn serve_until_seen(l, seen.copy())

    // The client closes: the server's read reports the code and reason.
    let a = dial(f"ws://{addr}/a", options())?
    a.close(going_away, "bye for now")?
    assert((<-seen or "?") == "websocket: closed (1001: bye for now)", "the server saw the client's close")

    // The server closes: the client's read reports them.
    var b = dial(f"ws://{addr}/b", options())?
    match b.read() {
        Ok(_)  => panic("a message from a server that closes")
        Err(e) => assert(kind(e) == "websocket: closed (4001: go away)", kind(e))
    }
    match b.read() {
        Ok(_)  => panic("a read after the end")
        Err(e) => assert(kind(e) == "websocket: closed (4001: go away)", "the end is remembered")
    }
    match b.write_text("too late") {
        Ok(_)  => panic("a write after the close")
        Err(e) => assert(kind(e) == "websocket: a close frame was sent", kind(e))
    }
    assert((<-seen or "?") == "ok", "the server's close was answered")

    // A close without a code.
    let c = dial(f"ws://{addr}/a", options())?
    c.close(no_status, "")?
    assert((<-seen or "?") == "websocket: closed (1005)", "no code is 1005 to the reader")

    // What may not be said.
    for code in [0, 999, 1004, 1005 + 1, 1015, 1016, 2999, 5000] {
        let d = dial(f"ws://{addr}/a", options())?
        match d.close(code, "") {
            Ok(_)  => panic(f"closed with {code}")
            Err(e) => assert(kind(e) == f"websocket: close code {code}", kind(e))
        }
        assert((<-seen or "?") == "websocket: closed (1006)", "a dropped connection is abnormal")
    }
    let d = dial(f"ws://{addr}/a", options())?
    match d.close(normal, strings.repeat("r", 124)) {
        Ok(_)  => panic("a reason too long")
        Err(e) => assert(kind(e) == "websocket: close reason longer than 123 bytes", kind(e))
    }
    return Ok(())
}

struct Closer : http.Handler {
    seen: chan string
}

fn (h: Closer) handle(req: http.Request) -> http.Response {
    let (resp, pending) = match accept(req, options()) {
        Ok(agreed) => agreed
        Err(e)     => return e.response()
    }
    if req.path() == "/a" {
        spawn report_end(pending, h.seen.copy())
    } else {
        spawn close_first(pending, h.seen.copy())
    }
    return resp
}

fn report_end(p: own Pending, seen: own chan string) {
    var c = p.wait() or return
    match c.read() {
        Ok(m)  => seen <- text_of(m)
        Err(e) => seen <- kind(e)
    }
}

fn close_first(p: own Pending, seen: own chan string) {
    let c = p.wait() or return
    match c.close(4001, "go away") {
        Ok(_)  => seen <- "ok"
        Err(e) => seen <- kind(e)
    }
}

fn serve_until_seen(l: own net.Listener, seen: own chan string) {
    discard http.serve(l, Closer{ seen: seen })
}

@test fn messages_come_and_go_in_fragments() -> Result[(), Error] {
    var small = options()
    small.frame_size = 7
    let (addr, ctx) = serve_echo(small)?
    var c = dial(f"ws://{addr}/echo", small)?
    let long = strings.repeat("0123456789", 20)
    c.write_text(long)?
    assert(text_of(c.read()?) == "T:" + long, "a message cut into frames of 7 bytes each way")
    // Written a part at a time, a character cut in two between parts.
    var w = c.text_writer()?
    w.write("caf\xc3")?
    match c.write_text("in between") {
        Ok(_)  => panic("a message inside another")
        Err(e) => assert(kind(e) == "websocket: a message is being written in parts", kind(e))
    }
    c.ping("pings pass")?
    w.write("\xa9 au ")?
    w.write("")?
    w.write("lait")?
    w.close()?
    assert(text_of(c.read()?) == "T:café au lait" && c.pongs() == 1, "parts make one message")
    var bw = c.binary_writer()?
    bw.close()?
    assert(text_of(c.read()?) == "B:", "a message of no parts is empty")
    var bad = c.text_writer()?
    match bad.write("\xff") {
        Ok(_)  => panic("a part that is not UTF-8")
        Err(e) => assert(kind(e) == "websocket: text that is not UTF-8", kind(e))
    }
    ctx.cancel()
    return Ok(())
}

@test fn compression_is_used_when_both_ask() -> Result[(), Error] {
    var packed = options()
    packed.compression = true
    let (addr, ctx) = serve_echo(packed)?
    let (plain_addr, plain_ctx) = serve_echo(options())?
    let text = strings.repeat("the same words again and again. ", 400)
    for takeover in [true, false] {
        var mine = packed.copy()
        mine.no_context_takeover = !takeover
        var c = dial(f"ws://{addr}/echo", mine)?
        assert(c.is_compressed(), "both asked")
        for round in 0..3 {
            c.write_text(text)?
            assert(text_of(c.read()?) == "T:" + text, f"round {round}, takeover {takeover}")
        }
        c.write_binary("tiny")?
        assert(text_of(c.read()?) == "B:tiny", "a short message goes as it is")
        c.write_text("")?
        assert(text_of(c.read()?) == "T:", "an empty one")
        var w = c.text_writer()?
        for _ in 0..50 { w.write("part after part after part, ")? }
        w.close()?
        assert(text_of(c.read()?) == "T:" + strings.repeat("part after part after part, ", 50), "compressed across parts")
        c.close(normal, "")?
    }
    // One side alone does not make it so.
    let a = dial(f"ws://{plain_addr}/echo", packed)?
    assert(!a.is_compressed(), "the server did not ask")
    let b = dial(f"ws://{addr}/echo", options())?
    assert(!b.is_compressed(), "the client did not ask")
    ctx.cancel()
    plain_ctx.cancel()
    return Ok(())
}

@test fn limits_end_the_connection() -> Result[(), Error] {
    var tight = options()
    tight.max_message = 1000
    tight.max_frame = 600
    tight.compression = true
    let (addr, ctx) = serve_echo(tight)?
    var roomy = options()
    // A frame past the server's limit.
    var a = dial(f"ws://{addr}/echo", roomy)?
    a.write_binary(strings.repeat("x", 601))?
    match a.read() {
        Ok(_)  => panic("a frame past the limit was echoed")
        Err(e) => assert(kind(e) == "websocket: closed (1009)", kind(e))
    }
    // A message past it, in frames that are each small enough.
    roomy.frame_size = 500
    var b = dial(f"ws://{addr}/echo", roomy)?
    b.write_binary(strings.repeat("x", 1000))?
    assert(text_of(b.read()?).len() == 1002, "a message at the limit")
    b.write_binary(strings.repeat("x", 1001))?
    match b.read() {
        Ok(_)  => panic("a message past the limit was echoed")
        Err(e) => assert(kind(e) == "websocket: closed (1009)", kind(e))
    }
    // A message that is small on the wire and large once inflated.
    roomy.compression = true
    var c = dial(f"ws://{addr}/echo", roomy)?
    assert(c.is_compressed(), "compressed")
    c.write_binary(strings.repeat("\x00", 200000))?
    match c.read() {
        Ok(_)  => panic("a message past the limit once inflated was echoed")
        Err(e) => assert(kind(e) == "websocket: closed (1009)", kind(e))
    }
    // The reader's own limit: the error names it.
    var d_opts = options()
    d_opts.max_message = 10
    let (plain, plain_ctx) = serve_echo(options())?
    var d = dial(f"ws://{plain}/echo", d_opts)?
    d.write_text("eleven byte")?
    match d.read() {
        Ok(_)  => panic("read a message past its limit")
        Err(e) => assert(kind(e) == "websocket: message or frame longer than 10 bytes", kind(e))
    }
    ctx.cancel()
    plain_ctx.cancel()
    return Ok(())
}

// Sends n numbered messages.
fn send_numbers(tx: own Sender, who: int, n: int, wg: own sync.WaitGroup) {
    for i in 0..n { discard tx.write_text(f"{who}:{i}:" + strings.repeat("p", 2000)) }
    wg.done()
}

@test fn one_task_reads_while_others_write() -> Result[(), Error] {
    let (addr, ctx) = serve_echo(options())?
    var c = dial(f"ws://{addr}/echo", options())?
    let wg = sync.wait_group()
    wg.add(4)
    for who in 0..4 { spawn send_numbers(c.sender(), who, 50, wg.copy()) }
    var next = [4]int{}
    for _ in 0..200 {
        let m = match c.read()? {
            Text(s)   => s
            Binary(_) => panic("binary")
        }
        let parts = strings.split_n(m, ":", 3)
        let who = strings.parse_int(parts.get(0) or "") or panic("who")
        let i = strings.parse_int(parts.get(1) or "") or panic("which")
        assert(i == next[size(who)], f"sender {who}: message {i} when {next[size(who)]} was due")
        assert((parts.get(2) or "") == strings.repeat("p", 2000), "a message cut by another")
        next[size(who)] += 1
    }
    wg.wait()
    // A read that is stopped loses nothing.
    let stop = chan ()(1)
    stop <- ()
    match c.read_until(stop) {
        Ok(_)  => panic("a message nobody sent")
        Err(e) => assert(kind(e) == "websocket: cancelled", kind(e))
    }
    let limit = context.with_timeout(context.background(), 20 * time.millisecond)
    match c.read_ctx(limit) {
        Ok(_)  => panic("a message nobody sent")
        Err(e) => assert(kind(e) == "websocket: cancelled", kind(e))
    }
    c.write_text("still here")?
    assert(text_of(c.read()?) == "T:still here", "the connection goes on after a stopped read")
    // Another task starts the close; the reader sees it through.
    let tx = c.sender()
    tx.close(normal, "enough")?
    match c.read() {
        Ok(_)  => panic("a message after the close")
        Err(e) => assert(kind(e) == "websocket: closed (1000)", kind(e))
    }
    ctx.cancel()
    return Ok(())
}

// ---------------------------------------------------------------------------
// The handshake

fn upgrade_request(extra: string) -> http.Request {
    var r = io.buffered(Fixed{ data: "GET /echo HTTP/1.1\r\nHost: example.com:8080\r\nUpgrade: websocket\r\nConnection: keep-alive, Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n" + extra + "\r\n", pos: 0 })
    let req = http.read_request(&r) or panic("the request does not parse")
    return req or panic("no request")
}

struct Fixed {
    data: string
    pos: size
}

fn (f: inout Fixed) read(max: size) -> Result[string, io.Error] {
    let n = if f.data.len() - f.pos < max { f.data.len() - f.pos } else { max }
    let out = f.data[f.pos..f.pos + n].copy()
    f.pos += n
    return Ok(out)
}

fn refusal(extra: string, opts: Options) -> string {
    return match accept(upgrade_request(extra), opts) {
        Ok((resp, _)) => f"{resp.status}"
        Err(e)        => f"{e.response().status} {kind(e)}"
    }
}

@test fn accept_answers_the_rfc_example() {
    let (resp, _) = accept(upgrade_request(""), options()) or panic("refused")
    assert(resp.status == 101 && resp.wants_take_over(), "a 101 that takes the connection")
    assert((resp.headers.get("Sec-WebSocket-Accept") or "") == "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=", "the accept key of RFC 6455 §1.3")
    assert((resp.headers.get("Upgrade") or "") == "websocket" && (resp.headers.get("Connection") or "") == "Upgrade", "the upgrade headers")
    assert(!resp.headers.contains("Sec-WebSocket-Protocol") && !resp.headers.contains("Sec-WebSocket-Extensions"), "nothing that was not asked for")
}

@test fn accept_refuses_what_is_not_a_handshake() {
    let o = options()
    var r = io.buffered(Fixed{ data: "GET /echo HTTP/1.1\r\nHost: h\r\n\r\n", pos: 0 })
    let plain = http.read_request(&r)
    match accept((plain or panic("parse")) or panic("none"), o) {
        Ok(_)  => panic("upgraded a plain request")
        Err(e) => {
            let r = e.response()
            assert(r.status == 426 && r.reason == "Upgrade Required" && (r.headers.get("Sec-WebSocket-Version") or "") == "13", f"{r.status}")
        }
    }
    var bad = upgrade_request("")
    bad.method = "POST"
    match accept(bad, o) { Ok(_) => panic("a POST"), Err(e) => assert(e.response().status == 400, kind(e)) }
    bad = upgrade_request("")
    bad.headers.set("Sec-WebSocket-Version", "8")
    match accept(bad, o) { Ok(_) => panic("version 8"), Err(e) => assert(e.response().status == 426, kind(e)) }
    bad = upgrade_request("")
    bad.headers.set("Sec-WebSocket-Key", "c2hvcnQ=")
    match accept(bad, o) { Ok(_) => panic("a short key"), Err(e) => assert(kind(e) == "websocket: handshake: bad Sec-WebSocket-Key (status 400)", kind(e)) }
    bad = upgrade_request("")
    bad.headers.remove("Sec-WebSocket-Key")
    match accept(bad, o) { Ok(_) => panic("no key"), Err(e) => assert(e.response().status == 400, kind(e)) }
    bad = upgrade_request("")
    bad.proto = "HTTP/1.0"
    match accept(bad, o) { Ok(_) => panic("HTTP/1.0"), Err(e) => assert(e.response().status == 400, kind(e)) }
}

@test fn accept_checks_the_origin() {
    var o = options()
    assert(refusal("", o) == "101", "no Origin: not a browser")
    assert(refusal("Origin: http://example.com:8080\r\n", o) == "101", "the request's own host")
    assert(refusal("Origin: https://EXAMPLE.com:8080\r\n", o) == "101", "without case, whatever the scheme")
    assert(refusal("Origin: http://example.com\r\n", o) == "403 websocket: origin http://example.com is not allowed", refusal("Origin: http://example.com\r\n", o))
    assert(strings.starts_with(refusal("Origin: http://evil.example\r\n", o), "403 "), "another host")
    assert(strings.starts_with(refusal("Origin: null\r\n", o), "403 "), "the null origin")
    assert(strings.starts_with(refusal("Origin: http://example.com:8080\r\nOrigin: http://evil.example\r\n", o), "400 "), "two origins")
    o.origins.push("https://app.example.org")
    assert(refusal("Origin: https://APP.example.org\r\n", o) == "101", "a listed origin")
    assert(strings.starts_with(refusal("Origin: http://app.example.org\r\n", o), "403 "), "listed with another scheme")
    o.any_origin = true
    assert(refusal("Origin: http://evil.example\r\n", o) == "101", "any origin when asked for")
}

@test fn accept_picks_a_subprotocol_and_the_extension() {
    var o = options()
    o.subprotocols.push("chat.v2")
    o.subprotocols.push("chat.v1")
    let (resp, _) = accept(upgrade_request("Sec-WebSocket-Protocol: chat.v1, chat.v2\r\nSec-WebSocket-Protocol: other\r\n"), o) or panic("refused")
    assert((resp.headers.get("Sec-WebSocket-Protocol") or "") == "chat.v2", "the server's first that the client offers")
    let (none, _) = accept(upgrade_request("Sec-WebSocket-Protocol: other, CHAT.V1\r\n"), o) or panic("refused")
    assert(!none.headers.contains("Sec-WebSocket-Protocol"), "none in common: none named")

    let ext = fn(offer: string, o: Options) -> string {
        let (resp, _) = accept(upgrade_request("Sec-WebSocket-Extensions: " + offer + "\r\n"), o) or return "refused"
        return resp.headers.get("Sec-WebSocket-Extensions") or "-"
    }
    assert(ext("permessage-deflate", o) == "-", "not unless the server asks too")
    o.compression = true
    assert(ext("permessage-deflate", o) == "permessage-deflate", "the plain offer")
    assert(ext("permessage-deflate; client_max_window_bits", o) == "permessage-deflate", "the client's window is its own business")
    assert(ext("permessage-deflate; client_max_window_bits=10; server_no_context_takeover", o) == "permessage-deflate; server_no_context_takeover", "what the client asks of the server")
    assert(ext("permessage-deflate; client_no_context_takeover", o) == "permessage-deflate; client_no_context_takeover", "what the client says of itself")
    assert(ext("permessage-deflate; server_max_window_bits=15", o) == "permessage-deflate", "the full window")
    assert(ext("permessage-deflate; server_max_window_bits=10", o) == "-", "a smaller window is declined")
    assert(ext("permessage-deflate; server_max_window_bits=10, permessage-deflate", o) == "permessage-deflate", "and the next offer taken")
    assert(ext("x-webkit-deflate-frame, permessage-deflate", o) == "permessage-deflate", "other extensions are passed over")
    assert(ext("permessage-deflate; server_max_window_bits=7", o) == "-", "a window that is none")
    assert(ext("permessage-deflate; server_no_context_takeover; server_no_context_takeover", o) == "-", "a parameter twice")
    assert(ext("permessage-deflate; unheard_of", o) == "-", "a parameter nobody knows")
    assert(ext("permessage-deflate; server_no_context_takeover=1", o) == "-", "a value where none belongs")
    assert(ext("permessage-deflate; =", o) == "refused", "not a list of extensions")
    o.no_context_takeover = true
    assert(ext("permessage-deflate", o) == "permessage-deflate; server_no_context_takeover; client_no_context_takeover", "the server's own wish")
}

// A server that answers a handshake with a canned response.
fn canned(l: own net.Listener, answer: own string, n: int) {
    for _ in 0..n {
        let c = l.accept() or return
        var r = io.buffered(c)
        discard http.read_request(&r)
        discard io.write_source(&r, answer)
    }
}

fn dial_error(addr: string, opts: Options) -> string {
    return match dial(f"ws://{addr}/", opts) {
        Ok(_)  => "connected"
        Err(e) => kind(e)
    }
}

@test fn dial_refuses_an_answer_that_does_not_hold_up() -> Result[(), Error] {
    let answers = [
        ("HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n", "websocket: handshake: the server answered 200 OK (status 200)"),
        ("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: AAAAAAAAAAAAAAAAAAAAAAAAAAA=\r\n\r\n", "websocket: handshake: wrong Sec-WebSocket-Accept"),
        ("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\n\r\n", "websocket: handshake: a 101 that does not switch to websocket"),
        ("not http at all\r\n\r\n", "websocket: handshake: http: malformed status line not http at all"),
    ]
    for (answer, want) in answers {
        let l = net.listen("127.0.0.1:0")?
        let addr = l.addr()
        spawn canned(l, answer.copy(), 1)
        assert(dial_error(addr, options()) == want, dial_error(addr, options()))
    }
    // A server that says nothing: the handshake has its own timeout.
    let silent = net.listen("127.0.0.1:0")?
    var quick = options()
    quick.handshake_timeout = 30 * time.millisecond
    assert(dial_error(silent.addr(), quick) == "websocket: timeout", "the handshake's timeout")
    let ctx = context.with_timeout(context.background(), 30 * time.millisecond)
    match dial_ctx(ctx, f"ws://{silent.addr()}/", options()) {
        Ok(_)  => panic("connected to a silent server")
        Err(e) => assert(kind(e) == "websocket: cancelled", kind(e))
    }
    // What is no WebSocket URL, and what the options may not say.
    for (target, want) in [
        ("http://example.com/", "websocket: scheme http: a WebSocket URL starts with ws:// or wss://"),
        ("ws:///path", "websocket: a WebSocket URL without a host"),
        ("ws://example.com/#frag", "websocket: a WebSocket URL has no fragment"),
    ] {
        match dial(target, options()) {
            Ok(_)  => panic("dialed " + target)
            Err(e) => assert(kind(e) == want, kind(e))
        }
    }
    let (addr, served) = serve_echo(options())?
    var own_host = options()
    own_host.headers.add("Sec-WebSocket-Key", "mine")
    assert(dial_error(addr, own_host) == "websocket: header Sec-WebSocket-Key belongs to the handshake", dial_error(addr, own_host))
    assert(dial_error(addr, options()) == "websocket: handshake: the server answered 404 Not Found (status 404)", "a path that does not upgrade")
    // The origin a client names is checked like a browser's.
    var from = options()
    from.headers.add("Origin", "http://elsewhere.example")
    match dial(f"ws://{addr}/echo", from) {
        Ok(_)  => panic("an origin that is not the server's")
        Err(e) => assert(kind(e) == "websocket: handshake: the server answered 403 Forbidden (status 403)", kind(e))
    }
    served.cancel()
    return Ok(())
}

struct Proto : http.Handler { }

fn (p: Proto) handle(req: http.Request) -> http.Response {
    var o = options()
    o.subprotocols.push("v2")
    o.subprotocols.push("v1")
    return upgrade(req, o, name_proto)
}

fn name_proto(conn: own Conn) {
    let c = conn
    discard c.write_text("speaking " + c.subprotocol())
    discard c.close(normal, "")
}

fn serve_proto(l: own net.Listener) {
    discard http.serve(l, Proto{})
}

@test fn both_ends_agree_on_a_subprotocol() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    spawn serve_proto(l)
    var o = options()
    o.subprotocols.push("v1")
    o.subprotocols.push("v2")
    o.headers.add("Cookie", "id=7")
    var c = dial(f"ws://{addr}/", o)?
    assert(c.subprotocol() == "v2", "the server's preference among the client's offers")
    assert(text_of(c.read()?) == "T:speaking v2", "and the server knows it")
    var none = dial(f"ws://{addr}/", options())?
    assert(none.subprotocol() == "" && text_of(none.read()?) == "T:speaking ", "none offered, none spoken")
    return Ok(())
}
