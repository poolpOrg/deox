// An HTTP server and a client for it, in one program. The server hands
// each request to a copy of the handler, so the hit counter lives in a
// task of its own that answers over channels: that is how shared state
// crosses tasks here.
import "http"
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

struct Site : http.Handler {
    inbox: chan Msg
}

fn (s: Site) handle(req: http.Request) -> http.Response {
    s.inbox <- Msg.Hit
    let p = req.path()
    if req.method == "POST" {
        return http.response(200, strings.to_upper(req.body))
    }
    if p == "/" {
        return http.response(200, "hello from aljunalang")
    }
    if strings.starts_with(p, "/echo/") {
        return http.response(200, p[6..])
    }
    if p == "/stats" {
        let reply = chan int(1)
        s.inbox <- Msg.Get(reply.copy())
        return http.response(200, f"{<-reply or 0}")
    }
    return http.response(404, "not found")
}

fn main() -> Result[(), Error] {
    let inbox = chan Msg(64)
    spawn stats(inbox.copy())
    let l = net.listen("127.0.0.1:0")?
    let base = "http://" + l.addr()
    spawn http.serve(l, Site{ inbox: inbox.copy() })

    for path in ["/", "/echo/ping", "/nope", "/stats"] {
        let r = http.get(base + path)?
        print(f"{r.status} {r.reason}: {r.body}")
    }
    let r = http.post(base + "/shout", "text/plain", "quiet words")?
    print(f"{r.status} {r.reason}: {r.body} ({r.headers.get("content-type") or "?"})")
    return Ok(())
}
