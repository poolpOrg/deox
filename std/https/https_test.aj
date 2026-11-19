// Offline, like tls's own tests: a throwaway authority made with the
// `openssl` command, and servers on the loopback. Without the command
// a test says so and passes.
import "context"
import "http"
import "io"
import "net"
import "os"
import "process"
import "strings"
import "time"
import "tls"

fn openssl(dir: string, line: string) {
    var cmd = process.command("openssl", strings.split(line, " "))
    cmd.dir = dir.copy()
    match cmd.run() {
        Ok(out) => assert(out.status == 0, f"openssl {line}: {out.stderr}")
        Err(e)  => panic(f"openssl {line}: {e.message()}")
    }
}

// A directory with ca.pem, the authority the tests trust, server.pem
// and server.key for localhost and 127.0.0.1, and other.pem, the same
// key certified for other.example only; None, with a line saying so,
// when there is no openssl command to make them.
fn pki() -> Option[string] {
    match process.run("openssl", strings.split("version", " ")) {
        Ok(out) => {
            if out.status != 0 {
                print("skipped: the openssl command does not run")
                return None
            }
        }
        Err(_)  => {
            print("skipped: no openssl command to make certificates with")
            return None
        }
    }
    let dir = f"{os.temp_dir()}/aljuna-https-test-{os.pid()}"
    discard os.remove_all(dir)
    os.mkdir_all(dir) or panic("creating " + dir)
    let lines = [
        "[req]",
        "distinguished_name = dn",
        "prompt = no",
        "[dn]",
        "CN = unused",
        "[ca_ext]",
        "basicConstraints = critical,CA:TRUE",
        "keyUsage = critical,keyCertSign,cRLSign",
        "[server_ext]",
        "basicConstraints = CA:FALSE",
        "subjectAltName = DNS:localhost,IP:127.0.0.1",
        "[other_ext]",
        "basicConstraints = CA:FALSE",
        "subjectAltName = DNS:other.example",
    ]
    var cnf = strbuf()
    for line in lines {
        cnf.push(line)
        cnf.push("\n")
    }
    os.write_file(dir + "/cnf", cnf.into_string()) or panic("writing the openssl configuration")
    let key = "-newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -config cnf"
    openssl(dir, f"req -x509 {key} -keyout ca.key -out ca.pem -days 2 -subj /O=AljunaTest/CN=TestCA -extensions ca_ext")
    openssl(dir, f"req -new {key} -keyout server.key -out server.csr -subj /O=AljunaTest/CN=localhost")
    openssl(dir, "x509 -req -days 2 -extfile cnf -CAcreateserial -in server.csr -CA ca.pem -CAkey ca.key -out server.pem -extensions server_ext")
    openssl(dir, "x509 -req -days 2 -extfile cnf -CAcreateserial -in server.csr -CA ca.pem -CAkey ca.key -out other.pem -extensions other_ext")
    return Some(dir)
}

fn trusting(dir: string) -> Result[Client, Error] {
    var cfg = tls.config()
    cfg.roots_file = dir + "/ca.pem"
    return client_with(cfg)
}

fn port_of(addr: string) -> string {
    return match strings.last_index(addr, ":") {
        Some(i) => addr[i + 1..].copy()
        None    => panic("no port in " + addr)
    }
}

// Answers like a small site, and sends /to-plain to another server and
// /to-other to itself under another host name.
struct Site {
    plain: string
    other: string
}

// The credentials a request arrived with.
fn credentials(req: http.Request) -> string {
    return f"{req.headers.get("Authorization") or "-"}|{req.headers.get("Cookie") or "-"}"
}

fn (s: Site) handle(req: http.Request) -> http.Response {
    let p = req.path()
    if p == "/" { return http.response(200, "secure hello") }
    if p == "/echo" { return http.response(200, f"{req.method} {req.body} {req.headers.get("content-type") or "-"} {req.headers.get("host") or "-"}") }
    if p == "/big" { return http.response(200, strings.repeat("0123456789", 100000)) }
    if p == "/hop" { return http.redirect(302, "/echo") }
    if p == "/to-plain" { return http.redirect(307, s.plain + "/landed") }
    if p == "/auth" { return http.response(200, credentials(req)) }
    if p == "/same" { return http.redirect(302, "/auth") }
    if p == "/to-other" { return http.redirect(302, s.other + "/auth") }
    if p == "/to-plain-auth" { return http.redirect(302, s.plain + "/auth") }
    if p == "/loop" { return http.redirect(301, "/loop") }
    return http.response(404, f"no {p}")
}

// The plain server: sends /to-secure to the secure one.
struct Door {
    secure: string
}

fn (d: Door) handle(req: http.Request) -> http.Response {
    if req.path() == "/to-secure" { return http.redirect(302, d.secure + "/echo") }
    if req.path() == "/to-secure-auth" { return http.redirect(302, d.secure + "/auth") }
    if req.path() == "/landed" { return http.response(200, f"plain {req.method} {req.body}") }
    if req.path() == "/auth" { return http.response(200, credentials(req)) }
    return http.response(404, "nothing here")
}

fn serve_site(l: own tls.Listener, site: own Site) {
    discard serve(l, site)
}

fn serve_door(l: own net.Listener, door: own Door) {
    discard http.serve(l, door)
}

@test fn client_and_server_talk() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let plain = net.listen("127.0.0.1:0") or panic("listen")
    let plain_base = "http://" + plain.addr()
    let l = listen("127.0.0.1:0", tls.server_config(dir + "/server.pem", dir + "/server.key"))?
    let addr = l.addr()
    let port = port_of(addr)
    let base = f"https://localhost:{port}"
    spawn serve_site(l, Site{ plain: plain_base.copy(), other: f"https://127.0.0.1:{port}" })
    spawn serve_door(plain, Door{ secure: base.copy() })

    let c = trusting(dir)?
    let home = c.get(base + "/")?
    assert(home.status == 200 && home.body == "secure hello", f"home {home.status} {home.body}")
    let by_ip = c.get(f"https://127.0.0.1:{port}/")?
    assert(by_ip.body == "secure hello", "the address is in the certificate too")
    let posted = c.post(base + "/echo", "application/json", "{\"a\":1}")?
    assert(posted.body == f"POST {{\"a\":1}} application/json localhost:{port}", posted.body)
    let big = c.get(base + "/big")?
    assert(big.body.len() == 1000000 && strings.ends_with(big.body, "789"), f"big body {big.body.len()}")
    let head = c.head(base + "/")?
    assert(head.status == 200 && head.body == "" && (head.headers.get("content-length") or "?") == "12", "HEAD")
    let missing = c.get(base + "/nope")?
    assert(missing.status == 404 && missing.body == "no /nope", "a 404 is a response")

    // Redirects: within https, from https to http, from http to https.
    let hopped = c.post(base + "/hop", "text/plain", "body")?
    assert(strings.starts_with(hopped.body, "GET  - "), f"a 302 turns the POST into a GET: {hopped.body}")
    let down = c.post(base + "/to-plain", "text/plain", "kept")?
    assert(down.body == "plain POST kept", f"https to http, a 307 keeps the POST: {down.body}")
    let up = c.get(plain_base + "/to-secure")?
    assert(strings.starts_with(up.body, "GET  - localhost:"), f"http to https: {up.body}")
    match c.get(base + "/loop") {
        Ok(_)  => panic("followed a loop")
        Err(e) => assert(e.message() == "http: too many redirects", e.message())
    }
    // Credentials stay with their origin: they follow a redirect on the
    // same scheme, host and port, and no other.
    var same = http.request("GET", base + "/same", "")?
    same.headers.set("Authorization", "Bearer secret")
    same.headers.set("Cookie", "session=1")
    assert(c.send(same)?.body == "Bearer secret|session=1", "the same origin keeps the credentials")
    var other = http.request("GET", base + "/to-other", "")?
    other.headers.set("Authorization", "Bearer secret")
    other.headers.set("Cookie", "session=1")
    assert(c.send(other)?.body == "-|-", "another host over https gets no credentials")
    var down_auth = http.request("GET", base + "/to-plain-auth", "")?
    down_auth.headers.set("Authorization", "Bearer secret")
    down_auth.headers.set("Cookie", "session=1")
    assert(c.send(down_auth)?.body == "-|-", "https to http gets no credentials")
    var up_auth = http.request("GET", plain_base + "/to-secure-auth", "")?
    up_auth.headers.set("Authorization", "Bearer secret")
    assert(c.send(up_auth)?.body == "-|-", "http to https is another origin too")
    // The same client fetches plain URLs.
    let landed = c.get(plain_base + "/landed")?
    assert(landed.body == "plain GET ", landed.body)

    // The server speaks HTTP/2 to a client that offers it, whatever the
    // client's order, and HTTP/1.1 to one that does not.
    var offer = tls.config()
    offer.roots_file = dir + "/ca.pem"
    offer.alpn.push("http/1.1")
    offer.alpn.push("h2")
    let raw = tls.client(net.dial(addr) or panic("dial"), offer, "localhost")?
    assert((raw.alpn() or "none") == "h2", f"ALPN chose {raw.alpn() or "none"}")
    raw.close()
    var old = tls.config()
    old.roots_file = dir + "/ca.pem"
    old.alpn.push("http/1.1")
    let older = tls.client(net.dial(addr) or panic("dial"), old, "localhost")?
    assert((older.alpn() or "none") == "http/1.1", f"ALPN chose {older.alpn() or "none"}")
    older.close()
    discard os.remove_all(dir)
    return Ok(())
}

@test fn certificates_are_verified_by_default() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let l = listen("127.0.0.1:0", tls.server_config(dir + "/server.pem", dir + "/server.key"))?
    let port = port_of(l.addr())
    spawn serve_site(l, Site{ plain: "", other: "" })

    // The default client trusts the system's roots, which do not know
    // the test authority.
    match get(f"https://localhost:{port}/") {
        Ok(resp) => panic(f"fetched from an unknown authority: {resp.status}")
        Err(e)   => match e {
            Tls(err)  => match err {
                Certificate(reason) => assert(reason.len() > 0, "a reason")
                _                   => panic(err.message())
            }
            _         => panic(e.message())
        }
    }
    // The right authority, the wrong name: a server whose certificate
    // is for other.example, reached as localhost.
    let other = listen("127.0.0.1:0", tls.server_config(dir + "/other.pem", dir + "/server.key"))?
    let other_port = port_of(other.addr())
    spawn serve_site(other, Site{ plain: "", other: "" })
    let c = trusting(dir)?
    match c.get(f"https://localhost:{other_port}/") {
        Ok(resp) => panic(f"fetched under the wrong name: {resp.status}")
        Err(e)   => assert(e.message() == "tls: certificate verification failed: hostname mismatch", e.message())
    }
    // http alone does not speak https, and says who does.
    match http.get(f"https://localhost:{port}/") {
        Ok(_)  => panic("http spoke https")
        Err(e) => assert(e.message() == "http: unsupported scheme https: the https package fetches it", e.message())
    }
    // A plain client talking to the TLS port is refused, not served.
    match http.get(f"http://localhost:{port}/") {
        Ok(resp) => assert(resp.status == 400, f"plain HTTP on the TLS port got {resp.status}")
        Err(_)   => { }
    }
    // And the server is still there.
    assert(c.get(f"https://localhost:{port}/")?.body == "secure hello", "the server survived its bad clients")
    discard os.remove_all(dir)
    return Ok(())
}

// Accepts connections and says nothing, until told to stop.
fn mute(l: own net.Listener, stop: own chan ()) {
    var held = List[net.Conn]()
    var listening = l
    listening.set_stop(stop)
    loop {
        match listening.accept() {
            Ok(c)  => held.push(c)
            Err(_) => return
        }
    }
}

fn hello(req: http.Request) -> http.Response {
    return http.response(200, "hello from a function")
}

fn serve_until(l: own tls.Listener, ctx: own context.Context, done: own chan string) {
    match serve_fn_ctx(l, ctx) {
        Ok(_)  => done <- "stopped"
        Err(e) => done <- e.message()
    }
}

fn serve_fn_ctx(l: own tls.Listener, ctx: own context.Context) -> Result[(), Error] {
    return serve_ctx(l, http.fn_handler(hello), ctx)
}

@test fn contexts_end_servers_and_requests() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let c = trusting(dir)?

    let ctx = context.with_cancel(context.background())
    let l = listen("127.0.0.1:0", tls.server_config(dir + "/server.pem", dir + "/server.key"))?
    let port = port_of(l.addr())
    let done = chan string(1)
    spawn serve_until(l, ctx.copy(), done.copy())
    assert(c.get(f"https://localhost:{port}/")?.body == "hello from a function", "a function serves")
    ctx.cancel()
    assert((<-done or "nothing") == "stopped", "serve_ctx returned Ok when its context ended")

    // A request to a server that accepts and never answers.
    let stop = chan ()(1)
    let silent = net.listen("127.0.0.1:0") or panic("listen")
    let silent_port = port_of(silent.addr())
    spawn mute(silent, stop.copy())
    let before = time.now()
    let hurry = context.with_timeout(context.background(), 50 * time.millisecond)
    match c.get_ctx(hurry, f"https://localhost:{silent_port}/") {
        Ok(_)  => panic("an answer from a mute server")
        Err(e) => assert(e.is_cancelled(), e.message())
    }
    assert(time.since(before) < 5 * time.second, "the request ended with its context")
    close(stop)
    discard os.remove_all(dir)
    return Ok(())
}

// Fetches / from an `openssl s_server -www` started on a free port;
// None when the server did not start, as when another test took the
// port between its choice and its use.
fn fetch_from_s_server(dir: string, c: Client) -> Option[Result[http.Response, Error]] {
    var addr = ""
    {
        let probe = net.listen("127.0.0.1:0") or panic("listen")
        addr = probe.addr()
    }
    // -www answers any request with a status page, HTTP/1.0 and no
    // length: the body ends where the session does.
    var cmd = process.command("openssl", strings.split(f"s_server -accept {addr} -cert server.pem -key server.key -www", " "))
    cmd.dir = dir.copy()
    var child = cmd.start() or panic("starting openssl s_server")
    var out = child.stdout()
    var seen = ""
    while !strings.contains(seen, "ACCEPT") {
        let chunk = out.read(100) or ""
        if chunk.len() == 0 { break }
        seen = seen + chunk
    }
    var page: Option[Result[http.Response, Error]] = None
    if strings.contains(seen, "ACCEPT") { page = Some(c.get(f"https://localhost:{port_of(addr)}/")) }
    discard child.kill()
    discard child.wait()
    return page
}

@test fn fetches_from_openssl_s_server() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let c = trusting(dir)?
    var page: Option[Result[http.Response, Error]] = None
    for _ in 0..3 {
        page = fetch_from_s_server(dir, c)
        if let Some(_) = page { break }
    }
    let resp = (page or panic("openssl s_server did not start"))?
    assert(resp.status == 200 && strings.contains(resp.body, "s_server") && strings.contains(resp.body, "TLSv1.3"), f"{resp.status}: {resp.body}")
    discard os.remove_all(dir)
    return Ok(())
}

fn serve_strict(l: own tls.Listener, srv: own Server) {
    discard srv.serve(l, Site{ plain: "", other: "" })
}

// Reads a session to its end; "" when it ended with an error.
fn rest_of(c: inout tls.Conn) -> string {
    return io.read_all(&c) or ""
}

@test fn the_servers_limits_and_timeouts_hold_over_tls() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    // One server that is short of patience and one that is short of
    // room, so that no client of the second is hurried by the first's
    // clock on a machine that is busy.
    var hasty = server()
    hasty.http.header_timeout = time.second
    let lh = listen("127.0.0.1:0", tls.server_config(dir + "/server.pem", dir + "/server.key"))?
    let addr = lh.addr()
    spawn serve_strict(lh, hasty)
    var srv = server()
    srv.http.limits.max_line = 256
    srv.http.limits.max_body = 16
    let l = listen("127.0.0.1:0", tls.server_config(dir + "/server.pem", dir + "/server.key"))?
    let strict_addr = l.addr()
    let port = port_of(strict_addr)
    spawn serve_strict(l, srv)
    var cfg = tls.config()
    cfg.roots_file = dir + "/ca.pem"
    let ctx = tls.client_context(cfg)?

    // A client that connects and never starts the handshake.
    var before = time.now()
    var silent = net.dial(addr) or panic("dial")
    assert((silent.read(100) or "error") == "", "the server closed a connection that never said hello")
    assert(time.since(before) < 10 * time.second, "within the header timeout, not never")

    // One that sends half a ClientHello: a record header that promises
    // 512 bytes, and four of them.
    before = time.now()
    var half = net.dial(addr) or panic("dial")
    half.write("\x16\x03\x01\x02\x00\x01\x00\x01\xfc") or panic("write")
    assert((half.read(100) or "") == "", "the server closed a connection stuck in its handshake")
    assert(time.since(before) < 10 * time.second, "within the header timeout")

    // One that does the handshake and then drips a request line.
    before = time.now()
    var slow = ctx.client(net.dial(addr) or panic("dial"), "localhost")?
    slow.send("GET /slow")?
    let answer = rest_of(&slow)
    assert(strings.starts_with(answer, "HTTP/1.1 408 "), f"a slow request is answered 408: {answer}")
    assert(time.since(before) < 10 * time.second, "within the header timeout")

    // A header line past the limit is answered 431, a body past its
    // own 413, and the connection is closed either way.
    var wide = ctx.client(net.dial(strict_addr) or panic("dial"), "localhost")?
    wide.send("GET / HTTP/1.1\r\nHost: localhost\r\nX-Wide: " + strings.repeat("a", 4000) + "\r\n\r\n")?
    let refused = rest_of(&wide)
    assert(strings.starts_with(refused, "HTTP/1.1 431 "), f"an oversized header: {refused}")
    assert(strings.contains(refused, "Connection: close"), "and the close is announced")
    var fat = ctx.client(net.dial(strict_addr) or panic("dial"), "localhost")?
    fat.send("POST /echo HTTP/1.1\r\nHost: localhost\r\nContent-Length: 17\r\n\r\n01234567890123456")?
    assert(strings.starts_with(rest_of(&fat), "HTTP/1.1 413 "), "an oversized body")
    // Two framings in one message are refused, as over plain HTTP.
    var two = ctx.client(net.dial(strict_addr) or panic("dial"), "localhost")?
    two.send("POST /echo HTTP/1.1\r\nHost: localhost\r\nContent-Length: 3\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n")?
    assert(strings.starts_with(rest_of(&two), "HTTP/1.1 400 "), "a message that can be read two ways")

    // And the server still serves those who behave.
    let c = trusting(dir)?
    assert(c.get(f"https://localhost:{port}/")?.body == "secure hello", "the server outlived them all")
    discard os.remove_all(dir)
    return Ok(())
}

@test fn the_clients_limits_and_timeout_hold_over_tls() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let l = listen("127.0.0.1:0", tls.server_config(dir + "/server.pem", dir + "/server.key"))?
    let port = port_of(l.addr())
    spawn serve_site(l, Site{ plain: "", other: "" })
    var c = trusting(dir)?
    c.http.limits.max_body = 1000
    match c.get(f"https://localhost:{port}/big") {
        Ok(resp) => panic(f"read a body of {resp.body.len()} past the limit")
        Err(e)   => assert(e.message() == "http: body larger than 1000 bytes", e.message())
    }
    assert(c.get(f"https://localhost:{port}/")?.body == "secure hello", "a body within the limit")
    // A request that cannot be sent is refused before anyone is dialed.
    var split = http.request("GET", "https://localhost:1/", "")?
    split.headers.add("X-A", "1\r\nX-B: 2")
    match c.send(split) {
        Ok(_)  => panic("a header with a line break went out")
        Err(e) => assert(strings.starts_with(e.message(), "http: malformed"), e.message())
    }
    // A server that accepts and never answers the handshake: the
    // client's own timeout ends the call, and says so.
    let stop = chan ()(1)
    let silent = net.listen("127.0.0.1:0") or panic("listen")
    let silent_port = port_of(silent.addr())
    spawn mute(silent, stop.copy())
    c.http.timeout = 100 * time.millisecond
    let before = time.now()
    match c.get(f"https://localhost:{silent_port}/") {
        Ok(_)  => panic("an answer from a mute server")
        Err(e) => assert(e.is_timeout() && !e.is_cancelled() && e.message() == "http: timeout", e.message())
    }
    assert(time.since(before) < 5 * time.second, "the call ended with its timeout")
    close(stop)
    discard os.remove_all(dir)
    return Ok(())
}
