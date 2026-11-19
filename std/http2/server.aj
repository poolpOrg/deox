// The server's end: one task per connection does all of its reading
// and writing and runs the machine of conn.aj, and starts a task per
// request for the handler.
//
// The connection's task waits in one place, a read of the stream,
// for the peer and for its handlers at once: the read watches the
// Watch's reading() channel, which a handler nudges when its response
// is ready and which the end of the Watch, a deadline or the server's
// stop, nudges too. A write watches stop() alone, so nothing but the
// end cuts one short.

import "context"
import "http"
import "io"
import "log"
import "net"
import "time"

// One request in a task of its own. gone closes when the connection
// is, and nobody waits for the response any more. The connection's
// task is in a read: the nudge ends it.
fn run_handler[H: http.Handler](h: own H, id: u32, req: own http.Request, results: own chan (u32, http.Response), gone: own chan (), w: own http.Watch) {
    let resp = h.handle(req)
    select {
        case results <- (id, resp): w.nudge()
        case <-gone:                { }
    }
}

// Reads what the peer sends, waiting for it until wake receives: 1
// when there was something, 0 when the wait was ended, -1 when the
// connection is of no more use.
fn look[S: http.Stream](s: inout S, c: inout Core, wake: chan ()) -> int {
    s.set_stop(wake)
    return match s.read(65536) {
        Ok(chunk) => {
            if chunk.len() == 0 { return -1 }
            c.now = time.now()
            c.feed(chunk)
            1
        }
        Err(e)    => match e {
            Cancelled => 0
            _         => -1
        }
    }
}

// How often a connection that is winding down looks at its clocks.
let wind_down_tick: time.Duration = 50 * time.millisecond

// The clock of a connection that is winding down: its Watch is over
// and keeps no deadline any more, and what is still due, the end of
// the patience for its last requests, is looked at on each nudge.
fn wind_down(w: own http.Watch, gone: own chan ()) {
    loop {
        select {
            case <-gone:
                return
            case <-time.after(wind_down_tick):
                w.nudge()
        }
    }
}

/// Serves one connection that speaks HTTP/2 with h, each request in
/// a task of its own on a copy of the handler, until the peer is done
/// or goes wrong, the connection has been without a request for the
/// server's header timeout, or the server stops; then the stream is
/// closed. A deadline that passes, a request's body timeout or a
/// response's write timeout, is answered on its stream and ends the
/// connection once the other requests in progress are done, as the
/// server's stop does. The stream must already watch w.stop(). first
/// is what was read from it before it was known to speak HTTP/2, the
/// client's preface or the start of it. https calls this for a
/// connection that agreed on "h2"; serve does for one that opens with
/// the preface.
pub fn (cfg: Server) serve_conn[S: http.Stream, H: http.Handler + shareable + copyable](stream: own S, h: H, w: own http.Watch, first: string) {
    var s = stream
    var c = new_core(true, cfg)
    let results = chan (u32, http.Response)(16)
    let gone = chan ()(1)
    let wake = w.reading()
    let patience = if cfg.http.write_timeout > time.Duration(0) { cfg.http.write_timeout } else { 30 * time.second }
    c.start()
    if first.len() > 0 { c.feed(first) }
    // How many handlers run; whether the Watch is over, by a deadline
    // or the server's stop, after which it keeps no deadline; and
    // whether the task that keeps time from then on has been started.
    var running: size = 0
    var winding_down = false
    var ticking = false
    loop {
        c.now = time.now()
        // Whether the Watch is over is a look, not a wait.
        if !winding_down && !w.arm(time.Duration(0)) { winding_down = true }
        loop {
            select {
                case r := <-results:
                    let (id, resp) = r or break
                    running -= 1
                    c.respond(id, resp)
                default:
                    break
            }
        }
        while let Some((id, req)) = c.ready.pop_front() {
            running += 1
            spawn run_handler(h.copy(), id, req, results.copy(), gone.copy(), w.copy())
        }
        if c.has_output() {
            let data = c.take_output()
            let armed = !winding_down && w.arm(cfg.http.write_timeout)
            s.set_stop(w.stop())
            let sent = s.write(data)
            if armed && !w.disarm() { winding_down = true }
            match sent {
                Ok(_)  => { }
                Err(_) => break
            }
            c.pump()
        }
        if c.finished() && !c.has_output() { break }
        if c.has_output() || c.ready.len() > 0 { continue }
        if winding_down {
            c.now = time.now()
            c.tick()
            c.shutdown(c.now + patience.nanos())
            if c.finished() || c.has_output() { continue }
            if !ticking {
                ticking = true
                spawn wind_down(w.copy(), gone.copy())
            }
            // The peer, a handler's response, or the next tick.
            if look(&s, &c, wake) < 0 { break }
            continue
        }
        if running > 0 {
            // The peer, a handler's response, or the server's stop.
            if look(&s, &c, wake) < 0 { break }
            continue
        }
        // Nothing runs and nothing waits to be written: the next thing
        // is the peer's, or time's.
        if !w.arm(c.patience()) {
            winding_down = true
            continue
        }
        let seen = look(&s, &c, wake)
        if !w.disarm() { winding_down = true }
        if seen < 0 { break }
    }
    close(gone)
    w.finish()
    hang_up(s)
}

// Closes a stream this side has said its last word on. What the peer
// sent and nobody read is taken off the socket first, until the peer
// closes or for half a second: the system answers a close over unread
// bytes with a reset, and a reset can overtake the GOAWAY that says
// why.
fn hang_up[S: http.Stream](stream: own S) {
    var s = stream
    s.set_stop(time.after(500 * time.millisecond))
    var taken: size = 0
    while taken <= 1048576 {
        let piece = s.read(65536) or break
        if piece.len() == 0 { break }
        taken += piece.len()
    }
    s.close()
}

// ---------------------------------------------------------------------------
// Cleartext

// A stream with some of its bytes already read: they are read again
// first.
struct Replay[S: http.Stream] {
    first: string
    inner: S
}

fn (r: inout Replay[S]) read(max: size) -> Result[string, io.Error] {
    if max == 0 { return Ok("") }
    if r.first.len() > 0 {
        let n = if max < r.first.len() { max } else { r.first.len() }
        let out = r.first[..n].copy()
        r.first = r.first[n..].copy()
        return Ok(out)
    }
    return r.inner.read(max)
}

fn (r: inout Replay[S]) write(data: string) -> Result[(), io.Error] {
    return r.inner.write(data)
}

fn (r: inout Replay[S]) set_stop(stop: chan ()) {
    r.inner.set_stop(stop)
}

fn (r: own Replay[S]) close() {
    let Replay{ first: _, inner } = r
    inner.close()
}

// One cleartext connection: HTTP/2 when it opens with the preface,
// HTTP/1.1 otherwise.
fn cleartext[H: http.Handler + shareable + copyable](conn: own net.Conn, h: own H, cfg: own Server, w: own http.Watch) {
    var c = conn
    c.set_stop(w.stop())
    // Enough of the first bytes to tell, within the time a request's
    // head has.
    var first = ""
    var is_h2 = true
    if !w.arm(cfg.http.header_timeout) { return }
    while first.len() < preface.len() {
        let piece = c.read(preface.len() - first.len()) or ""
        if piece.len() == 0 { break }
        first = first + piece
        if first != preface[..first.len()] {
            is_h2 = false
            break
        }
    }
    if !w.disarm() || first.len() == 0 {
        w.finish()
        return
    }
    if is_h2 && first.len() == preface.len() {
        cfg.serve_conn(c, h, w, first)
    } else {
        cfg.http.serve_conn(Replay[net.Conn]{ first: first, inner: c }, h, w)
    }
}

/// Accepts cleartext connections until accept fails for good, and
/// serves each with a copy of the handler: as HTTP/2 when the client
/// starts with the HTTP/2 preface ("prior knowledge": there is no
/// upgrade from HTTP/1.1), as http serves it otherwise. A temporary
/// failure of accept is logged and waited out, as http's serve does.
pub fn (cfg: Server) serve[H: http.Handler + shareable + copyable](l: own net.Listener, h: own H) -> Result[(), http.Error] {
    let keeper = cfg.http.keeper()
    var pause = time.Duration(0)
    loop {
        let conn = match l.accept() {
            Ok(c)  => c
            Err(e) => {
                if e.is_temporary() {
                    pause = net.retry_pause(pause)
                    log.warn(f"http2: accept: {e.message()}; trying again in {pause.format()}")
                    time.sleep(pause)
                    continue
                }
                keeper.stop()
                return Err(http.Error.Io(err: e))
            }
        }
        pause = time.Duration(0)
        spawn cleartext(conn, h.copy(), cfg.copy(), keeper.watch())
    }
}

/// serve until ctx is done: accept stops, every connection is told
/// that the server is going away, and its requests in progress have
/// the time of a write to end. Returns Ok then.
pub fn (cfg: Server) serve_ctx[H: http.Handler + shareable + copyable](l: own net.Listener, h: own H, ctx: own context.Context) -> Result[(), http.Error] {
    var stopping = l
    stopping.set_stop(ctx.done())
    return match cfg.serve(stopping, h) {
        Ok(_)  => Ok(())
        Err(e) => if http.is_cancelled(e) { Ok(()) } else { Err(e) }
    }
}

/// serve with the settings of server().
pub fn serve[H: http.Handler + shareable + copyable](l: own net.Listener, h: own H) -> Result[(), http.Error] {
    return server().serve(l, h)
}
