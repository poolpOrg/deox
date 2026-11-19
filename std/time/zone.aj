// Named time zones from the IANA database, read from the system's
// compiled TZif files (RFC 8536). A zone is a table of the instants
// at which its offset changed, the local time type in force after
// each, and a POSIX TZ rule for every instant after the last of them.
// Leap-second records are read past and not applied: instants are
// Unix time, as everywhere else in this package.
import "io"
import "os"

/// Why a zone could not be had.
pub enum ZoneError {
    /// The name is not one a zone can have: empty, absolute, with a
    /// `..` in it, or with a byte outside letters, digits and `_+-./`.
    BadName(name: string)
    /// No directory searched holds a file of that name.
    NotFound(name: string)
    /// The file is there and could not be read.
    Io(path: string, err: io.Error)
    /// The data is not a TZif file, or the text not a POSIX TZ string.
    Malformed(why: string)
}

/// The error in words, with the name, path or reason it carries.
pub fn (e: ZoneError) message() -> string {
    return match e {
        BadName(name)  => f"time: bad zone name \"{name}\""
        NotFound(name) => f"time: unknown zone \"{name}\""
        Io(path, err)  => f"time: reading {path}: {err.message()}"
        Malformed(why) => f"time: malformed zone: {why}"
    }
}

/// A local time type: an offset east of UTC in seconds, whether it is
/// daylight saving time, and what the zone calls it.
struct ZoneType {
    offset: int
    dst: bool
    abbrev: string
}

/// The day of a year on which a POSIX TZ rule changes the clock.
enum RuleDay {
    /// Jn: day 1 to 365, 29 February never counted.
    Julian(n: int)
    /// n: day 0 to 365, 29 February counted in leap years.
    Counted(n: int)
    /// Mm.w.d: weekday d (Sunday 0) of week w of month m; week 5 is
    /// the last one the month has.
    Weekday(m: int, w: int, d: int)
}

/// A change of the clock: a day, and seconds after its local midnight.
struct Change {
    on: RuleDay
    secs: int
}

/// A POSIX TZ string: standard time, and when there is a dst, the two
/// changes of every year.
struct Rule {
    std: ZoneType
    dst: ZoneType
    has_dst: bool
    start: Change
    end: Change
}

/// A time zone: what the clocks of a place show at any instant.
pub struct Zone {
    id: string
    /// The instants of change, ascending, and the type from each on.
    trans: List[int]
    idx: List[size]
    /// Never empty; the first serves every instant before trans[0].
    types: List[ZoneType]
    /// Serves every instant from the last transition on.
    rule: Option[Rule]
}

/// What serves an instant: a type of the table, or a side of the rule.
enum Served {
    Type(i: size)
    RuleStd
    RuleDst
}

/// Offsets beyond these are refused when a zone is read (RFC 8536
/// §3.2 gives the range POSIX allows: -25 h to +26 h, exclusive).
let min_offset: int = -89999
let max_offset: int = 93599

/// The rule of a zone is worked out for instants within this many
/// seconds of 1970, some 126 thousand million years.
let far: int = 4000000000000000000

/// No TZif file is near this size; a larger one is not read.
let max_tzif: size = 1048576

// ---------------------------------------------------------------------
// Constructors

/// A zone that is always offset seconds east of UTC and calls itself
/// name.
pub fn fixed_zone(name: string, offset: int) -> Zone {
    var types = List[ZoneType]()
    types.push(ZoneType{ offset: offset, dst: false, abbrev: name.copy() })
    return Zone{ id: name.copy(), trans: List[int](), idx: List[size](), types: types, rule: None }
}

/// UTC.
pub fn utc_zone() -> Zone {
    return fixed_zone("UTC", 0)
}

/// The zone a POSIX TZ string describes, such as
/// `EST5EDT,M3.2.0,M11.1.0` or `<+0530>-5:30`, with the extension
/// of TZif version 3 that lets a change fall from -167 to 167 hours
/// from midnight. A dst with no rule changes as tzcode has it:
/// `M3.2.0,M11.1.0`.
pub fn posix_zone(tz: string) -> Result[Zone, ZoneError] {
    let rule = parse_rule(tz, true) or return Err(ZoneError.Malformed(f"bad TZ string \"{tz}\""))
    var types = List[ZoneType]()
    types.push(rule.std.copy())
    return Ok(Zone{ id: tz.copy(), trans: List[int](), idx: List[size](), types: types, rule: Some(rule) })
}

fn name_byte_ok(c: u8) -> bool {
    return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '+' || c == '-' || c == '.' || c == '/'
}

/// Whether name can only ever name a file under a zoneinfo directory.
fn zone_name_ok(name: string) -> bool {
    if name.len() == 0 || name.len() > 255 || name[0] == '/' { return false }
    for i in 0..name.len() {
        if !name_byte_ok(name[i]) { return false }
        if name[i] == '.' && i + 1 < name.len() && name[i + 1] == '.' { return false }
    }
    return true
}

/// The file at path, or an error when it is larger than max_tzif.
fn read_bounded(path: string) -> Result[string, ZoneError] {
    let f = match os.open(path) {
        Ok(f)  => f
        Err(e) => return Err(ZoneError.Io(path.copy(), e))
    }
    defer f.close()
    var sb = strbuf()
    loop {
        let chunk = match f.read(65536) {
            Ok(c)  => c
            Err(e) => return Err(ZoneError.Io(path.copy(), e))
        }
        if chunk.len() == 0 { break }
        sb.push(chunk)
        if sb.len() > max_tzif { return Err(ZoneError.Malformed(f"{path} is larger than {max_tzif} bytes")) }
    }
    return Ok(sb.into_string())
}

/// The zone the IANA database calls name, such as `Europe/Paris`,
/// from the first of these directories that has it:
/// `$ALJUNA_ZONEINFO`, `$ZONEINFO`, `/usr/share/zoneinfo`,
/// `/usr/lib/zoneinfo`, `/usr/share/lib/zoneinfo`, `/etc/zoneinfo`.
/// Windows keeps no such database, so there one of the two variables
/// has to name a directory of TZif files (the `zoneinfo` of a tzdata
/// package, or of MSYS2). `UTC` needs no file. A
/// name that is absolute or has `..` in it is refused before any file
/// is looked for, and a file that is found and is not a valid TZif
/// file is an error, not a reason to look further.
pub fn load_zone(name: string) -> Result[Zone, ZoneError] {
    if !zone_name_ok(name) { return Err(ZoneError.BadName(name.copy())) }
    if name == "UTC" { return Ok(utc_zone()) }
    var dirs = List[string]()
    if let Some(dir) = os.env("ALJUNA_ZONEINFO") {
        if dir.len() > 0 { dirs.push(dir.copy()) }
    }
    if let Some(dir) = os.env("ZONEINFO") {
        if dir.len() > 0 { dirs.push(dir.copy()) }
    }
    dirs.push("/usr/share/zoneinfo")
    dirs.push("/usr/lib/zoneinfo")
    dirs.push("/usr/share/lib/zoneinfo")
    dirs.push("/etc/zoneinfo")
    for dir in dirs {
        let path = f"{dir}/{name}"
        if !os.is_file(path) { continue }
        let data = read_bounded(path)?
        return parse_tzif(name, data)
    }
    return Err(ZoneError.NotFound(name.copy()))
}

// ---------------------------------------------------------------------
// TZif

fn malformed[T](why: string) -> Result[T, ZoneError] {
    return Err(ZoneError.Malformed(why.copy()))
}

/// The four bytes at `at`, big-endian, unsigned and signed.
fn be_u32(s: string, at: size) -> int {
    return (int(s[at]) << 24) | (int(s[at + 1]) << 16) | (int(s[at + 2]) << 8) | int(s[at + 3])
}

fn be_i32(s: string, at: size) -> int {
    let v = be_u32(s, at)
    return if v >= 2147483648 { v - 4294967296 } else { v }
}

/// The eight bytes at `at`, big-endian and signed.
fn be_i64(s: string, at: size) -> int {
    return be_i32(s, at) * 4294967296 + be_u32(s, at + 4)
}

/// A TZif header: the version byte and the six counts.
struct Header {
    version: u8
    isutcnt: size
    isstdcnt: size
    leapcnt: size
    timecnt: size
    typecnt: size
    charcnt: size
}

/// A count of a header, refused when it is larger than the data, so
/// that sums and products of the counts cannot overflow.
fn read_count(data: string, at: size) -> Result[size, ZoneError] {
    let n = be_u32(data, at)
    if n > int(data.len()) { return malformed("a count is larger than the file") }
    return Ok(size(n))
}

/// The header at `at`.
fn read_header(data: string, at: size) -> Result[Header, ZoneError] {
    if at > data.len() || data.len() - at < 44 { return malformed("truncated header") }
    if data[at] != 'T' || data[at + 1] != 'Z' || data[at + 2] != 'i' || data[at + 3] != 'f' { return malformed("no TZif magic") }
    let version = data[at + 4]
    if version != 0 && (version < '2' || version > '9') { return malformed(f"unknown version byte {version}") }
    return Ok(Header{ version: version, isutcnt: read_count(data, at + 20)?, isstdcnt: read_count(data, at + 24)?, leapcnt: read_count(data, at + 28)?, timecnt: read_count(data, at + 32)?, typecnt: read_count(data, at + 36)?, charcnt: read_count(data, at + 40)? })
}

/// The length of the data block a header announces, with times of
/// width bytes.
fn block_len(h: Header, width: size) -> size {
    return h.timecnt * width + h.timecnt + h.typecnt * 6 + h.charcnt + h.leapcnt * (width + 4) + h.isstdcnt + h.isutcnt
}

/// The zone in the bytes of a TZif file, version 1, 2 or 3 (and
/// later versions read as 3), to be known as name. Version 1 is read
/// from its 32-bit block; later versions from the 64-bit block and the
/// TZ string after it. Anything the format forbids is Malformed:
/// short data, counts that do not fit, transitions out of order, a
/// type or abbreviation index out of range, an offset no zone has.
pub fn parse_tzif(name: string, data: string) -> Result[Zone, ZoneError] {
    var h = read_header(data, 0)?
    var at: size = 44
    var width: size = 4
    if h.version != 0 {
        let skip = block_len(h, 4)
        if skip > data.len() - at { return malformed("truncated 32-bit block") }
        at += skip
        h = read_header(data, at)?
        if h.version == 0 { return malformed("second header is version 1") }
        at += 44
        width = 8
    }
    if block_len(h, width) > data.len() - at { return malformed("truncated data block") }
    if h.typecnt == 0 { return malformed("no local time types") }
    if h.typecnt > 256 { return malformed("more than 256 local time types") }
    if h.charcnt == 0 { return malformed("no abbreviations") }
    if h.isstdcnt != 0 && h.isstdcnt != h.typecnt { return malformed("standard/wall count does not match the types") }
    if h.isutcnt != 0 && h.isutcnt != h.typecnt { return malformed("UT/local count does not match the types") }

    var trans = List[int]()
    for i in 0..h.timecnt {
        let t = if width == 8 { be_i64(data, at + i * 8) } else { be_i32(data, at + i * 4) }
        if i > 0 && t <= trans[i - 1] { return malformed("transition times are not ascending") }
        trans.push(t)
    }
    at += h.timecnt * width
    var idx = List[size]()
    for i in 0..h.timecnt {
        let k = size(data[at + i])
        if k >= h.typecnt { return malformed("transition names a type that is not there") }
        idx.push(k)
    }
    at += h.timecnt
    let chars = at + h.typecnt * 6
    var types = List[ZoneType]()
    for i in 0..h.typecnt {
        let rec = at + i * 6
        let offset = be_i32(data, rec)
        if offset < min_offset || offset > max_offset { return malformed(f"offset {offset} is out of range") }
        if data[rec + 4] > 1 { return malformed("daylight saving flag is neither 0 nor 1") }
        let start = size(data[rec + 5])
        if start >= h.charcnt { return malformed("abbreviation index is out of range") }
        var end = start
        while end < h.charcnt && data[chars + end] != 0 { end += 1 }
        if end == h.charcnt { return malformed("abbreviation is not terminated") }
        types.push(ZoneType{ offset: offset, dst: data[rec + 4] == 1, abbrev: data[chars + start..chars + end].copy() })
    }
    at = chars + h.charcnt + h.leapcnt * (width + 4)
    for i in 0..h.isstdcnt + h.isutcnt {
        if data[at + i] > 1 { return malformed("indicator is neither 0 nor 1") }
    }
    at += h.isstdcnt + h.isutcnt

    var rule: Option[Rule] = None
    if h.version != 0 {
        if at >= data.len() || data[at] != '\n' { return malformed("no footer") }
        var end = at + 1
        while end < data.len() && data[end] != '\n' { end += 1 }
        if end == data.len() { return malformed("footer is not terminated") }
        if end > at + 1 {
            let tz = data[at + 1..end]
            let parsed = parse_rule(tz, h.version >= '3') or return malformed(f"bad TZ string \"{tz}\" in the footer")
            rule = Some(parsed)
        }
    }
    return Ok(Zone{ id: name.copy(), trans: trans, idx: idx, types: types, rule: rule })
}

// ---------------------------------------------------------------------
// POSIX TZ strings

fn is_alpha(c: u8) -> bool {
    return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

fn is_digit(c: u8) -> bool {
    return c >= '0' && c <= '9'
}

/// A zone abbreviation at pos: three or more letters, or `<...>`
/// around three or more letters, digits and signs.
fn tz_name(s: string, pos: inout size) -> Option[string] {
    if pos < s.len() && s[pos] == '<' {
        let start = pos + 1
        var end = start
        while end < s.len() && (is_alpha(s[end]) || is_digit(s[end]) || s[end] == '+' || s[end] == '-') { end += 1 }
        if end >= s.len() || s[end] != '>' || end - start < 3 { return None }
        pos = end + 1
        return Some(s[start..end].copy())
    }
    let start = pos
    while pos < s.len() && is_alpha(s[pos]) { pos += 1 }
    if pos - start < 3 { return None }
    return Some(s[start..pos].copy())
}

/// One to digits decimal digits at pos, no more than max.
fn tz_number(s: string, pos: inout size, digits: size, max: int) -> Option[int] {
    let start = pos
    var v = 0
    while pos < s.len() && is_digit(s[pos]) && pos - start < digits {
        v = v * 10 + int(s[pos] - '0')
        pos += 1
    }
    if pos == start || v > max { return None }
    return Some(v)
}

/// `[+-]hh[:mm[:ss]]` at pos, in seconds; a sign only when signed, and
/// no more hours than max_hours.
fn tz_time(s: string, pos: inout size, signed: bool, max_hours: int) -> Option[int] {
    var sign = 1
    if signed && pos < s.len() && (s[pos] == '+' || s[pos] == '-') {
        if s[pos] == '-' { sign = -1 }
        pos += 1
    }
    var secs = (tz_number(s, &pos, 3, max_hours) or return None) * 3600
    if pos < s.len() && s[pos] == ':' {
        pos += 1
        secs += (tz_number(s, &pos, 2, 59) or return None) * 60
        if pos < s.len() && s[pos] == ':' {
            pos += 1
            secs += tz_number(s, &pos, 2, 59) or return None
        }
    }
    return Some(sign * secs)
}

/// `Jn`, `n` or `Mm.w.d` at pos, then an optional `/time`, which is
/// 02:00:00 when absent. ext admits the times of TZif version 3.
fn tz_change(s: string, pos: inout size, ext: bool) -> Option[Change] {
    if pos >= s.len() { return None }
    var on = RuleDay.Counted(n: 0)
    if s[pos] == 'J' {
        pos += 1
        let n = tz_number(s, &pos, 3, 365) or return None
        if n < 1 { return None }
        on = RuleDay.Julian(n: n)
    } else if s[pos] == 'M' {
        pos += 1
        let m = tz_number(s, &pos, 2, 12) or return None
        if m < 1 || pos >= s.len() || s[pos] != '.' { return None }
        pos += 1
        let w = tz_number(s, &pos, 1, 5) or return None
        if w < 1 || pos >= s.len() || s[pos] != '.' { return None }
        pos += 1
        let d = tz_number(s, &pos, 1, 6) or return None
        on = RuleDay.Weekday(m: m, w: w, d: d)
    } else {
        on = RuleDay.Counted(n: tz_number(s, &pos, 3, 365) or return None)
    }
    var secs = 7200
    if pos < s.len() && s[pos] == '/' {
        pos += 1
        secs = tz_time(s, &pos, ext, if ext { 167 } else { 24 }) or return None
    }
    return Some(Change{ on: on, secs: secs })
}

/// The rule a whole POSIX TZ string spells, or None. The offsets in
/// the string count west of UTC and are stored east of it.
fn parse_rule(s: string, ext: bool) -> Option[Rule] {
    var pos: size = 0
    let std_name = tz_name(s, &pos) or return None
    let std_off = 0 - (tz_time(s, &pos, true, 24) or return None)
    let unused = Change{ on: RuleDay.Counted(n: 0), secs: 0 }
    if pos == s.len() {
        return Some(Rule{ std: ZoneType{ offset: std_off, dst: false, abbrev: std_name.copy() }, dst: ZoneType{ offset: std_off, dst: false, abbrev: std_name }, has_dst: false, start: unused, end: unused })
    }
    let dst_name = tz_name(s, &pos) or return None
    var dst_off = std_off + 3600
    if pos < s.len() && s[pos] != ',' {
        dst_off = 0 - (tz_time(s, &pos, true, 24) or return None)
    }
    var start = Change{ on: RuleDay.Weekday(m: 3, w: 2, d: 0), secs: 7200 }
    var end = Change{ on: RuleDay.Weekday(m: 11, w: 1, d: 0), secs: 7200 }
    if pos < s.len() {
        if s[pos] != ',' { return None }
        pos += 1
        start = tz_change(s, &pos, ext) or return None
        if pos >= s.len() || s[pos] != ',' { return None }
        pos += 1
        end = tz_change(s, &pos, ext) or return None
        if pos != s.len() { return None }
    }
    return Some(Rule{ std: ZoneType{ offset: std_off, dst: false, abbrev: std_name }, dst: ZoneType{ offset: dst_off, dst: true, abbrev: dst_name }, has_dst: true, start: start, end: end })
}

/// The day, counted from 1970-01-01, of weekday d in week w of month
/// m; week 5 is the last week that has one.
fn nth_weekday(year: int, m: int, w: int, d: int) -> int {
    let first = days_from_civil(year, m, 1)
    let found = first + floor_mod(d - (first + 4), 7) + (w - 1) * 7
    return if found >= first + days_in_month(year, m) { found - 7 } else { found }
}

/// The instant of a change in a year, the clocks being offset seconds
/// east of UTC until then.
fn change_instant(c: Change, year: int, offset: int) -> int {
    let jan1 = days_from_civil(year, 1, 1)
    let day = match c.on {
        Julian(n)        => jan1 + n - 1 + (if is_leap(year) && n >= 60 { 1 } else { 0 })
        Counted(n)       => jan1 + n
        Weekday(m, w, d) => nth_weekday(year, m, w, d)
    }
    return day * 86400 + c.secs - offset
}

/// The two changes of a year, in the order they happen: each an
/// instant and whether daylight saving time begins there.
fn (r: Rule) changes(year: int) -> [2](int, bool) {
    let s = change_instant(r.start, year, r.std.offset)
    let e = change_instant(r.end, year, r.dst.offset)
    return if s <= e { [(s, true), (e, false)] } else { [(e, false), (s, true)] }
}

/// Whether the rule has daylight saving time at an instant: what the
/// latest change at or before it left. A change of one year can fall
/// in the days around another, so the neighbours are looked at too.
fn (r: Rule) dst_at(t: int) -> bool {
    if !r.has_dst { return false }
    // An instant beyond any calendar is answered as the nearest one
    // whose year can be counted in seconds without overflow.
    let secs = if t > far { far } else if t < 0 - far { 0 - far } else { t }
    let year = at(secs, 0).year
    var best = change_instant(r.start, year - 3, r.std.offset)
    var dst = true
    for y in year - 2..=year + 1 {
        for (when, to_dst) in r.changes(y) {
            if when <= secs && when >= best {
                best = when
                dst = to_dst
            }
        }
    }
    return dst
}

// ---------------------------------------------------------------------
// Lookup

/// How many transitions are at or before secs.
fn (z: Zone) passed(secs: int) -> size {
    var lo: size = 0
    var hi = z.trans.len()
    while lo < hi {
        let mid = lo + (hi - lo) / 2
        if z.trans[mid] <= secs { lo = mid + 1 } else { hi = mid }
    }
    return lo
}

fn (z: Zone) served(secs: int) -> Served {
    let n = z.passed(secs)
    if n == z.trans.len() {
        if let Some(rule) = z.rule {
            return if rule.dst_at(secs) { Served.RuleDst } else { Served.RuleStd }
        }
    }
    return Served.Type(i: if n == 0 { 0 } else { z.idx[n - 1] })
}

/// The name the zone was loaded or made under.
pub fn (z: Zone) name() -> string {
    return z.id.copy()
}

/// The standard or the daylight saving side of the rule.
fn (z: Zone) rule_offset(dst: bool) -> int {
    if let Some(rule) = z.rule {
        return if dst { rule.dst.offset } else { rule.std.offset }
    }
    return 0
}

fn (z: Zone) rule_abbrev(dst: bool) -> string {
    if let Some(rule) = z.rule {
        return if dst { rule.dst.abbrev.copy() } else { rule.std.abbrev.copy() }
    }
    return ""
}

/// Seconds east of UTC in the zone at the Unix time secs.
pub fn (z: Zone) offset_at(secs: int) -> int {
    return match z.served(secs) {
        Type(i) => z.types[i].offset
        RuleStd => z.rule_offset(false)
        RuleDst => z.rule_offset(true)
    }
}

/// What the zone calls its time at the Unix time secs: `CET`, `CEST`,
/// `+0545`.
pub fn (z: Zone) abbrev_at(secs: int) -> string {
    return match z.served(secs) {
        Type(i) => z.types[i].abbrev.copy()
        RuleStd => z.rule_abbrev(false)
        RuleDst => z.rule_abbrev(true)
    }
}

/// Whether daylight saving time is in force in the zone at the Unix
/// time secs.
pub fn (z: Zone) is_dst_at(secs: int) -> bool {
    return match z.served(secs) {
        Type(i) => z.types[i].dst
        RuleStd => false
        RuleDst => true
    }
}

/// The date at Unix time secs as the clocks of zone show it.
pub fn in_zone(secs: int, zone: Zone) -> Date {
    return at(secs, zone.offset_at(secs))
}

/// The same instant as the clocks of zone show it.
pub fn (d: Date) in_zone(zone: Zone) -> Date {
    var out = in_zone(d.unix(), zone)
    out.nanos = d.nanos
    return out
}

// ---------------------------------------------------------------------
// From a wall clock to an instant

/// The instants at which the clocks of a zone show a wall-clock time.
pub enum Resolved {
    /// The usual case: one instant, at Unix time secs.
    One(secs: int)
    /// The clocks jumped over this time (spring forward) and never
    /// showed it. later reads it with the offset from before the jump,
    /// and so falls after it by as much as the time was into the gap;
    /// earlier reads it with the offset after, and falls before.
    Gap(earlier: int, later: int)
    /// The clocks were set back (fall back) and showed this time
    /// twice: at earlier before the change, and at later after it.
    Overlap(earlier: int, later: int)
}

/// Which instant to take when a wall-clock time has none or two.
pub enum Pick {
    /// The earlier in an overlap and the later in a gap: time moves
    /// forward by what was asked, as java.time and RFC 5545 do it.
    Compatible
    /// The earlier of the two instants, in an overlap or a gap.
    Earlier
    /// The later of the two.
    Later
}

/// A change of offset: its instant and the offsets on each side.
struct Shift {
    when: int
    before: int
    after: int
}

/// The changes of offset after lo and up to hi, in order.
fn (z: Zone) shifts(lo: int, hi: int) -> List[Shift] {
    var whens = List[int]()
    for i in z.passed(lo)..z.passed(hi) { whens.push(z.trans[i]) }
    if let Some(rule) = z.rule {
        if rule.has_dst {
            for y in at(lo, 0).year - 1..=at(hi, 0).year + 1 {
                for (when, _) in rule.changes(y) {
                    if when > lo && when <= hi && z.passed(when) == z.trans.len() && !whens.contains(when) { whens.push(when) }
                }
            }
        }
    }
    var out = List[Shift]()
    for when in whens {
        let s = Shift{ when: when, before: z.offset_at(when - 1), after: z.offset_at(when) }
        if s.before != s.after { out.push(s) }
    }
    return out
}

/// The calendar fields of a date as seconds, its offset left out.
fn wall_seconds(d: Date) -> int {
    return days_from_civil(d.year, d.month, d.day) * 86400 + d.hour * 3600 + d.minute * 60 + d.second
}

/// The instants at which the clocks of the zone show the calendar
/// date and time of wall, whose own offset is not looked at.
pub fn (z: Zone) resolve(wall: Date) -> Resolved {
    let local = wall_seconds(wall)
    // No offset is two days long, so every instant that could show
    // this wall time, and every change that could hide it, is here.
    let lo = local - 172800
    let shifts = z.shifts(lo, local + 172800)
    var offsets = List[int]()
    offsets.push(z.offset_at(lo))
    for s in shifts {
        if !offsets.contains(s.after) { offsets.push(s.after) }
    }
    var found = false
    var first = 0
    var last = 0
    for off in offsets {
        let t = local - off
        if z.offset_at(t) != off { continue }
        if !found || t < first { first = t }
        if !found || t > last { last = t }
        found = true
    }
    if found {
        return if first == last { Resolved.One(secs: first) } else { Resolved.Overlap(earlier: first, later: last) }
    }
    for s in shifts {
        if s.when + s.before <= local && local < s.when + s.after {
            return Resolved.Gap(earlier: local - s.after, later: local - s.before)
        }
    }
    return Resolved.One(secs: local - z.offset_at(lo))
}

/// The date whose calendar fields are those of wall on the clocks of
/// zone; the offset of wall is not looked at. A time the clocks showed
/// twice is the first of the two, and a time they jumped over is moved
/// forward by the length of the jump: Pick.Compatible.
pub fn zoned(wall: Date, zone: Zone) -> Date {
    return zoned_pick(wall, zone, Pick.Compatible)
}

/// As zoned, choosing between the two instants of an overlap or a gap.
pub fn zoned_pick(wall: Date, zone: Zone, pick: Pick) -> Date {
    let secs = match zone.resolve(wall) {
        One(t)                  => t
        Gap(earlier, later)     => match pick {
            Earlier => earlier
            _       => later
        }
        Overlap(earlier, later) => match pick {
            Later => later
            _     => earlier
        }
    }
    var out = in_zone(secs, zone)
    out.nanos = wall.nanos
    return out
}

// ---------------------------------------------------------------------
// Formatting

/// The instant as the clocks of zone show it, in RFC 3339 with the
/// offset always numeric, then the zone's abbreviation:
/// `2026-07-01T14:00:00+02:00 CEST`, `2026-01-01T12:00:00+00:00 UTC`.
/// An offset that is not whole minutes shows its seconds, as the
/// local mean times do: `1900-01-01T00:09:21+00:09:21 LMT`.
pub fn (d: Date) format_zone(zone: Zone) -> string {
    let secs = d.unix()
    let off = zone.offset_at(secs)
    var shown = at(secs + off, 0)
    shown.nanos = d.nanos
    var sb = strbuf()
    let text = shown.format()
    sb.push(text[..text.len() - 1])
    let abs = if off < 0 { 0 - off } else { off }
    sb.push(if off < 0 { "-" } else { "+" })
    sb.push(f"{pad2(abs / 3600)}:{pad2((abs / 60) % 60)}")
    if abs % 60 != 0 { sb.push(f":{pad2(abs % 60)}") }
    sb.push(" ")
    sb.push(zone.abbrev_at(secs))
    return sb.into_string()
}
