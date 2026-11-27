import "strings"
import "sync"
import "time"

fn feed(c: own Conn, over: own sync.AtomicInt) {
    while over.load() == 0 {
        c.write("x") or return
        time.sleep(20 * time.microsecond)
    }
}

fn kick_often(kick: own chan (), over: own sync.AtomicInt) {
    while over.load() == 0 {
        select {
            case kick <- (): { }
            default:         { }
        }
        time.sleep(20 * time.microsecond)
    }
}

fn read_kicked(c: own Conn, kick: own chan (), over: own sync.AtomicInt, tally: own chan (size, int)) {
    mut conn = c
    conn.set_stop(kick)
    mut got: size = 0
    mut kicked = 0
    while over.load() == 0 {
        match conn.read(4096) {
            Ok(piece) => got += piece.len()
            Err(_)    => kicked += 1
        }
    }
    tally <- (got, kicked)
}

// A read is ended by its stop channel again and again while its
// descriptor keeps becoming ready: the poller must never look at the
// record of a wait that has returned. Before the poller found waits
// through its table of descriptors this ended in a fault within a
// second or two.
@test fn a_stop_and_readiness_at_the_same_moment() -> Result[(), Error] {
    let l = listen("127.0.0.1:0")?
    let over = sync.atomic(0)
    let tally = chan (size, int)(8)
    for _ in 0..8 {
        let far = dial(l.addr())?
        let near = l.accept()?
        let kick = chan ()(1)
        spawn feed(far, over.copy())
        spawn kick_often(kick.copy(), over.copy())
        spawn read_kicked(near, kick, over.copy(), tally.copy())
    }
    time.sleep(time.second)
    over.store(1)
    mut got: size = 0
    mut kicked = 0
    for _ in 0..8 {
        let (g, k) = (<-tally) or (size(0), 0)
        got += g
        kicked += k
    }
    assert(got > 0, "nothing was read")
    assert(kicked > 0, "no read was ended by its stop channel")
    return Ok(())
}

fn read_some(c: own ref Conn, got: own chan string) {
    got <- (c.read(10) or "error")
}

fn write_much(c: own ref Conn, done: own chan bool) {
    // More than the socket's buffers hold: the write parks.
    match c.write(strings.repeat("w", 8 << 20)) {
        Ok(_)  => done <- true
        Err(_) => done <- false
    }
}

fn drain(c: own Conn, want: size) {
    mut left = want
    while left > 0 {
        let piece = c.read(65536) or return
        if piece.len() == 0 || piece.len() >= left { break }
        left -= piece.len()
    }
    // Held until the writer has seen its write through.
    time.sleep(50 * time.millisecond)
}

// One task waits to read a connection while another waits to write
// it: each is woken by its own event. With one registration per
// descriptor the writer's wait took the reader's place, and the
// reader slept through the byte it waited for.
@test fn a_reader_and_a_writer_wait_on_one_connection() -> Result[(), Error] {
    let l = listen("127.0.0.1:0")?
    let far = dial(l.addr())?
    let near = ref l.accept()?
    let got = chan string(1)
    let done = chan bool(1)
    spawn read_some(near.copy(), got.copy())
    time.sleep(20 * time.millisecond)
    spawn write_much(near.copy(), done.copy())
    time.sleep(100 * time.millisecond)
    select {
        case <-done: panic("8 MiB went into the buffers of a peer that reads nothing")
        default:     { }
    }
    // The far end sends and reads nothing: the reader wakes, the
    // writer waits on.
    far.write("x")?
    select {
        case s := <-got:
            assert((s or "?") == "x", "the reader read something else")
        case <-time.after(5 * time.second):
            panic("the reader is still parked: the writer's wait replaced its own")
    }
    select {
        case <-done: panic("the write ended with the read")
        default:     { }
    }
    // And the writer is woken in its turn once the peer reads.
    spawn drain(far, 8 << 20)
    select {
        case ok := <-done:
            assert(ok or false, "the write failed")
        case <-time.after(10 * time.second):
            panic("the writer is still parked")
    }
    return Ok(())
}

fn accept_one(l: own ref Listener, got: own chan bool) {
    match l.accept() {
        Ok(_)  => got <- true
        Err(_) => got <- false
    }
}

// Several tasks may wait on one descriptor in the same direction: all
// are woken when it is ready and each tries again, so every
// connection finds an accept, whichever task that is.
@test fn four_tasks_accept_on_one_listener() -> Result[(), Error] {
    let l = ref listen("127.0.0.1:0")?
    let got = chan bool(4)
    for _ in 0..4 { spawn accept_one(l.copy(), got.copy()) }
    time.sleep(20 * time.millisecond)
    mut peers = List[Conn]()
    for i in 0..4 {
        peers.push(dial(l.addr())?)
        select {
            case ok := <-got:
                assert(ok or false, "an accept failed")
            case <-time.after(5 * time.second):
                panic(f"connection {i} was not accepted: a task waiting on the listener was not woken")
        }
    }
    return Ok(())
}
