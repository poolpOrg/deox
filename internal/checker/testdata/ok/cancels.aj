// A context ends blocking I/O: an accept with no peer, a read with no
// data, a slow HTTP request, and a whole server.
import "context"
import "io"
import "http"
import "net"
import "time"

fn slow_or_quick(req: http.Request) -> http.Response {
    if req.path() == "/slow" { time.sleep(300 * time.millisecond) }
    return http.response(200, "done " + req.path())
}

fn describe(r: Result[string, io.Error]) -> string {
    return match r {
        Ok(s)  => "got " + s
        Err(e) => e.message()
    }
}

fn main() -> Result[(), Error] {
    let root = context.background()
    var l = net.listen("127.0.0.1:0")?
    l.set_stop(context.with_timeout(root, 20 * time.millisecond).done())
    let before = time.now()
    match l.accept() {
        Ok(_)  => print("accepted?")
        Err(e) => print(f"accept: {e.message()} {time.since(before) < time.second}")
    }

    var l2 = net.listen("127.0.0.1:0")?
    let ctx = context.with_cancel(root)
    let peer = net.dial_ctx(l2.addr(), ctx)?
    let srv = l2.accept()?
    ctx.cancel()
    print(f"read: {describe(peer.read(8))}")
    srv.write("late")?
    time.sleep(10 * time.millisecond)
    print(f"read: {describe(peer.read(8))}")

    let server = context.with_cancel(root)
    let l3 = net.listen("127.0.0.1:0")?
    let base = "http://" + l3.addr()
    spawn http.serve_ctx(l3, http.fn_handler(slow_or_quick), server.copy())
    print((http.get(base + "/quick")?).body)
    let short = context.with_timeout(root, 30 * time.millisecond)
    match http.get_ctx(short, base + "/slow") {
        Ok(r)  => print(r.body)
        Err(e) => print(f"slow: {e.message()} {http.is_cancelled(e)}")
    }
    print((http.get(base + "/again")?).body)
    server.cancel()
    time.sleep(20 * time.millisecond)
    match http.get(base + "/gone") {
        Ok(r)  => print(r.body)
        Err(_) => print("server gone")
    }
    return Ok(())
}
