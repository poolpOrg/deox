// WebSocket and HTTP/2, a client and a server of each in one process
// over the loopback. One port serves all of it: HTTP/1.1, the
// WebSocket upgrade on /ws, and HTTP/2 to a client that starts with
// it.
import "context"
import "http"
import "http2"
import "net"
import "strings"
import "sync"
import "websocket"

fn shout(conn: own websocket.Conn) {
    mut c = conn
    loop {
        let m = c.read() or break
        let answer = match m {
            Text(s)   => websocket.Message.Text(data: strings.to_upper(s))
            Binary(b) => websocket.Message.Binary(data: strings.reverse(b))
        }
        c.write(answer) or break
    }
}

fn handle(req: http.Request) -> http.Response {
    if req.path() == "/ws" {
        mut o = websocket.options()
        o.compression = true
        o.subprotocols.push("shout.v1")
        return websocket.upgrade(req, o, shout)
    }
    if req.path() == "/sum" {
        mut total = 0
        for word in strings.fields(req.body) { total += strings.parse_int(word) or 0 }
        return http.response(200, f"{req.proto} {req.method} sum={total}")
    }
    return http.response(404, f"{req.proto}: no {req.path()}")
}

fn serve(l: own net.Listener, ctx: own context.Context, over: own chan ()) {
    discard http2.server().serve_ctx(l, http.fn_handler(handle), ctx)
    over <- ()
}

fn show(m: websocket.Message) -> string {
    return match m {
        Text(s)   => "text " + s
        Binary(b) => f"binary of {b.len()} bytes ending in {b[b.len() - 3..]}"
    }
}

fn websockets(addr: string) -> Result[(), Error] {
    mut o = websocket.options()
    o.compression = true
    o.subprotocols.push("shout.v2")
    o.subprotocols.push("shout.v1")
    mut c = websocket.dial(f"ws://{addr}/ws", o)?
    print(f"websocket: subprotocol {c.subprotocol()}, compressed {c.is_compressed()}")
    c.write_text("hello, websocket")?
    print("  " + show(c.read()?))
    c.write_binary(strings.repeat("abc", 30000))?
    print("  " + show(c.read()?))
    mut w = c.text_writer()?
    for part in ["a message ", "written ", "in parts"] { w.write(part)? }
    w.close()?
    print("  " + show(c.read()?))
    c.ping("ping")?
    c.write_text("after a ping")?
    print(f"  {show(c.read()?)}, pongs {c.pongs()}")
    match c.write_text("\xff\xfe") {
        Ok(_)  => print("  sent text that is not UTF-8")
        Err(e) => print("  " + e.message())
    }
    c.close(websocket.normal, "done")?
    print("  closed")
    match websocket.dial(f"ws://{addr}/sum", websocket.options()) {
        Ok(_)  => print("  upgraded a page that is none")
        Err(e) => print("  " + e.message())
    }
    return Ok(())
}

fn sum(cc: http2.ClientConn, base: string, numbers: string) -> Result[string, Error] {
    let req = http.client().outgoing(http.request("POST", base + "/sum", numbers)?)?
    let resp = cc.send(req, chan ()())?
    return Ok(resp.body.copy())
}

fn adder(cc: own http2.ClientConn, base: own string, n: int, out: own chan (int, string), wg: own sync.WaitGroup) {
    mut numbers = strbuf()
    for i in 0..n + 1 { numbers.push(f"{i} ") }
    out <- (n, sum(cc, base, numbers.into_string()) or "failed")
    wg.done()
}

fn http2s(addr: string) -> Result[(), Error] {
    let base = "http://" + addr
    let cc = http2.connect(net.dial(addr)?, http2.client())
    print("http2: " + sum(cc, base, "1 2 3")?)
    // Twelve requests at once on the one connection, each answered
    // with its own sum.
    let out = chan (int, string)(12)
    let wg = sync.wait_group()
    wg.add(12)
    for n in 0..12 { spawn adder(cc.copy(), base.copy(), n * 100, out.copy(), wg.copy()) }
    wg.wait()
    mut right = 0
    for _ in 0..12 {
        let (n, body) = <-out or break
        if body == f"HTTP/2 POST sum={n * (n + 1) / 2}" { right += 1 }
    }
    print(f"  {right} of 12 concurrent requests answered right")
    let missing = cc.send(http.client().outgoing(http.request("GET", base + "/nowhere", "")?)?, chan ()())?
    print(f"  {missing.status} {missing.body}")
    let big = sum(cc, base, strings.repeat("7 ", 200000))?
    print("  a body of 400000 bytes: " + big)
    cc.close()
    match sum(cc, base, "1") {
        Ok(_)  => print("  a request on a closed connection")
        Err(e) => print("  " + e.message())
    }
    // The same port and handler, in HTTP/1.1.
    let plain = http.post(base + "/sum", "text/plain", "40 2")?
    print("http: " + plain.body)
    return Ok(())
}

fn main() -> Result[(), Error] {
    let ctx = context.with_cancel(context.background())
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let over = chan ()(1)
    spawn serve(l, ctx.copy(), over.copy())
    websockets(addr)?
    http2s(addr)?
    ctx.cancel()
    discard <-over
    print("server stopped")
    return Ok(())
}
