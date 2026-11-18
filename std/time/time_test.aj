@test fn sleep_parks_and_wakes() {
    let t0 = now()
    sleep(15 * millisecond)
    let elapsed = since(t0)
    assert(elapsed >= 15 * millisecond, f"slept only {elapsed}")
    assert(elapsed < second, f"slept {elapsed}")
}

@test fn clocks_advance() {
    let a = now()
    let b = now()
    assert(b >= a, "monotonic")
    assert(unix_nanos() > 1600000000000000000, "wall clock is after 2020")
    assert(unix() > 1600000000, "seconds too")
}

@test fn durations_format_and_convert() {
    assert(f"{1500 * millisecond}" == "1.5s", f"{1500 * millisecond}")
    assert(f"{20 * millisecond}" == "20ms" && f"{Duration(1500)}" == "1.5us" && f"{Duration(7)}" == "7ns", "smaller units")
    assert(f"{2 * minute}" == "120s" && f"{Duration(0 - 3000000)}" == "-3ms", "minutes and negatives")
    assert((2 * second).millis() == 2000 && (500 * millisecond).seconds() == 0.5, "conversions")
    assert(hour == 60 * minute && minute == 60 * second, "constants agree")
}

@test fn after_times_out_a_select() {
    let slow = chan int(1)
    var timed_out = false
    select {
        case v := <-slow: panic(f"nothing was sent, got {v or -1}")
        case <-after(10 * millisecond): timed_out = true
    }
    assert(timed_out, "the timeout arm fired")
    let t0 = now()
    let _ = <-after(5 * millisecond)
    assert(since(t0) >= 5 * millisecond, "after waits its duration")
}

@test fn tickers_tick_and_stop() {
    let t = tick(2 * millisecond)
    var n = 0
    while n < 3 {
        let _ = <-t.c or break
        n += 1
    }
    t.stop()
    assert(n == 3, "three ticks")
}
