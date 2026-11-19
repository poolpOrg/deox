// Reader and Writer, the two interfaces bytes move through, the error
// of the operating system's I/O calls, and buffering over either.
// Files, connections, hashers and compressors implement them.
//
//   var r = io.buffered(file)
//   while let Some(line) = r.read_line()? { ... }
//   let n = io.copy(&dst, &src)?
//
// Beside them: ReaderAt and Seeker for sources that are read at an
// offset, StringReader and SectionReader that are such sources, and
// the adapters limit, tee, multi_reader, copy_n and discard_writer.

import "strings"

/// Errors from the operating system's I/O calls, and from what reads
/// and writes through them. A match on it outside this package ends
/// in a wildcard arm: the set of variants is open.
@nonexhaustive pub enum Error {
    /// No such file or directory; from net, a host name that does not
    /// resolve.
    NotFound
    /// The system refused for lack of permission (EACCES or EPERM).
    Permission
    /// The call was stopped by its stop channel (set_stop) before the
    /// descriptor was ready.
    Cancelled
    /// Any other failure: code is the system's errno, and message() its
    /// text.
    Other(code: int)
    /// The bytes are not what was expected of them: a stream that ends
    /// early, a checksum that does not match, a field out of range.
    /// why says what and where, as a reader that decodes a format
    /// words it: "zstd: the input ends inside block 3, at byte 1042".
    Data(why: string)
}

/// The error as lowercase text for NotFound, Permission and Cancelled,
/// and as the system words it for the rest: describe(code).
pub fn (e: Error) message() -> string {
    return match e {
        NotFound    => "not found"
        Permission  => "permission denied"
        Cancelled   => "cancelled"
        Other(code) => describe(code)
        Data(why)   => why.copy()
    }
}

/// An error that carries its reason: Error.Data with a copy of why.
pub fn Error.data(why: string) -> Error {
    return Error.Data(why: why.copy())
}

/// The system's text for an error code, such as "Connection refused".
@builtin pub fn describe(code: int) -> string

/// Whether the failure is one of resources that may be back in a
/// moment, so that the same call can succeed if it is made again after
/// a pause: the process or the system is out of file descriptors, of
/// buffers or of memory, or the call was interrupted. A loop that
/// accepts connections pauses and goes on when this is true, and ends
/// when it is not. The codes differ between systems, which is why the
/// question is asked here and not answered by comparing code.
pub fn (e: Error) is_temporary() -> bool {
    return match e {
        Other(code) => temporary(code)
        _           => false
    }
}

// Whether an errno value of this system is EMFILE, ENFILE, ENOBUFS,
// ENOMEM, EAGAIN or EINTR.
@builtin fn temporary(code: int) -> bool

/// A source of bytes. read returns up to max bytes, and an empty
/// string at the end.
///
/// A max of 0 asks for nothing: read returns "" at once, without
/// waiting and without touching the source, whether or not the input
/// has ended. So an empty result means the end only when max was not
/// 0, and a loop that reads until "" must never ask for 0 bytes. Every
/// Reader in the standard library keeps to this.
pub interface Reader {
    /// Up to max bytes, waiting until at least one is there; an empty
    /// string only at the end of the input, or when max is 0.
    fn read(inout, max: size) -> Result[string, Error]
}

/// A sink of bytes. write writes all of data or fails.
pub interface Writer {
    /// Writes all of data, or fails having written an unknown part of it.
    fn write(inout, data: string) -> Result[(), Error]
}

/// Reads a Reader to its end.
pub fn read_all[R: Reader](r: inout R) -> Result[string, Error] {
    var sb = strbuf()
    loop {
        let chunk = r.read(65536)?
        if chunk.len() == 0 { break }
        sb.push(chunk)
    }
    return Ok(sb.into_string())
}

/// Copies src to dst until src ends; returns the byte count.
pub fn copy[W: Writer, R: Reader](dst: inout W, src: inout R) -> Result[size, Error] {
    var n: size = 0
    loop {
        let chunk = src.read(65536)?
        if chunk.len() == 0 { break }
        dst.write(chunk)?
        n += chunk.len()
    }
    return Ok(n)
}

/// Where a seek counts its offset from.
pub enum Whence {
    /// From the first byte.
    Start
    /// From the current position.
    Current
    /// From the end: an offset of 0 is the position after the last
    /// byte, a negative one lies before it.
    End
}

/// Something with a position that can be moved: a file, a string
/// being read.
pub interface Seeker {
    /// Moves the position to offset bytes from where whence says, and
    /// returns it counted from the start.
    fn seek(inout, offset: int, whence: Whence) -> Result[u64, Error]
}

/// A source that can be read at any offset, in any order, without a
/// position of its own: a file (pread), a string. Reads at different
/// offsets do not disturb one another.
pub interface ReaderAt {
    /// Up to max bytes at offset. Shorter than max only when the
    /// source ends there; "" at its end and beyond it.
    fn read_at(max: size, offset: u64) -> Result[string, Error]
}

/// A string as a source: a Reader, a ReaderAt and a Seeker over its
/// bytes, none of which are copied.
pub struct StringReader {
    data: string
    pos: size
}

/// Reads from s.
pub fn string_reader(s: string) -> StringReader {
    return StringReader{ data: s.copy(), pos: 0 }
}

/// Up to max bytes from the position, which moves past them; "" at
/// the end.
pub fn (r: inout StringReader) read(max: size) -> Result[string, Error] {
    var n = r.data.len() - r.pos
    if n > max { n = max }
    let out = r.data[r.pos..r.pos + n].copy()
    r.pos += n
    return Ok(out)
}

/// Up to max bytes at offset; the position does not move.
pub fn (r: StringReader) read_at(max: size, offset: u64) -> Result[string, Error] {
    if offset >= u64(r.data.len()) { return Ok("") }
    let at = size(offset)
    var n = r.data.len() - at
    if n > max { n = max }
    return Ok(r.data[at..at + n].copy())
}

/// Moves the position. One before the start is an error, Other(22);
/// one past the end reads as the end.
pub fn (r: inout StringReader) seek(offset: int, whence: Whence) -> Result[u64, Error] {
    let from = match whence {
        Start   => 0
        Current => int(r.pos)
        End     => int(r.data.len())
    }
    let to = int.checked_add(from, offset) or return Err(Error.Other(code: 22))
    if to < 0 { return Err(Error.Other(code: 22)) }
    r.pos = if size(to) > r.data.len() { r.data.len() } else { size(to) }
    return Ok(u64(to))
}

/// The length of the string in bytes.
pub fn (r: StringReader) size() -> u64 {
    return u64(r.data.len())
}

/// A window of n bytes at an offset of a ReaderAt, read as a source
/// of its own: a Reader, a ReaderAt and a Seeker whose byte 0 is the
/// window's first. One member of an archive, one record of a file.
pub struct SectionReader[R: ReaderAt] {
    src: R
    base: u64
    len: u64
    pos: u64
}

/// The n bytes of r from offset on, as a source. It owns r;
/// into_source gives it back.
pub fn section[R: ReaderAt](r: own R, offset: u64, n: u64) -> SectionReader[R] {
    return SectionReader[R]{ src: r, base: offset, len: n, pos: 0 }
}

/// Up to max bytes from the position; "" at the end of the window.
pub fn (s: inout SectionReader[R]) read(max: size) -> Result[string, Error] {
    let out = s.read_at(max, s.pos)?
    s.pos += u64(out.len())
    return Ok(out)
}

/// Up to max bytes at offset of the window; the position does not
/// move, and nothing outside the window is read.
pub fn (s: SectionReader[R]) read_at(max: size, offset: u64) -> Result[string, Error] {
    if offset >= s.len || max == 0 { return Ok("") }
    let left = s.len - offset
    let n = if u64(max) > left { size(left) } else { max }
    return s.src.read_at(n, s.base + offset)
}

/// Moves the position within the window; one before its start is an
/// error, Other(22).
pub fn (s: inout SectionReader[R]) seek(offset: int, whence: Whence) -> Result[u64, Error] {
    let from = match whence {
        Start   => 0
        Current => int(s.pos)
        End     => int(s.len)
    }
    let to = int.checked_add(from, offset) or return Err(Error.Other(code: 22))
    if to < 0 { return Err(Error.Other(code: 22)) }
    s.pos = u64(to)
    return Ok(s.pos)
}

/// The length of the window.
pub fn (s: SectionReader[R]) size() -> u64 {
    return s.len
}

/// Gives the source behind the window back.
pub fn (s: own SectionReader[R]) into_source() -> R {
    let SectionReader{ src, base: _, len: _, pos: _ } = s
    return src
}

/// Copies up to n bytes from src to dst and returns how many were
/// copied: fewer than n only when src ended first. Nothing past the
/// n bytes is read from src.
pub fn copy_n[W: Writer, R: Reader](dst: inout W, src: inout R, n: u64) -> Result[u64, Error] {
    var done: u64 = 0
    while done < n {
        let want = if n - done > 65536 { 65536 } else { size(n - done) }
        let chunk = src.read(want)?
        if chunk.len() == 0 { break }
        dst.write(chunk)?
        done += u64(chunk.len())
    }
    return Ok(done)
}

/// A Reader that ends after n bytes of the one behind it, however
/// much that one has: a bound on what input someone else chose the
/// length of.
pub struct LimitReader[R: Reader] {
    src: R
    left: u64
}

/// Reads at most n bytes from r, then reports the end. It owns r;
/// into_source gives it back.
pub fn limit[R: Reader](r: own R, n: u64) -> LimitReader[R] {
    return LimitReader[R]{ src: r, left: n }
}

/// Up to max bytes, and never past the limit; "" once the limit is
/// reached or the source ends.
pub fn (l: inout LimitReader[R]) read(max: size) -> Result[string, Error] {
    if max == 0 || l.left == 0 { return Ok("") }
    let want = if u64(max) > l.left { size(l.left) } else { max }
    let chunk = l.src.read(want)?
    l.left -= u64(chunk.len())
    return Ok(chunk)
}

/// How many more bytes the limit allows.
pub fn (l: LimitReader[R]) remaining() -> u64 {
    return l.left
}

/// Gives the source back, at the position reading left it.
pub fn (l: own LimitReader[R]) into_source() -> R {
    let LimitReader{ src, left: _ } = l
    return src
}

/// A Reader that writes everything read through it to a Writer as
/// well: a checksum or a log of what went by.
pub struct TeeReader[R: Reader, W: Writer] {
    src: R
    dst: W
}

/// Reads from r, writing what is read to w. It owns both; into_parts
/// gives them back.
pub fn tee[R: Reader, W: Writer](r: own R, w: own W) -> TeeReader[R, W] {
    return TeeReader[R, W]{ src: r, dst: w }
}

/// Up to max bytes from the source, written to the Writer before
/// they are returned; a write that fails is the read's error.
pub fn (t: inout TeeReader[R, W]) read(max: size) -> Result[string, Error] {
    let chunk = t.src.read(max)?
    if chunk.len() > 0 { t.dst.write(chunk)? }
    return Ok(chunk)
}

/// The Writer, to look at what it gathered.
pub fn (t: TeeReader[R, W]) sink() -> borrow W {
    return t.dst
}

/// Gives the source and the Writer back.
pub fn (t: own TeeReader[R, W]) into_parts() -> (R, W) {
    let TeeReader{ src, dst } = t
    return (src, dst)
}

/// Several Readers of one type read as one: each to its end, in
/// order.
pub struct MultiReader[R: Reader] {
    srcs: List[R]
    at: size
}

/// Reads rs one after another.
pub fn multi_reader[R: Reader](rs: own List[R]) -> MultiReader[R] {
    return MultiReader[R]{ srcs: rs, at: 0 }
}

/// Up to max bytes from the Reader in turn; "" when the last has
/// ended.
pub fn (m: inout MultiReader[R]) read(max: size) -> Result[string, Error] {
    if max == 0 { return Ok("") }
    while m.at < m.srcs.len() {
        let chunk = m.srcs[m.at].read(max)?
        if chunk.len() > 0 { return Ok(chunk) }
        m.at += 1
    }
    return Ok("")
}

/// A Writer that takes everything and keeps nothing: for reading a
/// source to its end, or for counting.
pub struct Discard {
    /// How many bytes have been written to it.
    pub written: u64
}

/// A Writer that throws away what it is given.
pub fn discard_writer() -> Discard {
    return Discard{ written: 0 }
}

/// Counts data and drops it.
pub fn (d: inout Discard) write(data: string) -> Result[(), Error] {
    d.written += u64(data.len())
    return Ok(())
}

/// A Reader with a buffer in front of it, for reading by line.
pub struct BufReader[R: Reader] {
    src: R
    buf: string
    pos: size
    eof: bool
}

/// Wraps a Reader for buffered and line-wise reading.
pub fn buffered[R: Reader](r: own R) -> BufReader[R] {
    return BufReader[R]{ src: r, buf: "", pos: 0, eof: false }
}

// fill reads the next chunk behind whatever is unread; false at the end.
fn (b: inout BufReader[R]) fill() -> Result[bool, Error] {
    if b.eof { return Ok(false) }
    let chunk = b.src.read(65536)?
    if chunk.len() == 0 {
        b.eof = true
        return Ok(false)
    }
    if b.pos >= b.buf.len() {
        b.buf = chunk
    } else {
        b.buf = b.buf[b.pos..].copy() + chunk
    }
    b.pos = 0
    return Ok(true)
}

/// The next line without its newline, or None at the end. A last line
/// without a newline is returned as it is. A line is read whole
/// however long it is: read_until bounds it.
pub fn (b: inout BufReader[R]) read_line() -> Result[Option[string], Error] {
    var line = strbuf()
    var any = false
    loop {
        if b.pos < b.buf.len() {
            match strings.index(b.buf[b.pos..], "\n") {
                Some(i) => {
                    line.push(b.buf[b.pos..b.pos + i])
                    b.pos += i + 1
                    return Ok(Some(line.into_string()))
                }
                None    => {
                    line.push(b.buf[b.pos..])
                    b.pos = b.buf.len()
                    any = true
                }
            }
        }
        if !b.fill()? {
            if any { return Ok(Some(line.into_string())) }
            return Ok(None)
        }
    }
}

/// Reads up to the next byte equal to delim, within max bytes: the
/// bytes before it and true, the delimiter consumed and left out. When
/// max bytes go by without one, or the input ends first, the result is
/// what was read and false. Unlike read_line it never holds more than
/// max bytes of a line, so it is the one to use on input that someone
/// else chose the length of.
pub fn (b: inout BufReader[R]) read_until(delim: u8, max: size) -> Result[(string, bool), Error] {
    var out = strbuf()
    loop {
        if out.len() >= max { return Ok((out.into_string(), false)) }
        if b.pos >= b.buf.len() {
            if !b.fill()? { return Ok((out.into_string(), false)) }
        }
        var end = b.buf.len()
        if end - b.pos > max - out.len() { end = b.pos + (max - out.len()) }
        var i = b.pos
        while i < end && b.buf[i] != delim { i += 1 }
        out.push(b.buf[b.pos..i])
        if i < end {
            b.pos = i + 1
            return Ok((out.into_string(), true))
        }
        b.pos = i
    }
}

/// The reader behind the buffer, for a peer that is written to as
/// well, such as a connection.
pub fn (b: BufReader[R]) source() -> borrow R {
    return b.src
}

/// Writes data to the reader behind the buffer, for one that is a
/// Writer as well: the answer on a connection that is read by line.
pub fn write_source[R: Reader + Writer](b: inout BufReader[R], data: string) -> Result[(), Error] {
    return b.src.write(data)
}

/// What the buffer holds unread: bytes that were read from the source
/// with what was asked for and not handed out yet. into_source loses
/// them, so a caller that goes on with the source takes them first.
pub fn (b: BufReader[R]) buffered() -> string {
    if b.pos >= b.buf.len() { return "" }
    return b.buf[b.pos..].copy()
}

/// Gives the reader behind the buffer back. What the buffer holds
/// unread is lost.
pub fn (b: own BufReader[R]) into_source() -> R {
    let BufReader{ src, buf: _, pos: _, eof: _ } = b
    return src
}

/// Reads up to max bytes, from the buffer first, and from the source
/// only when the buffer is empty; "" at the end, and at once for a max
/// of 0.
pub fn (b: inout BufReader[R]) read(max: size) -> Result[string, Error] {
    if max == 0 { return Ok("") }
    if b.pos >= b.buf.len() {
        if !b.fill()? { return Ok("") }
    }
    let avail = b.buf.len() - b.pos
    let n = if max < avail { max } else { avail }
    let out = b.buf[b.pos..b.pos + n].copy()
    b.pos += n
    return Ok(out)
}

/// The rest of the input.
pub fn (b: inout BufReader[R]) read_all() -> Result[string, Error] {
    return read_all(&b)
}

/// A Writer with a buffer in front of it: writes gather until the
/// buffer fills or flush() is called; dropping it flushes, though a
/// failure then is lost, so flush() first when it matters.
pub struct BufWriter[W: Writer] {
    dst: W
    chunks: List[string]
    held: size
    cap: size
    closing: bool
}

/// Wraps a Writer, which it owns from then on, behind a buffer of
/// 65536 bytes.
pub fn buffered_writer[W: Writer](w: own W) -> BufWriter[W] {
    return BufWriter[W]{ dst: w, chunks: List[string](), held: 0, cap: 65536, closing: false }
}

/// Adds data to the buffer, writing the buffer out when it is full. A
/// piece of 65536 bytes or more goes straight through, after what was
/// buffered before it.
pub fn (b: inout BufWriter[W]) write(data: string) -> Result[(), Error] {
    if data.len() >= b.cap {
        b.flush()?
        return b.dst.write(data)
    }
    b.chunks.push(data.copy())
    b.held += data.len()
    if b.held >= b.cap { b.flush()? }
    return Ok(())
}

/// Writes what the buffer holds.
pub fn (b: inout BufWriter[W]) flush() -> Result[(), Error] {
    if b.held == 0 { return Ok(()) }
    let pending = strings.join(b.chunks, "")
    b.chunks.clear()
    b.held = 0
    return b.dst.write(pending)
}

/// Runs when a BufWriter goes out of scope: flushes, discarding any
/// error.
pub fn (b: own BufWriter[W]) drop() {
    // The receiver moves into a variable that can flush; that variable
    // is dropped in turn, and returns here at once.
    if b.closing { return }
    var w = b
    w.closing = true
    discard w.flush()
}
