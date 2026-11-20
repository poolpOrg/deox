// The gzip file format (RFC 1952): a header, a DEFLATE stream, and
// the CRC-32 and length of the original. compress and decompress work
// on whole strings; Reader and Writer do the same over an io.Reader
// and an io.Writer, a piece at a time.
//
// A file may hold several members one after another, as `cat a.gz
// b.gz` makes; reading gives their contents joined.
//
//   let packed = gzip.compress(data, 6)
//   let data = gzip.decompress(packed)?
//   var r = gzip.reader(file)
import "binary"
import "flate"
import "hash"
import "io"
import "strings"

/// Why a gzip file could not be read or written.
pub enum Error {
    /// The header is not a gzip header, or cannot be written.
    Header(why: string)
    /// The compressed data is bad.
    Flate(flate.Error)
    /// The data does not have the CRC-32 the file records.
    Checksum
    /// The data does not have the length the file records.
    Length
    /// The file ends inside a member, the one numbered member from
    /// 1: at is how many bytes of the file there were.
    Truncated(at: size, member: size)
    /// The source or the sink failed.
    Io(io.Error)
}

/// The error as one line starting with "gzip: ".
pub fn (e: Error) message() -> string {
    return match e {
        Header(why)           => f"gzip: {why}"
        Flate(inner)          => f"gzip: {inner.message()}"
        Checksum              => "gzip: the checksum does not match"
        Length                => "gzip: the length does not match"
        Truncated(at, member) => f"gzip: the file ends early, at byte {at}, inside member {member}"
        Io(inner)             => f"gzip: {inner.message()}"
    }
}

/// What a member's header says besides "this is gzip".
pub struct Header {
    /// The original file name, without a directory; empty for none.
    pub name: string
    /// A comment for people; empty for none.
    pub comment: string
    /// The extra field, as its raw bytes; empty for none.
    pub extra: string
    /// When the original was last modified, in Unix seconds; 0 for
    /// unknown.
    pub mtime: u32
    /// The system that wrote the file: 3 is Unix, 255 unknown.
    pub os: u8
}

/// A header with nothing in it, which is what compress writes: no
/// name, no time, an unknown system, so the same input always gives
/// the same file.
pub fn header() -> Header {
    return Header{ name: "", comment: "", extra: "", mtime: 0, os: 255 }
}

let flag_hcrc: u8 = 2
let flag_extra: u8 = 4
let flag_name: u8 = 8
let flag_comment: u8 = 16

fn has_nul(s: string) -> bool {
    for i in 0..s.len() {
        if s[i] == 0 { return true }
    }
    return false
}

// push_header writes a member header, or says why it cannot.
fn push_header(sb: inout strbuf, h: Header, level: int) -> Result[(), Error] {
    if has_nul(h.name) || has_nul(h.comment) { return Err(Error.Header(why: "a name or comment holds a NUL byte")) }
    if h.extra.len() > 65535 { return Err(Error.Header(why: "the extra field is longer than 65535 bytes")) }
    var flags: u8 = 0
    if h.extra.len() > 0 { flags |= flag_extra }
    if h.name.len() > 0 { flags |= flag_name }
    if h.comment.len() > 0 { flags |= flag_comment }
    sb.push("\x1f\x8b\x08")
    sb.push_byte(flags)
    binary.push_u32_le(&sb, h.mtime)
    // XFL: 2 says the slowest method was used, 4 the fastest.
    sb.push_byte(if level == 9 { 2 } else if level == 1 { 4 } else { 0 })
    sb.push_byte(h.os)
    if h.extra.len() > 0 {
        binary.push_u16_le(&sb, u16(h.extra.len()))
        sb.push(h.extra)
    }
    if h.name.len() > 0 {
        sb.push(h.name)
        sb.push_byte(0)
    }
    if h.comment.len() > 0 {
        sb.push(h.comment)
        sb.push_byte(0)
    }
    return Ok(())
}

// zero_at finds the NUL that ends a name or comment starting at `at`.
fn zero_at(data: string, at: size) -> Option[size] {
    for i in at..data.len() {
        if data[i] == 0 { return Some(i) }
    }
    return None
}

// parse_header reads the member header at the start of data and
// returns it with its length, or None when data ends inside it.
fn parse_header(data: string) -> Result[Option[(Header, size)], Error] {
    let n = data.len()
    if n >= 1 && data[0] != 0x1f || n >= 2 && data[1] != 0x8b { return Err(Error.Header(why: "not a gzip file")) }
    if n >= 3 && data[2] != 8 { return Err(Error.Header(why: "an unknown compression method")) }
    if n < 10 { return Ok(None) }
    let flags = data[3]
    if flags & 0xE0 != 0 { return Err(Error.Header(why: "reserved flags are set")) }
    var h = header()
    h.mtime = binary.u32_le(data, 4)
    h.os = data[9]
    var at: size = 10
    if flags & flag_extra != 0 {
        if at + 2 > n { return Ok(None) }
        let len = size(binary.u16_le(data, at))
        if at + 2 + len > n { return Ok(None) }
        h.extra = data[at + 2..at + 2 + len].copy()
        at += 2 + len
    }
    if flags & flag_name != 0 {
        let end = zero_at(data, at) or return Ok(None)
        h.name = data[at..end].copy()
        at = end + 1
    }
    if flags & flag_comment != 0 {
        let end = zero_at(data, at) or return Ok(None)
        h.comment = data[at..end].copy()
        at = end + 1
    }
    if flags & flag_hcrc != 0 {
        if at + 2 > n { return Ok(None) }
        if u16.truncate(hash.crc32(data[..at])) != binary.u16_le(data, at) { return Err(Error.Header(why: "the header's checksum does not match")) }
        at += 2
    }
    return Ok(Some((h, at)))
}

/// The header of the first member of a gzip file.
pub fn read_header(data: string) -> Result[Header, Error] {
    let (h, _) = parse_header(data)? or return Err(Error.Truncated(at: data.len(), member: 1))
    return Ok(h)
}

/// Compresses data into a gzip file of one member with an empty
/// header. Levels are flate.deflate's: 0 stores, 9 is smallest, 6 is
/// what gzip itself does.
pub fn compress(data: string, level: int) -> string {
    return compress_with(data, level, header()) or panic("gzip: an empty header was refused")
}

/// compress with a header to record: a file name, a time, a comment.
/// Fails only when the header cannot be written.
pub fn compress_with(data: string, level: int, h: Header) -> Result[string, Error] {
    var out = strbuf()
    push_header(&out, h, level)?
    var d = flate.deflater(level)
    d.add(&out, data, true)
    binary.push_u32_le(&out, hash.crc32(data))
    binary.push_u32_le(&out, u32.truncate(data.len()))
    return Ok(out.into_string())
}

/// Decompresses a gzip file, every member of it, checking each
/// member's CRC-32 and length. Anything after the last member is an
/// error. The output is limited to max bytes in all.
pub fn decompress(data: string, max: size = flate.default_max_output) -> Result[string, Error] {
    var parts = List[string]()
    var total: size = 0
    var at: size = 0
    loop {
        let member = parts.len() + 1
        let (_, hlen) = parse_header(data[at..])? or return Err(Error.Truncated(at: data.len(), member: member))
        var out = strbuf()
        let used = match flate.inflate_into(&out, data[at + hlen..], max - total) {
            Ok(n)             => n
            Err(Truncated(_)) => return Err(Error.Truncated(at: data.len(), member: member))
            Err(e)            => return Err(Error.Flate(e.copy()))
        }
        let body = out.into_string()
        at += hlen + used
        if at + 8 > data.len() { return Err(Error.Truncated(at: data.len(), member: member)) }
        if hash.crc32(body) != binary.u32_le(data, at) { return Err(Error.Checksum) }
        if u32.truncate(body.len()) != binary.u32_le(data, at + 4) { return Err(Error.Length) }
        at += 8
        total += body.len()
        parts.push(body)
        if at == data.len() { break }
    }
    if parts.len() == 1 { return Ok(parts.pop() or "") }
    return Ok(strings.join(parts, ""))
}

// How much the Reader decodes, and the Writer gathers, at a time.
let chunk: size = 65536
let gather: size = 262144

let at_header: int = 0
let at_body: int = 1
let at_trailer: int = 2
let at_end: int = 3

/// A gzip file read through an io.Reader, decompressed as it is read:
/// memory stays bounded whatever the size of the file. It is an
/// io.Reader itself.
pub struct Reader[R: io.Reader] {
    src: R
    src_ended: bool
    /// How many bytes the source has given.
    fed: size
    z: flate.Inflater
    /// Input read past what the decoder wanted: a header in pieces,
    /// the trailer, the next member.
    buf: string
    /// The last 32 KiB decoded, which matches reach back into.
    hist: string
    /// Decoded and not yet returned.
    ready: string
    state: int
    crc: u32
    count: size
    members: size
    head: Header
    why: string
}

/// Reads a gzip file from r.
pub fn reader[R: io.Reader](r: own R) -> Reader[R] {
    return Reader[R]{ src: r, src_ended: false, fed: 0, z: flate.inflater(), buf: "", hist: "", ready: "", state: at_header, crc: 0, count: 0, members: 0, head: header(), why: "" }
}

// more reads from the source onto buf; false at its end.
fn (r: inout Reader[R]) more() -> Result[bool, Error] {
    if r.src_ended { return Ok(false) }
    let piece = r.src.read(chunk)?
    if piece.len() == 0 {
        r.src_ended = true
        return Ok(false)
    }
    r.fed += piece.len()
    r.buf = if r.buf.len() == 0 { piece } else { r.buf + piece }
    return Ok(true)
}

// step moves the reader on until some output is ready or the file
// ends.
fn (r: inout Reader[R]) step() -> Result[(), Error] {
    while r.ready.len() == 0 && r.state != at_end {
        if r.state == at_header {
            if r.buf.len() == 0 && !r.more()? {
                // The end of the file between members is its end.
                if r.members == 0 { return Err(Error.Truncated(at: 0, member: 1)) }
                r.state = at_end
                break
            }
            match parse_header(r.buf)? {
                Some((h, n)) => {
                    r.head = h
                    r.z = flate.inflater()
                    let rest = r.buf[n..].copy()
                    r.z.feed(rest)
                    r.buf = ""
                    r.hist = ""
                    r.crc = 0
                    r.count = 0
                    r.state = at_body
                }
                None         => {
                    if !r.more()? { return Err(Error.Truncated(at: r.fed, member: r.members + 1)) }
                }
            }
        } else if r.state == at_body {
            var out = strbuf()
            out.push(r.hist)
            let base = r.hist.len()
            // A stream cut short is the file cut short: where, and in
            // which member, is the file's to say.
            let progress = match r.z.run(&out, base + chunk) {
                Ok(p)             => p
                Err(Truncated(_)) => return Err(Error.Truncated(at: r.fed, member: r.members + 1))
                Err(e)            => return Err(Error.Flate(e.copy()))
            }
            match progress {
                Done      => {
                    r.buf = r.z.unread()
                    r.state = at_trailer
                }
                NeedInput => {
                    if r.more()? {
                        let fresh = r.buf.copy()
                        r.z.feed(fresh)
                        r.buf = ""
                    } else {
                        r.z.end_input()
                    }
                }
                Full      => { }
            }
            let all = out.into_string()
            if all.len() > base {
                r.ready = all[base..].copy()
                r.crc = hash.crc32_update(r.crc, r.ready)
                r.count += r.ready.len()
                r.hist = if all.len() > 32768 { all[all.len() - 32768..].copy() } else { all }
            }
        } else {
            while r.buf.len() < 8 {
                if !r.more()? { return Err(Error.Truncated(at: r.fed, member: r.members + 1)) }
            }
            if r.crc != binary.u32_le(r.buf, 0) { return Err(Error.Checksum) }
            if u32.truncate(r.count) != binary.u32_le(r.buf, 4) { return Err(Error.Length) }
            r.buf = r.buf[8..].copy()
            r.members += 1
            r.state = at_header
        }
    }
    return Ok(())
}

/// Up to max decompressed bytes, and an empty string at the end of
/// the file, with the reason when the file is bad. The last bytes of
/// a member are returned before its checksum has been read, so a file
/// is known to be good only once the end has been reached. A max of 0
/// reads nothing and returns "" at once (io.Reader).
pub fn (r: inout Reader[R]) read_some(max: size) -> Result[string, Error] {
    if max == 0 { return Ok("") }
    r.step()?
    let n = if max < r.ready.len() { max } else { r.ready.len() }
    let out = r.ready[..n].copy()
    r.ready = r.ready[n..].copy()
    return Ok(out)
}

/// read_some as the io.Reader interface spells it. Data that is not
/// what the format allows comes back as io.Error.Data with the reason,
/// which failure() has as well.
pub fn (r: inout Reader[R]) read(max: size) -> Result[string, io.Error] {
    return match r.read_some(max) {
        Ok(s)  => Ok(s)
        Err(e) => {
            r.why = e.message()
            match e {
                Io(inner) => Err(inner.copy())
                _         => Err(io.Error.Data(why: e.message()))
            }
        }
    }
}

/// Why the last read failed; empty when none has.
pub fn (r: Reader[R]) failure() -> string {
    return r.why.copy()
}

/// The header of the member being read: the first one, once a read
/// has returned anything.
pub fn (r: Reader[R]) header() -> Header {
    return r.head.copy()
}

/// A gzip file written through an io.Writer, compressed as it is
/// written. close() ends the file; dropping the Writer closes it too,
/// though a failure then is lost, so close() first when it matters.
pub struct Writer[W: io.Writer] {
    dst: W
    d: flate.Deflater
    level: int
    head: Header
    started: bool
    closed: bool
    pending: List[string]
    held: size
    crc: u32
    count: size
}

/// Writes a gzip file to w at the given level, with an empty header.
pub fn writer[W: io.Writer](w: own W, level: int) -> Writer[W] {
    return Writer[W]{ dst: w, d: flate.deflater(level), level: level, head: header(), started: false, closed: false, pending: List[string](), held: 0, crc: 0, count: 0 }
}

/// writer with a header to record. Fails only when the header cannot
/// be written.
pub fn writer_with[W: io.Writer](w: own W, level: int, h: Header) -> Result[Writer[W], Error] {
    var probe = strbuf()
    push_header(&probe, h, level)?
    var out = writer(w, level)
    out.head = h.copy()
    return Ok(out)
}

// emit compresses what has gathered and writes it out.
fn (w: inout Writer[W]) emit(last: bool, sync: bool) -> Result[(), io.Error] {
    var out = strbuf()
    if !w.started {
        w.started = true
        // The header was checked when the Writer was made.
        discard push_header(&out, w.head, w.level)
    }
    let data = strings.join(w.pending, "")
    w.pending.clear()
    w.held = 0
    w.d.add(&out, data, last)
    if sync { w.d.sync(&out) }
    if last {
        binary.push_u32_le(&out, w.crc)
        binary.push_u32_le(&out, u32.truncate(w.count))
    }
    if out.len() == 0 { return Ok(()) }
    return w.dst.write(out.into_string())
}

/// Compresses data onto the file. It reaches the sink when enough has
/// gathered to compress well, or at flush() or close().
pub fn (w: inout Writer[W]) write(data: string) -> Result[(), io.Error] {
    if w.closed || data.len() == 0 { return Ok(()) }
    w.crc = hash.crc32_update(w.crc, data)
    w.count += data.len()
    w.pending.push(data.copy())
    w.held += data.len()
    if w.held >= gather { w.emit(false, false)? }
    return Ok(())
}

/// Writes out everything written so far, in a form a reader can
/// decode all of without waiting for more. Costs a few bytes each
/// time.
pub fn (w: inout Writer[W]) flush() -> Result[(), io.Error] {
    if w.closed { return Ok(()) }
    return w.emit(false, true)
}

/// Ends the file: the rest of the data, then the checksum and the
/// length. Writes after it are ignored.
pub fn (w: inout Writer[W]) close() -> Result[(), io.Error] {
    if w.closed { return Ok(()) }
    w.closed = true
    return w.emit(true, false)
}

/// Runs when a Writer goes out of scope: closes it if close() was not
/// called, discarding any error. Call close() yourself to see whether
/// the last bytes were written.
pub fn (w: own Writer[W]) drop() {
    // The receiver moves into a variable that can close; that
    // variable is dropped in turn, and returns here at once.
    if w.closed { return }
    var last = w
    discard last.close()
}
