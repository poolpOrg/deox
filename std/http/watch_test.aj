import "io"
import "net"
import "time"

@test fn a_watch_keeps_a_deadline_for_another_protocol() {
    var srv = server()
    srv.header_timeout = 40 * time.millisecond
    let keeper = srv.keeper()
    // Armed and disarmed in time, any number of times.
    let w = keeper.watch()
    assert(w.arm(time.second) && w.disarm() && w.arm(time.second) && w.disarm(), "a deadline that is met")
    assert(w.arm(time.Duration(0)) && !w.timed_out(), "no deadline at all")
    // One that passes closes the channel and ends the connection.
    assert(w.arm(20 * time.millisecond), "armed")
    discard <-w.stop()
    assert(!w.disarm() && w.timed_out() && !w.arm(time.second), "over once its deadline has passed")
    // One that is finished is over without having timed out, and the
    // server's stop ends the rest.
    let done = keeper.watch()
    done.finish()
    done.finish()
    assert(!done.arm(time.second) && !done.timed_out(), "finished")
    let open = keeper.watch()
    keeper.stop()
    discard <-open.stop()
    assert(!open.arm(time.second) && !open.timed_out(), "stopped with its server")
}

fn nudge_soon(w: own Watch) {
    time.sleep(20 * time.millisecond)
    w.nudge()
}

fn ended(r: Result[string, io.Error]) -> bool {
    return match r {
        Ok(_)  => false
        Err(e) => match e {
            Cancelled => true
            _         => false
        }
    }
}

@test fn a_nudge_ends_a_read_and_not_the_connection() -> Result[(), Error] {
    var srv = server()
    srv.header_timeout = 40 * time.millisecond
    let keeper = srv.keeper()
    let w = keeper.watch()
    let l = net.listen("127.0.0.1:0")?
    let far = net.dial(l.addr())?
    var near = l.accept()?
    near.set_stop(w.reading())
    // A task with something to say ends the read; the connection and
    // its deadlines are as they were.
    spawn nudge_soon(w.copy())
    assert(ended(near.read(16)), "the nudge ended the read")
    assert(w.arm(time.second) && w.disarm(), "the connection is not over")
    // A nudge with no read waiting ends the next one, once.
    w.nudge()
    w.nudge()
    assert(ended(near.read(16)), "the nudge was kept for the next read")
    far.write("x")?
    assert(near.read(16)? == "x", "and for that one only")
    // A deadline that passes ends a read on this channel too, and
    // then the connection is over.
    assert(w.arm(20 * time.millisecond), "armed")
    assert(ended(near.read(16)), "the deadline ended the read")
    assert(!w.disarm() && w.timed_out(), "over")
    w.nudge()
    keeper.stop()
    return Ok(())
}
