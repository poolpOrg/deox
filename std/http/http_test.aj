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
        Err(e) => assert(e.message() == "http: unsupported scheme https", e.message())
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

fn slow_or_quick(req: Request) -> Response {
    if req.path() == "/slow" { time.sleep(300 * time.millisecond) }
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
    assert(time.since(before) < 200 * time.millisecond, "the client gave up at the deadline")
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
