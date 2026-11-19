// Named time zones. With no input, a few instants in zones that need
// no database. With lines of "ZONE SECONDS" on standard input, what
// the system's zone says of each instant, for the test-suite to hold
// against another reader of the same files, and whether the wall
// clock it shows reads back as that instant.
import "io"
import "os"
import "strings"
import "time"

fn describe(z: time.Zone, secs: int) -> string {
    let d = time.in_zone(secs, z)
    let back = match z.resolve(d) {
        One(t)                  => t == secs
        Overlap(earlier, later) => earlier == secs || later == secs
        Gap(_, _)               => false
    }
    return f"{secs} {z.offset_at(secs)} {z.abbrev_at(secs)} {z.is_dst_at(secs)} {d.format_zone(z)} {back}"
}

fn builtin_zones() -> Result[(), Error] {
    let utc = time.utc_zone()
    print(describe(utc, 1700000000))
    print(describe(time.fixed_zone("NPT", 20700), 1700000000))
    let paris = time.posix_zone("CET-1CEST,M3.5.0,M10.5.0/3")?
    for secs in [1774745999, 1774746000, 1792889999, 1792890000, 4118126400] {
        print(describe(paris, secs))
    }
    let gap = time.datetime(2026, 3, 29, 2, 30, 0)
    let twice = time.datetime(2026, 10, 25, 2, 30, 0)
    print(f"{time.zoned(gap, paris)} {time.zoned_pick(gap, paris, time.Pick.Earlier)}")
    print(f"{time.zoned(twice, paris)} {time.zoned_pick(twice, paris, time.Pick.Later)}")
    match time.load_zone("../etc/passwd") {
        Ok(_)  => print("loaded")
        Err(e) => print(e.message())
    }
    match time.posix_zone("CET-1CEST,M3.5.0") {
        Ok(_)  => print("parsed")
        Err(e) => print(e.message())
    }
    return Ok(())
}

fn main() -> Result[(), Error] {
    var r = io.buffered(os.stdin())
    var name = ""
    var zone = time.utc_zone()
    var loaded = false
    var lines = 0
    while let Some(line) = r.read_line()? {
        lines += 1
        let parts = strings.split(line, " ")
        if parts.len() != 2 {
            print(f"error: bad line \"{line}\"")
            continue
        }
        let secs = strings.parse_int(parts[1]) or 0
        if !loaded || parts[0] != name {
            name = parts[0].copy()
            match time.load_zone(name) {
                Ok(z)  => {
                    zone = z
                    loaded = true
                }
                Err(e) => {
                    loaded = false
                    print(f"error: {e.message()}")
                    continue
                }
            }
        }
        print(describe(zone, secs))
    }
    if lines == 0 { builtin_zones()? }
    return Ok(())
}
