// pack: a file compressor, LZ77 matches followed by Huffman coding.
//
//   pack c IN OUT   compress IN into OUT
//   pack d IN OUT   decompress IN into OUT
//   pack selftest   round-trip several inputs and reject damaged files
//
// The first stage replaces a repeat of three or more bytes seen in the
// last 64 KiB by a (length, distance) pair: a control byte below 128
// starts a run of that many literals plus one, any other a match of
// 3..130 bytes at the 16-bit distance that follows. The second stage
// codes those bytes with a canonical Huffman code, whose tree is built
// with a heap and only whose code lengths are stored. A file is
//
//   "AJPK"  length of the original, its CRC-32, length after stage one
//   (three u32, little-endian)  256 code lengths  the bit stream
//
// A string holds arbitrary bytes, so data is a string throughout.
import "binary"
import "os"
import "strings"

struct PackError {
    why: string
}

fn (e: PackError) message() -> string {
    return e.why.copy()
}

fn bad[T](why: own string) -> Result[T, PackError] {
    return Err(PackError{ why: why })
}

fn crc_table() -> [256]u32 {
    var table = [256]u32{}
    for n in 0..size(256) {
        var c = u32(n)
        for _ in 0..8 { c = if c & 1 == 1 { 0xEDB8_8320 ^ (c >> 1) } else { c >> 1 } }
        table[n] = c
    }
    return table
}

let crc_of: [256]u32 = crc_table()

fn crc32(data: string) -> u32 {
    var crc: u32 = 0xFFFF_FFFF
    for i in 0..data.len() { crc = crc_of[size((crc ^ u32(data[i])) & 0xFF)] ^ (crc >> 8) }
    return ~crc
}

// literals writes a stretch of bytes as runs of at most 128.
fn literals(out: inout strbuf, run: string) {
    var at: size = 0
    while at < run.len() {
        let n = if run.len() - at > 128 { 128 } else { run.len() - at }
        out.push_byte(u8(n - 1))
        out.push(run[at..at + n])
        at += n
    }
}

// lz_pack is stage one. `seen` maps three bytes to where they last
// began; the match found there is taken when it is long enough.
fn lz_pack(data: string) -> string {
    let n = data.len()
    var out = strbuf()
    var seen = Map[u32, size]()
    // Where the literals not yet written begin.
    var pending: size = 0
    var i: size = 0
    while i < n {
        var len: size = 0
        var dist: size = 0
        if i + 3 <= n {
            let key = u32(data[i]) << 16 | u32(data[i + 1]) << 8 | u32(data[i + 2])
            if let Some(p) = seen.get(key) {
                if i - p <= 65535 {
                    dist = i - p
                    while len < 130 && i + len < n && data[p + len] == data[i + len] { len += 1 }
                }
            }
            seen.insert(key, i)
        }
        if len < 3 {
            i += 1
            continue
        }
        literals(&out, data[pending..i])
        out.push_byte(u8(128 + len - 3))
        binary.push_u16_le(&out, u16(dist))
        i += len
        pending = i
    }
    literals(&out, data[pending..])
    return out.into_string()
}

fn lz_unpack(packed: string) -> Result[string, PackError] {
    var out = List[u8]()
    var i: size = 0
    while i < packed.len() {
        let control = size(packed[i])
        if control < 128 {
            if i + 2 + control > packed.len() { return bad("a literal run passes the end") }
            for k in 0..=control { out.push(packed[i + 1 + k]) }
            i += control + 2
            continue
        }
        if i + 3 > packed.len() { return bad("a match passes the end") }
        let dist = size(binary.u16_le(packed, i + 1))
        if dist == 0 || dist > out.len() { return bad("a match reaches before the start") }
        for _ in 0..control - 125 { out.push(out[out.len() - dist]) }
        i += 3
    }
    var sb = strbuf()
    for b in out { sb.push_byte(b) }
    return Ok(sb.into_string())
}

// A subtree waiting in the heap: ids below 256 are byte values, the
// rest index the list of internal nodes.
struct Tree {
    weight: size
    id: size
}

// code_lengths builds the Huffman tree of the bytes of data and
// returns the depth of each byte value in it, 0 for an absent one.
fn code_lengths(data: string) -> [256]u8 {
    var count = [256]size{}
    for i in 0..data.len() { count[size(data[i])] += 1 }
    var trees = heap(fn(a: Tree, b: Tree) => a.weight < b.weight || (a.weight == b.weight && a.id < b.id))
    for s in 0..size(256) {
        if count[s] > 0 { trees.push(Tree{ weight: count[s], id: s }) }
    }
    var lengths = [256]u8{}
    var inner = List[(size, size)]()
    while trees.len() > 1 {
        let a = trees.pop() or break
        let b = trees.pop() or break
        inner.push((a.id, b.id))
        trees.push(Tree{ weight: a.weight + b.weight, id: 255 + inner.len() })
    }
    let root = trees.pop() or return lengths
    // One distinct byte still needs a bit.
    if root.id < 256 { lengths[root.id] = 1 }
    var todo = List[(size, u8)]()
    todo.push((root.id, 0))
    while let Some((id, depth)) = todo.pop() {
        if id < 256 {
            if depth > 0 { lengths[id] = depth }
            continue
        }
        let (left, right) = inner.get(id - 256) or break
        todo.push((left, depth + 1))
        todo.push((right, depth + 1))
    }
    return lengths
}

// The canonical code for a set of lengths: codes of one length are
// consecutive, in order of byte value, and follow the shorter ones.
struct Code {
    lengths: [256]u8
    codes: [256]u64
    /// Byte values in code order.
    symbols: List[u8]
    /// Per length: its first code, where its symbols begin in
    /// `symbols`, and how many there are.
    first: [64]u64
    start: [64]size
    count: [64]u64
}

fn canonical(lengths: [256]u8) -> Result[Code, PackError] {
    var c = Code{ lengths: lengths, codes: [256]u64{}, symbols: List[u8](), first: [64]u64{}, start: [64]size{}, count: [64]u64{} }
    var next: u64 = 0
    for len in 1..size(57) {
        next <<= 1
        c.first[len] = next
        c.start[len] = c.symbols.len()
        for s in 0..size(256) {
            if size(lengths[s]) != len { continue }
            c.codes[s] = next
            c.symbols.push(u8(s))
            next += 1
        }
        c.count[len] = next - c.first[len]
        if next > 1 << u64(len) { return bad("the code lengths describe no code") }
    }
    for s in 0..size(256) {
        if lengths[s] > 56 { return bad("a code is longer than 56 bits") }
    }
    return Ok(c)
}

// Bits are written and read from the high end of each byte. The
// writer holds the bits that do not fill a byte yet.
struct BitWriter {
    acc: u8
    used: u8
}

fn (w: inout BitWriter) write(out: inout strbuf, code: u64, len: u8) {
    for k in 0..len {
        w.acc = w.acc << 1 | u8.truncate(code >> u64(len - 1 - k)) & 1
        w.used += 1
        if w.used == 8 {
            out.push_byte(w.acc)
            w.acc = 0
            w.used = 0
        }
    }
}

fn (w: BitWriter) finish(out: inout strbuf) {
    if w.used > 0 { out.push_byte(w.acc << (8 - w.used)) }
}

struct BitReader {
    data: string
    /// The position, in bits.
    at: size
}

fn (r: inout BitReader) bit() -> Option[u64] {
    if r.at >= r.data.len() * 8 { return None }
    let b = r.data[r.at / 8] >> u8(7 - r.at % 8) & 1
    r.at += 1
    return Some(u64(b))
}

// symbol reads one code: the bits so far are a code of their length
// when they fall among that length's consecutive codes.
fn (r: inout BitReader) symbol(c: Code) -> Result[u8, PackError] {
    var code: u64 = 0
    for len in 1..size(57) {
        code = code << 1 | (r.bit() or return bad("the bit stream ends early"))
        if code >= c.first[len] && code - c.first[len] < c.count[len] {
            return Ok(c.symbols[c.start[len] + size(code - c.first[len])])
        }
    }
    return bad("the bit stream holds no code")
}

fn compress(data: string) -> Result[string, PackError] {
    let staged = lz_pack(data)
    if data.len() > 0xFFFF_FFFF || staged.len() > 0xFFFF_FFFF { return bad("input too large") }
    let code = canonical(code_lengths(staged))?
    var out = strbuf()
    out.push("AJPK")
    binary.push_u32_le(&out, u32(data.len()))
    binary.push_u32_le(&out, crc32(data))
    binary.push_u32_le(&out, u32(staged.len()))
    for s in 0..size(256) { out.push_byte(code.lengths[s]) }
    var bits = BitWriter{ acc: 0, used: 0 }
    for i in 0..staged.len() { bits.write(&out, code.codes[size(staged[i])], code.lengths[size(staged[i])]) }
    bits.finish(&out)
    return Ok(out.into_string())
}

fn decompress(file: string) -> Result[string, PackError] {
    if file.len() < 272 || file[..4] != "AJPK" { return bad("not a pack file") }
    let length = size(binary.u32_le(file, 4))
    let staged_length = size(binary.u32_le(file, 12))
    var lengths = [256]u8{}
    for s in 0..size(256) { lengths[s] = file[16 + s] }
    let code = canonical(lengths)?
    // Every code is at least a bit long, which bounds what a header may claim.
    if staged_length > (file.len() - 272) * 8 { return bad("the bit stream ends early") }
    var bits = BitReader{ data: file[272..].copy(), at: 0 }
    var staged = strbuf()
    for _ in 0..staged_length { staged.push_byte(bits.symbol(code)?) }
    let data = lz_unpack(staged.into_string())?
    if data.len() != length { return bad("the length does not match") }
    if crc32(data) != binary.u32_le(file, 8) { return bad("the checksum does not match") }
    return Ok(data)
}

// noise is n bytes from a linear congruential generator.
fn noise(seed: u64, n: size) -> string {
    var state = seed
    var sb = strbuf()
    for _ in 0..n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push_byte(u8.truncate(state >> 56))
    }
    return sb.into_string()
}

fn round_trip(name: string, data: string) -> Result[string, PackError] {
    let packed = compress(data)?
    let back = decompress(packed)?
    print(f"{name:-14} {data.len():6} -> {packed.len():6}  crc {crc32(data):08x}  exact: {back == data}")
    return Ok(packed)
}

fn verdict(file: string) -> string {
    return match decompress(file) {
        Ok(data) => f"accepted, {data.len()} bytes"
        Err(e)   => f"rejected: {e.message()}"
    }
}

fn selftest() -> Result[(), PackError] {
    print(f"crc32 of 123456789: {crc32("123456789"):08x}")
    let text = strings.repeat("It was the best of times, it was the worst of times, it was the age of wisdom, it was the age of foolishness.\n", 20)
    var every = strbuf()
    for b in 0..256 { every.push_byte(u8(b)) }
    discard round_trip("empty", "")?
    discard round_trip("one byte", "A")?
    discard round_trip("same byte", strings.repeat("a", 10000))?
    let packed = round_trip("text", text)?
    discard round_trip("every byte", every.into_string())?
    discard round_trip("noise", noise(2026, 4096))?
    discard round_trip("text and noise", text + noise(7, 3000) + text)?

    let last = packed.len() - 1
    print(f"a flipped bit in the stream: {verdict(packed[..300] + "\x55" + packed[301..])}")
    print(f"a wrong checksum: {verdict(packed[..8] + "\0\0\0\0" + packed[12..])}")
    print(f"cut short: {verdict(packed[..last - 20])}")
    print(f"header only: {verdict(packed[..100])}")
    print(f"wrong magic: {verdict("PK" + packed[2..])}")
    print(f"too many short codes: {verdict(packed[..16] + "\x01\x01\x01" + packed[19..])}")
    print(f"a longer original claimed: {verdict(packed[..4] + "\xff" + packed[5..])}")
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    let cmd = (args.get(1) or "").copy()
    if cmd == "selftest" && args.len() == 2 {
        selftest()?
    } else if (cmd == "c" || cmd == "d") && args.len() == 4 {
        let input = os.read_file(args.get(2) or "")?
        let output = if cmd == "c" { compress(input)? } else { decompress(input)? }
        os.write_file(args.get(3) or "", output)?
    } else {
        eprint("usage: pack c IN OUT | pack d IN OUT | pack selftest")
        os.exit(2)
    }
    return Ok(())
}
