// zip archives: read from a file or from a string that holds one,
// written as a stream through any io.Writer, and extracted under the
// same rules as tar.
//
//   let a = zip.open("site.zip")?                    // or zip.read(bytes)
//   let data = a.read_entry(a.find("index.html") or 0)?
//   let report = zip.extract(a, "dest", zip.options())?
//
//   var w = zip.writer(file)
//   w.add(zip.member("hello.txt"), "hello\n")?
//   w.close()?
//
// A zip file is read from its end: the central directory there lists
// every member, and a reader needs random access to follow it. Here
// that is an io.ReaderAt: open reads the file at path a piece at a
// time, the directory first and then each member as it is asked for,
// so an archive is never in memory whole; read does the same over a
// string, and read_from over any ReaderAt. Reading
// understands stored and deflated members, ZIP64 sizes and offsets,
// data descriptors, the UTF-8 flag, DOS and extended (Unix)
// timestamps, and Unix modes and symbolic links from the external
// attributes; data in front of the archive, as in a self-extracting
// file, is skipped. Every member's CRC-32 and length are verified.
// Writing produces deflated or stored members, ZIP64 where a size, an
// offset or the count needs it, and members streamed with a data
// descriptor when their size is not known in advance.
//
// Encrypted members are not supported, neither the old ZipCrypto nor
// WinZip's AES: they are listed (Entry.encrypted) and reading one is an
// Unsupported error. Archives split over several disks, and methods
// other than stored and deflate, are Unsupported as well.
//
// An archive is hostile input. read refuses a directory that lies
// outside the file or announces more members than its bytes could
// describe, a member whose local header disagrees on the name or lies
// outside the file, and members that overlap, which is how a small file
// claims petabytes. Memory is the central directory while it is
// parsed, about 150 bytes for each member listed, and one member's
// compressed data and content at a time, which the caller caps: read_entry stops at default_max (1 GiB), read_entry_max at the
// cap given, and a member that inflates to more than its directory
// entry says is an error at that point. extract adds a cap on the
// members, on the bytes written in all, and on the ratio of a member's
// size to its compressed size.
import "archive"
import "binary"
import "flate"
import "hash"
import "io"
import "os"
import "strings"
import "time"

/// The most bytes read_entry gives back for one member: 1 GiB.
pub let default_max: size = 1073741824

/// Why an archive could not be read or written.
pub enum Error {
    /// The file system, the source or the sink failed.
    Io(io.Error)
    /// The file is not a zip archive, or its structure is broken at
    /// byte `at`.
    Format(at: size, why: string)
    /// The archive or the member `name` uses what this package does
    /// not read: encryption, another compression method, several
    /// disks.
    Unsupported(name: string, why: string)
    /// The compressed data of the member `name` is bad, or is not the
    /// length the directory says.
    Corrupt(name: string, why: string)
    /// The member `name` does not have the CRC-32 the directory
    /// records.
    Checksum(name: string)
    /// A cap was passed.
    Limit(why: string)
    /// A member that cannot be written, or a Writer used out of order.
    Entry(why: string)
}

/// The error as one line starting with "zip: ".
pub fn (e: Error) message() -> string {
    return match e {
        Io(inner)              => f"zip: {inner.message()}"
        Format(at, why)        => f"zip: {why} (at byte {at})"
        Unsupported(name, why) => if name.len() == 0 { f"zip: {why}" } else { f"zip: {name}: {why}" }
        Corrupt(name, why)     => f"zip: {name}: {why}"
        Checksum(name)         => f"zip: {name}: the checksum does not match"
        Limit(why)             => f"zip: {why}"
        Entry(why)             => f"zip: {why}"
    }
}

/// The compression method of a stored member: none.
pub let stored: int = 0
/// The compression method DEFLATE.
pub let deflated: int = 8

/// One member as the central directory lists it.
pub struct Entry {
    /// The member's name; a directory's ends in a slash.
    pub name: string
    /// The member's comment; empty for none.
    pub comment: string
    /// The compression method: stored, deflated, or one this package
    /// does not read.
    pub method: int
    /// The CRC-32 of the content.
    pub crc32: u32
    /// The length of the compressed data.
    pub compressed_size: size
    /// The length of the content.
    pub size: size
    /// Last modification in Unix seconds: the extended timestamp when
    /// the member has one, otherwise its DOS date and time read as UTC.
    pub modified: int
    /// Permission bits, with setuid, setgid and sticky: the member's
    /// own when it was written on Unix, otherwise 0755 for a directory,
    /// 0644 for a file and 0444 for a read-only one.
    pub mode: int
    /// Whether the member is a directory.
    pub is_dir: bool
    /// Whether the member is a symbolic link, whose content is its
    /// target.
    pub is_symlink: bool
    /// Whether the member is encrypted, and so cannot be read.
    pub encrypted: bool
    /// Whether the name and comment are flagged as UTF-8; otherwise
    /// they are in whatever code page the writer used.
    pub utf8: bool
    /// The numeric owner of the member, when the archive records one
    /// (Info-ZIP's Unix field); -1 when it does not.
    pub uid: int
    /// The numeric group, or -1.
    pub gid: int
    /// Where the compressed data starts in the file.
    data_at: size
}

/// A zip archive: its directory, and the source its members are read
/// from when they are asked for. An archive opened from a path keeps
/// the file open until it is dropped.
pub struct Archive {
    src: io.ReaderAt
    /// The members in the order of the central directory.
    pub entries: List[Entry]
    /// The archive's comment; empty for none.
    pub comment: string
}

fn bad[T](at: size, why: string) -> Result[T, Error] {
    return Err(Error.Format(at: at, why: why.copy()))
}

// dos_to_unix reads a DOS date and time as UTC. Fields out of range
// count onward, as time.Date does.
fn dos_to_unix(date: u16, clock: u16) -> int {
    let d = int(date)
    let t = int(clock)
    return time.datetime(1980 + (d >> 9), (d >> 5) & 15, d & 31, t >> 11, (t >> 5) & 63, (t & 31) * 2).unix()
}

// unix_to_dos is the DOS date and time of a Unix time, in UTC; times
// before 1980 or after 2107 become the nearest it can hold.
fn unix_to_dos(secs: int) -> (u16, u16) {
    if secs < 315532800 { return (0x21, 0) }
    if secs >= 4354819200 { return (0xFF9F, 0xBF7D) }
    let d = time.from_unix(secs)
    return (u16((d.year - 1980) << 9 | d.month << 5 | d.day), u16(d.hour << 11 | d.minute << 5 | d.second / 2))
}

let sig_local: u32 = 0x04034b50
let sig_central: u32 = 0x02014b50
let sig_end: u32 = 0x06054b50
let sig_end64: u32 = 0x06064b50
let sig_locator: u32 = 0x07064b50
let sig_descriptor: u32 = 0x08074b50

/// Opens the archive in the file at path: reads and checks its
/// directory, and leaves the members in the file until they are read.
pub fn open(path: string) -> Result[Archive, Error] {
    let f = os.open(path)?
    let n = f.size()?
    return read_from(f, n)
}

/// Reads the archive that data holds: finds and checks the central
/// directory and every member's local header, and decompresses
/// nothing yet.
pub fn read(data: string) -> Result[Archive, Error] {
    return read_from(io.string_reader(data), u64(data.len()))
}

// Exactly n bytes of src at offset `at`; an archive that ends before
// them is broken there.
fn bytes_at(src: io.ReaderAt, at: size, n: size) -> Result[string, Error] {
    let got = src.read_at(n, u64(at))?
    if got.len() != n { return bad(at, "the file ends inside the archive") }
    return Ok(got)
}

/// Reads the archive in the first n bytes of src, which it keeps to
/// read the members from: a file, a string, a section of either. The
/// directory is read and checked now, with every member's local
/// header; nothing is decompressed yet.
pub fn read_from[R: io.ReaderAt](r: own R, n: u64) -> Result[Archive, Error] {
    let src: io.ReaderAt = r
    return parse(src, size(n))
}

fn parse(src: own io.ReaderAt, n: size) -> Result[Archive, Error] {
    if n < 22 { return bad(0, "too short to be a zip file") }
    // The end record is the last thing in the file but for a comment
    // of at most 65535 bytes; the ZIP64 locator, when there is one,
    // is the 20 bytes before it. `data` is that end of the file, and
    // `shift` where it starts.
    let shift = if n > 22 + 65535 + 20 { n - 22 - 65535 - 20 } else { 0 }
    let data = bytes_at(src, shift, n - shift)?
    var eocd = n - 22
    let lowest = if n > 22 + 65535 { n - 22 - 65535 } else { 0 }
    loop {
        if data[eocd - shift] == 0x50 && binary.u32_le(data, eocd - shift) == sig_end {
            // The last such record is the one: a comment that runs
            // past the file is an error, not a reason to look further
            // back for a record that fits.
            if size(binary.u16_le(data, eocd - shift + 20)) > n - eocd - 22 { return bad(eocd, "the comment of the archive runs past the file") }
            break
        }
        if eocd == lowest { return bad(0, "not a zip file: no end of central directory") }
        eocd -= 1
    }
    let e = eocd - shift
    var count = size(binary.u16_le(data, e + 10))
    var cd_size = size(binary.u32_le(data, e + 12))
    var cd_off = size(binary.u32_le(data, e + 16))
    var disks = binary.u16_le(data, e + 4) != 0 || binary.u16_le(data, e + 6) != 0 || binary.u16_le(data, e + 8) != binary.u16_le(data, e + 10)
    let comment = data[e + 22..e + 22 + size(binary.u16_le(data, e + 20))].copy()
    // Where the directory is expected to end.
    var end = eocd
    if eocd >= 20 && binary.u32_le(data, e - 20) == sig_locator {
        let rec = binary.u64_le(data, e - 12)
        if rec > u64(eocd - 20) || u64(eocd - 20) - rec < 56 { return bad(eocd - 20, "the ZIP64 end record lies outside the file") }
        let r = size(rec)
        let big = bytes_at(src, r, 56)?
        if binary.u32_le(big, 0) != sig_end64 { return bad(r, "the ZIP64 end record is missing") }
        disks = binary.u32_le(big, 16) != 0 || binary.u32_le(big, 20) != 0 || binary.u64_le(big, 24) != binary.u64_le(big, 32)
        count = size(binary.u64_le(big, 32))
        cd_size = size(binary.u64_le(big, 40))
        cd_off = size(binary.u64_le(big, 48))
        end = r
    }
    if disks { return Err(Error.Unsupported(name: "", why: "an archive split over several disks")) }
    if cd_size > end || cd_off > end - cd_size { return bad(eocd, "the central directory lies outside the file") }
    // Data in front of the archive moves every offset by the same
    // amount, unless a directory really is where the record says.
    var base = end - cd_size - cd_off
    if base > 0 && (count == 0 || binary.u32_le(bytes_at(src, cd_off, 4)?, 0) == sig_central) { base = 0 }
    let cd_start = base + cd_off
    // The directory runs to the end record, whatever length the record
    // gives for it: some writers get that length wrong. Each member
    // takes at least 46 bytes of it.
    let cd_end = end
    if count > (cd_end - cd_start) / 46 { return bad(eocd, f"{count} members announced in a directory of {cd_end - cd_start} bytes") }
    // The directory, whole: `cd` holds it and p counts within it, so
    // the byte at p of cd is the byte at cd_start + p of the file.
    let cd = bytes_at(src, cd_start, cd_end - cd_start)?
    let cd_len = cd.len()
    var entries = List[Entry]()
    var spans = List[(size, size)]()
    var p: size = 0
    for _ in 0..count {
        if cd_len - p < 46 || binary.u32_le(cd, p) != sig_central { return bad(cd_start + p, "a directory entry is missing or cut short") }
        let made_by = binary.u16_le(cd, p + 4)
        let flags = binary.u16_le(cd, p + 8)
        let method = int(binary.u16_le(cd, p + 10))
        var csize = size(binary.u32_le(cd, p + 20))
        var usize = size(binary.u32_le(cd, p + 24))
        let nlen = size(binary.u16_le(cd, p + 28))
        let xlen = size(binary.u16_le(cd, p + 30))
        let clen = size(binary.u16_le(cd, p + 32))
        let ext = binary.u32_le(cd, p + 38)
        var off = size(binary.u32_le(cd, p + 42))
        if cd_len - p - 46 < nlen + xlen + clen { return bad(cd_start + p, "a directory entry runs past the directory") }
        let name = cd[p + 46..p + 46 + nlen]
        let extra = cd[p + 46 + nlen..p + 46 + nlen + xlen]
        var modified = dos_to_unix(binary.u16_le(cd, p + 14), binary.u16_le(cd, p + 12))
        var uid = -1
        var gid = -1
        var x: size = 0
        while x + 4 <= extra.len() {
            let id = binary.u16_le(extra, x)
            let len = size(binary.u16_le(extra, x + 2))
            if len > extra.len() - x - 4 { break }
            if id == 1 {
                // Only the fields that overflowed are there, in this
                // order.
                var q = x + 4
                let stop = x + 4 + len
                if usize == 0xFFFFFFFF {
                    if stop - q < 8 { return bad(cd_start + p, "a ZIP64 field is cut short") }
                    usize = size(binary.u64_le(extra, q))
                    q += 8
                }
                if csize == 0xFFFFFFFF {
                    if stop - q < 8 { return bad(cd_start + p, "a ZIP64 field is cut short") }
                    csize = size(binary.u64_le(extra, q))
                    q += 8
                }
                if off == 0xFFFFFFFF {
                    if stop - q < 8 { return bad(cd_start + p, "a ZIP64 field is cut short") }
                    off = size(binary.u64_le(extra, q))
                }
            } else if id == 0x5455 && len >= 5 && extra[x + 4] & 1 != 0 {
                // A signed 32-bit count of seconds.
                let t = int(binary.u32_le(extra, x + 5))
                modified = if t >= 2147483648 { t - 4294967296 } else { t }
            } else if id == 0x7875 && len >= 3 && extra[x + 4] == 1 {
                // Version 1: a length and an id, twice, each id of at
                // most eight bytes, lowest first.
                let ulen = size(extra[x + 5])
                if ulen <= 8 && len >= 3 + ulen {
                    let glen = size(extra[x + 6 + ulen])
                    if glen <= 8 && len >= 3 + ulen + glen {
                        var u: u64 = 0
                        for k in 0..ulen { u |= u64(extra[x + 6 + k]) << (8 * u64(k)) }
                        var g: u64 = 0
                        for k in 0..glen { g |= u64(extra[x + 7 + ulen + k]) << (8 * u64(k)) }
                        if u <= 0xFFFFFFFF && g <= 0xFFFFFFFF {
                            uid = int(u)
                            gid = int(g)
                        }
                    }
                }
            }
            x += 4 + len
        }
        // The local header: where the record says, before the
        // directory, and about the same member.
        if off > cd_start || cd_start - off < base + 30 { return bad(cd_start + p, f"the member {name} lies outside the file") }
        let lh = base + off
        let local = bytes_at(src, lh, 30)?
        if binary.u32_le(local, 0) != sig_local { return bad(lh, f"the member {name} has no local header") }
        let lname = size(binary.u16_le(local, 26))
        let lextra = size(binary.u16_le(local, 28))
        if cd_start - lh - 30 < lname + lextra { return bad(lh, f"the local header of {name} runs into the directory") }
        if lname != nlen || bytes_at(src, lh + 30, lname)? != name { return bad(lh, f"the local header of {name} names another member") }
        let data_at = lh + 30 + lname + lextra
        if csize > cd_start - data_at { return bad(lh, f"the data of {name} runs into the directory") }
        spans.push((lh, data_at + csize))
        var mode = 0o644
        var is_dir = nlen > 0 && name[nlen - 1] == '/'
        var is_symlink = false
        if made_by >> 8 == 3 {
            let unix = int(ext >> 16)
            mode = unix & 0o7777
            let kind = unix & 0o170000
            if kind == 0o040000 { is_dir = true }
            is_symlink = kind == 0o120000
            if unix == 0 { mode = if is_dir { 0o755 } else { 0o644 } }
        } else {
            if ext & 0x10 != 0 { is_dir = true }
            mode = if is_dir { 0o755 } else if ext & 1 != 0 { 0o444 } else { 0o644 }
        }
        entries.push(Entry{
            name: name.copy(),
            comment: cd[p + 46 + nlen + xlen..p + 46 + nlen + xlen + clen].copy(),
            method: method,
            crc32: binary.u32_le(cd, p + 16),
            compressed_size: csize,
            size: usize,
            modified: modified,
            mode: mode,
            is_dir: is_dir,
            is_symlink: is_symlink,
            encrypted: flags & 0x41 != 0 || method == 99,
            utf8: flags & 0x800 != 0,
            uid: uid,
            gid: gid,
            data_at: data_at,
        })
        p += 46 + nlen + xlen + clen
    }
    // No two members may share bytes: overlapping members are how a
    // few kilobytes claim to hold petabytes.
    spans.sort(fn(a, b) { return a.0 < b.0 })
    var reached: size = 0
    for (from, to) in spans {
        if from < reached { return bad(from, "two members overlap") }
        reached = to
    }
    return Ok(Archive{ src: src, entries: entries, comment: comment })
}

/// The index in entries of the member called name: the last one, when
/// several share it, as that is the one an extraction leaves. None
/// when there is none.
pub fn (a: Archive) find(name: string) -> Option[size] {
    var i = a.entries.len()
    while i > 0 {
        i -= 1
        if a.entries[i].name == name { return Some(i) }
    }
    return None
}

/// The content of the member at index i of entries, decompressed and
/// checked against its CRC-32 and length; at most default_max bytes.
pub fn (a: Archive) read_entry(i: size) -> Result[string, Error] {
    return a.read_entry_max(i, default_max)
}

/// read_entry with a cap of max bytes, past which the result is
/// Limit. Nothing is decompressed for a member whose directory entry
/// announces more, and a member that inflates past what its entry
/// announces is Corrupt.
pub fn (a: Archive) read_entry_max(i: size, max: size) -> Result[string, Error] {
    if i >= a.entries.len() { return Err(Error.Entry(why: f"no member at index {i}")) }
    let e = a.entries[i]
    if e.encrypted { return Err(Error.Unsupported(name: e.name.copy(), why: "the member is encrypted")) }
    if e.size > max { return Err(Error.Limit(why: f"{e.name} is {e.size} bytes, over the limit of {max}")) }
    let raw = a.src.read_at(e.compressed_size, u64(e.data_at))?
    if raw.len() != e.compressed_size { return Err(Error.Corrupt(name: e.name.copy(), why: "the file ends inside the member")) }
    var content = ""
    if e.method == stored {
        if e.compressed_size != e.size { return Err(Error.Corrupt(name: e.name.copy(), why: "a stored member whose two sizes differ")) }
        content = raw
    } else if e.method == deflated {
        var out = strbuf()
        match flate.inflate_into(&out, raw, e.size) {
            Ok(_)             => { }
            Err(TooLarge(_))  => return Err(Error.Corrupt(name: e.name.copy(), why: f"more data than the {e.size} bytes the directory announces"))
            Err(Truncated(_)) => return Err(Error.Corrupt(name: e.name.copy(), why: "the compressed data ends early"))
            Err(Corrupt(why)) => return Err(Error.Corrupt(name: e.name.copy(), why: why.copy()))
        }
        content = out.into_string()
    } else {
        return Err(Error.Unsupported(name: e.name.copy(), why: f"compression method {e.method}"))
    }
    if content.len() != e.size { return Err(Error.Corrupt(name: e.name.copy(), why: f"{content.len()} bytes where the directory announces {e.size}")) }
    if hash.crc32(content) != e.crc32 { return Err(Error.Checksum(name: e.name.copy())) }
    return Ok(content)
}

/// What a Writer records about a member besides its content.
pub struct Member {
    /// The name, with forward slashes; a directory's ends in one.
    pub name: string
    /// A comment; empty for none.
    pub comment: string
    /// stored or deflated. A deflated member that does not shrink is
    /// stored instead when its content is given whole.
    pub method: int
    /// The DEFLATE level, 1 to 9.
    pub level: int
    /// Permission bits.
    pub mode: int
    /// Last modification in Unix seconds. 0 writes the earliest date
    /// the format has, 1980-01-01, and no extended timestamp, so that
    /// the same content gives the same archive.
    pub modified: int
}

/// A member called name: deflated at level 6, mode 0644, no time.
pub fn member(name: string) -> Member {
    return Member{ name: name.copy(), comment: "", method: deflated, level: 6, mode: 0o644, modified: 0 }
}

// What the central directory will say about a member written.
struct Central {
    name: string
    comment: string
    flags: u16
    method: u16
    crc: u32
    csize: size
    usize: size
    offset: size
    ext: u32
    modified: int
}

/// An archive written through an io.Writer. add writes a member whose
/// content is at hand; begin, write and end stream one whose size is
/// not known until its end; close() writes the central directory.
/// Dropping the Writer closes it too, though a failure then is lost.
pub struct Writer[W: io.Writer] {
    dst: W
    /// Bytes written so far: the offset of the next header.
    at: size
    done: List[Central]
    /// The member being streamed.
    open: bool
    cur: Central
    d: flate.Deflater
    pending: List[string]
    held: size
    closed: bool
    why: string
    /// The archive's comment, written by close().
    pub comment: string
}

fn central(m: Member, kind: int) -> Central {
    var flags: u16 = 0
    for i in 0..m.name.len() {
        if m.name[i] >= 128 { flags = 0x800 }
    }
    for i in 0..m.comment.len() {
        if m.comment[i] >= 128 { flags = 0x800 }
    }
    return Central{ name: m.name.copy(), comment: m.comment.copy(), flags: flags, method: u16(m.method), crc: 0, csize: 0, usize: 0, offset: 0, ext: u32(kind | (m.mode & 0o7777)) << 16 | (if kind == 0o040000 { 0x10 } else { 0 }), modified: m.modified }
}

/// Writes a zip archive to w.
pub fn writer[W: io.Writer](w: own W) -> Writer[W] {
    return Writer[W]{ dst: w, at: 0, done: List[Central](), open: false, cur: central(member(""), 0), d: flate.deflater(6), pending: List[string](), held: 0, closed: false, why: "", comment: "" }
}

fn check(m: Member) -> Result[(), Error] {
    if m.name.len() == 0 { return Err(Error.Entry(why: "a member without a name")) }
    if m.name.len() > 65535 || m.comment.len() > 65535 { return Err(Error.Entry(why: f"a name or comment over 65535 bytes")) }
    if m.method != stored && m.method != deflated { return Err(Error.Entry(why: f"{m.name}: compression method {m.method} is not written")) }
    if m.mode < 0 { return Err(Error.Entry(why: f"{m.name}: a negative mode")) }
    return Ok(())
}

// timestamp is the extended timestamp field, for times it can hold.
fn timestamp(sb: inout strbuf, modified: int) {
    if modified <= 0 || modified >= 2147483648 { return }
    binary.push_u16_le(&sb, 0x5455)
    binary.push_u16_le(&sb, 5)
    sb.push_byte(1)
    binary.push_u32_le(&sb, u32(modified))
}

// local_header is the header in front of a member's data. A streamed
// member does not know its sizes yet: they follow the data, and the
// ZIP64 field says they are eight bytes there.
fn local_header(c: Central, streamed: bool) -> string {
    let big = streamed || c.csize >= 0xFFFFFFFF || c.usize >= 0xFFFFFFFF
    var extra = strbuf()
    if big {
        binary.push_u16_le(&extra, 1)
        binary.push_u16_le(&extra, 16)
        binary.push_u64_le(&extra, u64(c.usize))
        binary.push_u64_le(&extra, u64(c.csize))
    }
    timestamp(&extra, c.modified)
    let (date, clock) = unix_to_dos(c.modified)
    var sb = strbuf()
    binary.push_u32_le(&sb, sig_local)
    binary.push_u16_le(&sb, if big { 45 } else { 20 })
    binary.push_u16_le(&sb, c.flags | (if streamed { 8 } else { 0 }))
    binary.push_u16_le(&sb, c.method)
    binary.push_u16_le(&sb, clock)
    binary.push_u16_le(&sb, date)
    binary.push_u32_le(&sb, c.crc)
    binary.push_u32_le(&sb, if big { 0xFFFFFFFF } else { u32(c.csize) })
    binary.push_u32_le(&sb, if big { 0xFFFFFFFF } else { u32(c.usize) })
    binary.push_u16_le(&sb, u16(c.name.len()))
    binary.push_u16_le(&sb, u16(extra.len()))
    sb.push(c.name)
    sb.push(extra.into_string())
    return sb.into_string()
}

fn (w: inout Writer[W]) put(data: string) -> Result[(), Error] {
    w.dst.write(data)?
    w.at += data.len()
    return Ok(())
}

fn (w: inout Writer[W]) ready() -> Result[(), Error] {
    if w.closed { return Err(Error.Entry(why: "the archive is closed")) }
    if w.open { return Err(Error.Entry(why: f"the member {w.cur.name} has not been ended")) }
    return Ok(())
}

// fresh makes the compressor ready for a new member at a level: the
// one the Writer has is reset when it is at that level already, which
// keeps its tables, so a thousand small members cost one allocation
// of them and not a thousand.
fn (w: inout Writer[W]) fresh(level: int) {
    let lv = if level < 0 || level > 9 { flate.default_level } else { level }
    if w.d.level() == lv {
        w.d.reset()
    } else {
        w.d = flate.deflater(lv)
    }
}

/// Writes one member whose content is data.
pub fn (w: inout Writer[W]) add(m: Member, data: string) -> Result[(), Error] {
    w.ready()?
    check(m)?
    var c = central(m, 0o100000)
    c.offset = w.at
    c.crc = hash.crc32(data)
    c.usize = data.len()
    var body = data.copy()
    if m.method == deflated && data.len() > 0 {
        w.fresh(m.level)
        var out = strbuf()
        w.d.add(&out, data, true)
        let packed = out.into_string()
        if packed.len() < data.len() { body = packed } else { c.method = u16(stored) }
    } else {
        c.method = u16(stored)
    }
    c.csize = body.len()
    w.put(local_header(c, false))?
    w.put(body)?
    w.done.push(c)
    return Ok(())
}

/// Writes a directory member; a slash is added to the name when it
/// has none. m.mode of 0644, the default of member, is written as
/// 0755.
pub fn (w: inout Writer[W]) add_dir(m: Member) -> Result[(), Error] {
    w.ready()?
    check(m)?
    var named = m.copy()
    if !strings.ends_with(named.name, "/") { named.name = named.name + "/" }
    if named.mode == 0o644 { named.mode = 0o755 }
    var c = central(named, 0o040000)
    c.offset = w.at
    c.method = u16(stored)
    w.put(local_header(c, false))?
    w.done.push(c)
    return Ok(())
}

/// Writes a symbolic link holding target, the way Unix zip tools
/// store one: a member whose content is the target.
pub fn (w: inout Writer[W]) add_symlink(m: Member, target: string) -> Result[(), Error] {
    w.ready()?
    check(m)?
    var linked = m.copy()
    linked.mode = 0o777
    var c = central(linked, 0o120000)
    c.offset = w.at
    c.method = u16(stored)
    c.crc = hash.crc32(target)
    c.usize = target.len()
    c.csize = target.len()
    w.put(local_header(c, false))?
    w.put(target)?
    w.done.push(c)
    return Ok(())
}

/// Starts a member whose content follows through write, in any number
/// of pieces, until end(). Its sizes and CRC-32 are written after its
/// data, in a data descriptor.
pub fn (w: inout Writer[W]) begin(m: Member) -> Result[(), Error] {
    w.ready()?
    check(m)?
    var c = central(m, 0o100000)
    c.offset = w.at
    c.flags |= 8
    w.put(local_header(c, true))?
    w.cur = c
    w.fresh(m.level)
    w.open = true
    return Ok(())
}

// How much of a streamed member gathers before it is compressed.
let gather: size = 262144

fn (w: inout Writer[W]) emit(last: bool) -> Result[(), Error] {
    let data = strings.join(w.pending, "")
    w.pending.clear()
    w.held = 0
    if w.cur.method == u16(stored) {
        w.cur.csize += data.len()
        return w.put(data)
    }
    var out = strbuf()
    w.d.add(&out, data, last)
    w.cur.csize += out.len()
    return w.put(out.into_string())
}

/// Adds data to the member begin started.
pub fn (w: inout Writer[W]) write_some(data: string) -> Result[(), Error] {
    if !w.open { return Err(Error.Entry(why: "no member has been begun")) }
    if data.len() == 0 { return Ok(()) }
    w.cur.crc = hash.crc32_update(w.cur.crc, data)
    w.cur.usize += data.len()
    w.pending.push(data.copy())
    w.held += data.len()
    if w.held >= gather { w.emit(false)? }
    return Ok(())
}

/// write_some as the io.Writer interface spells it; a misuse comes
/// back as io.Error.Data with the reason, which failure() has as well.
pub fn (w: inout Writer[W]) write(data: string) -> Result[(), io.Error] {
    return match w.write_some(data) {
        Ok(_)  => Ok(())
        Err(e) => {
            w.why = e.message()
            match e {
                Io(inner) => Err(inner.copy())
                _         => Err(io.Error.Data(why: e.message()))
            }
        }
    }
}

/// Why the last write failed; empty when none has.
pub fn (w: Writer[W]) failure() -> string {
    return w.why.copy()
}

/// Ends the member begin started: the rest of its data, then the data
/// descriptor.
pub fn (w: inout Writer[W]) end() -> Result[(), Error] {
    if !w.open { return Err(Error.Entry(why: "no member has been begun")) }
    w.emit(true)?
    var sb = strbuf()
    binary.push_u32_le(&sb, sig_descriptor)
    binary.push_u32_le(&sb, w.cur.crc)
    binary.push_u64_le(&sb, u64(w.cur.csize))
    binary.push_u64_le(&sb, u64(w.cur.usize))
    w.put(sb.into_string())?
    w.done.push(w.cur.copy())
    w.open = false
    return Ok(())
}

/// The writer the archive goes to: how a program that built an
/// archive in memory reads it back.
pub fn (w: Writer[W]) sink() -> borrow W {
    return w.dst
}

/// Ends the archive: a member still open is ended, then the central
/// directory is written, with the ZIP64 records when a size, an offset
/// or the number of members needs them. Writes after it are refused.
pub fn (w: inout Writer[W]) close() -> Result[(), Error] {
    if w.closed { return Ok(()) }
    if w.open { w.end()? }
    w.closed = true
    if w.comment.len() > 65535 { return Err(Error.Entry(why: "an archive comment over 65535 bytes")) }
    let start = w.at
    var sb = strbuf()
    for c in w.done {
        var extra = strbuf()
        let big = c.usize >= 0xFFFFFFFF || c.csize >= 0xFFFFFFFF || c.offset >= 0xFFFFFFFF
        if big {
            var fields = strbuf()
            if c.usize >= 0xFFFFFFFF { binary.push_u64_le(&fields, u64(c.usize)) }
            if c.csize >= 0xFFFFFFFF { binary.push_u64_le(&fields, u64(c.csize)) }
            if c.offset >= 0xFFFFFFFF { binary.push_u64_le(&fields, u64(c.offset)) }
            binary.push_u16_le(&extra, 1)
            binary.push_u16_le(&extra, u16(fields.len()))
            extra.push(fields.into_string())
        }
        timestamp(&extra, c.modified)
        let (date, clock) = unix_to_dos(c.modified)
        binary.push_u32_le(&sb, sig_central)
        // Made on Unix, by version 3.0 of the format or 4.5.
        binary.push_u16_le(&sb, 3 << 8 | (if big || c.flags & 8 != 0 { 45 } else { 30 }))
        binary.push_u16_le(&sb, if big || c.flags & 8 != 0 { 45 } else { 20 })
        binary.push_u16_le(&sb, c.flags)
        binary.push_u16_le(&sb, c.method)
        binary.push_u16_le(&sb, clock)
        binary.push_u16_le(&sb, date)
        binary.push_u32_le(&sb, c.crc)
        binary.push_u32_le(&sb, if c.csize >= 0xFFFFFFFF { 0xFFFFFFFF } else { u32(c.csize) })
        binary.push_u32_le(&sb, if c.usize >= 0xFFFFFFFF { 0xFFFFFFFF } else { u32(c.usize) })
        binary.push_u16_le(&sb, u16(c.name.len()))
        binary.push_u16_le(&sb, u16(extra.len()))
        binary.push_u16_le(&sb, u16(c.comment.len()))
        binary.push_u16_le(&sb, 0)
        binary.push_u16_le(&sb, 0)
        binary.push_u32_le(&sb, c.ext)
        binary.push_u32_le(&sb, if c.offset >= 0xFFFFFFFF { 0xFFFFFFFF } else { u32(c.offset) })
        sb.push(c.name)
        sb.push(extra.into_string())
        sb.push(c.comment)
    }
    let len = sb.len()
    let count = w.done.len()
    if count >= 0xFFFF || len >= 0xFFFFFFFF || start >= 0xFFFFFFFF {
        binary.push_u32_le(&sb, sig_end64)
        binary.push_u64_le(&sb, 44)
        binary.push_u16_le(&sb, 3 << 8 | 45)
        binary.push_u16_le(&sb, 45)
        binary.push_u32_le(&sb, 0)
        binary.push_u32_le(&sb, 0)
        binary.push_u64_le(&sb, u64(count))
        binary.push_u64_le(&sb, u64(count))
        binary.push_u64_le(&sb, u64(len))
        binary.push_u64_le(&sb, u64(start))
        binary.push_u32_le(&sb, sig_locator)
        binary.push_u32_le(&sb, 0)
        binary.push_u64_le(&sb, u64(start + len))
        binary.push_u32_le(&sb, 1)
    }
    binary.push_u32_le(&sb, sig_end)
    binary.push_u16_le(&sb, 0)
    binary.push_u16_le(&sb, 0)
    binary.push_u16_le(&sb, if count >= 0xFFFF { 0xFFFF } else { u16(count) })
    binary.push_u16_le(&sb, if count >= 0xFFFF { 0xFFFF } else { u16(count) })
    binary.push_u32_le(&sb, if len >= 0xFFFFFFFF { 0xFFFFFFFF } else { u32(len) })
    binary.push_u32_le(&sb, if start >= 0xFFFFFFFF { 0xFFFFFFFF } else { u32(start) })
    binary.push_u16_le(&sb, u16(w.comment.len()))
    sb.push(w.comment)
    return w.put(sb.into_string())
}

/// Runs when a Writer goes out of scope: closes it if close() was not
/// called, discarding any error.
pub fn (w: own Writer[W]) drop() {
    if w.closed { return }
    var last = w
    discard last.close()
}

/// What extract is allowed to do.
pub struct Options {
    /// The most bytes of content the archive may announce in all;
    /// beyond it nothing is written and the result is Limit.
    pub max_bytes: size
    /// The most members the archive may have.
    pub max_entries: size
    /// The most a member may expand: its size over its compressed
    /// size. 0 sets no cap; DEFLATE itself cannot pass 1032.
    pub max_ratio: size
    /// Permission bits taken away from every mode, as a umask.
    pub umask: int
    /// Whether setuid, setgid and sticky bits are applied; they are
    /// dropped otherwise.
    pub keep_special: bool
    /// Whether modification times are restored.
    pub set_times: bool
    /// Whether a member is given to the numeric owner and group the
    /// archive records for it, when it records them (Entry.uid). Only
    /// a privileged process may give files away: for any other the
    /// owner stays the one who extracts, and that is not a failure.
    pub preserve_owner: bool
    /// Whether each file is written beside its place, synced and
    /// renamed into it, so that a file being replaced is at every
    /// moment the old one or the new one whole (os.write_file_atomic),
    /// and the directories written to are synced at the end. It costs
    /// a sync for every file. Otherwise a file is written in place.
    pub atomic: bool
}

/// The defaults: at most 1 GiB and 1000000 members, no cap on the
/// ratio, a umask of 022, no setuid, setgid or sticky bits, times
/// restored, owners left alone, files written in place.
pub fn options() -> Options {
    return Options{ max_bytes: 1073741824, max_entries: 1000000, max_ratio: 0, umask: 0o022, keep_special: false, set_times: true, preserve_owner: false, atomic: false }
}

/// A member extract did not write, and why.
pub struct Failure {
    /// The member's name as the archive spells it.
    pub name: string
    /// Why it was not written.
    pub why: string
}

/// What an extraction did.
pub struct Report {
    /// Members written.
    pub entries: size
    /// Bytes of file content written.
    pub bytes: size
    /// Members refused or failed, in the archive's order.
    pub failed: List[Failure]
}

fn perm(mode: int, o: Options) -> int {
    return mode & (if o.keep_special { 0o7777 } else { 0o777 }) & ~o.umask
}

// place writes one member; the string is why it was not written, or
// empty.
fn place(a: Archive, i: size, dest: string, o: Options, rep: inout Report, dirs: inout List[(string, int, int)], touched: inout Set[string]) -> string {
    let e = a.entries[i]
    let rel = match archive.check_name(e.name) {
        Ok(p)    => p
        Err(why) => return why
    }
    if e.is_dir && rel.len() == 0 { return "" }
    if rel.len() == 0 { return "a name that is the destination itself" }
    if o.max_ratio > 0 && e.size / o.max_ratio > e.compressed_size { return f"it expands more than {o.max_ratio} times" }
    // Read before anything is touched: a member that fails its
    // checksum replaces nothing.
    let content = if e.is_dir {
        ""
    } else {
        match a.read_entry_max(i, if e.is_symlink { 4096 } else { e.size }) {
            Ok(c)    => c
            Err(err) => return err.message()
        }
    }
    let target = match archive.prepare(dest, rel) {
        Ok(p)    => p
        Err(why) => return why
    }
    // A file written atomically replaces what is there by its rename;
    // anything else has its place cleared first.
    let swap = o.atomic && !e.is_dir && !e.is_symlink
    if let Err(why) = (if swap { archive.settle_replace(target) } else { archive.settle(target, e.is_dir) }) { return why }
    let owned = o.preserve_owner && e.uid >= 0 && e.gid >= 0
    let when = if e.modified > 9000000000 || e.modified < -9000000000 { 0 } else { e.modified * 1000000000 }
    if e.is_dir {
        if !os.exists(target) {
            if let Err(err) = os.mkdir(target) { return f"cannot make the directory: {err.message()}" }
        }
        if owned {
            if let Err(why) = archive.give(target, e.uid, e.gid) { return why }
        }
        dirs.push((target, perm(e.mode, o), when))
        return ""
    }
    if e.is_symlink {
        if content.len() == 0 { return "a symbolic link to nothing" }
        for k in 0..content.len() {
            if content[k] == 0 { return "a NUL byte in the target of the link" }
        }
        if let Err(err) = os.symlink(content, target) { return f"cannot make the link: {err.message()}" }
        if owned {
            if let Err(why) = archive.give(target, e.uid, e.gid) { return why }
        }
        if o.set_times { discard os.set_modified(target, when) }
        return ""
    }
    let (f, at) = match archive.begin_file(target, o.atomic) {
        Ok(pair) => pair
        Err(err) => return f"cannot write the file: {err.message()}"
    }
    // Content, owner, mode and time on the file as written, then the
    // rename when there is one. The owner before the mode: giving a
    // file away clears its setuid bits.
    var why = ""
    if let Err(err) = f.write(content) { why = f"cannot write the file: {err.message()}" }
    if why.len() == 0 && owned {
        if let Err(w) = archive.give(at, e.uid, e.gid) { why = w }
    }
    if why.len() == 0 {
        if let Err(err) = os.chmod(at, perm(e.mode, o)) { why = f"cannot set the mode: {err.message()}" }
    }
    if why.len() == 0 && o.set_times {
        if let Err(err) = os.set_modified(at, when) { why = f"cannot set the time: {err.message()}" }
    }
    if why.len() > 0 {
        f.close()
        if o.atomic { discard os.remove(at) }
        return why
    }
    if let Err(err) = archive.finish_file(f, at, target, o.atomic) { return f"cannot put the file in place: {err.message()}" }
    rep.bytes += content.len()
    if o.atomic {
        discard touched.insert(match strings.last_index(target, "/") {
            Some(k) => if k == 0 { "/" } else { target[..k].copy() }
            None    => "."
        })
    }
    return ""
}

/// Extracts every member below dest, which is made if it is missing.
/// Files, directories and symbolic links are written; a link is
/// stored as written and never followed. A later member replaces an
/// earlier one of the same name, except that a file does not replace
/// a directory nor a directory a file. Modes are applied less
/// o.umask, directories' modes and times last. Owners are restored
/// and files are replaced atomically only when the options ask
/// (preserve_owner, atomic).
///
/// Before anything is written the sizes the directory announces are
/// added up: an archive of more than o.max_entries members or
/// o.max_bytes bytes is refused whole, with Limit. After that a member
/// that is refused (the rules are the archive package's), fails its
/// checksum, is encrypted, or fails in the file system is listed in
/// the Report with the reason, and the extraction goes on.
pub fn extract(a: Archive, dest: string, o: Options) -> Result[Report, Error] {
    if a.entries.len() > o.max_entries { return Err(Error.Limit(why: f"the archive has {a.entries.len()} members, over the limit of {o.max_entries}")) }
    var total: size = 0
    for e in a.entries {
        total = size.checked_add(total, e.size) or return Err(Error.Limit(why: f"the archive announces more than {o.max_bytes} bytes"))
        if total > o.max_bytes { return Err(Error.Limit(why: f"the archive announces more than {o.max_bytes} bytes")) }
    }
    os.mkdir_all(dest)?
    var rep = Report{ entries: 0, bytes: 0, failed: List[Failure]() }
    var dirs = List[(string, int, int)]()
    var touched = Set[string]()
    for i in 0..a.entries.len() {
        let why = place(a, i, dest, o, &rep, &dirs, &touched)
        if why.len() == 0 {
            rep.entries += 1
        } else {
            rep.failed.push(Failure{ name: a.entries[i].name.copy(), why: why })
        }
    }
    while let Some((d, mode, when)) = dirs.pop() {
        if let Err(e) = os.chmod(d, mode) {
            rep.failed.push(Failure{ name: d.copy(), why: f"cannot set the mode: {e.message()}" })
            continue
        }
        if o.set_times { discard os.set_modified(d, when) }
    }
    // The renames of an atomic extraction are durable once their
    // directories are.
    for d in touched.items() { discard os.sync_dir(d) }
    return Ok(rep)
}
