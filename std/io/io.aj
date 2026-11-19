// Reader and Writer, the two interfaces bytes move through, the error
// of the operating system's I/O calls, and buffering over either.
// Files, connections, hashers and compressors implement them.
//
//   var r = io.buffered(file)
//   while let Some(line) = r.read_line()? { ... }
//   let n = io.copy(&dst, &src)?

import "strings"

/// Errors from the operating system's I/O calls.
pub enum Error {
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
}

/// The error as lowercase text for NotFound, Permission and Cancelled,
/// and as the system words it for the rest: describe(code).
pub fn (e: Error) message() -> string {
    return match e {
        NotFound    => "not found"
        Permission  => "permission denied"
        Cancelled   => "cancelled"
        Other(code) => describe(code)
    }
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
