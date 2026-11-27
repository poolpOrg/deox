// web: one end of WebSocket and of HTTP/2, for other implementations
// to be the other end of.
//
//   web serve             one cleartext port that speaks HTTP/1.1,
//                         WebSocket on /ws (an echo, with
//                         permessage-deflate) and HTTP/2 to a client
//                         that starts with it; prints "listening ADDR"
//   web ws URL            a WebSocket client against an echo server
//   web h2 HOST:PORT      an HTTP/2 client, by prior knowledge, against
//                         a server of small.txt and big.bin
import "http"
import "http2"
import "net"
import "os"
import "rand"
import "sha256"
import "strings"
import "sync"
import "websocket"

fn echo(conn: own websocket.Conn) {
    mut c = conn
    loop {
        let m = c.read() or break
        c.write(m) or break
    }
}

fn handle(req: http.Request) -> http.Response {
    let p = req.path()
    if p == "/ws" {
        mut o = websocket.options()
        o.compression = true
        o.max_message = 8 << 20
        o.max_frame = 8 << 20
        return websocket.upgrade(req, o, echo)
    }
    if p == "/echo" {
        mut r = http.typed(200, "application/octet-stream", req.body)
        r.headers.set("X-Proto", req.proto)
        return r
    }
    if strings.starts_with(p, "/bytes/") { return http.response(200, strings.repeat("b", size(strings.parse_int(p[7..]) or 0))) }
    return http.response(404, "no such page\n")
}

fn serve() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0")?
    print(f"listening {l.addr()}")
    mut cfg = http2.server()
    cfg.http.limits.max_body = 8 << 20
    cfg.serve(l, http.fn_handler(handle))?
    return Ok(())
}

fn check(name: string, cond: bool) {
    print(if cond { "ok " + name } else { "FAIL " + name })
}

fn show(m: websocket.Message) -> string {
    return match m {
        Text(s)   => "T:" + s
        Binary(b) => "B:" + b
    }
}

fn ws(target: string) -> Result[(), Error] {
    mut o = websocket.options()
    o.compression = true
    o.max_message = 8 << 20
    o.max_frame = 8 << 20
    mut c = websocket.dial(target, o)?
    check("compressed", c.is_compressed())
    c.write_text("hello, κόσμε")?
    check("text", show(c.read()?) == "T:hello, κόσμε")
    let blob = rand.bytes(300000) + strings.repeat("z", 700000)
    c.write_binary(blob)?
    check("binary of 1 MB", show(c.read()?) == "B:" + blob)
    mut w = c.text_writer()?
    for _ in 0..40 { w.write("a part of a longer message; ")? }
    w.close()?
    check("a message in 40 frames", show(c.read()?) == "T:" + strings.repeat("a part of a longer message; ", 40))
    c.ping("still there")?
    c.write_text("after the ping")?
    check("ping answered", show(c.read()?) == "T:after the ping" && c.pongs() == 1)
    for i in 0..100 { c.write_text(f"m{i}")? }
    mut in_order = true
    for i in 0..100 {
        if show(c.read()?) != f"T:m{i}" { in_order = false }
    }
    check("100 messages in order", in_order)
    match c.close(4001, "done here") {
        Ok(_)  => check("closing handshake", true)
        Err(e) => check("closing handshake: " + e.message(), false)
    }
    return Ok(())
}

fn fetch(cc: http2.ClientConn, target: string) -> Result[http.Response, Error] {
    return Ok(cc.send(http.client().outgoing(http.request("GET", target, "")?)?, chan ()())?)
}

fn many(cc: own http2.ClientConn, target: own string, want: own string, bad: own sync.AtomicInt, wg: own sync.WaitGroup) {
    for _ in 0..5 {
        match fetch(cc, target) {
            Ok(resp) => {
                if sha256.hex_sum(resp.body) != want { discard bad.add(1) }
            }
            Err(_)   => { discard bad.add(1) }
        }
    }
    wg.done()
}

fn h2(addr: string) -> Result[(), Error] {
    let base = "http://" + addr
    let cc = http2.connect(net.dial(addr)?, http2.client())
    let small = fetch(cc, base + "/small.txt")?
    check("a small file", small.status == 200 && small.body == "hello from the other side\n")
    let big = fetch(cc, base + "/big.bin")?
    check("a big file", big.status == 200)
    print("digest " + sha256.hex_sum(big.body))
    check("404", fetch(cc, base + "/missing")?.status == 404)
    let wg = sync.wait_group()
    let bad = sync.atomic(0)
    wg.add(8)
    for i in 0..8 {
        let name = if i % 2 == 0 { "/big.bin" } else { "/small.txt" }
        let want = if i % 2 == 0 { sha256.hex_sum(big.body) } else { sha256.hex_sum(small.body) }
        spawn many(cc.copy(), base + name, want, bad.copy(), wg.copy())
    }
    wg.wait()
    check("40 requests from 8 tasks on one connection", bad.load() == 0)
    cc.close()
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    let mode = (args.get(1) or "").copy()
    if mode != "serve" && mode != "ws" && mode != "h2" {
        eprint("usage: web serve | web ws URL | web h2 HOST:PORT")
        os.exit(2)
    }
    if mode == "serve" { return serve() }
    if mode == "ws" { return ws(args.get(2) or "") }
    return h2(args.get(2) or "")
}
