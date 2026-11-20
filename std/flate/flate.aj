// DEFLATE (RFC 1951): the compressed format inside gzip, zlib, zip and
// PNG. inflate and deflate work on whole strings; Inflater and
// Deflater are the same machines fed a piece at a time, which is what
// gzip's Reader and Writer are built on.
//
// A string holds arbitrary bytes, so data is a string throughout.
//
// Nothing here trusts its input: every malformed stream is an Error
// value, and an output limit keeps a small input from expanding
// without bound.
//
//   let packed = flate.deflate(data, 6)
//   let data = flate.inflate(packed)?

import "binary"
import "slices"
import "strings"

/// The most output inflate, gzip.decompress and zlib.decompress
/// produce before giving up with TooLarge: 1 GiB. The _max forms take
/// another limit.
pub let default_max_output: size = 1073741824

/// The level deflate uses for a level outside 0..9, gzip's own default.
pub let default_level: int = 6

/// Why a stream could not be decoded.
pub enum Error {
    /// The stream breaks the format.
    Corrupt(why: string)
    /// The input ends before the stream does: at is how many bytes of
    /// it there were.
    Truncated(at: size)
    /// The output would pass the limit.
    TooLarge(limit: size)
}

/// The error as one line; for Corrupt it says what is wrong with the
/// stream, for TooLarge it names the limit.
pub fn (e: Error) message() -> string {
    return match e {
        Corrupt(why)    => f"corrupt deflate stream: {why}"
        Truncated(at)   => f"the deflate stream ends early, at byte {at}"
        TooLarge(limit) => f"the output passes the limit of {limit} bytes"
    }
}

fn corrupt[T](why: own string) -> Result[T, Error] {
    return Err(Error.Corrupt(why: why))
}

// The length and distance codes: each stands for a base value plus
// some extra bits (RFC 1951 §3.2.5).
let len_base: [29]size = [
    3,  4,  5,  6,   7,   8,   9,   10,  11,  13,
    15, 17, 19, 23,  27,  31,  35,  43,  51,  59,
    67, 83, 99, 115, 131, 163, 195, 227, 258,
]
let len_extra: [29]u64 = [
    0, 0, 0, 0, 0, 0, 0, 0, 1, 1,
    1, 1, 2, 2, 2, 2, 3, 3, 3, 3,
    4, 4, 4, 4, 5, 5, 5, 5, 0,
]
let dist_base: [30]size = [
    1,    2,    3,    4,    5,    7,    9,    13,    17,    25,
    33,   49,   65,   97,   129,  193,  257,  385,   513,   769,
    1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577,
]
let dist_extra: [30]u64 = [
    0, 0, 0,  0,  1,  1,  2,  2,  3,  3,
    4, 4, 5,  5,  6,  6,  7,  7,  8,  8,
    9, 9, 10, 10, 11, 11, 12, 12, 13, 13,
]

// The order in which a dynamic block stores the lengths of the code
// length code.
let clen_order: [19]size = [16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15]

let window: size = 32768

// The low n bits of v.
fn low(v: u64, n: u64) -> u64 {
    return v & ((u64(1) << n) - 1)
}

// The low n bits of code, in reverse order: Huffman codes are sent
// from their first bit, everything else from its lowest.
fn reverse(code: u32, n: size) -> u32 {
    var r: u32 = 0
    var c = code
    for _ in 0..n {
        r = r << 1 | c & 1
        c >>= 1
    }
    return r
}

// Decoding tables. A table is indexed by the next `root` bits of the
// input. An entry is a symbol above bit 5 and the length of its code
// in the low four bits; a code longer than root has, in its place, a
// link: bit 4 set, the start of a second table above bit 5 and the
// width of that table's index in the low four bits. Zero is no code.
let lit_root: size = 9
let dist_root: size = 6
let clen_root: size = 7

// build fills tab for the n code lengths at lens[from..]. A code that
// is over-subscribed is refused, and so is an incomplete one, except
// the single one-bit code the format allows a block with one distance
// (strict refuses that too: the code length code has no such case).
fn build(tab: inout List[u32], lens: List[u8], from: size, n: size, root: size, strict: bool) -> Result[(), Error] {
    var count = [16]size{}
    for i in 0..n { count[size(lens[from + i])] += 1 }
    count[0] = 0
    var max: size = 15
    while max > 0 && count[max] == 0 { max -= 1 }
    tab.clear()
    for _ in 0..size(1) << root { tab.push(0) }
    if max == 0 { return Ok(()) }
    var left: int = 1
    var next = [16]u32{}
    var code: u32 = 0
    for l in 1..size(16) {
        left = left * 2 - int(count[l])
        if left < 0 { return corrupt("more codes than their lengths allow") }
        code = (code + u32(count[l - 1])) << 1
        next[l] = code
    }
    if left > 0 && (strict || max != 1) { return corrupt("an incomplete code") }
    let sub = if max > root { max - root } else { 0 }
    for s in 0..n {
        let l = size(lens[from + s])
        if l == 0 { continue }
        let r = size(reverse(next[l], l))
        next[l] += 1
        if l <= root {
            let entry = u32(s) << 5 | u32(l)
            var at = r
            while at < size(1) << root {
                tab[at] = entry
                at += size(1) << l
            }
            continue
        }
        let first = r & ((size(1) << root) - 1)
        if tab[first] == 0 {
            tab[first] = u32(tab.len()) << 5 | 16 | u32(sub)
            for _ in 0..size(1) << sub { tab.push(0) }
        }
        let base = size(tab[first] >> 5)
        let entry = u32(s) << 5 | u32(l - root)
        var at = r >> root
        while at < size(1) << sub {
            tab[base + at] = entry
            at += size(1) << (l - root)
        }
    }
    return Ok(())
}

/// How far a call to Inflater.run got.
pub enum Progress {
    /// The stream is complete.
    Done
    /// Everything fed has been used; feed more.
    NeedInput
    /// The output reached the limit given; there is more to decode.
    Full
}

let st_header: int = 0
let st_stored: int = 1
let st_codes: int = 2
let st_done: int = 3

/// A decoder fed its input a piece at a time. The output is appended
/// to a strbuf the caller holds, whose last 32 KiB the decoder reads
/// back as the window.
pub struct Inflater {
    inp: string
    pos: size
    /// Bits taken from the input and not yet used, lowest first.
    bits: u64
    nbits: u64
    ended: bool
    state: int
    last: bool
    /// Bytes left of the stored block being copied.
    stored: size
    lit: List[u32]
    dist: List[u32]
    fed: size
    produced: size
}

/// A decoder at the start of a stream.
pub fn inflater() -> Inflater {
    return Inflater{ inp: "", pos: 0, bits: 0, nbits: 0, ended: false, state: st_header, last: false, stored: 0, lit: List[u32](), dist: List[u32](), fed: 0, produced: 0 }
}

/// Adds input behind what has not been used yet.
pub fn (z: inout Inflater) feed(data: string) {
    z.fed += data.len()
    if z.pos >= z.inp.len() {
        z.inp = data.copy()
    } else {
        z.inp = z.inp[z.pos..] + data
    }
    z.pos = 0
}

/// Says that no more input will come, so a stream that wants more is
/// Truncated.
pub fn (z: inout Inflater) end_input() {
    z.ended = true
}

/// Whether the end of the stream has been decoded.
pub fn (z: Inflater) done() -> bool {
    return z.state == st_done
}

/// The bytes fed and used so far. Once the stream is done this is its
/// length: it ends on a byte boundary and what follows is not touched.
pub fn (z: Inflater) consumed() -> size {
    return z.fed - (z.inp.len() - z.pos) - size(z.nbits / 8)
}

/// What was fed beyond the end of the stream, once it is done.
pub fn (z: Inflater) unread() -> string {
    return z.inp[z.pos..].copy()
}

/// Decodes into out until the stream ends, the input runs out, or out
/// holds limit bytes or a few more. out must keep the last 32 KiB this
/// decoder has produced, at its end; what lies before them may be
/// anything, or dropped between calls.
pub fn (z: inout Inflater) run(out: inout strbuf, limit: size) -> Result[Progress, Error] {
    loop {
        if z.state == st_done { return Ok(Progress.Done) }
        if out.len() >= limit { return Ok(Progress.Full) }
        var more = false
        if z.state == st_header {
            more = z.header()?
        } else if z.state == st_stored {
            more = z.copy_stored(&out, limit)
        } else {
            more = z.codes(&out, limit)?
        }
        if !more {
            if z.ended { return Err(Error.Truncated(at: z.fed)) }
            return Ok(Progress.NeedInput)
        }
    }
}

// fill tops the bit buffer up from the input.
fn (z: inout Inflater) fill() {
    while z.nbits <= 56 && z.pos < z.inp.len() {
        z.bits |= u64(z.inp[z.pos]) << z.nbits
        z.pos += 1
        z.nbits += 8
    }
}

// take removes n bits, at most 32, or returns None when the input
// fed so far does not hold them.
fn (z: inout Inflater) take(n: u64) -> Option[u64] {
    if z.nbits < n {
        z.fill()
        if z.nbits < n { return None }
    }
    let v = low(z.bits, n)
    z.bits >>= n
    z.nbits -= n
    return Some(v)
}

// end_block moves on after a block. After the last one the stream is
// over at the next byte boundary, and the whole bytes waiting in the
// bit buffer go back to the input.
fn (z: inout Inflater) end_block() {
    if !z.last {
        z.state = st_header
        return
    }
    z.state = st_done
    z.pos -= size(z.nbits / 8)
    z.bits = 0
    z.nbits = 0
}

// header reads a block header, tables included. When the input is
// short it leaves the decoder where it was and returns false, so the
// header is read again from its first bit once more has been fed.
fn (z: inout Inflater) header() -> Result[bool, Error] {
    let pos = z.pos
    let bits = z.bits
    let nbits = z.nbits
    let whole = z.read_header()?
    if !whole {
        // fill only ever moves forward within the same input.
        z.pos = pos
        z.bits = bits
        z.nbits = nbits
    }
    return Ok(whole)
}

fn (z: inout Inflater) read_header() -> Result[bool, Error] {
    let h = z.take(3) or return Ok(false)
    z.last = h & 1 == 1
    let kind = h >> 1
    if kind == 0 {
        // A stored block starts at the next byte boundary with its
        // length and the complement of its length.
        discard z.take(z.nbits % 8)
        let v = z.take(32) or return Ok(false)
        if (v & 0xFFFF) ^ 0xFFFF != v >> 16 { return corrupt("a stored block's length does not match its complement") }
        z.stored = size(v & 0xFFFF)
        z.pos -= size(z.nbits / 8)
        z.bits = 0
        z.nbits = 0
        z.state = st_stored
        if z.stored == 0 { z.end_block() }
        return Ok(true)
    }
    if kind == 1 {
        var lens = List[u8]()
        for s in 0..size(288) {
            let l: u8 = if s < 144 { 8 } else if s < 256 { 9 } else if s < 280 { 7 } else { 8 }
            lens.push(l)
        }
        for _ in 0..32 { lens.push(5) }
        build(&z.lit, lens, 0, 288, lit_root, false)?
        build(&z.dist, lens, 288, 32, dist_root, false)?
        z.state = st_codes
        return Ok(true)
    }
    if kind == 3 { return corrupt("a block of the reserved type") }
    let nlit = size(z.take(5) or return Ok(false)) + 257
    let ndist = size(z.take(5) or return Ok(false)) + 1
    let nclen = size(z.take(4) or return Ok(false)) + 4
    if nlit > 286 || ndist > 30 { return corrupt("too many length or distance codes") }
    var clens = List[u8]()
    for _ in 0..19 { clens.push(0) }
    for i in 0..nclen { clens[clen_order[i]] = u8(z.take(3) or return Ok(false)) }
    var ctab = List[u32]()
    build(&ctab, clens, 0, 19, clen_root, true)?
    var lens = List[u8]()
    while lens.len() < nlit + ndist {
        if z.nbits < 7 { z.fill() }
        let e = ctab[size(z.bits & 127)]
        let l = u64(e & 15)
        if l > z.nbits { return Ok(false) }
        if e == 0 {
            // Fewer than seven bits may be a longer code cut short.
            if z.nbits < 7 { return Ok(false) }
            return corrupt("an unused code length code")
        }
        z.bits >>= l
        z.nbits -= l
        let sym = size(e >> 5)
        if sym < 16 {
            lens.push(u8(sym))
            continue
        }
        var value: u8 = 0
        var times: size = 0
        if sym == 16 {
            if lens.len() == 0 { return corrupt("a repeat with no length before it") }
            value = lens[lens.len() - 1]
            times = 3 + size(z.take(2) or return Ok(false))
        } else if sym == 17 {
            times = 3 + size(z.take(3) or return Ok(false))
        } else {
            times = 11 + size(z.take(7) or return Ok(false))
        }
        if lens.len() + times > nlit + ndist { return corrupt("a repeat passes the last code length") }
        for _ in 0..times { lens.push(value) }
    }
    if lens[256] == 0 { return corrupt("no end-of-block code") }
    build(&z.lit, lens, 0, nlit, lit_root, false)?
    build(&z.dist, lens, nlit, ndist, dist_root, false)?
    z.state = st_codes
    return Ok(true)
}

// copy_stored copies what it can of a stored block; false when there
// is no input to copy.
fn (z: inout Inflater) copy_stored(out: inout strbuf, limit: size) -> bool {
    var n = z.stored
    if n > z.inp.len() - z.pos { n = z.inp.len() - z.pos }
    if n > limit - out.len() { n = limit - out.len() }
    if n == 0 { return false }
    out.push(z.inp[z.pos..z.pos + n])
    z.pos += n
    z.stored -= n
    z.produced += n
    if z.stored == 0 { z.end_block() }
    return true
}

// codes decodes literals and matches until the block ends, out is
// full, or the input is short (false). The bit buffer is topped up
// before each symbol and a whole symbol with its match is at most 48
// bits, so only the end of the input can leave a symbol incomplete;
// the decoder then stays at that symbol's first bit.
fn (z: inout Inflater) codes(out: inout strbuf, limit: size) -> Result[bool, Error] {
    let inp = z.inp.copy()
    let n = inp.len()
    var pos = z.pos
    var bits = z.bits
    var nbits = z.nbits
    let start = out.len()
    // The oldest byte a match may reach: this stream's first.
    let floor = if z.produced < start { start - z.produced } else { 0 }
    var short = false
    var ended = false
    var why = ""
    loop {
        if out.len() >= limit { break }
        if nbits <= 56 {
            if n - pos >= 8 {
                // Eight bytes in one load, of which as many whole
                // ones as fit are counted: the rest lie above nbits
                // and are loaded again, to the same places, next time.
                bits |= binary.u64_le(inp, pos) << nbits
                let k = (63 - nbits) >> 3
                pos += size(k)
                nbits += k << 3
            } else {
                while nbits <= 56 && pos < n {
                    bits |= u64(inp[pos]) << nbits
                    pos += 1
                    nbits += 8
                }
            }
        }
        var b = bits
        var nb = nbits
        var e = z.lit[size(b & 511)]
        if e & 16 != 0 {
            if nb < 9 {
                short = true
                break
            }
            b >>= 9
            nb -= 9
            e = z.lit[size(e >> 5) + size(low(b, u64(e & 15)))]
        }
        var l = u64(e & 15)
        if l > nb || (e == 0 && nbits < 15) {
            short = true
            break
        }
        if e == 0 {
            why = "an unused literal or length code"
            break
        }
        b >>= l
        nb -= l
        let sym = size(e >> 5)
        if sym < 256 {
            out.push_byte(u8(sym))
            bits = b
            nbits = nb
            continue
        }
        if sym == 256 {
            bits = b
            nbits = nb
            ended = true
            break
        }
        if sym > 285 {
            why = "a length code past the last one"
            break
        }
        l = len_extra[sym - 257]
        if l > nb {
            short = true
            break
        }
        let length = len_base[sym - 257] + size(low(b, l))
        b >>= l
        nb -= l
        let before = nb
        e = z.dist[size(b & 63)]
        if e & 16 != 0 {
            if nb < 6 {
                short = true
                break
            }
            b >>= 6
            nb -= 6
            e = z.dist[size(e >> 5) + size(low(b, u64(e & 15)))]
        }
        l = u64(e & 15)
        if l > nb || (e == 0 && before < 15) {
            short = true
            break
        }
        if e == 0 {
            why = "an unused distance code"
            break
        }
        b >>= l
        nb -= l
        let dsym = size(e >> 5)
        if dsym > 29 {
            why = "a distance code past the last one"
            break
        }
        l = dist_extra[dsym]
        if l > nb {
            short = true
            break
        }
        let distance = dist_base[dsym] + size(low(b, l))
        b >>= l
        nb -= l
        if distance > out.len() - floor {
            why = "a match reaches before the start of the data"
            break
        }
        // A match that reaches into what it writes repeats it.
        out.copy_within(out.len() - distance, length)
        bits = b
        nbits = nb
    }
    z.pos = pos
    // Without what was loaded ahead of the bits counted.
    z.bits = if nbits < 64 { low(bits, nbits) } else { bits }
    z.nbits = nbits
    z.produced += out.len() - start
    if why.len() > 0 { return corrupt(why) }
    if ended { z.end_block() }
    return Ok(!short)
}

/// Decodes one DEFLATE stream, which must be all of data. The output
/// is limited to default_max_output bytes.
pub fn inflate(data: string) -> Result[string, Error] {
    return inflate_max(data, default_max_output)
}

/// inflate with a limit of max bytes of output, past which the result
/// is TooLarge.
pub fn inflate_max(data: string, max: size) -> Result[string, Error] {
    var out = strbuf()
    let used = inflate_into(&out, data, max)?
    if used != data.len() { return corrupt("data follows the end of the stream") }
    return Ok(out.into_string())
}

/// Decodes the DEFLATE stream at the start of data, appending at most
/// max bytes to out, and returns how many bytes of data the stream
/// took: what a container format needs to find its trailer.
pub fn inflate_into(out: inout strbuf, data: string, max: size) -> Result[size, Error] {
    var z = inflater()
    z.feed(data)
    z.end_input()
    // One byte more than max is how an output of exactly max bytes
    // is told from one that passes it.
    let limit = size.saturating_add(size.saturating_add(out.len(), max), 1)
    return match z.run(&out, limit)? {
        Done => Ok(z.consumed())
        _    => Err(Error.TooLarge(limit: max))
    }
}

// The compressor's view of the same codes: the code of each match
// length, and of each distance, the far ones by their high bits.
fn make_len_sym() -> [259]u8 {
    var t = [259]u8{}
    for s in 0..size(29) {
        for x in 0..size(1) << size(len_extra[s]) {
            if len_base[s] + x <= 258 { t[len_base[s] + x] = u8(s) }
        }
    }
    t[258] = 28
    return t
}

fn make_dist_sym() -> [512]u8 {
    var t = [512]u8{}
    for s in 0..size(30) {
        for x in 0..size(1) << size(dist_extra[s]) {
            let v = dist_base[s] + x - 1
            if v < 256 {
                t[v] = u8(s)
            } else {
                t[256 + (v >> 7)] = u8(s)
            }
        }
    }
    return t
}

let len_sym: [259]u8 = make_len_sym()
let dist_sym: [512]u8 = make_dist_sym()

fn dist_code(distance: size) -> size {
    let v = distance - 1
    if v < 256 { return size(dist_sym[v]) }
    return size(dist_sym[256 + (v >> 7)])
}

// A symbol and its count, for sorting.
struct Leaf {
    weight: size
    sym: size
}

// huff_lengths gives each symbol with a count a code length of at
// most limit bits, the lengths of a Huffman code where that fits. A
// code always has two symbols, used or not, so that it is complete:
// some decoders refuse a code of one.
fn huff_lengths(freq: List[u32], limit: size) -> List[u8] {
    var lens = List[u8]()
    for _ in 0..freq.len() { lens.push(0) }
    var leaves = List[Leaf]()
    for s in 0..freq.len() {
        if freq[s] > 0 { leaves.push(Leaf{ weight: size(freq[s]), sym: s }) }
    }
    let m = leaves.len()
    if m < 2 {
        let only = if m == 1 { leaves[0].sym } else { 0 }
        lens[only] = 1
        lens[if only == 0 { 1 } else { 0 }] = 1
        return lens
    }
    leaves.sort(fn(a, b) => a.weight < b.weight || (a.weight == b.weight && a.sym < b.sym))
    // Moffat and Katajainen's in-place construction: a holds weights,
    // then parent indices, then depths, for the leaves in order of
    // weight.
    var a = List[size]()
    for leaf in leaves { a.push(leaf.weight) }
    a[0] += a[1]
    var root: size = 0
    var leaf: size = 2
    for next in 1..m - 1 {
        if leaf >= m || a[root] < a[leaf] {
            a[next] = a[root]
            a[root] = next
            root += 1
        } else {
            a[next] = a[leaf]
            leaf += 1
        }
        if leaf >= m || (root < next && a[root] < a[leaf]) {
            a[next] += a[root]
            a[root] = next
            root += 1
        } else {
            a[next] += a[leaf]
            leaf += 1
        }
    }
    a[m - 2] = 0
    var k = int(m) - 3
    while k >= 0 {
        a[size(k)] = a[a[size(k)]] + 1
        k -= 1
    }
    var free: size = 1
    var used: size = 0
    var depth: size = 0
    var inner = int(m) - 2
    var slot = int(m) - 1
    while free > 0 {
        while inner >= 0 && a[size(inner)] == depth {
            used += 1
            inner -= 1
        }
        while free > used {
            a[size(slot)] = depth
            slot -= 1
            free -= 1
        }
        free = 2 * used
        depth += 1
        used = 0
    }
    // Lengths past the limit come down to it, and the code is made to
    // fit again by lengthening the longest codes that are short of it.
    var count = List[size]()
    for _ in 0..=limit { count.push(0) }
    for d in a { count[if d > limit { limit } else { d }] += 1 }
    var total: size = 0
    for l in 1..=limit { total += count[l] << (limit - l) }
    while total > size(1) << limit {
        count[limit] -= 1
        var l = limit - 1
        while l > 0 {
            if count[l] > 0 {
                count[l] -= 1
                count[l + 1] += 2
                break
            }
            l -= 1
        }
        total -= 1
    }
    // The shortest lengths go to the heaviest leaves, which are last.
    var j = m
    for l in 1..=limit {
        for _ in 0..count[l] {
            j -= 1
            lens[leaves[j].sym] = u8(l)
        }
    }
    return lens
}

// codes_of turns lengths into the canonical code, each entry the code
// with its bits reversed, ready to send, and its length above bit 16.
fn codes_of(lens: List[u8]) -> List[u32] {
    var count = [16]u32{}
    for l in lens { count[size(l)] += 1 }
    count[0] = 0
    var next = [16]u32{}
    var code: u32 = 0
    for l in 1..size(16) {
        code = (code + count[l - 1]) << 1
        next[l] = code
    }
    var out = List[u32]()
    for l in lens {
        let n = size(l)
        if n == 0 {
            out.push(0)
            continue
        }
        out.push(reverse(next[n], n) | u32(n) << 16)
        next[n] += 1
    }
    return out
}

fn fixed_lengths() -> List[u8] {
    var lens = List[u8]()
    for s in 0..size(288) {
        let l: u8 = if s < 144 { 8 } else if s < 256 { 9 } else if s < 280 { 7 } else { 8 }
        lens.push(l)
    }
    return lens
}

// How many tokens make a block: enough for a code to pay for its
// description, few enough for the code to follow the data.
let block_tokens: size = 16384

// The most input compressed in one piece, which keeps positions in 32
// bits.
let piece_max: size = 1073741824

/// A compressor fed its input a piece at a time. The output is
/// appended to a strbuf the caller holds.
pub struct Deflater {
    level: int
    /// Matching effort: stop shortening the search at a match of
    /// `good`, look one byte ahead below `lazy`, stop at `nice`, try
    /// `chain` candidates.
    good: size
    lazy: size
    nice: size
    chain: size
    /// Bits not yet written out, lowest first.
    acc: u64
    nacc: u64
    /// The last 32 KiB of what came before, for matches to reach.
    hist: string
    /// head: per hash of three bytes, the last position with it plus
    /// one plus base; prev: per position in the window, the one
    /// before it with the same hash, stored the same way. An entry
    /// that is not above base is empty.
    head: List[u32]
    prev: List[u32]
    /// The open block: a literal is its byte, a match its length
    /// above bit 16 and its distance below.
    tokens: List[u32]
    done: bool
    /// What is added to a position before it is stored in head and
    /// prev: more than every position of the pieces compressed
    /// before, so that their entries read as empty and the tables
    /// need no clearing between pieces or between streams.
    base: u32
}

/// A compressor at the start of a stream. Level 0 stores, 1 is the
/// fastest, 9 the smallest; any other level is default_level.
pub fn deflater(level: int) -> Deflater {
    let lv = if level < 0 || level > 9 { default_level } else { level }
    var d = Deflater{ level: lv, good: 8, lazy: 16, nice: 128, chain: 128, acc: 0, nacc: 0, hist: "", head: List[u32](), prev: List[u32](), tokens: List[u32](), done: false, base: 0 }
    // zlib's table, so a level means what it means to gzip.
    match lv {
        1 => d.tune(4, 0, 8, 4)
        2 => d.tune(4, 0, 16, 8)
        3 => d.tune(4, 0, 32, 32)
        4 => d.tune(4, 4, 16, 16)
        5 => d.tune(8, 16, 32, 32)
        7 => d.tune(8, 32, 128, 256)
        8 => d.tune(32, 128, 258, 1024)
        9 => d.tune(32, 258, 258, 4096)
        _ => { }
    }
    return d
}

/// Starts a new stream at the same level: what was added before is
/// forgotten, and the tables the compressor has built are kept, so
/// that compressing many small inputs with one Deflater costs no
/// allocation for each. The Deflater may be reset at any point,
/// finished or not.
pub fn (d: inout Deflater) reset() {
    d.acc = 0
    d.nacc = 0
    d.hist = ""
    d.tokens.clear()
    d.done = false
}

/// The level the Deflater compresses at, 0 to 9.
pub fn (d: Deflater) level() -> int {
    return d.level
}

fn (d: inout Deflater) tune(good: size, lazy: size, nice: size, chain: size) {
    d.good = good
    d.lazy = lazy
    d.nice = nice
    d.chain = chain
}

// put appends the low n bits of v, n at most 32.
fn (d: inout Deflater) put(out: inout strbuf, v: u64, n: u64) {
    d.acc |= v << d.nacc
    d.nacc += n
    if d.nacc >= 32 {
        out.push_byte(u8.truncate(d.acc))
        out.push_byte(u8.truncate(d.acc >> 8))
        out.push_byte(u8.truncate(d.acc >> 16))
        out.push_byte(u8.truncate(d.acc >> 24))
        d.acc >>= 32
        d.nacc -= 32
    }
}

// flush writes the whole bytes waiting; with pad, the last bits too,
// filled out with zeros.
fn (d: inout Deflater) flush(out: inout strbuf, pad: bool) {
    if pad && d.nacc % 8 != 0 { d.nacc += 8 - d.nacc % 8 }
    while d.nacc >= 8 {
        out.push_byte(u8.truncate(d.acc))
        d.acc >>= 8
        d.nacc -= 8
    }
}

/// Compresses data onto the stream, appending to out the whole bytes
/// that are ready. last ends the stream; anything added after that is
/// ignored. Matches reach back into earlier calls' data, so cutting
/// the input in pieces costs only a block boundary at each cut.
pub fn (d: inout Deflater) add(out: inout strbuf, data: string, last: bool) {
    if d.done { return }
    var at: size = 0
    loop {
        let end = if data.len() - at > piece_max { at + piece_max } else { data.len() }
        let fin = last && end == data.len()
        if end > at || fin {
            if d.level == 0 {
                d.store(&out, data, at, end, fin)
            } else if d.hist.len() == 0 && at == 0 && end == data.len() {
                d.compress(&out, data, 0, fin)
            } else {
                let buf = d.hist + data[at..end]
                d.compress(&out, buf, d.hist.len(), fin)
            }
            if d.level != 0 {
                if end - at >= window {
                    d.hist = data[end - window..end].copy()
                } else {
                    let both = d.hist + data[at..end]
                    d.hist = if both.len() > window { both[both.len() - window..].copy() } else { both }
                }
            }
        }
        at = end
        if at >= data.len() { break }
    }
    d.flush(&out, last)
    if last {
        d.done = true
        d.hist = ""
    }
}

/// Ends the current block and pads to a byte boundary with an empty
/// stored block, so that everything added so far can be decoded from
/// the bytes in out. A no-op once the stream has ended.
pub fn (d: inout Deflater) sync(out: inout strbuf) {
    if d.done { return }
    d.put(&out, 0, 3)
    d.flush(&out, true)
    out.push("\0\0\xff\xff")
}

// store writes buf[from..to] as stored blocks, each at most 65535
// bytes; an empty range is one empty block.
fn (d: inout Deflater) store(out: inout strbuf, buf: string, from: size, to: size, fin: bool) {
    var at = from
    loop {
        let n = if to - at > 65535 { 65535 } else { to - at }
        let final_bit: u64 = if fin && at + n == to { 1 } else { 0 }
        d.put(&out, final_bit, 3)
        d.flush(&out, true)
        out.push_byte(u8.truncate(n))
        out.push_byte(u8.truncate(n >> 8))
        out.push_byte(u8.truncate(~n))
        out.push_byte(u8.truncate(~n >> 8))
        out.push(buf[at..at + n])
        at += n
        if at >= to { break }
    }
}

fn hash3(buf: string, i: size) -> size {
    let v = u32(buf[i]) | u32(buf[i + 1]) << 8 | u32(buf[i + 2]) << 16
    return size(u32.wrapping_mul(v, 0x9E37_79B1) >> 17)
}

// insert enters position i under the hash of its three bytes.
fn (d: inout Deflater) insert(buf: string, i: size) {
    let h = hash3(buf, i)
    d.prev[i & (window - 1)] = d.head[h]
    d.head[h] = u32(i + 1) + d.base
}

// longest walks the chain of earlier positions with the hash of
// buf[i..], starting at cand (an entry of head), for a match longer
// than `beat`. It returns the length and the distance, or a length of
// zero.
fn (d: Deflater) longest(buf: string, i: size, cand: u32, beat: size, tries: size) -> (size, size) {
    let n = buf.len()
    let max = if n - i < 258 { n - i } else { 258 }
    if beat >= max { return (0, 0) }
    let nice = if d.nice < max { d.nice } else { max }
    let floor = if i > window { i - window } else { 0 }
    var best = beat
    var distance: size = 0
    var c = cand
    var left = tries
    let base = d.base
    while c > base && left > 0 {
        let p = size(c - base) - 1
        if p < floor { break }
        // A longer match has to agree where the best one ended.
        if buf[p + best] == buf[i + best] {
            let l = strings.common_prefix(buf[p..p + max], buf[i..i + max])
            if l > best {
                best = l
                distance = i - p
                if l >= nice { break }
            }
        }
        c = d.prev[p & (window - 1)]
        left -= 1
    }
    if distance == 0 { return (0, 0) }
    return (best, distance)
}

// compress turns buf[start..] into blocks. buf[..start] is history:
// already sent, there to be matched against. Matching is zlib's: hash
// chains over three bytes, and from level 4 a match is held back one
// byte in case a longer one starts there.
fn (d: inout Deflater) compress(out: inout strbuf, buf: string, start: size, fin: bool) {
    let n = buf.len()
    if d.head.len() == 0 {
        // Zeroed memory from the system, which costs nothing for the
        // pages a short input never touches.
        d.head = List.filled(window, u32(0))
        d.prev = List.filled(window, u32(0))
        d.base = 0
    } else if d.base > 0x80000000 {
        // Positions are about to pass what 32 bits hold: start over.
        slices.fill(&d.head[..], 0)
        d.base = 0
    }
    let base = d.base
    for i in 0..start {
        if i + 3 <= n { d.insert(buf, i) }
    }
    d.tokens.clear()
    var block = start
    var i = start
    // A match found at i - 1 and not yet sent.
    var held = false
    var held_len: size = 0
    var held_dist: size = 0
    while i < n {
        var len: size = 0
        var dist: size = 0
        if i + 3 <= n {
            let h = hash3(buf, i)
            let cand = d.head[h]
            if !held || held_len < d.lazy {
                let tries = if held && held_len >= d.good { d.chain / 4 } else { d.chain }
                let (l, far) = d.longest(buf, i, cand, if held { held_len } else { 2 }, tries)
                // Three bytes from far away cost more than they save.
                if l > 3 || (l == 3 && far <= 4096) {
                    len = l
                    dist = far
                }
            }
            d.prev[i & (window - 1)] = cand
            d.head[h] = u32(i + 1) + base
        }
        if held {
            if len > held_len {
                d.tokens.push(u32(buf[i - 1]))
                held_len = len
                held_dist = dist
                i += 1
            } else {
                d.tokens.push(u32(held_len) << 16 | u32(held_dist))
                let end = i - 1 + held_len
                var k = i + 1
                while k < end {
                    if k + 3 <= n { d.insert(buf, k) }
                    k += 1
                }
                i = end
                held = false
            }
        } else if len >= 3 {
            if len < d.lazy && i + 1 < n {
                held = true
                held_len = len
                held_dist = dist
                i += 1
            } else {
                d.tokens.push(u32(len) << 16 | u32(dist))
                let end = i + len
                var k = i + 1
                while k < end {
                    if k + 3 <= n { d.insert(buf, k) }
                    k += 1
                }
                i = end
            }
        } else {
            d.tokens.push(u32(buf[i]))
            i += 1
        }
        if d.tokens.len() >= block_tokens {
            let end = if held { i - 1 } else { i }
            d.block(&out, buf, block, end, false)
            block = end
        }
    }
    if held { d.tokens.push(u32(held_len) << 16 | u32(held_dist)) }
    if fin || d.tokens.len() > 0 { d.block(&out, buf, block, n, fin) }
    // Every position of this piece is now below the base of the next.
    d.base += u32(n) + 1
}

// block writes the open block, which covers buf[from..to], in the
// smallest of the three forms: stored, the fixed code, or a code made
// for it.
fn (d: inout Deflater) block(out: inout strbuf, buf: string, from: size, to: size, fin: bool) {
    var lfreq = List[u32]()
    for _ in 0..286 { lfreq.push(0) }
    var dfreq = List[u32]()
    for _ in 0..30 { dfreq.push(0) }
    var extra: size = 0
    for t in d.tokens {
        if t < 256 {
            lfreq[size(t)] += 1
            continue
        }
        let ls = size(len_sym[size(t >> 16)])
        let ds = dist_code(size(t & 0xFFFF))
        lfreq[257 + ls] += 1
        dfreq[ds] += 1
        extra += size(len_extra[ls] + dist_extra[ds])
    }
    lfreq[256] = 1
    let llens = huff_lengths(lfreq, 15)
    let dlens = huff_lengths(dfreq, 15)
    let flens = fixed_lengths()
    var dynamic = extra
    var fixed = 3 + extra
    for s in 0..size(286) {
        dynamic += size(lfreq[s]) * size(llens[s])
        fixed += size(lfreq[s]) * size(flens[s])
    }
    for s in 0..size(30) {
        dynamic += size(dfreq[s]) * size(dlens[s])
        fixed += size(dfreq[s]) * 5
    }
    // The description of the code: the lengths of both alphabets as
    // one sequence, with runs folded into the three repeat codes.
    var nlit: size = 286
    while nlit > 257 && llens[nlit - 1] == 0 { nlit -= 1 }
    var ndist: size = 30
    while ndist > 1 && dlens[ndist - 1] == 0 { ndist -= 1 }
    var all = List[u8]()
    for s in 0..nlit { all.push(llens[s]) }
    for s in 0..ndist { all.push(dlens[s]) }
    // Each entry: a code length symbol, and its extra bits above bit 8.
    var seq = List[u32]()
    var at: size = 0
    while at < all.len() {
        let v = all[at]
        var run: size = 1
        while at + run < all.len() && all[at + run] == v { run += 1 }
        at += run
        if v == 0 {
            while run >= 11 {
                let r = if run > 138 { 138 } else { run }
                seq.push(18 | u32(r - 11) << 8)
                run -= r
            }
            if run >= 3 {
                seq.push(17 | u32(run - 3) << 8)
                run = 0
            }
        } else {
            seq.push(u32(v))
            run -= 1
            while run >= 3 {
                let r = if run > 6 { 6 } else { run }
                seq.push(16 | u32(r - 3) << 8)
                run -= r
            }
        }
        for _ in 0..run { seq.push(u32(v)) }
    }
    var cfreq = List[u32]()
    for _ in 0..19 { cfreq.push(0) }
    for e in seq { cfreq[size(e & 0xFF)] += 1 }
    let clens = huff_lengths(cfreq, 7)
    var nclen: size = 19
    while nclen > 4 && clens[clen_order[nclen - 1]] == 0 { nclen -= 1 }
    dynamic += 3 + 5 + 5 + 4 + 3 * nclen
    for s in 0..size(19) { dynamic += size(cfreq[s]) * size(clens[s]) }
    dynamic += 2 * size(cfreq[16]) + 3 * size(cfreq[17]) + 7 * size(cfreq[18])
    // A stored block: its bytes, and for each 65535 of them a header
    // of three bits, the padding and four bytes of length.
    let stored = (to - from) * 8 + ((to - from) / 65535 + 1) * 40
    if stored < dynamic && stored < fixed {
        d.store(&out, buf, from, to, fin)
        d.tokens.clear()
        return
    }
    let final_bit: u64 = if fin { 1 } else { 0 }
    var lcodes = List[u32]()
    var dcodes = List[u32]()
    if fixed <= dynamic {
        d.put(&out, final_bit | 2, 3)
        lcodes = codes_of(flens)
        for _ in 0..30 { dcodes.push(5 << 16) }
        for s in 0..size(30) { dcodes[s] |= reverse(u32(s), 5) }
    } else {
        d.put(&out, final_bit | 4, 3)
        d.put(&out, u64(nlit - 257), 5)
        d.put(&out, u64(ndist - 1), 5)
        d.put(&out, u64(nclen - 4), 4)
        for k in 0..nclen { d.put(&out, u64(clens[clen_order[k]]), 3) }
        let ccodes = codes_of(clens)
        for e in seq {
            let sym = size(e & 0xFF)
            d.put(&out, u64(ccodes[sym] & 0xFFFF), u64(ccodes[sym] >> 16))
            if sym == 16 { d.put(&out, u64(e >> 8), 2) }
            if sym == 17 { d.put(&out, u64(e >> 8), 3) }
            if sym == 18 { d.put(&out, u64(e >> 8), 7) }
        }
        lcodes = codes_of(llens)
        dcodes = codes_of(dlens)
    }
    // By index: put takes d by inout, which a loop over d.tokens forbids.
    for i in 0..d.tokens.len() {
        let t = d.tokens[i]
        if t < 256 {
            let c = lcodes[size(t)]
            d.put(&out, u64(c & 0xFFFF), u64(c >> 16))
            continue
        }
        let length = size(t >> 16)
        let distance = size(t & 0xFFFF)
        let ls = size(len_sym[length])
        let c = lcodes[257 + ls]
        d.put(&out, u64(c & 0xFFFF), u64(c >> 16))
        d.put(&out, u64(length - len_base[ls]), len_extra[ls])
        let ds = dist_code(distance)
        let dc = dcodes[ds]
        d.put(&out, u64(dc & 0xFFFF), u64(dc >> 16))
        d.put(&out, u64(distance - dist_base[ds]), dist_extra[ds])
    }
    let eob = lcodes[256]
    d.put(&out, u64(eob & 0xFFFF), u64(eob >> 16))
    d.tokens.clear()
}

/// Compresses data into one DEFLATE stream. Level 0 stores it as it
/// is; 1 to 9 trade time for size the way gzip's levels do, with
/// matches over a 32 KiB window and a Huffman code chosen per block;
/// any other level is default_level.
pub fn deflate(data: string, level: int) -> string {
    var d = deflater(level)
    var out = strbuf()
    d.add(&out, data, true)
    return out.into_string()
}
