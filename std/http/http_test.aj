import "context"
import "io"
import "net"
import "strings"
import "time"

// A Reader that hands out fixed pieces, so lines and bodies straddle reads.
struct Fixed {
    data: string
    pos: size
    step: size
}

fn (f: inout Fixed) read(max: size) -> Result[string, io.Error] {
    if f.pos >= f.data.len() { return Ok("") }
    var n = if f.step < max { f.step } else { max }
    if f.pos + n > f.data.len() { n = f.data.len() - f.pos }
    let out = f.data[f.pos..f.pos + n].copy()
    f.pos += n
    return Ok(out)
}

fn fixed(data: string, step: size) -> io.BufReader[Fixed] {
    return io.buffered(Fixed{ data: data.copy(), pos: 0, step: step })
}

@test fn headers_ignore_case_and_keep_order() {
    var h = headers()
    h.add("Content-Type", "text/plain")
    h.add("X-Tag", "one")
    h.add("x-tag", "two")
    assert((h.get("content-type") or "?") == "text/plain", "get without case")
    assert(h.get_all("X-TAG").len() == 2 && (h.get_all("X-TAG").get(1) or "") == "two", "every value, in order")
    assert(h.contains("x-Tag") && !h.contains("Nope"), "contains")
    h.set("X-Tag", "three")
    assert(h.get_all("x-tag").len() == 1 && (h.get("X-Tag") or "") == "three" && h.len() == 2, "set replaces all")
    h.remove("content-type")
    assert(h.len() == 1 && !h.contains("Content-Type"), "remove")
    var seen = ""
    h.each(fn(name, value) { seen = seen + name + "=" + value })
    assert(seen == "X-Tag=three", seen)
}

@test fn reads_requests_and_responses() -> Result[(), Error] {
    var r = fixed("POST /path/x?k=v HTTP/1.1\r\nHost: h\r\nContent-Length: 5\r\nX-A: 1\r\n\r\nhelloGET / HTTP/1.0\r\n\r\n", 7)
    let req = read_request(&r)? or panic("no request")
    assert(req.method == "POST" && req.path() == "/path/x" && (req.query("k") or "?") == "v", f"{req.method} {req.path()}")
    assert(req.proto == "HTTP/1.1" && (req.headers.get("x-a") or "?") == "1" && req.body == "hello", f"body {req.body}")
    let second = read_request(&r)? or panic("no second request")
    assert(second.method == "GET" && second.proto == "HTTP/1.0" && second.body == "", "a second request on the same stream")
    match read_request(&r)? {
        Some(_) => panic("a third request")
        None    => { }
    }
    var chunked = fixed("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n4\r\nWiki\r\n6;ext=1\r\npedia \r\nE\r\nin \r\n\r\nchunks.\r\n0\r\nTrailer: x\r\n\r\n", 5)
    let resp = read_response(&chunked, false)?
    assert(resp.status == 200 && resp.reason == "OK" && resp.body == "Wikipedia in \r\n\r\nchunks.", f"chunked body {resp.body}")
    var closed = fixed("HTTP/1.0 404 Not Found\r\nX: y\r\n\r\nall the rest", 3)
    let until_close = read_response(&closed, false)?
    assert(until_close.status == 404 && until_close.body == "all the rest", "a body up to the close")
    var head = fixed("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\n", 64)
    assert(read_response(&head, true)?.body == "", "HEAD has no body whatever the length says")
    var short = fixed("HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nabc", 64)
    match read_response(&short, false) {
        Ok(_)  => panic("accepted a short body")
        Err(e) => assert(e.message() == "http: malformed body ended early", e.message())
    }
    var bad = fixed("HTTP/1.1 200 OK\r\nno colon\r\n\r\n", 64)
    match read_response(&bad, false) {
        Ok(_)  => panic("accepted a bad header")
        Err(e) => assert(strings.starts_with(e.message(), "http: malformed header line"), e.message())
    }
    return Ok(())
}

@test fn formats_messages() -> Result[(), Error] {
    var req = request("post", "http://example.com:8080/a b?x=1", "data")?
    req.headers.add("X-Thing", "yes")
    let text = format_request(req)
    assert(text == "POST /a%20b?x=1 HTTP/1.1\r\nHost: example.com:8080\r\nX-Thing: yes\r\nContent-Length: 4\r\n\r\ndata", text)
    let plain = format_request(request("GET", "http://example.com/", "")?)
    assert(plain == "GET / HTTP/1.1\r\nHost: example.com\r\n\r\n", plain)
    let secure = format_request(request("GET", "https://example.com:443/", "")?)
    assert(secure == "GET / HTTP/1.1\r\nHost: example.com\r\n\r\n", secure)
    let odd = format_request(request("GET", "https://example.com:80/", "")?)
    assert(odd == "GET / HTTP/1.1\r\nHost: example.com:80\r\n\r\n", odd)
    var resp = typed(201, "application/json", "{}")
    resp.headers.add("X-Id", "7")
    let out = format_response(resp, false)
    assert(out == "HTTP/1.1 201 Created\r\nContent-Type: application/json\r\nX-Id: 7\r\nContent-Length: 2\r\n\r\n{}", out)
    assert(format_response(response(200, "hi"), true) == "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n", "HEAD leaves the body out")
    assert(format_response(response(204, ""), false) == "HTTP/1.1 204 No Content\r\n\r\n", "204 has no length")
    let red = redirect(303, "/elsewhere")
    assert(red.status == 303 && (red.headers.get("location") or "?") == "/elsewhere" && !red.ok() && response(200, "").ok(), "redirect and ok")
    return Ok(())
}

// A handler for the end-to-end test; hits counts the requests it saw.
struct Echo : Handler {
    hits: chan int
}

fn (e: Echo) handle(req: Request) -> Response {
    e.hits <- 1
    let p = req.path()
    if p == "/" { return response(200, "hello") }
    if p == "/echo" { return typed(200, "text/x-echo", f"{req.method} {req.body} {req.headers.get("content-type") or "-"}") }
    if p == "/hop" { return redirect(302, "/hop2?from=hop") }
    if p == "/hop2" { return redirect(303, "/echo") }
    if p == "/keep" { return redirect(307, "/echo") }
    if p == "/loop" { return redirect(301, "/loop") }
    if p == "/big" { return response(200, strings.repeat("x", 200000)) }
    if p == "/empty" { return response(204, "") }
    return response(404, f"no {p}")
}

@test fn client_and_server_talk() -> Result[(), Error] {
    let hits = chan int(1000)
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let base = "http://" + addr
    spawn serve(l, Echo{ hits: hits.copy() })

    let home = get(base + "/")?
    assert(home.status == 200 && home.body == "hello" && (home.headers.get("content-type") or "?") == "text/plain; charset=utf-8", f"home {home.status} {home.body}")
    let missing = get(base + "/nope")?
    assert(missing.status == 404 && missing.reason == "Not Found" && missing.body == "no /nope", f"missing {missing.status}")
    let posted = post(base + "/echo", "application/json", "{\"a\":1}")?
    assert(posted.body == "POST {\"a\":1} application/json", posted.body)
    let hopped = post(base + "/hop", "text/plain", "body")?
    assert(hopped.body == "GET  -", f"302 then 303 turn a POST into a GET: {hopped.body}")
    let kept = post(base + "/keep", "text/plain", "body")?
    assert(kept.body == "POST body text/plain", f"307 repeats the POST: {kept.body}")
    match get(base + "/loop") {
        Ok(_)  => panic("followed a loop")
        Err(e) => assert(e.message() == "http: too many redirects", e.message())
    }
    let big = get(base + "/big")?
    assert(big.body.len() == 200000, f"big body {big.body.len()}")
    let empty = get(base + "/empty")?
    assert(empty.status == 204 && empty.body == "", "204")
    let head = client().head(base + "/")?
    assert(head.status == 200 && head.body == "" && (head.headers.get("content-length") or "?") == "5", "HEAD")
    match get("https://" + addr + "/") {
        Ok(_)  => panic("spoke https")
        Err(e) => assert(e.message() == "http: unsupported scheme https: the https package fetches it", e.message())
    }

    // Keep-alive: two requests on one connection, then a bad one.
    var raw = net.dial(addr)?
    raw.write("GET / HTTP/1.1\r\nHost: x\r\n\r\nGET /echo HTTP/1.1\r\nHost: x\r\nContent-Length: 2\r\n\r\nhi")?
    var r = io.buffered(raw)
    let first = read_response(&r, false)?
    let second = read_response(&r, false)?
    assert(first.body == "hello" && second.body == "GET hi -", f"keep-alive {first.body} / {second.body}")
    r.source().write("NOT HTTP\r\n\r\n")?
    let bad = read_response(&r, false)?
    assert(bad.status == 400 && (bad.headers.get("connection") or "?") == "close", f"bad request {bad.status}")
    assert(r.read(10)? == "", "the server closed after the bad request")

    var n = 0
    loop {
        select {
            case v := <-hits:
                n += v or 0
            default:
                break
        }
    }
    // Every request above, with the redirect hops and the loop's 11 tries.
    assert(n == 24, f"the handler saw {n} requests")
    return Ok(())
}

fn plain_handler(req: Request) -> Response {
    return response(200, "plain " + req.path())
}

@test fn a_function_serves() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0")?
    let base = "http://" + l.addr()
    spawn serve_fn(l, plain_handler)
    assert(get(base + "/a")?.body == "plain /a", "a named function as the handler")
    let l2 = net.listen("127.0.0.1:0")?
    let base2 = "http://" + l2.addr()
    spawn serve_fn(l2, fn(req) => typed(201, "text/x-closure", strings.to_upper(req.path())))
    let r = get(base2 + "/b")?
    assert(r.status == 201 && r.body == "/B", "a closure without captures as the handler")
    return Ok(())
}

// The slow answer comes two seconds after a deadline of 30 ms, and the
// test holds the client to one second: a busy machine that is late by
// a few hundred milliseconds still shows which of the two happened.
fn slow_or_quick(req: Request) -> Response {
    if req.path() == "/slow" { time.sleep(2 * time.second) }
    return response(200, "done " + req.path())
}

@test fn contexts_end_servers_and_requests() -> Result[(), Error] {
    let ctx = context.with_cancel(context.background())
    let l = net.listen("127.0.0.1:0")?
    let base = "http://" + l.addr()
    spawn serve_ctx(l, fn_handler(slow_or_quick), ctx.copy())
    assert(get(base + "/quick")?.body == "done /quick", "served")
    let short = context.with_timeout(ctx, 30 * time.millisecond)
    let before = time.now()
    match get_ctx(short, base + "/slow") {
        Ok(_)  => panic("the slow request completed")
        Err(e) => assert(is_cancelled(e) && e.message() == "http: cancelled", e.message())
    }
    assert(time.since(before) < time.second, "the client gave up at the deadline")
    assert(get(base + "/again")?.body == "done /again", "the server is still up")
    ctx.cancel()
    time.sleep(20 * time.millisecond)
    match get(base + "/gone") {
        Ok(_)  => panic("served after the context ended")
        Err(_) => { }
    }
    return Ok(())
}

@test fn serves_and_fetches_over_ipv6() -> Result[(), Error] {
    let l = match net.listen("[::1]:0") {
        Ok(l)  => l
        Err(_) => {
            print("skipped: no IPv6 loopback on this machine")
            return Ok(())
        }
    }
    let addr = l.addr()
    assert(strings.starts_with(addr, "[::1]:"), f"bound to {addr}")
    spawn serve_fn(l, fn(req) => response(200, f"{req.path()} for {req.headers.get("host") or "nobody"}"))
    let r = get("http://" + addr + "/six")?
    assert(r.status == 200 && r.body == f"/six for {addr}", r.body)
    return Ok(())
}

@test fn an_ipv6_host_is_written_in_brackets() -> Result[(), Error] {
    let text = format_request(request("GET", "http://[2001:db8::7]:8080/x", "")?)
    assert(text == "GET /x HTTP/1.1\r\nHost: [2001:db8::7]:8080\r\n\r\n", text)
    let plain = format_request(request("GET", "http://[::1]/", "")?)
    assert(plain == "GET / HTTP/1.1\r\nHost: [::1]\r\n\r\n", plain)
    match request("GET", "http://::1:8080/", "") {
        Ok(_)  => panic("took a bare IPv6 address")
        Err(e) => assert(e.message() == "http: url: bad host ::1", e.message())
    }
    return Ok(())
}

// ---------------------------------------------------------------------------
// Limits, timeouts, and messages that can be read two ways

// A handler that reports what the server made of a request, and counts
// the requests that reached it.
struct Probe : Handler {
    hits: chan int
}

fn (p: Probe) handle(req: Request) -> Response {
    p.hits <- 1
    let path = req.path()
    if path == "/redirect" { return redirect(302, req.query("to") or "/") }
    if path == "/reflect" {
        // What a careless handler does with what it is sent.
        var r = response(200, "reflected")
        r.headers.set("X-Echo", req.query("v") or "")
        return r
    }
    if path == "/chunky" {
        var r = response(200, "abc")
        r.headers.set("Transfer-Encoding", "chunked")
        return r
    }
    if path == "/big" { return response(200, strings.repeat("0123456789abcdef", 1048576)) }
    return response(200, f"{req.method} {path} [{req.body}] fields={req.headers.len()} host={req.headers.get("host") or "-"} auth={req.headers.get("authorization") or "-"} cookie={req.headers.get("cookie") or "-"} x={req.headers.get("x") or "-"}")
}

// How many requests the handler has seen since the last call.
fn drain(hits: chan int) -> int {
    var n = 0
    loop {
        select {
            case v := <-hits:
                n += v or 0
            default:
                break
        }
    }
    return n
}

// A server with the given settings on a free port: its address and its
// handler's counter.
fn probe_server(cfg: Server) -> Result[(string, chan int), Error] {
    let hits = chan int(1000)
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    spawn cfg.serve(l, Probe{ hits: hits.copy() })
    return Ok((addr, hits))
}

// Sends text to addr as it is and reads one response: the status and
// the body, with a note when the server did not close afterwards. A
// test that would wait for ever gives up after five seconds.
fn raw(addr: string, text: string) -> string {
    var c = net.dial(addr) or return "dial failed"
    c.set_stop(time.after(5 * time.second))
    c.write(text) or return "write failed"
    var r = io.buffered(c)
    let resp = match read_response(&r, false) {
        Ok(resp) => resp
        Err(e)   => return e.message()
    }
    var note = ""
    if resp.status >= 400 {
        if (resp.headers.get("connection") or "") != "close" || (r.read(16) or "?") != "" { note = " (left open)" }
    }
    return f"{resp.status} {strings.trim_space(resp.body)}{note}"
}

fn small() -> Server {
    var cfg = server()
    cfg.limits = Limits{ max_line: 64, max_headers: 5, max_body: 32 }
    return cfg
}

@test fn the_server_bounds_what_it_reads() -> Result[(), Error] {
    let (addr, hits) = probe_server(small())?
    let get = "GET / HTTP/1.1\r\nHost: h\r\n"
    // A header line, to the byte.
    assert(raw(addr, get + "X: " + strings.repeat("a", 61) + "\r\n\r\n") == "200 GET / [] fields=2 host=h auth=- cookie=- x=" + strings.repeat("a", 61), "a header line of 64 bytes")
    assert(raw(addr, get + "X: " + strings.repeat("a", 62) + "\r\n\r\n") == "431 request header fields too large", raw(addr, get + "X: " + strings.repeat("a", 62) + "\r\n\r\n"))
    assert(raw(addr, get + "X: " + strings.repeat("a", 30000) + "\r\n\r\n") == "431 request header fields too large", "thirty thousand bytes of one")
    assert(raw(addr, get + "X: " + strings.repeat("a", 30000)) == "431 request header fields too large", "refused before its end is seen")
    // The number of fields.
    assert(raw(addr, get + strings.repeat("A: b\r\n", 4) + "\r\n") == "200 GET / [] fields=5 host=h auth=- cookie=- x=-", "five fields")
    assert(raw(addr, get + strings.repeat("A: b\r\n", 5) + "\r\n") == "431 request header fields too large", "six fields")
    assert(raw(addr, get + strings.repeat("A: b\r\n", 5000) + "\r\n") == "431 request header fields too large", "five thousand fields")
    // The request line.
    assert(raw(addr, "GET /" + strings.repeat("p", 50) + " HTTP/1.1\r\nHost: h\r\n\r\n") == "200 GET /" + strings.repeat("p", 50) + " [] fields=1 host=h auth=- cookie=- x=-", "a request line of 64 bytes")
    assert(raw(addr, "GET /" + strings.repeat("p", 51) + " HTTP/1.1\r\nHost: h\r\n\r\n") == "414 uri too long", "one of 65")
    assert(raw(addr, "GET /" + strings.repeat("p", 20000)) == "414 uri too long", "one without an end")
    // The body, announced or in chunks; the announced one is refused
    // on its headers alone.
    let post = "POST /b HTTP/1.1\r\nHost: h\r\n"
    assert(raw(addr, post + "Content-Length: 32\r\n\r\n" + strings.repeat("b", 32)) == "200 POST /b [" + strings.repeat("b", 32) + "] fields=2 host=h auth=- cookie=- x=-", "a body of 32 bytes")
    assert(raw(addr, post + "Content-Length: 33\r\n\r\n") == "413 payload too large", "one of 33, not even sent")
    assert(raw(addr, post + "Content-Length: 999999999999999999\r\n\r\n") == "413 payload too large", "an exabyte")
    assert(raw(addr, post + "Transfer-Encoding: chunked\r\n\r\n10\r\n0123456789abcdef\r\n10\r\n0123456789abcdef\r\n0\r\n\r\n") == "200 POST /b [0123456789abcdef0123456789abcdef] fields=2 host=h auth=- cookie=- x=-", "32 bytes in two chunks")
    assert(raw(addr, post + "Transfer-Encoding: chunked\r\n\r\n10\r\n0123456789abcdef\r\n10\r\n0123456789abcdef\r\n1\r\n") == "413 payload too large", "a third chunk")
    assert(raw(addr, post + "Transfer-Encoding: chunked\r\n\r\n21\r\n") == "413 payload too large", "one chunk of 33")
    assert(raw(addr, post + "Transfer-Encoding: chunked\r\n\r\nfffffffffffffff\r\n") == "413 payload too large", "one chunk of an exabyte")
    assert(raw(addr, post + "Transfer-Encoding: chunked\r\n\r\n1\r\nz\r\n0\r\n" + strings.repeat("T: t\r\n", 6) + "\r\n") == "431 request header fields too large", "six trailer fields")
    assert(raw(addr, post + "Transfer-Encoding: chunked\r\n\r\n1;" + strings.repeat("e", 100) + "\r\nz\r\n0\r\n\r\n") == "431 request header fields too large", "a chunk extension longer than a line")
    // Only the requests that fit reached the handler.
    assert(drain(hits) == 5, "the handler saw the five good requests")
    return Ok(())
}

// Sends a request whose header line never ends, a megabyte of it in
// pieces, to a server that refuses it on the first few bytes, and says
// what came of it: every piece must be taken, the refusal must arrive,
// and then the end, not a reset.
fn keeps_talking(addr: string) -> string {
    var c = net.dial(addr) or return "dial failed"
    c.set_stop(time.after(10 * time.second))
    c.write("GET / HTTP/1.1\r\nHost: h\r\nX: ") or return "the head was not taken"
    let piece = strings.repeat("a", 16384)
    for i in 0..64 {
        match c.write(piece) {
            Ok(_)  => { }
            Err(e) => return f"piece {i}: {e.message()}"
        }
    }
    var r = io.buffered(c)
    let resp = match read_response(&r, false) {
        Ok(resp) => resp
        Err(e)   => return e.message()
    }
    return match r.read(16) {
        Ok(rest) => if rest == "" { f"{resp.status}" } else { f"{resp.status}, then more" }
        Err(e)   => f"{resp.status}, then {e.message()}"
    }
}

// A server that closed right after its refusal would leave bytes
// unread, and the system would reset the connection: the client's next
// write would fail, and where a reset empties what has arrived, the
// refusal would be lost. The race is short, so it is run many times.
@test fn a_refusal_reaches_a_client_that_is_still_sending() -> Result[(), Error] {
    let (addr, hits) = probe_server(small())?
    for round in 0..200 {
        let got = keeps_talking(addr)
        assert(got == "431", f"round {round}: {got}")
    }
    assert(drain(hits) == 0, "the handler saw none of them")
    return Ok(())
}

@test fn a_request_that_reads_two_ways_is_refused() -> Result[(), Error] {
    let (addr, hits) = probe_server(server())?
    let post = "POST /p HTTP/1.1\r\nHost: h\r\n"
    let bad = "400 bad request"
    // Which header says where the body ends: a second request hides
    // behind whichever one a proxy does not read.
    assert(raw(addr, post + "Content-Length: 4\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\nGET /hidden HTTP/1.1\r\nHost: h\r\n\r\n") == bad, "Content-Length and Transfer-Encoding")
    assert(raw(addr, post + "Transfer-Encoding: chunked\r\nContent-Length: 4\r\n\r\n0\r\n\r\n") == bad, "in the other order")
    assert(raw(addr, post + "Content-Length: 2\r\nContent-Length: 3\r\n\r\nabc") == bad, "two lengths")
    assert(raw(addr, post + "Content-Length: 2\r\nContent-Length: 2\r\n\r\nab") == bad, "the same length twice")
    for cl in ["+2", "-2", "2,2", "2 2", "0x2", "2.0", "", "two", "99999999999999999999999"] {
        assert(raw(addr, post + "Content-Length: " + cl + "\r\n\r\nab") == bad, f"Content-Length [{cl}]: " + raw(addr, post + "Content-Length: " + cl + "\r\n\r\nab"))
    }
    // The transfer encoding is chunked, alone, or it is not understood.
    for te in ["gzip, chunked", "chunked, chunked", "identity", "xchunked", "chunked;q=1", ""] {
        assert(raw(addr, post + "Transfer-Encoding: " + te + "\r\n\r\n0\r\n\r\n") == "501 not implemented", f"Transfer-Encoding [{te}]: " + raw(addr, post + "Transfer-Encoding: " + te + "\r\n\r\n0\r\n\r\n"))
    }
    assert(raw(addr, post + "Transfer-Encoding: chunked\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n") == "501 not implemented", "chunked twice")
    assert(raw(addr, "POST /p HTTP/1.0\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n") == bad, "chunks from an HTTP/1.0 client")
    // A chunk size is hex digits.
    for size_line in ["+2", "-2", "0x2", "2_0", " 2", "2h", "", "g", "ffffffffffffffffffffff"] {
        assert(raw(addr, post + "Transfer-Encoding: chunked\r\n\r\n" + size_line + "\r\nab\r\n0\r\n\r\n") == bad, f"chunk size [{size_line}]: " + raw(addr, post + "Transfer-Encoding: chunked\r\n\r\n" + size_line + "\r\nab\r\n0\r\n\r\n"))
    }
    assert(raw(addr, post + "Transfer-Encoding: chunked\r\n\r\n2\r\nabX\r\n0\r\n\r\n") == bad, "a chunk longer than its size")
    assert(raw(addr, post + "Transfer-Encoding: chunked\r\n\r\n2\r\nab0\r\n\r\n") == bad, "a chunk without its CRLF")
    assert(raw(addr, post + "Transfer-Encoding: chunked\r\n\r\n2\r\nab\r\n0\r\nbad trailer\r\n\r\n") == bad, "a trailer that is no header")
    // Where a line ends, and where a name does.
    let get = "GET /g HTTP/1.1\r\nHost: h\r\n"
    assert(raw(addr, "GET /g HTTP/1.1\nHost: h\n\n") == bad, "bare line feeds")
    assert(raw(addr, get + "X: 1\nY: 2\r\n\r\n") == bad, "one bare line feed among the headers")
    assert(raw(addr, get + "X: 1\rY: 2\r\n\r\n") == bad, "a lone carriage return")
    assert(raw(addr, get + "X: 1\r\n Y: 2\r\n\r\n") == bad, "a folded line")
    assert(raw(addr, get + "X: 1\r\n\tcontinued\r\n\r\n") == bad, "a line folded with a tab")
    assert(raw(addr, get + "X : 1\r\n\r\n") == bad, "a space before the colon")
    assert(raw(addr, get + "X\t: 1\r\n\r\n") == bad, "a tab before the colon")
    assert(raw(addr, get + ": 1\r\n\r\n") == bad, "no name")
    assert(raw(addr, get + "X Y: 1\r\n\r\n") == bad, "a name of two words")
    assert(raw(addr, get + "no colon\r\n\r\n") == bad, "no colon")
    assert(raw(addr, get + "X: a\x00b\r\n\r\n") == bad, "a NUL in a value")
    assert(raw(addr, get + "X: a\x7fb\r\n\r\n") == bad, "a DEL in a value")
    assert(raw(addr, get + "X\xc3\xa9: 1\r\n\r\n") == bad, "a name past ASCII")
    // The request line.
    assert(raw(addr, "GET /g HTTP/1.1 \r\nHost: h\r\n\r\n") == bad, "a space after the version")
    assert(raw(addr, "GET  /g HTTP/1.1\r\nHost: h\r\n\r\n") == bad, "two spaces")
    assert(raw(addr, "GET\t/g\tHTTP/1.1\r\nHost: h\r\n\r\n") == bad, "tabs for spaces")
    assert(raw(addr, "GET /g /h HTTP/1.1\r\nHost: h\r\n\r\n") == bad, "four words")
    assert(raw(addr, "GET /g\r\nHost: h\r\n\r\n") == bad, "no version")
    assert(raw(addr, "GET /g HTTP/2.0\r\nHost: h\r\n\r\n") == bad && raw(addr, "GET /g HTTP/1.15\r\nHost: h\r\n\r\n") == bad && raw(addr, "GET /g http/1.1\r\nHost: h\r\n\r\n") == bad, "other versions")
    assert(raw(addr, "G(E)T /g HTTP/1.1\r\nHost: h\r\n\r\n") == bad, "a method that is no token")
    assert(raw(addr, "GET g HTTP/1.1\r\nHost: h\r\n\r\n") == bad && raw(addr, "GET ftp://h/g HTTP/1.1\r\nHost: h\r\n\r\n") == bad, "a target that is neither a path nor an http URL")
    assert(raw(addr, "\r\n\r\n\r\nGET /g HTTP/1.1\r\nHost: h\r\n\r\n") == bad, "three empty lines first")
    // Which host.
    assert(raw(addr, "GET /g HTTP/1.1\r\n\r\n") == bad, "HTTP/1.1 without a Host")
    assert(raw(addr, get + "Host: other\r\n\r\n") == bad, "two Hosts")
    assert(raw(addr, get + "host: h\r\n\r\n") == bad, "the same Host twice")
    assert(raw(addr, "GET /g HTTP/1.1\r\nHost: a b\r\n\r\n") == bad && raw(addr, "GET /g HTTP/1.1\r\nHost: a/b\r\n\r\n") == bad && raw(addr, "GET /g HTTP/1.1\r\nHost: u@h\r\n\r\n") == bad, "a Host that is not a host")
    assert(drain(hits) == 0, f"none of them reached the handler: {drain(hits)}")

    // And what is unusual but has one reading is served.
    let ok = "200 GET /g [] fields=1 host=h auth=- cookie=- x=-"
    assert(raw(addr, "\r\n\r\nGET /g HTTP/1.1\r\nHost: h\r\n\r\n") == ok, "two empty lines first")
    assert(raw(addr, "GET /g HTTP/1.0\r\n\r\n") == "200 GET /g [] fields=0 host=- auth=- cookie=- x=-", "HTTP/1.0 without a Host")
    assert(raw(addr, "GET http://h/g HTTP/1.1\r\nHost: h\r\n\r\n") == ok, "an absolute target")
    assert(raw(addr, "OPTIONS * HTTP/1.1\r\nHost: h\r\n\r\n") == "200 OPTIONS * [] fields=1 host=h auth=- cookie=- x=-", "the asterisk")
    assert(raw(addr, "GET /g HTTP/1.1\r\nHOST:h\r\nX:\t a\tb \t\r\n\r\n") == "200 GET /g [] fields=2 host=h auth=- cookie=- x=a\tb", "no space after the colon, tabs around and inside a value")
    assert(raw(addr, "GET /g HTTP/1.1\r\nHost: [::1]:8080\r\n\r\n") == "200 GET /g [] fields=1 host=[::1]:8080 auth=- cookie=- x=-", "an IPv6 Host")
    assert(raw(addr, post + "Content-Length: 0\r\n\r\n") == "200 POST /p [] fields=2 host=h auth=- cookie=- x=-", "a length of nothing")
    assert(raw(addr, post + "Content-Length: 0002\r\n\r\nab") == "200 POST /p [ab] fields=2 host=h auth=- cookie=- x=-", "leading zeros")
    assert(raw(addr, post + "transfer-encoding: \tChunked \r\n\r\n2;name=value\r\nab\r\nA\r\n0123456789\r\n000\r\nTrailer: dropped\r\n\r\n") == "200 POST /p [ab0123456789] fields=2 host=h auth=- cookie=- x=-", "chunks with an extension, hex in capitals, and a trailer")
    assert(drain(hits) == 9, "all of these reached the handler")
    return Ok(())
}

@test fn chunked_bodies_are_read_strictly() {
    let head = "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n"
    for (text, want) in [
        ("3\r\nabc\r\n0\r\n\r\n", "abc"),
        ("3\r\nabc\r\n0\r\n", "http: malformed chunked body ended early"),
        ("3\r\nabc\r\n0", "http: malformed chunk size: unexpected end"),
        ("3\r\nabc\r\n", "http: malformed chunked body ended early"),
        ("3\r\nab", "http: malformed body ended early"),
        ("3\r\nabc", "http: malformed chunked body ended early"),
        ("3\r\nabcd\r\n0\r\n\r\n", "http: malformed chunk without its CRLF"),
        ("3\r\nabcde\r\n0\r\n\r\n", "http: malformed chunk without its CRLF"),
        ("3\nabc\n0\n\n", "http: malformed chunk size: line ending without a carriage return"),
        ("0x3\r\nabc\r\n0\r\n\r\n", "http: malformed chunk size 0x3"),
        ("1000000000000000\r\n", "http: malformed chunk size 1000000000000000"),
        ("4000001\r\n", "http: body larger than 67108864 bytes"),
        ("0\r\nA: b\r\nfolded\r\n\r\n", "http: malformed header line folded"),
    ] {
        var r = fixed(head + text, 3)
        let got = match read_response(&r, false) {
            Ok(resp) => resp.body.copy()
            Err(e)   => e.message()
        }
        assert(got == want, f"[{text}] gave [{got}], wanted [{want}]")
    }
}

// A server of one canned reply: it reads a request's head, writes
// reply as it is, and closes. hold, when not zero, is how long it waits
// before the reply.
fn canned(l: own net.Listener, reply: own string, hold: time.Duration) {
    loop {
        let conn = l.accept() or return
        var r = io.buffered(conn)
        loop {
            let (line, found) = r.read_until('\n', 4096) or break
            if !found || line == "\r" { break }
        }
        if hold > time.Duration(0) { time.sleep(hold) }
        discard r.source().write(reply)
    }
}

// What the client makes of a canned reply.
fn fetch_canned(c: Client, reply: string, hold: time.Duration) -> string {
    let l = net.listen("127.0.0.1:0") or return "listen failed"
    let target = "http://" + l.addr() + "/"
    spawn canned(l, reply.copy(), hold)
    return match c.get(target) {
        Ok(resp) => f"{resp.status} {resp.body}"
        Err(e)   => e.message()
    }
}

@test fn the_client_bounds_what_it_reads() {
    var c = client()
    c.limits = Limits{ max_line: 64, max_headers: 5, max_body: 32 }
    let none = time.Duration(0)
    let ok = "HTTP/1.1 200 OK\r\n"
    assert(fetch_canned(c, ok + "Content-Length: 32\r\n\r\n" + strings.repeat("b", 32), none) == "200 " + strings.repeat("b", 32), "a body at the limit")
    assert(fetch_canned(c, ok + "Content-Length: 33\r\n\r\n" + strings.repeat("b", 33), none) == "http: body larger than 32 bytes", "one byte more")
    assert(fetch_canned(c, ok + "Content-Length: 99999999999\r\n\r\n", none) == "http: body larger than 32 bytes", "a body only announced")
    assert(fetch_canned(c, ok + "Transfer-Encoding: chunked\r\n\r\n20\r\n" + strings.repeat("c", 32) + "\r\n1\r\nc\r\n0\r\n\r\n", none) == "http: body larger than 32 bytes", "chunks that add up to more")
    assert(fetch_canned(c, ok + "\r\n" + strings.repeat("d", 100000), none) == "http: body larger than 32 bytes", "a body that runs to the close")
    assert(fetch_canned(c, ok + "\r\n" + strings.repeat("d", 32), none) == "200 " + strings.repeat("d", 32), "one that stops in time")
    assert(fetch_canned(c, ok + "X: " + strings.repeat("x", 100000) + "\r\n\r\n", none) == "http: header line longer than 64 bytes", "a header line without end")
    assert(fetch_canned(c, ok + strings.repeat("A: b\r\n", 100000) + "\r\n", none) == "http: more than 5 header fields", "header fields without end")
    assert(fetch_canned(c, "HTTP/1.1 200 " + strings.repeat("O", 100000) + "\r\n\r\n", none) == "http: status line longer than 64 bytes", "a status line without end")
    // And what reads two ways is refused from a server too.
    assert(fetch_canned(c, ok + "Content-Length: 3\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n", none) == "http: malformed message with both Content-Length and Transfer-Encoding", "both")
    assert(fetch_canned(c, ok + "Content-Length: 1\r\nContent-Length: 2\r\n\r\nab", none) == "http: malformed message with more than one Content-Length", "two lengths")
    assert(fetch_canned(c, ok + "Content-Length: -1\r\n\r\n", none) == "http: malformed content length -1", "a negative length")
    assert(fetch_canned(c, "HTTP/1.1 200 OK\nContent-Length: 0\n\n", none) == "http: malformed status line: line ending without a carriage return", "bare line feeds")
    assert(fetch_canned(c, ok + "X : y\r\n\r\n", none) == "http: malformed header line X : y", "a space before the colon")
    assert(fetch_canned(c, "HTTP/3 200 OK\r\n\r\n", none) == "http: malformed status line HTTP/3 200 OK" && fetch_canned(c, "HTTP/1.1 20 OK\r\n\r\n", none) == "http: malformed status line HTTP/1.1 20 OK", "status lines")
    assert(fetch_canned(c, "", none) == "http: malformed response: no status line", "nothing at all")
}

@test fn the_client_gives_up_after_its_timeout() -> Result[(), Error] {
    var c = client()
    assert(c.timeout == 30 * time.second, "thirty seconds unless told otherwise")
    c.timeout = 100 * time.millisecond
    // A server that accepts and says nothing for two seconds.
    let l = net.listen("127.0.0.1:0")?
    let target = "http://" + l.addr() + "/"
    spawn canned(l, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n", 2 * time.second)
    let before = time.now()
    match c.get(target) {
        Ok(_)  => panic("a response that had not been sent")
        Err(e) => assert(is_timeout(e) && !is_cancelled(e) && e.message() == "http: timeout", e.message())
    }
    let took = time.since(before)
    assert(took >= 100 * time.millisecond && took < time.second, f"gave up after {took.millis()} ms")
    // One that sends half a response and stops.
    let half = fetch_canned(c, "HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nhalf", time.Duration(0))
    assert(half == "http: malformed body ended early", half)
    let l2 = net.listen("127.0.0.1:0")?
    let stalled = "http://" + l2.addr() + "/"
    spawn stall(l2)
    match c.get(stalled) {
        Ok(_)  => panic("a response that was never finished")
        Err(e) => assert(is_timeout(e), e.message())
    }
    // The caller's own context still ends a call first, as Cancelled.
    c.timeout = 5 * time.second
    let ctx = context.with_timeout(context.background(), 50 * time.millisecond)
    match c.get_ctx(ctx, stalled) {
        Ok(_)  => panic("a response that was never finished")
        Err(e) => assert(is_cancelled(e) && !is_timeout(e), e.message())
    }
    // And a quick answer is not disturbed by a timeout that is set.
    c.timeout = 2 * time.second
    assert(fetch_canned(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nhi", time.Duration(0)) == "200 hi", "in time")
    c.timeout = time.Duration(0)
    assert(fetch_canned(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nhi", 50 * time.millisecond) == "200 hi", "no timeout at all")
    return Ok(())
}

// A server that sends the start of a response and then holds the
// connection without a word.
fn stall(l: own net.Listener) {
    var held = List[net.Conn]()
    loop {
        let conn = l.accept() or return
        discard conn.write("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nsome of it")
        held.push(conn)
    }
}

// What comes back on a connection after text was sent, to its end or
// for at most wait; "" when the server closed without a word.
fn answer(addr: string, text: string, wait: time.Duration) -> string {
    var c = net.dial(addr) or return "dial failed"
    c.set_stop(time.after(wait))
    if text.len() > 0 { c.write(text) or return "write failed" }
    var sb = strbuf()
    loop {
        match c.read(4096) {
            Ok(chunk) => {
                if chunk.len() == 0 { return sb.into_string() }
                sb.push(chunk)
            }
            Err(_)    => return sb.into_string() + " (still open)"
        }
    }
}

@test fn the_server_does_not_wait_for_ever() -> Result[(), Error] {
    var cfg = server()
    assert(cfg.header_timeout == 10 * time.second && cfg.body_timeout == 60 * time.second && cfg.write_timeout == 60 * time.second, "the defaults")
    cfg.header_timeout = 150 * time.millisecond
    cfg.body_timeout = 150 * time.millisecond
    cfg.write_timeout = 150 * time.millisecond
    let (addr, hits) = probe_server(cfg)?
    let late = "HTTP/1.1 408 Request Timeout\r\nConnection: close\r\nContent-Length: 16\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nrequest timeout\n"
    let wait = 3 * time.second
    // The slow loris: a request that never ends, in each of its parts.
    let before = time.now()
    assert(answer(addr, "GET / HT", wait) == late, "half a request line")
    let took = time.since(before)
    assert(took >= 150 * time.millisecond && took < 2 * time.second, f"closed after {took.millis()} ms")
    assert(answer(addr, "GET / HTTP/1.1\r\nHost: h\r\nX-Slow: ", wait) == late, "half a header")
    assert(answer(addr, "GET / HTTP/1.1\r\nHost: h\r\n", wait) == late, "headers without their end")
    assert(answer(addr, "", wait) == late, "a connection that says nothing")
    assert(answer(addr, "POST / HTTP/1.1\r\nHost: h\r\nContent-Length: 10\r\n\r\nhalf", wait) == late, "half a body")
    assert(answer(addr, "POST / HTTP/1.1\r\nHost: h\r\nTransfer-Encoding: chunked\r\n\r\n4\r\nhalf\r\n", wait) == late, "chunks without the last")
    assert(drain(hits) == 0, "none of them reached the handler")
    // One byte at a time is still too slow when the head takes too long.
    var drip = net.dial(addr)?
    drip.set_stop(time.after(wait))
    let request = "GET /drip HTTP/1.1\r\nHost: h\r\nX-A: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\r\n\r\n"
    var sent: size = 0
    while sent < request.len() {
        match drip.write(request[sent..sent + 1]) {
            Ok(_)  => { }
            Err(_) => break
        }
        sent += 1
        time.sleep(10 * time.millisecond)
    }
    assert(sent < request.len() || (drip.read(4096) or "") == late, "a request dripped over 800 ms does not get 150 ms a byte")
    assert(drain(hits) == 0, "nor did that one")
    // A request in time is served, and the connection kept: two with a
    // pause between them that is shorter than the timeout.
    var c = net.dial(addr)?
    c.set_stop(time.after(wait))
    c.write("GET /one HTTP/1.1\r\nHost: h\r\n\r\n")?
    var r = io.buffered(c)
    assert(strings.starts_with(read_response(&r, false)?.body, "GET /one "), "the first request")
    time.sleep(50 * time.millisecond)
    r.source().write("POST /two HTTP/1.1\r\nHost: h\r\nContent-Length: 2\r\n\r\nok")?
    assert(strings.starts_with(read_response(&r, false)?.body, "POST /two [ok]"), "the second, on the same connection")
    // Left idle, it is closed in its turn.
    assert(read_response(&r, false)?.status == 408 && r.read(16)? == "", "an idle connection is not kept for ever")
    // A peer that asks for 16 MiB and does not read them.
    var lazy = net.dial(addr)?
    lazy.set_stop(time.after(wait))
    lazy.write("GET /big HTTP/1.1\r\nHost: h\r\n\r\n")?
    time.sleep(600 * time.millisecond)
    var got: size = 0
    loop {
        let chunk = lazy.read(65536) or panic("the server kept the connection of a peer that would not read")
        if chunk.len() == 0 { break }
        got += chunk.len()
    }
    assert(got > 0 && got < 16777216, f"the response was cut off after {got} bytes")
    assert(drain(hits) == 3, "three requests were served")
    return Ok(())
}

// serve_ctx on a task, with how it ended.
fn serve_to_the_end(cfg: own Server, l: own net.Listener, ctx: own context.Context, done: own chan bool) {
    done <- match cfg.serve_ctx(l, fn_handler(plain_handler), ctx) {
        Ok(_)  => true
        Err(_) => false
    }
}

@test fn a_server_without_timeouts_still_stops_with_its_context() -> Result[(), Error] {
    var cfg = server()
    cfg.header_timeout = time.Duration(0)
    cfg.body_timeout = time.Duration(0)
    cfg.write_timeout = time.Duration(0)
    let ctx = context.with_cancel(context.background())
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let done = chan bool(1)
    spawn serve_to_the_end(cfg, l, ctx.copy(), done.copy())
    assert(get("http://" + addr + "/x")?.body == "plain /x", "served")
    // An idle connection, and one in the middle of a request.
    var idle = net.dial(addr)?
    var half = net.dial(addr)?
    half.write("GET / HTTP/1.1\r\nHo")?
    time.sleep(300 * time.millisecond)
    idle.set_stop(time.after(50 * time.millisecond))
    match idle.read(16) {
        Ok(s)  => panic(f"without a timeout an idle connection is kept, but the server sent [{s}]")
        Err(_) => { }
    }
    ctx.cancel()
    assert(<-done or false, "serve_ctx returned Ok")
    idle.set_stop(time.after(2 * time.second))
    half.set_stop(time.after(2 * time.second))
    assert(idle.read(16)? == "" && half.read(16)? == "", "and both connections were closed, without a word")
    return Ok(())
}

@test fn a_redirect_to_another_origin_loses_the_credentials() -> Result[(), Error] {
    let (here, _) = probe_server(server())?
    let (there, _) = probe_server(server())?
    let tail = " auth=Bearer secret cookie=session=1 x=kept"
    var same = request("GET", "http://" + here + "/redirect?to=/landed", "")?
    same.headers.set("Authorization", "Bearer secret")
    same.headers.set("Cookie", "session=1")
    same.headers.set("X", "kept")
    let stayed = client().send(same)?
    assert(strings.starts_with(stayed.body, "GET /landed []") && strings.ends_with(stayed.body, tail), f"the same origin keeps them: {stayed.body}")
    // Another port is another origin.
    var cross = request("GET", "http://" + here + "/redirect?to=http://" + there + "/landed", "")?
    cross.headers.set("Authorization", "Bearer secret")
    cross.headers.set("Proxy-Authorization", "Basic cHJveHk=")
    cross.headers.set("Cookie", "session=1")
    cross.headers.set("X", "kept")
    let left = client().send(cross)?
    assert(left.body == f"GET /landed [] fields=4 host={there} auth=- cookie=- x=kept", f"another origin does not get them: {left.body}")
    // Nor a Host the caller chose for the first one.
    var hosted = request("GET", "http://" + here + "/redirect?to=http://" + there + "/landed", "")?
    hosted.headers.set("Host", "first.example")
    assert(client().send(hosted)?.body == f"GET /landed [] fields=3 host={there} auth=- cookie=- x=-", "the Host header follows the redirect")
    // Back and forth: what was dropped stays dropped.
    var twice = request("POST", "http://" + here + "/redirect?to=http://" + there + "/redirect%3Fto=http://" + here + "/back", "payload")?
    twice.headers.set("Cookie", "session=1")
    let back = client().send(twice)?
    assert(strings.starts_with(back.body, "GET /back []") && strings.contains(back.body, " cookie=- "), f"two hops: {back.body}")
    assert(same_origin(url.parse("http://Example.com/a")?, url.parse("http://example.com:80/b")?), "the default port is the port")
    assert(!same_origin(url.parse("http://example.com/")?, url.parse("https://example.com/")?) && !same_origin(url.parse("http://example.com/")?, url.parse("http://example.com.evil.test/")?), "a scheme or a host apart")
    var c = client()
    c.max_redirects = 0
    match c.get("http://" + here + "/redirect?to=/landed") {
        Ok(_)  => panic("followed a redirect with max_redirects at 0")
        Err(e) => assert(e.message() == "http: too many redirects", e.message())
    }
    return Ok(())
}

// A Writer that keeps what it is given.
struct Sink {
    text: string
}

fn (s: inout Sink) write(data: string) -> Result[(), io.Error] {
    s.text = s.text + data
    return Ok(())
}

@test fn nothing_sent_can_be_read_as_two_messages() -> Result[(), Error] {
    let (addr, hits) = probe_server(server())?
    let base = "http://" + addr
    // A value with a line in it would be a header of the caller's
    // choosing, or a second request.
    for (name, value) in [
        ("X", "1\r\nX-Injected: yes"),
        ("X", "1\nGET /second HTTP/1.1"),
        ("X", "a\rb"),
        ("X", "a\x00b"),
        ("X Y", "1"),
        ("X:", "1"),
        ("", "1"),
        ("X\r\nY", "1"),
    ] {
        var req = request("GET", base + "/", "")?
        req.headers.add(name, value)
        match client().send(req) {
            Ok(r)  => panic(f"sent header [{name}]: {r.body}")
            Err(e) => assert(strings.starts_with(e.message(), "http: malformed "), e.message())
        }
    }
    for method in ["GET / HTTP/1.1\r\nX-Injected: yes\r\n\r\nGET", "GE T", "", "GET\t"] {
        match client().send(Request{ method: method.copy(), url: url.parse(base + "/")?, proto: "HTTP/1.1", headers: headers(), body: "" }) {
            Ok(r)  => panic(f"sent method [{method}]: {r.body}")
            Err(e) => assert(strings.starts_with(e.message(), "http: malformed method"), e.message())
        }
    }
    var lying = request("POST", base + "/", "four")?
    lying.headers.set("Content-Length", "2")
    match client().send(lying) {
        Ok(r)  => panic(f"sent a length that is not the body's: {r.body}")
        Err(e) => assert(e.message() == "http: malformed Content-Length that is not the length of the body", e.message())
    }
    var chunky = request("POST", base + "/", "four")?
    chunky.headers.set("Transfer-Encoding", "chunked")
    match client().send(chunky) {
        Ok(r)  => panic(f"sent a transfer encoding: {r.body}")
        Err(e) => assert(e.message() == "http: unsupported Transfer-Encoding on a request to send", e.message())
    }
    var hosted = request("GET", base + "/", "")?
    hosted.headers.set("Host", "a\r\nX: b")
    match client().send(hosted) {
        Ok(r)  => panic(f"sent a Host of two lines: {r.body}")
        Err(e) => assert(strings.starts_with(e.message(), "http: malformed "), e.message())
    }
    match get("http://exa\r\nmple.com/") {
        Ok(_)  => panic("a host of two lines")
        Err(e) => assert(strings.starts_with(e.message(), "http: url: bad host"), e.message())
    }
    assert(drain(hits) == 0, "none of it reached the server")
    // A target with a line in it goes out as one word.
    let odd = get(base + "/a path?q=1 HTTP/1.1\r\nX: injected\r\n\r\nGET /second")?
    assert(odd.body == f"GET /a path [] fields=3 host={addr} auth=- cookie=- x=-", odd.body)
    var honest = request("POST", base + "/", "four")?
    honest.headers.set("Content-Length", "4")
    honest.headers.set("X", "tabs\tare fine, and so is caf\xc3\xa9")
    assert(client().send(honest)?.body == f"POST / [four] fields=5 host={addr} auth=- cookie=- x=tabs\tare fine, and so is caf\xc3\xa9", "what is fit to send is sent")
    assert(drain(hits) == 2, "one request each")
    // The writers refuse what the checks refuse.
    var sink = Sink{ text: "" }
    var bad = response(200, "x")
    bad.headers.set("Location", "/a\r\nSet-Cookie: stolen=1")
    match write_response(&sink, bad, false) {
        Ok(_)  => panic("wrote a response of two header lines for one")
        Err(e) => assert(e.message() == "http: malformed value of header Location: control character", e.message())
    }
    assert(sink.text == "", "and nothing of it was written")
    write_response(&sink, response(204, ""), false)?
    assert(sink.text == "HTTP/1.1 204 No Content\r\n\r\n", sink.text)
    for (status, why) in [(99, "OK"), (1000, "OK"), (200, "OK\r\nX: y")] {
        match check_response(Response{ status: status, reason: why.copy(), headers: headers(), body: "", taker: None }) {
            Ok(_)  => panic(f"passed status {status} {why}")
            Err(_) => { }
        }
    }
    return Ok(())
}

@test fn a_handler_cannot_split_a_response() -> Result[(), Error] {
    let (addr, hits) = probe_server(server())?
    // The handler copies a query value into a header; the value holds
    // a line break and a second response.
    let split = "/reflect?v=x%0D%0AContent-Length:%200%0D%0A%0D%0AHTTP/1.1%20200%20OK%0D%0AContent-Length:%205%0D%0A%0D%0Aowned"
    let text = answer(addr, "GET " + split + " HTTP/1.1\r\nHost: h\r\n\r\n", 3 * time.second)
    assert(text == "HTTP/1.1 500 Internal Server Error\r\nConnection: close\r\nContent-Length: 22\r\nContent-Type: text/plain; charset=utf-8\r\n\r\ninternal server error\n", text)
    assert(raw(addr, "GET /reflect?v=fine HTTP/1.1\r\nHost: h\r\n\r\n") == "200 reflected", "a value that is one is passed on")
    assert(raw(addr, "GET /chunky HTTP/1.1\r\nHost: h\r\n\r\n") == "500 internal server error", "nor announce an encoding the server does not write")
    assert(drain(hits) == 3, "the handler ran each time")
    return Ok(())
}

@test fn reads_under_limits_of_the_callers() -> Result[(), Error] {
    let lim = Limits{ max_line: 20, max_headers: 2, max_body: 4 }
    var fits = fixed("PUT /x HTTP/1.1\r\nHost: h\r\nContent-Length: 4\r\n\r\nbody", 5)
    let req = read_request_with(&fits, lim)? or panic("no request")
    assert(req.method == "PUT" && req.body == "body" && req.headers.len() == 2, "a request at every limit")
    for (text, want) in [
        ("PUT /x HTTP/1.1\r\nHost: h\r\nContent-Length: 5\r\n\r\nbody!", "http: body larger than 4 bytes"),
        ("PUT /x HTTP/1.1\r\nHost: h\r\nA: b\r\nC: d\r\n\r\n", "http: more than 2 header fields"),
        ("PUT /x HTTP/1.1\r\nHost: h\r\nX-Long: 0123456789abc\r\n\r\n", "http: header line longer than 20 bytes"),
        ("PUT /xxxxxxxxxxxxxxxxxxxx HTTP/1.1\r\nHost: h\r\n\r\n", "http: request line longer than 20 bytes"),
        ("PUT /x HTTP/1.1\r\nHost: h\r\n", "http: malformed headers: unexpected end"),
        ("PUT /x HTTP/1.1\r\nHost: h", "http: malformed header line: unexpected end"),
        ("PUT /x HT", "http: malformed request line: unexpected end"),
    ] {
        var r = fixed(text, 7)
        match read_request_with(&r, lim) {
            Ok(_)  => panic(f"accepted [{text}]")
            Err(e) => assert(e.message() == want, f"[{text}] gave [{e.message()}], wanted [{want}]")
        }
    }
    var empty = fixed("", 7)
    match read_request_with(&empty, lim)? {
        Some(_) => panic("a request out of nothing")
        None    => { }
    }
    var resp = fixed("HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nbody!", 7)
    match read_response_with(&resp, false, lim) {
        Ok(_)  => panic("accepted a body over the limit")
        Err(e) => assert(e.message() == "http: body larger than 4 bytes", e.message())
    }
    assert(limits().max_line == 8192 && limits().max_headers == 100 && limits().max_body == 1048576, "the server's defaults")
    assert(client().limits.max_line == 8192 && client().limits.max_headers == 100 && client().limits.max_body == 67108864, "the client's")
    return Ok(())
}

// A stream that is not a socket: what it is asked is kept, and it
// answers from a script.
struct Scripted {
    answer: string
    pos: size
    asked: string
}

fn (s: inout Scripted) read(max: size) -> Result[string, io.Error] {
    if s.pos >= s.answer.len() { return Ok("") }
    var n = s.answer.len() - s.pos
    if n > max { n = max }
    let out = s.answer[s.pos..s.pos + n].copy()
    s.pos += n
    return Ok(out)
}

fn (s: inout Scripted) write(data: string) -> Result[(), io.Error] {
    s.asked = s.asked + data
    return Ok(())
}

struct Upper { }

fn (u: Upper) handle(req: Request) -> Response {
    return response(200, strings.to_upper(req.body))
}

@test fn exchanges_and_serves_over_any_stream() -> Result[(), Error] {
    let c = client()
    let script = Scripted{ answer: "HTTP/1.1 302 Found\r\nLocation: https://example.com/next\r\nContent-Length: 0\r\n\r\n", pos: 0, asked: "" }
    var req = request("POST", "http://example.com/start", "data")?
    req.headers.set("Authorization", "Bearer secret")
    let (outcome, used) = c.exchange_on(script, c.outgoing(req)?)
    let resp = outcome?
    assert(resp.status == 302, f"status {resp.status}")
    assert(used.asked == "POST /start HTTP/1.1\r\nHost: example.com\r\nAuthorization: Bearer secret\r\nUser-Agent: aljuna-http/0.1\r\nConnection: close\r\nContent-Length: 4\r\n\r\ndata", used.asked)
    // The same host under another scheme is another origin.
    let next = redirected(req, resp)? or panic("a 302 with a Location is a redirect")
    assert(next.method == "GET" && next.body == "" && next.url.scheme == "https" && next.url.host == "example.com" && next.url.path == "/next", "a 302 turns the POST into a GET at the new place, scheme and all")
    assert(!next.headers.contains("Authorization"), "http to https is another origin: the credentials stay behind")
    var here = response(307, "")
    here.headers.set("Location", "/elsewhere")
    let kept = redirected(req, here)? or panic("a 307 is a redirect")
    assert(kept.method == "POST" && kept.body == "data" && (kept.headers.get("Authorization") or "") == "Bearer secret", "the same origin keeps the request whole")
    match redirected(req, response(200, "done"))? { Some(_) => panic("a 200 is not a redirect"), None => { } }
    match redirected(req, response(302, ""))? { Some(_) => panic("no Location, no redirect"), None => { } }
    // What cannot be sent is refused before any stream is needed.
    var split = request("GET", "http://example.com/", "")?
    split.headers.add("X-A", "1\r\nX-B: 2")
    match c.outgoing(split) { Ok(_) => panic("a header with a line break went out"), Err(e) => assert(strings.starts_with(e.message(), "http: malformed"), e.message()) }
    // The client's limits hold over any stream.
    var small = client()
    small.limits.max_body = 4
    let big = Scripted{ answer: "HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nhello", pos: 0, asked: "" }
    let (too_big, _) = small.exchange_on(big, small.outgoing(request("GET", "http://example.com/", "")?)?)
    match too_big { Ok(_) => panic("a body past the limit"), Err(e) => assert(e.message() == "http: body larger than 4 bytes", e.message()) }

    // A server's loop over a stream, with the server's limits.
    let srv = server()
    let keeper = srv.keeper()
    let two = Scripted{ answer: "POST /a HTTP/1.1\r\nHost: h\r\nContent-Length: 2\r\n\r\nhiPOST /b HTTP/1.1\r\nHost: h\r\nConnection: close\r\nContent-Length: 3\r\n\r\nbye", pos: 0, asked: "" }
    let served = srv.serve_stream(two, Upper{}, keeper.watch())
    assert(served.asked == "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHIHTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: 3\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nBYE", served.asked)
    var strict = server()
    strict.limits.max_headers = 1
    let many = Scripted{ answer: "GET / HTTP/1.1\r\nHost: h\r\nX-A: 1\r\n\r\n", pos: 0, asked: "" }
    let refused = strict.serve_stream(many, Upper{}, keeper.watch())
    assert(strings.starts_with(refused.asked, "HTTP/1.1 431 "), refused.asked)
    keeper.stop()
    return Ok(())
}
