// A small HTTP server and a client for it, in one program. Each
// connection is a task; the hit counter is a task of its own that
// answers over channels, which is how shared state crosses tasks here.
import "io"
import "net"
import "strings"

enum Msg {
    Hit
    Get(chan int)
}

fn stats(inbox: own chan Msg) {
    var hits = 0
    loop {
        let m = <-inbox or break
        match m {
            Hit        => { hits += 1 }
            Get(reply) => { reply <- hits }
        }
    }
}

fn read_request(conn: net.Conn) -> Result[string, io.Error] {
    var req = ""
    loop {
        let chunk = conn.read(1024)?
        if chunk.len() == 0 { break }
        req = req + chunk
        if strings.contains(req, "\r\n\r\n") { break }
    }
    return Ok(req)
}

fn respond(conn: net.Conn, status: string, body: string) {
    discard conn.write(f"HTTP/1.0 {status}\r\nContent-Length: {body.len()}\r\nContent-Type: text/plain\r\n\r\n{body}")
}

fn handle(conn: own net.Conn, inbox: own chan Msg) {
    let req = read_request(conn) or return
    var words = strings.fields(req)
    let method = words.next() or return
    let path = words.next() or return
    inbox <- Msg.Hit
    if method != "GET" {
        respond(conn, "405 Method Not Allowed", "only GET")
        return
    }
    if path == "/" {
        respond(conn, "200 OK", "hello from aljunalang")
    } else if strings.starts_with(path, "/echo/") {
        respond(conn, "200 OK", path[6..])
    } else if path == "/stats" {
        let reply = chan int(1)
        inbox <- Msg.Get(reply.copy())
        let n = <-reply or 0
        respond(conn, "200 OK", f"{n}")
    } else {
        respond(conn, "404 Not Found", "not found")
    }
}

fn serve(l: own net.Listener, inbox: own chan Msg) {
    loop {
        let conn = l.accept() or break
        let ib = inbox.copy()
        spawn handle(conn, ib)
    }
}

fn get(addr: string, path: string) -> Result[string, io.Error] {
    let c = net.dial(addr)?
    c.write(f"GET {path} HTTP/1.0\r\nHost: localhost\r\n\r\n")?
    var resp = ""
    loop {
        let chunk = c.read(4096)?
        if chunk.len() == 0 { break }
        resp = resp + chunk
    }
    let body = match strings.index(resp, "\r\n\r\n") {
        Some(i) => resp[i + 4..].copy()
        None    => resp.copy()
    }
    return Ok(body)
}

fn main() -> Result[(), Error] {
    let inbox = chan Msg(64)
    let stats_inbox = inbox.copy()
    spawn stats(stats_inbox)

    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let serve_inbox = inbox.copy()
    spawn serve(l, serve_inbox)

    for path in ["/", "/echo/ping", "/nope", "/stats"] {
        let body = get(addr, path)?
        print(body)
    }
    return Ok(())
}
