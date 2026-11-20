// Decompression of bzip2 files: whole strings, and a Reader over an
// io.Reader that decodes a block at a time. There is no compression
// here.
//
//   let data = bzip2.decompress(packed)?
//   var r = bzip2.reader(file)
//   let text = io.read_all(&r)?
//
// Every block size is read, 100 KB to 900 KB, and files of several
// streams one after another, as `cat a.bz2 b.bz2` and pbzip2 make,
// read as their contents joined. The CRC of every block and of every
// stream is verified. Blocks marked as randomised, which bzip2 has
// not written since version 0.9.5, are an Unsupported error. Anything
// after the last stream that is not another stream is an error, where
// the bzip2 command warns and goes on; a Reader does the same when
// asked to with ignore_trailing.
//
// Nothing here trusts its input: a malformed file is an Error value
// that names the byte at fault. A block is decoded whole before any of
// it is given out, so a Reader holds four bytes for each byte of the
// block, 3.6 MB at the largest block size, the compressed block
// itself, which is under 4 MB whatever the file claims, and the
// 64 KiB it gives out at a time. A block of 900 KB can expand to 46 MB
// of one repeated byte: that is given out a piece at a time and never
// held. decompress stops at default_max_output, 1 GiB, or at the cap
// it is given, and holds its output twice while it joins the pieces.
import "io"
import "strings"

/// The most output decompress produces before giving up with
/// TooLarge: 1 GiB.
pub let default_max_output: size = 1073741824

/// Why a file could not be decoded.
pub enum Error {
    /// The file breaks the format at about byte `at` of the input.
    Corrupt(at: size, why: string)
    /// The input ends inside a stream: at is how many bytes of it there
    /// were, stream the stream it ends in, from 1, and blocks how many
    /// blocks of that stream were whole.
    Truncated(at: size, stream: size, blocks: size)
    /// The output would pass the limit.
    TooLarge(limit: size)
    /// A CRC does not match: of a "block" or of the "stream".
    Checksum(of: string)
    /// The file uses what this package does not read: randomised
    /// blocks.
    Unsupported(why: string)
    /// The source failed.
    Io(io.Error)
}

/// The error as one line starting with "bzip2: ".
pub fn (e: Error) message() -> string {
    return match e {
        Corrupt(at, why)              => f"bzip2: {why} (at byte {at})"
        Truncated(at, stream, blocks) => f"bzip2: the file ends early, at byte {at}, in stream {stream} after {blocks} whole block(s)"
        TooLarge(limit)               => f"bzip2: the output passes the limit of {limit} bytes"
        Checksum(of)                  => f"bzip2: the CRC of the {of} does not match"
        Unsupported(why)              => f"bzip2: {why}"
        Io(inner)                     => f"bzip2: {inner.message()}"
    }
}

fn corrupt[T](at: size, why: string) -> Result[T, Error] {
    return Err(Error.Corrupt(at: at, why: why.copy()))
}

// The CRC of bzip2: the polynomial of CRC-32 taken from the top bit
// down.
fn crc_table() -> [256]u32 {
    var t = [256]u32{}
    for i in 0..size(256) {
        var c = u32(i) << 24
        for _ in 0..8 { c = if c & 0x80000000 != 0 { (c << 1) ^ 0x04C11DB7 } else { c << 1 } }
        t[i] = c
    }
    return t
}

let crc_of: [256]u32 = crc_table()

// Bits read from a string, highest bit of each byte first.
struct Bits {
    data: string
    /// The next byte to load, the bits loaded and not yet taken, and
    /// how many of them there are.
    at: size
    acc: u64
    have: u64
    /// Set when a take ran past the end of data; what it returned
    /// then means nothing.
    short: bool
}

// take removes n bits, at most 32.
fn (b: inout Bits) take(n: u64) -> u64 {
    if n == 0 { return 0 }
    while b.have <= 55 && b.at < b.data.len() {
        b.acc = b.acc << 8 | u64(b.data[b.at])
        b.at += 1
        b.have += 8
    }
    if b.have < n {
        b.short = true
        return 0
    }
    b.have -= n
    return (b.acc >> b.have) & ((u64(1) << n) - 1)
}

// What parse reports.
let p_block: int = 0
let p_more: int = 1
let p_end: int = 2
let p_magic: int = 3
let p_random: int = 4
let p_map: int = 5
let p_groups: int = 6
let p_selector: int = 7
let p_length: int = 8
let p_symbol: int = 9
let p_large: int = 10
let p_origin: int = 11

fn parse_message(code: int) -> string {
    return match code {
        3  => "neither a block nor the end of the stream"
        5  => "a block that uses no byte values"
        6  => "a bad count of Huffman tables or selectors"
        7  => "a selector for a table that is not there"
        8  => "a code length outside 1 to 20"
        9  => "bits that are no code"
        10 => "a block larger than the stream allows"
        _  => "a block whose start pointer lies outside it"
    }
}

// parse reads what starts at bit `bit0` of buf: a block, whose
// symbols it leaves in tt[..count] with the counts sorted for the
// inverse transform, or the end of the stream. It returns one of the
// codes above, the bit after what it read, the number of bytes in the
// block, its start pointer and its CRC (for p_end, the stream's CRC).
// p_more means buf ended first and nothing was decided.
fn parse(buf: string, bit0: size, tt: inout List[u32], most: size) -> (int, size, size, size, u32) {
    var b = Bits{ data: buf.copy(), at: bit0 / 8, acc: 0, have: 0, short: false }
    discard b.take(u64(bit0 % 8))
    let magic = b.take(24) << 24 | b.take(24)
    let crc = u32(b.take(32))
    if b.short { return (p_more, 0, 0, 0, 0) }
    if magic == 0x177245385090 { return (p_end, b.at * 8 - size(b.have), 0, 0, crc) }
    if magic != 0x314159265359 { return (p_magic, 0, 0, 0, 0) }
    if b.take(1) != 0 { return (p_random, 0, 0, 0, 0) }
    let orig = size(b.take(24))
    // Which byte values the block uses: sixteen bits for the rows that
    // have any, then sixteen for each such row.
    let rows = b.take(16)
    var unseq = [256]u8{}
    var in_use: size = 0
    for i in 0..u64(16) {
        if rows & (u64(1) << (15 - i)) == 0 { continue }
        let row = b.take(16)
        for j in 0..u64(16) {
            if row & (u64(1) << (15 - j)) != 0 {
                unseq[in_use] = u8(i * 16 + j)
                in_use += 1
            }
        }
    }
    if b.short { return (p_more, 0, 0, 0, 0) }
    if in_use == 0 { return (p_map, 0, 0, 0, 0) }
    let alpha = in_use + 2
    let groups = size(b.take(3))
    let nsel = size(b.take(15))
    if b.short { return (p_more, 0, 0, 0, 0) }
    if groups < 2 || groups > 6 || nsel < 1 { return (p_groups, 0, 0, 0, 0) }
    // The table each run of fifty symbols uses, as moves to the front
    // of a list. More than a block can use are read and dropped.
    var selectors = List[u8]()
    var order = [6]u8{}
    for i in 0..size(6) { order[i] = u8(i) }
    for i in 0..nsel {
        var j: size = 0
        while b.take(1) == 1 {
            j += 1
            if j >= groups { return (if b.short { p_more } else { p_selector }, 0, 0, 0, 0) }
        }
        if b.short { return (p_more, 0, 0, 0, 0) }
        let chosen = order[j]
        while j > 0 {
            order[j] = order[j - 1]
            j -= 1
        }
        order[0] = chosen
        if i < 18002 { selectors.push(chosen) }
    }
    // The code lengths of each table, each as a change from the one
    // before; then the tables that turn bits into symbols: for codes of
    // up to ten bits a direct lookup, for longer ones the first code
    // of each length.
    var fast = List[u32]()
    var limit = List[int]()
    var base = List[int]()
    var perm = List[u16]()
    var shortest = [6]size{}
    for t in 0..groups {
        var lens = [258]u8{}
        var curr = b.take(5)
        for i in 0..alpha {
            loop {
                if b.short { return (p_more, 0, 0, 0, 0) }
                if curr < 1 || curr > 20 { return (p_length, 0, 0, 0, 0) }
                if b.take(1) == 0 { break }
                if b.take(1) == 0 { curr += 1 } else { curr -= 1 }
            }
            lens[i] = u8(curr)
        }
        var lo: size = 20
        var hi: size = 1
        for i in 0..alpha {
            if size(lens[i]) < lo { lo = size(lens[i]) }
            if size(lens[i]) > hi { hi = size(lens[i]) }
        }
        shortest[t] = lo
        var count = [22]int{}
        for i in 0..alpha { count[size(lens[i]) + 1] += 1 }
        for l in 1..size(22) { count[l] += count[l - 1] }
        for _ in 0..size(1024) { fast.push(0) }
        var vec = 0
        var code: size = 0
        for l in 0..size(21) {
            if l < lo || l > hi {
                limit.push(-1)
                base.push(0)
                continue
            }
            // count[l] codes are shorter than l bits.
            for s in 0..alpha {
                if size(lens[s]) != l { continue }
                perm.push(u16(s))
                if l <= 10 && code < size(1) << l {
                    let first = code << (10 - l)
                    for k in 0..size(1) << (10 - l) { fast[t * 1024 + first + k] = u32(l) << 16 | u32(s) }
                }
                code += 1
            }
            code = code << 1
            vec += count[l + 1] - count[l]
            limit.push(vec - 1)
            base.push((if l == lo { 0 } else { (limit[t * 21 + l - 1] + 1) * 2 }) - count[l])
            vec = vec * 2
        }
        // Each table's symbols take 258 places, used or not.
        while perm.len() < (t + 1) * 258 { perm.push(0) }
    }
    if b.short { return (p_more, 0, 0, 0, 0) }
    // The symbols: runs of the byte at the front of a list, coded in
    // two digits, and positions in the list, which move to its front.
    var mtf = [256]u8{}
    for i in 0..size(256) { mtf[i] = u8(i) }
    var freq = [256]size{}
    let end_sym = in_use + 1
    var count: size = 0
    var group: size = 0
    var left: size = 0
    var table: size = 0
    var run: size = 0
    var weight: size = 1
    let data = b.data.copy()
    let n = data.len()
    var at = b.at
    var acc = b.acc
    var have = b.have
    loop {
        if left == 0 {
            if group >= selectors.len() { return (p_selector, 0, 0, 0, 0) }
            table = size(selectors[group])
            group += 1
            left = 50
        }
        left -= 1
        while have <= 55 && at < n {
            acc = acc << 8 | u64(data[at])
            at += 1
            have += 8
        }
        // A code is twenty bits at most, and more than that follows
        // the last symbol of any block.
        if have < 20 { return (p_more, 0, 0, 0, 0) }
        let w = size((acc >> (have - 20)) & 0xFFFFF)
        var sym: size = 0
        let e = fast[table * 1024 + (w >> 10)]
        if e != 0 {
            have -= u64(e >> 16)
            sym = size(e & 0xFFFF)
        } else {
            var zn = shortest[table]
            loop {
                if zn > 20 { return (p_symbol, 0, 0, 0, 0) }
                let zvec = int(w >> (20 - zn))
                if zvec <= limit[table * 21 + zn] {
                    let k = zvec - base[table * 21 + zn]
                    if k < 0 || k >= 258 { return (p_symbol, 0, 0, 0, 0) }
                    sym = size(perm[table * 258 + size(k)])
                    break
                }
                zn += 1
            }
            have -= u64(zn)
        }
        if sym < 2 {
            // One digit of a run length: 1 or 2 times the weight.
            if weight > 2097152 { return (p_large, 0, 0, 0, 0) }
            run += weight << sym
            weight = weight << 1
            continue
        }
        if run > 0 {
            if run > most - count { return (p_large, 0, 0, 0, 0) }
            let v = unseq[size(mtf[0])]
            freq[size(v)] += run
            // tt grows to the largest block met, and no further.
            for _ in 0..run {
                if count < tt.len() { tt[count] = u32(v) } else { tt.push(u32(v)) }
                count += 1
            }
            run = 0
            weight = 1
        }
        if sym == end_sym { break }
        if count >= most { return (p_large, 0, 0, 0, 0) }
        var k = sym - 1
        let front = mtf[k]
        while k > 0 {
            mtf[k] = mtf[k - 1]
            k -= 1
        }
        mtf[0] = front
        let v = unseq[size(front)]
        freq[size(v)] += 1
        if count < tt.len() { tt[count] = u32(v) } else { tt.push(u32(v)) }
        count += 1
    }
    if orig >= count { return (p_origin, 0, 0, 0, 0) }
    // Each entry gets, above its byte, the place of the entry that
    // follows it in the text: the inverse of the transform, to be
    // walked from the start pointer.
    var sum: size = 0
    for i in 0..size(256) {
        let c = freq[i]
        freq[i] = sum
        sum += c
    }
    for i in 0..count {
        let v = size(tt[i] & 0xFF)
        tt[freq[v]] |= u32(i) << 8
        freq[v] += 1
    }
    return (p_block, at * 8 - size(have), count, orig, crc)
}

// unwind walks `left` more bytes of the block in tt from `pos`, undoes
// the run-length coding that bzip2 applies first of all, and appends
// the result to out, stopping once out holds `limit` bytes or more.
// It returns the position, the bytes left, the last byte and how many
// times it has come in a row, and the CRC.
fn unwind(out: inout strbuf, tt: List[u32], pos0: size, left0: size, last0: size, same0: size, crc0: u32, limit: size) -> (size, size, size, size, u32) {
    var pos = pos0
    var left = left0
    var last = last0
    var same = same0
    var crc = crc0
    while left > 0 && out.len() < limit {
        let e = tt[pos]
        pos = size(e >> 8)
        let v = size(e & 0xFF)
        left -= 1
        if same == 4 {
            // After four of a byte comes a count of how many more.
            let b = u8.truncate(last)
            for _ in 0..v {
                out.push_byte(b)
                crc = (crc << 8) ^ crc_of[size(crc >> 24) ^ last]
            }
            same = 0
            continue
        }
        if v == last {
            same += 1
        } else {
            last = v
            same = 1
        }
        out.push_byte(u8.truncate(v))
        crc = (crc << 8) ^ crc_of[size(crc >> 24) ^ v]
    }
    return (pos, left, last, same, crc)
}

let at_stream: int = 0
let at_block: int = 1
let at_bytes: int = 2
let at_end: int = 3

/// A bzip2 file read through an io.Reader and decompressed as it is
/// read. It is an io.Reader itself. Streams one after another read as
/// their contents joined.
pub struct Reader[R: io.Reader] {
    src: R
    src_ended: bool
    /// Input read and not yet decoded. `bit` is the next bit of it to
    /// read, and `taken` how many bytes of input lie before buf.
    buf: string
    bit: size
    taken: size
    /// How much input a block is given before decoding is tried
    /// again; it doubles each time the block turns out to be longer.
    want: size
    state: int
    /// The block size of the stream, in bytes.
    most: size
    /// The block being given out: its entries, where the walk
    /// through them stands, and the state of the run-length decoder.
    tt: List[u32]
    pos: size
    left: size
    last: size
    same: size
    crc: u32
    block_crc: u32
    stream_crc: u32
    /// Decoded and not yet returned: what a run carried past the
    /// bytes a read asked for.
    ready: string
    streams: size
    /// The blocks decoded of the stream being read.
    blocks: size
    lenient: bool
    why: string
}

/// Reads a bzip2 file from r.
pub fn reader[R: io.Reader](r: own R) -> Reader[R] {
    return Reader[R]{ src: r, src_ended: false, buf: "", bit: 0, taken: 0, want: 65536, state: at_stream, most: 0, tt: List[u32](), pos: 0, left: 0, last: 256, same: 0, crc: 0, block_crc: 0, stream_crc: 0, ready: "", streams: 0, blocks: 0, lenient: false, why: "" }
}

/// Makes the Reader end quietly at bytes after a stream that do not
/// start another one, as the bzip2 command does with a warning. By
/// default they are an error: a second stream whose first bytes are
/// damaged would otherwise vanish without a word.
pub fn (r: inout Reader[R]) ignore_trailing() {
    r.lenient = true
}

// more reads from the source behind what is unread; false at its end.
fn (r: inout Reader[R]) more() -> Result[bool, Error] {
    if r.src_ended { return Ok(false) }
    let piece = r.src.read(65536)?
    if piece.len() == 0 {
        r.src_ended = true
        return Ok(false)
    }
    let used = r.bit / 8
    r.taken += used
    r.buf = if used >= r.buf.len() { piece } else { r.buf[used..] + piece }
    r.bit -= used * 8
    return Ok(true)
}

// truncated is the error of an input that ends where it is: every byte
// the source gave has been read into buf by then.
fn (r: Reader[R]) truncated() -> Error {
    return Error.Truncated(at: r.taken + r.buf.len(), stream: r.streams + 1, blocks: if r.state == at_stream { 0 } else { r.blocks })
}

/// Up to max decompressed bytes, and an empty string at the end of
/// the input, with the reason when the file is bad. A block is
/// returned before the CRC of its stream has been read, so the data
/// is known to be good only once the end has been reached. A max of 0
/// reads nothing and returns "" at once (io.Reader).
pub fn (r: inout Reader[R]) read_some(max: size) -> Result[string, Error] {
    if max == 0 { return Ok("") }
    loop {
        if r.ready.len() > 0 {
            let n = if max < r.ready.len() { max } else { r.ready.len() }
            let out = r.ready[..n].copy()
            r.ready = r.ready[n..].copy()
            return Ok(out)
        }
        let have = r.buf.len() - r.bit / 8
        let here = r.taken + r.bit / 8
        if r.state == at_bytes {
            var out = strbuf()
            let (pos, left, last, same, crc) = unwind(&out, r.tt, r.pos, r.left, r.last, r.same, r.crc, if max < 65536 { max } else { 65536 })
            r.pos = pos
            r.left = left
            r.last = last
            r.same = same
            r.crc = crc
            if left == 0 {
                if ~crc != r.block_crc { return Err(Error.Checksum(of: "block")) }
                r.stream_crc = (r.stream_crc << 1 | r.stream_crc >> 31) ^ r.block_crc
                r.state = at_block
            }
            r.ready = out.into_string()
            continue
        }
        if r.state == at_end { return Ok("") }
        if r.state == at_stream {
            if have == 0 && r.src_ended {
                if r.streams == 0 { return Err(r.truncated()) }
                r.state = at_end
                continue
            }
            if have >= 4 {
                let at = r.bit / 8
                if r.buf[at] != 'B' || r.buf[at + 1] != 'Z' || r.buf[at + 2] != 'h' || r.buf[at + 3] < '1' || r.buf[at + 3] > '9' {
                    if r.lenient && r.streams > 0 {
                        r.state = at_end
                        continue
                    }
                    return corrupt(here, "not a bzip2 file")
                }
                r.most = size(r.buf[at + 3] - '0') * 100000
                r.bit += 32
                r.blocks = 0
                r.stream_crc = 0
                r.state = at_block
                continue
            }
        } else if have >= r.want || r.src_ended {
            let (code, end, count, orig, crc) = parse(r.buf, r.bit, &r.tt, r.most)
            if code == p_block {
                r.bit = end
                r.want = 65536
                r.left = count
                r.pos = size(r.tt[orig] >> 8)
                r.last = 256
                r.same = 0
                r.crc = 0xFFFFFFFF
                r.block_crc = crc
                r.blocks += 1
                r.state = at_bytes
                continue
            }
            if code == p_end {
                if crc != r.stream_crc { return Err(Error.Checksum(of: "stream")) }
                // A stream ends on a whole byte.
                r.bit = (end + 7) / 8 * 8
                r.want = 65536
                r.streams += 1
                r.state = at_stream
                continue
            }
            if code == p_random { return Err(Error.Unsupported(why: "a randomised block, which bzip2 has not written since 0.9.5")) }
            if code != p_more { return corrupt(here, parse_message(code)) }
            if r.src_ended { return Err(r.truncated()) }
            // The block is longer than what has been read. No block
            // takes four megabytes, so the doubling ends.
            r.want = r.want * 2
        }
        if !r.more()? && r.state == at_stream && r.buf.len() - r.bit / 8 > 0 {
            if r.lenient && r.streams > 0 {
                r.state = at_end
                continue
            }
            return Err(r.truncated())
        }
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

/// Decompresses a bzip2 file: every stream in it, every CRC verified.
/// The output is limited to default_max_output bytes.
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
