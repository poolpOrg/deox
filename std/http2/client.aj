// The client's end: a connection that any number of tasks send
// requests over, each on a stream of its own.

import "http"
import "io"
import "sync"
import "time"

// One request on its way to the connection's task, and where its
// outcome goes. gone is set when the caller has stopped waiting.
struct Call {
    req: http.Request
    reply: chan Result[http.Response, Error]
    gone: sync.AtomicInt
    // How many times the server refused it a stream.
    refused: int
}

/// A client's HTTP/2 connection. It copies and crosses tasks, and
/// every copy is the same connection: any number of tasks may send at
/// once, each request on a stream of its own, as many at a time as
/// the server allows and the rest in turn. One task, started by
/// connect, owns the stream.
///
/// That task waits in a read of the stream, which a request to send
/// ends: a response is passed on as it arrives.
pub struct ClientConn {
    calls: chan Call
    // Ends the task's read of the stream: a call, a caller that gave
    // up, a close, the clock.
    nudge: chan ()
    // Closed when a write has waited too long: the write's stop.
    abort: chan ()
    // Closed when the task is gone.
    gone: chan ()
    // 0 while requests may be sent; 1 once the server is going away or
    // the connection is over.
    spent: sync.AtomicInt
    cancels: sync.AtomicInt
    closing: sync.AtomicInt
    // When the write in progress began, 0 for none.
    writing: sync.AtomicInt
}

/// Starts HTTP/2 on a stream that is connected to a server which
/// speaks it: one that agreed on "h2" by ALPN, or a cleartext server
/// known to take the preface. The task behind the connection owns the
/// stream and closes it when the connection ends: on close(), when
/// the server goes away, or after cfg.idle_timeout without a request.
pub fn connect[S: http.Stream + shareable](stream: own S, cfg: Client) -> ClientConn {
    let cc = ClientConn{
        calls: chan Call(16),
        nudge: chan ()(1),
        abort: chan ()(1),
        gone: chan ()(1),
        spent: sync.atomic(0),
        cancels: sync.atomic(0),
        closing: sync.atomic(0),
        writing: sync.atomic(0),
    }
    if cfg.write_timeout > time.Duration(0) || cfg.idle_timeout > time.Duration(0) { spawn guard(cc.copy(), cfg.write_timeout, cfg.idle_timeout) }
    spawn client_task(stream, cc.copy(), cfg.copy())
    return cc
}

// The connection's clock: ends a write that the server has not taken
// for limit, and has the task look at how long it has been idle, which
// it cannot from inside a read. Either may be zero, for no limit.
fn guard(cc: own ClientConn, limit: time.Duration, idle: time.Duration) {
    var least = limit
    if idle > time.Duration(0) && (least <= time.Duration(0) || idle < least) { least = idle }
    var tick = time.nanoseconds(least.nanos() / 4)
    if tick < 5 * time.millisecond { tick = 5 * time.millisecond }
    if tick > 2 * time.second { tick = 2 * time.second }
    var aborted = false
    loop {
        time.sleep(tick)
        if cc.spent.load() == 2 { return }
        let since = cc.writing.load()
        if !aborted && limit > time.Duration(0) && since != 0 && time.now() - since > limit.nanos() {
            close(cc.abort)
            aborted = true
        }
        if idle > time.Duration(0) { cc.wake() }
    }
}

fn (cc: ClientConn) wake() {
    select {
        case cc.nudge <- (): { }
        default:             { }
    }
}

/// Whether a request may still be sent on the connection: the server
/// has not said it is going away, and the connection is not over. A
/// client that keeps connections asks before each request, and
/// connects again when the answer is no.
pub fn (cc: ClientConn) usable() -> bool {
    return cc.spent.load() == 0
}

/// Ends the connection once the requests in progress are done; new
/// ones fail with Unprocessed.
pub fn (cc: ClientConn) close() {
    discard cc.spent.compare_swap(0, 1)
    cc.closing.store(1)
    cc.wake()
}

fn cancelled() -> Error {
    return Error.Http(err: http.Error.Io(err: io.Error.Cancelled))
}

/// Sends a request and waits for its response, whole: its status,
/// headers and body, read under cfg.limits. The request is one that
/// http would send (http.Client.outgoing makes and checks it); its
/// Host header, or its URL's host, is the authority. Interim
/// responses are passed over and trailers dropped. When stop
/// receives or closes first, the stream is reset and the result is
/// http's Cancelled.
///
/// Unprocessed says that the server did not act on the request,
/// which may then be sent again on another connection: the
/// connection was going away, or ended before the request was on it.
pub fn (cc: ClientConn) send(req: http.Request, stop: chan ()) -> Result[http.Response, Error] {
    if cc.spent.load() != 0 { return Err(Error.Unprocessed) }
    let call = Call{ req: req.copy(), reply: chan Result[http.Response, Error](1), gone: sync.atomic(0), refused: 0 }
    let reply = call.reply.copy()
    let gone = call.gone.copy()
    select {
        case cc.calls <- call:
            cc.wake()
        case <-cc.gone:
            return Err(Error.Unprocessed)
        case <-stop:
            return Err(cancelled())
    }
    select {
        case outcome := <-reply:
            return outcome or Err(Error.Unprocessed)
        case <-stop:
            gone.store(1)
            discard cc.cancels.add(1)
            cc.wake()
            return Err(cancelled())
        case <-cc.gone:
            // The task answers every call it took before it goes; one
            // it never took was not sent.
            select {
                case outcome := <-reply:
                    return outcome or Err(Error.Unprocessed)
                default:
                    return Err(Error.Unprocessed)
            }
    }
}

// The task of a client's connection.
fn client_task[S: http.Stream](stream: own S, cc: own ClientConn, cfg: own Client) {
    var s = stream
    let settings = Server{ http: http.Server{ limits: cfg.limits.copy(), header_timeout: time.Duration(0), body_timeout: time.Duration(0), write_timeout: cfg.write_timeout }, limits: cfg.h2.copy() }
    var c = new_core(false, settings)
    // The calls that have a stream, by its number, and those that wait
    // for one.
    var active = Map[u32, Call]()
    var queued = Deque[Call]()
    var seen_cancels = 0
    var busy_at = time.now()
    c.start()
    loop {
        c.now = time.now()
        loop {
            select {
                case call := <-cc.calls:
                    queued.push_back(call or break)
                default:
                    break
            }
        }
        // Callers that have given up: their streams are reset.
        let cancels = cc.cancels.load()
        if cancels != seen_cancels {
            seen_cancels = cancels
            for id in active.keys() {
                if active[id].gone.load() != 0 {
                    c.cancel(id)
                    discard active.remove(id)
                }
            }
        }
        while c.can_open() {
            let call = queued.pop_front() or break
            if call.gone.load() != 0 { continue }
            match c.request(call.req) {
                Ok(id) => active.insert(id, call)
                Err(e) => call.reply <- Err(e)
            }
        }
        while let Some((id, outcome)) = c.done.pop_front() {
            var call = active.remove(id) or continue
            // A stream the server refused for having too many, as it
            // may before its settings are known, was not acted on:
            // the request takes its turn again here.
            let again = !c.goaway_recv && !c.dead && call.refused < 5 && match outcome {
                Ok(_)  => false
                Err(e) => match e {
                    Unprocessed => true
                    _           => false
                }
            }
            if again {
                call.refused += 1
                queued.push_front(call)
            } else {
                call.reply <- outcome
            }
        }
        if c.goaway_recv || c.dead { discard cc.spent.compare_swap(0, 1) }
        let busy = active.len() > 0 || queued.len() > 0
        if busy {
            busy_at = c.now
        } else if cc.closing.load() != 0 || (cfg.idle_timeout > time.Duration(0) && c.now - busy_at > cfg.idle_timeout.nanos()) {
            discard cc.spent.compare_swap(0, 1)
            c.shutdown(c.now)
        }
        if c.has_output() {
            let data = c.take_output()
            s.set_stop(cc.abort)
            cc.writing.store(time.now())
            let sent = s.write(data)
            cc.writing.store(0)
            match sent {
                Ok(_)  => { }
                Err(_) => break
            }
            c.pump()
        }
        if c.dead || (c.finished() && !busy) || (c.goaway_recv && active.len() == 0) {
            if !c.has_output() { break }
            continue
        }
        if c.has_output() || c.done.len() > 0 { continue }
        // What the server sends, or a nudge: a request, a caller that
        // gave up, a close, the clock.
        if look(&s, &c, cc.nudge) < 0 { break }
    }
    // Nothing more will be answered: every caller is told. A request
    // that never got a stream was not sent; one that did may have been
    // acted on.
    cc.spent.store(2)
    c.fail(internal_error, "the connection ended")
    while let Some((id, outcome)) = c.done.pop_front() {
        if let Some(call) = active.remove(id) { call.reply <- outcome }
    }
    for id in active.keys() {
        if let Some(call) = active.remove(id) { call.reply <- Err(Error.Closed(code: c.dead_code, what: c.dead_why.copy())) }
    }
    while let Some(call) = queued.pop_front() { call.reply <- Err(Error.Unprocessed) }
    close(cc.gone)
    hang_up(s)
}
