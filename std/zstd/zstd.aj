// Zstandard (RFC 8878): compress and decompress on whole strings, a
// Reader and a Writer that do the same over an io.Reader and an
// io.Writer a piece at a time, and dictionaries for decompression.
//
//   let packed = zstd.compress(data, 3)
//   let data = zstd.decompress(packed)?
//   var r = zstd.reader(file)
//
// Decompression reads every valid frame: raw, RLE and compressed
// blocks, Huffman-coded literals in one stream or four, the three
// sequence codes in each of their modes, repeat offsets, content
// checksums, skippable frames, frames one after another, and
// dictionaries, raw or with entropy tables. Compression (compress.aj)
// is a simpler machine than the reference: the same format, about the
// ratio of the reference's levels 1 to 3.
//
// Nothing here trusts its input. Every malformed frame is an Error
// value that names the byte at fault, and three caps bound what a
// frame can make a decoder do. A frame declares a window, how far
// back its matches reach: one over the window cap is refused before
// anything is decoded (default_window_max, 128 MiB, the default
// limit of the reference decoder). The output of decompress stops at
// default_max_output, 1 GiB, or at the cap decompress_max and
// decompress_with are given. And no block may produce more than
// 128 KiB, whatever its sequences claim.
//
// decompress decodes into the string it returns and holds nothing
// else of that size, and no window beside it. A Reader holds the
// window the frame declares and up to as much again, 8 MiB at most,
// decoded since it last moved the window down, a block of input and
// a block of output; never much more than the data that has actually
// been decoded, so a frame that declares 128 MiB and holds ten bytes
// costs one block of room.
import "binary"
import "io"
import "strings"
import "xxhash"

/// The most output decompress produces before giving up with
/// TooLarge: 1 GiB.
pub let default_max_output: size = 1073741824

/// The largest window a frame may declare before it is refused with
/// Window: 128 MiB, the default limit of the reference decoder.
pub let default_window_max: size = 134217728

/// The largest block: 128 KiB.
let block_max: size = 131072

/// Why a frame could not be decoded or written.
pub enum Error {
    /// The frame breaks the format at about byte `at` of the input.
    Corrupt(at: size, why: string)
    /// The input ends inside a frame: at is how many bytes of it there
    /// were, frame the frame it ends in, from 1, skippable ones counted.
    Truncated(at: size, frame: size)
    /// The output would pass the limit.
    TooLarge(limit: size)
    /// The frame declares a window of `need` bytes, over the limit.
    Window(need: size, limit: size)
    /// The content does not have the checksum the frame records.
    Checksum
    /// The frame needs a dictionary that was not given, or another
    /// one; `id` is the one it names.
    Dictionary(id: u32)
    /// The source or the sink failed.
    Io(io.Error)
}

/// The error as one line starting with "zstd: ".
pub fn (e: Error) message() -> string {
    return match e {
        Corrupt(at, why)     => f"zstd: {why} (at byte {at})"
        Truncated(at, frame) => f"zstd: the data ends early, at byte {at}, inside frame {frame}"
        TooLarge(limit)      => f"zstd: the output passes the limit of {limit} bytes"
        Window(need, limit)  => f"zstd: the frame needs a window of {need} bytes, over the limit of {limit}"
        Checksum             => "zstd: the checksum does not match"
        Dictionary(id)       => f"zstd: the frame needs the dictionary {id}"
        Io(inner)            => f"zstd: {inner.message()}"
    }
}

fn corrupt[T](at: size, why: string) -> Result[T, Error] {
    return Err(Error.Corrupt(at: at, why: why.copy()))
}

// The codes of literal lengths and match lengths: each stands for a
// base value plus some extra bits (RFC 8878 §3.1.1.3.2.1.1).
let ll_base: [36]u64 = [
    0,    1,     2,     3,     4,  5,  6,  7,  8,  9,  10,  11,  12,  13,   14,   15,
    16,   18,    20,    22,    24, 28, 32, 40, 48, 64, 128, 256, 512, 1024, 2048, 4096,
    8192, 16384, 32768, 65536,
]
let ll_extra: [36]u64 = [
    0,  0,  0,  0,  0, 0, 0, 0, 0, 0, 0, 0, 0, 0,  0,  0,
    1,  1,  1,  1,  2, 2, 3, 3, 4, 6, 7, 8, 9, 10, 11, 12,
    13, 14, 15, 16,
]
let ml_base: [53]u64 = [
    3,    4,    5,     6,     7,     8,  9,  10, 11, 12, 13, 14,  15,  16,  17,   18,
    19,   20,   21,    22,    23,    24, 25, 26, 27, 28, 29, 30,  31,  32,  33,   34,
    35,   37,   39,    41,    43,    47, 51, 59, 67, 83, 99, 131, 259, 515, 1027, 2051,
    4099, 8195, 16387, 32771, 65539,
]
let ml_extra: [53]u64 = [
    0,  0,  0,  0,  0,  0, 0, 0, 0, 0, 0, 0, 0, 0, 0,  0,
    0,  0,  0,  0,  0,  0, 0, 0, 0, 0, 0, 0, 0, 0, 0,  0,
    1,  1,  1,  1,  2,  2, 3, 3, 4, 4, 5, 7, 8, 9, 10, 11,
    12, 13, 14, 15, 16,
]

// The distributions a block uses when it sends none (§3.1.1.3.2.2).
let ll_default: [36]int = [
    4,  3,  2,  2,  2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1,
    2,  2,  2,  2,  2, 2, 2, 2, 2, 3, 2, 1, 1, 1, 1, 1,
    -1, -1, -1, -1,
]
let ml_default: [53]int = [
    1,  4,  3,  2,  2,  2, 2, 2, 2, 1, 1, 1, 1, 1, 1,  1,
    1,  1,  1,  1,  1,  1, 1, 1, 1, 1, 1, 1, 1, 1, 1,  1,
    1,  1,  1,  1,  1,  1, 1, 1, 1, 1, 1, 1, 1, 1, -1, -1,
    -1, -1, -1, -1, -1,
]
let of_default: [29]int = [
    1, 1, 1, 1, 1, 1, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1,
    1, 1, 1, 1, 1, 1, 1, 1, -1, -1, -1, -1, -1,
]

// The three codes of a sequence.
let kind_ll: int = 0
let kind_of: int = 1
let kind_ml: int = 2

// highbit is the position of the highest set bit of a nonzero v.
fn highbit(v: u64) -> u64 {
    var n: u64 = 0
    var x = v
    while x > 1 {
        x >>= 1
        n += 1
    }
    return n
}

// peek_bits reads n bits, at most 32, at a bit offset from the start
// of data, lowest first; bytes at end and beyond read as zero.
fn peek_bits(data: string, end: size, bit: size, n: u64) -> u64 {
    var v: u64 = 0
    let first = bit >> 3
    for k in 0..size(5) {
        if first + k < end { v |= u64(data[first + k]) << (8 * u64(k)) }
    }
    return (v >> u64(bit & 7)) & ((u64(1) << n) - 1)
}

// read_ncount parses a distribution in the FSE table description at
// data[at..end]: a count for each symbol, -1 for "less than one", the
// accuracy log, and the bytes the description took.
fn read_ncount(data: string, at: size, end: size, max_sym: size, max_log: u64) -> Option[(List[int], u64, size)] {
    if at >= end { return None }
    var bit = at * 8
    let log = peek_bits(data, end, bit, 4) + 5
    bit += 4
    if log > max_log { return None }
    var remaining = (1 << int(log)) + 1
    var threshold = 1 << int(log)
    var nb = log + 1
    var norm = List[int]()
    var prev0 = false
    while remaining > 1 && norm.len() <= max_sym {
        if prev0 {
            // After a zero, two bits say how many more follow; three
            // means "and read two more bits".
            loop {
                let r = peek_bits(data, end, bit, 2)
                bit += 2
                for _ in 0..r { norm.push(0) }
                if r != 3 { break }
                if norm.len() > max_sym || bit > end * 8 { return None }
            }
            if norm.len() > max_sym { return None }
        }
        if bit > end * 8 { return None }
        let max = (2 * threshold - 1) - remaining
        let low = int(peek_bits(data, end, bit, nb - 1))
        var count = low
        if low < max {
            bit += size(nb - 1)
        } else {
            let v = int(peek_bits(data, end, bit, nb))
            count = if v >= threshold { v - max } else { v }
            bit += size(nb)
        }
        count -= 1
        remaining -= if count < 0 { 1 } else { count }
        norm.push(count)
        prev0 = count == 0
        while remaining < threshold {
            nb -= 1
            threshold >>= 1
        }
    }
    if remaining != 1 || norm.len() > max_sym + 1 || bit > end * 8 { return None }
    return Some((norm, log, (bit + 7) / 8 - at))
}

// build_fse lays a distribution out as a decoding table of 1 << log
// states: each entry is the base of the next state << 16, the bits to
// read for it << 8, and the symbol.
fn build_fse(norm: []int, log: u64) -> Option[List[u32]] {
    let n = size(1) << log
    var tab = List[u32]()
    for _ in 0..n { tab.push(0) }
    var next = List[u32]()
    // Symbols of probability "less than one" take the last cells.
    var low: size = 0
    for s in 0..norm.len() {
        if norm[s] == -1 {
            if low >= n { return None }
            tab[n - 1 - low] = u32(s)
            low += 1
            next.push(1)
        } else {
            next.push(u32(norm[s]))
        }
    }
    let step = (n >> 1) + (n >> 3) + 3
    var pos: size = 0
    var placed = low
    for s in 0..norm.len() {
        if norm[s] <= 0 { continue }
        placed += size(norm[s])
        if placed > n { return None }
        for _ in 0..norm[s] {
            tab[pos] = u32(s)
            pos = (pos + step) & (n - 1)
            while pos >= n - low { pos = (pos + step) & (n - 1) }
        }
    }
    if pos != 0 || placed != n { return None }
    for u in 0..n {
        let s = size(tab[u])
        let x = next[s]
        next[s] = x + 1
        let nbits = log - highbit(u64(x))
        tab[u] = ((x << u32(nbits)) - u32(n)) << 16 | u32(nbits) << 8 | u32(s)
    }
    return Some(tab)
}

// seq_table turns an FSE table over the codes of one kind into what
// the sequence decoder reads in one load: the code's base value << 32,
// the next state's base << 16, the bits to read for the state << 8,
// and the extra bits of the code.
fn seq_table(tab: List[u32], kind: int) -> Option[List[u64]] {
    var out = List[u64]()
    for e in tab {
        let sym = size(e & 0xFF)
        var base: u64 = 0
        var extra: u64 = 0
        if kind == kind_ll {
            if sym > 35 { return None }
            base = ll_base[sym]
            extra = ll_extra[sym]
        } else if kind == kind_ml {
            if sym > 52 { return None }
            base = ml_base[sym]
            extra = ml_extra[sym]
        } else {
            if sym > 31 { return None }
            base = u64(1) << u64(sym)
            extra = u64(sym)
        }
        out.push(base << 32 | u64(e >> 8) << 8 | extra)
    }
    return Some(out)
}

// The entropy tables and repeat offsets a frame carries from block to
// block, which a dictionary can set before the first.
struct Tables {
    /// The Huffman table of literals: symbol << 8 | bits, indexed by
    /// the next huf_bits bits; huf_bits of 0 means none yet.
    huf: List[u16]
    huf_bits: u64
    ll: List[u64]
    ll_log: u64
    ll_ok: bool
    of: List[u64]
    of_log: u64
    of_ok: bool
    ml: List[u64]
    ml_log: u64
    ml_ok: bool
    rep1: size
    rep2: size
    rep3: size
}

fn tables() -> Tables {
    return Tables{ huf: List[u16](), huf_bits: 0, ll: List[u64](), ll_log: 0, ll_ok: false, of: List[u64](), of_log: 0, of_ok: false, ml: List[u64](), ml_log: 0, ml_ok: false, rep1: 1, rep2: 4, rep3: 8 }
}

// fse_weights decodes the Huffman weights an FSE stream holds at
// data[at..end], two states taking turns.
fn fse_weights(data: string, at: size, end: size) -> Option[List[u8]] {
    let (norm, log, used) = read_ncount(data, at, end, 12, 6) or return None
    let tab = build_fse(norm, log) or return None
    let lo = at + used
    if end <= lo || data[end - 1] == 0 { return None }
    // The bits of the stream as one number, read from the top down:
    // `bits` of them are left below the marker.
    var p = end - 1
    var acc = u64(data[p])
    var have = highbit(acc)
    var out = List[u8]()
    var s1: size = 0
    var s2: size = 0
    for which in 0..2 {
        while have <= 55 && p > lo {
            p -= 1
            acc = acc << 8 | u64(data[p])
            have += 8
        }
        if have < log { return None }
        let v = size((acc >> (have - log)) & ((u64(1) << log) - 1))
        have -= log
        if which == 0 { s1 = v } else { s2 = v }
    }
    loop {
        if out.len() > 254 { return None }
        while have <= 55 && p > lo {
            p -= 1
            acc = acc << 8 | u64(data[p])
            have += 8
        }
        let e = tab[s1]
        out.push(u8(e & 0xFF))
        let nb = u64((e >> 8) & 0xFF)
        if nb > have {
            out.push(u8(tab[s2] & 0xFF))
            break
        }
        s1 = size(e >> 16) + size((acc >> (have - nb)) & ((u64(1) << nb) - 1))
        have -= nb
        // The other state takes the next turn.
        let t = s1
        s1 = s2
        s2 = t
    }
    return Some(out)
}

// read_huf reads a Huffman tree description at data[at..end] into t
// and returns the bytes it took.
fn read_huf(t: inout Tables, data: string, at: size, end: size) -> Option[size] {
    if at >= end { return None }
    let hb = size(data[at])
    var weights = List[u8]()
    var used: size = 0
    if hb < 128 {
        if hb == 0 || end - at - 1 < hb { return None }
        weights = fse_weights(data, at + 1, at + 1 + hb) or return None
        used = 1 + hb
    } else {
        let count = hb - 127
        let bytes = (count + 1) / 2
        if end - at - 1 < bytes { return None }
        for i in 0..count {
            let b = data[at + 1 + i / 2]
            weights.push(if i % 2 == 0 { b >> 4 } else { b & 15 })
        }
        used = 1 + bytes
    }
    // The last weight is not sent: it is what completes the code.
    if weights.len() > 255 { return None }
    var sum: u64 = 0
    for w in weights {
        if w > 12 { return None }
        if w > 0 { sum += u64(1) << u64(w - 1) }
    }
    if sum == 0 { return None }
    let bits = highbit(sum) + 1
    if bits > 11 { return None }
    let left = (u64(1) << bits) - sum
    if left & (left - 1) != 0 { return None }
    weights.push(u8(highbit(left) + 1))
    var count = [13]size{}
    for w in weights { count[size(w)] += 1 }
    var start = [13]size{}
    var pos: size = 0
    for w in 1..size(bits) + 1 {
        start[w] = pos
        pos += count[w] << (w - 1)
    }
    t.huf.clear()
    for _ in 0..size(1) << bits { t.huf.push(0) }
    for sym in 0..weights.len() {
        let w = size(weights[sym])
        if w == 0 { continue }
        let entry = u16(sym) << 8 | u16(bits + 1 - u64(w))
        let from = start[w]
        for k in 0..size(1) << (w - 1) { t.huf[from + k] = entry }
        start[w] = from + (size(1) << (w - 1))
    }
    t.huf_bits = bits
    return Some(used)
}

// huf_stream decodes count symbols from the Huffman stream at
// s[lo..hi), which is read from its end, onto out. False when the
// stream does not hold exactly that.
fn huf_stream(out: inout strbuf, tab: List[u16], mb: u64, s: string, lo: size, hi: size, count: size) -> bool {
    if hi <= lo || s[hi - 1] == 0 { return false }
    let p = hi - 1
    let acc = u64(s[p])
    return huf_rest(&out, tab, mb, s, lo, p, acc, highbit(acc), count)
}

// huf_rest goes on with a stream of huf_stream from where it is: p the
// lowest byte loaded, acc and have its bit buffer, left the symbols to
// go. Four streams decoded together hand each its end through this.
fn huf_rest(out: inout strbuf, tab: List[u16], mb: u64, s: string, lo: size, p0: size, acc0: u64, have0: u64, left0: size) -> bool {
    var p = p0
    var acc = acc0
    var have = have0
    let mask = (u64(1) << mb) - 1
    var left = left0
    // Two symbols for each four bytes loaded: at most 22 bits of 32.
    // They are gathered in a block and appended together, and the
    // arithmetic on the bit buffer wraps: `have` is at least 32 after
    // a load and a symbol takes at most mb of them, 11 or fewer.
    var block: [256]u8 = [256]u8{}
    var k: size = 0
    while left >= 2 && p >= lo + 4 {
        if have <= 31 {
            acc = acc << 32 | u64(binary.u32_le(s, size.wrapping_sub(p, 4)))
            p = size.wrapping_sub(p, 4)
            have = u64.wrapping_add(have, 32)
        }
        let a = tab[size((acc >> (u64.wrapping_sub(have, mb) & 63)) & mask)]
        have = u64.wrapping_sub(have, u64(a & 0xFF))
        let b = tab[size((acc >> (u64.wrapping_sub(have, mb) & 63)) & mask)]
        have = u64.wrapping_sub(have, u64(b & 0xFF))
        block[k & 255] = u8.truncate(a >> 8)
        block[(k + 1) & 255] = u8.truncate(b >> 8)
        k = size.wrapping_add(k, 2)
        left = size.wrapping_sub(left, 2)
        if k == 256 {
            out.push_bytes(block)
            k = 0
        }
    }
    out.push_bytes(block[0..k])
    while left > 0 {
        while have <= 55 && p > lo {
            p -= 1
            acc = acc << 8 | u64(s[p])
            have += 8
        }
        let e = tab[size(if have >= mb { (acc >> (have - mb)) & mask } else { (acc << (mb - have)) & mask })]
        let nb = u64(e & 0xFF)
        if nb > have { return false }
        have -= nb
        out.push_byte(u8(e >> 8))
        left -= 1
    }
    return have == 0 && p == lo
}

// huf4 decodes the four streams of a literals section, s[b0..b1),
// s[b1..b2), s[b2..b3) and s[b3..b4), of each, each, each and last
// symbols, onto out in that order. They are decoded together, two
// symbols of each in turn, while all four have the bytes and symbols
// for it: the four chains of a load and a shift do not wait on each
// other, so the processor runs them side by side where one stream at a
// time waits on every load. The second to fourth are gathered beside
// out and appended after the first; huf_rest takes each to its end.
fn huf4(out: inout strbuf, tab: List[u16], mb: u64, s: string, b0: size, b1: size, b2: size, b3: size, b4: size, each: size, last: size) -> bool {
    if b1 <= b0 || s[b1 - 1] == 0 || b2 <= b1 || s[b2 - 1] == 0 || b3 <= b2 || s[b3 - 1] == 0 || b4 <= b3 || s[b4 - 1] == 0 { return false }
    let mask = (u64(1) << mb) - 1
    var p1 = b1 - 1
    var p2 = b2 - 1
    var p3 = b3 - 1
    var p4 = b4 - 1
    var a1 = u64(s[p1])
    var a2 = u64(s[p2])
    var a3 = u64(s[p3])
    var a4 = u64(s[p4])
    var h1 = highbit(a1)
    var h2 = highbit(a2)
    var h3 = highbit(a3)
    var h4 = highbit(a4)
    var left = each
    var left4 = last
    var o2 = strbuf.with_capacity(each)
    var o3 = strbuf.with_capacity(each)
    var o4 = strbuf.with_capacity(last)
    var c1: [256]u8 = [256]u8{}
    var c2: [256]u8 = [256]u8{}
    var c3: [256]u8 = [256]u8{}
    var c4: [256]u8 = [256]u8{}
    var k: size = 0
    // The bit buffers as in huf_rest: at least 32 bits after a load,
    // two symbols of at most 11 each taken from them.
    while left4 >= 2 && p1 >= b0 + 4 && p2 >= b1 + 4 && p3 >= b2 + 4 && p4 >= b3 + 4 {
        if h1 <= 31 {
            a1 = a1 << 32 | u64(binary.u32_le(s, size.wrapping_sub(p1, 4)))
            p1 = size.wrapping_sub(p1, 4)
            h1 = u64.wrapping_add(h1, 32)
        }
        if h2 <= 31 {
            a2 = a2 << 32 | u64(binary.u32_le(s, size.wrapping_sub(p2, 4)))
            p2 = size.wrapping_sub(p2, 4)
            h2 = u64.wrapping_add(h2, 32)
        }
        if h3 <= 31 {
            a3 = a3 << 32 | u64(binary.u32_le(s, size.wrapping_sub(p3, 4)))
            p3 = size.wrapping_sub(p3, 4)
            h3 = u64.wrapping_add(h3, 32)
        }
        if h4 <= 31 {
            a4 = a4 << 32 | u64(binary.u32_le(s, size.wrapping_sub(p4, 4)))
            p4 = size.wrapping_sub(p4, 4)
            h4 = u64.wrapping_add(h4, 32)
        }
        let x1 = tab[size((a1 >> (u64.wrapping_sub(h1, mb) & 63)) & mask)]
        h1 = u64.wrapping_sub(h1, u64(x1 & 0xFF))
        let x2 = tab[size((a2 >> (u64.wrapping_sub(h2, mb) & 63)) & mask)]
        h2 = u64.wrapping_sub(h2, u64(x2 & 0xFF))
        let x3 = tab[size((a3 >> (u64.wrapping_sub(h3, mb) & 63)) & mask)]
        h3 = u64.wrapping_sub(h3, u64(x3 & 0xFF))
        let x4 = tab[size((a4 >> (u64.wrapping_sub(h4, mb) & 63)) & mask)]
        h4 = u64.wrapping_sub(h4, u64(x4 & 0xFF))
        let y1 = tab[size((a1 >> (u64.wrapping_sub(h1, mb) & 63)) & mask)]
        h1 = u64.wrapping_sub(h1, u64(y1 & 0xFF))
        let y2 = tab[size((a2 >> (u64.wrapping_sub(h2, mb) & 63)) & mask)]
        h2 = u64.wrapping_sub(h2, u64(y2 & 0xFF))
        let y3 = tab[size((a3 >> (u64.wrapping_sub(h3, mb) & 63)) & mask)]
        h3 = u64.wrapping_sub(h3, u64(y3 & 0xFF))
        let y4 = tab[size((a4 >> (u64.wrapping_sub(h4, mb) & 63)) & mask)]
        h4 = u64.wrapping_sub(h4, u64(y4 & 0xFF))
        c1[k & 255] = u8.truncate(x1 >> 8)
        c1[(k + 1) & 255] = u8.truncate(y1 >> 8)
        c2[k & 255] = u8.truncate(x2 >> 8)
        c2[(k + 1) & 255] = u8.truncate(y2 >> 8)
        c3[k & 255] = u8.truncate(x3 >> 8)
        c3[(k + 1) & 255] = u8.truncate(y3 >> 8)
        c4[k & 255] = u8.truncate(x4 >> 8)
        c4[(k + 1) & 255] = u8.truncate(y4 >> 8)
        k = size.wrapping_add(k, 2)
        left = size.wrapping_sub(left, 2)
        left4 = size.wrapping_sub(left4, 2)
        if k == 256 {
            out.push_bytes(c1)
            o2.push_bytes(c2)
            o3.push_bytes(c3)
            o4.push_bytes(c4)
            k = 0
        }
    }
    out.push_bytes(c1[0..k])
    o2.push_bytes(c2[0..k])
    o3.push_bytes(c3[0..k])
    o4.push_bytes(c4[0..k])
    if !huf_rest(&out, tab, mb, s, b0, p1, a1, h1, left) { return false }
    if !huf_rest(&o2, tab, mb, s, b1, p2, a2, h2, left) { return false }
    if !huf_rest(&o3, tab, mb, s, b2, p3, a3, h3, left) { return false }
    if !huf_rest(&o4, tab, mb, s, b3, p4, a4, h4, left4) { return false }
    out.push_bytes(o2.as_bytes())
    out.push_bytes(o3.as_bytes())
    out.push_bytes(o4.as_bytes())
    return true
}

// literals decodes the literals section at the start of blk[..end]
// and returns the literals and the bytes the section took.
fn literals(t: inout Tables, blk: string, end: size, at: size) -> Result[(string, size), Error] {
    if end == 0 { return corrupt(at, "a compressed block without literals") }
    let b0 = size(blk[0])
    let kind = b0 & 3
    let format = (b0 >> 2) & 3
    if kind < 2 {
        var head: size = 1
        var regen = b0 >> 3
        if format == 1 {
            head = 2
            if end < 2 { return corrupt(at, "the literals header is cut short") }
            regen = (b0 >> 4) + (size(blk[1]) << 4)
        } else if format == 3 {
            head = 3
            if end < 3 { return corrupt(at, "the literals header is cut short") }
            regen = (b0 >> 4) + (size(blk[1]) << 4) + (size(blk[2]) << 12)
        }
        if regen > block_max { return corrupt(at, "more literals than a block holds") }
        if kind == 0 {
            if end - head < regen { return corrupt(at, "raw literals run past the block") }
            return Ok((blk[head..head + regen].copy(), head + regen))
        }
        if end - head < 1 { return corrupt(at, "the repeated literal is missing") }
        return Ok((strings.repeat(blk[head..head + 1], regen), head + 1))
    }
    var head: size = 3
    var regen: size = 0
    var comp: size = 0
    if end < 3 { return corrupt(at, "the literals header is cut short") }
    let v = b0 | size(blk[1]) << 8 | size(blk[2]) << 16
    if format < 2 {
        regen = (v >> 4) & 0x3FF
        comp = (v >> 14) & 0x3FF
    } else if format == 2 {
        head = 4
        if end < 4 { return corrupt(at, "the literals header is cut short") }
        let w = v | size(blk[3]) << 24
        regen = (w >> 4) & 0x3FFF
        comp = (w >> 18) & 0x3FFF
    } else {
        head = 5
        if end < 5 { return corrupt(at, "the literals header is cut short") }
        let w = v | size(blk[3]) << 24 | size(blk[4]) << 32
        regen = (w >> 4) & 0x3FFFF
        comp = (w >> 22) & 0x3FFFF
    }
    if regen > block_max { return corrupt(at, "more literals than a block holds") }
    if end - head < comp { return corrupt(at, "compressed literals run past the block") }
    var from = head
    let stop = head + comp
    if kind == 2 {
        let used = read_huf(&t, blk, from, stop) or return corrupt(at, "a bad Huffman table")
        from += used
    } else if t.huf_bits == 0 {
        return corrupt(at, "literals reuse a Huffman table that was never sent")
    }
    var out = strbuf()
    if format == 0 {
        if !huf_stream(&out, t.huf, t.huf_bits, blk, from, stop, regen) { return corrupt(at, "a bad Huffman stream") }
        return Ok((out.into_string(), stop))
    }
    // Four streams: the lengths of the first three, then the streams.
    if stop - from < 10 { return corrupt(at, "four Huffman streams in too few bytes") }
    let n1 = size(blk[from]) | size(blk[from + 1]) << 8
    let n2 = size(blk[from + 2]) | size(blk[from + 3]) << 8
    let n3 = size(blk[from + 4]) | size(blk[from + 5]) << 8
    from += 6
    if n1 + n2 + n3 >= stop - from { return corrupt(at, "Huffman streams run past the literals") }
    let each = (regen + 3) / 4
    if 3 * each > regen { return corrupt(at, "too few literals for four streams") }
    out.reserve(regen)
    if !huf4(&out, t.huf, t.huf_bits, blk, from, from + n1, from + n1 + n2, from + n1 + n2 + n3, stop, each, regen - 3 * each) {
        return corrupt(at, "a bad Huffman stream")
    }
    return Ok((out.into_string(), stop))
}

// set_table reads the table of one kind of code, in the mode the
// block names, at blk[from..end]; returns the bytes it took.
fn set_table(t: inout Tables, kind: int, mode: size, blk: string, from: size, end: size, at: size) -> Result[size, Error] {
    var used: size = 0
    var tab = List[u64]()
    var log: u64 = 0
    if mode == 3 {
        let ok = if kind == kind_ll { t.ll_ok } else if kind == kind_of { t.of_ok } else { t.ml_ok }
        if !ok { return corrupt(at, "sequences reuse a table that was never sent") }
        return Ok(0)
    }
    if mode == 0 {
        let fse = if kind == kind_ll { build_fse(ll_default, 6) } else if kind == kind_of { build_fse(of_default, 5) } else { build_fse(ml_default, 6) }
        log = if kind == kind_of { 5 } else { 6 }
        tab = seq_table(fse or return corrupt(at, "a bad predefined table"), kind) or return corrupt(at, "a bad predefined table")
    } else if mode == 1 {
        if from >= end { return corrupt(at, "the repeated sequence code is missing") }
        var one = List[u32]()
        one.push(u32(blk[from]))
        tab = seq_table(one, kind) or return corrupt(at, "a sequence code past the last one")
        used = 1
    } else {
        let max_sym: size = if kind == kind_ll { 35 } else if kind == kind_of { 31 } else { 52 }
        let (norm, l, n) = read_ncount(blk, from, end, max_sym, if kind == kind_of { 8 } else { 9 }) or return corrupt(at, "a bad sequence table")
        let fse = build_fse(norm, l) or return corrupt(at, "a bad sequence table")
        tab = seq_table(fse, kind) or return corrupt(at, "a sequence code past the last one")
        log = l
        used = n
    }
    if kind == kind_ll {
        t.ll = tab
        t.ll_log = log
        t.ll_ok = true
    } else if kind == kind_of {
        t.of = tab
        t.of_log = log
        t.of_ok = true
    } else {
        t.ml = tab
        t.ml_log = log
        t.ml_ok = true
    }
    return Ok(used)
}

// Decoded bytes go onto one strbuf, the window: a match is a copy
// within it (copy_within), which repeats what it writes when it
// overlaps. decompress decodes into the buffer that becomes its
// result; a Reader keeps the window a frame may reach and moves it
// down as it grows.
//
// What run reports instead of an error value: it is the one function
// where all of the time goes, and keeps to numbers.
let run_ok: int = 0
let run_short: int = 1
let run_zero: int = 2
let run_literals: int = 3
let run_reach: int = 4
let run_large: int = 5
let run_left: int = 6
let run_window: int = 7

fn run_message(code: int) -> string {
    return match code {
        1 => "the sequence bits end early"
        2 => "a repeat offset of zero"
        3 => "a sequence takes more literals than there are"
        4 => "a match reaches before the start of the data"
        5 => "a block of more than 128 KiB"
        6 => "bits are left after the last sequence"
        _ => "a match reaches beyond the window"
    }
}

// run executes the nseq sequences whose bits are blk[lo..], with the
// literals lits, onto out. floor is the offset in out of the oldest
// byte a match may reach. It returns one of the codes above and the
// three repeat offsets.
fn run(out: inout strbuf, floor: size, blk: string, lo: size, lits: string, ll: List[u64], of: List[u64], ml: List[u64], ll_log: u64, of_log: u64, ml_log: u64, nseq: size, r1: size, r2: size, r3: size) -> (int, size, size, size) {
    // The bit stream is read from its end. acc holds the bits loaded
    // so far, of which the lowest `have` are still unread; the next
    // to read are the highest of those.
    // The arithmetic on the bit buffer is written with wrapping_sub and
    // masked shift counts: every count is below 64 and no difference
    // is negative, by the checks on `have` beside them, and the checks
    // the language would add cost a third of the time spent here.
    var p = blk.len() - 1
    var acc = u64(blk[p])
    var have = highbit(acc)
    while have <= 55 && p > lo {
        p = size.wrapping_sub(p, 1)
        acc = acc << 8 | u64(blk[p])
        have = u64.wrapping_add(have, 8)
    }
    if have < ll_log + of_log + ml_log { return (run_short, r1, r2, r3) }
    var sl = size((acc >> (u64.wrapping_sub(have, ll_log) & 63)) & u64.wrapping_sub(u64(1) << (ll_log & 63), 1))
    have = u64.wrapping_sub(have, ll_log)
    var so = size((acc >> (u64.wrapping_sub(have, of_log) & 63)) & u64.wrapping_sub(u64(1) << (of_log & 63), 1))
    have = u64.wrapping_sub(have, of_log)
    var sm = size((acc >> (u64.wrapping_sub(have, ml_log) & 63)) & u64.wrapping_sub(u64(1) << (ml_log & 63), 1))
    have = u64.wrapping_sub(have, ml_log)
    var rep1 = r1
    var rep2 = r2
    var rep3 = r3
    var lp: size = 0
    let nlits = lits.len()
    var made: size = 0
    var code = run_ok
    for n in 0..nseq {
        let el = ll[sl]
        let eo = of[so]
        let em = ml[sm]
        // Offset bits, at most 31.
        if have <= 31 {
            if p >= lo + 4 {
                acc = acc << 32 | u64(binary.u32_le(blk, size.wrapping_sub(p, 4)))
                p = size.wrapping_sub(p, 4)
                have = u64.wrapping_add(have, 32)
            } else {
                while have <= 55 && p > lo {
                    p = size.wrapping_sub(p, 1)
                    acc = acc << 8 | u64(blk[p])
                    have = u64.wrapping_add(have, 8)
                }
            }
        }
        var nb = eo & 0xFF
        if have < nb {
            code = run_short
            break
        }
        var ofv = size((eo >> 32) + ((acc >> (u64.wrapping_sub(have, nb) & 63)) & u64.wrapping_sub(u64(1) << (nb & 63), 1)))
        have = u64.wrapping_sub(have, nb)
        // Match length and literal length bits, at most 16 each.
        if have <= 31 {
            if p >= lo + 4 {
                acc = acc << 32 | u64(binary.u32_le(blk, size.wrapping_sub(p, 4)))
                p = size.wrapping_sub(p, 4)
                have = u64.wrapping_add(have, 32)
            } else {
                while have <= 55 && p > lo {
                    p = size.wrapping_sub(p, 1)
                    acc = acc << 8 | u64(blk[p])
                    have = u64.wrapping_add(have, 8)
                }
            }
        }
        nb = em & 0xFF
        let lb = el & 0xFF
        if have < nb + lb {
            code = run_short
            break
        }
        let mlen = size((em >> 32) + ((acc >> (u64.wrapping_sub(have, nb) & 63)) & u64.wrapping_sub(u64(1) << (nb & 63), 1)))
        have = u64.wrapping_sub(have, nb)
        var llen = size((el >> 32) + ((acc >> (u64.wrapping_sub(have, lb) & 63)) & u64.wrapping_sub(u64(1) << (lb & 63), 1)))
        have = u64.wrapping_sub(have, lb)
        if n + 1 < nseq {
            // The three next states, at most 26 bits.
            if have <= 31 {
                if p >= lo + 4 {
                    acc = acc << 32 | u64(binary.u32_le(blk, size.wrapping_sub(p, 4)))
                    p = size.wrapping_sub(p, 4)
                    have = u64.wrapping_add(have, 32)
                } else {
                    while have <= 55 && p > lo {
                        p = size.wrapping_sub(p, 1)
                        acc = acc << 8 | u64(blk[p])
                        have = u64.wrapping_add(have, 8)
                    }
                }
            }
            let bl = (el >> 8) & 0xFF
            let bm = (em >> 8) & 0xFF
            let bo = (eo >> 8) & 0xFF
            if have < bl + bm + bo {
                code = run_short
                break
            }
            sl = size(((el >> 16) & 0xFFFF) + ((acc >> (u64.wrapping_sub(have, bl) & 63)) & u64.wrapping_sub(u64(1) << (bl & 63), 1)))
            have = u64.wrapping_sub(have, bl)
            sm = size(((em >> 16) & 0xFFFF) + ((acc >> (u64.wrapping_sub(have, bm) & 63)) & u64.wrapping_sub(u64(1) << (bm & 63), 1)))
            have = u64.wrapping_sub(have, bm)
            so = size(((eo >> 16) & 0xFFFF) + ((acc >> (u64.wrapping_sub(have, bo) & 63)) & u64.wrapping_sub(u64(1) << (bo & 63), 1)))
            have = u64.wrapping_sub(have, bo)
        }
        // An offset value above 3 is an offset; the first three name
        // the offsets used last, shifted by one after no literals.
        var offset: size = 0
        if ofv > 3 {
            offset = ofv - 3
            rep3 = rep2
            rep2 = rep1
            rep1 = offset
        } else {
            if llen == 0 { ofv += 1 }
            if ofv == 1 {
                offset = rep1
            } else {
                offset = if ofv == 2 { rep2 } else if ofv == 3 { rep3 } else { rep1 - 1 }
                if offset == 0 {
                    code = run_zero
                    break
                }
                if ofv != 2 { rep3 = rep2 }
                rep2 = rep1
                rep1 = offset
            }
        }
        if llen > nlits - lp {
            code = run_literals
            break
        }
        made += llen + mlen
        if made > 131072 {
            code = run_large
            break
        }
        if llen > 0 {
            out.push(lits[lp..lp + llen])
            lp += llen
        }
        let fill = out.len()
        if offset > fill - floor {
            code = run_reach
            break
        }
        // A match that reaches into what it writes repeats it.
        out.copy_within(fill - offset, mlen)
    }
    if code != run_ok { return (code, rep1, rep2, rep3) }
    if have != 0 || p != lo { return (run_left, rep1, rep2, rep3) }
    if made + (nlits - lp) > 131072 { return (run_large, rep1, rep2, rep3) }
    out.push(lits[lp..])
    return (run_ok, rep1, rep2, rep3)
}

// block decodes one compressed block onto out, where matches reach
// back to the offset floor at the oldest.
fn block(t: inout Tables, out: inout strbuf, floor: size, blk: string, at: size) -> Result[(), Error] {
    let end = blk.len()
    let (lits, lit_end) = literals(&t, blk, end, at)?
    var q = lit_end
    if q >= end { return corrupt(at, "a compressed block without sequences") }
    var nseq = size(blk[q])
    q += 1
    if nseq >= 128 {
        if nseq == 255 {
            if end - q < 2 { return corrupt(at, "the sequence count is cut short") }
            nseq = size(blk[q]) + (size(blk[q + 1]) << 8) + 0x7F00
            q += 2
        } else {
            if end - q < 1 { return corrupt(at, "the sequence count is cut short") }
            nseq = ((nseq - 128) << 8) + size(blk[q])
            q += 1
        }
    }
    // A count of zero, in one byte or two, ends the block there.
    if nseq == 0 {
        if q != end { return corrupt(at, "bytes after a block without sequences") }
        if lits.len() > block_max { return corrupt(at, "a block of more than 128 KiB") }
        out.push(lits)
        return Ok(())
    }
    if q >= end { return corrupt(at, "the sequence modes are missing") }
    let modes = size(blk[q])
    q += 1
    if modes & 3 != 0 { return corrupt(at, "reserved bits in the sequence modes") }
    q += set_table(&t, kind_ll, modes >> 6, blk, q, end, at)?
    q += set_table(&t, kind_of, (modes >> 4) & 3, blk, q, end, at)?
    q += set_table(&t, kind_ml, (modes >> 2) & 3, blk, q, end, at)?
    if q >= end || blk[end - 1] == 0 { return corrupt(at, "the sequence bits are missing") }
    // Room for the most a block decodes to, so that the copies in
    // run find it there.
    out.reserve(block_max + 64)
    let (code, r1, r2, r3) = run(&out, floor, blk, q, lits, t.ll, t.of, t.ml, t.ll_log, t.of_log, t.ml_log, nseq, t.rep1, t.rep2, t.rep3)
    if code != run_ok { return corrupt(at, run_message(code)) }
    t.rep1 = r1
    t.rep2 = r2
    t.rep3 = r3
    return Ok(())
}

/// A dictionary for decompression: content that matches may reach
/// into before the first byte of a frame, and, in a dictionary made by
/// `zstd --train`, the entropy tables and repeat offsets a frame
/// starts with.
pub struct Dict {
    /// The id frames name it by; 0 for a dictionary of raw content,
    /// which any frame may use.
    pub id: u32
    content: string
    start: Tables
    formatted: bool
}

/// No dictionary: what decompress_with takes when there is none.
pub fn no_dict() -> Dict {
    return Dict{ id: 0, content: "", start: tables(), formatted: false }
}

/// Reads a dictionary. One that starts with the dictionary magic
/// number (0xEC30A437) has an id, entropy tables and content, and
/// Corrupt says what is wrong with them; anything else is content as
/// it is.
pub fn dict(data: string) -> Result[Dict, Error] {
    if data.len() < 8 || !strings.starts_with(data, "\x37\xa4\x30\xec") {
        return Ok(Dict{ id: 0, content: data.copy(), start: tables(), formatted: false })
    }
    var t = tables()
    let end = data.len()
    let id = u32(data[4]) | u32(data[5]) << 8 | u32(data[6]) << 16 | u32(data[7]) << 24
    var q: size = 8
    q += read_huf(&t, data, q, end) or return corrupt(q, "the dictionary's Huffman table is bad")
    for kind in [kind_of, kind_ml, kind_ll] {
        let max_sym: size = if kind == kind_ll { 35 } else if kind == kind_of { 31 } else { 52 }
        let (norm, log, used) = read_ncount(data, q, end, max_sym, if kind == kind_of { 8 } else { 9 }) or return corrupt(q, "a table of the dictionary is bad")
        let fse = build_fse(norm, log) or return corrupt(q, "a table of the dictionary is bad")
        let tab = seq_table(fse, kind) or return corrupt(q, "a table of the dictionary is bad")
        if kind == kind_ll {
            t.ll = tab
            t.ll_log = log
            t.ll_ok = true
        } else if kind == kind_of {
            t.of = tab
            t.of_log = log
            t.of_ok = true
        } else {
            t.ml = tab
            t.ml_log = log
            t.ml_ok = true
        }
        q += used
    }
    if end - q < 12 { return corrupt(q, "the dictionary ends before its repeat offsets") }
    let content = data[q + 12..]
    var reps = [3]size{}
    for i in 0..size(3) {
        let at = q + 4 * i
        reps[i] = size(data[at]) | size(data[at + 1]) << 8 | size(data[at + 2]) << 16 | size(data[at + 3]) << 24
        if reps[i] == 0 || reps[i] > content.len() { return corrupt(at, "a repeat offset of the dictionary reaches outside it") }
    }
    t.rep1 = reps[0]
    t.rep2 = reps[1]
    t.rep3 = reps[2]
    return Ok(Dict{ id: id, content: content.copy(), start: t, formatted: true })
}

// What a frame header says.
struct Frame {
    /// The length of the header, magic number included.
    len: size
    window: size
    has_size: bool
    content: size
    checksum: bool
    dict_id: u32
}

// frame_header parses the header at data[at..]; None when data ends
// inside it.
fn frame_header(data: string, at: size) -> Result[Option[Frame], Error] {
    let n = data.len() - at
    if n < 5 { return Ok(None) }
    let d = size(data[at + 4])
    if d & 8 != 0 { return corrupt(at + 4, "a reserved bit in the frame header") }
    let single = d & 32 != 0
    let id_len: size = if d & 3 == 3 { 4 } else { d & 3 }
    let size_flag = d >> 6
    let size_len: size = if size_flag == 0 { if single { 1 } else { 0 } } else { size(1) << size_flag }
    let len = 5 + (if single { 0 } else { 1 }) + id_len + size_len
    if n < len { return Ok(None) }
    var q = at + 5
    var window: size = 0
    if !single {
        let w = size(data[q])
        q += 1
        let base = size(1) << (10 + (w >> 3))
        window = base + base / 8 * (w & 7)
    }
    var id: u32 = 0
    for i in 0..id_len { id |= u32(data[q + i]) << (8 * u32(i)) }
    q += id_len
    var content: u64 = 0
    for i in 0..size_len { content |= u64(data[q + i]) << (8 * u64(i)) }
    if size_len == 2 { content += 256 }
    if single { window = size(content) }
    return Ok(Some(Frame{ len: len, window: window, has_size: size_len > 0, content: size(content), checksum: d & 4 != 0, dict_id: id }))
}

// skippable is the length of the skippable frame at data[at..], which
// has at least eight bytes; None when it is not one.
fn skippable(data: string, at: size) -> Option[size] {
    if data[at] & 0xF0 != 0x50 || data[at + 1] != 0x2A || data[at + 2] != 0x4D || data[at + 3] != 0x18 { return None }
    return Some(size(data[at + 4]) | size(data[at + 5]) << 8 | size(data[at + 6]) << 16 | size(data[at + 7]) << 24)
}

fn is_frame(data: string, at: size) -> bool {
    return data[at] == 0x28 && data[at + 1] == 0xB5 && data[at + 2] == 0x2F && data[at + 3] == 0xFD
}

/// Decompresses data: every frame in it, one after another, skippable
/// frames passed over, each frame's checksum and length verified when
/// it records them. Anything that is not a frame is an error. The
/// output is limited to default_max_output bytes and each frame's
/// window to default_window_max.
pub fn decompress(data: string) -> Result[string, Error] {
    return decompress_with(data, default_max_output, default_window_max, no_dict())
}

/// decompress with a limit of max bytes of output in all.
pub fn decompress_max(data: string, max: size) -> Result[string, Error] {
    return decompress_with(data, max, default_window_max, no_dict())
}

/// decompress with every knob: at most max bytes of output, frames
/// refused when they declare a window over window_max, and a
/// dictionary (no_dict() for none) for the frames that name it or
/// name none. The frames are decoded into one buffer, which becomes
/// the string returned: nothing else of that size is held, unless a
/// dictionary is given, whose frames are decoded behind a copy of it
/// and then moved.
pub fn decompress_with(data: string, max: size, window_max: size, d: Dict) -> Result[string, Error] {
    var out = strbuf()
    var sums = List[Span]()
    var at: size = 0
    let n = data.len()
    if n == 0 { return Err(Error.Truncated(at: 0, frame: 1)) }
    let prefix = d.content.len()
    var frame: size = 0
    while at < n {
        frame += 1
        if n - at < 4 { return Err(Error.Truncated(at: n, frame: frame)) }
        if !is_frame(data, at) {
            if n - at < 8 {
                if data[at] & 0xF0 == 0x50 { return Err(Error.Truncated(at: n, frame: frame)) }
                return corrupt(at, "not a zstd frame")
            }
            let len = skippable(data, at) or return corrupt(at, "not a zstd frame")
            if len > n - at - 8 { return Err(Error.Truncated(at: n, frame: frame)) }
            at += 8 + len
            continue
        }
        let f = frame_header(data, at)? or return Err(Error.Truncated(at: n, frame: frame))
        if f.window > window_max { return Err(Error.Window(need: f.window, limit: window_max)) }
        if f.dict_id != 0 && f.dict_id != d.id { return Err(Error.Dictionary(id: f.dict_id)) }
        let total = out.len()
        if f.has_size && f.content > max - total { return Err(Error.TooLarge(limit: max)) }
        at += f.len
        var t = if d.formatted { d.start.copy() } else { tables() }
        // Without a dictionary the frame is decoded where its content
        // goes, and reaches back to its own first byte at the oldest.
        // With one it is decoded apart, behind the dictionary's
        // content, where matches find it.
        var apart = strbuf()
        if prefix > 0 { apart.push(d.content) }
        let floor = if prefix > 0 { 0 } else { total }
        let biggest = if f.window < block_max { f.window } else { block_max }
        var so_far: size = 0
        loop {
            if n - at < 3 { return Err(Error.Truncated(at: n, frame: frame)) }
            let head = size(data[at]) | size(data[at + 1]) << 8 | size(data[at + 2]) << 16
            let len = head >> 3
            let kind = (head >> 1) & 3
            let here = at
            at += 3
            if kind == 3 { return corrupt(here, "a reserved block type") }
            if len > biggest { return corrupt(here, "a block larger than the frame allows") }
            if kind == 1 {
                if n - at < 1 { return Err(Error.Truncated(at: n, frame: frame)) }
                if len > max - total || so_far > max - total - len { return Err(Error.TooLarge(limit: max)) }
                if prefix > 0 { apart.push_repeat(data[at], len) } else { out.push_repeat(data[at], len) }
                at += 1
            } else {
                if n - at < len { return Err(Error.Truncated(at: n, frame: frame)) }
                if kind == 0 {
                    if prefix > 0 { apart.push(data[at..at + len]) } else { out.push(data[at..at + len]) }
                } else if prefix > 0 {
                    block(&t, &apart, floor, data[at..at + len], here)?
                } else {
                    block(&t, &out, floor, data[at..at + len], here)?
                }
                at += len
            }
            so_far = if prefix > 0 { apart.len() - prefix } else { out.len() - total }
            if so_far > max - total { return Err(Error.TooLarge(limit: max)) }
            if head & 1 != 0 { break }
        }
        if f.has_size && so_far != f.content { return corrupt(at, f"the frame holds {so_far} bytes and announces {f.content}") }
        if prefix > 0 {
            let all = apart.into_string()
            out.push(all[prefix..])
        }
        if f.checksum {
            if n - at < 4 { return Err(Error.Truncated(at: n, frame: frame)) }
            sums.push(Span{ from: total, to: total + so_far, sum: binary.u32_le(data, at) })
            at += 4
        }
    }
    // The checksums are taken over the string, which costs no copy.
    let all = out.into_string()
    for f in sums {
        if u32.truncate(xxhash.sum64(all[f.from..f.to], 0)) != f.sum { return Err(Error.Checksum) }
    }
    return Ok(all)
}

// The content of one frame within the output of decompress, and the
// checksum the frame carries for it.
struct Span {
    from: size
    to: size
    sum: u32
}

// How much a Reader asks its source for at a time.
let chunk: size = 16384

let at_frame: int = 0
let at_block: int = 1
let at_sum: int = 2
let at_end: int = 3

/// Zstandard data read through an io.Reader and decompressed as it is
/// read. It is an io.Reader itself. Frames one after another read as
/// their contents joined. It holds the window of the frame being
/// read and up to as much again (8 MiB at most) decoded since the
/// window was last moved down, one block of input, and what has been
/// decoded and not read yet, which is at most a block.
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
    t: Tables
    d: Dict
    window_max: size
    /// The decoded bytes matches may still reach, and `base`, how
    /// many bytes of output came before them and have been let go.
    win: strbuf
    base: size
    /// The position of the first byte a match may reach, and of the
    /// first byte not yet moved to ready.
    floor: size
    given: size
    produced: size
    sum: xxhash.Hasher64
    /// Decoded and not yet returned, from the piece at ready_at on.
    ready: List[string]
    ready_at: size
    frames: size
    why: string
}

/// Reads Zstandard data from r, with the default window limit and no
/// dictionary.
pub fn reader[R: io.Reader](r: own R) -> Reader[R] {
    return reader_with(r, default_window_max, no_dict())
}

/// reader with a window limit and a dictionary (no_dict() for none).
pub fn reader_with[R: io.Reader](r: own R, window_max: size, d: Dict) -> Reader[R] {
    return Reader[R]{ src: r, src_ended: false, buf: "", pos: 0, taken: 0, skip: 0, state: at_frame, frame: Frame{ len: 0, window: 0, has_size: false, content: 0, checksum: false, dict_id: 0 }, t: tables(), d: d.copy(), window_max: window_max, win: strbuf(), base: 0, floor: 0, given: 0, produced: 0, sum: xxhash.new64(0), ready: List[string](), ready_at: 0, frames: 0, why: "" }
}

// more reads from the source behind what is unread; false at its end.
fn (r: inout Reader[R]) more() -> Result[bool, Error] {
    if r.src_ended { return Ok(false) }
    let piece = r.src.read(chunk)?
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
    return r.base + r.win.len()
}

// collect moves the decoded bytes not yet handed out to ready, and
// lets go of the window further back than the frame can reach. The
// window is moved down only once it holds as much again as the frame
// reaches, between 256 KiB and 8 MiB, so the moving stays a fraction
// of the decoding.
fn (r: inout Reader[R]) collect() {
    let total = r.total()
    if r.given < total {
        let piece = r.win.substring(r.given - r.base, r.win.len())
        r.given = total
        if r.frame.checksum { r.sum.update(piece) }
        r.ready.push(piece)
    }
    let keep = r.frame.window
    let slack: size = if keep < 262144 { 262144 } else if keep > 8388608 { 8388608 } else { keep }
    if r.win.len() > keep && r.win.len() - keep > slack {
        let drop = r.win.len() - keep
        r.win.remove_front(drop)
        r.base += drop
    }
}

// truncated is the error of an input that ends where it is: every byte
// the source gave has been read into buf by then. A skippable frame is
// counted when its header is read, any other when it ends.
fn (r: Reader[R]) truncated() -> Error {
    return Error.Truncated(at: r.taken + r.buf.len(), frame: if r.skip > 0 { r.frames } else { r.frames + 1 })
}

// step decodes the next thing in the input: a frame header, a block,
// a checksum; or, when the input read so far does not hold it whole,
// hands out what is decoded and then reads more.
fn (r: inout Reader[R]) step() -> Result[(), Error] {
    let have = r.buf.len() - r.pos
    let here = r.taken + r.pos
    if r.skip > 0 {
        let n = if have < r.skip { have } else { r.skip }
        r.pos += n
        r.skip -= n
        if r.skip > 0 && !r.more()? { return Err(r.truncated()) }
        return Ok(())
    }
    if r.state == at_frame {
        if have == 0 && r.src_ended {
            if r.frames == 0 { return Err(r.truncated()) }
            r.state = at_end
            return Ok(())
        }
        if have >= 8 && !is_frame(r.buf, r.pos) {
            r.skip = skippable(r.buf, r.pos) or return corrupt(here, "not a zstd frame")
            r.pos += 8
            r.frames += 1
            return Ok(())
        }
        if have >= 5 && !is_frame(r.buf, r.pos) && r.buf[r.pos] & 0xF0 != 0x50 { return corrupt(here, "not a zstd frame") }
        if have >= 5 {
            if let Some(f) = frame_header(r.buf, r.pos)? {
                if f.window > r.window_max { return Err(Error.Window(need: f.window, limit: r.window_max)) }
                if f.dict_id != 0 && f.dict_id != r.d.id { return Err(Error.Dictionary(id: f.dict_id)) }
                r.pos += f.len
                r.frame = f
                r.t = if r.d.formatted { r.d.start.copy() } else { tables() }
                // What the last frame left is not history; the
                // dictionary's content is, and is not output.
                r.base += r.win.len()
                r.win.truncate(0)
                r.floor = r.total()
                r.win.push(r.d.content)
                r.given = r.total()
                r.produced = 0
                r.sum = xxhash.new64(0)
                r.state = at_block
                return Ok(())
            }
        }
    } else if r.state == at_block {
        if have >= 3 {
            let head = size(r.buf[r.pos]) | size(r.buf[r.pos + 1]) << 8 | size(r.buf[r.pos + 2]) << 16
            let len = head >> 3
            let kind = (head >> 1) & 3
            let biggest = if r.frame.window < block_max { r.frame.window } else { block_max }
            if kind == 3 { return corrupt(here, "a reserved block type") }
            if len > biggest { return corrupt(here, "a block larger than the frame allows") }
            let body = if kind == 1 { 1 } else { len }
            if have >= 3 + body {
                let data = r.buf[r.pos + 3..r.pos + 3 + body].copy()
                let before = r.total()
                if kind == 0 {
                    r.win.push(data)
                } else if kind == 1 {
                    r.win.push_repeat(data[0], len)
                } else {
                    // Nothing older than the window still held can be
                    // reached, whatever the frame's first byte was.
                    block(&r.t, &r.win, if r.floor > r.base { r.floor - r.base } else { 0 }, data, here)?
                }
                r.produced += r.total() - before
                r.pos += 3 + body
                if head & 1 == 0 {
                    r.collect()
                    return Ok(())
                }
                if r.frame.has_size && r.produced != r.frame.content { return corrupt(here, f"the frame holds {r.produced} bytes and announces {r.frame.content}") }
                r.collect()
                if r.frame.checksum {
                    r.state = at_sum
                } else {
                    r.state = at_frame
                    r.frames += 1
                }
                return Ok(())
            }
        }
    } else if have >= 4 {
        let want = u32(r.buf[r.pos]) | u32(r.buf[r.pos + 1]) << 8 | u32(r.buf[r.pos + 2]) << 16 | u32(r.buf[r.pos + 3]) << 24
        if u32.truncate(r.sum.sum()) != want { return Err(Error.Checksum) }
        r.pos += 4
        r.frames += 1
        r.state = at_frame
        return Ok(())
    }
    // More input is needed. What is already decoded goes out first:
    // the source may not have more for a long time.
    if r.given < r.total() {
        r.collect()
        return Ok(())
    }
    if !r.more()? && !(r.state == at_frame && r.buf.len() - r.pos == 0) { return Err(r.truncated()) }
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
