import "context"
import "io"
import "net"
import "strings"
import "sync"
import "time"

// A handler that takes the connection over on /take and answers in
// capitals from then on; "bye" ends it from this side.
struct Taker : Handler { }

fn (t: Taker) handle(req: Request) -> Response {
    if req.path() != "/take" { return response(200, "plain") }
    mut resp = response(101, "")
    resp.headers.set("Upgrade", "shout")
    resp.headers.set("Connection", "Upgrade")
    spawn shout(resp.take_over())
    return resp
}

fn shout(t: own Taking) {
    let raw = t.wait() or return
    let never = chan ()()
    loop {
        let piece = raw.recv(never) or break
        if piece.len() == 0 || piece == "bye" { break }
        raw.send(strings.to_upper(piece), never) or break
    }
    raw.close()
}

// Reads until the stream holds n bytes more, or ends.
fn read_n(c: net.Conn, n: size) -> string {
    mut got = ""
    while got.len() < n {
        let piece = c.read(n - got.len()) or break
        if piece.len() == 0 { break }
        got = got + piece
    }
    return got
}

fn serve_then_tell(l: own net.Listener, ctx: own context.Context, over: own chan ()) {
    discard serve_ctx(l, Taker{}, ctx)
    over <- ()
}

@test fn a_handler_takes_the_connection_over() -> Result[(), Error] {
    let ctx = context.with_cancel(context.background())
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let over = chan ()(1)
    spawn serve_then_tell(l, ctx.copy(), over.copy())

    // An ordinary request first, on the same connection: taking over
    // is one response's doing, not the connection's.
    let c = net.dial(addr)?
    c.write("GET / HTTP/1.1\r\nHost: h\r\n\r\n")?
    let plain = "HTTP/1.1 200 OK\r\nContent-Length: 5\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nplain"
    assert(read_n(c, plain.len()) == plain, "a request before the takeover")
    // What follows the request in the same segment is the other
    // protocol's already, and is not lost.
    c.write("GET /take HTTP/1.1\r\nHost: h\r\nConnection: close\r\n\r\nearly")?
    let switched = "HTTP/1.1 101 Switching Protocols\r\nUpgrade: shout\r\nConnection: Upgrade\r\n\r\n"
    assert(read_n(c, switched.len()) == switched, "the 101, without a length and with its own Connection")
    assert(read_n(c, 5) == "EARLY", "bytes sent with the request")
    c.write("more")?
    assert(read_n(c, 4) == "MORE", "bytes sent after it")
    c.write("bye")?
    assert(c.read(10)? == "", "the handler's side closes the connection")

    // The server's stop ends a connection that was taken over.
    let d = net.dial(addr)?
    d.write("GET /take HTTP/1.1\r\nHost: h\r\n\r\nx")?
    assert(read_n(d, switched.len() + 1) == switched + "X", "a second takeover")
    ctx.cancel()
    discard <-over
    assert(d.read(10)? == "", "closed when the server stops")
    return Ok(())
}

@test fn a_stream_that_cannot_be_taken_answers_500() {
    let srv = server()
    let keeper = srv.keeper()
    mut resp = response(101, "")
    let taking = resp.take_over()
    assert(resp.wants_take_over(), "asked")
    assert(resp.refuse_take_over() && !resp.wants_take_over() && !resp.refuse_take_over(), "refused once")
    match taking.wait() {
        Some(_) => panic("a connection out of nowhere")
        None    => { }
    }
    let one = Scripted{ answer: "GET /take HTTP/1.1\r\nHost: h\r\n\r\n", pos: 0, asked: "" }
    let served = srv.serve_stream(one, Taker{}, keeper.watch())
    assert(strings.starts_with(served.asked, "HTTP/1.1 500 "), served.asked)
    keeper.stop()
}

// The far end of a Raw in a test: answers every piece with its length.
fn count_back(conn: own net.Conn, n: int) {
    for _ in 0..n {
        let piece = conn.read(65536) or return
        if piece.len() == 0 { return }
        conn.write(f"{piece.len()};") or return
    }
}

fn accept_one(l: own net.Listener, far: own chan net.Conn) {
    far <- (l.accept() or return)
}

fn recv_once(r: own Raw, stop: own chan (), out: own chan string) {
    out <- match r.recv(stop) {
        Ok(piece) => "got " + piece
        Err(e)    => e.message()
    }
}

fn send_many(r: own Raw, word: own string, wg: own sync.WaitGroup) {
    for _ in 0..20 { discard r.send(word, chan ()()) }
    wg.done()
}

@test fn one_task_receives_while_others_send() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let far = chan net.Conn(1)
    spawn accept_one(l, far.copy())
    let near = take(net.dial(addr)?, "first")
    let peer = <-far or panic("no connection")
    let never = chan ()()
    assert(near.recv(never)? == "first", "what was read before comes first")

    // A recv that waits does not hold up a send, and a stop ends it
    // without losing anything.
    let stop = chan ()(1)
    let parked = chan string(1)
    spawn recv_once(near.copy(), stop.copy(), parked.copy())
    near.send("ping", never)?
    assert(peer.read(10)? == "ping", "a send while a recv waits")
    stop <- ()
    assert((<-parked or "?") == "cancelled", "the stop ends the recv")
    peer.write("late")?
    assert(near.recv(never)? == "late", "and the next one has the bytes")

    // Senders from several tasks: each piece arrives whole.
    let wg = sync.wait_group()
    wg.add(4)
    for i in 0..4 {
        let word = strings.repeat(f"{i}", 1000)
        spawn send_many(near.copy(), word, wg.copy())
    }
    mut seen = strbuf()
    while seen.len() < 80000 {
        let piece = peer.read(65536)?
        assert(piece.len() > 0, "the stream ended early")
        seen.push(piece)
    }
    wg.wait()
    let all = seen.into_string()
    for k in 0..80 {
        let piece = all[k * 1000..(k + 1) * 1000]
        assert(piece == strings.repeat(piece[..1], 1000), "a piece cut by another")
    }

    // A send that cannot finish is given up with the connection.
    spawn count_back(peer, 1)
    near.send("abc", never)?
    assert(near.recv(never)? == "3;", "the far end answers")
    let late = chan ()(1)
    close(late)
    let big = strings.repeat("z", 8 << 20)
    match near.send(big, late) {
        Ok(_)  => { }
        Err(e) => assert(e.message() == "cancelled" || e.message() == io.describe(32), e.message())
    }
    near.close()
    near.close()
    discard <-near.done()
    assert(near.recv(never)? == "", "nothing after the close")
    match near.send("x", never) {
        Ok(_)  => panic("sent on a closed connection")
        Err(e) => assert(e.message() == io.describe(32), e.message())
    }
    return Ok(())
}

// What the peer sends after a silence is passed on as it arrives: the
// task behind a Raw waits in a read, where it once looked at the
// stream now and then, less often the longer nothing had happened,
// and answered up to an eighth of the silence late.
@test fn what_comes_after_a_silence_is_read_at_once() -> Result[(), Error] {
    let ctx = context.with_cancel(context.background())
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let over = chan ()(1)
    spawn serve_then_tell(l, ctx.copy(), over.copy())
    let c = net.dial(addr)?
    c.write("GET /take HTTP/1.1\r\nHost: h\r\n\r\nx")?
    let switched = "HTTP/1.1 101 Switching Protocols\r\nUpgrade: shout\r\nConnection: Upgrade\r\n\r\n"
    assert(read_n(c, switched.len() + 1) == switched + "X", "the takeover")
    mut prompt = 0
    mut slowest = time.Duration(0)
    for _ in 0..5 {
        time.sleep(400 * time.millisecond)
        let before = time.now()
        c.write("ping")?
        assert(read_n(c, 4) == "PING", "the answer")
        let took = time.since(before)
        if took < 25 * time.millisecond { prompt += 1 }
        if took > slowest { slowest = took }
    }
    // A machine that is busy may be late once or twice, and one whose
    // threads have slept for 400 ms takes its time to wake four of
    // them in turn (20 ms on a shared macOS runner, where 5 ms was
    // asked for at first); a task that looks every 50 ms is late more
    // often than not.
    assert(prompt >= 3, f"{5 - prompt} of 5 answers after 400 ms of silence took 25 ms or more, the slowest {slowest.format()}")
    ctx.cancel()
    discard <-over
    return Ok(())
}
