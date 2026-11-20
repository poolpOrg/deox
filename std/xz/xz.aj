// Decompression of .xz files and of the older .lzma files: whole
// strings, and a Reader over an io.Reader that decodes a piece at a
// time. There is no compression here.
//
//   let data = xz.decompress(packed)?
//   var r = xz.reader(file)
//   let old = xz.decompress_lzma(packed)?
//
// An .xz file is read with everything xz itself writes: LZMA2, blocks
// with and without their sizes, the CRC32, CRC64 and SHA-256 checks,
// the index and footer, which are verified against the blocks, several
// streams one after another and the padding between them, and the
// filters that may stand in front of LZMA2: delta, and the branch
// converters for x86, ARM, ARM Thumb, ARM64, PowerPC and SPARC. The
// IA-64 and RISC-V converters, and a check of a type xz does not
// define, are Unsupported errors. An .lzma file is the bare LZMA
// stream with a thirteen-byte header.
//
// Nothing here trusts its input: a malformed file is an Error value
// that names the byte at fault. A file says how large a dictionary it
// needs, which is how far back its matches reach: one over the cap is
// refused before anything is decoded (default_dict_max, 128 MiB;
// `xz -9` uses 64 MiB). The output of decompress stops at
// default_max_output, 1 GiB, or at the cap it is given. A Reader holds
// the dictionary, in pieces of 16 KiB and never more of it than has
// been decoded, one chunk of input (64 KiB) and one of output (2 MiB),
// and the probabilities of the coder: 28 KiB for an .xz file, up to
// 6 MiB for an .lzma file that asks for the most. decompress holds its
// output beside that, twice while it joins the pieces at the end.
import "hash"
import "io"
import "sha256"
import "strings"

/// The most output decompress produces before giving up with
/// TooLarge: 1 GiB.
pub let default_max_output: size = 1073741824

/// The largest dictionary a file may ask for before it is refused
/// with Dictionary: 128 MiB.
pub let default_dict_max: size = 134217728

/// Why a file could not be decoded.
pub enum Error {
    /// The file breaks the format at about byte `at` of the input.
    Corrupt(at: size, why: string)
    /// The input ends inside the file: at is how many bytes of it there
    /// were, stream the stream it ends in, from 1, and blocks how many
    /// blocks of that stream were whole.
    Truncated(at: size, stream: size, blocks: size)
    /// The output would pass the limit.
    TooLarge(limit: size)
    /// The file needs a dictionary of `need` bytes, over the limit.
    Dictionary(need: size, limit: size)
    /// A check does not match: the "CRC32", "CRC64" or "SHA-256" of a
    /// block, or the CRC32 of the "header", a "block header", the
    /// "index" or the "footer".
    Checksum(of: string)
    /// The file uses a filter or a check this package does not have.
    Unsupported(why: string)
    /// The source failed.
    Io(io.Error)
}

/// The error as one line starting with "xz: ".
pub fn (e: Error) message() -> string {
    return match e {
        Corrupt(at, why)              => f"xz: {why} (at byte {at})"
        Truncated(at, stream, blocks) => f"xz: the file ends early, at byte {at}, in stream {stream} after {blocks} whole block(s)"
        TooLarge(limit)               => f"xz: the output passes the limit of {limit} bytes"
        Dictionary(need, limit)       => f"xz: the file needs a dictionary of {need} bytes, over the limit of {limit}"
        Checksum(of)                  => f"xz: the {of} does not match"
        Unsupported(why)              => f"xz: {why}"
        Io(inner)                     => f"xz: {inner.message()}"
    }
}

fn corrupt[T](at: size, why: string) -> Result[T, Error] {
    return Err(Error.Corrupt(at: at, why: why.copy()))
}

// Decoded bytes are kept in pieces of 16 KiB: the ones that are full,
// as strings, and the one being filled, as a strbuf. A match that
// reaches into a full piece is copied from it in one move; only one
// that reaches into the piece being filled, which may overlap what it
// writes, goes byte by byte. A Reader hands the full pieces on as they
// are and lets them go once they lie further back than the
// dictionary, so it never copies its dictionary. `dropped` is how many
// pieces have gone that way: the byte at position p is in piece
// (p >> 14) - dropped.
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

fn u32_at(s: string, at: size) -> u32 {
    return u32(s[at]) | u32(s[at + 1]) << 8 | u32(s[at + 2]) << 16 | u32(s[at + 3]) << 24
}

// vli reads a number of up to nine bytes, seven bits each, at
// data[at..end]: the value and its length. None when data ends inside
// it, and (0, 0) when it is malformed.
fn vli(data: string, at: size, end: size) -> Option[(u64, size)] {
    var v: u64 = 0
    for i in 0..size(9) {
        if at + i >= end { return None }
        let b = data[at + i]
        if b == 0 && i > 0 { return Some((0, 0)) }
        v |= u64(b & 0x7F) << (7 * u64(i))
        if b & 0x80 == 0 { return Some((v, i + 1)) }
    }
    return Some((0, 0))
}

// The filters that may stand in front of LZMA2.
let f_delta: int = 3
let f_x86: int = 4
let f_powerpc: int = 5
let f_arm: int = 7
let f_armthumb: int = 8
let f_sparc: int = 9
let f_arm64: int = 10

// One filter undoing its transformation on a stream that arrives in
// pieces.
struct Filter {
    id: int
    /// How far back the delta filter looks, and the last 256 bytes it
    /// gave.
    dist: size
    ring: List[u8]
    /// The position in the stream of the first byte of `held`.
    pos: u32
    /// Bytes kept back because an instruction may continue in the
    /// next piece.
    held: string
    /// What the x86 converter remembers of the bytes before.
    mask: u32
    prev: u32
}

fn msb(b: u8) -> bool {
    return b == 0 || b == 0xFF
}

// x86 undoes the conversion of call and jump targets on data and
// returns how many bytes it settled; the last four at most stay
// unsettled until more follows.
fn (f: inout Filter) x86(out: inout strbuf, data: string) -> size {
    let n = data.len()
    if n < 5 { return 0 }
    var mask = f.mask
    var prev = f.prev
    let now = f.pos
    if u32.wrapping_sub(now, prev) > 5 { prev = u32.wrapping_sub(now, 5) }
    let limit = n - 5
    var at: size = 0
    var from: size = 0
    while at <= limit {
        let b = data[at]
        if b != 0xE8 && b != 0xE9 {
            at += 1
            continue
        }
        let here = u32.wrapping_add(now, u32.truncate(at))
        let gap = u32.wrapping_sub(here, prev)
        prev = here
        if gap > 5 {
            mask = 0
        } else {
            for _ in 0..gap { mask = (mask & 0x77) << 1 }
        }
        let top = data[at + 4]
        let allowed = (mask >> 1) & 7
        if msb(top) && allowed != 3 && allowed < 5 && (mask >> 1) < 0x10 {
            var src = u32(top) << 24 | u32(data[at + 3]) << 16 | u32(data[at + 2]) << 8 | u32(data[at + 1])
            var dest: u32 = 0
            loop {
                dest = u32.wrapping_sub(src, u32.wrapping_add(here, 5))
                if mask == 0 { break }
                let which = mask >> 1
                let i: u32 = if which == 0 { 0 } else if which == 1 { 1 } else if which < 4 { 2 } else { 3 }
                if !msb(u8.truncate(dest >> (24 - i * 8))) { break }
                src = dest ^ u32.wrapping_sub(u32(1) << (32 - i * 8), 1)
            }
            out.push(data[from..at + 1])
            out.push_byte(u8.truncate(dest))
            out.push_byte(u8.truncate(dest >> 8))
            out.push_byte(u8.truncate(dest >> 16))
            out.push_byte(if (dest >> 24) & 1 != 0 { 0xFF } else { 0 })
            at += 5
            from = at
            mask = 0
        } else {
            at += 1
            mask |= 1
            if msb(top) { mask |= 0x10 }
        }
    }
    out.push(data[from..at])
    f.mask = mask
    f.prev = prev
    return at
}

// words undoes a converter that works on aligned instructions of four
// bytes (two for ARM Thumb) and returns how many bytes it settled.
fn (f: inout Filter) words(out: inout strbuf, data: string) -> size {
    let n = data.len()
    var at: size = 0
    var from: size = 0
    let step: size = if f.id == f_armthumb { 2 } else { 4 }
    while at + 4 <= n {
        let b0 = u32(data[at])
        let b1 = u32(data[at + 1])
        let b2 = u32(data[at + 2])
        let b3 = u32(data[at + 3])
        let pc = u32.wrapping_add(f.pos, u32.truncate(at))
        var hit = false
        var w: u32 = 0
        var big = false
        if f.id == f_arm {
            if b3 == 0xEB {
                let src = (b2 << 16 | b1 << 8 | b0) << 2
                w = (u32.wrapping_sub(src, u32.wrapping_add(pc, 8)) >> 2) & 0xFFFFFF | 0xEB000000
                hit = true
            }
        } else if f.id == f_arm64 {
            let instr = b3 << 24 | b2 << 16 | b1 << 8 | b0
            if instr & 0xFC000000 == 0x94000000 {
                w = 0x94000000 | (u32.wrapping_sub(instr, pc >> 2) & 0x03FFFFFF)
                hit = true
            } else if instr & 0x9F000000 == 0x90000000 {
                let src = ((instr >> 29) & 3) | ((instr >> 3) & 0x001FFFFC)
                if u32.wrapping_add(src, 0x00020000) & 0x001C0000 == 0 {
                    let dest = u32.wrapping_sub(src, pc >> 12)
                    w = (instr & 0x9000001F) | (dest & 3) << 29 | (dest & 0x0003FFFC) << 3 | (u32.wrapping_sub(0, dest & 0x00020000) & 0x00E00000)
                    hit = true
                }
            }
        } else if f.id == f_powerpc {
            if b0 >> 2 == 0x12 && b3 & 3 == 1 {
                let src = (b0 & 3) << 24 | b1 << 16 | b2 << 8 | (b3 & 0xFC)
                let dest = u32.wrapping_sub(src, pc)
                w = 0x48000000 | (dest & 0x03FFFFFC) | (b3 & 3)
                hit = true
                big = true
            }
        } else if f.id == f_sparc {
            if (b0 == 0x40 && b1 & 0xC0 == 0) || (b0 == 0x7F && b1 & 0xC0 == 0xC0) {
                let src = (b0 << 24 | b1 << 16 | b2 << 8 | b3) << 2
                let dest = u32.wrapping_sub(src, pc) >> 2
                w = ((u32.wrapping_sub(0, (dest >> 22) & 1) << 22) & 0x3FFFFFFF) | (dest & 0x3FFFFF) | 0x40000000
                hit = true
                big = true
            }
        } else if b1 & 0xF8 == 0xF0 && b3 & 0xF8 == 0xF8 {
            let src = ((b1 & 7) << 19 | b0 << 11 | (b3 & 7) << 8 | b2) << 1
            let dest = u32.wrapping_sub(src, u32.wrapping_add(pc, 4)) >> 1
            out.push(data[from..at])
            out.push_byte(u8.truncate(dest >> 11))
            out.push_byte(u8.truncate(0xF0 | ((dest >> 19) & 7)))
            out.push_byte(u8.truncate(dest))
            out.push_byte(u8.truncate(0xF8 | ((dest >> 8) & 7)))
            at += 4
            from = at
            continue
        }
        if hit {
            out.push(data[from..at])
            if big {
                out.push_byte(u8.truncate(w >> 24))
                out.push_byte(u8.truncate(w >> 16))
                out.push_byte(u8.truncate(w >> 8))
                out.push_byte(u8.truncate(w))
            } else {
                out.push_byte(u8.truncate(w))
                out.push_byte(u8.truncate(w >> 8))
                out.push_byte(u8.truncate(w >> 16))
                out.push_byte(u8.truncate(w >> 24))
            }
            from = at + 4
        }
        at += step
    }
    // What follows the last whole instruction waits for the rest of it.
    if at > n { at = n }
    if from > at { at = from }
    out.push(data[from..at])
    return at
}

// apply passes data through the filter; with last, what it kept back
// comes out as it is.
fn (f: inout Filter) apply(data: string, last: bool) -> string {
    var out = strbuf()
    if f.id == f_delta {
        var at = size(f.pos)
        for i in 0..data.len() {
            let b = u8.wrapping_add(data[i], f.ring[(at + 256 - f.dist) & 255])
            f.ring[at & 255] = b
            out.push_byte(b)
            at += 1
        }
        f.pos = u32.truncate(at)
        return out.into_string()
    }
    let all = if f.held.len() == 0 { data.copy() } else { f.held + data }
    let done = if f.id == f_x86 { f.x86(&out, all) } else { f.words(&out, all) }
    f.pos = u32.wrapping_add(f.pos, u32.truncate(done))
    if last {
        out.push(all[done..])
        f.held = ""
    } else {
        f.held = all[done..].copy()
    }
    return out.into_string()
}

let s_header: int = 0
let s_block: int = 1
let s_chunk: int = 2
let s_block_end: int = 3
let s_index: int = 4
let s_footer: int = 5
let s_padding: int = 6
let s_alone: int = 7
let s_alone_body: int = 8
let s_end: int = 9

/// An .xz file, or with lzma_reader an .lzma file, read through an
/// io.Reader and decompressed as it is read. It is an io.Reader
/// itself. Streams one after another read as their contents joined.
pub struct Reader[R: io.Reader] {
    src: R
    src_ended: bool
    /// Input read and not yet decoded, from `pos`; `taken` is how many
    /// bytes of input lie before buf.
    buf: string
    pos: size
    taken: size
    state: int
    alone: bool
    dict_max: size
    z: Lzma
    /// The dictionary the block asks for.
    dict: size
    /// The decoded bytes matches may still reach: full pieces, of
    /// which `dropped` have been let go and `dead` emptied, and the
    /// piece being filled, held in a list so that it can be taken out
    /// and put back.
    chunks: List[string]
    dropped: size
    dead: size
    cur: List[strbuf]
    /// The position of the first byte since the dictionary was reset,
    /// and of the first byte not yet passed on.
    floor: size
    given: size
    /// The filters of the block, in the order they are undone.
    filters: List[Filter]
    /// The check of the stream: 0 none, 1 CRC32, 4 CRC64, 10 SHA-256.
    check: int
    crc32: u32
    crc64: u64
    sha: sha256.Hasher
    /// The stream flags, which the footer repeats.
    flags: string
    /// Where the block's header started and its compressed data, and
    /// the sizes its header announces; all ones for none.
    block_at: size
    data_at: size
    head_len: size
    want_packed: u64
    want_size: u64
    /// Bytes the block has given, after its filters.
    block_size: size
    /// Whether the block's first chunk has been seen, and whether a
    /// chunk has set the coder's properties.
    first: bool
    has_props: bool
    /// The unpadded and uncompressed sizes of the blocks of the
    /// stream, for the index to be checked against.
    blocks: List[(u64, u64)]
    /// The index as it is read: where it started, the records left,
    /// the CRC32 so far.
    index_at: size
    index_left: u64
    index_seen: size
    index_crc: u32
    index_size: size
    /// For an .lzma file, the bytes still to come; all ones when the
    /// header does not say.
    left: u64
    /// Whether an .lzma file's data is complete and only the end of
    /// its coder is left to check.
    tail: bool
    /// Decoded and not yet returned, from the piece at ready_at on.
    ready: List[string]
    ready_at: size
    streams: size
    why: string
}

/// Reads an .xz file from r, with the default dictionary limit.
pub fn reader[R: io.Reader](r: own R) -> Reader[R] {
    return reader_with(r, default_dict_max)
}

/// reader with a limit on the dictionary a file may ask for.
pub fn reader_with[R: io.Reader](r: own R, dict_max: size) -> Reader[R] {
    var cur = List[strbuf]()
    cur.push(strbuf())
    return Reader[R]{ src: r, src_ended: false, buf: "", pos: 0, taken: 0, state: s_header, alone: false, dict_max: dict_max, z: lzma(), dict: 0, chunks: List[string](), dropped: 0, dead: 0, cur: cur, floor: 0, given: 0, filters: List[Filter](), check: 0, crc32: 0, crc64: 0, sha: sha256.new(), flags: "", block_at: 0, data_at: 0, head_len: 0, want_packed: 0, want_size: 0, block_size: 0, first: true, has_props: false, blocks: List[(u64, u64)](), index_at: 0, index_left: 0, index_seen: 0, index_crc: 0, index_size: 0, left: 0, tail: false, ready: List[string](), ready_at: 0, streams: 0, why: "" }
}

/// Reads an .lzma file from r: the bare LZMA stream with its
/// thirteen-byte header, as `xz --format=lzma` and the old lzma
/// command write it.
pub fn lzma_reader[R: io.Reader](r: own R) -> Reader[R] {
    return lzma_reader_with(r, default_dict_max)
}

/// lzma_reader with a limit on the dictionary a file may ask for.
pub fn lzma_reader_with[R: io.Reader](r: own R, dict_max: size) -> Reader[R] {
    var out = reader_with(r, dict_max)
    out.alone = true
    out.state = s_alone
    return out
}

// truncated is the error of an input that ends where it is: every byte
// the source gave has been read into buf by then.
fn (r: Reader[R]) truncated() -> Error {
    return Error.Truncated(at: r.taken + r.buf.len(), stream: r.streams + 1, blocks: r.blocks.len())
}

// more reads from the source behind what is unread; false at its end.
fn (r: inout Reader[R]) more() -> Result[bool, Error] {
    if r.src_ended { return Ok(false) }
    let piece = r.src.read(65536)?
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

// pass sends decoded bytes through the block's filters, into its
// check, and on to ready.
fn (r: inout Reader[R]) pass(piece: own string, last: bool) {
    var data = piece
    for i in 0..r.filters.len() { data = r.filters[i].apply(data, last) }
    if data.len() == 0 { return }
    r.block_size += data.len()
    if r.check == 1 {
        r.crc32 = hash.crc32_update(r.crc32, data)
    } else if r.check == 4 {
        r.crc64 = hash.crc64_update(r.crc64, data)
    } else if r.check == 10 {
        r.sha.update(data)
    }
    r.ready.push(data)
}

// collect moves decoded bytes on: the full pieces, and with `all`
// what the piece being filled holds too; `last` tells the filters
// that the block ends here. Pieces further back than the dictionary
// are let go: emptied at once, and taken out of the list when half of
// it is empty.
fn (r: inout Reader[R]) collect(all: bool, last: bool) {
    let cbase = (r.dropped + r.chunks.len()) << 14
    while r.given < cbase {
        let piece = r.chunks[(r.given >> 14) - r.dropped][r.given & 16383..].copy()
        r.given += piece.len()
        r.pass(piece, false)
    }
    if all {
        var cur = r.cur.pop() or strbuf()
        if r.given < cbase + cur.len() {
            // The piece goes on being filled: what it holds is copied
            // back, 16 KiB at most.
            let s = cur.into_string()
            let piece = s[r.given - cbase..].copy()
            r.given = cbase + s.len()
            cur = strbuf()
            cur.push(s)
            r.cur.push(cur)
            r.pass(piece, false)
        } else {
            r.cur.push(cur)
        }
    }
    if last { r.pass("", true) }
    while r.dead < r.chunks.len() && ((r.dropped + r.dead + 1) << 14) + r.dict <= r.given {
        r.chunks[r.dead] = ""
        r.dead += 1
    }
    if r.dead >= 64 && r.dead * 2 >= r.chunks.len() {
        var kept = List[string]()
        for i in r.dead..r.chunks.len() { kept.push(r.chunks[i].copy()) }
        r.chunks = kept
        r.dropped += r.dead
        r.dead = 0
    }
}

// oldest is the first position a match may reach: since the
// dictionary was reset, and within the pieces still held.
fn (r: Reader[R]) oldest() -> size {
    let kept = (r.dropped + r.dead) << 14
    return if r.floor > kept { r.floor } else { kept }
}

// block_header reads the header at buf[pos..pos + len], which is all
// there, and sets the block up.
fn (r: inout Reader[R]) block_header(len: size, here: size) -> Result[(), Error] {
    let h = r.buf[r.pos..r.pos + len]
    if hash.crc32(h[..len - 4]) != u32_at(h, len - 4) { return Err(Error.Checksum(of: "CRC32 of a block header")) }
    let flags = h[1]
    if flags & 0x3C != 0 { return corrupt(here, "reserved bits in a block header") }
    let end = len - 4
    var q: size = 2
    r.want_packed = 0xFFFFFFFFFFFFFFFF
    r.want_size = 0xFFFFFFFFFFFFFFFF
    if flags & 0x40 != 0 {
        let (v, n) = vli(h, q, end) or (0, 0)
        if n == 0 || v == 0 { return corrupt(here, "a bad compressed size in a block header") }
        r.want_packed = v
        q += n
    }
    if flags & 0x80 != 0 {
        let (v, n) = vli(h, q, end) or (0, 0)
        if n == 0 { return corrupt(here, "a bad size in a block header") }
        r.want_size = v
        q += n
    }
    r.filters.clear()
    let count = size(flags & 3) + 1
    var has_lzma2 = false
    for i in 0..count {
        let (id, n) = vli(h, q, end) or (0, 0)
        if n == 0 { return corrupt(here, "a bad filter in a block header") }
        q += n
        let (plen, m) = vli(h, q, end) or (0, 0)
        if m == 0 || plen > u64(end - q - m) { return corrupt(here, "a bad filter in a block header") }
        q += m
        let props = h[q..q + size(plen)]
        q += size(plen)
        if id == 0x21 {
            if i + 1 != count || props.len() != 1 || props[0] > 40 { return corrupt(here, "a bad LZMA2 filter in a block header") }
            let b = u64(props[0])
            let need: u64 = if b == 40 { 0xFFFFFFFF } else { (2 | (b & 1)) << (b / 2 + 11) }
            if need > u64(r.dict_max) { return Err(Error.Dictionary(need: size(need), limit: r.dict_max)) }
            r.dict = size(need)
            has_lzma2 = true
            continue
        }
        if i + 1 == count { return corrupt(here, "a block whose last filter is not LZMA2") }
        var f = Filter{ id: int(id & 0xFF), dist: 0, ring: List[u8](), pos: 0, held: "", mask: 0, prev: 0xFFFFFFFB }
        if id == 3 {
            if props.len() != 1 { return corrupt(here, "a bad delta filter in a block header") }
            f.dist = size(props[0]) + 1
            for _ in 0..256 { f.ring.push(0) }
        } else if id == 4 || id == 5 || id == 7 || id == 8 || id == 9 || id == 10 {
            if props.len() == 4 {
                f.pos = u32_at(props, 0)
            } else if props.len() != 0 {
                return corrupt(here, "a bad filter in a block header")
            }
        } else if id == 6 || id == 11 {
            return Err(Error.Unsupported(why: if id == 6 { "the IA-64 filter is not supported" } else { "the RISC-V filter is not supported" }))
        } else {
            return Err(Error.Unsupported(why: f"the filter {id} is not known"))
        }
        r.filters.push(f)
    }
    if !has_lzma2 { return corrupt(here, "a block without LZMA2") }
    for i in q..end {
        if h[i] != 0 { return corrupt(here, "padding that is not zero in a block header") }
    }
    // The filters are listed as the encoder applied them; they are
    // undone last first.
    r.filters.reverse()
    r.block_at = here
    r.head_len = len
    r.data_at = here + len
    r.block_size = 0
    r.first = true
    r.has_props = false
    r.crc32 = 0
    r.crc64 = 0
    r.sha = sha256.new()
    r.pos += len
    r.state = s_chunk
    return Ok(())
}

fn check_len(check: int) -> size {
    return match check {
        0 => 0
        1 => 4
        4 => 8
        _ => 32
    }
}

// chunk decodes the LZMA2 chunk at buf[pos..]; false when the input
// read so far does not hold it whole.
fn (r: inout Reader[R]) chunk(here: size) -> Result[bool, Error] {
    let have = r.buf.len() - r.pos
    if have < 1 { return Ok(false) }
    let control = size(r.buf[r.pos])
    if control == 0 {
        r.pos += 1
        r.collect(true, true)
        r.state = s_block_end
        return Ok(true)
    }
    if control < 0x80 {
        if control > 2 { return corrupt(here, "an unknown LZMA2 chunk") }
        if have < 3 { return Ok(false) }
        let len = (size(r.buf[r.pos + 1]) << 8 | size(r.buf[r.pos + 2])) + 1
        if have < 3 + len { return Ok(false) }
        if control == 1 {
            // A new dictionary also wants new properties before the
            // next compressed chunk.
            r.floor = r.total()
            r.z.c.prev = 0
            r.has_props = false
        } else if r.first {
            return corrupt(here, "the first LZMA2 chunk does not reset the dictionary")
        }
        r.first = false
        let data = r.buf[r.pos + 3..r.pos + 3 + len].copy()
        let cur = r.cur.pop() or strbuf()
        r.cur.push(emit(cur, &r.chunks, data))
        r.z.c.prev = data[len - 1]
        r.pos += 3 + len
        r.collect(false, false)
        return Ok(true)
    }
    let head: size = if control >= 0xC0 { 6 } else { 5 }
    if have < head { return Ok(false) }
    let unpacked = ((control & 31) << 16 | size(r.buf[r.pos + 1]) << 8 | size(r.buf[r.pos + 2])) + 1
    let packed = (size(r.buf[r.pos + 3]) << 8 | size(r.buf[r.pos + 4])) + 1
    if have < head + packed { return Ok(false) }
    if control >= 0xE0 {
        r.floor = r.total()
        r.z.c.prev = 0
    } else if r.first {
        return corrupt(here, "the first LZMA2 chunk does not reset the dictionary")
    }
    r.first = false
    if control >= 0xC0 {
        if !r.z.set_props(r.buf[r.pos + 5], true) { return corrupt(here, "bad LZMA properties") }
        r.has_props = true
        r.z.reset()
    } else if !r.has_props {
        return corrupt(here, "an LZMA2 chunk before any properties")
    } else if control >= 0xA0 {
        r.z.reset()
    }
    if packed < 5 { return corrupt(here, "an LZMA2 chunk too short for its range coder") }
    let data = r.buf[r.pos + head..r.pos + head + packed].copy()
    if !r.z.start(data, 0) { return corrupt(here, "a range coder that does not start with zero") }
    let cur = r.cur.pop() or strbuf()
    let (left, code, ip, made) = run(&r.z.probs, &r.z.c, cur, &r.chunks, r.dropped, r.oldest(), r.dict, data, 5, true, unpacked, unpacked)
    r.cur.push(left)
    if code == lz_end { return corrupt(here, "an end marker inside an LZMA2 chunk") }
    if code != lz_more { return corrupt(here, lz_message(code)) }
    // The chunk must use its bytes exactly, and leave the coder empty.
    var end = ip
    var rest = r.z.c.code
    if r.z.c.range < 16777216 && end < packed {
        rest = rest << 8 | u32(data[end])
        end += 1
    }
    if made != unpacked || end != packed || rest != 0 { return corrupt(here, "an LZMA2 chunk that does not end where it says") }
    r.pos += head + packed
    r.collect(false, false)
    return Ok(true)
}

// step decodes the next thing in the input, or, when the input read
// so far does not hold it whole, hands out what is decoded and then
// reads more.
fn (r: inout Reader[R]) step() -> Result[(), Error] {
    let have = r.buf.len() - r.pos
    let here = r.taken + r.pos
    if r.state == s_header {
        if have >= 12 {
            if r.buf[r.pos..r.pos + 6] != "\xfd7zXZ\x00" { return corrupt(here, "not an xz file") }
            if hash.crc32(r.buf[r.pos + 6..r.pos + 8]) != u32_at(r.buf, r.pos + 8) { return Err(Error.Checksum(of: "CRC32 of the header")) }
            if r.buf[r.pos + 6] != 0 || r.buf[r.pos + 7] & 0xF0 != 0 { return corrupt(here, "reserved bits in the stream flags") }
            let check = int(r.buf[r.pos + 7])
            if check != 0 && check != 1 && check != 4 && check != 10 { return Err(Error.Unsupported(why: f"the check type {check} is not supported")) }
            r.check = check
            r.flags = r.buf[r.pos + 6..r.pos + 8].copy()
            r.blocks.clear()
            r.pos += 12
            r.state = s_block
            return Ok(())
        }
        if have > 0 && have < 6 && !strings.starts_with("\xfd7zXZ\x00", r.buf[r.pos..]) { return corrupt(here, "not an xz file") }
        if have >= 6 && r.buf[r.pos..r.pos + 6] != "\xfd7zXZ\x00" { return corrupt(here, "not an xz file") }
    } else if r.state == s_block {
        if have >= 1 {
            let first = size(r.buf[r.pos])
            if first == 0 {
                r.index_at = here
                r.index_crc = hash.crc32_update(0, "\x00")
                r.index_seen = 0
                r.index_size = 1
                r.pos += 1
                r.index_left = 0xFFFFFFFFFFFFFFFF
                r.state = s_index
                return Ok(())
            }
            let len = (first + 1) * 4
            if have >= len { return r.block_header(len, here) }
        }
    } else if r.state == s_chunk {
        if r.chunk(here)? { return Ok(()) }
    } else if r.state == s_block_end {
        let packed = here - r.data_at
        let pad = (4 - packed % 4) % 4
        let clen = check_len(r.check)
        if have >= pad + clen {
            for i in 0..pad {
                if r.buf[r.pos + i] != 0 { return corrupt(here, "padding that is not zero after a block") }
            }
            if r.want_packed != 0xFFFFFFFFFFFFFFFF && r.want_packed != u64(packed) { return corrupt(here, "a block whose compressed size is not what its header says") }
            if r.want_size != 0xFFFFFFFFFFFFFFFF && r.want_size != u64(r.block_size) { return corrupt(here, "a block whose size is not what its header says") }
            let c = r.pos + pad
            if r.check == 1 {
                if r.crc32 != u32_at(r.buf, c) { return Err(Error.Checksum(of: "CRC32 of a block")) }
            } else if r.check == 4 {
                if r.crc64 != u64(u32_at(r.buf, c)) | u64(u32_at(r.buf, c + 4)) << 32 { return Err(Error.Checksum(of: "CRC64 of a block")) }
            } else if r.check == 10 {
                if r.sha.sum() != r.buf[c..c + 32] { return Err(Error.Checksum(of: "SHA-256 of a block")) }
            }
            r.blocks.push((u64(r.head_len + packed + clen), u64(r.block_size)))
            r.pos += pad + clen
            r.state = s_block
            return Ok(())
        }
    } else if r.state == s_index {
        if r.index_left == 0xFFFFFFFFFFFFFFFF {
            // The number of records, which is the number of blocks.
            if let Some((v, n)) = vli(r.buf, r.pos, r.buf.len()) {
                if n == 0 || v != u64(r.blocks.len()) { return corrupt(here, "an index that does not list the blocks of the stream") }
                r.index_crc = hash.crc32_update(r.index_crc, r.buf[r.pos..r.pos + n])
                r.index_size += n
                r.pos += n
                r.index_left = v
                return Ok(())
            }
        } else if r.index_left > 0 {
            if let Some((unpadded, n)) = vli(r.buf, r.pos, r.buf.len()) {
                if let Some((plain, m)) = vli(r.buf, r.pos + n, r.buf.len()) {
                    let (want_unpadded, want_plain) = r.blocks[r.index_seen]
                    if n == 0 || m == 0 || unpadded != want_unpadded || plain != want_plain { return corrupt(here, "an index that does not match the blocks of the stream") }
                    r.index_crc = hash.crc32_update(r.index_crc, r.buf[r.pos..r.pos + n + m])
                    r.index_size += n + m
                    r.pos += n + m
                    r.index_seen += 1
                    r.index_left -= 1
                    return Ok(())
                }
            }
        } else {
            let pad = (4 - r.index_size % 4) % 4
            if have >= pad + 4 {
                for i in 0..pad {
                    if r.buf[r.pos + i] != 0 { return corrupt(here, "padding that is not zero in the index") }
                }
                r.index_crc = hash.crc32_update(r.index_crc, r.buf[r.pos..r.pos + pad])
                if r.index_crc != u32_at(r.buf, r.pos + pad) { return Err(Error.Checksum(of: "CRC32 of the index")) }
                r.index_size += pad + 4
                r.pos += pad + 4
                r.state = s_footer
                return Ok(())
            }
        }
    } else if r.state == s_footer {
        if have >= 12 {
            let f = r.buf[r.pos..r.pos + 12]
            if f[10] != 'Y' || f[11] != 'Z' { return corrupt(here, "a stream without its footer") }
            if hash.crc32(f[4..10]) != u32_at(f, 0) { return Err(Error.Checksum(of: "CRC32 of the footer")) }
            if f[8..10] != r.flags { return corrupt(here, "a footer whose flags are not the header's") }
            if (size(u32_at(f, 4)) + 1) * 4 != r.index_size { return corrupt(here, "a footer that does not point at the index") }
            r.pos += 12
            r.streams += 1
            r.state = s_padding
            return Ok(())
        }
    } else if r.state == s_padding {
        // Zeros in fours may follow a stream, and another stream.
        if have == 0 && r.src_ended {
            r.state = s_end
            return Ok(())
        }
        if have >= 4 {
            if u32_at(r.buf, r.pos) == 0 {
                r.pos += 4
            } else {
                r.state = s_header
            }
            return Ok(())
        }
        if r.src_ended { return corrupt(here, "bytes after the last stream") }
    } else if r.state == s_alone {
        if have >= 13 {
            if !r.z.set_props(r.buf[r.pos], false) { return corrupt(here, "not an lzma file") }
            let need = size(u32_at(r.buf, r.pos + 1))
            if need > r.dict_max { return Err(Error.Dictionary(need: need, limit: r.dict_max)) }
            r.dict = if need < 4096 { 4096 } else { need }
            r.left = u64(u32_at(r.buf, r.pos + 5)) | u64(u32_at(r.buf, r.pos + 9)) << 32
            r.z.reset()
            r.pos += 13
            r.state = s_alone_body
            r.first = true
            return Ok(())
        }
    } else if r.state == s_alone_body {
        if r.first {
            if have >= 5 {
                if !r.z.start(r.buf, r.pos) { return corrupt(here, "a range coder that does not start with zero") }
                r.pos += 5
                r.first = false
                return Ok(())
            }
        } else if r.tail {
            // The data is complete. The coder takes one more byte if
            // it is owed one, and must then be at zero with nothing
            // after it.
            if r.z.c.range < 16777216 {
                if have >= 1 {
                    r.z.c.range = r.z.c.range << 8
                    r.z.c.code = r.z.c.code << 8 | u32(r.buf[r.pos])
                    r.pos += 1
                    return Ok(())
                }
                if r.src_ended { return Err(r.truncated()) }
            } else {
                if r.z.c.code != 0 { return corrupt(here, "the range coder does not end at zero") }
                if have > 0 || !r.at_source_end()? { return corrupt(r.taken + r.pos, "bytes after the end of the data") }
                r.collect(true, true)
                r.state = s_end
                r.streams += 1
                return Ok(())
            }
        } else if have >= 64 || r.src_ended {
            let known = r.left != 0xFFFFFFFFFFFFFFFF
            if known && r.left == 0 {
                // The size the header announced is reached. Either the
                // coder is at its end, or an end marker follows.
                if r.z.c.range < 16777216 {
                    if have >= 1 {
                        r.z.c.range = r.z.c.range << 8
                        r.z.c.code = r.z.c.code << 8 | u32(r.buf[r.pos])
                        r.pos += 1
                        return Ok(())
                    }
                    return Err(r.truncated())
                }
                if r.z.c.code == 0 {
                    r.tail = true
                    return Ok(())
                }
                let cur = r.cur.pop() or strbuf()
                let (left, code, ip, _) = run(&r.z.probs, &r.z.c, cur, &r.chunks, r.dropped, r.oldest(), r.dict, r.buf, r.pos, r.src_ended, 1, 1)
                r.cur.push(left)
                if code == lz_short { return Err(r.truncated()) }
                if code != lz_end { return corrupt(here, "bytes after the end of the data") }
                r.pos = ip
                r.tail = true
                return Ok(())
            }
            // Sixty-four kilobytes at a time.
            let hard: size = if !known { 1 << 62 } else if r.left > 1 << 62 { 1 << 62 } else { size(r.left) }
            let cur = r.cur.pop() or strbuf()
            let (left, code, ip, made) = run(&r.z.probs, &r.z.c, cur, &r.chunks, r.dropped, r.oldest(), r.dict, r.buf, r.pos, r.src_ended, 65536, hard)
            r.cur.push(left)
            if code == lz_short { return Err(r.truncated()) }
            if code != lz_more && code != lz_end { return corrupt(here, lz_message(code)) }
            if known { r.left -= u64(made) }
            r.pos = ip
            if code == lz_end {
                if known && r.left != 0 { return corrupt(here, "an end marker before the size the header announces") }
                r.tail = true
                return Ok(())
            }
            r.collect(false, false)
            return Ok(())
        }
    }
    // More input is needed. What is already decoded goes out first:
    // the source may not have more for a long time.
    if r.given < r.total() {
        r.collect(true, false)
        return Ok(())
    }
    if !r.more()? {
        if r.state == s_padding { return Ok(()) }
        if r.state == s_alone_body && !r.first { return Ok(()) }
        return Err(r.truncated())
    }
    return Ok(())
}

// at_source_end reads on to see that nothing follows.
fn (r: inout Reader[R]) at_source_end() -> Result[bool, Error] {
    if r.src_ended { return Ok(true) }
    return Ok(!r.more()?)
}

/// Up to max decompressed bytes, and an empty string at the end of
/// the input, with the reason when the file is bad. The last bytes of
/// a block may be returned before its check has been read, so the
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
        if r.state == s_end {
            if r.streams == 0 { return Err(r.truncated()) }
            return Ok("")
        }
        r.step()?
    }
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

fn drain(r: inout Reader[Whole], max: size) -> Result[string, Error] {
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

/// Decompresses an .xz file: every stream in it, every check
/// verified. The output is limited to default_max_output bytes and
/// the dictionary to default_dict_max.
pub fn decompress(data: string) -> Result[string, Error] {
    return decompress_with(data, default_max_output, default_dict_max)
}

/// decompress with a limit of max bytes of output in all.
pub fn decompress_max(data: string, max: size) -> Result[string, Error] {
    return decompress_with(data, max, default_dict_max)
}

/// decompress with both limits: at most max bytes of output, and a
/// file refused when it asks for a dictionary over dict_max.
pub fn decompress_with(data: string, max: size, dict_max: size) -> Result[string, Error] {
    var r = reader_with(Whole{ data: data.copy(), pos: 0 }, dict_max)
    return drain(&r, max)
}

/// Decompresses an .lzma file. The output is limited to
/// default_max_output bytes and the dictionary to default_dict_max.
pub fn decompress_lzma(data: string) -> Result[string, Error] {
    return decompress_lzma_with(data, default_max_output, default_dict_max)
}

/// decompress_lzma with both limits.
pub fn decompress_lzma_with(data: string, max: size, dict_max: size) -> Result[string, Error] {
    var r = lzma_reader_with(Whole{ data: data.copy(), pos: 0 }, dict_max)
    return drain(&r, max)
}
