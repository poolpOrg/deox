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
    assert(f"{2 * minute}" == "2m" && f"{Duration(0 - 3000000)}" == "-3ms", "minutes and negatives")
    assert((2 * second).millis() == 2000 && (500 * millisecond).seconds() == 0.5, "conversions")
    assert(hour == 60 * minute && minute == 60 * second, "constants agree")
}

@test fn after_times_out_a_select() {
    let slow = chan int(1)
    var timed_out = false
    select {
        case v := <-slow:               panic(f"nothing was sent, got {v or -1}")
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

@test fn durations() {
    assert(hours(1) == 60 * minute && minutes(2) == 120 * second && seconds(3) == 3000 * millisecond, "constructors")
    assert((parse_duration("1h30m") or Duration(0)) == 90 * minute, "hours and minutes")
    assert((parse_duration("250ms") or Duration(0)) == 250 * millisecond, "milliseconds")
    assert((parse_duration("1.5s") or Duration(0)) == 1500 * millisecond, "fraction")
    assert((parse_duration("-2m") or Duration(0)) == Duration(0 - int(2 * minute)), "negative")
    assert((parse_duration("3us") or Duration(0)) == 3 * microsecond && (parse_duration("7ns") or Duration(0)) == 7 * nanosecond, "small units")
    match parse_duration("12") {
        Some(_) => panic("accepted a bare number")
        None    => { }
    }
    match parse_duration("1x") {
        Some(_) => panic("accepted a bad unit")
        None    => { }
    }
    assert(hours(2).hours() == 2.0 && minutes(90).minutes() == 90.0 && seconds(1).nanos() == 1000000000, "accessors")
}

@test fn dates_from_unix() {
    let epoch = from_unix(0)
    assert(epoch.year == 1970 && epoch.month == 1 && epoch.day == 1 && epoch.weekday() == 4, "the epoch is a Thursday")
    let leap = from_unix(951782400)
    assert(leap.year == 2000 && leap.month == 2 && leap.day == 29 && leap.yearday() == 60, "2000-02-29")
    let d = from_unix(1700000000)
    assert(d.format() == "2023-11-14T22:13:20Z" && d.weekday() == 2, "a known instant")
    assert(d.unix() == 1700000000, "round trip")
    let before = from_unix(-86400)
    assert(before.format() == "1969-12-31T00:00:00Z", "before the epoch")
    assert(is_leap(2000) && !is_leap(1900) && is_leap(2024) && days_in_month(2024, 2) == 29 && days_in_month(2023, 2) == 28, "leap years")
}

@test fn dates_formatted_and_parsed() {
    let d = datetime(2026, 11, 18, 12, 34, 56)
    assert(d.format() == "2026-11-18T12:34:56Z" && d.format_date() == "2026-11-18" && d.weekday() == 3, "format")
    let p = parse("2026-11-18T12:34:56Z") or panic("parse")
    assert(p.equals(d), "parsed equals built")
    let off = parse("2026-11-18T13:34:56.25+01:00") or panic("parse offset")
    assert(off.offset == 3600 && off.nanos == 250000000 && off.utc().hour == 12, "offset and fraction")
    assert(off.format() == "2026-11-18T13:34:56.25+01:00", "formats back the same")
    let day = parse("2024-02-29") or panic("parse date")
    assert(day.hour == 0 && day.yearday() == 60, "a date alone")
    match parse("2023-02-29") {
        Some(_) => panic("accepted an impossible day")
        None    => { }
    }
    match parse("2026-11-18T12:34:56") {
        Some(_) => panic("accepted a time with no zone")
        None    => { }
    }
    match parse("2023-13-01T00:00:00Z") {
        Some(_) => panic("accepted month 13")
        None    => { }
    }
    match parse("2023-01-01T25:00:00Z") {
        Some(_) => panic("accepted hour 25")
        None    => { }
    }
    let later = d.add(hours(36))
    assert(later.format() == "2026-11-20T00:34:56Z" && later.since(d) == hours(36), "arithmetic")
    let shown = d.in_offset(-18000)
    assert(shown.hour == 7 && shown.format() == "2026-11-18T07:34:56-05:00" && shown.equals(d), "shown in another zone")
    let now = now_utc()
    let here = now_local()
    assert(here.unix() - now.unix() <= 1 && now.unix() - here.unix() <= 1, "local and utc name the same instant")
    assert(local(1700000000).unix() == 1700000000, "local round trip")
}

@test fn duration_format() {
    assert(hours(1).format() == "1h" && (90 * minute).format() == "1h30m" && (125 * second).format() == "2m5s", "long durations")
    assert((1500 * millisecond).format() == "1.5s" && (20 * millisecond).format() == "20ms" && (7 * nanosecond).format() == "7ns", "short durations")
    assert((hours(25) + 30 * second).format() == "25h30s" && (0 - minute).format() == "-1m", "mixed and negative")
}

fn stop_after(d: Duration, stop: own chan ()) {
    sleep(d)
    close(stop)
}

@test fn a_sleep_ends_at_its_time_or_when_told() {
    let never = chan ()()
    let from = now()
    assert(sleep_or(milliseconds(20), never), "the time passed")
    assert(since(from).millis() >= 20, "and not before")
    let stop = chan ()()
    spawn stop_after(milliseconds(20), stop.copy())
    let again = now()
    assert(!sleep_or(seconds(30), stop), "the channel ended it")
    let took = since(again).millis()
    assert(took >= 20 && took < 5000, f"when it closed, not at the time ({took} ms)")
    assert(!sleep_or(seconds(30), stop), "a channel already closed ends it at once")
    let full = chan ()(1)
    full <- ()
    assert(!sleep_or(seconds(30), full), "so does a value, which is taken")
    assert(sleep_or(milliseconds(1), full), "and is not there the next time")
    assert(sleep_or(seconds(0), never), "no time at all has passed already")
}

fn sleeper(from: int, d: Duration, done: own chan int) {
    sleep(d)
    done <- since(from).millis()
}

@test fn many_sleepers_wake_in_order() {
    // The timers are a heap: each of these wakes at its own time,
    // whatever order they went to sleep in. Each wake is told from the
    // same start, so the order holds however late a sleeper started:
    // measured from its own start, one spawned 30 ms after another on
    // a loaded machine could report less than the one woken before it.
    let done = chan int(64)
    let from = now()
    for i in 0..64 { spawn sleeper(from, milliseconds((i * 37) % 64 + 1), done.copy()) }
    var last = 0
    for _ in 0..64 {
        let took = <-done or -1
        assert(took >= last - 30, f"woke after {took} ms, later than one that slept {last} ms")
        if took > last { last = took }
    }
    assert(last >= 64, f"the longest slept its time ({last} ms)")
}

@test fn a_timer_fires_unless_stopped() {
    let t = timer(milliseconds(10))
    let from = now()
    discard <-t.c
    assert(since(from).millis() >= 10, "after its time")
    t.stop()
    let called_off = timer(milliseconds(30))
    called_off.stop()
    sleep(milliseconds(60))
    select {
        case <-called_off.c: panic("a stopped timer fired")
        default:             { }
    }
    // A ticker's task ends when it is stopped, not at its next tick:
    // an hour-long one stopped here leaves nothing asleep for an hour.
    let slow = tick(hours(1))
    slow.stop()
}
