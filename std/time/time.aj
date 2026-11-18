// Clocks, durations, sleeping, and timers that deliver on channels.

/// A span of time in nanoseconds. A distinct type, so a count of
/// milliseconds cannot be passed where a Duration is wanted.
pub type Duration = int

pub let nanosecond: Duration = Duration(1)
pub let microsecond: Duration = Duration(1000)
pub let millisecond: Duration = Duration(1000000)
pub let second: Duration = Duration(1000000000)
pub let minute: Duration = Duration(60000000000)
pub let hour: Duration = Duration(3600000000000)

/// Monotonic nanoseconds since an arbitrary start; subtract two readings.
@builtin pub fn now() -> int
/// Nanoseconds since the Unix epoch, from the wall clock.
@builtin pub fn unix_nanos() -> int
@builtin fn sleep_ns(ns: int)

/// The time since a reading of now().
pub fn since(start: int) -> Duration {
    return Duration(now() - start)
}

/// Seconds since the Unix epoch.
pub fn unix() -> int {
    return unix_nanos() / 1000000000
}

/// Parks the task for d; other tasks keep running.
pub fn sleep(d: Duration) {
    sleep_ns(int(d))
}

pub fn millis(ns: int) -> int { return ns / 1000000 }

pub fn (d: Duration) millis() -> int {
    return int(d) / 1000000
}

pub fn (d: Duration) seconds() -> f64 {
    return f64(d) / 1000000000.0
}

/// 1.5s, 20ms, 300us or 7ns, with three significant digits; what an
/// f-string shows for a Duration.
pub fn (d: Duration) format() -> string {
    let n = int(d)
    if n < 0 { return "-" + Duration(0 - n).format() }
    if n >= 1000000000 { return f"{f64(n) / 1000000000.0:.3g}s" }
    if n >= 1000000 { return f"{f64(n) / 1000000.0:.3g}ms" }
    if n >= 1000 { return f"{f64(n) / 1000.0:.3g}us" }
    return f"{n}ns"
}

fn fire(d: Duration, out: own chan ()) {
    sleep(d)
    out <- ()
}

/// A channel that receives once, after d: a timeout arm for select.
pub fn after(d: Duration) -> chan () {
    let ch = chan ()(1)
    spawn fire(d, ch.copy())
    return ch
}

/// A channel that receives every d until stop() is called. A tick the
/// receiver has not collected yet is skipped rather than queued.
pub struct Ticker {
    pub c: chan ()
    stop_ch: chan ()
}

fn run_ticker(d: Duration, out: own chan (), stop_ch: own chan ()) {
    loop {
        sleep(d)
        select {
            case <-stop_ch: return
            default: { }
        }
        select {
            case out <- (): { }
            default: { }
        }
    }
}

pub fn tick(d: Duration) -> Ticker {
    let c = chan ()(1)
    let stop_ch = chan ()(1)
    spawn run_ticker(d, c.copy(), stop_ch.copy())
    return Ticker{ c: c, stop_ch: stop_ch }
}

/// Ends the ticks; the task behind them exits at its next tick.
pub fn (t: Ticker) stop() {
    close(t.stop_ch)
}
