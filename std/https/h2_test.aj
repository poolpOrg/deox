// HTTP/2 by ALPN, with the same handler and the same calls.
import "http"
import "net"
import "os"
import "strings"
import "sync"
import "tls"

// Says which protocol a request came in, and holds /gate requests
// until they are let go, so that a test knows how many are in
// progress without a clock.
struct Versions : http.Handler {
    arrived: chan int
    release: chan ()
}

fn (v: Versions) handle(req: http.Request) -> http.Response {
    if req.path() == "/gate" {
        v.arrived <- 1
        discard <-v.release
    }
    return http.response(200, f"{req.proto} {req.method} {req.headers.get("Host") or "-"} [{req.body}]")
}

// serve, counting the connections it accepts.
fn serve_counting(l: own tls.Listener, h: own Versions, accepted: own sync.AtomicInt) {
    let srv = server()
    let keeper = srv.http.keeper()
    loop {
        let conn = l.accept() or break
        discard accepted.add(1)
        spawn connection(conn, h.copy(), srv.copy(), keeper.watch())
    }
    keeper.stop()
}

fn get_into(c: own Client, target: own string, out: own chan string) {
    out <- match c.get(target) {
        Ok(resp) => resp.body.copy()
        Err(e)   => e.message()
    }
}

@test fn http2_is_spoken_when_both_ends_can() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let site = Versions{ arrived: chan int(64), release: chan ()() }
    let l = listen("127.0.0.1:0", tls.server_config(dir + "/server.pem", dir + "/server.key"))?
    let port = port_of(l.addr())
    let base = f"https://localhost:{port}"
    let accepted = sync.atomic(0)
    spawn serve_counting(l, site.copy(), accepted.copy())

    // The default client and the default server agree on HTTP/2, and
    // nothing in the call says so.
    let c = trusting(dir)?
    assert(c.get(base + "/")?.body == f"HTTP/2 GET localhost:{port} []", "a GET over HTTP/2")
    assert(c.post(base + "/", "text/plain", "posted")?.body == f"HTTP/2 POST localhost:{port} [posted]", "a POST over HTTP/2")
    // Every request since went over the one connection, ten of them at
    // once: all reach their handler before any is answered.
    let answers = chan string(16)
    for _ in 0..10 { spawn get_into(c.copy(), base + "/gate", answers.copy()) }
    for _ in 0..10 { discard <-site.arrived }
    assert(c.head(base + "/")?.status == 200, "and another passes meanwhile")
    close(site.release)
    for _ in 0..10 { assert((<-answers or "?") == f"HTTP/2 GET localhost:{port} []", "each is answered") }
    assert(accepted.load() == 1, f"{accepted.load()} connections for 13 requests")
    c.close()
    assert(c.get(base + "/")?.body == f"HTTP/2 GET localhost:{port} []", "a closed client connects again")
    assert(accepted.load() == 2, "on a new connection")

    // A Config that names HTTP/1.1 alone keeps a client to it: a
    // connection per request, as before.
    var old = tls.config()
    old.roots_file = dir + "/ca.pem"
    old.alpn.push("http/1.1")
    let h1 = client_with(old)?
    assert(h1.get(base + "/")?.body == f"HTTP/1.1 GET localhost:{port} []", "HTTP/1.1 when the client asks for it")
    assert(h1.get(base + "/")?.body == f"HTTP/1.1 GET localhost:{port} []" && accepted.load() == 4, "a connection each")

    // A server that names HTTP/1.1 alone: the default client falls
    // back, and one that insists on HTTP/2 is refused in the handshake.
    var only1 = tls.server_config(dir + "/server.pem", dir + "/server.key")
    only1.alpn.push("http/1.1")
    let l1 = listen("127.0.0.1:0", only1)?
    let base1 = f"https://localhost:{port_of(l1.addr())}"
    spawn serve_counting(l1, site.copy(), sync.atomic(0))
    assert(strings.starts_with(c.get(base1 + "/")?.body, "HTTP/1.1 GET "), "the default client falls back to HTTP/1.1")
    var new = tls.config()
    new.roots_file = dir + "/ca.pem"
    new.alpn.push("h2")
    let h2 = client_with(new)?
    assert(h2.get(base + "/")?.body == f"HTTP/2 GET localhost:{port} []", "HTTP/2 alone, to a server that speaks it")
    match h2.get(base1 + "/") {
        Ok(resp) => panic("HTTP/2 alone, to a server that does not speak it: " + resp.body)
        Err(e)   => assert(strings.starts_with(e.message(), "tls: "), e.message())
    }
    // A server without ALPN at all, as an old one is: HTTP/1.1.
    let bare = tls.listen("127.0.0.1:0", tls.server_config(dir + "/server.pem", dir + "/server.key"))?
    let base0 = f"https://localhost:{port_of(bare.addr())}"
    spawn serve_counting(bare, site.copy(), sync.atomic(0))
    assert(strings.starts_with(c.get(base0 + "/")?.body, "HTTP/1.1 GET "), "no ALPN is HTTP/1.1")
    match h2.get(base0 + "/") {
        Ok(resp) => panic("HTTP/2 alone, to a server without ALPN: " + resp.body)
        Err(e)   => assert(strings.starts_with(e.message(), "http: unsupported HTTP/1.1"), e.message())
    }
    discard os.remove_all(dir)
    return Ok(())
}
