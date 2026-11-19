// LZ4: the block format, which is the bare compressed data, and the
// frame format around it, which is what the lz4 command writes. Whole
// strings in both directions, and a Reader and a Writer that work over
// an io.Reader and an io.Writer a piece at a time.
//
//   let packed = lz4.compress(data)
//   let data = lz4.decompress(packed)?
//   var r = lz4.reader(file)
//
// Frames are read with every option they can carry: blocks that depend
// on the ones before them or stand alone, block sizes from 64 KiB to
// 4 MiB, checksums of the header, of each block and of the content
// (xxHash32), a content size, skippable frames, frames one after
// another, and the legacy frames of `lz4 -l`. A frame that needs a
// dictionary cannot be read: its matches reach before its first byte,
// which is an error like any other. Compression is the fast method of
// the reference, one hash table and greedy matches; there is no high
// compression mode.
//
// Nothing here trusts its input: a malformed frame or block is an
// Error value that names the byte at fault. A block cannot make a
// decoder produce more than the frame's block size allows, 4 MiB at
// most (8 MiB in a legacy frame), and decompress stops at
// default_max_output, 1 GiB, or at the cap it is given. decompress
// holds its output, twice while it joins the pieces at the end. A
// Reader holds one block of input, one block of output and the 64 KiB
// that matches may reach back into: about 9 MiB at the largest block
// size, and about 200 KiB at the smallest.
import "io"
import "strings"
import "xxhash"

/// The most output decompress produces before giving up with
/// TooLarge: 1 GiB.
pub let default_max_output: size = 1073741824

/// Why data could not be decoded.
pub enum Error {
    /// The data breaks the format at about byte `at` of the input.
    Corrupt(at: size, why: string)
    /// The input ends inside a frame or a block.
    Truncated
    /// The output would pass the limit.
    TooLarge(limit: size)
    /// A checksum does not match: of the "header", of a "block" or of
    /// the "content".
    Checksum(of: string)
    /// The source or the sink failed.
    Io(io.Error)
}

/// The error as one line starting with "lz4: ".
pub fn (e: Error) message() -> string {
    return match e {
        Corrupt(at, why) => f"lz4: {why} (at byte {at})"
        Truncated        => "lz4: the data ends early"
        TooLarge(limit)  => f"lz4: the output passes the limit of {limit} bytes"
        Checksum(of)     => f"lz4: the checksum of the {of} does not match"
        Io(inner)        => f"lz4: {inner.message()}"
    }
}

fn corrupt[T](at: size, why: string) -> Result[T, Error] {
    return Err(Error.Corrupt(at: at, why: why.copy()))
}

// Decoded bytes are kept in pieces of 16 KiB: the ones that are full,
// as strings, and the one being filled, as a strbuf. A match that
// reaches into a full piece is copied from it in one move; only one
// that reaches into the piece being filled, which may overlap what it
// writes, goes byte by byte. `dropped` is how many full pieces have
// been let go: the byte at position p is in piece (p >> 14) - dropped.
//
// emit appends data to the pieces.
fn emit(cur0: own strbuf, chunks: inout List[string], data: string) -> strbuf {
    var cur = cur0
    var at: size = 0
    while at < data.len() {
        var n = data.len() - at
        if n > 16384 - cur.len() { n = 16384 - cur.len() }
        cur.push(data[at..at + n])
        at += n
        if cur.len() == 16384 {
            chunks.push(cur.into_string())
            cur = strbuf()
        }
    }
    return cur
}

// What run reports instead of an error value.
let run_ok: int = 0
let run_short: int = 1
let run_zero: int = 2
let run_reach: int = 3
let run_large: int = 4
let run_end: int = 5

fn run_message(code: int) -> string {
    return match code {
        1 => "the block ends inside a sequence"
        2 => "a match offset of zero"
        3 => "a match reaches before the start of the data"
        4 => "the block decodes to more than its size allows"
        _ => "the block does not end with literals"
    }
}

// run decodes the block blk onto the pieces: at most `most` bytes, with
// matches reaching back to position floor at the oldest. It returns
// the piece being filled and one of the codes above.
fn run(cur0: own strbuf, chunks: inout List[string], dropped: size, floor: size, blk: string, most: size) -> (strbuf, int) {
    var cur = cur0
    var cbase = (dropped + chunks.len()) << 14
    let n = blk.len()
    var p: size = 0
    var made: size = 0
    loop {
        if p >= n { return (cur, run_end) }
        let token = size(blk[p])
        p += 1
        var llen = token >> 4
        if llen == 15 {
            loop {
                if p >= n { return (cur, run_short) }
                let b = size(blk[p])
                p += 1
                llen += b
                if b != 255 { break }
                if llen > most { return (cur, run_large) }
            }
        }
        if llen > n - p { return (cur, run_short) }
        made += llen
        if made > most { return (cur, run_large) }
        if llen > 0 {
            if cur.len() + llen < 16384 {
                cur.push(blk[p..p + llen])
                p += llen
            } else {
                while llen > 0 {
                    var k = 16384 - cur.len()
                    if k > llen { k = llen }
                    cur.push(blk[p..p + k])
                    p += k
                    llen -= k
                    if cur.len() == 16384 {
                        chunks.push(cur.into_string())
                        cur = strbuf()
                        cbase += 16384
                    }
                }
            }
        }
        // The last sequence is literals alone.
        if p == n { return (cur, run_ok) }
        if n - p < 2 { return (cur, run_short) }
        let offset = size(blk[p]) | size(blk[p + 1]) << 8
        p += 2
        if offset == 0 { return (cur, run_zero) }
        var mlen = (token & 15) + 4
        if mlen == 19 {
            loop {
                if p >= n { return (cur, run_short) }
                let b = size(blk[p])
                p += 1
                mlen += b
                if b != 255 { break }
                if mlen > most { return (cur, run_large) }
            }
        }
        made += mlen
        if made > most { return (cur, run_large) }
        let fill = cur.len()
        if offset > cbase + fill - floor { return (cur, run_reach) }
        if offset <= fill && fill + mlen < 16384 {
            // The whole match lies in the piece being filled.
            var from = fill - offset
            for _ in 0..mlen {
                cur.push_byte(cur.get(from) or 0)
                from += 1
            }
            continue
        }
        var src = cbase + fill - offset
        var rest = mlen
        if src < dropped << 14 { return (cur, run_reach) }
        while rest > 0 {
            var k = 16384 - cur.len()
            if k > rest { k = rest }
            if src >= cbase {
                var from = src - cbase
                for _ in 0..k {
                    cur.push_byte(cur.get(from) or 0)
                    from += 1
                }
            } else {
                let o = src & 16383
                if k > 16384 - o { k = 16384 - o }
                cur.push(chunks[(src >> 14) - dropped][o..o + k])
            }
            src += k
            rest -= k
            if cur.len() == 16384 {
                chunks.push(cur.into_string())
                cur = strbuf()
                cbase += 16384
            }
        }
    }
}

/// Decodes one block, the bare format without a frame around it, into
/// at most max bytes. A block does not say how long its content is:
/// the caller knows, or sets a cap.
pub fn decompress_block(data: string, max: size) -> Result[string, Error] {
    var chunks = List[string]()
    let (cur, code) = run(strbuf(), &chunks, 0, 0, data, max)
    if code == run_large { return Err(Error.TooLarge(limit: max)) }
    if code != run_ok { return corrupt(0, run_message(code)) }
    chunks.push(cur.into_string())
    if chunks.len() == 1 { return Ok(chunks.pop() or "") }
    return Ok(strings.join(chunks, ""))
}

// A hash table of positions for the matcher, and the data behind the
// block in hand that matches may reach.
struct Matcher {
    /// For each hash of four bytes, the last position that had it,
    /// plus one, counted from `origin`; 0 for none.
    head: List[u32]
    origin: size
    hist: string
}

fn matcher() -> Matcher {
    var head = List[u32]()
    for _ in 0..size(65536) { head.push(0) }
    return Matcher{ head: head, origin: 0, hist: "" }
}

// push_length writes what is left of a length after the 15 the token
// holds: bytes of 255 and one below 255.
fn push_length(out: inout strbuf, n: size) {
    var rest = n
    while rest >= 255 {
        out.push_byte(255)
        rest -= 255
    }
    out.push_byte(u8(rest))
}

// pack compresses buf[from..to) as one block, with matches reaching
// back to `low` at most.
fn (m: inout Matcher) pack(out: inout strbuf, buf: string, low: size, from: size, to: size) {
    var anchor = from
    let org = m.origin
    // The format keeps the last five bytes as literals and starts no
    // match within twelve bytes of the end.
    if to - from >= 13 {
        let stop = to - 12
        let limit = to - 5
        var i = from
        while i < stop {
            let here = buf[i..i + 4]
            let v = u32(here[0]) | u32(here[1]) << 8 | u32(here[2]) << 16 | u32(here[3]) << 24
            let h = size(u32.wrapping_mul(v, 2654435761) >> 16)
            let e = size(m.head[h])
            m.head[h] = u32.truncate(org + i + 1)
            var found = false
            var cand: size = 0
            if e > org && e - 1 - org < i && i - (e - 1 - org) <= 65535 && e - 1 - org >= low {
                cand = e - 1 - org
                let there = buf[cand..cand + 4]
                found = there[0] == here[0] && there[1] == here[1] && there[2] == here[2] && there[3] == here[3]
            }
            if !found {
                // The longer nothing matches, the faster the steps.
                i += 1 + ((i - anchor) >> 6)
                continue
            }
            var at = i
            while at > anchor && cand > low && buf[at - 1] == buf[cand - 1] {
                at -= 1
                cand -= 1
            }
            var x = cand + 4
            var y = at + 4
            while y < limit && buf[x] == buf[y] {
                x = size.wrapping_add(x, 1)
                y = size.wrapping_add(y, 1)
            }
            let len = y - at
            let ll = at - anchor
            out.push_byte(u8((if ll < 15 { ll } else { 15 }) << 4 | (if len - 4 < 15 { len - 4 } else { 15 })))
            if ll >= 15 { push_length(&out, ll - 15) }
            out.push(buf[anchor..at])
            out.push_byte(u8.truncate(at - cand))
            out.push_byte(u8.truncate((at - cand) >> 8))
            if len - 4 >= 15 { push_length(&out, len - 19) }
            i = at + len
            anchor = i
            if i < stop {
                let k = i - 2
                let w = buf[k..k + 4]
                let kv = u32(w[0]) | u32(w[1]) << 8 | u32(w[2]) << 16 | u32(w[3]) << 24
                m.head[size(u32.wrapping_mul(kv, 2654435761) >> 16)] = u32.truncate(org + k + 1)
            }
        }
    }
    let ll = to - anchor
    out.push_byte(u8((if ll < 15 { ll } else { 15 }) << 4))
    if ll >= 15 { push_length(&out, ll - 15) }
    out.push(buf[anchor..to])
}

// forget clears the table: for a block that stands alone, and before
// positions pass what 32 bits hold.
fn (m: inout Matcher) forget() {
    for i in 0..m.head.len() { m.head[i] = 0 }
    m.origin = 0
    m.hist = ""
}

/// Compresses data into one block, the bare format without a frame:
/// no length, no checksum. data must be shorter than 2 GiB.
pub fn compress_block(data: string) -> string {
    var m = matcher()
    var out = strbuf()
    m.pack(&out, data, 0, 0, data.len())
    return out.into_string()
}

/// How a frame is written.
pub struct Options {
    /// The largest block: 4 for 64 KiB, 5 for 256 KiB, 6 for 1 MiB, 7
    /// for 4 MiB. Anything else is 7.
    pub block_size: int
    /// Whether each block stands alone. Blocks that may match into
    /// the ones before them compress better; ones that stand alone can
    /// be decoded apart.
    pub independent: bool
    /// Whether each block is followed by its checksum.
    pub block_checksum: bool
    /// Whether the frame ends with a checksum of its content.
    pub content_checksum: bool
}

/// What the lz4 command does: blocks of 4 MiB that depend on each
/// other, a checksum of the content, none of each block.
pub fn options() -> Options {
    return Options{ block_size: 7, independent: false, block_checksum: false, content_checksum: true }
}

fn block_bytes(code: int) -> size {
    return match code {
        4 => 65536
        5 => 262144
        6 => 1048576
        _ => 4194304
    }
}

fn push_u32(out: inout strbuf, v: u32) {
    out.push_byte(u8.truncate(v))
    out.push_byte(u8.truncate(v >> 8))
    out.push_byte(u8.truncate(v >> 16))
    out.push_byte(u8.truncate(v >> 24))
}

fn u32_at(s: string, at: size) -> u32 {
    return u32(s[at]) | u32(s[at + 1]) << 8 | u32(s[at + 2]) << 16 | u32(s[at + 3]) << 24
}

// A frame being written.
struct Framer {
    o: Options
    m: Matcher
    started: bool
    sum: xxhash.Hasher32
}

fn framer(o: Options) -> Framer {
    var fixed = o.copy()
    if fixed.block_size < 4 || fixed.block_size > 7 { fixed.block_size = 7 }
    return Framer{ o: fixed, m: matcher(), started: false, sum: xxhash.new32(0) }
}

// header writes the frame header; known is the content size when it
// is known.
fn (f: inout Framer) header(out: inout strbuf, known: Option[size]) {
    f.started = true
    out.push("\x04\x22\x4d\x18")
    var desc = strbuf()
    var flags: u8 = 0x40
    if f.o.independent { flags |= 0x20 }
    if f.o.block_checksum { flags |= 0x10 }
    if f.o.content_checksum { flags |= 0x04 }
    if let Some(n) = known {
        flags |= 0x08
        desc.push_byte(flags)
        desc.push_byte(u8(f.o.block_size << 4))
        for k in 0..size(8) { desc.push_byte(u8.truncate(n >> (8 * k))) }
    } else {
        desc.push_byte(flags)
        desc.push_byte(u8(f.o.block_size << 4))
    }
    let d = desc.into_string()
    out.push(d)
    out.push_byte(u8.truncate(xxhash.sum32(d, 0) >> 8))
}

// add writes data as blocks; last ends the frame.
fn (f: inout Framer) add(out: inout strbuf, data: string, last: bool) {
    if !f.started { f.header(&out, None) }
    if f.o.content_checksum { f.sum.update(data) }
    if f.m.origin + f.m.hist.len() + data.len() > 0xF0000000 { f.m.forget() }
    let buf = if f.m.hist.len() == 0 { data.copy() } else { f.m.hist + data }
    let n = buf.len()
    let step = block_bytes(f.o.block_size)
    var from = f.m.hist.len()
    while from < n {
        let to = if n - from > step { from + step } else { n }
        var low: size = 0
        if f.o.independent {
            // Nothing before the block may be matched, and the table
            // must not offer it.
            for i in 0..f.m.head.len() { f.m.head[i] = 0 }
            low = from
        }
        var packed = strbuf()
        f.m.pack(&packed, buf, low, from, to)
        var body = packed.into_string()
        if body.len() >= to - from {
            body = buf[from..to].copy()
            push_u32(&out, u32(body.len()) | 0x80000000)
        } else {
            push_u32(&out, u32(body.len()))
        }
        out.push(body)
        if f.o.block_checksum { push_u32(&out, xxhash.sum32(body, 0)) }
        from = to
    }
    if last {
        push_u32(&out, 0)
        if f.o.content_checksum { push_u32(&out, f.sum.sum()) }
    }
    let keep = if n > 65536 { 65536 } else { n }
    f.m.origin += n - keep
    f.m.hist = buf[n - keep..].copy()
}

/// Compresses data into one frame, as the lz4 command writes it by
/// default, with the size of the content in its header.
pub fn compress(data: string) -> string {
    return compress_with(data, options())
}

/// compress with the block size, the dependence of blocks and the
/// checksums chosen.
pub fn compress_with(data: string, o: Options) -> string {
    var f = framer(o)
    var out = strbuf()
    f.header(&out, Some(data.len()))
    // In pieces, so that positions fit the 32 bits the table keeps.
    let piece: size = 1 << 30
    var at: size = 0
    loop {
        let end = if data.len() - at > piece { at + piece } else { data.len() }
        f.add(&out, data[at..end], end == data.len())
        at = end
        if at == data.len() { break }
    }
    return out.into_string()
}

// What a frame header says.
struct Frame {
    /// The length of the header, magic number included.
    len: size
    legacy: bool
    independent: bool
    block_checksum: bool
    content_checksum: bool
    has_size: bool
    content: size
    /// The most a block decodes to.
    block_max: size
}

fn legacy_frame() -> Frame {
    return Frame{ len: 4, legacy: true, independent: true, block_checksum: false, content_checksum: false, has_size: false, content: 0, block_max: 8388608 }
}

// frame_header parses the header at data[at..], which starts with the
// frame magic number; None when data ends inside it.
fn frame_header(data: string, at: size) -> Result[Option[Frame], Error] {
    let n = data.len() - at
    if n < 7 { return Ok(None) }
    let flags = data[at + 4]
    let bd = data[at + 5]
    if flags >> 6 != 1 { return corrupt(at + 4, "an unknown version of the frame format") }
    if flags & 2 != 0 || bd & 0x8F != 0 { return corrupt(at + 4, "reserved bits in the frame header") }
    if bd >> 4 < 4 { return corrupt(at + 5, "an unknown block size") }
    let len: size = 7 + (if flags & 8 != 0 { 8 } else { 0 }) + (if flags & 1 != 0 { 4 } else { 0 })
    if n < len { return Ok(None) }
    if u8.truncate(xxhash.sum32(data[at + 4..at + len - 1], 0) >> 8) != data[at + len - 1] { return Err(Error.Checksum(of: "header")) }
    var content: u64 = 0
    if flags & 8 != 0 {
        for k in 0..size(8) { content |= u64(data[at + 6 + k]) << (8 * u64(k)) }
    }
    return Ok(Some(Frame{ len: len, legacy: false, independent: flags & 0x20 != 0, block_checksum: flags & 0x10 != 0, content_checksum: flags & 4 != 0, has_size: flags & 8 != 0, content: size(content), block_max: block_bytes(int(bd >> 4)) }))
}

fn is_frame(data: string, at: size) -> bool {
    return data[at] == 0x04 && data[at + 1] == 0x22 && data[at + 2] == 0x4D && data[at + 3] == 0x18
}

fn is_legacy(data: string, at: size) -> bool {
    return data[at] == 0x02 && data[at + 1] == 0x21 && data[at + 2] == 0x4C && data[at + 3] == 0x18
}

fn is_skippable(data: string, at: size) -> bool {
    return data[at] & 0xF0 == 0x50 && data[at + 1] == 0x2A && data[at + 2] == 0x4D && data[at + 3] == 0x18
}

/// Decompresses data: every frame in it, one after another, skippable
/// frames passed over, every checksum and size the frames carry
/// verified. Anything that is not a frame is an error. The output is
/// limited to default_max_output bytes.
pub fn decompress(data: string) -> Result[string, Error] {
    return decompress_max(data, default_max_output)
}

/// decompress with a limit of max bytes of output in all. While the
/// pieces of the output are joined at the end, the output is held
/// twice.
pub fn decompress_max(data: string, max: size) -> Result[string, Error] {
    var r = reader(Whole{ data: data.copy(), pos: 0 })
    var parts = List[string]()
    var total: size = 0
    loop {
        let piece = r.read_some(1 << 30)?
        if piece.len() == 0 { break }
        if piece.len() > max - total { return Err(Error.TooLarge(limit: max)) }
        total += piece.len()
        parts.push(piece)
    }
    if parts.len() == 1 { return Ok(parts.pop() or "") }
    return Ok(strings.join(parts, ""))
}

// Whole is a string as an io.Reader, handing out what is asked for.
struct Whole {
    data: string
    pos: size
}

fn (w: inout Whole) read(max: size) -> Result[string, io.Error] {
    var n = w.data.len() - w.pos
    if n > max { n = max }
    let out = w.data[w.pos..w.pos + n].copy()
    w.pos += n
    return Ok(out)
}

let at_frame: int = 0
let at_block: int = 1
let at_sum: int = 2
let at_end: int = 3

/// LZ4 frames read through an io.Reader and decompressed as they are
/// read. It is an io.Reader itself. Frames one after another read as
/// their contents joined.
pub struct Reader[R: io.Reader] {
    src: R
    src_ended: bool
    /// Input read and not yet decoded, from `pos`; `taken` is how many
    /// bytes of input lie before buf.
    buf: string
    pos: size
    taken: size
    /// Bytes of a skippable frame still to pass over.
    skip: size
    state: int
    frame: Frame
    /// The decoded bytes matches may still reach: full pieces, of
    /// which `dropped` have been let go, and the piece being filled,
    /// held in a list so that it can be taken out and put back.
    chunks: List[string]
    dropped: size
    cur: List[strbuf]
    /// The position of the first byte a match may reach, and of the
    /// first byte not yet moved to ready.
    floor: size
    given: size
    produced: size
    sum: xxhash.Hasher32
    /// Decoded and not yet returned, from the piece at ready_at on.
    ready: List[string]
    ready_at: size
    frames: size
    why: string
}

/// Reads LZ4 frames from r.
pub fn reader[R: io.Reader](r: own R) -> Reader[R] {
    var cur = List[strbuf]()
    cur.push(strbuf())
    return Reader[R]{ src: r, src_ended: false, buf: "", pos: 0, taken: 0, skip: 0, state: at_frame, frame: legacy_frame(), chunks: List[string](), dropped: 0, cur: cur, floor: 0, given: 0, produced: 0, sum: xxhash.new32(0), ready: List[string](), ready_at: 0, frames: 0, why: "" }
}

// more reads from the source behind what is unread, `want` bytes when
// a block is known to need them; false at its end.
fn (r: inout Reader[R]) more(want: size) -> Result[bool, Error] {
    if r.src_ended { return Ok(false) }
    let piece = r.src.read(if want > 65536 { want } else { 65536 })?
    if piece.len() == 0 {
        r.src_ended = true
        return Ok(false)
    }
    r.taken += r.pos
    r.buf = if r.pos >= r.buf.len() { piece } else { r.buf[r.pos..] + piece }
    r.pos = 0
    return Ok(true)
}

// total is the position after the last decoded byte.
fn (r: Reader[R]) total() -> size {
    return ((r.dropped + r.chunks.len()) << 14) + r.cur[0].len()
}

// collect moves decoded bytes to ready: the full pieces, and with
// `all` what the piece being filled holds too. Pieces further back
// than the 64 KiB a match can reach are let go.
fn (r: inout Reader[R]) collect(all: bool) {
    let cbase = (r.dropped + r.chunks.len()) << 14
    while r.given < cbase {
        let piece = r.chunks[(r.given >> 14) - r.dropped][r.given & 16383..].copy()
        r.given += piece.len()
        if r.frame.content_checksum { r.sum.update(piece) }
        r.ready.push(piece)
    }
    if all {
        var cur = r.cur.pop() or strbuf()
        if r.given < cbase + cur.len() {
            // The piece goes on being filled: what it holds is copied
            // back, 16 KiB at most.
            let s = cur.into_string()
            let piece = s[r.given - cbase..].copy()
            r.given = cbase + s.len()
            if r.frame.content_checksum { r.sum.update(piece) }
            r.ready.push(piece)
            cur = strbuf()
            cur.push(s)
        }
        r.cur.push(cur)
    }
    while r.chunks.len() > 0 && ((r.dropped + 1) << 14) + 65536 <= r.given {
        discard r.chunks.remove(0)
        r.dropped += 1
    }
}

// step decodes the next thing in the input: a frame header, a block,
// a checksum; or, when the input read so far does not hold it whole,
// hands out what is decoded and then reads more.
fn (r: inout Reader[R]) step() -> Result[(), Error] {
    let have = r.buf.len() - r.pos
    let here = r.taken + r.pos
    var want: size = 0
    if r.skip > 0 {
        let n = if have < r.skip { have } else { r.skip }
        r.pos += n
        r.skip -= n
        if r.skip > 0 && !r.more(0)? { return Err(Error.Truncated) }
        return Ok(())
    }
    if r.state == at_frame {
        if have == 0 && r.src_ended {
            if r.frames == 0 { return Err(Error.Truncated) }
            r.state = at_end
            return Ok(())
        }
        if have >= 4 {
            var found = false
            if is_legacy(r.buf, r.pos) {
                r.frame = legacy_frame()
                r.pos += 4
                found = true
            } else if is_frame(r.buf, r.pos) {
                if let Some(f) = frame_header(r.buf, r.pos)? {
                    r.frame = f
                    r.pos += f.len
                    found = true
                }
            } else if is_skippable(r.buf, r.pos) {
                if have >= 8 {
                    r.skip = size(u32_at(r.buf, r.pos + 4))
                    r.pos += 8
                    r.frames += 1
                    return Ok(())
                }
            } else {
                return corrupt(here, "not an lz4 frame")
            }
            if found {
                r.floor = r.total()
                r.given = r.floor
                r.produced = 0
                r.sum = xxhash.new32(0)
                r.state = at_block
                return Ok(())
            }
        }
    } else if r.state == at_block {
        // A legacy frame ends where the input does, or where another
        // frame starts.
        if r.frame.legacy && ((have == 0 && r.src_ended) || (have >= 4 && (is_frame(r.buf, r.pos) || is_legacy(r.buf, r.pos) || is_skippable(r.buf, r.pos)))) {
            r.collect(true)
            r.frames += 1
            r.state = at_frame
            return Ok(())
        }
        if have >= 4 {
            let word = u32_at(r.buf, r.pos)
            let raw = !r.frame.legacy && word & 0x80000000 != 0
            let len = size(word & 0x7FFFFFFF)
            if len == 0 && !r.frame.legacy {
                r.pos += 4
                if r.frame.has_size && r.produced != r.frame.content { return corrupt(here, f"the frame holds {r.produced} bytes and announces {r.frame.content}") }
                r.collect(true)
                if r.frame.content_checksum {
                    r.state = at_sum
                } else {
                    r.state = at_frame
                    r.frames += 1
                }
                return Ok(())
            }
            // A block that does not shrink is stored, so none is
            // larger than what it decodes to; the bound for a legacy
            // block is the reference's.
            if len > (if r.frame.legacy { r.frame.block_max + r.frame.block_max / 255 + 16 } else { r.frame.block_max }) { return corrupt(here, "a block larger than the frame allows") }
            let tail: size = if r.frame.block_checksum { 4 } else { 0 }
            want = if have >= 4 + len + tail { 0 } else { 4 + len + tail - have }
            if have >= 4 + len + tail {
                let data = r.buf[r.pos + 4..r.pos + 4 + len].copy()
                if r.frame.block_checksum && xxhash.sum32(data, 0) != u32_at(r.buf, r.pos + 4 + len) { return Err(Error.Checksum(of: "block")) }
                let before = r.total()
                var cur = r.cur.pop() or strbuf()
                if raw {
                    cur = emit(cur, &r.chunks, data)
                } else {
                    // A block that stands alone reaches no further back
                    // than its own first byte; no block reaches beyond
                    // the pieces still held.
                    var floor = if r.frame.independent { before } else { r.floor }
                    if floor < r.dropped << 14 { floor = r.dropped << 14 }
                    let (left, code) = run(cur, &r.chunks, r.dropped, floor, data, r.frame.block_max)
                    cur = left
                    if code != run_ok {
                        r.cur.push(cur)
                        return corrupt(here, run_message(code))
                    }
                }
                r.cur.push(cur)
                r.produced += r.total() - before
                r.pos += 4 + len + tail
                r.collect(false)
                return Ok(())
            }
        }
    } else if have >= 4 {
        if r.sum.sum() != u32_at(r.buf, r.pos) { return Err(Error.Checksum(of: "content")) }
        r.pos += 4
        r.frames += 1
        r.state = at_frame
        return Ok(())
    }
    // More input is needed. What is already decoded goes out first:
    // the source may not have more for a long time.
    if r.given < r.total() {
        r.collect(true)
        return Ok(())
    }
    if !r.more(want)? && !(r.state == at_frame && r.buf.len() - r.pos == 0) && !(r.state == at_block && r.frame.legacy && r.buf.len() - r.pos == 0) { return Err(Error.Truncated) }
    return Ok(())
}

/// Up to max decompressed bytes, and an empty string at the end of
/// the input, with the reason when the data is bad. The last bytes of
/// a frame may be returned before its checksum has been read, so the
/// data is known to be good only once the end has been reached. A max
/// of 0 reads nothing and returns "" at once (io.Reader).
pub fn (r: inout Reader[R]) read_some(max: size) -> Result[string, Error] {
    if max == 0 { return Ok("") }
    loop {
        if r.ready_at < r.ready.len() {
            let piece = r.ready[r.ready_at].copy()
            if piece.len() <= max {
                r.ready_at += 1
                if r.ready_at == r.ready.len() {
                    r.ready.clear()
                    r.ready_at = 0
                }
                if piece.len() == 0 { continue }
                return Ok(piece)
            }
            r.ready[r.ready_at] = piece[max..].copy()
            return Ok(piece[..max].copy())
        }
        if r.state == at_end { return Ok("") }
        r.step()?
    }
}

/// read_some as the io.Reader interface spells it. An io.Error has no
/// way to say "bad lz4 data", so that comes back as Other(5), the
/// system's I/O error, and failure() has the reason.
pub fn (r: inout Reader[R]) read(max: size) -> Result[string, io.Error] {
    return match r.read_some(max) {
        Ok(s)  => Ok(s)
        Err(e) => {
            r.why = e.message()
            match e {
                Io(inner) => Err(inner)
                _         => Err(io.Error.Other(code: 5))
            }
        }
    }
}

/// Why the last read failed; empty when none has.
pub fn (r: Reader[R]) failure() -> string {
    return r.why.copy()
}

/// LZ4 data written through an io.Writer, compressed as it is
/// written: one frame. close() ends the frame; dropping the Writer
/// closes it too, though a failure then is lost, so close() first
/// when it matters.
pub struct Writer[W: io.Writer] {
    dst: W
    f: Framer
    closed: bool
    pending: List[string]
    held: size
}

/// Writes an LZ4 frame to w, as the lz4 command does by default.
pub fn writer[W: io.Writer](w: own W) -> Writer[W] {
    return writer_with(w, options())
}

/// writer with the block size, the dependence of blocks and the
/// checksums chosen.
pub fn writer_with[W: io.Writer](w: own W, o: Options) -> Writer[W] {
    return Writer[W]{ dst: w, f: framer(o), closed: false, pending: List[string](), held: 0 }
}

fn (w: inout Writer[W]) emit(last: bool) -> Result[(), io.Error] {
    var out = strbuf()
    let data = strings.join(w.pending, "")
    w.pending.clear()
    w.held = 0
    if data.len() > 0 || last { w.f.add(&out, data, last) }
    if out.len() == 0 { return Ok(()) }
    return w.dst.write(out.into_string())
}

/// Compresses data onto the frame. It reaches the sink when a block
/// of it has gathered, or at flush() or close().
pub fn (w: inout Writer[W]) write(data: string) -> Result[(), io.Error] {
    if w.closed || data.len() == 0 { return Ok(()) }
    w.pending.push(data.copy())
    w.held += data.len()
    if w.held >= block_bytes(w.f.o.block_size) { w.emit(false)? }
    return Ok(())
}

/// Writes out everything written so far, as whole blocks a reader can
/// decode without waiting for more.
pub fn (w: inout Writer[W]) flush() -> Result[(), io.Error] {
    if w.closed { return Ok(()) }
    return w.emit(false)
}

/// Ends the frame: the rest of the data, the end mark, and the
/// checksum when there is one. Writes after it are ignored.
pub fn (w: inout Writer[W]) close() -> Result[(), io.Error] {
    if w.closed { return Ok(()) }
    w.closed = true
    return w.emit(true)
}

/// The writer the frame goes to.
pub fn (w: Writer[W]) sink() -> borrow W {
    return w.dst
}

/// Runs when a Writer goes out of scope: closes it if close() was not
/// called, discarding any error.
pub fn (w: own Writer[W]) drop() {
    if w.closed { return }
    var last = w
    discard last.close()
}
