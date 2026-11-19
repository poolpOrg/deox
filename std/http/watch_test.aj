import "time"

@test fn the_next_look_comes_later_the_longer_nothing_happens() {
    assert(look_again(time.Duration(0)) == 50 * time.microsecond, "at once after something happened")
    assert(look_again(100 * time.microsecond) == 50 * time.microsecond, "never sooner than 50 microseconds")
    assert(look_again(8 * time.millisecond) == time.millisecond, "an eighth of the quiet")
    assert(look_again(time.second) == 125 * time.millisecond, "an eighth of a second")
    assert(look_again(time.minute) == 250 * time.millisecond, "never later than a quarter of a second")
}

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
