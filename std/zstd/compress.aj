// Compression. The frames written here are plain Zstandard: any
// decoder reads them. The machine that writes them is simpler than
// the reference's. Matches come from one hash table at level 1, from
// two at levels 2 and 3, one of them over eight bytes, and from hash
// chains searched lazily from level 4 up; literals are
// Huffman-coded; the three sequence codes use the predefined tables,
// a table built for the block, or a single repeated code, whichever
// costs least. Every frame carries a content checksum. Levels run
// from 1 to 9, and the result is about what the reference makes at
// its levels 1 to 3, more slowly.
//
// A compressor holds the window (512 KiB at level 1, 2 MiB at level 3,
// 8 MiB at level 9), tables of four bytes for each position of it at
// most, and the block in hand.
import "io"
import "strings"
import "xxhash"

/// The level compress uses for a level outside 1..9.
pub let default_level: int = 3

// A bit stream written forward, lowest bit first, which a decoder
// reads from its end.
struct BitW {
    sb: strbuf
    acc: u64
    n: u64
}

fn bitw() -> BitW {
    return BitW{ sb: strbuf(), acc: 0, n: 0 }
}

// add appends the low `bits` bits of v, at most 56.
fn (w: inout BitW) add(v: u64, bits: u64) {
    w.acc |= (v & ((u64(1) << bits) - 1)) << w.n
    w.n += bits
    while w.n >= 8 {
        w.sb.push_byte(u8.truncate(w.acc))
        w.acc >>= 8
        w.n -= 8
    }
}

// finish closes the stream with the bit that marks its end.
fn (w: own BitW) finish() -> string {
    var last = w
    last.add(1, 1)
    let BitW{ sb, acc, n } = last
    var out = sb
    if n > 0 { out.push_byte(u8.truncate(acc)) }
    return out.into_string()
}

// An FSE table for encoding: the states in the order their symbols
// claim them, and for each symbol how many bits a state gives up and
// where its next state is found.
struct CTable {
    log: u64
    next: List[u16]
    bits: List[u32]
    find: List[int]
}

// spread assigns each of the 1 << log states its symbol, as the
// format lays a distribution out; None when the counts do not fill
// the table.
fn spread(norm: []int, log: u64) -> Option[List[u32]] {
    let n = size(1) << log
    var cells = List[u32]()
    for _ in 0..n { cells.push(0) }
    var low: size = 0
    for s in 0..norm.len() {
        if norm[s] == -1 {
            if low >= n { return None }
            cells[n - 1 - low] = u32(s)
            low += 1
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
            cells[pos] = u32(s)
            pos = (pos + step) & (n - 1)
            while pos >= n - low { pos = (pos + step) & (n - 1) }
        }
    }
    if pos != 0 || placed != n { return None }
    return Some(cells)
}

fn ctable(norm: []int, log: u64) -> CTable {
    let n = size(1) << log
    let cells = spread(norm, log) or panic("zstd: a distribution that does not fill its table")
    var cumul = List[size]()
    var acc: size = 0
    for s in 0..norm.len() {
        cumul.push(acc)
        acc += if norm[s] == -1 { 1 } else { size(norm[s]) }
    }
    var next = List[u16]()
    for _ in 0..n { next.push(0) }
    for u in 0..n {
        let s = size(cells[u])
        next[cumul[s]] = u16(n + u)
        cumul[s] += 1
    }
    var bits = List[u32]()
    var find = List[int]()
    var total = 0
    for s in 0..norm.len() {
        let c = norm[s]
        if c == 0 {
            bits.push((u32(log + 1) << 16) - u32(n))
            find.push(0)
        } else if c == -1 || c == 1 {
            bits.push((u32(log) << 16) - u32(n))
            find.push(total - 1)
            total += 1
        } else {
            let most = log - highbit(u64(c - 1))
            bits.push((u32(most) << 16) - (u32(c) << u32(most)))
            find.push(total - c)
            total += c
        }
    }
    return CTable{ log: log, next: next, bits: bits, find: find }
}

// first is the state a stream starts in when sym is its last symbol.
fn (t: CTable) first(sym: size) -> u32 {
    let nb = (t.bits[sym] + 32768) >> 16
    let value = (nb << 16) - t.bits[sym]
    return u32(t.next[size(int(value >> nb) + t.find[sym])])
}

// put encodes sym from state: the bits the state gives up go to w, and
// the result is the next state.
fn (t: CTable) put(w: inout BitW, state: u32, sym: size) -> u32 {
    let nb = (state + t.bits[sym]) >> 16
    w.add(u64(state), u64(nb))
    return u32(t.next[size(int(state >> nb) + t.find[sym])])
}

// log2_256 is 256 times the base-2 logarithm of a nonzero x, a little
// low between powers of two.
fn log2_256(x: u64) -> u64 {
    let hb = highbit(x)
    return hb * 256 + ((x << 8) >> hb) - 256
}

// normalize scales counts to sum to 1 << log, every symbol that
// occurs keeping at least one.
fn normalize(count: []u32, total: u64, log: u64) -> List[int] {
    let n = int(size(1) << log)
    var norm = List[int]()
    var used = 0
    var largest: size = 0
    for s in 0..count.len() {
        var v = 0
        if count[s] > 0 {
            v = int((u64(count[s]) * u64(n) + total / 2) / total)
            if v == 0 { v = 1 }
            if count[s] > count[largest] { largest = s }
        }
        norm.push(v)
        used += v
    }
    // The rounding is settled on the most frequent symbols.
    while used != n {
        var big: size = largest
        for s in 0..norm.len() {
            if norm[s] > norm[big] { big = s }
        }
        if used < n {
            norm[big] += n - used
            used = n
        } else {
            let take = if used - n < norm[big] - 1 { used - n } else { norm[big] - 1 }
            norm[big] -= take
            used -= take
        }
    }
    return norm
}

// write_ncount is the table description read_ncount reads, for a
// distribution without "less than one" counts.
fn write_ncount(norm: List[int], log: u64) -> string {
    var w = bitw()
    w.add(log - 5, 4)
    var remaining = (1 << int(log)) + 1
    var threshold = 1 << int(log)
    var nb = log + 1
    var s: size = 0
    var prev0 = false
    while remaining > 1 {
        if prev0 {
            var start = s
            while norm[s] == 0 { s += 1 }
            while s >= start + 3 {
                w.add(3, 2)
                start += 3
            }
            w.add(u64(s - start), 2)
        }
        var count = norm[s]
        s += 1
        let max = (2 * threshold - 1) - remaining
        remaining -= count
        count += 1
        if count >= threshold { count += max }
        w.add(u64(count), if count < max { nb - 1 } else { nb })
        prev0 = count == 1
        while remaining < threshold {
            nb -= 1
            threshold >>= 1
        }
    }
    let BitW{ sb, acc, n } = w
    var out = sb
    if n > 0 { out.push_byte(u8.truncate(acc)) }
    return out.into_string()
}

// table_log is the accuracy an FSE table gets for n symbols of an
// alphabet whose highest symbol is top.
fn table_log(most: u64, n: size, top: size) -> u64 {
    var log = most
    if n > 4 && highbit(u64(n - 1)) - 2 < log { log = highbit(u64(n - 1)) - 2 }
    let floor_a = highbit(u64(n)) + 1
    let floor_b = highbit(u64(top)) + 2
    let floor = if floor_a < floor_b { floor_a } else { floor_b }
    if floor > log { log = floor }
    if log < 5 { log = 5 }
    if log > most { log = most }
    return log
}

// huf_code_lengths gives each byte that occurs a code length of at
// most 11 bits, the lengths forming a complete prefix code. At least
// two bytes occur.
fn huf_code_lengths(freq: [256]u32) -> [256]u8 {
    var order = List[size]()
    for s in 0..size(256) {
        if freq[s] > 0 { order.push(s) }
    }
    order.sort(fn(a, b) { return freq[a] < freq[b] || (freq[a] == freq[b] && a < b) })
    let m = order.len()
    // Huffman's algorithm over the sorted leaves and a queue of the
    // nodes made so far, which come out in order too.
    var weight = List[u64]()
    var parent = List[size]()
    for i in 0..m {
        weight.push(u64(freq[order[i]]))
        parent.push(0)
    }
    var i: size = 0
    var j = m
    while weight.len() < 2 * m - 1 {
        let k = weight.len()
        var sum: u64 = 0
        for _ in 0..2 {
            var pick = j
            if i < m && (j >= k || weight[i] <= weight[j]) {
                pick = i
                i += 1
            } else {
                j += 1
            }
            sum += weight[pick]
            parent[pick] = k
        }
        weight.push(sum)
        parent.push(0)
    }
    var depth = List[u8]()
    for _ in 0..2 * m - 1 { depth.push(0) }
    var x = 2 * m - 2
    while x > 0 {
        x -= 1
        let d = depth[parent[x]]
        depth[x] = if d < 60 { d + 1 } else { d }
    }
    // Lengths over 11 are cut to 11, which over-fills the code; the
    // rarest symbols are lengthened until it fits, and what that
    // leaves free goes to the most frequent symbol that can take it.
    let cap: u64 = 11
    var total: u64 = 0
    for k in 0..m {
        if u64(depth[k]) > cap { depth[k] = u8(cap) }
        total += u64(1) << (cap - u64(depth[k]))
    }
    let full = u64(1) << cap
    while total > full {
        for k in 0..m {
            if u64(depth[k]) < cap {
                depth[k] += 1
                total -= u64(1) << (cap - u64(depth[k]))
                break
            }
        }
    }
    while total < full {
        var k = m
        while k > 0 {
            k -= 1
            let gain = u64(1) << (cap - u64(depth[k]))
            if depth[k] > 1 && gain <= full - total {
                depth[k] -= 1
                total += gain
                break
            }
        }
    }
    var lens = [256]u8{}
    for k in 0..m { lens[order[k]] = depth[k] }
    return lens
}

// huf_encode writes the bytes of s[from..to) as one Huffman stream.
fn huf_encode(out: inout strbuf, s: string, from: size, to: size, code: [256]u16, len: [256]u8) {
    var acc: u64 = 0
    var n: u64 = 0
    // The decoder reads backwards, so the last byte is written first.
    var i = to
    while i > from {
        i -= 1
        let b = size(s[i])
        acc |= u64(code[b]) << n
        n += u64(len[b])
        if n >= 32 {
            out.push_byte(u8.truncate(acc))
            out.push_byte(u8.truncate(acc >> 8))
            out.push_byte(u8.truncate(acc >> 16))
            out.push_byte(u8.truncate(acc >> 24))
            acc >>= 32
            n -= 32
        }
    }
    acc |= u64(1) << n
    n += 1
    while n > 0 {
        out.push_byte(u8.truncate(acc))
        acc >>= 8
        n = if n > 8 { n - 8 } else { 0 }
    }
}

// huf_weights describes a Huffman code: the weights of all bytes but
// the last that occurs, FSE-coded when that is smaller and four bits
// each otherwise. None when the code cannot be described.
fn huf_weights(weights: List[u8]) -> Option[string] {
    let n = weights.len()
    var packed = ""
    if n >= 2 {
        var count = [13]u32{}
        var top: size = 0
        var most: u32 = 0
        for w in weights {
            count[size(w)] += 1
            if size(w) > top { top = size(w) }
            if count[size(w)] > most { most = count[size(w)] }
        }
        if most < u32(n) && most > 1 {
            let log = table_log(6, n, top)
            let norm = normalize(count[..top + 1], u64(n), log)
            let ct = ctable(norm, log)
            var w = bitw()
            var s1: u32 = 0
            var s2: u32 = 0
            var i = n
            if n % 2 == 1 {
                s1 = ct.first(size(weights[n - 1]))
                s2 = ct.first(size(weights[n - 2]))
                s1 = ct.put(&w, s1, size(weights[n - 3]))
                i = n - 3
            } else {
                s2 = ct.first(size(weights[n - 1]))
                s1 = ct.first(size(weights[n - 2]))
                i = n - 2
            }
            while i > 0 {
                s2 = ct.put(&w, s2, size(weights[i - 1]))
                s1 = ct.put(&w, s1, size(weights[i - 2]))
                i -= 2
            }
            w.add(u64(s2), log)
            w.add(u64(s1), log)
            packed = write_ncount(norm, log) + w.finish()
        }
    }
    if packed.len() > 0 && packed.len() < 128 && (n > 128 || packed.len() < (n + 1) / 2) {
        var sb = strbuf()
        sb.push_byte(u8(packed.len()))
        sb.push(packed)
        return Some(sb.into_string())
    }
    if n > 128 { return None }
    var sb = strbuf()
    sb.push_byte(u8(127 + n))
    var i: size = 0
    while i < n {
        sb.push_byte(weights[i] << 4 | (if i + 1 < n { weights[i + 1] } else { 0 }))
        i += 2
    }
    return Some(sb.into_string())
}

// push_literals writes the literals section: Huffman-coded when that
// saves enough, one repeated byte, or as they are.
fn push_literals(out: inout strbuf, lits: string) {
    let n = lits.len()
    var freq = [256]u32{}
    for i in 0..n { freq[size(lits[i])] += 1 }
    var distinct: size = 0
    var last: size = 0
    for s in 0..size(256) {
        if freq[s] > 0 {
            distinct += 1
            last = s
        }
    }
    if n > 0 && distinct == 1 {
        // One byte, repeated.
        if n < 32 {
            out.push_byte(u8(1 | n << 3))
        } else if n < 4096 {
            out.push_byte(u8.truncate(1 | 1 << 2 | (n & 15) << 4))
            out.push_byte(u8(n >> 4))
        } else {
            out.push_byte(u8.truncate(1 | 3 << 2 | (n & 15) << 4))
            out.push_byte(u8.truncate(n >> 4))
            out.push_byte(u8(n >> 12))
        }
        out.push_byte(lits[0])
        return
    }
    if n >= 64 {
        let lens = huf_code_lengths(freq)
        var longest: u8 = 0
        var bits: u64 = 0
        for s in 0..size(256) {
            if lens[s] > longest { longest = lens[s] }
            bits += u64(freq[s]) * u64(lens[s])
        }
        var weights = List[u8]()
        for s in 0..last { weights.push(if lens[s] == 0 { 0 } else { longest + 1 - lens[s] }) }
        if let Some(tree) = huf_weights(weights) {
            if size(bits / 8) + 6 + tree.len() + (n >> 6) + 2 < n {
                // Codes in the order the decoder lays its table out:
                // by weight, then by byte.
                var code = [256]u16{}
                var pos: u16 = 0
                for w in 1..size(longest) + 1 {
                    for s in 0..last + 1 {
                        if lens[s] != 0 && size(longest) + 1 - size(lens[s]) == w {
                            code[s] = pos >> u16(w - 1)
                            pos += u16(1) << u16(w - 1)
                        }
                    }
                }
                var body = strbuf()
                body.push(tree)
                let four = n >= 256
                if four {
                    let each = (n + 3) / 4
                    var streams = strbuf()
                    var mark = [4]size{}
                    for k in 0..size(4) {
                        let from = k * each
                        let to = if k == 3 { n } else { from + each }
                        huf_encode(&streams, lits, from, to, code, lens)
                        mark[k] = streams.len()
                    }
                    // Each of the first three lengths must fit 16 bits.
                    if mark[0] < 65536 && mark[1] - mark[0] < 65536 && mark[2] - mark[1] < 65536 {
                        body.push_byte(u8.truncate(mark[0]))
                        body.push_byte(u8.truncate(mark[0] >> 8))
                        body.push_byte(u8.truncate(mark[1] - mark[0]))
                        body.push_byte(u8.truncate((mark[1] - mark[0]) >> 8))
                        body.push_byte(u8.truncate(mark[2] - mark[1]))
                        body.push_byte(u8.truncate((mark[2] - mark[1]) >> 8))
                        body.push(streams.into_string())
                    }
                } else {
                    huf_encode(&body, lits, 0, n, code, lens)
                }
                let comp = body.len()
                if comp > tree.len() && comp + (n >> 6) + 2 < n {
                    if !four {
                        let v = 2 | n << 4 | comp << 14
                        out.push_byte(u8.truncate(v))
                        out.push_byte(u8.truncate(v >> 8))
                        out.push_byte(u8.truncate(v >> 16))
                    } else if n < 1024 && comp < 1024 {
                        let v = 2 | 1 << 2 | n << 4 | comp << 14
                        out.push_byte(u8.truncate(v))
                        out.push_byte(u8.truncate(v >> 8))
                        out.push_byte(u8.truncate(v >> 16))
                    } else if n < 16384 && comp < 16384 {
                        let v = 2 | 2 << 2 | n << 4 | comp << 18
                        out.push_byte(u8.truncate(v))
                        out.push_byte(u8.truncate(v >> 8))
                        out.push_byte(u8.truncate(v >> 16))
                        out.push_byte(u8.truncate(v >> 24))
                    } else {
                        let v = 2 | 3 << 2 | n << 4 | comp << 22
                        out.push_byte(u8.truncate(v))
                        out.push_byte(u8.truncate(v >> 8))
                        out.push_byte(u8.truncate(v >> 16))
                        out.push_byte(u8.truncate(v >> 24))
                        out.push_byte(u8.truncate(v >> 32))
                    }
                    out.push(body.into_string())
                    return
                }
            }
        }
    }
    if n < 32 {
        out.push_byte(u8(n << 3))
    } else if n < 4096 {
        out.push_byte(u8.truncate(1 << 2 | (n & 15) << 4))
        out.push_byte(u8(n >> 4))
    } else {
        out.push_byte(u8.truncate(3 << 2 | (n & 15) << 4))
        out.push_byte(u8.truncate(n >> 4))
        out.push_byte(u8(n >> 12))
    }
    out.push(lits)
}

// ll_code and ml_code are the codes of a literal length and of a
// match length.
fn ll_code(v: u64) -> size {
    if v < 16 { return size(v) }
    var c: size = 16
    while c < 35 && ll_base[c + 1] <= v { c += 1 }
    return c
}

fn ml_code(v: u64) -> size {
    if v < 35 { return size(v - 3) }
    var c: size = 32
    while c < 52 && ml_base[c + 1] <= v { c += 1 }
    return c
}

// cost is the bits, times 256, that coding the counted symbols takes
// under a distribution of accuracy log; None when a symbol that occurs
// has no share of it.
fn cost(count: []u32, norm: []int, log: u64) -> Option[u64] {
    var total: u64 = 0
    for s in 0..count.len() {
        if count[s] == 0 { continue }
        if s >= norm.len() || norm[s] == 0 { return None }
        let share = if norm[s] < 0 { 1 } else { u64(norm[s]) }
        total += u64(count[s]) * (log * 256 - log2_256(share))
    }
    return Some(total)
}

// The sequences of one block, as the match finder found them.
struct Seqs {
    lit: strbuf
    ll: List[u32]
    ml: List[u32]
    /// The offset as the format codes it: 1 to 3 for a repeat offset,
    /// the offset plus 3 otherwise.
    of: List[u32]
}

// pick_table chooses how one kind of code is sent for a block:
// predefined (0), one code repeated (1), or a table of its own (2),
// which it writes to head. The result is the mode and the table to
// encode with; a repeated code needs none.
fn pick_table(head: inout strbuf, codes: List[u8], alphabet: size, most: u64, preset: []int, preset_log: u64) -> (size, CTable) {
    var count = List[u32]()
    for _ in 0..alphabet { count.push(0) }
    var top: size = 0
    for c in codes {
        count[size(c)] += 1
        if size(c) > top { top = size(c) }
    }
    let n = codes.len()
    if count[top] == u32(n) {
        head.push_byte(u8(top))
        return (1, CTable{ log: 0, next: List[u16](), bits: List[u32](), find: List[int]() })
    }
    let fixed = cost(count, preset, preset_log)
    let log = table_log(most, n, top)
    let norm = normalize(count[..top + 1], u64(n), log)
    let desc = write_ncount(norm, log)
    let mine = (cost(count[..top + 1], norm, log) or 0) + u64(desc.len()) * 8 * 256
    if let Some(f) = fixed {
        if f <= mine { return (0, ctable(preset, preset_log)) }
    }
    head.push(desc)
    return (2, ctable(norm, log))
}

// push_sequences writes the sequences section.
fn push_sequences(out: inout strbuf, q: Seqs) {
    let n = q.ll.len()
    if n < 128 {
        out.push_byte(u8(n))
    } else if n < 0x7F00 {
        out.push_byte(u8(128 + (n >> 8)))
        out.push_byte(u8.truncate(n))
    } else {
        out.push_byte(255)
        out.push_byte(u8.truncate(n - 0x7F00))
        out.push_byte(u8.truncate((n - 0x7F00) >> 8))
    }
    if n == 0 { return }
    var llc = List[u8]()
    var mlc = List[u8]()
    var ofc = List[u8]()
    for i in 0..n {
        llc.push(u8(ll_code(u64(q.ll[i]))))
        mlc.push(u8(ml_code(u64(q.ml[i]))))
        ofc.push(u8(highbit(u64(q.of[i]))))
    }
    var head = strbuf()
    let (ll_mode, ll_t) = pick_table(&head, llc, 36, 9, ll_default, 6)
    let (of_mode, of_t) = pick_table(&head, ofc, 32, 8, of_default, 5)
    let (ml_mode, ml_t) = pick_table(&head, mlc, 53, 9, ml_default, 6)
    out.push_byte(u8(ll_mode << 6 | of_mode << 4 | ml_mode << 2))
    out.push(head.into_string())
    // The decoder reads the stream from its end, so the last sequence
    // is written first; a code sent as "one repeated" has no state.
    var w = bitw()
    let last = n - 1
    var sm: u32 = if ml_mode == 1 { 0 } else { ml_t.first(size(mlc[last])) }
    var so: u32 = if of_mode == 1 { 0 } else { of_t.first(size(ofc[last])) }
    var sl: u32 = if ll_mode == 1 { 0 } else { ll_t.first(size(llc[last])) }
    var i = n
    while i > 0 {
        i -= 1
        let lc = size(llc[i])
        let mc = size(mlc[i])
        let oc = size(ofc[i])
        if i != last {
            if of_mode != 1 { so = of_t.put(&w, so, oc) }
            if ml_mode != 1 { sm = ml_t.put(&w, sm, mc) }
            if ll_mode != 1 { sl = ll_t.put(&w, sl, lc) }
        }
        w.add(u64(q.ll[i]) - ll_base[lc], ll_extra[lc])
        w.add(u64(q.ml[i]) - ml_base[mc], ml_extra[mc])
        w.add(u64(q.of[i]) - (u64(1) << u64(oc)), u64(oc))
    }
    if ml_mode != 1 { w.add(u64(sm), ml_t.log) }
    if of_mode != 1 { w.add(u64(so), of_t.log) }
    if ll_mode != 1 { w.add(u64(sl), ll_t.log) }
    out.push(w.finish())
}

// A compressor: its settings, the window behind the data in hand, and
// the tables that find matches in it.
struct Comp {
    /// Hash chains are searched `depth` candidates deep; 0 is the
    /// single-table matcher of the fast levels.
    depth: size
    lazy: bool
    wlog: u64
    hlog: u64
    /// For each hash, the last position that had it, plus one, counted
    /// from `origin`; 0 for none.
    head: List[u32]
    /// For each position modulo the window, the one before it with the
    /// same hash.
    prev: List[u32]
    /// At levels 2 and 3, for each hash of eight bytes, the last position that
    /// had it, as in head.
    long: List[u32]
    /// How many bytes of input came before hist.
    origin: size
    hist: string
    rep1: size
    rep2: size
    rep3: size
    started: bool
    sum: xxhash.Hasher64
}

fn comp(level: int) -> Comp {
    let lv = if level < 1 || level > 9 { default_level } else { level }
    var c = Comp{ depth: 0, lazy: false, wlog: 19, hlog: 15, head: List[u32](), prev: List[u32](), long: List[u32](), origin: 0, hist: "", rep1: 1, rep2: 4, rep3: 8, started: false, sum: xxhash.new64(0) }
    if lv == 2 {
        c.wlog = 20
        c.hlog = 16
        for _ in 0..size(1) << c.hlog { c.long.push(0) }
    } else if lv == 3 {
        c.wlog = 21
        c.hlog = 17
        for _ in 0..size(1) << c.hlog { c.long.push(0) }
    } else if lv > 3 {
        c.lazy = true
        c.hlog = 17
        c.wlog = if lv < 6 { 21 } else if lv < 8 { 22 } else { 23 }
        c.depth = size(1) << size(lv - 2)
    }
    for _ in 0..size(1) << c.hlog { c.head.push(0) }
    if c.depth > 0 {
        for _ in 0..size(1) << c.wlog { c.prev.push(0) }
    }
    return c
}

// note records one sequence: the literals since the last one, then a
// match of `len` bytes `offset` back.
fn (c: inout Comp) note(q: inout Seqs, buf: string, anchor: size, at: size, len: size, offset: size) {
    let ll = at - anchor
    if ll > 0 { q.lit.push(buf[anchor..at]) }
    var v: size = offset + 3
    if ll > 0 {
        if offset == c.rep1 {
            v = 1
        } else if offset == c.rep2 {
            v = 2
        } else if offset == c.rep3 {
            v = 3
        }
    } else if offset == c.rep2 {
        v = 1
    } else if offset == c.rep3 {
        v = 2
    } else if offset == c.rep1 - 1 {
        v = 3
    }
    // The offsets used last, kept as a decoder keeps them.
    if v > 3 {
        c.rep3 = c.rep2
        c.rep2 = c.rep1
        c.rep1 = offset
    } else {
        let k = if ll == 0 { v + 1 } else { v }
        if k != 1 {
            if k != 2 { c.rep3 = c.rep2 }
            c.rep2 = c.rep1
            c.rep1 = offset
        }
    }
    q.ll.push(u32(ll))
    q.ml.push(u32(len))
    q.of.push(u32(v))
}

// run_length is how many bytes at a and at b are the same, b before
// to; a is before b.
fn run_length(buf: string, a: size, b: size, to: size) -> size {
    // No sum here can wrap: both indexes stay below the length of buf.
    var x = a
    var y = b
    while y < to && buf[x] == buf[y] {
        x = size.wrapping_add(x, 1)
        y = size.wrapping_add(y, 1)
    }
    return y - b
}

// scan finds the sequences of buf[from..to), one block, with matches
// reaching back to `low` at most. It returns where the last match
// ended: the bytes from there to `to` are the block's last literals.
fn (c: inout Comp) scan(q: inout Seqs, buf: string, low: size, from: size, to: size) -> size {
    var anchor = from
    if to - from < 8 { return anchor }
    let stop = to - 7
    let org = c.origin
    let shift = 32 - c.hlog
    let window = size(1) << c.wlog
    let wmask = window - 1
    var i = from
    if c.depth == 0 {
        let two = c.long.len() > 0
        let lshift = 64 - c.hlog
        while i < stop {
            // The offset used last, one byte on, is the cheapest match.
            let r1 = c.rep1
            var at = i + 1
            var cand: size = 0
            var found = false
            if at - low >= r1 {
                let r = at - r1
                let a = buf[r..r + 4]
                let b = buf[at..at + 4]
                if a[0] == b[0] && a[1] == b[1] && a[2] == b[2] && a[3] == b[3] {
                    cand = r
                    found = true
                }
            }
            let here = buf[i..i + 8]
            let v = u32(here[0]) | u32(here[1]) << 8 | u32(here[2]) << 16 | u32(here[3]) << 24
            let h = size(u32.wrapping_mul(v, 2654435761) >> u32(shift))
            let e = size(c.head[h])
            let mark = u32.truncate(org + i + 1)
            c.head[h] = mark
            var el: size = 0
            if two {
                // A second table over eight bytes finds the longer
                // matches, which are worth more than the nearer ones.
                let v8 = u64(v) | u64(here[4]) << 32 | u64(here[5]) << 40 | u64(here[6]) << 48 | u64(here[7]) << 56
                let hl = size(u64.wrapping_mul(v8, 0xCF1BBCDCB7A56463) >> lshift)
                el = size(c.long[hl])
                c.long[hl] = mark
            }
            if !found {
                if el > org && el - 1 - org < i && i - (el - 1 - org) <= window && el - 1 - org >= low {
                    cand = el - 1 - org
                    let there = buf[cand..cand + 8]
                    if there[0] == here[0] && there[1] == here[1] && there[2] == here[2] && there[3] == here[3] && there[4] == here[4] && there[5] == here[5] && there[6] == here[6] && there[7] == here[7] {
                        at = i
                        found = true
                    }
                }
                if !found && e > org && e - 1 - org < i && i - (e - 1 - org) <= window && e - 1 - org >= low {
                    cand = e - 1 - org
                    let there = buf[cand..cand + 4]
                    if there[0] == here[0] && there[1] == here[1] && there[2] == here[2] && there[3] == here[3] {
                        at = i
                        found = true
                    }
                }
                if !found {
                    // The longer nothing matches, the faster the steps.
                    i += 1 + ((i - anchor) >> 8)
                    continue
                }
                while at > anchor && cand > low && buf[at - 1] == buf[cand - 1] {
                    at -= 1
                    cand -= 1
                }
            }
            let len = 4 + run_length(buf, cand + 4, at + 4, to)
            c.note(&q, buf, anchor, at, len, at - cand)
            i = at + len
            anchor = i
            if i < stop {
                // Two positions inside the match, for the matches to
                // come.
                for k in [at + 2, i - 2] {
                    let w = buf[k..k + 8]
                    let kv = u32(w[0]) | u32(w[1]) << 8 | u32(w[2]) << 16 | u32(w[3]) << 24
                    c.head[size(u32.wrapping_mul(kv, 2654435761) >> u32(shift))] = u32.truncate(org + k + 1)
                    if two {
                        let k8 = u64(kv) | u64(w[4]) << 32 | u64(w[5]) << 40 | u64(w[6]) << 48 | u64(w[7]) << 56
                        c.long[size(u64.wrapping_mul(k8, 0xCF1BBCDCB7A56463) >> lshift)] = u32.truncate(org + k + 1)
                    }
                }
            }
            // Straight after a match, the offset used before the last
            // is the cheap one.
            while i < stop && i - low >= c.rep2 {
                let r = i - c.rep2
                let a = buf[r..r + 4]
                let b = buf[i..i + 4]
                if a[0] != b[0] || a[1] != b[1] || a[2] != b[2] || a[3] != b[3] { break }
                let again = 4 + run_length(buf, r + 4, i + 4, to)
                c.note(&q, buf, i, i, again, i - r)
                i += again
                anchor = i
            }
        }
        return anchor
    }
    while i < stop {
        // The best match at i: the offset used last, then the chain of
        // positions with the same hash.
        var best: size = 0
        var best_at: size = 0
        var best_gain: size = 0
        var turn = 0
        var at = i
        loop {
            var len: size = 0
            var cand: size = 0
            var gain: size = 0
            let r1 = c.rep1
            if at - low >= r1 && at > anchor {
                let r = at - r1
                if buf[r] == buf[at] && buf[r + 1] == buf[at + 1] && buf[r + 2] == buf[at + 2] {
                    len = 3 + run_length(buf, r + 3, at + 3, to)
                    cand = r
                    gain = len * 4 + 65
                }
            }
            let here = buf[at..at + 4]
            let v = u32(here[0]) | u32(here[1]) << 8 | u32(here[2]) << 16 | u32(here[3]) << 24
            let h = size(u32.wrapping_mul(v, 2654435761) >> u32(shift))
            var e = size(c.head[h])
            if turn == 0 || at > i {
                c.prev[(org + at) & wmask] = u32.truncate(e)
                c.head[h] = u32.truncate(org + at + 1)
            }
            var tries = c.depth
            while tries > 0 && e > org {
                let p = e - 1 - org
                if p >= at || at - p > window || p < low { break }
                if len < 4 || (at + len < to && buf[p + len] == buf[at + len]) {
                    let l = run_length(buf, p, at, to)
                    if l >= 4 {
                        // A longer match is worth more; a farther one
                        // costs the bits of its offset.
                        let g = l * 4 + 64 - size(highbit(u64(at - p + 1)))
                        if g > gain {
                            gain = g
                            len = l
                            cand = p
                        }
                        // Long enough: looking further costs more
                        // than it can save.
                        if l >= 128 { break }
                    }
                }
                let before = size(c.prev[(org + p) & wmask])
                if before >= e { break }
                e = before
                tries -= 1
            }
            if turn == 0 {
                if len < 3 { break }
                best = len
                best_at = cand
                best_gain = gain
                if !c.lazy || at + 1 >= stop || len >= 32 { break }
                // Look one byte on before settling.
                turn = 1
                at = i + 1
                continue
            }
            if len >= 4 && gain > best_gain + 3 {
                // The match one byte on is better: this byte is a
                // literal.
                i = at
                best = len
                best_at = cand
                best_gain = gain
                if at + 1 < stop && turn < 2 {
                    turn += 1
                    at = i + 1
                    continue
                }
            }
            break
        }
        if best < 3 {
            i += 1
            continue
        }
        var start = i
        var cand = best_at
        while start > anchor && cand > low && buf[start - 1] == buf[cand - 1] {
            start -= 1
            cand -= 1
            best += 1
        }
        c.note(&q, buf, anchor, start, best, start - cand)
        let end = start + best
        // Every position of the match joins the chains.
        var k = i + 1
        if turn > 0 { k = i + 2 }
        // Of a long match only the end joins: a run of one byte would
        // otherwise make chains that take forever to walk.
        if end > k + 64 { k = end - 64 }
        while k < end && k < stop {
            let kv = u32(buf[k]) | u32(buf[k + 1]) << 8 | u32(buf[k + 2]) << 16 | u32(buf[k + 3]) << 24
            let kh = size(u32.wrapping_mul(kv, 2654435761) >> u32(shift))
            c.prev[(org + k) & wmask] = c.head[kh]
            c.head[kh] = u32.truncate(org + k + 1)
            k += 1
        }
        i = end
        anchor = i
    }
    return anchor
}

// push_block writes buf[from..to) as one block: compressed when that
// is smaller, one repeated byte, or raw.
fn (c: inout Comp) push_block(out: inout strbuf, buf: string, low: size, from: size, to: size, last: bool) {
    let n = to - from
    let fin: size = if last { 1 } else { 0 }
    var same = n > 0
    for i in from..to {
        if buf[i] != buf[from] {
            same = false
            break
        }
    }
    if same {
        let head = fin | 1 << 1 | n << 3
        out.push_byte(u8.truncate(head))
        out.push_byte(u8.truncate(head >> 8))
        out.push_byte(u8.truncate(head >> 16))
        out.push_byte(buf[from])
        return
    }
    let r1 = c.rep1
    let r2 = c.rep2
    let r3 = c.rep3
    var q = Seqs{ lit: strbuf(), ll: List[u32](), ml: List[u32](), of: List[u32]() }
    let anchor = c.scan(&q, buf, low, from, to)
    q.lit.push(buf[anchor..to])
    var body = strbuf()
    let Seqs{ lit, ll, ml, of } = q
    push_literals(&body, lit.into_string())
    push_sequences(&body, Seqs{ lit: strbuf(), ll: ll, ml: ml, of: of })
    if n > 0 && body.len() < n {
        let head = fin | 2 << 1 | body.len() << 3
        out.push_byte(u8.truncate(head))
        out.push_byte(u8.truncate(head >> 8))
        out.push_byte(u8.truncate(head >> 16))
        out.push(body.into_string())
        return
    }
    // A raw block leaves a decoder's repeat offsets where they were.
    c.rep1 = r1
    c.rep2 = r2
    c.rep3 = r3
    let head = fin | n << 3
    out.push_byte(u8.truncate(head))
    out.push_byte(u8.truncate(head >> 8))
    out.push_byte(u8.truncate(head >> 16))
    out.push(buf[from..to])
}

// start writes the frame header. A frame whose whole content is known
// and fits the window says so and needs no window of its own.
fn (c: inout Comp) start(out: inout strbuf, known: Option[size]) {
    c.started = true
    out.push("\x28\xb5\x2f\xfd")
    let n = known or 0
    let sized = match known {
        Some(_) => true
        None    => false
    }
    if sized && n <= size(1) << c.wlog {
        if n < 256 {
            out.push_byte(0x24)
            out.push_byte(u8(n))
        } else if n < 65792 {
            out.push_byte(0x64)
            out.push_byte(u8.truncate(n - 256))
            out.push_byte(u8.truncate((n - 256) >> 8))
        } else {
            out.push_byte(0xA4)
            for k in 0..size(4) { out.push_byte(u8.truncate(n >> (8 * k))) }
        }
        return
    }
    if sized {
        out.push_byte(0xC4)
        out.push_byte(u8((c.wlog - 10) << 3))
        for k in 0..size(8) { out.push_byte(u8.truncate(n >> (8 * k))) }
        return
    }
    out.push_byte(0x04)
    out.push_byte(u8((c.wlog - 10) << 3))
}

// add compresses data onto out as whole blocks, after what came
// before; last ends the frame.
fn (c: inout Comp) add(out: inout strbuf, data: string, last: bool) {
    if !c.started { c.start(&out, None) }
    c.sum.update(data)
    // Positions are kept in 32 bits: long before they wrap, forget
    // what came before.
    if c.origin + c.hist.len() + data.len() > 0xF0000000 {
        c.origin = 0
        c.hist = ""
        for i in 0..c.head.len() { c.head[i] = 0 }
        for i in 0..c.prev.len() { c.prev[i] = 0 }
        for i in 0..c.long.len() { c.long[i] = 0 }
    }
    let buf = if c.hist.len() == 0 { data.copy() } else { c.hist + data }
    let low: size = 0
    var from = c.hist.len()
    let n = buf.len()
    while from < n {
        let to = if n - from > block_max { from + block_max } else { n }
        c.push_block(&out, buf, low, from, to, last && to == n)
        from = to
    }
    if last {
        if data.len() == 0 { out.push("\x01\x00\x00") }
        let sum = u32.truncate(c.sum.sum())
        for k in 0..u32(4) { out.push_byte(u8.truncate(sum >> (8 * k))) }
    }
    let window = size(1) << c.wlog
    let keep = if n > window { window } else { n }
    c.origin += n - keep
    c.hist = buf[n - keep..].copy()
}

/// Compresses data into one frame, with its size and a checksum of
/// its content. Levels run from 1, fastest, to 9, smallest; any other
/// level is default_level, 3.
pub fn compress(data: string, level: int) -> string {
    var c = comp(level)
    var out = strbuf()
    c.start(&out, Some(data.len()))
    // In pieces, so that positions fit the 32 bits the tables keep.
    let piece: size = 1 << 30
    var at: size = 0
    loop {
        let end = if data.len() - at > piece { at + piece } else { data.len() }
        c.add(&out, data[at..end], end == data.len())
        at = end
        if at == data.len() { break }
    }
    return out.into_string()
}

/// Zstandard data written through an io.Writer, compressed as it is
/// written: one frame, with a checksum of its content. close() ends
/// the frame; dropping the Writer closes it too, though a failure then
/// is lost, so close() first when it matters.
pub struct Writer[W: io.Writer] {
    dst: W
    c: Comp
    closed: bool
    pending: List[string]
    held: size
}

/// Writes Zstandard data to w at the given level, 1 to 9.
pub fn writer[W: io.Writer](w: own W, level: int) -> Writer[W] {
    return Writer[W]{ dst: w, c: comp(level), closed: false, pending: List[string](), held: 0 }
}

fn (w: inout Writer[W]) emit(last: bool) -> Result[(), io.Error] {
    var out = strbuf()
    let data = strings.join(w.pending, "")
    w.pending.clear()
    w.held = 0
    if data.len() > 0 || last { w.c.add(&out, data, last) }
    if out.len() == 0 { return Ok(()) }
    return w.dst.write(out.into_string())
}

/// Compresses data onto the frame. It reaches the sink when a window
/// of it has gathered, or at flush() or close().
pub fn (w: inout Writer[W]) write(data: string) -> Result[(), io.Error] {
    if w.closed || data.len() == 0 { return Ok(()) }
    w.pending.push(data.copy())
    w.held += data.len()
    if w.held >= size(1) << w.c.wlog { w.emit(false)? }
    return Ok(())
}

/// Writes out everything written so far, as whole blocks a reader can
/// decode without waiting for more.
pub fn (w: inout Writer[W]) flush() -> Result[(), io.Error] {
    if w.closed { return Ok(()) }
    return w.emit(false)
}

/// Ends the frame: the rest of the data, then the checksum. Writes
/// after it are ignored.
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
