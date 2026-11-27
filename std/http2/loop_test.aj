// A client and a server of this package over the loopback, cleartext.
import "context"
import "http"
import "net"
import "strings"
import "sync"
import "time"

// A handler whose /gate requests say that they have arrived and wait
// to be let go: a test counts the arrivals to know how many requests
// are in progress at once, without a clock.
struct Site : http.Handler {
    arrived: chan int
    release: chan ()
}

fn (s: Site) handle(req: http.Request) -> http.Response {
    let p = req.path()
    if p == "/echo" {
        mut r = http.typed(200, "text/x-echo", f"{req.method} {req.proto} {req.headers.get("x-tag") or "-"} [{req.body}]")
        r.headers.set("X-Seen", req.headers.get("Host") or "-")
        return r
    }
    if strings.starts_with(p, "/bytes/") { return http.response(200, strings.repeat("b", size(strings.parse_int(p[7..]) or 0))) }
    if p == "/gate" {
        s.arrived <- 1
        discard <-s.release
        return http.response(200, "through")
    }
    if p == "/none" { return http.response(204, "") }
    return http.response(404, "no such page")
}

fn serve_site(l: own net.Listener, site: own Site, cfg: own Server, ctx: own context.Context, over: own chan ()) {
    discard cfg.serve_ctx(l, site, ctx)
    over <- ()
}

fn never() -> chan () {
    return chan ()()
}

fn fetch(cc: ClientConn, method: string, target: string, body: string) -> Result[http.Response, Error] {
    let req = http.client().outgoing(http.request(method, target, body)?)?
    return cc.send(req, never())
}

fn fetch_into(cc: own ClientConn, target: own string, body: own string, out: own chan string) {
    out <- match fetch(cc, "POST", target, body) {
        Ok(resp) => resp.body.copy()
        Err(e)   => e.message()
    }
}

@test fn requests_share_one_connection() -> Result[(), Error] {
    let site = Site{ arrived: chan int(64), release: chan ()() }
    let ctx = context.with_cancel(context.background())
    let l = net.listen("127.0.0.1:0") or panic("listen")
    let addr = l.addr()
    let base = "http://" + addr
    let over = chan ()(1)
    mut cfg = server()
    cfg.http.limits.max_body = 4 << 20
    spawn serve_site(l, site.copy(), cfg, ctx.copy(), over.copy())

    let cc = connect(net.dial(addr) or panic("dial"), client())
    let home = fetch(cc, "GET", base + "/echo", "")?
    assert(home.status == 200 && home.body == "GET HTTP/2 - []" && home.reason == "OK", home.body)
    assert((home.headers.get("content-type") or "") == "text/x-echo" && (home.headers.get("x-seen") or "") == addr, "the response's headers, and the authority as Host")
    mut tagged = http.request("POST", base + "/echo", "a body")?
    tagged.headers.set("X-Tag", "t1")
    assert(cc.send(http.client().outgoing(tagged)?, never())?.body == "POST HTTP/2 t1 [a body]", "a request's headers and body")
    assert(fetch(cc, "GET", base + "/nowhere", "")?.status == 404, "a status that is no error")
    let none = fetch(cc, "GET", base + "/none", "")?
    assert(none.status == 204 && none.body == "" && none.reason == "No Content", "204")
    let headed = fetch(cc, "HEAD", base + "/bytes/1000", "")?
    assert(headed.status == 200 && headed.body == "" && (headed.headers.get("content-length") or "") == "1000", "HEAD")
    // Bodies larger than any window, each way.
    let big = fetch(cc, "GET", base + "/bytes/3000000", "")?
    assert(big.body.len() == 3000000, f"3 MB down: {big.body.len()}")
    let up = strings.repeat("u", 2000000)
    let echoed = fetch(cc, "POST", base + "/echo", up)?
    assert(echoed.body.len() == 2000000 + 16 && strings.ends_with(echoed.body, "uuu]"), f"2 MB up and back: {echoed.body.len()}")
    match fetch(cc, "POST", base + "/echo", strings.repeat("u", (4 << 20) + 1)) {
        Ok(resp) => assert(resp.status == 413, f"a body past the server's limit: {resp.status}")
        Err(e)   => panic(e.message())
    }

    // Twenty requests at once, on the one connection: all of them reach
    // their handler before any is answered.
    let answers = chan string(64)
    for _ in 0..20 { spawn fetch_into(cc.copy(), base + "/gate", "", answers.copy()) }
    for _ in 0..20 { discard <-site.arrived }
    // Others pass meanwhile, and a caller that gives up frees its place.
    assert(fetch(cc, "GET", base + "/echo", "")?.body == "GET HTTP/2 - []", "a request served while twenty wait")
    let stop = chan ()(1)
    let gave_up = chan string(1)
    spawn give_up(cc.copy(), base + "/gate", stop.copy(), gave_up.copy())
    discard <-site.arrived
    stop <- ()
    assert((<-gave_up or "?") == "http: cancelled", "a call that is stopped")
    close(site.release)
    for _ in 0..20 { assert((<-answers or "?") == "through", "every one is answered") }

    // The same port speaks HTTP/1.1 to a client that does not start
    // with the preface.
    let plain = http.get(base + "/echo")?
    assert(plain.body == "GET HTTP/1.1 - []", plain.body)

    // More than the server allows at once wait their turn.
    mut narrow = server()
    narrow.limits.max_streams = 3
    let nl = net.listen("127.0.0.1:0") or panic("listen")
    let naddr = nl.addr()
    let nsite = Site{ arrived: chan int(64), release: chan ()() }
    spawn serve_site(nl, nsite.copy(), narrow, ctx.copy(), chan ()(1))
    let nc = connect(net.dial(naddr) or panic("dial"), client())
    for _ in 0..8 { spawn fetch_into(nc.copy(), "http://" + naddr + "/gate", "", answers.copy()) }
    for _ in 0..3 { discard <-nsite.arrived }
    select {
        case <-nsite.arrived:
            panic("a fourth request in progress where three are allowed")
        case <-time.after(30 * time.millisecond):
            { }
    }
    close(nsite.release)
    for _ in 0..8 { assert((<-answers or "?") == "through", "all eight in the end") }

    // A connection that is closed takes no more requests.
    cc.close()
    match fetch(cc, "GET", base + "/echo", "") {
        Ok(_)  => panic("a request on a closed connection")
        Err(e) => assert(e.message() == "http2: the server did not process the request", e.message())
    }
    assert(!cc.usable(), "and says so")
    ctx.cancel()
    discard <-over
    return Ok(())
}

fn give_up(cc: own ClientConn, target: own string, stop: own chan (), out: own chan string) {
    let req = http.client().outgoing(http.request("GET", target, "") or return) or return
    out <- match cc.send(req, stop) {
        Ok(resp) => resp.body.copy()
        Err(e)   => e.message()
    }
}

@test fn a_server_that_stops_lets_requests_end() -> Result[(), Error] {
    let site = Site{ arrived: chan int(8), release: chan ()() }
    let ctx = context.with_cancel(context.background())
    let l = net.listen("127.0.0.1:0") or panic("listen")
    let base = "http://" + l.addr()
    let over = chan ()(1)
    let cc = connect(net.dial(l.addr()) or panic("dial"), client())
    spawn serve_site(l, site.copy(), server(), ctx.copy(), over.copy())
    let answers = chan string(4)
    spawn fetch_into(cc.copy(), base + "/gate", "", answers.copy())
    discard <-site.arrived
    // The server stops with a request in progress: the request is
    // answered, and the connection takes no new one.
    ctx.cancel()
    discard <-over
    mut refused = false
    for _ in 0..200 {
        if !cc.usable() {
            refused = true
            break
        }
        time.sleep(5 * time.millisecond)
    }
    assert(refused, "the client learns that the server is going away")
    match fetch(cc, "GET", base + "/echo", "") {
        Ok(_)  => panic("a new request after the server said it was going")
        Err(e) => assert(e.message() == "http2: the server did not process the request", e.message())
    }
    close(site.release)
    assert((<-answers or "?") == "through", "the request in progress is answered")
    return Ok(())
}

fn serve_h1(l: own net.Listener, site: own Site) {
    discard http.serve(l, site)
}

@test fn a_peer_that_does_not_speak_http2_is_an_error() -> Result[(), Error] {
    // An HTTP/1.1 server answers the preface with a 400 and closes.
    let l = net.listen("127.0.0.1:0") or panic("listen")
    let addr = l.addr()
    spawn serve_h1(l, Site{ arrived: chan int(1), release: chan ()() })
    let cc = connect(net.dial(addr) or panic("dial"), client())
    match fetch(cc, "GET", "http://" + addr + "/echo", "") {
        Ok(resp) => panic(f"an HTTP/2 response from an HTTP/1.1 server: {resp.status}")
        Err(e)   => assert(strings.starts_with(e.message(), "http2: "), e.message())
    }
    // A client that says nothing is closed after the header timeout,
    // and one that sends something else is told so.
    mut quick = server()
    quick.http.header_timeout = 60 * time.millisecond
    let ql = net.listen("127.0.0.1:0") or panic("listen")
    let qaddr = ql.addr()
    let ctx = context.with_cancel(context.background())
    spawn serve_site(ql, Site{ arrived: chan int(1), release: chan ()() }, quick, ctx.copy(), chan ()(1))
    let silent = net.dial(qaddr) or panic("dial")
    silent.write(preface + settings_frame(List[(u16, u32)]())) or panic("write")
    mut wire = ""
    loop {
        let piece = silent.read(4096) or ""
        if piece.len() == 0 { break }
        wire = wire + piece
    }
    // The server's SETTINGS and window, then its goodbye.
    assert(strings.ends_with(wire, goaway_frame(0, no_error, "")), "an idle connection is told goodbye and closed")
    // A request that takes its time is not idleness.
    let slow = connect(net.dial(qaddr) or panic("dial"), client())
    let got = fetch(slow, "GET", "http://" + qaddr + "/bytes/10", "")?
    assert(got.body == "bbbbbbbbbb", "a request on a fresh connection")
    ctx.cancel()
    return Ok(())
}

// Sends n requests of its own over the shared connection.
fn hammer(cc: own ClientConn, base: own string, who: int, n: int, wg: own sync.WaitGroup, bad: own sync.AtomicInt) {
    for i in 0..n {
        let body = f"{who}-{i}-" + strings.repeat("z", size((who * 37 + i * 101) % 3000))
        match fetch(cc, "POST", base + "/echo", body) {
            Ok(resp) => {
                if resp.body != "POST HTTP/2 - [" + body + "]" { discard bad.add(1) }
            }
            Err(_)   => { discard bad.add(1) }
        }
    }
    wg.done()
}

@test fn many_tasks_many_requests_no_mixups() -> Result[(), Error] {
    let ctx = context.with_cancel(context.background())
    let l = net.listen("127.0.0.1:0") or panic("listen")
    let addr = l.addr()
    spawn serve_site(l, Site{ arrived: chan int(1), release: chan ()() }, server(), ctx.copy(), chan ()(1))
    let cc = connect(net.dial(addr) or panic("dial"), client())
    let wg = sync.wait_group()
    let bad = sync.atomic(0)
    wg.add(16)
    for who in 0..16 { spawn hammer(cc.copy(), "http://" + addr, who, 50, wg.copy(), bad.copy()) }
    wg.wait()
    assert(bad.load() == 0, f"{bad.load()} of 800 requests came back wrong")
    ctx.cancel()
    return Ok(())
}
