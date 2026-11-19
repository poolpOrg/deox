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
    var conn = c
    conn.set_stop(kick)
    var got: size = 0
    var kicked = 0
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
    var got: size = 0
    var kicked = 0
    for _ in 0..8 {
        let (g, k) = (<-tally) or (size(0), 0)
        got += g
        kicked += k
    }
    assert(got > 0, "nothing was read")
    assert(kicked > 0, "no read was ended by its stop channel")
    return Ok(())
}
