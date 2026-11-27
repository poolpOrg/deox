// Numbers, time and randomness under both backends: more math, the
// integer and bit helpers, durations, calendar dates, and the seeded
// generator's new distributions.
import "math"
import "random"
import "time"

fn main() {
    print(f"{math.trunc(-2.7)} {math.cbrt(27.0)} {math.hypot(3.0, 4.0)} {math.log10(1000.0)} {math.exp2(10.0)} {math.is_nan(math.nan())} {math.is_inf(math.inf())}")
    print(f"{math.imin(3, -2)} {math.imax(3, -2)} {math.iabs(-7)} {math.clamp(15, 0, 10)} {math.gcd(12, 18)} {math.lcm(4, 6)} {math.ipow(2, 10)} {math.popcount(0xFF)} {math.leading_zeros(1)} {math.trailing_zeros(8)}")
    let d = time.parse_duration("1h30m") or time.Duration(0)
    print(f"{d} {d.hours()} {time.seconds(90).minutes()} {time.milliseconds(1500)} {time.parse_duration("1x") or time.Duration(-1)}")
    let t = time.from_unix(1700000000)
    print(f"{t} {t.weekday()} {t.yearday()} {t.unix()}")
    let p = time.parse("2026-11-18T13:34:56.25+01:00") or panic("parse")
    print(f"{p} {p.utc()} {p.add(time.hours(36))} {p.since(t).hours():.1f} {p.format_date()}")
    print(f"{time.date(2024, 2, 29).yearday()} {time.is_leap(1900)} {time.days_in_month(2023, 2)} {time.from_unix(-86400)}")
    mut r = random.seed(7)
    let g = r.gaussian()
    let b = r.bytes(4)
    let u = r.uuid()
    print(f"{g > -5.0 && g < 5.0} {b.len()} {u.len()} {u[14]} {r.uuid() != u}")
}
