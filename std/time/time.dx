// Clocks, durations, sleeping, timers that deliver on channels, and
// calendar dates with their RFC 3339 text.
//
//   let start = time.now()
//   time.sleep(time.milliseconds(250))
//   print(f"took {time.since(start)}")
//   print(time.now_utc().format())     // 2026-11-18T12:34:56.789012345Z

/// A span of time in nanoseconds. A distinct type, so a count of
/// milliseconds cannot be passed where a Duration is wanted.
pub type Duration = int

/// One nanosecond, the unit a Duration counts.
pub let nanosecond: Duration = Duration(1)
/// One microsecond: 1000 nanoseconds.
pub let microsecond: Duration = Duration(1000)
/// One millisecond: a million nanoseconds.
pub let millisecond: Duration = Duration(1000000)
/// One second: 10^9 nanoseconds.
pub let second: Duration = Duration(1000000000)
/// One minute.
pub let minute: Duration = Duration(60000000000)
/// One hour.
pub let hour: Duration = Duration(3600000000000)

/// Monotonic nanoseconds since an arbitrary start; subtract two readings.
@builtin pub fn now() -> int
/// Nanoseconds since the Unix epoch, from the wall clock.
@builtin pub fn unix_nanos() -> int
@builtin fn sleep_ns(ns: int)
@builtin fn sleep_or_ns(ns: int, stop: chan ()) -> bool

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

/// Parks the task for d, or until stop is closed or has a value, which
/// is taken: true when d passed, false when stop ended the sleep. A
/// sleep that is cut short leaves nothing behind, so this is how a task
/// waits for a deadline that may be called off: the done channel of a
/// context, the stop channel of a server.
pub fn sleep_or(d: Duration, stop: chan ()) -> bool {
    return sleep_or_ns(int(d), stop)
}

/// A count of nanoseconds as whole milliseconds, rounded toward zero:
/// for the difference of two readings of now().
pub fn millis(ns: int) -> int { return ns / 1000000 }

/// A Duration of n hours; traps when it overflows 64 bits.
pub fn hours(n: int) -> Duration { return Duration(n * 3600000000000) }
/// A Duration of n minutes.
pub fn minutes(n: int) -> Duration { return Duration(n * 60000000000) }
/// A Duration of n seconds.
pub fn seconds(n: int) -> Duration { return Duration(n * 1000000000) }
/// A Duration of n milliseconds.
pub fn milliseconds(n: int) -> Duration { return Duration(n * 1000000) }
/// A Duration of n microseconds.
pub fn microseconds(n: int) -> Duration { return Duration(n * 1000) }
/// A Duration of n nanoseconds.
pub fn nanoseconds(n: int) -> Duration { return Duration(n) }

/// The duration as a count of nanoseconds.
pub fn (d: Duration) nanos() -> int { return int(d) }
/// The duration in minutes, with its fraction: 1.5 for 90 seconds.
pub fn (d: Duration) minutes() -> f64 { return f64(d) / 60000000000.0 }
/// The duration in hours, with its fraction.
pub fn (d: Duration) hours() -> f64 { return f64(d) / 3600000000000.0 }

/// A duration written as a signed sequence of numbers with units,
/// such as 1h30m, 250ms, 1.5s or -2m; the units are h, m, s, ms, us
/// and ns. None for anything else.
pub fn parse_duration(s: string) -> Option[Duration] {
    mut pos: size = 0
    mut sign = 1
    if s.len() > 0 && s[0] == 45 { sign = -1; pos = 1 }
    else if s.len() > 0 && s[0] == 43 { pos = 1 }
    if pos >= s.len() { return None }
    mut total = 0.0
    while pos < s.len() {
        mut num = 0.0
        mut digits = 0
        while pos < s.len() && s[pos] >= 48 && s[pos] <= 57 {
            num = num * 10.0 + f64(s[pos] - 48)
            pos += 1
            digits += 1
        }
        if pos < s.len() && s[pos] == 46 {
            pos += 1
            mut scale = 0.1
            while pos < s.len() && s[pos] >= 48 && s[pos] <= 57 {
                num += f64(s[pos] - 48) * scale
                scale /= 10.0
                pos += 1
                digits += 1
            }
        }
        if digits == 0 { return None }
        mut unit = 0.0
        if pos + 1 < s.len() && s[pos] == 109 && s[pos + 1] == 115 { unit = 1000000.0; pos += 2 }
        else if pos + 1 < s.len() && s[pos] == 117 && s[pos + 1] == 115 { unit = 1000.0; pos += 2 }
        else if pos + 1 < s.len() && s[pos] == 110 && s[pos + 1] == 115 { unit = 1.0; pos += 2 }
        else if pos < s.len() && s[pos] == 104 { unit = 3600000000000.0; pos += 1 }
        else if pos < s.len() && s[pos] == 109 { unit = 60000000000.0; pos += 1 }
        else if pos < s.len() && s[pos] == 115 { unit = 1000000000.0; pos += 1 }
        else { return None }
        total += num * unit
    }
    if total > 9223372036854775807.0 { return None }
    return Some(Duration(int(total) * sign))
}

/// The duration in whole milliseconds, rounded toward zero.
pub fn (d: Duration) millis() -> int {
    return int(d) / 1000000
}

/// The duration in seconds, with its fraction: 1.5 for 1500ms.
pub fn (d: Duration) seconds() -> f64 {
    return f64(d) / 1000000000.0
}

/// 1h30m, 2m5s, 1.5s, 20ms, 300us or 7ns: hours, minutes and whole
/// seconds from a minute up, three significant digits below; what an
/// f-string shows for a Duration.
pub fn (d: Duration) format() -> string {
    let n = int(d)
    if n < 0 { return "-" + Duration(0 - n).format() }
    if n >= 60000000000 {
        let secs = n / 1000000000
        let h = secs / 3600
        let m = (secs / 60) % 60
        let s = secs % 60
        mut sb = strbuf()
        if h > 0 { sb.push(f"{h}h") }
        if m > 0 { sb.push(f"{m}m") }
        if s > 0 { sb.push(f"{s}s") }
        return sb.into_string()
    }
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
/// The task behind it sleeps for all of d whether or not anyone still
/// listens; a timeout that is usually not reached is better a Timer,
/// stopped when it is no longer wanted.
pub fn after(d: Duration) -> chan () {
    let ch = chan ()(1)
    spawn fire(d, ch.copy())
    return ch
}

/// A channel that receives once, after d, unless stop() is called
/// first.
pub struct Timer {
    /// Receives a unit when the time has passed.
    pub c: chan ()
    stop_ch: chan ()
}

fn fire_unless(d: Duration, out: own chan (), stop_ch: own chan ()) {
    if sleep_or(d, stop_ch) { out <- () }
}

/// A Timer whose channel receives after d.
pub fn timer(d: Duration) -> Timer {
    let c = chan ()(1)
    let stop_ch = chan ()(1)
    spawn fire_unless(d, c.copy(), stop_ch.copy())
    return Timer{ c: c, stop_ch: stop_ch }
}

/// Calls the timer off: the task behind it ends at once and what it
/// held is freed, and nothing is sent if nothing was yet. Once only.
pub fn (t: Timer) stop() {
    close(t.stop_ch)
}

/// A channel that receives every d until stop() is called. A tick the
/// receiver has not collected yet is skipped rather than queued.
pub struct Ticker {
    /// Receives a unit at each tick.
    pub c: chan ()
    stop_ch: chan ()
}

fn run_ticker(d: Duration, out: own chan (), stop_ch: own chan ()) {
    loop {
        if !sleep_or(d, stop_ch) { return }
        select {
            case out <- (): { }
            default:        { }
        }
    }
}

/// A Ticker whose channel receives every d, the first time after d.
/// The task behind it runs until stop() is called, even when the
/// Ticker is dropped.
pub fn tick(d: Duration) -> Ticker {
    let c = chan ()(1)
    let stop_ch = chan ()(1)
    spawn run_ticker(d, c.copy(), stop_ch.copy())
    return Ticker{ c: c, stop_ch: stop_ch }
}

/// Ends the ticks; the task behind them exits at once.
pub fn (t: Ticker) stop() {
    close(t.stop_ch)
}

// ---------------------------------------------------------------------
// Calendar dates

/// An instant on the proleptic Gregorian calendar, shown in a zone
/// given by its offset east of UTC in seconds. Months and days count
/// from 1, hours from 0; weekday() counts Sunday as 0.
pub struct Date {
    /// The year; 0 is 1 BC and negative years lie before it.
    pub year: int
    /// The month, 1 to 12.
    pub month: int
    /// The day of the month, from 1.
    pub day: int
    /// The hour, 0 to 23.
    pub hour: int
    /// The minute, 0 to 59.
    pub minute: int
    /// The second, 0 to 59: there are no leap seconds.
    pub second: int
    /// The fraction of the second, in nanoseconds.
    pub nanos: int
    /// The zone the other fields are shown in, in seconds east of UTC:
    /// 3600 for +01:00, 0 for UTC.
    pub offset: int
}

/// Seconds east of UTC in the local zone at the Unix time secs.
@builtin fn local_offset(unix: int) -> int

/// Whether year has a 29th of February in the Gregorian calendar.
pub fn is_leap(year: int) -> bool {
    return year % 4 == 0 && (year % 100 != 0 || year % 400 == 0)
}

/// The number of days in a month, 1 to 12, of a year. A month outside
/// that range is not checked and answers 31.
pub fn days_in_month(year: int, month: int) -> int {
    if month == 2 { return if is_leap(year) { 29 } else { 28 } }
    if month == 4 || month == 6 || month == 9 || month == 11 { return 30 }
    return 31
}

/// Days since 1970-01-01 of a civil date (Hinnant's algorithm).
fn days_from_civil(year: int, month: int, day: int) -> int {
    let y = if month <= 2 { year - 1 } else { year }
    let era = (if y >= 0 { y } else { y - 399 }) / 400
    let yoe = y - era * 400
    let mp = if month > 2 { month - 3 } else { month + 9 }
    let doy = (153 * mp + 2) / 5 + day - 1
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy
    return era * 146097 + doe - 719468
}

/// The civil date of a day count since 1970-01-01.
fn civil_from_days(days: int) -> (int, int, int) {
    let z = days + 719468
    let era = (if z >= 0 { z } else { z - 146096 }) / 146097
    let doe = z - era * 146097
    let yoe = (doe - doe / 1460 + doe / 36524 - doe / 146096) / 365
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100)
    let mp = (5 * doy + 2) / 153
    let d = doy - (153 * mp + 2) / 5 + 1
    let m = if mp < 10 { mp + 3 } else { mp - 9 }
    let y = yoe + era * 400 + (if m <= 2 { 1 } else { 0 })
    return (y, m, d)
}

fn floor_div(a: int, b: int) -> int {
    let q = a / b
    return if (a % b != 0) && ((a < 0) != (b < 0)) { q - 1 } else { q }
}

fn floor_mod(a: int, b: int) -> int {
    return a - floor_div(a, b) * b
}

/// The date at Unix time secs, in the zone offset seconds east of UTC.
pub fn at(secs: int, offset: int) -> Date {
    let local = secs + offset
    let days = floor_div(local, 86400)
    let rem = floor_mod(local, 86400)
    let (y, m, d) = civil_from_days(days)
    return Date{ year: y, month: m, day: d, hour: rem / 3600, minute: (rem / 60) % 60, second: rem % 60, nanos: 0, offset: offset }
}

/// The date at Unix time secs, in UTC.
pub fn from_unix(secs: int) -> Date {
    return at(secs, 0)
}

/// The date at Unix nanoseconds ns, in UTC.
pub fn from_unix_nanos(ns: int) -> Date {
    mut d = from_unix(floor_div(ns, 1000000000))
    d.nanos = floor_mod(ns, 1000000000)
    return d
}

/// The date at Unix time secs in the local zone.
pub fn local(secs: int) -> Date {
    return at(secs, local_offset(secs))
}

/// The current date and time in UTC, to the nanosecond.
pub fn now_utc() -> Date {
    return from_unix_nanos(unix_nanos())
}

/// The current date and time in the system's local zone, with that
/// zone's offset at this moment.
pub fn now_local() -> Date {
    let ns = unix_nanos()
    let secs = floor_div(ns, 1000000000)
    mut d = at(secs, local_offset(secs))
    d.nanos = floor_mod(ns, 1000000000)
    return d
}

/// A date at midnight UTC. The fields are stored as given: nothing
/// checks that the day exists, and unix() counts an impossible one
/// onward, so the 31st of February is the 3rd of March.
pub fn date(year: int, month: int, day: int) -> Date {
    return Date{ year: year, month: month, day: day, hour: 0, minute: 0, second: 0, nanos: 0, offset: 0 }
}

/// A date and time in UTC, the fields stored as given, unchecked.
pub fn datetime(year: int, month: int, day: int, hour: int, minute: int, second: int) -> Date {
    return Date{ year: year, month: month, day: day, hour: hour, minute: minute, second: second, nanos: 0, offset: 0 }
}

/// The Unix time of the date in seconds, the offset taken into
/// account and the fraction of a second left out.
pub fn (d: Date) unix() -> int {
    return days_from_civil(d.year, d.month, d.day) * 86400 + d.hour * 3600 + d.minute * 60 + d.second - d.offset
}

/// The Unix time of the date in nanoseconds.
pub fn (d: Date) unix_nanos() -> int {
    return d.unix() * 1000000000 + d.nanos
}

/// The same instant shown in another zone.
pub fn (d: Date) in_offset(offset: int) -> Date {
    mut out = at(d.unix(), offset)
    out.nanos = d.nanos
    return out
}

/// The same instant shown in UTC.
pub fn (d: Date) utc() -> Date {
    return d.in_offset(0)
}

/// The day of the week, Sunday being 0 and Saturday 6.
pub fn (d: Date) weekday() -> int {
    return floor_mod(days_from_civil(d.year, d.month, d.day) + 4, 7)
}

/// The day of the year, the 1st of January being 1.
pub fn (d: Date) yearday() -> int {
    return days_from_civil(d.year, d.month, d.day) - days_from_civil(d.year, 1, 1) + 1
}

/// The date a duration later, in the same zone.
pub fn (d: Date) add(span: Duration) -> Date {
    let ns = d.unix_nanos() + int(span)
    mut out = at(floor_div(ns, 1000000000), d.offset)
    out.nanos = floor_mod(ns, 1000000000)
    return out
}

/// The time from other to d.
pub fn (d: Date) since(other: Date) -> Duration {
    return Duration(d.unix_nanos() - other.unix_nanos())
}

/// Whether the two name the same instant.
pub fn (d: Date) equals(other: Date) -> bool {
    return d.unix_nanos() == other.unix_nanos()
}

fn pad2(n: int) -> string {
    return if n < 10 { f"0{n}" } else { f"{n}" }
}

/// RFC 3339: 2026-11-18T12:34:56Z, with the offset as +01:00 when it
/// is not zero and the fraction of a second when there is one; what an
/// f-string shows for a Date.
pub fn (d: Date) format() -> string {
    mut sb = strbuf()
    if d.year < 0 { sb.push("-") }
    let y = if d.year < 0 { 0 - d.year } else { d.year }
    if y < 1000 { sb.push(if y < 10 { "000" } else if y < 100 { "00" } else { "0" }) }
    sb.push(f"{y}-{pad2(d.month)}-{pad2(d.day)}T{pad2(d.hour)}:{pad2(d.minute)}:{pad2(d.second)}")
    if d.nanos != 0 {
        mut frac = f"{d.nanos:09}"
        mut end = frac.len()
        while end > 1 && frac[end - 1] == 48 { end -= 1 }
        sb.push(".")
        sb.push(frac[..end])
    }
    if d.offset == 0 {
        sb.push("Z")
    } else {
        let off = if d.offset < 0 { 0 - d.offset } else { d.offset }
        sb.push(if d.offset < 0 { "-" } else { "+" })
        sb.push(f"{pad2(off / 3600)}:{pad2((off / 60) % 60)}")
    }
    return sb.into_string()
}

/// The date only: 2026-11-18.
pub fn (d: Date) format_date() -> string {
    let y = if d.year < 0 { 0 - d.year } else { d.year }
    mut sb = strbuf()
    if d.year < 0 { sb.push("-") }
    if y < 1000 { sb.push(if y < 10 { "000" } else if y < 100 { "00" } else { "0" }) }
    sb.push(f"{y}-{pad2(d.month)}-{pad2(d.day)}")
    return sb.into_string()
}

fn digits(s: string, at: size, n: size) -> Option[int] {
    if at + n > s.len() { return None }
    mut v = 0
    for i in at..at + n {
        if s[i] < 48 || s[i] > 57 { return None }
        v = v * 10 + int(s[i] - 48)
    }
    return Some(v)
}

/// A date (2026-11-18) or a date and time as RFC 3339 writes them
/// (2026-11-18T12:34:56Z: an optional fraction, then Z or an offset such
/// as +01:00, which is required: a time with no zone names no instant);
/// None for anything else or an impossible date.
pub fn parse(s: string) -> Option[Date] {
    let year = digits(s, 0, 4) or return None
    if s.len() < 10 || s[4] != 45 || s[7] != 45 { return None }
    let month = digits(s, 5, 2) or return None
    let day = digits(s, 8, 2) or return None
    if month < 1 || month > 12 || day < 1 || day > days_in_month(year, month) { return None }
    mut d = date(year, month, day)
    if s.len() == 10 { return Some(d) }
    if s[10] != 84 && s[10] != 116 && s[10] != 32 { return None }
    if s.len() < 19 || s[13] != 58 || s[16] != 58 { return None }
    d.hour = digits(s, 11, 2) or return None
    d.minute = digits(s, 14, 2) or return None
    d.second = digits(s, 17, 2) or return None
    if d.hour > 23 || d.minute > 59 || d.second > 60 { return None }
    mut pos: size = 19
    if pos < s.len() && s[pos] == 46 {
        pos += 1
        mut nanos = 0
        mut scale = 100000000
        mut any = false
        while pos < s.len() && s[pos] >= 48 && s[pos] <= 57 {
            nanos += int(s[pos] - 48) * scale
            scale /= 10
            pos += 1
            any = true
        }
        if !any { return None }
        d.nanos = nanos
    }
    if pos >= s.len() { return None }
    if s[pos] == 90 || s[pos] == 122 {
        pos += 1
    } else if s[pos] == 43 || s[pos] == 45 {
        let sign = if s[pos] == 45 { -1 } else { 1 }
        let oh = digits(s, pos + 1, 2) or return None
        if pos + 3 >= s.len() || s[pos + 3] != 58 { return None }
        let om = digits(s, pos + 4, 2) or return None
        if oh > 23 || om > 59 { return None }
        d.offset = sign * (oh * 3600 + om * 60)
        pos += 6
    } else {
        return None
    }
    if pos != s.len() { return None }
    return Some(d)
}
