// Zones: TZif files built by hand, POSIX TZ rules, the system's
// database when it is there, and the two ways a wall clock can fail to
// name one instant. Nothing here looks at the machine's own zone.

fn put32(sb: inout strbuf, v: int) {
    sb.push_byte(u8.truncate(v >> 24))
    sb.push_byte(u8.truncate(v >> 16))
    sb.push_byte(u8.truncate(v >> 8))
    sb.push_byte(u8.truncate(v))
}

/// A TZif header and its data block: transition times of width bytes
/// with the type each begins, types as (offset, dst, abbreviation
/// index), and the abbreviations, each ended by a zero byte.
fn tzif_block(version: u8, width: size, times: []int, kinds: []u8, types: [](int, u8, u8), names: []string) -> string {
    var chars = strbuf()
    for name in names {
        chars.push(name)
        chars.push_byte(0)
    }
    var sb = strbuf()
    sb.push("TZif")
    sb.push_byte(version)
    for _ in 0..15 { sb.push_byte(0) }
    put32(&sb, 0)
    put32(&sb, 0)
    put32(&sb, 0)
    put32(&sb, int(times.len()))
    put32(&sb, int(types.len()))
    put32(&sb, int(chars.len()))
    for t in times {
        if width == 8 { put32(&sb, t >> 32) }
        put32(&sb, t)
    }
    for k in kinds { sb.push_byte(k) }
    for (offset, dst, name) in types {
        put32(&sb, offset)
        sb.push_byte(dst)
        sb.push_byte(name)
    }
    sb.push(chars.into_string())
    return sb.into_string()
}

// The sample zone: local mean time until 1906-08-16T01:46:40Z, then
// CET, with one summer of CEST in 1996.
let sample_start: int = -2000000000
let spring_1996: int = 828234000
let autumn_1996: int = 846378000
let july_2100: int = 4118126400

fn sample_block(version: u8, width: size) -> string {
    let times = [sample_start, spring_1996, autumn_1996]
    let kinds: [3]u8 = [1, 2, 1]
    let types: [3](int, u8, u8) = [(561, 0, 0), (3600, 0, 4), (7200, 1, 8)]
    let names = ["LMT", "CET", "CEST"]
    return tzif_block(version, width, times[..], kinds[..], types[..], names[..])
}

/// The sample as a version 1 file: 90 bytes, the times at 44, their
/// types at 56, the type records at 59, the abbreviations at 77.
fn sample_v1() -> string {
    return sample_block(0, 4)
}

/// The sample as a later version: an empty 32-bit block (51 bytes),
/// then the header at 51, the times at 95, their types at 119, the
/// type records at 122, the abbreviations at 140, the footer at 153.
fn sample_v2(version: u8, footer: string) -> string {
    let none = [0]
    let no_kinds: [1]u8 = [0]
    let one_type: [1](int, u8, u8) = [(0, 0, 0)]
    let one_name = [""]
    var sb = strbuf()
    sb.push(tzif_block(version, 4, none[..0], no_kinds[..0], one_type[..], one_name[..]))
    sb.push(sample_block(version, 8))
    sb.push("\n")
    sb.push(footer)
    sb.push("\n")
    return sb.into_string()
}

/// data with the byte at `at` replaced.
fn patched(data: string, at: size, b: u8) -> string {
    var sb = strbuf()
    sb.push(data[..at])
    sb.push_byte(b)
    sb.push(data[at + 1..])
    return sb.into_string()
}

fn expect(z: Zone, secs: int, offset: int, abbrev: string, dst: bool) {
    let got = f"{z.offset_at(secs)} {z.abbrev_at(secs)} {z.is_dst_at(secs)}"
    let want = f"{offset} {abbrev} {dst}"
    assert(got == want, f"{z.name()} at {secs}: got {got}, want {want}")
}

fn posix(tz: string) -> Zone {
    return match posix_zone(tz) {
        Ok(z)  => z
        Err(e) => panic(e.message())
    }
}

fn is_malformed(r: Result[Zone, ZoneError]) -> bool {
    return match r {
        Err(Malformed(_)) => true
        _                 => false
    }
}

/// A zone of the system's database, or None where there is none.
fn system_zone(name: string) -> Option[Zone] {
    return match load_zone(name) {
        Ok(z)            => Some(z)
        Err(NotFound(_)) => None
        Err(e)           => panic(e.message())
    }
}

@test fn tzif_version_1() {
    let z = match parse_tzif("Test/One", sample_v1()) {
        Ok(z)  => z
        Err(e) => panic(e.message())
    }
    assert(z.name() == "Test/One", z.name())
    expect(z, -5000000000, 561, "LMT", false)
    expect(z, sample_start - 1, 561, "LMT", false)
    expect(z, sample_start, 3600, "CET", false)
    expect(z, spring_1996 - 1, 3600, "CET", false)
    expect(z, spring_1996, 7200, "CEST", true)
    expect(z, autumn_1996 - 1, 7200, "CEST", true)
    expect(z, autumn_1996, 3600, "CET", false)
    // No footer in version 1: the last type goes on for ever.
    expect(z, july_2100, 3600, "CET", false)
    assert(in_zone(spring_1996, z).format_zone(z) == "1996-03-31T03:00:00+02:00 CEST", "shown")
}

@test fn tzif_version_2_and_its_footer() {
    let z = match parse_tzif("Test/Two", sample_v2('2', "CET-1CEST,M3.5.0,M10.5.0/3")) {
        Ok(z)  => z
        Err(e) => panic(e.message())
    }
    // A time below what 32 bits hold proves the 64-bit block was read.
    let early = [-2486592561, spring_1996]
    let kinds: [2]u8 = [1, 0]
    let types: [2](int, u8, u8) = [(561, 0, 0), (3600, 0, 4)]
    let names = ["LMT", "CET"]
    var wide = strbuf()
    wide.push(tzif_block('2', 4, early[..0], kinds[..0], types[..], names[..]))
    wide.push(tzif_block('2', 8, early[..], kinds[..], types[..], names[..]))
    wide.push("\n\n")
    let w = match parse_tzif("Test/Wide", wide.into_string()) {
        Ok(w)  => w
        Err(e) => panic(e.message())
    }
    expect(w, -2486592562, 561, "LMT", false)
    expect(w, -2486592561, 3600, "CET", false)
    // An empty footer: the last type goes on.
    expect(w, july_2100, 561, "LMT", false)

    expect(z, sample_start - 1, 561, "LMT", false)
    expect(z, spring_1996, 7200, "CEST", true)
    expect(z, autumn_1996 - 1, 7200, "CEST", true)
    // From the last transition on, the footer decides: 1997 has a
    // summer the table knows nothing of, and so has 2100.
    expect(z, autumn_1996, 3600, "CET", false)
    expect(z, 859683600 - 1, 3600, "CET", false)
    expect(z, 859683600, 7200, "CEST", true)
    expect(z, july_2100, 7200, "CEST", true)
    expect(z, 4102488000, 3600, "CET", false)
    expect(z, 4109878799, 3600, "CET", false)
    expect(z, 4109878800, 7200, "CEST", true)
    expect(z, 4128627599, 7200, "CEST", true)
    expect(z, 4128627600, 3600, "CET", false)
}

@test fn tzif_version_3_hours() {
    // America/Nuuk changes an hour before midnight: a negative time,
    // which only version 3 may write.
    let nuuk = "<-02>2<-01>,M3.5.0/-1,M10.5.0/0"
    let z = match parse_tzif("Test/Three", sample_v2('3', nuuk)) {
        Ok(z)  => z
        Err(e) => panic(e.message())
    }
    expect(z, 4109878799, -7200, "-02", false)
    expect(z, 4109878800, -3600, "-01", true)
    assert(is_malformed(parse_tzif("Test/Two", sample_v2('2', nuuk))), "version 2 took a negative time")
    assert(is_malformed(parse_tzif("Test/Two", sample_v2('2', "IST-2IDT,M3.4.4/26,M10.5.0"))), "version 2 took hour 26")
    match parse_tzif("Test/Four", sample_v2('4', nuuk)) {
        Ok(_)  => { }
        Err(e) => panic(f"version 4 is read as 3: {e.message()}")
    }
}

@test fn tzif_truncated_anywhere() {
    let one = sample_v1()
    assert(one.len() == 90, f"{one.len()}")
    for n in 0..one.len() {
        assert(is_malformed(parse_tzif("cut", one[..n])), f"version 1 cut to {n} bytes was accepted")
    }
    let two = sample_v2('2', "CET-1CEST,M3.5.0,M10.5.0/3")
    assert(two.len() == 181, f"{two.len()}")
    for n in 0..two.len() {
        assert(is_malformed(parse_tzif("cut", two[..n])), f"version 2 cut to {n} bytes was accepted")
    }
}

@test fn tzif_malformed() {
    let one = sample_v1()
    let two = sample_v2('2', "CET-1CEST,M3.5.0,M10.5.0/3")
    assert(is_malformed(parse_tzif("bad", "")), "empty")
    assert(is_malformed(parse_tzif("bad", "not a zone file at all, though it is long enough to hold a header")), "text")
    assert(is_malformed(parse_tzif("bad", patched(one, 0, 't'))), "magic")
    assert(is_malformed(parse_tzif("bad", patched(one, 4, '1'))), "version byte '1'")
    assert(is_malformed(parse_tzif("bad", patched(one, 4, 'x'))), "version byte 'x'")
    // Counts: each one far too large, no types, no abbreviations.
    for at in [20, 24, 28, 32, 36, 40] {
        assert(is_malformed(parse_tzif("bad", patched(one, size(at), 0xff))), f"count at {at} of 4 GiB")
        assert(is_malformed(parse_tzif("bad", patched(one, size(at) + 3, 200))), f"count at {at} of 200")
    }
    assert(is_malformed(parse_tzif("bad", patched(one, 39, 0))), "no types")
    assert(is_malformed(parse_tzif("bad", patched(one, 43, 0))), "no abbreviations")
    assert(is_malformed(parse_tzif("bad", patched(one, 27, 1))), "one standard/wall flag for three types")
    assert(is_malformed(parse_tzif("bad", patched(one, 23, 2))), "two UT/local flags for three types")
    // Transitions out of order, and twice the same.
    assert(is_malformed(parse_tzif("bad", patched(one, 48, 0x7f))), "second time after the third")
    assert(is_malformed(parse_tzif("bad", patched(patched(patched(patched(one, 52, one[48]), 53, one[49]), 54, one[50]), 55, one[51]))), "a time twice")
    assert(is_malformed(parse_tzif("bad", patched(one, 57, 3))), "a transition to a fourth type of three")
    // Types: an offset of 2^31 - 256 seconds, a flag of 2, an
    // abbreviation past the end, and one that never ends.
    assert(is_malformed(parse_tzif("bad", patched(one, 59, 0x7f))), "offset")
    assert(is_malformed(parse_tzif("bad", patched(one, 65, 0x80))), "negative offset")
    assert(is_malformed(parse_tzif("bad", patched(one, 63, 2))), "daylight saving flag")
    assert(is_malformed(parse_tzif("bad", patched(one, 64, 13))), "abbreviation index")
    assert(is_malformed(parse_tzif("bad", patched(one, 89, 'T'))), "abbreviation without an end")
    // The footer: missing, not ended, not a TZ string.
    assert(is_malformed(parse_tzif("bad", patched(two, 153, ' '))), "no newline before the footer")
    assert(is_malformed(parse_tzif("bad", patched(two, 180, ' '))), "no newline after the footer")
    assert(is_malformed(parse_tzif("bad", sample_v2('2', "CET-1CEST,M3.5.0"))), "half a rule")
    assert(is_malformed(parse_tzif("bad", sample_v2('2', "Europe/Paris"))), "a name for a footer")
    assert(is_malformed(parse_tzif("bad", patched(two, 55, 0))), "a version 1 header after a version 2 one")
    // The untouched files are fine.
    assert(!is_malformed(parse_tzif("good", one)) && !is_malformed(parse_tzif("good", two)), "the samples")
}

@test fn tzif_any_byte_smashed() {
    // Whatever one byte becomes, the answer is a zone that can be
    // asked anything or an error: never a panic.
    let two = sample_v2('3', "CET-1CEST,M3.5.0,M10.5.0/3")
    var accepted = 0
    for at in 0..two.len() {
        for b in [0x00, 0x01, 0x7f, 0x80, 0xff] {
            match parse_tzif("smashed", patched(two, at, u8(b))) {
                Ok(z)  => {
                    accepted += 1
                    for t in [
                        -9000000000,
                        sample_start,
                        spring_1996,
                        autumn_1996 + 1,
                        july_2100,
                        9000000000,
                    ] {
                        let d = in_zone(t, z)
                        assert(d.unix() == t, "the same instant")
                        discard z.abbrev_at(t)
                        discard z.resolve(d)
                    }
                }
                Err(_) => { }
            }
        }
    }
    assert(accepted > 0 && accepted < int(two.len()) * 5, f"{accepted} accepted")
}

@test fn posix_rules_in_2100() {
    // What the system's database and Python's zoneinfo say of these
    // rules in 2100; the strings are the footers of the named zones.
    let paris = posix("CET-1CEST,M3.5.0,M10.5.0/3")
    expect(paris, 4109878799, 3600, "CET", false)
    expect(paris, 4109878800, 7200, "CEST", true)
    expect(paris, 4128627599, 7200, "CEST", true)
    expect(paris, 4128627600, 3600, "CET", false)
    let new_york = posix("EST5EDT,M3.2.0,M11.1.0")
    expect(new_york, 4108690799, -18000, "EST", false)
    expect(new_york, 4108690800, -14400, "EDT", true)
    expect(new_york, 4129250399, -14400, "EDT", true)
    expect(new_york, 4129250400, -18000, "EST", false)
    // The southern hemisphere: the year begins and ends in summer.
    let sydney = posix("AEST-10AEDT,M10.1.0,M4.1.0/3")
    expect(sydney, 4102444800, 39600, "AEDT", true)
    expect(sydney, 4110451199, 39600, "AEDT", true)
    expect(sydney, 4110451200, 36000, "AEST", false)
    expect(sydney, 4126175999, 36000, "AEST", false)
    expect(sydney, 4126176000, 39600, "AEDT", true)
    let chatham = posix("<+1245>-12:45<+1345>,M9.5.0/2:45,M4.1.0/3:45")
    expect(chatham, 4102444800, 49500, "+1345", true)
    expect(chatham, 4118083200, 45900, "+1245", false)
    let st_johns = posix("NST3:30NDT,M3.2.0,M11.1.0")
    expect(st_johns, 4118083200, -9000, "NDT", true)
    expect(st_johns, 4102444800, -12600, "NST", false)
    // Half an hour of daylight saving.
    let lord_howe = posix("<+1030>-10:30<+11>-11,M10.1.0,M4.1.0")
    expect(lord_howe, 4102444800, 39600, "+11", true)
    expect(lord_howe, 4118083200, 37800, "+1030", false)
    // The hours of version 3: before midnight, and past the day's end.
    let nuuk = posix("<-02>2<-01>,M3.5.0/-1,M10.5.0/0")
    expect(nuuk, 4109878799, -7200, "-02", false)
    expect(nuuk, 4109878800, -3600, "-01", true)
    expect(nuuk, 4128627599, -3600, "-01", true)
    expect(nuuk, 4128627600, -7200, "-02", false)
    let jerusalem = posix("IST-2IDT,M3.4.4/26,M10.5.0")
    expect(jerusalem, 4109702399, 7200, "IST", false)
    expect(jerusalem, 4109702400, 10800, "IDT", true)
    expect(jerusalem, 4128620399, 10800, "IDT", true)
    expect(jerusalem, 4128620400, 7200, "IST", false)
    // No daylight saving, and a dst without a rule, which is the
    // United States' rule as tzcode has it.
    let kathmandu = posix("<+0545>-5:45")
    expect(kathmandu, 4118083200, 20700, "+0545", false)
    expect(kathmandu, -5000000000, 20700, "+0545", false)
    // The ends of what an int holds are instants like any other.
    expect(kathmandu, 9223372036854775807, 20700, "+0545", false)
    for t in [-9223372036854775807 - 1, 9223372036854775807] {
        assert(paris.offset_at(t) == 3600 || paris.offset_at(t) == 7200, "an offset of the zone")
    }
    let bare = posix("EST5EDT")
    expect(bare, 4108690799, -18000, "EST", false)
    expect(bare, 4108690800, -14400, "EDT", true)
}

@test fn posix_day_forms() {
    // J60 is 1 March in every year; 59 is 1 March only when February
    // has 28 days. 2024 is a leap year, 2023 is not, and neither is
    // 2100. The zone is UTC with an hour of dst, changing at midnight.
    let julian = posix("AAA0BBB,J60/0,J300/0")
    let counted = posix("AAA0BBB,59/0,299/0")
    let mar1_2023 = date(2023, 3, 1).unix()
    let feb29_2024 = date(2024, 2, 29).unix()
    let mar1_2024 = date(2024, 3, 1).unix()
    let mar1_2100 = date(2100, 3, 1).unix()
    expect(julian, mar1_2023 - 1, 0, "AAA", false)
    expect(julian, mar1_2023, 3600, "BBB", true)
    expect(counted, mar1_2023 - 1, 0, "AAA", false)
    expect(counted, mar1_2023, 3600, "BBB", true)
    expect(julian, mar1_2024 - 1, 0, "AAA", false)
    expect(julian, mar1_2024, 3600, "BBB", true)
    expect(counted, feb29_2024 - 1, 0, "AAA", false)
    expect(counted, feb29_2024, 3600, "BBB", true)
    expect(julian, mar1_2100 - 1, 0, "AAA", false)
    expect(counted, mar1_2100, 3600, "BBB", true)
    // J300 is 27 October; the end is told in dst, an hour ahead.
    expect(julian, date(2023, 10, 26).unix() + 82799, 3600, "BBB", true)
    expect(julian, date(2023, 10, 26).unix() + 82800, 0, "AAA", false)
    expect(julian, date(2024, 10, 26).unix() + 82800, 0, "AAA", false)
    expect(counted, date(2024, 10, 25).unix() + 82799, 3600, "BBB", true)
    expect(counted, date(2024, 10, 25).unix() + 82800, 0, "AAA", false)
    // Daylight saving all year, as version 3 spells it: from the first
    // instant of the year to the same instant of the next.
    let always = posix("XXX-3YYY,0/0,J365/25")
    for t in [
        date(2023, 1, 1).unix() - 10800,
        date(2023, 6, 1).unix(),
        date(2023, 12, 31).unix() + 75599,
        date(2023, 12, 31).unix() + 75600,
        date(2024, 12, 31).unix() + 75600,
        july_2100,
    ] {
        expect(always, t, 14400, "YYY", true)
    }
    // The last week of a month that has five of the weekday, and of
    // one that has four: Sundays 31 March 2024 and 30 March 2025.
    let last = posix("AAA0BBB,M3.5.0/0,M10.5.0/0")
    expect(last, date(2024, 3, 31).unix() - 1, 0, "AAA", false)
    expect(last, date(2024, 3, 31).unix(), 3600, "BBB", true)
    expect(last, date(2025, 3, 30).unix() - 1, 0, "AAA", false)
    expect(last, date(2025, 3, 30).unix(), 3600, "BBB", true)
}

@test fn posix_refusals() {
    for tz in [
        "",
        "AB5",
        "EST",
        "5",
        "EST5EDT,M3.2.0",
        "EST5EDT,M3.2.0,M11.1.0x",
        "EST5EDT,M3.2.0,M11.1.0,",
        "EST25",
        "EST5:60",
        "EST5EDT,J0,J1",
        "EST5EDT,J366,J1",
        "EST5EDT,366,1",
        "EST5EDT,M13.1.0,M11.1.0",
        "EST5EDT,M0.1.0,M11.1.0",
        "EST5EDT,M3.6.0,M11.1.0",
        "EST5EDT,M3.0.0,M11.1.0",
        "EST5EDT,M3.2.7,M11.1.0",
        "EST5EDT,M3.2,M11.1.0",
        "EST5EDT,M3.2.0/168,M11.1.0",
        "EST5EDT,M3.2.0/,M11.1.0",
        "<ab>5",
        "<abc5",
        "EST5ED",
        "EST5EDT M3.2.0,M11.1.0",
        "Europe/Paris",
    ] {
        assert(is_malformed(posix_zone(tz)), f"\"{tz}\" was accepted")
    }
    match posix_zone("EST5ED") {
        Err(e) => assert(e.message() == "time: malformed zone: bad TZ string \"EST5ED\"", e.message())
        Ok(_)  => panic("accepted")
    }
}

@test fn fixed_and_utc() {
    let utc = utc_zone()
    expect(utc, 0, 0, "UTC", false)
    expect(utc, july_2100, 0, "UTC", false)
    assert(utc.name() == "UTC", utc.name())
    let d = in_zone(1700000000, utc)
    assert(d.format() == "2023-11-14T22:13:20Z" && d.format_zone(utc) == "2023-11-14T22:13:20+00:00 UTC", d.format_zone(utc))
    let ist = fixed_zone("IST", 19800)
    expect(ist, -5000000000, 19800, "IST", false)
    assert(in_zone(1700000000, ist).format() == "2023-11-15T03:43:20+05:30", "a fixed offset")
    // UTC needs no database.
    match load_zone("UTC") {
        Ok(z)  => expect(z, 1700000000, 0, "UTC", false)
        Err(e) => panic(e.message())
    }
    // The wall clock of a fixed zone always names one instant.
    match ist.resolve(datetime(2023, 11, 15, 3, 43, 20)) {
        One(t) => assert(t == 1700000000, f"{t}")
        _      => panic("a fixed zone has no gaps")
    }
}

@test fn dates_in_zones() {
    let paris = posix("CET-1CEST,M3.5.0,M10.5.0/3")
    let utc = parse("2026-07-01T12:00:00.5Z") or panic("parse")
    let shown = utc.in_zone(paris)
    assert(shown.format() == "2026-07-01T14:00:00.5+02:00" && shown.equals(utc), shown.format())
    // format_zone shows the instant in the zone, whatever offset the
    // date carries, and leaves format as it was.
    assert(utc.format_zone(paris) == "2026-07-01T14:00:00.5+02:00 CEST", utc.format_zone(paris))
    assert(shown.format_zone(paris) == utc.format_zone(paris), "the same instant, the same text")
    assert(utc.format() == "2026-07-01T12:00:00.5Z", "format is untouched")
    let winter = datetime(2026, 1, 15, 8, 0, 0)
    assert(winter.format_zone(paris) == "2026-01-15T09:00:00+01:00 CET", winter.format_zone(paris))
    assert(winter.format_zone(posix("EST5EDT,M3.2.0,M11.1.0")) == "2026-01-15T03:00:00-05:00 EST", "west of UTC")
    // Seconds of offset are shown when there are any.
    let lmt = fixed_zone("LMT", 561)
    assert(datetime(1800, 1, 1, 0, 0, 0).format_zone(lmt) == "1800-01-01T00:09:21+00:09:21 LMT", "local mean time")
    assert(datetime(1800, 1, 1, 0, 0, 0).format_zone(fixed_zone("LMT", -17762)) == "1799-12-31T19:03:58-04:56:02 LMT", "west")
}

@test fn the_gap() {
    // Europe/Paris, 29 March 2026: at 01:00 UTC the clocks go from
    // 02:00 to 03:00.
    let paris = posix("CET-1CEST,M3.5.0,M10.5.0/3")
    match paris.resolve(datetime(2026, 3, 29, 2, 30, 0)) {
        Gap(earlier, later) => assert(earlier == 1774744200 && later == 1774747800, f"{earlier} {later}")
        _                   => panic("02:30 was not in the gap")
    }
    let wall = datetime(2026, 3, 29, 2, 30, 0)
    assert(zoned(wall, paris).format_zone(paris) == "2026-03-29T03:30:00+02:00 CEST", "moved forward by the hour that is missing")
    assert(zoned_pick(wall, paris, Pick.Later).format() == "2026-03-29T03:30:00+02:00", "later")
    assert(zoned_pick(wall, paris, Pick.Earlier).format() == "2026-03-29T01:30:00+01:00", "earlier")
    // The edges: 01:59:59 and 03:00:00 exist, 02:00:00 and 02:59:59
    // do not.
    match paris.resolve(datetime(2026, 3, 29, 1, 59, 59)) {
        One(t) => assert(t == 1774745999, f"{t}")
        _      => panic("01:59:59 exists")
    }
    match paris.resolve(datetime(2026, 3, 29, 3, 0, 0)) {
        One(t) => assert(t == 1774746000, f"{t}")
        _      => panic("03:00:00 exists")
    }
    match paris.resolve(datetime(2026, 3, 29, 2, 0, 0)) {
        Gap(_, later) => assert(later == 1774746000, f"{later}")
        _             => panic("02:00:00 is in the gap")
    }
    match paris.resolve(datetime(2026, 3, 29, 2, 59, 59)) {
        Gap(earlier, _) => assert(earlier == 1774745999, f"{earlier}")
        _               => panic("02:59:59 is in the gap")
    }
    // A gap of half an hour, in the south: Lord Howe, 3 October 2100,
    // from 02:00 to 02:30.
    let lord_howe = posix("<+1030>-10:30<+11>-11,M10.1.0,M4.1.0")
    assert(zoned(datetime(2100, 10, 3, 2, 15, 0), lord_howe).format_zone(lord_howe) == "2100-10-03T02:45:00+11:00 +11", "half an hour")
    assert(zoned(datetime(2100, 10, 3, 2, 30, 0), lord_howe).format() == "2100-10-03T02:30:00+11:00", "after it")
    // A gap in the table of a file rather than in its rule.
    let z = match parse_tzif("Test/Two", sample_v2('2', "CET-1CEST,M3.5.0,M10.5.0/3")) {
        Ok(z)  => z
        Err(e) => panic(e.message())
    }
    assert(zoned(datetime(1996, 3, 31, 2, 30, 0), z).unix() == spring_1996 + 1800, "1996")
    // The fraction of a second comes through.
    var frac = datetime(2026, 3, 29, 2, 30, 0)
    frac.nanos = 250000000
    assert(zoned(frac, paris).format() == "2026-03-29T03:30:00.25+02:00", "nanoseconds")
}

@test fn the_overlap() {
    // Europe/Paris, 25 October 2026: at 01:00 UTC the clocks go from
    // 03:00 back to 02:00, and 02:00 to 02:59:59 happen twice.
    let paris = posix("CET-1CEST,M3.5.0,M10.5.0/3")
    let wall = datetime(2026, 10, 25, 2, 30, 0)
    match paris.resolve(wall) {
        Overlap(earlier, later) => assert(earlier == 1792888200 && later == 1792891800, f"{earlier} {later}")
        _                       => panic("02:30 did not happen twice")
    }
    assert(zoned(wall, paris).format_zone(paris) == "2026-10-25T02:30:00+02:00 CEST", "the first time")
    assert(zoned_pick(wall, paris, Pick.Earlier).format_zone(paris) == "2026-10-25T02:30:00+02:00 CEST", "earlier")
    assert(zoned_pick(wall, paris, Pick.Later).format_zone(paris) == "2026-10-25T02:30:00+01:00 CET", "later")
    match paris.resolve(datetime(2026, 10, 25, 1, 59, 59)) {
        One(t) => assert(t == 1792886399, f"{t}")
        _      => panic("01:59:59 happens once")
    }
    match paris.resolve(datetime(2026, 10, 25, 2, 0, 0)) {
        Overlap(earlier, later) => assert(earlier == 1792886400 && later == 1792890000, f"{earlier} {later}")
        _                       => panic("02:00:00 happens twice")
    }
    match paris.resolve(datetime(2026, 10, 25, 3, 0, 0)) {
        One(t) => assert(t == 1792893600, f"{t}")
        _      => panic("03:00:00 happens once")
    }
    // The offset the wall date carries is not looked at.
    var odd = datetime(2026, 10, 25, 2, 30, 0)
    odd.offset = -18000
    assert(zoned(odd, paris).unix() == 1792888200, "offset ignored")
    // In the south, and west of UTC: New York, 1 November 2026.
    let new_york = posix("EST5EDT,M3.2.0,M11.1.0")
    assert(zoned(datetime(2026, 11, 1, 1, 30, 0), new_york).format_zone(new_york) == "2026-11-01T01:30:00-04:00 EDT", "first")
    assert(zoned_pick(datetime(2026, 11, 1, 1, 30, 0), new_york, Pick.Later).format_zone(new_york) == "2026-11-01T01:30:00-05:00 EST", "second")
    let sydney = posix("AEST-10AEDT,M10.1.0,M4.1.0/3")
    assert(zoned(datetime(2026, 4, 5, 2, 30, 0), sydney).unix() == 1775316600, "Sydney, first")
    assert(zoned_pick(datetime(2026, 4, 5, 2, 30, 0), sydney, Pick.Later).unix() == 1775320200, "Sydney, second")
}

@test fn every_hour_comes_back() {
    // Every instant, shown on the wall and read back, is itself or one
    // of the two of an overlap; a year and more, by steps of 29 min.
    for tz in [
        "CET-1CEST,M3.5.0,M10.5.0/3",
        "AEST-10AEDT,M10.1.0,M4.1.0/3",
        "<+1030>-10:30<+11>-11,M10.1.0,M4.1.0",
        "<-02>2<-01>,M3.5.0/-1,M10.5.0/0",
        "<+1245>-12:45<+1345>,M9.5.0/2:45,M4.1.0/3:45",
        "XXX-3YYY,0/0,J365/25",
    ] {
        let z = posix(tz)
        var t = date(2099, 12, 1).unix()
        let end = date(2101, 2, 1).unix()
        var twice = 0
        while t < end {
            match z.resolve(in_zone(t, z)) {
                One(got)                => assert(got == t, f"{tz}: {t} came back as {got}")
                Overlap(earlier, later) => {
                    assert(earlier == t || later == t, f"{tz}: {t} came back as {earlier} or {later}")
                    twice += 1
                }
                Gap(_, _)               => panic(f"{tz}: {t} is shown as a time that does not exist")
            }
            t += 1740
        }
        if tz != "XXX-3YYY,0/0,J365/25" { assert(twice > 0, f"{tz}: no overlap in a year") }
    }
}

@test fn bad_names() {
    var long = strbuf()
    for _ in 0..300 { long.push("a") }
    var nul = strbuf()
    nul.push("Europe/Paris")
    nul.push_byte(0)
    nul.push("x")
    for name in [
        "",
        "/etc/passwd",
        "/usr/share/zoneinfo/Europe/Paris",
        "..",
        "../etc/passwd",
        "Europe/../../etc/passwd",
        "Europe/..",
        "a..b",
        "Europe\\Paris",
        "Europe/Paris\n",
        "Europe Paris",
        "~/zone",
        long.into_string(),
        nul.into_string(),
    ] {
        match load_zone(name) {
            Err(BadName(n)) => assert(n == name, "the name is reported")
            Err(e)          => panic(f"\"{name}\": {e.message()}")
            Ok(_)           => panic(f"\"{name}\" was loaded")
        }
    }
    match load_zone("No/Such_Zone") {
        Err(NotFound(n)) => assert(n == "No/Such_Zone", n)
        Err(e)           => panic(e.message())
        Ok(_)            => panic("No/Such_Zone was loaded")
    }
    match load_zone("../x") {
        Err(e) => assert(e.message() == "time: bad zone name \"../x\"", e.message())
        Ok(_)  => panic("loaded")
    }
}

@test fn system_zones_around_changes() {
    let paris = system_zone("Europe/Paris") or return
    expect(paris, 1774745999, 3600, "CET", false)
    expect(paris, 1774746000, 7200, "CEST", true)
    expect(paris, 1792889999, 7200, "CEST", true)
    expect(paris, 1792890000, 3600, "CET", false)
    assert(in_zone(1774746000, paris).format_zone(paris) == "2026-03-29T03:00:00+02:00 CEST", "Paris, shown")
    let new_york = system_zone("America/New_York") or return
    expect(new_york, 1772953199, -18000, "EST", false)
    expect(new_york, 1772953200, -14400, "EDT", true)
    expect(new_york, 1793512799, -14400, "EDT", true)
    expect(new_york, 1793512800, -18000, "EST", false)
    let sydney = system_zone("Australia/Sydney") or return
    expect(sydney, 1775318399, 39600, "AEDT", true)
    expect(sydney, 1775318400, 36000, "AEST", false)
    expect(sydney, 1791043199, 36000, "AEST", false)
    expect(sydney, 1791043200, 39600, "AEDT", true)
    let chatham = system_zone("Pacific/Chatham") or return
    expect(chatham, 1775311199, 49500, "+1345", true)
    expect(chatham, 1775311200, 45900, "+1245", false)
    expect(chatham, 1790431199, 45900, "+1245", false)
    expect(chatham, 1790431200, 49500, "+1345", true)
    let st_johns = system_zone("America/St_Johns") or return
    expect(st_johns, 1772947799, -12600, "NST", false)
    expect(st_johns, 1772947800, -9000, "NDT", true)
    expect(st_johns, 1793507399, -9000, "NDT", true)
    expect(st_johns, 1793507400, -12600, "NST", false)
    // No daylight saving: half and three quarters of an hour, and none.
    let kolkata = system_zone("Asia/Kolkata") or return
    expect(kolkata, 1782864000, 19800, "IST", false)
    assert(in_zone(1782864000, kolkata).format() == "2026-07-01T05:30:00+05:30", "Kolkata, shown")
    let kathmandu = system_zone("Asia/Kathmandu") or return
    expect(kathmandu, 1782864000, 20700, "+0545", false)
    let tokyo = system_zone("Asia/Tokyo") or return
    expect(tokyo, 1782864000, 32400, "JST", false)
    expect(tokyo, 1767225600, 32400, "JST", false)
    // The gap and the overlap, from the file's own table.
    assert(zoned(datetime(2026, 3, 29, 2, 30, 0), paris).format_zone(paris) == "2026-03-29T03:30:00+02:00 CEST", "gap")
    assert(zoned(datetime(2026, 10, 25, 2, 30, 0), paris).format_zone(paris) == "2026-10-25T02:30:00+02:00 CEST", "overlap, first")
    assert(zoned_pick(datetime(2026, 10, 25, 2, 30, 0), paris, Pick.Later).format_zone(paris) == "2026-10-25T02:30:00+01:00 CET", "overlap, second")
    assert(zoned(datetime(2026, 11, 1, 1, 30, 0), st_johns).format() == "2026-11-01T01:30:00-02:30", "St John's, first")
    // A directory of the database is not a zone.
    match load_zone("Europe") {
        Err(NotFound(_)) => { }
        Err(e)           => panic(e.message())
        Ok(_)            => panic("a directory was loaded")
    }
}

@test fn system_zones_in_history() {
    // Before 1970, and before standard time: local mean time.
    let paris = system_zone("Europe/Paris") or return
    expect(paris, -315619200, 3600, "CET", false)
    expect(paris, -836438400, 7200, "CEST", true)
    expect(paris, -2208988800, 561, "PMT", false)
    expect(paris, -5364662400, 561, "LMT", false)
    assert(in_zone(-5364662400, paris).format_zone(paris) == "1800-01-01T00:09:21+00:09:21 LMT", "Paris in 1800")
    let new_york = system_zone("America/New_York") or return
    expect(new_york, -299894400, -14400, "EDT", true)
    expect(new_york, -5364662400, -17762, "LMT", false)
    assert(in_zone(-5364662400, new_york).format_zone(new_york) == "1799-12-31T19:03:58-04:56:02 LMT", "New York in 1800")
    let sydney = system_zone("Australia/Sydney") or return
    expect(sydney, -315619200, 36000, "AEST", false)
    expect(sydney, -5364662400, 36292, "LMT", false)
    let kolkata = system_zone("Asia/Kolkata") or return
    expect(kolkata, -852076800, 23400, "+0630", true)
    expect(kolkata, -5364662400, 21208, "LMT", false)
    let kathmandu = system_zone("Asia/Kathmandu") or return
    expect(kathmandu, 315532800, 19800, "+0530", false)
    expect(kathmandu, -2208988800, 20476, "LMT", false)
    let chatham = system_zone("Pacific/Chatham") or return
    expect(chatham, -315619200, 45900, "+1245", false)
    expect(chatham, -3786825600, 44028, "LMT", false)
    let st_johns = system_zone("America/St_Johns") or return
    expect(st_johns, -315619200, -12600, "NST", false)
    expect(st_johns, -3786825600, -12652, "LMT", false)
    let tokyo = system_zone("Asia/Tokyo") or return
    expect(tokyo, -315619200, 32400, "JST", false)
    expect(tokyo, -2840140800, 33539, "LMT", false)
}
