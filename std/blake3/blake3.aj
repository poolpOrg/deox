// BLAKE3: a cryptographic hash with a 32-byte digest by default, an
// output of any length, a keyed mode and a key derivation mode. A
// one-shot sum, and a streaming Hasher that is also an io.Writer.
//
//   blake3.hex_sum("abc")
//   var h = blake3.new()
//   h.update(chunk)
//   let digest = h.sum()
//
//   let tag = blake3.keyed(key, msg)?                 // a MAC; key is 32 bytes
//   let sub = blake3.derive_key("app 2026 disk encryption", master)
//
// The keyed mode is a MAC: `keyed(key, msg)` under a secret 32-byte key
// is what a program should use where it would have reached for HMAC,
// and tags are compared with `hmac.equal`, which takes the same time
// whatever differs. `derive_key(context, material)` derives a key from
// key material that is already secret and high in entropy, with a
// context string that is hardcoded and unique to the use; it is not for
// passwords, which need a hash that is slow on purpose.
//
// The output of any length is one stream: `sum_len(n)` is its first n
// bytes, `sum()` its first 32, and `xof()` reads it piece by piece and
// from any offset. A shorter output is a prefix of a longer one, so the
// length is not part of what is hashed.
//
// This is the portable scalar algorithm, written after the reference
// implementation and checked against the official test vectors. It
// uses no SIMD and one thread, so it runs several times slower than
// the optimised BLAKE3 libraries, which hash many chunks at once. Its
// control flow and memory access depend on the length of the input and
// never on its bytes or on the key, as the algorithm is only additions,
// rotations and xors of 32-bit words; nothing further has been done to
// make it constant-time, and the key and the state are not wiped from
// memory.
import "hex"
import "io"

/// The size of the default digest in bytes.
pub let digest_size: size = 32
/// The size of a key for the keyed mode in bytes.
pub let key_size: size = 32
/// The size in bytes of the blocks the compression function works on.
pub let block_size: size = 64
/// The size in bytes of the chunks at the leaves of the hash tree.
pub let chunk_size: size = 1024

/// What can be wrong with a key.
pub enum Error {
    /// The key is not 32 bytes long; `got` is its length.
    KeyLength(got: size)
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        KeyLength(got) => f"a BLAKE3 key is {key_size} bytes, not {got}"
    }
}

// The domain flags, set in the last word of the compression state.
let chunk_start: u32 = 1
let chunk_end: u32 = 2
let parent: u32 = 4
let root: u32 = 8
let keyed_hash: u32 = 16
let derive_key_context: u32 = 32
let derive_key_material: u32 = 64

// The chaining value a plain hash starts from, SHA-256's. Its first
// four words are also the third row of every compression state.
let iv: [8]u32 = [
    0x6A09E667, 0xBB67AE85, 0x3C6EF372, 0xA54FF53A,
    0x510E527F, 0x9B05688C, 0x1F83D9AB, 0x5BE0CD19,
]

// The message word each of a round's sixteen inputs takes, a row per
// round: row 0 is the identity and each later row is the one above it
// under the permutation 2 6 3 10 7 0 4 13 1 11 12 5 9 14 15 8.
let schedule: [112]u8 = [
    0,  1,  2,  3,  4,  5,  6,  7,  8,  9,  10, 11, 12, 13, 14, 15,
    2,  6,  3,  10, 7,  0,  4,  13, 1,  11, 12, 5,  9,  14, 15, 8,
    3,  4,  10, 12, 13, 2,  7,  14, 6,  5,  9,  0,  11, 15, 8,  1,
    10, 7,  12, 9,  14, 3,  13, 15, 4,  0,  11, 2,  5,  8,  1,  6,
    12, 13, 9,  11, 15, 10, 14, 8,  7,  2,  5,  3,  0,  1,  6,  4,
    9,  14, 11, 5,  8,  12, 15, 1,  13, 3,  0,  10, 2,  6,  4,  7,
    11, 15, 5,  0,  1,  9,  8,  6,  14, 10, 2,  12, 3,  4,  7,  13,
]

// The four bytes of s at `at` as a little-endian word.
fn word(s: string, at: size) -> u32 {
    return u32(s[at]) | (u32(s[at + 1]) << 8) | (u32(s[at + 2]) << 16) | (u32(s[at + 3]) << 24)
}

// mix runs the seven rounds over a state. A round is eight applications
// of the quarter-round G, which mixes four words of the state with two
// of the message: to the four columns, then to the four diagonals. The
// state is held in locals and G is written out, since this is where
// all of the time goes.
fn mix(s: inout [16]u32, m: [16]u32) {
    var s0 = s[0]
    var s1 = s[1]
    var s2 = s[2]
    var s3 = s[3]
    var s4 = s[4]
    var s5 = s[5]
    var s6 = s[6]
    var s7 = s[7]
    var s8 = s[8]
    var s9 = s[9]
    var s10 = s[10]
    var s11 = s[11]
    var s12 = s[12]
    var s13 = s[13]
    var s14 = s[14]
    var s15 = s[15]
    for r in 0..size(7) {
        let k = 16 * r
        // The columns.
        s0 = u32.wrapping_add(u32.wrapping_add(s0, s4), m[size(schedule[k])])
        s12 = s12 ^ s0
        s12 = (s12 >> 16) | (s12 << 16)
        s8 = u32.wrapping_add(s8, s12)
        s4 = s4 ^ s8
        s4 = (s4 >> 12) | (s4 << 20)
        s0 = u32.wrapping_add(u32.wrapping_add(s0, s4), m[size(schedule[k + 1])])
        s12 = s12 ^ s0
        s12 = (s12 >> 8) | (s12 << 24)
        s8 = u32.wrapping_add(s8, s12)
        s4 = s4 ^ s8
        s4 = (s4 >> 7) | (s4 << 25)
        s1 = u32.wrapping_add(u32.wrapping_add(s1, s5), m[size(schedule[k + 2])])
        s13 = s13 ^ s1
        s13 = (s13 >> 16) | (s13 << 16)
        s9 = u32.wrapping_add(s9, s13)
        s5 = s5 ^ s9
        s5 = (s5 >> 12) | (s5 << 20)
        s1 = u32.wrapping_add(u32.wrapping_add(s1, s5), m[size(schedule[k + 3])])
        s13 = s13 ^ s1
        s13 = (s13 >> 8) | (s13 << 24)
        s9 = u32.wrapping_add(s9, s13)
        s5 = s5 ^ s9
        s5 = (s5 >> 7) | (s5 << 25)
        s2 = u32.wrapping_add(u32.wrapping_add(s2, s6), m[size(schedule[k + 4])])
        s14 = s14 ^ s2
        s14 = (s14 >> 16) | (s14 << 16)
        s10 = u32.wrapping_add(s10, s14)
        s6 = s6 ^ s10
        s6 = (s6 >> 12) | (s6 << 20)
        s2 = u32.wrapping_add(u32.wrapping_add(s2, s6), m[size(schedule[k + 5])])
        s14 = s14 ^ s2
        s14 = (s14 >> 8) | (s14 << 24)
        s10 = u32.wrapping_add(s10, s14)
        s6 = s6 ^ s10
        s6 = (s6 >> 7) | (s6 << 25)
        s3 = u32.wrapping_add(u32.wrapping_add(s3, s7), m[size(schedule[k + 6])])
        s15 = s15 ^ s3
        s15 = (s15 >> 16) | (s15 << 16)
        s11 = u32.wrapping_add(s11, s15)
        s7 = s7 ^ s11
        s7 = (s7 >> 12) | (s7 << 20)
        s3 = u32.wrapping_add(u32.wrapping_add(s3, s7), m[size(schedule[k + 7])])
        s15 = s15 ^ s3
        s15 = (s15 >> 8) | (s15 << 24)
        s11 = u32.wrapping_add(s11, s15)
        s7 = s7 ^ s11
        s7 = (s7 >> 7) | (s7 << 25)
        // The diagonals.
        s0 = u32.wrapping_add(u32.wrapping_add(s0, s5), m[size(schedule[k + 8])])
        s15 = s15 ^ s0
        s15 = (s15 >> 16) | (s15 << 16)
        s10 = u32.wrapping_add(s10, s15)
        s5 = s5 ^ s10
        s5 = (s5 >> 12) | (s5 << 20)
        s0 = u32.wrapping_add(u32.wrapping_add(s0, s5), m[size(schedule[k + 9])])
        s15 = s15 ^ s0
        s15 = (s15 >> 8) | (s15 << 24)
        s10 = u32.wrapping_add(s10, s15)
        s5 = s5 ^ s10
        s5 = (s5 >> 7) | (s5 << 25)
        s1 = u32.wrapping_add(u32.wrapping_add(s1, s6), m[size(schedule[k + 10])])
        s12 = s12 ^ s1
        s12 = (s12 >> 16) | (s12 << 16)
        s11 = u32.wrapping_add(s11, s12)
        s6 = s6 ^ s11
        s6 = (s6 >> 12) | (s6 << 20)
        s1 = u32.wrapping_add(u32.wrapping_add(s1, s6), m[size(schedule[k + 11])])
        s12 = s12 ^ s1
        s12 = (s12 >> 8) | (s12 << 24)
        s11 = u32.wrapping_add(s11, s12)
        s6 = s6 ^ s11
        s6 = (s6 >> 7) | (s6 << 25)
        s2 = u32.wrapping_add(u32.wrapping_add(s2, s7), m[size(schedule[k + 12])])
        s13 = s13 ^ s2
        s13 = (s13 >> 16) | (s13 << 16)
        s8 = u32.wrapping_add(s8, s13)
        s7 = s7 ^ s8
        s7 = (s7 >> 12) | (s7 << 20)
        s2 = u32.wrapping_add(u32.wrapping_add(s2, s7), m[size(schedule[k + 13])])
        s13 = s13 ^ s2
        s13 = (s13 >> 8) | (s13 << 24)
        s8 = u32.wrapping_add(s8, s13)
        s7 = s7 ^ s8
        s7 = (s7 >> 7) | (s7 << 25)
        s3 = u32.wrapping_add(u32.wrapping_add(s3, s4), m[size(schedule[k + 14])])
        s14 = s14 ^ s3
        s14 = (s14 >> 16) | (s14 << 16)
        s9 = u32.wrapping_add(s9, s14)
        s4 = s4 ^ s9
        s4 = (s4 >> 12) | (s4 << 20)
        s3 = u32.wrapping_add(u32.wrapping_add(s3, s4), m[size(schedule[k + 15])])
        s14 = s14 ^ s3
        s14 = (s14 >> 8) | (s14 << 24)
        s9 = u32.wrapping_add(s9, s14)
        s4 = s4 ^ s9
        s4 = (s4 >> 7) | (s4 << 25)
    }
    s[0] = s0
    s[1] = s1
    s[2] = s2
    s[3] = s3
    s[4] = s4
    s[5] = s5
    s[6] = s6
    s[7] = s7
    s[8] = s8
    s[9] = s9
    s[10] = s10
    s[11] = s11
    s[12] = s12
    s[13] = s13
    s[14] = s14
    s[15] = s15
}

// The compression state: the chaining value, the first half of iv, and
// the counter, the block length and the flags.
fn state(cv: [8]u32, counter: u64, len: u32, flags: u32) -> [16]u32 {
    return [
        cv[0],                 cv[1],                       cv[2], cv[3],
        cv[4],                 cv[5],                       cv[6], cv[7],
        iv[0],                 iv[1],                       iv[2], iv[3],
        u32.truncate(counter), u32.truncate(counter >> 32), len,   flags,
    ]
}

// compress folds one block into a chaining value in place: the first
// half of the compression function's output, which is all a node that
// is not the root needs.
fn compress(cv: inout [8]u32, m: [16]u32, counter: u64, len: u32, flags: u32) {
    var s = state(cv, counter, len, flags)
    mix(&s, m)
    for i in 0..size(8) { cv[i] = s[i] ^ s[i + 8] }
}

// The whole 64-byte output of the compression function, which the root
// yields a block of for each value of the counter.
fn compress_wide(cv: [8]u32, m: [16]u32, counter: u64, len: u32, flags: u32) -> [16]u32 {
    var s = state(cv, counter, len, flags)
    mix(&s, m)
    for i in 0..size(8) {
        s[i] = s[i] ^ s[i + 8]
        s[i + 8] = s[i + 8] ^ cv[i]
    }
    return s
}

// A node of the tree just before it is compressed: a chunk's last
// block or a parent's two children. It yields a chaining value when it
// has a parent and the output when it is the root.
struct Node {
    cv: [8]u32
    m: [16]u32
    counter: u64
    len: u32
    flags: u32
}

fn (n: Node) chaining() -> [8]u32 {
    var cv = n.cv
    compress(&cv, n.m, n.counter, n.len, n.flags)
    return cv
}

/// A hash in progress, in one of the three modes.
pub struct Hasher {
    // The key words: iv, the key, or the hash of the context.
    key: [8]u32
    // The mode's flag, set on every compression.
    flags: u32
    // The chunk being filled: its chaining value, its index, and how
    // many of its blocks are compressed.
    cv: [8]u32
    counter: u64
    blocks: u32
    // The bytes not yet compressed. The last block of the input stays
    // here, full or not, because how it is compressed depends on
    // whether more follows.
    buf: [64]u8
    held: size
    // The chaining values of the completed subtrees, eight words each,
    // largest subtree first. There is room for 54, one per bit of the
    // chunk count: 2^54 chunks are 2^64 bytes.
    stack: [432]u32
    depth: size
}

fn start(key: [8]u32, flags: u32) -> Hasher {
    return Hasher{
        key: key,
        flags: flags,
        cv: key,
        counter: 0,
        blocks: 0,
        buf: [64]u8{},
        held: 0,
        stack: [432]u32{},
        depth: 0,
    }
}

fn key_words(key: string) -> [8]u32 {
    var words = [8]u32{}
    for i in 0..size(8) { words[i] = word(key, 4 * i) }
    return words
}

/// A fresh hasher for the plain hash.
pub fn new() -> Hasher {
    return start(iv, 0)
}

/// A fresh hasher for the keyed hash, a MAC under key, which must be
/// exactly 32 bytes: any other length is an error.
pub fn new_keyed(key: string) -> Result[Hasher, Error] {
    if key.len() != key_size { return Err(Error.KeyLength(got: key.len())) }
    return Ok(start(key_words(key), keyed_hash))
}

/// A fresh hasher for key derivation: what is fed to it is the key
/// material, and its output is a key for the purpose that context
/// names. The context should be hardcoded, unique to the application
/// and the use, and not chosen by a user.
pub fn new_derive_key(context: string) -> Hasher {
    var h = start(iv, derive_key_context)
    h.update(context)
    return start(key_words(h.sum()), derive_key_material)
}

/// The plain hash as a value, for the functions that take any hash:
/// `hmac.sum(blake3.hash, key, msg)`. It is a fresh hasher, which they
/// copy and never change. Where the choice is free, the keyed mode is
/// the better MAC and derive_key the better key derivation.
pub let hash: Hasher = new()

/// The digest of data, as 32 raw bytes.
pub fn sum(data: string) -> string {
    var h = new()
    h.update(data)
    return h.sum()
}

/// The digest of data in lowercase hex.
pub fn hex_sum(data: string) -> string {
    return hex.encode(sum(data))
}

/// The keyed hash of data under key, as 32 raw bytes: a MAC. The key
/// must be exactly 32 bytes. Compare tags with `hmac.equal`.
pub fn keyed(key: string, data: string) -> Result[string, Error] {
    var h = new_keyed(key)?
    h.update(data)
    return Ok(h.sum())
}

/// A 32-byte key derived from material for the purpose that context
/// names. The material must already be secret and high in entropy,
/// such as another key: this is not a password hash.
pub fn derive_key(context: string, material: string) -> string {
    return derive_key_len(context, material, digest_size)
}

/// derive_key with an output of n bytes.
pub fn derive_key_len(context: string, material: string, n: size) -> string {
    var h = new_derive_key(context)
    h.update(material)
    return h.sum_len(n)
}

// block compresses a full block of the current chunk, knowing that
// more input follows it, and closes the chunk when it was its last.
fn (h: inout Hasher) block(m: [16]u32) {
    var flags = h.flags
    if h.blocks == 0 { flags = flags | chunk_start }
    if h.blocks < 15 {
        compress(&h.cv, m, h.counter, 64, flags)
        h.blocks += 1
        return
    }
    compress(&h.cv, m, h.counter, 64, flags | chunk_end)
    h.counter += 1
    h.push_chunk()
    h.cv = h.key
    h.blocks = 0
}

// push_chunk adds the chaining value of a finished chunk to the stack.
// h.counter is the number of chunks so far, and each trailing zero bit
// in it is a subtree this chunk completes: its left half is on top of
// the stack and its right half is the value in hand.
fn (h: inout Hasher) push_chunk() {
    var cv = h.cv
    var total = h.counter
    while total & 1 == 0 {
        h.depth -= 1
        let at = 8 * h.depth
        var m = [16]u32{}
        for i in 0..size(8) {
            m[i] = h.stack[at + i]
            m[i + 8] = cv[i]
        }
        cv = h.key
        compress(&cv, m, 0, 64, h.flags | parent)
        total = total >> 1
    }
    let at = 8 * h.depth
    for i in 0..size(8) { h.stack[at + i] = cv[i] }
    h.depth += 1
}

/// Feeds data to the hash.
pub fn (h: inout Hasher) update(data: string) {
    let n = data.len()
    var at: size = 0
    if h.held > 0 {
        while h.held < 64 && at < n {
            h.buf[h.held] = data[at]
            h.held += 1
            at += 1
        }
        if at == n { return }
        // The buffer is full and more follows it.
        var m = [16]u32{}
        for i in 0..size(16) {
            let j = 4 * i
            m[i] = u32(h.buf[j]) | (u32(h.buf[j + 1]) << 8) | (u32(h.buf[j + 2]) << 16) | (u32(h.buf[j + 3]) << 24)
        }
        h.block(m)
        h.held = 0
    }
    // Whole blocks are compressed straight from data, all but the last:
    // that one waits in the buffer even when it is full.
    while at + 64 < n {
        let b = data[at..at + 64]
        var m = [16]u32{}
        for i in 0..size(16) { m[i] = word(b, 4 * i) }
        h.block(m)
        at += 64
    }
    while at < n {
        h.buf[h.held] = data[at]
        h.held += 1
        at += 1
    }
}

/// Feeds the bytes of an array or of a slice to the hash, as update
/// feeds those of a string: for a digest or a key held in an array.
pub fn (h: inout Hasher) update_bytes(data: []u8) {
    for i in 0..data.len() {
        if h.held == 64 {
            // The buffer is full and more follows it.
            var m = [16]u32{}
            for k in 0..size(16) {
                let j = 4 * k
                m[k] = u32(h.buf[j]) | (u32(h.buf[j + 1]) << 8) | (u32(h.buf[j + 2]) << 16) | (u32(h.buf[j + 3]) << 24)
            }
            h.block(m)
            h.held = 0
        }
        h.buf[h.held] = data[i]
        h.held += 1
    }
}

/// update, as the io.Writer interface spells it.
pub fn (h: inout Hasher) write(data: string) -> Result[(), io.Error] {
    h.update(data)
    return Ok(())
}

// The root of the tree over everything fed so far: the chunk in
// progress, folded with the stack from its top down.
fn (h: Hasher) root_node() -> Node {
    var m = [16]u32{}
    for i in 0..h.held { m[i / 4] = m[i / 4] | (u32(h.buf[i]) << u32(8 * (i % 4))) }
    var flags = h.flags | chunk_end
    if h.blocks == 0 { flags = flags | chunk_start }
    var node = Node{ cv: h.cv, m: m, counter: h.counter, len: u32(h.held), flags: flags }
    var left = h.depth
    while left > 0 {
        left -= 1
        let right = node.chaining()
        var pm = [16]u32{}
        for i in 0..size(8) {
            pm[i] = h.stack[8 * left + i]
            pm[i + 8] = right[i]
        }
        node = Node{ cv: h.key, m: pm, counter: 0, len: 64, flags: h.flags | parent }
    }
    return node
}

/// The digest of everything fed so far, as 32 raw bytes. The hasher
/// is unchanged and can take more.
pub fn (h: Hasher) sum() -> string {
    return h.sum_len(digest_size)
}

/// Writes the 32-byte digest of everything fed so far to the front
/// of out and leaves the rest of out as it was, allocating nothing.
/// The hasher is unchanged.
pub fn (h: Hasher) sum_into(out: inout [64]u8) {
    let node = h.root_node()
    let w = compress_wide(node.cv, node.m, 0, node.len, node.flags | root)
    for i in 0..digest_size { out[i] = u8.truncate(w[i / 4] >> u32(8 * (i % 4))) }
}

/// sum in lowercase hex.
pub fn (h: Hasher) hex_sum() -> string {
    return hex.encode(h.sum())
}

/// The size in bytes of the blocks the compression function works on:
/// 64. It is what HMAC pads its key to.
pub fn (h: Hasher) block_size() -> size {
    return block_size
}

/// The size in bytes of the digest `sum` returns: 32.
pub fn (h: Hasher) digest_size() -> size {
    return digest_size
}

/// The first n bytes of the output for everything fed so far, for any
/// n: `sum_len(32)` is `sum()`, and a shorter output is the start of a
/// longer one. The hasher is unchanged and can take more.
pub fn (h: Hasher) sum_len(n: size) -> string {
    var out = h.xof()
    return out.take(n)
}

/// The output for everything fed so far as a stream to read from, of
/// which `sum()` is the first 32 bytes. It is a snapshot: the hasher
/// is unchanged, and what it is fed later does not reach this Output.
pub fn (h: Hasher) xof() -> Output {
    return Output{ node: h.root_node(), pos: 0, cached: [16]u32{}, cached_at: 0, fresh: false }
}

/// The extendable output of a hash: a stream of bytes read in pieces
/// and from any offset. It is also an io.Reader, one that never ends
/// of its own accord, so read a counted number of bytes from it and
/// do not hand it to `io.read_all`.
pub struct Output {
    node: Node
    // The offset in the stream of the next byte to yield.
    pos: u64
    // The 64-byte block of the stream last computed, and its index.
    cached: [16]u32
    cached_at: u64
    fresh: bool
}

// The last offset of the stream: its blocks are numbered by a 64-bit
// counter, and the offset is kept in 64 bits as well.
let stream_end: u64 = 0xFFFF_FFFF_FFFF_FFFF

/// The next n bytes of the output. The stream ends 2^64 - 1 bytes
/// from its start, and only there is the result shorter than n.
pub fn (o: inout Output) take(n: size) -> string {
    var left = n
    if u64(left) > stream_end - o.pos { left = size(stream_end - o.pos) }
    var out = strbuf()
    while left > 0 {
        let index = o.pos / 64
        if !o.fresh || o.cached_at != index {
            o.cached = compress_wide(o.node.cv, o.node.m, index, o.node.len, o.node.flags | root)
            o.cached_at = index
            o.fresh = true
        }
        var i = size(o.pos % 64)
        var took: size = 0
        while i < 64 && took < left {
            let w = o.cached[i / 4]
            if i % 4 == 0 && left - took >= 4 {
                out.push_byte(u8.truncate(w))
                out.push_byte(u8.truncate(w >> 8))
                out.push_byte(u8.truncate(w >> 16))
                out.push_byte(u8.truncate(w >> 24))
                i += 4
                took += 4
            } else {
                out.push_byte(u8.truncate(w >> u32(8 * (i % 4))))
                i += 1
                took += 1
            }
        }
        left -= took
        o.pos += u64(took)
    }
    return out.into_string()
}

/// take, as the io.Reader interface spells it: max bytes each time,
/// never fewer before the end of the stream and never an error.
pub fn (o: inout Output) read(max: size) -> Result[string, io.Error] {
    return Ok(o.take(max))
}

/// Moves to the byte at offset `to` from the start of the stream, so
/// that the next read begins there. Any offset costs the same.
pub fn (o: inout Output) seek(to: u64) {
    o.pos = to
}

/// The offset in the stream of the next byte to be read.
pub fn (o: Output) position() -> u64 {
    return o.pos
}
