import "http"
import "net"
import "strings"
import "time"

// A server whose connections write without end on /flood and neither
// read nor write on /mute; how each ended is sent to seen.
struct Stubborn : http.Handler {
    seen: chan string
}

fn (h: Stubborn) handle(req: http.Request) -> http.Response {
    mut o = options()
    o.write_timeout = 40 * time.millisecond
    let (resp, pending) = match accept(req, o) {
        Ok(agreed) => agreed
        Err(e)     => return e.response()
    }
    if req.path() == "/flood" {
        spawn flood(pending, h.seen.copy())
    } else {
        spawn mute(pending, h.seen.copy())
    }
    return resp
}

fn flood(p: own Pending, seen: own chan string) {
    let c = p.wait() or return
    let block = strings.repeat("f", 1 << 20)
    let started = time.now()
    for _ in 0..4096 {
        match c.write_binary(block) {
            Ok(_)  => { }
            Err(e) => {
                seen <- f"write failed after less than 5s: {time.since(started) < 5 * time.second}: {e.message()}"
                return
            }
        }
    }
    seen <- "wrote 4 GiB to nobody"
}

fn mute(p: own Pending, seen: own chan string) {
    let c = p.wait() or return
    // Holds the connection, unread, until the test is over.
    discard <-seen
    discard c.subprotocol()
}

fn serve_stubborn(l: own net.Listener, seen: own chan string) {
    discard http.serve(l, Stubborn{ seen: seen })
}

@test fn a_peer_that_stops_reading_is_dropped() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let seen = chan string(1)
    spawn serve_stubborn(l, seen.copy())
    // The client connects and reads nothing: the server's writes fill
    // the buffers between them, and its write timeout ends the wait.
    let c = dial(f"ws://{addr}/flood", options())?
    let end = <-seen or "?"
    assert(strings.starts_with(end, "write failed after less than 5s: true: websocket: "), end)
    discard c.subprotocol()
    return Ok(())
}

@test fn close_does_not_wait_for_ever() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let held = chan string()
    spawn serve_stubborn(l, held.copy())
    mut o = options()
    o.close_timeout = 40 * time.millisecond
    let c = dial(f"ws://{addr}/mute", o)?
    let started = time.now()
    match c.close(normal, "anyone there") {
        Ok(_)  => panic("a closing handshake with a peer that does not read")
        Err(e) => assert(e.message() == "websocket: timeout", e.message())
    }
    assert(time.since(started) < 5 * time.second, "the wait for the peer's close frame is bounded")
    close(held)
    return Ok(())
}
