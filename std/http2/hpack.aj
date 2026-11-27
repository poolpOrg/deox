// HPACK (RFC 7541): header compression for HTTP/2. A Decoder and an
// Encoder each keep one side's dynamic table for the life of a
// connection; the static table and the Huffman code are in tables.aj.

// One header field as HPACK carries it. A sensitive field is one that
// must never enter a dynamic table, here or at an intermediary.
struct Field {
    name: string
    value: string
    sensitive: bool
}

// What an entry counts for in a table's size (RFC 7541 §4.1).
fn entry_size(name: string, value: string) -> size {
    return name.len() + value.len() + 32
}

// A dynamic table: the newest entry first, never more than max bytes
// by the RFC's count.
struct Table {
    entries: Deque[Field]
    size: size
    max: size
}

fn table(max: size) -> Table {
    return Table{ entries: Deque[Field](), size: 0, max: max }
}

// The entry at position i, 0 being the newest.
fn (t: Table) get(i: size) -> borrow Option[Field] {
    return t.entries.get(i)
}

fn (t: inout Table) evict(room: size) {
    while t.size > room {
        let old = t.entries.pop_back() or break
        t.size -= entry_size(old.name, old.value)
    }
}

// Enters a field as the newest, dropping the oldest until it fits; one
// larger than the whole table empties it and is not entered.
fn (t: inout Table) add(name: string, value: string) {
    let need = entry_size(name, value)
    if need > t.max {
        t.evict(0)
        return
    }
    t.evict(t.max - need)
    t.entries.push_front(Field{ name: name.copy(), value: value.copy(), sensitive: false })
    t.size += need
}

fn (t: inout Table) resize(max: size) {
    t.max = max
    t.evict(max)
}

// ---------------------------------------------------------------------------
// The Huffman code

// The code as a tree for decoding: a node is two entries, one for
// each next bit; an entry above zero is the node to go to, one below
// is a symbol, as -(symbol + 1). fast answers the next eight bits at
// the root at once when they start with a code of eight bits or
// fewer: the symbol above bit 4 and the length below, or 0xffff.
struct Huffman {
    tree: List[i32]
    fast: List[u16]
}

fn huffman() -> Huffman {
    mut tree = List[i32]()
    tree.push(0)
    tree.push(0)
    for sym in 0..size(257) {
        let code = huff_codes[sym]
        let n = size(huff_lens[sym])
        mut node: size = 0
        for k in 0..n {
            let bit = size((code >> u32(n - 1 - k)) & 1)
            if k == n - 1 {
                tree[2 * node + bit] = -(i32(sym) + 1)
            } else {
                if tree[2 * node + bit] == 0 {
                    tree[2 * node + bit] = i32(tree.len() / 2)
                    tree.push(0)
                    tree.push(0)
                }
                node = size(tree[2 * node + bit])
            }
        }
    }
    mut fast = List[u16]()
    for _ in 0..256 { fast.push(0xffff) }
    for sym in 0..size(256) {
        let n = size(huff_lens[sym])
        if n > 8 { continue }
        let first = size(huff_codes[sym]) << (8 - n)
        for rest in 0..(size(1) << (8 - n)) { fast[first + rest] = u16(sym << 4 | n) }
    }
    return Huffman{ tree: tree, fast: fast }
}

// The text that data is the Huffman code of, or what is wrong with
// it: the end-of-string symbol inside the string, padding of more
// than seven bits, or padding that is not ones (RFC 7541 §5.2).
fn (h: Huffman) decode(data: string) -> Result[string, string] {
    mut out = strbuf()
    mut acc: u64 = 0
    mut have: u64 = 0
    mut node: size = 0
    // Since the last symbol: how many bits were walked, and whether
    // all of them were ones.
    mut depth = 0
    mut ones = true
    for i in 0..data.len() {
        acc = (acc << 8) | u64(data[i])
        have += 8
        while have > 0 {
            if node == 0 && have >= 8 {
                let f = h.fast[size((acc >> (have - 8)) & 0xff)]
                if f != 0xffff {
                    out.push_byte(u8(f >> 4))
                    have -= u64(f & 15)
                    continue
                }
            } else if node == 0 {
                // Fewer than eight bits and no symbol in progress: they
                // wait for the next byte, or are the padding.
                break
            }
            have -= 1
            let bit = size((acc >> have) & 1)
            depth += 1
            if bit == 0 { ones = false }
            let next = h.tree[2 * node + bit]
            if next < 0 {
                let sym = -(next + 1)
                if sym == 256 { return Err("huffman: the end-of-string symbol inside a string") }
                out.push_byte(u8(sym))
                node = 0
                depth = 0
                ones = true
            } else if next == 0 {
                return Err("huffman: no such code")
            } else {
                node = size(next)
            }
        }
        acc &= (u64(1) << have) - 1
    }
    // What is left is padding: the start of the end-of-string symbol,
    // which is all ones, and less than a byte of it.
    if node != 0 {
        if !ones || depth > 7 { return Err("huffman: a string that ends inside a code") }
        if have > 0 { return Err("huffman: padding longer than seven bits") }
        return Ok(out.into_string())
    }
    // Fewer than eight bits may still hold a last symbol: they are
    // looked up as if ones followed, which is what padding is.
    while have > 0 {
        let f = h.fast[size(((acc << (8 - have)) | ((u64(1) << (8 - have)) - 1)) & 0xff)]
        if f == 0xffff || u64(f & 15) > have { break }
        out.push_byte(u8(f >> 4))
        have -= u64(f & 15)
        acc &= (u64(1) << have) - 1
    }
    if have > 0 && acc != (u64(1) << have) - 1 { return Err("huffman: padding that is not ones") }
    return Ok(out.into_string())
}

// How many bytes the Huffman code of s takes.
fn huffman_len(s: string) -> size {
    mut bits: size = 0
    for i in 0..s.len() { bits += size(huff_lens[size(s[i])]) }
    return (bits + 7) / 8
}

// Appends the Huffman code of s, padded with ones.
fn huffman_encode(sb: inout strbuf, s: string) {
    mut acc: u64 = 0
    mut have: u64 = 0
    for i in 0..s.len() {
        let sym = size(s[i])
        acc = (acc << u64(huff_lens[sym])) | u64(huff_codes[sym])
        have += u64(huff_lens[sym])
        while have >= 8 {
            have -= 8
            sb.push_byte(u8.truncate(acc >> have))
        }
        acc &= (u64(1) << have) - 1
    }
    if have > 0 { sb.push_byte(u8.truncate((acc << (8 - have)) | ((u64(1) << (8 - have)) - 1))) }
}

// ---------------------------------------------------------------------------
// Decoding

// The receiving side of a connection's header compression.
struct Decoder {
    table: Table
    // The most the peer may set the table's size to: what this side
    // announced as SETTINGS_HEADER_TABLE_SIZE.
    allowed: size
    huff: Huffman
    // Set by decode when the fields were more than its limit; the
    // list it returned is then cut short.
    overflow: bool
}

fn decoder(max: size) -> Decoder {
    return Decoder{ table: table(max), allowed: max, huff: huffman(), overflow: false }
}

// A new limit for the peer's table-size updates, when this side's
// setting changes.
fn (d: inout Decoder) allow(max: size) {
    d.allowed = max
}

// An integer with a prefix of n bits at block[at] (RFC 7541 §5.1), and
// where it ends. Past 2^31 it is nothing this protocol counts.
fn read_int(block: string, at: size, n: u8) -> Result[(size, size), string] {
    if at >= block.len() { return Err("a header block that ends inside a field") }
    let full = (size(1) << size(n)) - 1
    mut value = size(block[at]) & full
    mut pos = at + 1
    if value < full { return Ok((value, pos)) }
    mut shift: size = 0
    loop {
        if pos >= block.len() { return Err("a header block that ends inside an integer") }
        let b = block[pos]
        pos += 1
        if shift > 28 { return Err("an integer too large") }
        value += size(b & 0x7f) << shift
        shift += 7
        if value > 0x7fffffff { return Err("an integer too large") }
        if b & 0x80 == 0 { return Ok((value, pos)) }
    }
}

// A string literal at block[at] (§5.2), and where it ends.
fn (d: Decoder) read_string(block: string, at: size) -> Result[(string, size), string] {
    if at >= block.len() { return Err("a header block that ends inside a field") }
    let coded = block[at] & 0x80 != 0
    let (n, start) = read_int(block, at, 7)?
    if n > block.len() - start { return Err("a string longer than its header block") }
    let raw = block[start..start + n]
    if coded { return Ok((d.huff.decode(raw)?, start + n)) }
    return Ok((raw.copy(), start + n))
}

// The name and value at an index of the two tables together.
fn (d: Decoder) lookup(index: size) -> Result[(string, string), string] {
    if index == 0 { return Err("index 0") }
    if index <= 61 { return Ok((static_names[index - 1].copy(), static_values[index - 1].copy())) }
    let e = d.table.get(index - 62) or return Err(f"index {index} past the end of the table")
    return Ok((e.name.copy(), e.value.copy()))
}

// The fields of one header block, in order. The table is kept in step
// with the peer's whatever happens to the fields: when their names
// and values with 32 bytes each come to more than max_list, the list
// stops growing, overflow is set, and decoding goes on, so that a
// request too large to serve does not cost the connection. An Err is
// a block that cannot be decoded, after which the tables no longer
// agree and the connection is over.
fn (d: inout Decoder) decode(block: string, max_list: size) -> Result[List[Field], string] {
    mut out = List[Field]()
    mut listed: size = 0
    mut at: size = 0
    mut fields = false
    d.overflow = false
    while at < block.len() {
        let b = block[at]
        mut name = ""
        mut value = ""
        mut sensitive = false
        if b & 0x80 != 0 {
            let (index, next) = read_int(block, at, 7)?
            at = next
            let (n, v) = d.lookup(index)?
            name = n
            value = v
        } else if b & 0xe0 == 0x20 {
            // A table size update, which only the start of a block may
            // hold.
            if fields { return Err("a table size update after a field") }
            let (max, next) = read_int(block, at, 5)?
            at = next
            if max > d.allowed { return Err(f"a table size of {max} where {d.allowed} is allowed") }
            d.table.resize(max)
            continue
        } else {
            let indexing = b & 0xc0 == 0x40
            sensitive = b & 0xf0 == 0x10
            let (index, next) = read_int(block, at, if indexing { 6 } else { 4 })?
            at = next
            if index == 0 {
                let (n, after) = d.read_string(block, at)?
                name = n
                at = after
            } else {
                let (n, _) = d.lookup(index)?
                name = n
            }
            let (v, after) = d.read_string(block, at)?
            value = v
            at = after
            if indexing { d.table.add(name, value) }
        }
        fields = true
        listed += entry_size(name, value)
        if listed > max_list {
            d.overflow = true
            continue
        }
        out.push(Field{ name: name, value: value, sensitive: sensitive })
    }
    return Ok(out)
}

// ---------------------------------------------------------------------------
// Encoding

// The sending side of a connection's header compression.
struct Encoder {
    table: Table
    // Whether strings go out in the Huffman code when that is not
    // longer.
    huffman: bool
    // A change of the table's size that the next block must announce:
    // the smallest size since the last block, and the size now.
    resized: bool
    lowest: size
}

fn encoder(max: size) -> Encoder {
    return Encoder{ table: table(max), huffman: true, resized: false, lowest: max }
}

// The table's size from now on, when the peer's
// SETTINGS_HEADER_TABLE_SIZE allows another; the next block says so.
fn (e: inout Encoder) resize(max: size) {
    if !e.resized || max < e.lowest { e.lowest = max }
    e.resized = true
    e.table.resize(max)
}

fn write_int(sb: inout strbuf, first: u8, n: u8, value: size) {
    let full = (size(1) << size(n)) - 1
    if value < full {
        sb.push_byte(first | u8(value))
        return
    }
    sb.push_byte(first | u8(full))
    mut rest = value - full
    while rest >= 128 {
        sb.push_byte(u8(rest & 0x7f) | 0x80)
        rest >>= 7
    }
    sb.push_byte(u8(rest))
}

fn (e: Encoder) write_string(sb: inout strbuf, s: string) {
    if e.huffman {
        let n = huffman_len(s)
        if n <= s.len() {
            write_int(&sb, 0x80, 7, n)
            huffman_encode(&sb, s)
            return
        }
    }
    write_int(&sb, 0, 7, s.len())
    sb.push(s)
}

// Where a field is in the two tables: the index of an entry with its
// name and value, or else of one with its name, or 0.
fn (e: Encoder) find(name: string, value: string) -> (size, size) {
    mut by_name: size = 0
    for i in 0..size(61) {
        if static_names[i] != name { continue }
        if static_values[i] == value { return (i + 1, i + 1) }
        if by_name == 0 { by_name = i + 1 }
    }
    for i in 0..e.table.entries.len() {
        let entry = e.table.get(i) or break
        if entry.name != name { continue }
        if entry.value == value { return (62 + i, 62 + i) }
        if by_name == 0 { by_name = 62 + i }
    }
    return (0, by_name)
}

// One header block for the fields. A field found in a table goes as
// its index; any other enters the table as it is sent, unless it is
// sensitive, which is sent as never to be indexed, or larger than the
// table.
fn (e: inout Encoder) encode(fields: []Field) -> string {
    mut sb = strbuf()
    if e.resized {
        if e.lowest < e.table.max { write_int(&sb, 0x20, 5, e.lowest) }
        write_int(&sb, 0x20, 5, e.table.max)
        e.resized = false
        e.lowest = e.table.max
    }
    for f in fields {
        let (whole, by_name) = e.find(f.name, f.value)
        if whole != 0 && !f.sensitive {
            write_int(&sb, 0x80, 7, whole)
            continue
        }
        let indexing = !f.sensitive && entry_size(f.name, f.value) <= e.table.max
        if indexing {
            write_int(&sb, 0x40, 6, by_name)
        } else if f.sensitive {
            write_int(&sb, 0x10, 4, by_name)
        } else {
            write_int(&sb, 0, 4, by_name)
        }
        if by_name == 0 { e.write_string(&sb, f.name) }
        e.write_string(&sb, f.value)
        if indexing { e.table.add(f.name, f.value) }
    }
    return sb.into_string()
}
