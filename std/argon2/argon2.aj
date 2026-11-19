// Argon2 (RFC 9106), version 1.3: the memory-hard function for
// hashing passwords and deriving keys from them, in its three kinds:
// Argon2id, Argon2i and Argon2d.
//
//   let salt = rand.bytes(16)
//   let key = argon2.id(password, salt, 3, 65536, 4, 32)?   // 3 passes over 64 MiB, 4 lanes
//
//   var p = argon2.params(argon2.Kind.Id, 3, 65536, 4)
//   p.secret = pepper
//   let tag = argon2.derive(p, password, salt, 32)?
//
// To store and check the passwords of users, use `password`, which
// picks the parameters, makes the salt, writes the encoded string that
// carries them and compares in constant time. This package is the
// function underneath, for a key derived from a passphrase or for a
// protocol that names Argon2 and its parameters.
//
// The cost is three numbers. `memory_kib` is the memory filled, in
// KiB, and is what makes a guess expensive for an attacker with
// graphics cards or custom chips: it is the number to raise first.
// `time` is the number of passes over that memory. `parallelism` is
// the number of lanes the memory is split into; it changes the result
// and is part of the parameters, like the others. Use Argon2id unless
// something names another: Argon2d reads memory at addresses that
// depend on the password from the first block, which resists
// time-memory trade-offs best and leaks through cache timing;
// Argon2i never does, and is weaker against trade-offs; Argon2id runs
// the first half of the first pass as Argon2i and the rest as Argon2d.
//
// The lanes of a slice are independent, and with a parallelism above
// one they are computed by as many tasks, on as many threads as the
// runtime has; the result is the same as computing them in turn, and
// `Params.tasks` set to false does that. What the tasks share is not
// one buffer: the language gives a mutable buffer to one task at a
// time, so the memory is held as one piece per lane and slice, each
// in a `sync.Mutex`. A task takes its own piece out for the time it
// fills it and copies each block it refers to out of another piece
// under that piece's lock. Two tasks that want one piece at once
// must not meet on the Mutex, which parks the second and hands it
// the lock when it next runs, a thousand times the copy it waits
// for: each piece has a flag beside it that a task takes first,
// trying again at once when it is taken. That costs a few percent
// over the lanes in turn and is repaid by the lanes running side by
// side.
//
// The memory is allocated once, as 8-byte words with nothing per
// block, and a call uses `memory_kib` KiB and little more; with tasks,
// a few KiB of stack per lane. Nothing here caps it: a request for
// 4 GiB allocates 4 GiB. `password` caps what an encoded string read
// from elsewhere may ask for.
//
// A parameter outside the ranges of the RFC is an error value: at
// least one pass, 1 to 2^24 - 1 lanes, at least 8 KiB of memory per
// lane, a tag of at least 4 bytes, and no input longer than 2^32 - 1
// bytes. The RFC recommends a salt of 16 bytes and this takes any,
// though the reference implementation refuses fewer than 8.
//
// Timing: Argon2d, and Argon2id after its first half pass, index
// memory by values derived from the password; that is the design, and
// the reason Argon2id starts as Argon2i. Nothing else branches or
// indexes on secret bytes. What is wiped before a call returns: the
// whole memory, the first hash H0 and every working block. What is
// not: the password, the salt, the secret and the tag, which are
// strings and immutable, and the BLAKE2b states that absorbed them,
// which are copies on the stack.
import "blake2"
import "subtle"
import "sync"
import "time"

/// The version of Argon2 this computes: 0x13, which is 1.3.
pub let version: size = 0x13

/// The three kinds of Argon2. The ordinal of each is the type number
/// of the RFC.
pub enum Kind {
    /// Argon2d: addresses depend on the password throughout.
    D
    /// Argon2i: addresses never depend on the password.
    I
    /// Argon2id: Argon2i for the first half of the first pass, then
    /// Argon2d. The one to use.
    Id
}

/// The name of a kind as encoded strings spell it: "argon2id".
pub fn (k: Kind) name() -> string {
    return match k {
        D  => "argon2d"
        I  => "argon2i"
        Id => "argon2id"
    }
}

/// What can be wrong with a request.
pub enum Error {
    /// A pass count of zero, or above 2^32 - 1.
    Time(got: size)
    /// Fewer than 8 KiB of memory per lane, or more than 2^32 - 1 KiB:
    /// `got` was asked for with `lanes` lanes.
    Memory(got: size, lanes: size)
    /// No lanes, or more than 2^24 - 1.
    Parallelism(got: size)
    /// A tag shorter than 4 bytes or longer than 2^32 - 1.
    TagLength(got: size)
    /// A password, salt, secret or associated data longer than
    /// 2^32 - 1 bytes; `what` names it.
    InputTooLong(what: string, got: size)
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        Time(got)               => f"argon2: {got} passes, where 1 to 4294967295 can be asked for"
        Memory(got, lanes)      => f"argon2: {got} KiB of memory for {lanes} lanes, where 8 KiB per lane to 4294967295 KiB can be asked for"
        Parallelism(got)        => f"argon2: {got} lanes, where 1 to 16777215 can be asked for"
        TagLength(got)          => f"argon2: a tag of {got} bytes, where 4 to 4294967295 can be asked for"
        InputTooLong(what, got) => f"argon2: a {what} of {got} bytes is longer than 4294967295"
    }
}

/// Everything a call takes besides the password, the salt and the
/// length of the tag.
pub struct Params {
    /// Which Argon2.
    pub kind: Kind
    /// The number of passes over the memory, at least 1.
    pub time: size
    /// The memory to fill, in KiB: at least 8 per lane. It is rounded
    /// down to a multiple of four blocks per lane.
    pub memory_kib: size
    /// The number of lanes, at least 1.
    pub parallelism: size
    /// A secret key mixed in, a pepper kept apart from the stored
    /// hashes; empty for none.
    pub secret: string
    /// Associated data mixed in; empty for none.
    pub data: string
    /// Whether the lanes are computed by tasks when there are several.
    /// The result is the same either way.
    pub tasks: bool
}

/// Parameters with no secret and no associated data, and the lanes
/// computed by tasks.
pub fn params(kind: Kind, time: size, memory_kib: size, parallelism: size) -> Params {
    return Params{ kind: kind, time: time, memory_kib: memory_kib, parallelism: parallelism, secret: "", data: "", tasks: true }
}

/// n bytes of Argon2id from password and salt, by `time` passes over
/// `memory_kib` KiB in `parallelism` lanes: `argon2.id(password, salt,
/// 3, 65536, 4, 32)`. A parameter out of range is an error.
pub fn id(password: string, salt: string, time: size, memory_kib: size, parallelism: size, n: size) -> Result[string, Error] {
    return derive(params(Kind.Id, time, memory_kib, parallelism), password, salt, n)
}

/// n bytes of Argon2i, whose memory accesses never depend on the
/// password. Use `id` unless something names this one.
pub fn i(password: string, salt: string, time: size, memory_kib: size, parallelism: size, n: size) -> Result[string, Error] {
    return derive(params(Kind.I, time, memory_kib, parallelism), password, salt, n)
}

/// n bytes of Argon2d, whose memory accesses depend on the password
/// throughout. Use `id` unless something names this one.
pub fn d(password: string, salt: string, time: size, memory_kib: size, parallelism: size, n: size) -> Result[string, Error] {
    return derive(params(Kind.D, time, memory_kib, parallelism), password, salt, n)
}

// The largest value of the 32-bit fields of the RFC.
let max32: size = 0xFFFF_FFFF

/// Whether p and a tag of n bytes are within the ranges of the RFC,
/// without computing anything: what `derive` checks first.
pub fn check(p: Params, n: size) -> Result[(), Error] {
    if p.time < 1 || p.time > max32 { return Err(Error.Time(got: p.time)) }
    if p.parallelism < 1 || p.parallelism > 0xFF_FFFF { return Err(Error.Parallelism(got: p.parallelism)) }
    if p.memory_kib < 8 * p.parallelism || p.memory_kib > max32 {
        return Err(Error.Memory(got: p.memory_kib, lanes: p.parallelism))
    }
    if n < 4 || n > max32 { return Err(Error.TagLength(got: n)) }
    if p.secret.len() > max32 { return Err(Error.InputTooLong(what: "secret", got: p.secret.len())) }
    if p.data.len() > max32 { return Err(Error.InputTooLong(what: "associated data", got: p.data.len())) }
    return Ok(())
}

// The geometry of a call: the memory is `lanes` rows of `q` blocks,
// each row cut into four slices of `seg` blocks.
struct Shape {
    kind: size
    passes: size
    lanes: size
    q: size
    seg: size
    blocks: size
}

// The four little-endian bytes of x.
fn le32(x: size) -> [4]u8 {
    return [u8.truncate(x), u8.truncate(x >> 8), u8.truncate(x >> 16), u8.truncate(x >> 24)]
}

fn blake(n: size) -> blake2.Blake2b {
    return blake2.new_b(n) or panic("argon2: a BLAKE2b digest of 1 to 64 bytes")
}

// The hash of variable length H' of the RFC: n bytes from input,
// appended to out. Up to 64 bytes it is BLAKE2b of that length over
// the length and the input; beyond, a chain of BLAKE2b-512 each
// giving 32 bytes, and a last one giving what is left.
fn long_hash(input: []u8, n: size, out: inout List[u8]) {
    var v = [64]u8{}
    var h = blake(if n <= 64 { n } else { 64 })
    h.update_bytes(le32(n))
    h.update_bytes(input)
    h.sum_into(&v)
    subtle.wipe(&h)
    if n <= 64 {
        for k in 0..n { out.push(v[k]) }
        subtle.wipe(&v)
        return
    }
    for k in 0..size(32) { out.push(v[k]) }
    var left = n - 32
    while left > 64 {
        var next = blake2.hash_b512.copy()
        next.update_bytes(v)
        next.sum_into(&v)
        for k in 0..size(32) { out.push(v[k]) }
        left -= 32
    }
    var last = blake(left)
    last.update_bytes(v)
    last.sum_into(&v)
    for k in 0..left { out.push(v[k]) }
    subtle.wipe(&v)
}

// permute applies the permutation of the block function to the 128
// words of b: the round of BLAKE2b without a message, with its
// addition replaced by a + b + 2 * lo(a) * lo(b), over the eight rows
// of sixteen words and then over the eight columns. The words live in
// locals for the time of the call and every step is written out: this
// is where all of the time goes.
fn permute(b: inout [128]u64) {
    // generated: load the words (scripts/hashgen/gen_blake2.py)
    var r0 = b[0]
    var r1 = b[1]
    var r2 = b[2]
    var r3 = b[3]
    var r4 = b[4]
    var r5 = b[5]
    var r6 = b[6]
    var r7 = b[7]
    var r8 = b[8]
    var r9 = b[9]
    var r10 = b[10]
    var r11 = b[11]
    var r12 = b[12]
    var r13 = b[13]
    var r14 = b[14]
    var r15 = b[15]
    var r16 = b[16]
    var r17 = b[17]
    var r18 = b[18]
    var r19 = b[19]
    var r20 = b[20]
    var r21 = b[21]
    var r22 = b[22]
    var r23 = b[23]
    var r24 = b[24]
    var r25 = b[25]
    var r26 = b[26]
    var r27 = b[27]
    var r28 = b[28]
    var r29 = b[29]
    var r30 = b[30]
    var r31 = b[31]
    var r32 = b[32]
    var r33 = b[33]
    var r34 = b[34]
    var r35 = b[35]
    var r36 = b[36]
    var r37 = b[37]
    var r38 = b[38]
    var r39 = b[39]
    var r40 = b[40]
    var r41 = b[41]
    var r42 = b[42]
    var r43 = b[43]
    var r44 = b[44]
    var r45 = b[45]
    var r46 = b[46]
    var r47 = b[47]
    var r48 = b[48]
    var r49 = b[49]
    var r50 = b[50]
    var r51 = b[51]
    var r52 = b[52]
    var r53 = b[53]
    var r54 = b[54]
    var r55 = b[55]
    var r56 = b[56]
    var r57 = b[57]
    var r58 = b[58]
    var r59 = b[59]
    var r60 = b[60]
    var r61 = b[61]
    var r62 = b[62]
    var r63 = b[63]
    var r64 = b[64]
    var r65 = b[65]
    var r66 = b[66]
    var r67 = b[67]
    var r68 = b[68]
    var r69 = b[69]
    var r70 = b[70]
    var r71 = b[71]
    var r72 = b[72]
    var r73 = b[73]
    var r74 = b[74]
    var r75 = b[75]
    var r76 = b[76]
    var r77 = b[77]
    var r78 = b[78]
    var r79 = b[79]
    var r80 = b[80]
    var r81 = b[81]
    var r82 = b[82]
    var r83 = b[83]
    var r84 = b[84]
    var r85 = b[85]
    var r86 = b[86]
    var r87 = b[87]
    var r88 = b[88]
    var r89 = b[89]
    var r90 = b[90]
    var r91 = b[91]
    var r92 = b[92]
    var r93 = b[93]
    var r94 = b[94]
    var r95 = b[95]
    var r96 = b[96]
    var r97 = b[97]
    var r98 = b[98]
    var r99 = b[99]
    var r100 = b[100]
    var r101 = b[101]
    var r102 = b[102]
    var r103 = b[103]
    var r104 = b[104]
    var r105 = b[105]
    var r106 = b[106]
    var r107 = b[107]
    var r108 = b[108]
    var r109 = b[109]
    var r110 = b[110]
    var r111 = b[111]
    var r112 = b[112]
    var r113 = b[113]
    var r114 = b[114]
    var r115 = b[115]
    var r116 = b[116]
    var r117 = b[117]
    var r118 = b[118]
    var r119 = b[119]
    var r120 = b[120]
    var r121 = b[121]
    var r122 = b[122]
    var r123 = b[123]
    var r124 = b[124]
    var r125 = b[125]
    var r126 = b[126]
    var r127 = b[127]
    // end of generated
    // generated: the permutation of Argon2 (scripts/hashgen/gen_blake2.py)
    // Row 0.
    r0 = u64.wrapping_add(u64.wrapping_add(r0, r4), u64.wrapping_mul((r0 & 0xFFFF_FFFF) << 1, r4 & 0xFFFF_FFFF))
    r12 = r12 ^ r0
    r12 = (r12 >> 32) | (r12 << 32)
    r8 = u64.wrapping_add(u64.wrapping_add(r8, r12), u64.wrapping_mul((r8 & 0xFFFF_FFFF) << 1, r12 & 0xFFFF_FFFF))
    r4 = r4 ^ r8
    r4 = (r4 >> 24) | (r4 << 40)
    r0 = u64.wrapping_add(u64.wrapping_add(r0, r4), u64.wrapping_mul((r0 & 0xFFFF_FFFF) << 1, r4 & 0xFFFF_FFFF))
    r12 = r12 ^ r0
    r12 = (r12 >> 16) | (r12 << 48)
    r8 = u64.wrapping_add(u64.wrapping_add(r8, r12), u64.wrapping_mul((r8 & 0xFFFF_FFFF) << 1, r12 & 0xFFFF_FFFF))
    r4 = r4 ^ r8
    r4 = (r4 >> 63) | (r4 << 1)
    r1 = u64.wrapping_add(u64.wrapping_add(r1, r5), u64.wrapping_mul((r1 & 0xFFFF_FFFF) << 1, r5 & 0xFFFF_FFFF))
    r13 = r13 ^ r1
    r13 = (r13 >> 32) | (r13 << 32)
    r9 = u64.wrapping_add(u64.wrapping_add(r9, r13), u64.wrapping_mul((r9 & 0xFFFF_FFFF) << 1, r13 & 0xFFFF_FFFF))
    r5 = r5 ^ r9
    r5 = (r5 >> 24) | (r5 << 40)
    r1 = u64.wrapping_add(u64.wrapping_add(r1, r5), u64.wrapping_mul((r1 & 0xFFFF_FFFF) << 1, r5 & 0xFFFF_FFFF))
    r13 = r13 ^ r1
    r13 = (r13 >> 16) | (r13 << 48)
    r9 = u64.wrapping_add(u64.wrapping_add(r9, r13), u64.wrapping_mul((r9 & 0xFFFF_FFFF) << 1, r13 & 0xFFFF_FFFF))
    r5 = r5 ^ r9
    r5 = (r5 >> 63) | (r5 << 1)
    r2 = u64.wrapping_add(u64.wrapping_add(r2, r6), u64.wrapping_mul((r2 & 0xFFFF_FFFF) << 1, r6 & 0xFFFF_FFFF))
    r14 = r14 ^ r2
    r14 = (r14 >> 32) | (r14 << 32)
    r10 = u64.wrapping_add(u64.wrapping_add(r10, r14), u64.wrapping_mul((r10 & 0xFFFF_FFFF) << 1, r14 & 0xFFFF_FFFF))
    r6 = r6 ^ r10
    r6 = (r6 >> 24) | (r6 << 40)
    r2 = u64.wrapping_add(u64.wrapping_add(r2, r6), u64.wrapping_mul((r2 & 0xFFFF_FFFF) << 1, r6 & 0xFFFF_FFFF))
    r14 = r14 ^ r2
    r14 = (r14 >> 16) | (r14 << 48)
    r10 = u64.wrapping_add(u64.wrapping_add(r10, r14), u64.wrapping_mul((r10 & 0xFFFF_FFFF) << 1, r14 & 0xFFFF_FFFF))
    r6 = r6 ^ r10
    r6 = (r6 >> 63) | (r6 << 1)
    r3 = u64.wrapping_add(u64.wrapping_add(r3, r7), u64.wrapping_mul((r3 & 0xFFFF_FFFF) << 1, r7 & 0xFFFF_FFFF))
    r15 = r15 ^ r3
    r15 = (r15 >> 32) | (r15 << 32)
    r11 = u64.wrapping_add(u64.wrapping_add(r11, r15), u64.wrapping_mul((r11 & 0xFFFF_FFFF) << 1, r15 & 0xFFFF_FFFF))
    r7 = r7 ^ r11
    r7 = (r7 >> 24) | (r7 << 40)
    r3 = u64.wrapping_add(u64.wrapping_add(r3, r7), u64.wrapping_mul((r3 & 0xFFFF_FFFF) << 1, r7 & 0xFFFF_FFFF))
    r15 = r15 ^ r3
    r15 = (r15 >> 16) | (r15 << 48)
    r11 = u64.wrapping_add(u64.wrapping_add(r11, r15), u64.wrapping_mul((r11 & 0xFFFF_FFFF) << 1, r15 & 0xFFFF_FFFF))
    r7 = r7 ^ r11
    r7 = (r7 >> 63) | (r7 << 1)
    r0 = u64.wrapping_add(u64.wrapping_add(r0, r5), u64.wrapping_mul((r0 & 0xFFFF_FFFF) << 1, r5 & 0xFFFF_FFFF))
    r15 = r15 ^ r0
    r15 = (r15 >> 32) | (r15 << 32)
    r10 = u64.wrapping_add(u64.wrapping_add(r10, r15), u64.wrapping_mul((r10 & 0xFFFF_FFFF) << 1, r15 & 0xFFFF_FFFF))
    r5 = r5 ^ r10
    r5 = (r5 >> 24) | (r5 << 40)
    r0 = u64.wrapping_add(u64.wrapping_add(r0, r5), u64.wrapping_mul((r0 & 0xFFFF_FFFF) << 1, r5 & 0xFFFF_FFFF))
    r15 = r15 ^ r0
    r15 = (r15 >> 16) | (r15 << 48)
    r10 = u64.wrapping_add(u64.wrapping_add(r10, r15), u64.wrapping_mul((r10 & 0xFFFF_FFFF) << 1, r15 & 0xFFFF_FFFF))
    r5 = r5 ^ r10
    r5 = (r5 >> 63) | (r5 << 1)
    r1 = u64.wrapping_add(u64.wrapping_add(r1, r6), u64.wrapping_mul((r1 & 0xFFFF_FFFF) << 1, r6 & 0xFFFF_FFFF))
    r12 = r12 ^ r1
    r12 = (r12 >> 32) | (r12 << 32)
    r11 = u64.wrapping_add(u64.wrapping_add(r11, r12), u64.wrapping_mul((r11 & 0xFFFF_FFFF) << 1, r12 & 0xFFFF_FFFF))
    r6 = r6 ^ r11
    r6 = (r6 >> 24) | (r6 << 40)
    r1 = u64.wrapping_add(u64.wrapping_add(r1, r6), u64.wrapping_mul((r1 & 0xFFFF_FFFF) << 1, r6 & 0xFFFF_FFFF))
    r12 = r12 ^ r1
    r12 = (r12 >> 16) | (r12 << 48)
    r11 = u64.wrapping_add(u64.wrapping_add(r11, r12), u64.wrapping_mul((r11 & 0xFFFF_FFFF) << 1, r12 & 0xFFFF_FFFF))
    r6 = r6 ^ r11
    r6 = (r6 >> 63) | (r6 << 1)
    r2 = u64.wrapping_add(u64.wrapping_add(r2, r7), u64.wrapping_mul((r2 & 0xFFFF_FFFF) << 1, r7 & 0xFFFF_FFFF))
    r13 = r13 ^ r2
    r13 = (r13 >> 32) | (r13 << 32)
    r8 = u64.wrapping_add(u64.wrapping_add(r8, r13), u64.wrapping_mul((r8 & 0xFFFF_FFFF) << 1, r13 & 0xFFFF_FFFF))
    r7 = r7 ^ r8
    r7 = (r7 >> 24) | (r7 << 40)
    r2 = u64.wrapping_add(u64.wrapping_add(r2, r7), u64.wrapping_mul((r2 & 0xFFFF_FFFF) << 1, r7 & 0xFFFF_FFFF))
    r13 = r13 ^ r2
    r13 = (r13 >> 16) | (r13 << 48)
    r8 = u64.wrapping_add(u64.wrapping_add(r8, r13), u64.wrapping_mul((r8 & 0xFFFF_FFFF) << 1, r13 & 0xFFFF_FFFF))
    r7 = r7 ^ r8
    r7 = (r7 >> 63) | (r7 << 1)
    r3 = u64.wrapping_add(u64.wrapping_add(r3, r4), u64.wrapping_mul((r3 & 0xFFFF_FFFF) << 1, r4 & 0xFFFF_FFFF))
    r14 = r14 ^ r3
    r14 = (r14 >> 32) | (r14 << 32)
    r9 = u64.wrapping_add(u64.wrapping_add(r9, r14), u64.wrapping_mul((r9 & 0xFFFF_FFFF) << 1, r14 & 0xFFFF_FFFF))
    r4 = r4 ^ r9
    r4 = (r4 >> 24) | (r4 << 40)
    r3 = u64.wrapping_add(u64.wrapping_add(r3, r4), u64.wrapping_mul((r3 & 0xFFFF_FFFF) << 1, r4 & 0xFFFF_FFFF))
    r14 = r14 ^ r3
    r14 = (r14 >> 16) | (r14 << 48)
    r9 = u64.wrapping_add(u64.wrapping_add(r9, r14), u64.wrapping_mul((r9 & 0xFFFF_FFFF) << 1, r14 & 0xFFFF_FFFF))
    r4 = r4 ^ r9
    r4 = (r4 >> 63) | (r4 << 1)
    // Row 1.
    r16 = u64.wrapping_add(u64.wrapping_add(r16, r20), u64.wrapping_mul((r16 & 0xFFFF_FFFF) << 1, r20 & 0xFFFF_FFFF))
    r28 = r28 ^ r16
    r28 = (r28 >> 32) | (r28 << 32)
    r24 = u64.wrapping_add(u64.wrapping_add(r24, r28), u64.wrapping_mul((r24 & 0xFFFF_FFFF) << 1, r28 & 0xFFFF_FFFF))
    r20 = r20 ^ r24
    r20 = (r20 >> 24) | (r20 << 40)
    r16 = u64.wrapping_add(u64.wrapping_add(r16, r20), u64.wrapping_mul((r16 & 0xFFFF_FFFF) << 1, r20 & 0xFFFF_FFFF))
    r28 = r28 ^ r16
    r28 = (r28 >> 16) | (r28 << 48)
    r24 = u64.wrapping_add(u64.wrapping_add(r24, r28), u64.wrapping_mul((r24 & 0xFFFF_FFFF) << 1, r28 & 0xFFFF_FFFF))
    r20 = r20 ^ r24
    r20 = (r20 >> 63) | (r20 << 1)
    r17 = u64.wrapping_add(u64.wrapping_add(r17, r21), u64.wrapping_mul((r17 & 0xFFFF_FFFF) << 1, r21 & 0xFFFF_FFFF))
    r29 = r29 ^ r17
    r29 = (r29 >> 32) | (r29 << 32)
    r25 = u64.wrapping_add(u64.wrapping_add(r25, r29), u64.wrapping_mul((r25 & 0xFFFF_FFFF) << 1, r29 & 0xFFFF_FFFF))
    r21 = r21 ^ r25
    r21 = (r21 >> 24) | (r21 << 40)
    r17 = u64.wrapping_add(u64.wrapping_add(r17, r21), u64.wrapping_mul((r17 & 0xFFFF_FFFF) << 1, r21 & 0xFFFF_FFFF))
    r29 = r29 ^ r17
    r29 = (r29 >> 16) | (r29 << 48)
    r25 = u64.wrapping_add(u64.wrapping_add(r25, r29), u64.wrapping_mul((r25 & 0xFFFF_FFFF) << 1, r29 & 0xFFFF_FFFF))
    r21 = r21 ^ r25
    r21 = (r21 >> 63) | (r21 << 1)
    r18 = u64.wrapping_add(u64.wrapping_add(r18, r22), u64.wrapping_mul((r18 & 0xFFFF_FFFF) << 1, r22 & 0xFFFF_FFFF))
    r30 = r30 ^ r18
    r30 = (r30 >> 32) | (r30 << 32)
    r26 = u64.wrapping_add(u64.wrapping_add(r26, r30), u64.wrapping_mul((r26 & 0xFFFF_FFFF) << 1, r30 & 0xFFFF_FFFF))
    r22 = r22 ^ r26
    r22 = (r22 >> 24) | (r22 << 40)
    r18 = u64.wrapping_add(u64.wrapping_add(r18, r22), u64.wrapping_mul((r18 & 0xFFFF_FFFF) << 1, r22 & 0xFFFF_FFFF))
    r30 = r30 ^ r18
    r30 = (r30 >> 16) | (r30 << 48)
    r26 = u64.wrapping_add(u64.wrapping_add(r26, r30), u64.wrapping_mul((r26 & 0xFFFF_FFFF) << 1, r30 & 0xFFFF_FFFF))
    r22 = r22 ^ r26
    r22 = (r22 >> 63) | (r22 << 1)
    r19 = u64.wrapping_add(u64.wrapping_add(r19, r23), u64.wrapping_mul((r19 & 0xFFFF_FFFF) << 1, r23 & 0xFFFF_FFFF))
    r31 = r31 ^ r19
    r31 = (r31 >> 32) | (r31 << 32)
    r27 = u64.wrapping_add(u64.wrapping_add(r27, r31), u64.wrapping_mul((r27 & 0xFFFF_FFFF) << 1, r31 & 0xFFFF_FFFF))
    r23 = r23 ^ r27
    r23 = (r23 >> 24) | (r23 << 40)
    r19 = u64.wrapping_add(u64.wrapping_add(r19, r23), u64.wrapping_mul((r19 & 0xFFFF_FFFF) << 1, r23 & 0xFFFF_FFFF))
    r31 = r31 ^ r19
    r31 = (r31 >> 16) | (r31 << 48)
    r27 = u64.wrapping_add(u64.wrapping_add(r27, r31), u64.wrapping_mul((r27 & 0xFFFF_FFFF) << 1, r31 & 0xFFFF_FFFF))
    r23 = r23 ^ r27
    r23 = (r23 >> 63) | (r23 << 1)
    r16 = u64.wrapping_add(u64.wrapping_add(r16, r21), u64.wrapping_mul((r16 & 0xFFFF_FFFF) << 1, r21 & 0xFFFF_FFFF))
    r31 = r31 ^ r16
    r31 = (r31 >> 32) | (r31 << 32)
    r26 = u64.wrapping_add(u64.wrapping_add(r26, r31), u64.wrapping_mul((r26 & 0xFFFF_FFFF) << 1, r31 & 0xFFFF_FFFF))
    r21 = r21 ^ r26
    r21 = (r21 >> 24) | (r21 << 40)
    r16 = u64.wrapping_add(u64.wrapping_add(r16, r21), u64.wrapping_mul((r16 & 0xFFFF_FFFF) << 1, r21 & 0xFFFF_FFFF))
    r31 = r31 ^ r16
    r31 = (r31 >> 16) | (r31 << 48)
    r26 = u64.wrapping_add(u64.wrapping_add(r26, r31), u64.wrapping_mul((r26 & 0xFFFF_FFFF) << 1, r31 & 0xFFFF_FFFF))
    r21 = r21 ^ r26
    r21 = (r21 >> 63) | (r21 << 1)
    r17 = u64.wrapping_add(u64.wrapping_add(r17, r22), u64.wrapping_mul((r17 & 0xFFFF_FFFF) << 1, r22 & 0xFFFF_FFFF))
    r28 = r28 ^ r17
    r28 = (r28 >> 32) | (r28 << 32)
    r27 = u64.wrapping_add(u64.wrapping_add(r27, r28), u64.wrapping_mul((r27 & 0xFFFF_FFFF) << 1, r28 & 0xFFFF_FFFF))
    r22 = r22 ^ r27
    r22 = (r22 >> 24) | (r22 << 40)
    r17 = u64.wrapping_add(u64.wrapping_add(r17, r22), u64.wrapping_mul((r17 & 0xFFFF_FFFF) << 1, r22 & 0xFFFF_FFFF))
    r28 = r28 ^ r17
    r28 = (r28 >> 16) | (r28 << 48)
    r27 = u64.wrapping_add(u64.wrapping_add(r27, r28), u64.wrapping_mul((r27 & 0xFFFF_FFFF) << 1, r28 & 0xFFFF_FFFF))
    r22 = r22 ^ r27
    r22 = (r22 >> 63) | (r22 << 1)
    r18 = u64.wrapping_add(u64.wrapping_add(r18, r23), u64.wrapping_mul((r18 & 0xFFFF_FFFF) << 1, r23 & 0xFFFF_FFFF))
    r29 = r29 ^ r18
    r29 = (r29 >> 32) | (r29 << 32)
    r24 = u64.wrapping_add(u64.wrapping_add(r24, r29), u64.wrapping_mul((r24 & 0xFFFF_FFFF) << 1, r29 & 0xFFFF_FFFF))
    r23 = r23 ^ r24
    r23 = (r23 >> 24) | (r23 << 40)
    r18 = u64.wrapping_add(u64.wrapping_add(r18, r23), u64.wrapping_mul((r18 & 0xFFFF_FFFF) << 1, r23 & 0xFFFF_FFFF))
    r29 = r29 ^ r18
    r29 = (r29 >> 16) | (r29 << 48)
    r24 = u64.wrapping_add(u64.wrapping_add(r24, r29), u64.wrapping_mul((r24 & 0xFFFF_FFFF) << 1, r29 & 0xFFFF_FFFF))
    r23 = r23 ^ r24
    r23 = (r23 >> 63) | (r23 << 1)
    r19 = u64.wrapping_add(u64.wrapping_add(r19, r20), u64.wrapping_mul((r19 & 0xFFFF_FFFF) << 1, r20 & 0xFFFF_FFFF))
    r30 = r30 ^ r19
    r30 = (r30 >> 32) | (r30 << 32)
    r25 = u64.wrapping_add(u64.wrapping_add(r25, r30), u64.wrapping_mul((r25 & 0xFFFF_FFFF) << 1, r30 & 0xFFFF_FFFF))
    r20 = r20 ^ r25
    r20 = (r20 >> 24) | (r20 << 40)
    r19 = u64.wrapping_add(u64.wrapping_add(r19, r20), u64.wrapping_mul((r19 & 0xFFFF_FFFF) << 1, r20 & 0xFFFF_FFFF))
    r30 = r30 ^ r19
    r30 = (r30 >> 16) | (r30 << 48)
    r25 = u64.wrapping_add(u64.wrapping_add(r25, r30), u64.wrapping_mul((r25 & 0xFFFF_FFFF) << 1, r30 & 0xFFFF_FFFF))
    r20 = r20 ^ r25
    r20 = (r20 >> 63) | (r20 << 1)
    // Row 2.
    r32 = u64.wrapping_add(u64.wrapping_add(r32, r36), u64.wrapping_mul((r32 & 0xFFFF_FFFF) << 1, r36 & 0xFFFF_FFFF))
    r44 = r44 ^ r32
    r44 = (r44 >> 32) | (r44 << 32)
    r40 = u64.wrapping_add(u64.wrapping_add(r40, r44), u64.wrapping_mul((r40 & 0xFFFF_FFFF) << 1, r44 & 0xFFFF_FFFF))
    r36 = r36 ^ r40
    r36 = (r36 >> 24) | (r36 << 40)
    r32 = u64.wrapping_add(u64.wrapping_add(r32, r36), u64.wrapping_mul((r32 & 0xFFFF_FFFF) << 1, r36 & 0xFFFF_FFFF))
    r44 = r44 ^ r32
    r44 = (r44 >> 16) | (r44 << 48)
    r40 = u64.wrapping_add(u64.wrapping_add(r40, r44), u64.wrapping_mul((r40 & 0xFFFF_FFFF) << 1, r44 & 0xFFFF_FFFF))
    r36 = r36 ^ r40
    r36 = (r36 >> 63) | (r36 << 1)
    r33 = u64.wrapping_add(u64.wrapping_add(r33, r37), u64.wrapping_mul((r33 & 0xFFFF_FFFF) << 1, r37 & 0xFFFF_FFFF))
    r45 = r45 ^ r33
    r45 = (r45 >> 32) | (r45 << 32)
    r41 = u64.wrapping_add(u64.wrapping_add(r41, r45), u64.wrapping_mul((r41 & 0xFFFF_FFFF) << 1, r45 & 0xFFFF_FFFF))
    r37 = r37 ^ r41
    r37 = (r37 >> 24) | (r37 << 40)
    r33 = u64.wrapping_add(u64.wrapping_add(r33, r37), u64.wrapping_mul((r33 & 0xFFFF_FFFF) << 1, r37 & 0xFFFF_FFFF))
    r45 = r45 ^ r33
    r45 = (r45 >> 16) | (r45 << 48)
    r41 = u64.wrapping_add(u64.wrapping_add(r41, r45), u64.wrapping_mul((r41 & 0xFFFF_FFFF) << 1, r45 & 0xFFFF_FFFF))
    r37 = r37 ^ r41
    r37 = (r37 >> 63) | (r37 << 1)
    r34 = u64.wrapping_add(u64.wrapping_add(r34, r38), u64.wrapping_mul((r34 & 0xFFFF_FFFF) << 1, r38 & 0xFFFF_FFFF))
    r46 = r46 ^ r34
    r46 = (r46 >> 32) | (r46 << 32)
    r42 = u64.wrapping_add(u64.wrapping_add(r42, r46), u64.wrapping_mul((r42 & 0xFFFF_FFFF) << 1, r46 & 0xFFFF_FFFF))
    r38 = r38 ^ r42
    r38 = (r38 >> 24) | (r38 << 40)
    r34 = u64.wrapping_add(u64.wrapping_add(r34, r38), u64.wrapping_mul((r34 & 0xFFFF_FFFF) << 1, r38 & 0xFFFF_FFFF))
    r46 = r46 ^ r34
    r46 = (r46 >> 16) | (r46 << 48)
    r42 = u64.wrapping_add(u64.wrapping_add(r42, r46), u64.wrapping_mul((r42 & 0xFFFF_FFFF) << 1, r46 & 0xFFFF_FFFF))
    r38 = r38 ^ r42
    r38 = (r38 >> 63) | (r38 << 1)
    r35 = u64.wrapping_add(u64.wrapping_add(r35, r39), u64.wrapping_mul((r35 & 0xFFFF_FFFF) << 1, r39 & 0xFFFF_FFFF))
    r47 = r47 ^ r35
    r47 = (r47 >> 32) | (r47 << 32)
    r43 = u64.wrapping_add(u64.wrapping_add(r43, r47), u64.wrapping_mul((r43 & 0xFFFF_FFFF) << 1, r47 & 0xFFFF_FFFF))
    r39 = r39 ^ r43
    r39 = (r39 >> 24) | (r39 << 40)
    r35 = u64.wrapping_add(u64.wrapping_add(r35, r39), u64.wrapping_mul((r35 & 0xFFFF_FFFF) << 1, r39 & 0xFFFF_FFFF))
    r47 = r47 ^ r35
    r47 = (r47 >> 16) | (r47 << 48)
    r43 = u64.wrapping_add(u64.wrapping_add(r43, r47), u64.wrapping_mul((r43 & 0xFFFF_FFFF) << 1, r47 & 0xFFFF_FFFF))
    r39 = r39 ^ r43
    r39 = (r39 >> 63) | (r39 << 1)
    r32 = u64.wrapping_add(u64.wrapping_add(r32, r37), u64.wrapping_mul((r32 & 0xFFFF_FFFF) << 1, r37 & 0xFFFF_FFFF))
    r47 = r47 ^ r32
    r47 = (r47 >> 32) | (r47 << 32)
    r42 = u64.wrapping_add(u64.wrapping_add(r42, r47), u64.wrapping_mul((r42 & 0xFFFF_FFFF) << 1, r47 & 0xFFFF_FFFF))
    r37 = r37 ^ r42
    r37 = (r37 >> 24) | (r37 << 40)
    r32 = u64.wrapping_add(u64.wrapping_add(r32, r37), u64.wrapping_mul((r32 & 0xFFFF_FFFF) << 1, r37 & 0xFFFF_FFFF))
    r47 = r47 ^ r32
    r47 = (r47 >> 16) | (r47 << 48)
    r42 = u64.wrapping_add(u64.wrapping_add(r42, r47), u64.wrapping_mul((r42 & 0xFFFF_FFFF) << 1, r47 & 0xFFFF_FFFF))
    r37 = r37 ^ r42
    r37 = (r37 >> 63) | (r37 << 1)
    r33 = u64.wrapping_add(u64.wrapping_add(r33, r38), u64.wrapping_mul((r33 & 0xFFFF_FFFF) << 1, r38 & 0xFFFF_FFFF))
    r44 = r44 ^ r33
    r44 = (r44 >> 32) | (r44 << 32)
    r43 = u64.wrapping_add(u64.wrapping_add(r43, r44), u64.wrapping_mul((r43 & 0xFFFF_FFFF) << 1, r44 & 0xFFFF_FFFF))
    r38 = r38 ^ r43
    r38 = (r38 >> 24) | (r38 << 40)
    r33 = u64.wrapping_add(u64.wrapping_add(r33, r38), u64.wrapping_mul((r33 & 0xFFFF_FFFF) << 1, r38 & 0xFFFF_FFFF))
    r44 = r44 ^ r33
    r44 = (r44 >> 16) | (r44 << 48)
    r43 = u64.wrapping_add(u64.wrapping_add(r43, r44), u64.wrapping_mul((r43 & 0xFFFF_FFFF) << 1, r44 & 0xFFFF_FFFF))
    r38 = r38 ^ r43
    r38 = (r38 >> 63) | (r38 << 1)
    r34 = u64.wrapping_add(u64.wrapping_add(r34, r39), u64.wrapping_mul((r34 & 0xFFFF_FFFF) << 1, r39 & 0xFFFF_FFFF))
    r45 = r45 ^ r34
    r45 = (r45 >> 32) | (r45 << 32)
    r40 = u64.wrapping_add(u64.wrapping_add(r40, r45), u64.wrapping_mul((r40 & 0xFFFF_FFFF) << 1, r45 & 0xFFFF_FFFF))
    r39 = r39 ^ r40
    r39 = (r39 >> 24) | (r39 << 40)
    r34 = u64.wrapping_add(u64.wrapping_add(r34, r39), u64.wrapping_mul((r34 & 0xFFFF_FFFF) << 1, r39 & 0xFFFF_FFFF))
    r45 = r45 ^ r34
    r45 = (r45 >> 16) | (r45 << 48)
    r40 = u64.wrapping_add(u64.wrapping_add(r40, r45), u64.wrapping_mul((r40 & 0xFFFF_FFFF) << 1, r45 & 0xFFFF_FFFF))
    r39 = r39 ^ r40
    r39 = (r39 >> 63) | (r39 << 1)
    r35 = u64.wrapping_add(u64.wrapping_add(r35, r36), u64.wrapping_mul((r35 & 0xFFFF_FFFF) << 1, r36 & 0xFFFF_FFFF))
    r46 = r46 ^ r35
    r46 = (r46 >> 32) | (r46 << 32)
    r41 = u64.wrapping_add(u64.wrapping_add(r41, r46), u64.wrapping_mul((r41 & 0xFFFF_FFFF) << 1, r46 & 0xFFFF_FFFF))
    r36 = r36 ^ r41
    r36 = (r36 >> 24) | (r36 << 40)
    r35 = u64.wrapping_add(u64.wrapping_add(r35, r36), u64.wrapping_mul((r35 & 0xFFFF_FFFF) << 1, r36 & 0xFFFF_FFFF))
    r46 = r46 ^ r35
    r46 = (r46 >> 16) | (r46 << 48)
    r41 = u64.wrapping_add(u64.wrapping_add(r41, r46), u64.wrapping_mul((r41 & 0xFFFF_FFFF) << 1, r46 & 0xFFFF_FFFF))
    r36 = r36 ^ r41
    r36 = (r36 >> 63) | (r36 << 1)
    // Row 3.
    r48 = u64.wrapping_add(u64.wrapping_add(r48, r52), u64.wrapping_mul((r48 & 0xFFFF_FFFF) << 1, r52 & 0xFFFF_FFFF))
    r60 = r60 ^ r48
    r60 = (r60 >> 32) | (r60 << 32)
    r56 = u64.wrapping_add(u64.wrapping_add(r56, r60), u64.wrapping_mul((r56 & 0xFFFF_FFFF) << 1, r60 & 0xFFFF_FFFF))
    r52 = r52 ^ r56
    r52 = (r52 >> 24) | (r52 << 40)
    r48 = u64.wrapping_add(u64.wrapping_add(r48, r52), u64.wrapping_mul((r48 & 0xFFFF_FFFF) << 1, r52 & 0xFFFF_FFFF))
    r60 = r60 ^ r48
    r60 = (r60 >> 16) | (r60 << 48)
    r56 = u64.wrapping_add(u64.wrapping_add(r56, r60), u64.wrapping_mul((r56 & 0xFFFF_FFFF) << 1, r60 & 0xFFFF_FFFF))
    r52 = r52 ^ r56
    r52 = (r52 >> 63) | (r52 << 1)
    r49 = u64.wrapping_add(u64.wrapping_add(r49, r53), u64.wrapping_mul((r49 & 0xFFFF_FFFF) << 1, r53 & 0xFFFF_FFFF))
    r61 = r61 ^ r49
    r61 = (r61 >> 32) | (r61 << 32)
    r57 = u64.wrapping_add(u64.wrapping_add(r57, r61), u64.wrapping_mul((r57 & 0xFFFF_FFFF) << 1, r61 & 0xFFFF_FFFF))
    r53 = r53 ^ r57
    r53 = (r53 >> 24) | (r53 << 40)
    r49 = u64.wrapping_add(u64.wrapping_add(r49, r53), u64.wrapping_mul((r49 & 0xFFFF_FFFF) << 1, r53 & 0xFFFF_FFFF))
    r61 = r61 ^ r49
    r61 = (r61 >> 16) | (r61 << 48)
    r57 = u64.wrapping_add(u64.wrapping_add(r57, r61), u64.wrapping_mul((r57 & 0xFFFF_FFFF) << 1, r61 & 0xFFFF_FFFF))
    r53 = r53 ^ r57
    r53 = (r53 >> 63) | (r53 << 1)
    r50 = u64.wrapping_add(u64.wrapping_add(r50, r54), u64.wrapping_mul((r50 & 0xFFFF_FFFF) << 1, r54 & 0xFFFF_FFFF))
    r62 = r62 ^ r50
    r62 = (r62 >> 32) | (r62 << 32)
    r58 = u64.wrapping_add(u64.wrapping_add(r58, r62), u64.wrapping_mul((r58 & 0xFFFF_FFFF) << 1, r62 & 0xFFFF_FFFF))
    r54 = r54 ^ r58
    r54 = (r54 >> 24) | (r54 << 40)
    r50 = u64.wrapping_add(u64.wrapping_add(r50, r54), u64.wrapping_mul((r50 & 0xFFFF_FFFF) << 1, r54 & 0xFFFF_FFFF))
    r62 = r62 ^ r50
    r62 = (r62 >> 16) | (r62 << 48)
    r58 = u64.wrapping_add(u64.wrapping_add(r58, r62), u64.wrapping_mul((r58 & 0xFFFF_FFFF) << 1, r62 & 0xFFFF_FFFF))
    r54 = r54 ^ r58
    r54 = (r54 >> 63) | (r54 << 1)
    r51 = u64.wrapping_add(u64.wrapping_add(r51, r55), u64.wrapping_mul((r51 & 0xFFFF_FFFF) << 1, r55 & 0xFFFF_FFFF))
    r63 = r63 ^ r51
    r63 = (r63 >> 32) | (r63 << 32)
    r59 = u64.wrapping_add(u64.wrapping_add(r59, r63), u64.wrapping_mul((r59 & 0xFFFF_FFFF) << 1, r63 & 0xFFFF_FFFF))
    r55 = r55 ^ r59
    r55 = (r55 >> 24) | (r55 << 40)
    r51 = u64.wrapping_add(u64.wrapping_add(r51, r55), u64.wrapping_mul((r51 & 0xFFFF_FFFF) << 1, r55 & 0xFFFF_FFFF))
    r63 = r63 ^ r51
    r63 = (r63 >> 16) | (r63 << 48)
    r59 = u64.wrapping_add(u64.wrapping_add(r59, r63), u64.wrapping_mul((r59 & 0xFFFF_FFFF) << 1, r63 & 0xFFFF_FFFF))
    r55 = r55 ^ r59
    r55 = (r55 >> 63) | (r55 << 1)
    r48 = u64.wrapping_add(u64.wrapping_add(r48, r53), u64.wrapping_mul((r48 & 0xFFFF_FFFF) << 1, r53 & 0xFFFF_FFFF))
    r63 = r63 ^ r48
    r63 = (r63 >> 32) | (r63 << 32)
    r58 = u64.wrapping_add(u64.wrapping_add(r58, r63), u64.wrapping_mul((r58 & 0xFFFF_FFFF) << 1, r63 & 0xFFFF_FFFF))
    r53 = r53 ^ r58
    r53 = (r53 >> 24) | (r53 << 40)
    r48 = u64.wrapping_add(u64.wrapping_add(r48, r53), u64.wrapping_mul((r48 & 0xFFFF_FFFF) << 1, r53 & 0xFFFF_FFFF))
    r63 = r63 ^ r48
    r63 = (r63 >> 16) | (r63 << 48)
    r58 = u64.wrapping_add(u64.wrapping_add(r58, r63), u64.wrapping_mul((r58 & 0xFFFF_FFFF) << 1, r63 & 0xFFFF_FFFF))
    r53 = r53 ^ r58
    r53 = (r53 >> 63) | (r53 << 1)
    r49 = u64.wrapping_add(u64.wrapping_add(r49, r54), u64.wrapping_mul((r49 & 0xFFFF_FFFF) << 1, r54 & 0xFFFF_FFFF))
    r60 = r60 ^ r49
    r60 = (r60 >> 32) | (r60 << 32)
    r59 = u64.wrapping_add(u64.wrapping_add(r59, r60), u64.wrapping_mul((r59 & 0xFFFF_FFFF) << 1, r60 & 0xFFFF_FFFF))
    r54 = r54 ^ r59
    r54 = (r54 >> 24) | (r54 << 40)
    r49 = u64.wrapping_add(u64.wrapping_add(r49, r54), u64.wrapping_mul((r49 & 0xFFFF_FFFF) << 1, r54 & 0xFFFF_FFFF))
    r60 = r60 ^ r49
    r60 = (r60 >> 16) | (r60 << 48)
    r59 = u64.wrapping_add(u64.wrapping_add(r59, r60), u64.wrapping_mul((r59 & 0xFFFF_FFFF) << 1, r60 & 0xFFFF_FFFF))
    r54 = r54 ^ r59
    r54 = (r54 >> 63) | (r54 << 1)
    r50 = u64.wrapping_add(u64.wrapping_add(r50, r55), u64.wrapping_mul((r50 & 0xFFFF_FFFF) << 1, r55 & 0xFFFF_FFFF))
    r61 = r61 ^ r50
    r61 = (r61 >> 32) | (r61 << 32)
    r56 = u64.wrapping_add(u64.wrapping_add(r56, r61), u64.wrapping_mul((r56 & 0xFFFF_FFFF) << 1, r61 & 0xFFFF_FFFF))
    r55 = r55 ^ r56
    r55 = (r55 >> 24) | (r55 << 40)
    r50 = u64.wrapping_add(u64.wrapping_add(r50, r55), u64.wrapping_mul((r50 & 0xFFFF_FFFF) << 1, r55 & 0xFFFF_FFFF))
    r61 = r61 ^ r50
    r61 = (r61 >> 16) | (r61 << 48)
    r56 = u64.wrapping_add(u64.wrapping_add(r56, r61), u64.wrapping_mul((r56 & 0xFFFF_FFFF) << 1, r61 & 0xFFFF_FFFF))
    r55 = r55 ^ r56
    r55 = (r55 >> 63) | (r55 << 1)
    r51 = u64.wrapping_add(u64.wrapping_add(r51, r52), u64.wrapping_mul((r51 & 0xFFFF_FFFF) << 1, r52 & 0xFFFF_FFFF))
    r62 = r62 ^ r51
    r62 = (r62 >> 32) | (r62 << 32)
    r57 = u64.wrapping_add(u64.wrapping_add(r57, r62), u64.wrapping_mul((r57 & 0xFFFF_FFFF) << 1, r62 & 0xFFFF_FFFF))
    r52 = r52 ^ r57
    r52 = (r52 >> 24) | (r52 << 40)
    r51 = u64.wrapping_add(u64.wrapping_add(r51, r52), u64.wrapping_mul((r51 & 0xFFFF_FFFF) << 1, r52 & 0xFFFF_FFFF))
    r62 = r62 ^ r51
    r62 = (r62 >> 16) | (r62 << 48)
    r57 = u64.wrapping_add(u64.wrapping_add(r57, r62), u64.wrapping_mul((r57 & 0xFFFF_FFFF) << 1, r62 & 0xFFFF_FFFF))
    r52 = r52 ^ r57
    r52 = (r52 >> 63) | (r52 << 1)
    // Row 4.
    r64 = u64.wrapping_add(u64.wrapping_add(r64, r68), u64.wrapping_mul((r64 & 0xFFFF_FFFF) << 1, r68 & 0xFFFF_FFFF))
    r76 = r76 ^ r64
    r76 = (r76 >> 32) | (r76 << 32)
    r72 = u64.wrapping_add(u64.wrapping_add(r72, r76), u64.wrapping_mul((r72 & 0xFFFF_FFFF) << 1, r76 & 0xFFFF_FFFF))
    r68 = r68 ^ r72
    r68 = (r68 >> 24) | (r68 << 40)
    r64 = u64.wrapping_add(u64.wrapping_add(r64, r68), u64.wrapping_mul((r64 & 0xFFFF_FFFF) << 1, r68 & 0xFFFF_FFFF))
    r76 = r76 ^ r64
    r76 = (r76 >> 16) | (r76 << 48)
    r72 = u64.wrapping_add(u64.wrapping_add(r72, r76), u64.wrapping_mul((r72 & 0xFFFF_FFFF) << 1, r76 & 0xFFFF_FFFF))
    r68 = r68 ^ r72
    r68 = (r68 >> 63) | (r68 << 1)
    r65 = u64.wrapping_add(u64.wrapping_add(r65, r69), u64.wrapping_mul((r65 & 0xFFFF_FFFF) << 1, r69 & 0xFFFF_FFFF))
    r77 = r77 ^ r65
    r77 = (r77 >> 32) | (r77 << 32)
    r73 = u64.wrapping_add(u64.wrapping_add(r73, r77), u64.wrapping_mul((r73 & 0xFFFF_FFFF) << 1, r77 & 0xFFFF_FFFF))
    r69 = r69 ^ r73
    r69 = (r69 >> 24) | (r69 << 40)
    r65 = u64.wrapping_add(u64.wrapping_add(r65, r69), u64.wrapping_mul((r65 & 0xFFFF_FFFF) << 1, r69 & 0xFFFF_FFFF))
    r77 = r77 ^ r65
    r77 = (r77 >> 16) | (r77 << 48)
    r73 = u64.wrapping_add(u64.wrapping_add(r73, r77), u64.wrapping_mul((r73 & 0xFFFF_FFFF) << 1, r77 & 0xFFFF_FFFF))
    r69 = r69 ^ r73
    r69 = (r69 >> 63) | (r69 << 1)
    r66 = u64.wrapping_add(u64.wrapping_add(r66, r70), u64.wrapping_mul((r66 & 0xFFFF_FFFF) << 1, r70 & 0xFFFF_FFFF))
    r78 = r78 ^ r66
    r78 = (r78 >> 32) | (r78 << 32)
    r74 = u64.wrapping_add(u64.wrapping_add(r74, r78), u64.wrapping_mul((r74 & 0xFFFF_FFFF) << 1, r78 & 0xFFFF_FFFF))
    r70 = r70 ^ r74
    r70 = (r70 >> 24) | (r70 << 40)
    r66 = u64.wrapping_add(u64.wrapping_add(r66, r70), u64.wrapping_mul((r66 & 0xFFFF_FFFF) << 1, r70 & 0xFFFF_FFFF))
    r78 = r78 ^ r66
    r78 = (r78 >> 16) | (r78 << 48)
    r74 = u64.wrapping_add(u64.wrapping_add(r74, r78), u64.wrapping_mul((r74 & 0xFFFF_FFFF) << 1, r78 & 0xFFFF_FFFF))
    r70 = r70 ^ r74
    r70 = (r70 >> 63) | (r70 << 1)
    r67 = u64.wrapping_add(u64.wrapping_add(r67, r71), u64.wrapping_mul((r67 & 0xFFFF_FFFF) << 1, r71 & 0xFFFF_FFFF))
    r79 = r79 ^ r67
    r79 = (r79 >> 32) | (r79 << 32)
    r75 = u64.wrapping_add(u64.wrapping_add(r75, r79), u64.wrapping_mul((r75 & 0xFFFF_FFFF) << 1, r79 & 0xFFFF_FFFF))
    r71 = r71 ^ r75
    r71 = (r71 >> 24) | (r71 << 40)
    r67 = u64.wrapping_add(u64.wrapping_add(r67, r71), u64.wrapping_mul((r67 & 0xFFFF_FFFF) << 1, r71 & 0xFFFF_FFFF))
    r79 = r79 ^ r67
    r79 = (r79 >> 16) | (r79 << 48)
    r75 = u64.wrapping_add(u64.wrapping_add(r75, r79), u64.wrapping_mul((r75 & 0xFFFF_FFFF) << 1, r79 & 0xFFFF_FFFF))
    r71 = r71 ^ r75
    r71 = (r71 >> 63) | (r71 << 1)
    r64 = u64.wrapping_add(u64.wrapping_add(r64, r69), u64.wrapping_mul((r64 & 0xFFFF_FFFF) << 1, r69 & 0xFFFF_FFFF))
    r79 = r79 ^ r64
    r79 = (r79 >> 32) | (r79 << 32)
    r74 = u64.wrapping_add(u64.wrapping_add(r74, r79), u64.wrapping_mul((r74 & 0xFFFF_FFFF) << 1, r79 & 0xFFFF_FFFF))
    r69 = r69 ^ r74
    r69 = (r69 >> 24) | (r69 << 40)
    r64 = u64.wrapping_add(u64.wrapping_add(r64, r69), u64.wrapping_mul((r64 & 0xFFFF_FFFF) << 1, r69 & 0xFFFF_FFFF))
    r79 = r79 ^ r64
    r79 = (r79 >> 16) | (r79 << 48)
    r74 = u64.wrapping_add(u64.wrapping_add(r74, r79), u64.wrapping_mul((r74 & 0xFFFF_FFFF) << 1, r79 & 0xFFFF_FFFF))
    r69 = r69 ^ r74
    r69 = (r69 >> 63) | (r69 << 1)
    r65 = u64.wrapping_add(u64.wrapping_add(r65, r70), u64.wrapping_mul((r65 & 0xFFFF_FFFF) << 1, r70 & 0xFFFF_FFFF))
    r76 = r76 ^ r65
    r76 = (r76 >> 32) | (r76 << 32)
    r75 = u64.wrapping_add(u64.wrapping_add(r75, r76), u64.wrapping_mul((r75 & 0xFFFF_FFFF) << 1, r76 & 0xFFFF_FFFF))
    r70 = r70 ^ r75
    r70 = (r70 >> 24) | (r70 << 40)
    r65 = u64.wrapping_add(u64.wrapping_add(r65, r70), u64.wrapping_mul((r65 & 0xFFFF_FFFF) << 1, r70 & 0xFFFF_FFFF))
    r76 = r76 ^ r65
    r76 = (r76 >> 16) | (r76 << 48)
    r75 = u64.wrapping_add(u64.wrapping_add(r75, r76), u64.wrapping_mul((r75 & 0xFFFF_FFFF) << 1, r76 & 0xFFFF_FFFF))
    r70 = r70 ^ r75
    r70 = (r70 >> 63) | (r70 << 1)
    r66 = u64.wrapping_add(u64.wrapping_add(r66, r71), u64.wrapping_mul((r66 & 0xFFFF_FFFF) << 1, r71 & 0xFFFF_FFFF))
    r77 = r77 ^ r66
    r77 = (r77 >> 32) | (r77 << 32)
    r72 = u64.wrapping_add(u64.wrapping_add(r72, r77), u64.wrapping_mul((r72 & 0xFFFF_FFFF) << 1, r77 & 0xFFFF_FFFF))
    r71 = r71 ^ r72
    r71 = (r71 >> 24) | (r71 << 40)
    r66 = u64.wrapping_add(u64.wrapping_add(r66, r71), u64.wrapping_mul((r66 & 0xFFFF_FFFF) << 1, r71 & 0xFFFF_FFFF))
    r77 = r77 ^ r66
    r77 = (r77 >> 16) | (r77 << 48)
    r72 = u64.wrapping_add(u64.wrapping_add(r72, r77), u64.wrapping_mul((r72 & 0xFFFF_FFFF) << 1, r77 & 0xFFFF_FFFF))
    r71 = r71 ^ r72
    r71 = (r71 >> 63) | (r71 << 1)
    r67 = u64.wrapping_add(u64.wrapping_add(r67, r68), u64.wrapping_mul((r67 & 0xFFFF_FFFF) << 1, r68 & 0xFFFF_FFFF))
    r78 = r78 ^ r67
    r78 = (r78 >> 32) | (r78 << 32)
    r73 = u64.wrapping_add(u64.wrapping_add(r73, r78), u64.wrapping_mul((r73 & 0xFFFF_FFFF) << 1, r78 & 0xFFFF_FFFF))
    r68 = r68 ^ r73
    r68 = (r68 >> 24) | (r68 << 40)
    r67 = u64.wrapping_add(u64.wrapping_add(r67, r68), u64.wrapping_mul((r67 & 0xFFFF_FFFF) << 1, r68 & 0xFFFF_FFFF))
    r78 = r78 ^ r67
    r78 = (r78 >> 16) | (r78 << 48)
    r73 = u64.wrapping_add(u64.wrapping_add(r73, r78), u64.wrapping_mul((r73 & 0xFFFF_FFFF) << 1, r78 & 0xFFFF_FFFF))
    r68 = r68 ^ r73
    r68 = (r68 >> 63) | (r68 << 1)
    // Row 5.
    r80 = u64.wrapping_add(u64.wrapping_add(r80, r84), u64.wrapping_mul((r80 & 0xFFFF_FFFF) << 1, r84 & 0xFFFF_FFFF))
    r92 = r92 ^ r80
    r92 = (r92 >> 32) | (r92 << 32)
    r88 = u64.wrapping_add(u64.wrapping_add(r88, r92), u64.wrapping_mul((r88 & 0xFFFF_FFFF) << 1, r92 & 0xFFFF_FFFF))
    r84 = r84 ^ r88
    r84 = (r84 >> 24) | (r84 << 40)
    r80 = u64.wrapping_add(u64.wrapping_add(r80, r84), u64.wrapping_mul((r80 & 0xFFFF_FFFF) << 1, r84 & 0xFFFF_FFFF))
    r92 = r92 ^ r80
    r92 = (r92 >> 16) | (r92 << 48)
    r88 = u64.wrapping_add(u64.wrapping_add(r88, r92), u64.wrapping_mul((r88 & 0xFFFF_FFFF) << 1, r92 & 0xFFFF_FFFF))
    r84 = r84 ^ r88
    r84 = (r84 >> 63) | (r84 << 1)
    r81 = u64.wrapping_add(u64.wrapping_add(r81, r85), u64.wrapping_mul((r81 & 0xFFFF_FFFF) << 1, r85 & 0xFFFF_FFFF))
    r93 = r93 ^ r81
    r93 = (r93 >> 32) | (r93 << 32)
    r89 = u64.wrapping_add(u64.wrapping_add(r89, r93), u64.wrapping_mul((r89 & 0xFFFF_FFFF) << 1, r93 & 0xFFFF_FFFF))
    r85 = r85 ^ r89
    r85 = (r85 >> 24) | (r85 << 40)
    r81 = u64.wrapping_add(u64.wrapping_add(r81, r85), u64.wrapping_mul((r81 & 0xFFFF_FFFF) << 1, r85 & 0xFFFF_FFFF))
    r93 = r93 ^ r81
    r93 = (r93 >> 16) | (r93 << 48)
    r89 = u64.wrapping_add(u64.wrapping_add(r89, r93), u64.wrapping_mul((r89 & 0xFFFF_FFFF) << 1, r93 & 0xFFFF_FFFF))
    r85 = r85 ^ r89
    r85 = (r85 >> 63) | (r85 << 1)
    r82 = u64.wrapping_add(u64.wrapping_add(r82, r86), u64.wrapping_mul((r82 & 0xFFFF_FFFF) << 1, r86 & 0xFFFF_FFFF))
    r94 = r94 ^ r82
    r94 = (r94 >> 32) | (r94 << 32)
    r90 = u64.wrapping_add(u64.wrapping_add(r90, r94), u64.wrapping_mul((r90 & 0xFFFF_FFFF) << 1, r94 & 0xFFFF_FFFF))
    r86 = r86 ^ r90
    r86 = (r86 >> 24) | (r86 << 40)
    r82 = u64.wrapping_add(u64.wrapping_add(r82, r86), u64.wrapping_mul((r82 & 0xFFFF_FFFF) << 1, r86 & 0xFFFF_FFFF))
    r94 = r94 ^ r82
    r94 = (r94 >> 16) | (r94 << 48)
    r90 = u64.wrapping_add(u64.wrapping_add(r90, r94), u64.wrapping_mul((r90 & 0xFFFF_FFFF) << 1, r94 & 0xFFFF_FFFF))
    r86 = r86 ^ r90
    r86 = (r86 >> 63) | (r86 << 1)
    r83 = u64.wrapping_add(u64.wrapping_add(r83, r87), u64.wrapping_mul((r83 & 0xFFFF_FFFF) << 1, r87 & 0xFFFF_FFFF))
    r95 = r95 ^ r83
    r95 = (r95 >> 32) | (r95 << 32)
    r91 = u64.wrapping_add(u64.wrapping_add(r91, r95), u64.wrapping_mul((r91 & 0xFFFF_FFFF) << 1, r95 & 0xFFFF_FFFF))
    r87 = r87 ^ r91
    r87 = (r87 >> 24) | (r87 << 40)
    r83 = u64.wrapping_add(u64.wrapping_add(r83, r87), u64.wrapping_mul((r83 & 0xFFFF_FFFF) << 1, r87 & 0xFFFF_FFFF))
    r95 = r95 ^ r83
    r95 = (r95 >> 16) | (r95 << 48)
    r91 = u64.wrapping_add(u64.wrapping_add(r91, r95), u64.wrapping_mul((r91 & 0xFFFF_FFFF) << 1, r95 & 0xFFFF_FFFF))
    r87 = r87 ^ r91
    r87 = (r87 >> 63) | (r87 << 1)
    r80 = u64.wrapping_add(u64.wrapping_add(r80, r85), u64.wrapping_mul((r80 & 0xFFFF_FFFF) << 1, r85 & 0xFFFF_FFFF))
    r95 = r95 ^ r80
    r95 = (r95 >> 32) | (r95 << 32)
    r90 = u64.wrapping_add(u64.wrapping_add(r90, r95), u64.wrapping_mul((r90 & 0xFFFF_FFFF) << 1, r95 & 0xFFFF_FFFF))
    r85 = r85 ^ r90
    r85 = (r85 >> 24) | (r85 << 40)
    r80 = u64.wrapping_add(u64.wrapping_add(r80, r85), u64.wrapping_mul((r80 & 0xFFFF_FFFF) << 1, r85 & 0xFFFF_FFFF))
    r95 = r95 ^ r80
    r95 = (r95 >> 16) | (r95 << 48)
    r90 = u64.wrapping_add(u64.wrapping_add(r90, r95), u64.wrapping_mul((r90 & 0xFFFF_FFFF) << 1, r95 & 0xFFFF_FFFF))
    r85 = r85 ^ r90
    r85 = (r85 >> 63) | (r85 << 1)
    r81 = u64.wrapping_add(u64.wrapping_add(r81, r86), u64.wrapping_mul((r81 & 0xFFFF_FFFF) << 1, r86 & 0xFFFF_FFFF))
    r92 = r92 ^ r81
    r92 = (r92 >> 32) | (r92 << 32)
    r91 = u64.wrapping_add(u64.wrapping_add(r91, r92), u64.wrapping_mul((r91 & 0xFFFF_FFFF) << 1, r92 & 0xFFFF_FFFF))
    r86 = r86 ^ r91
    r86 = (r86 >> 24) | (r86 << 40)
    r81 = u64.wrapping_add(u64.wrapping_add(r81, r86), u64.wrapping_mul((r81 & 0xFFFF_FFFF) << 1, r86 & 0xFFFF_FFFF))
    r92 = r92 ^ r81
    r92 = (r92 >> 16) | (r92 << 48)
    r91 = u64.wrapping_add(u64.wrapping_add(r91, r92), u64.wrapping_mul((r91 & 0xFFFF_FFFF) << 1, r92 & 0xFFFF_FFFF))
    r86 = r86 ^ r91
    r86 = (r86 >> 63) | (r86 << 1)
    r82 = u64.wrapping_add(u64.wrapping_add(r82, r87), u64.wrapping_mul((r82 & 0xFFFF_FFFF) << 1, r87 & 0xFFFF_FFFF))
    r93 = r93 ^ r82
    r93 = (r93 >> 32) | (r93 << 32)
    r88 = u64.wrapping_add(u64.wrapping_add(r88, r93), u64.wrapping_mul((r88 & 0xFFFF_FFFF) << 1, r93 & 0xFFFF_FFFF))
    r87 = r87 ^ r88
    r87 = (r87 >> 24) | (r87 << 40)
    r82 = u64.wrapping_add(u64.wrapping_add(r82, r87), u64.wrapping_mul((r82 & 0xFFFF_FFFF) << 1, r87 & 0xFFFF_FFFF))
    r93 = r93 ^ r82
    r93 = (r93 >> 16) | (r93 << 48)
    r88 = u64.wrapping_add(u64.wrapping_add(r88, r93), u64.wrapping_mul((r88 & 0xFFFF_FFFF) << 1, r93 & 0xFFFF_FFFF))
    r87 = r87 ^ r88
    r87 = (r87 >> 63) | (r87 << 1)
    r83 = u64.wrapping_add(u64.wrapping_add(r83, r84), u64.wrapping_mul((r83 & 0xFFFF_FFFF) << 1, r84 & 0xFFFF_FFFF))
    r94 = r94 ^ r83
    r94 = (r94 >> 32) | (r94 << 32)
    r89 = u64.wrapping_add(u64.wrapping_add(r89, r94), u64.wrapping_mul((r89 & 0xFFFF_FFFF) << 1, r94 & 0xFFFF_FFFF))
    r84 = r84 ^ r89
    r84 = (r84 >> 24) | (r84 << 40)
    r83 = u64.wrapping_add(u64.wrapping_add(r83, r84), u64.wrapping_mul((r83 & 0xFFFF_FFFF) << 1, r84 & 0xFFFF_FFFF))
    r94 = r94 ^ r83
    r94 = (r94 >> 16) | (r94 << 48)
    r89 = u64.wrapping_add(u64.wrapping_add(r89, r94), u64.wrapping_mul((r89 & 0xFFFF_FFFF) << 1, r94 & 0xFFFF_FFFF))
    r84 = r84 ^ r89
    r84 = (r84 >> 63) | (r84 << 1)
    // Row 6.
    r96 = u64.wrapping_add(u64.wrapping_add(r96, r100), u64.wrapping_mul((r96 & 0xFFFF_FFFF) << 1, r100 & 0xFFFF_FFFF))
    r108 = r108 ^ r96
    r108 = (r108 >> 32) | (r108 << 32)
    r104 = u64.wrapping_add(u64.wrapping_add(r104, r108), u64.wrapping_mul((r104 & 0xFFFF_FFFF) << 1, r108 & 0xFFFF_FFFF))
    r100 = r100 ^ r104
    r100 = (r100 >> 24) | (r100 << 40)
    r96 = u64.wrapping_add(u64.wrapping_add(r96, r100), u64.wrapping_mul((r96 & 0xFFFF_FFFF) << 1, r100 & 0xFFFF_FFFF))
    r108 = r108 ^ r96
    r108 = (r108 >> 16) | (r108 << 48)
    r104 = u64.wrapping_add(u64.wrapping_add(r104, r108), u64.wrapping_mul((r104 & 0xFFFF_FFFF) << 1, r108 & 0xFFFF_FFFF))
    r100 = r100 ^ r104
    r100 = (r100 >> 63) | (r100 << 1)
    r97 = u64.wrapping_add(u64.wrapping_add(r97, r101), u64.wrapping_mul((r97 & 0xFFFF_FFFF) << 1, r101 & 0xFFFF_FFFF))
    r109 = r109 ^ r97
    r109 = (r109 >> 32) | (r109 << 32)
    r105 = u64.wrapping_add(u64.wrapping_add(r105, r109), u64.wrapping_mul((r105 & 0xFFFF_FFFF) << 1, r109 & 0xFFFF_FFFF))
    r101 = r101 ^ r105
    r101 = (r101 >> 24) | (r101 << 40)
    r97 = u64.wrapping_add(u64.wrapping_add(r97, r101), u64.wrapping_mul((r97 & 0xFFFF_FFFF) << 1, r101 & 0xFFFF_FFFF))
    r109 = r109 ^ r97
    r109 = (r109 >> 16) | (r109 << 48)
    r105 = u64.wrapping_add(u64.wrapping_add(r105, r109), u64.wrapping_mul((r105 & 0xFFFF_FFFF) << 1, r109 & 0xFFFF_FFFF))
    r101 = r101 ^ r105
    r101 = (r101 >> 63) | (r101 << 1)
    r98 = u64.wrapping_add(u64.wrapping_add(r98, r102), u64.wrapping_mul((r98 & 0xFFFF_FFFF) << 1, r102 & 0xFFFF_FFFF))
    r110 = r110 ^ r98
    r110 = (r110 >> 32) | (r110 << 32)
    r106 = u64.wrapping_add(u64.wrapping_add(r106, r110), u64.wrapping_mul((r106 & 0xFFFF_FFFF) << 1, r110 & 0xFFFF_FFFF))
    r102 = r102 ^ r106
    r102 = (r102 >> 24) | (r102 << 40)
    r98 = u64.wrapping_add(u64.wrapping_add(r98, r102), u64.wrapping_mul((r98 & 0xFFFF_FFFF) << 1, r102 & 0xFFFF_FFFF))
    r110 = r110 ^ r98
    r110 = (r110 >> 16) | (r110 << 48)
    r106 = u64.wrapping_add(u64.wrapping_add(r106, r110), u64.wrapping_mul((r106 & 0xFFFF_FFFF) << 1, r110 & 0xFFFF_FFFF))
    r102 = r102 ^ r106
    r102 = (r102 >> 63) | (r102 << 1)
    r99 = u64.wrapping_add(u64.wrapping_add(r99, r103), u64.wrapping_mul((r99 & 0xFFFF_FFFF) << 1, r103 & 0xFFFF_FFFF))
    r111 = r111 ^ r99
    r111 = (r111 >> 32) | (r111 << 32)
    r107 = u64.wrapping_add(u64.wrapping_add(r107, r111), u64.wrapping_mul((r107 & 0xFFFF_FFFF) << 1, r111 & 0xFFFF_FFFF))
    r103 = r103 ^ r107
    r103 = (r103 >> 24) | (r103 << 40)
    r99 = u64.wrapping_add(u64.wrapping_add(r99, r103), u64.wrapping_mul((r99 & 0xFFFF_FFFF) << 1, r103 & 0xFFFF_FFFF))
    r111 = r111 ^ r99
    r111 = (r111 >> 16) | (r111 << 48)
    r107 = u64.wrapping_add(u64.wrapping_add(r107, r111), u64.wrapping_mul((r107 & 0xFFFF_FFFF) << 1, r111 & 0xFFFF_FFFF))
    r103 = r103 ^ r107
    r103 = (r103 >> 63) | (r103 << 1)
    r96 = u64.wrapping_add(u64.wrapping_add(r96, r101), u64.wrapping_mul((r96 & 0xFFFF_FFFF) << 1, r101 & 0xFFFF_FFFF))
    r111 = r111 ^ r96
    r111 = (r111 >> 32) | (r111 << 32)
    r106 = u64.wrapping_add(u64.wrapping_add(r106, r111), u64.wrapping_mul((r106 & 0xFFFF_FFFF) << 1, r111 & 0xFFFF_FFFF))
    r101 = r101 ^ r106
    r101 = (r101 >> 24) | (r101 << 40)
    r96 = u64.wrapping_add(u64.wrapping_add(r96, r101), u64.wrapping_mul((r96 & 0xFFFF_FFFF) << 1, r101 & 0xFFFF_FFFF))
    r111 = r111 ^ r96
    r111 = (r111 >> 16) | (r111 << 48)
    r106 = u64.wrapping_add(u64.wrapping_add(r106, r111), u64.wrapping_mul((r106 & 0xFFFF_FFFF) << 1, r111 & 0xFFFF_FFFF))
    r101 = r101 ^ r106
    r101 = (r101 >> 63) | (r101 << 1)
    r97 = u64.wrapping_add(u64.wrapping_add(r97, r102), u64.wrapping_mul((r97 & 0xFFFF_FFFF) << 1, r102 & 0xFFFF_FFFF))
    r108 = r108 ^ r97
    r108 = (r108 >> 32) | (r108 << 32)
    r107 = u64.wrapping_add(u64.wrapping_add(r107, r108), u64.wrapping_mul((r107 & 0xFFFF_FFFF) << 1, r108 & 0xFFFF_FFFF))
    r102 = r102 ^ r107
    r102 = (r102 >> 24) | (r102 << 40)
    r97 = u64.wrapping_add(u64.wrapping_add(r97, r102), u64.wrapping_mul((r97 & 0xFFFF_FFFF) << 1, r102 & 0xFFFF_FFFF))
    r108 = r108 ^ r97
    r108 = (r108 >> 16) | (r108 << 48)
    r107 = u64.wrapping_add(u64.wrapping_add(r107, r108), u64.wrapping_mul((r107 & 0xFFFF_FFFF) << 1, r108 & 0xFFFF_FFFF))
    r102 = r102 ^ r107
    r102 = (r102 >> 63) | (r102 << 1)
    r98 = u64.wrapping_add(u64.wrapping_add(r98, r103), u64.wrapping_mul((r98 & 0xFFFF_FFFF) << 1, r103 & 0xFFFF_FFFF))
    r109 = r109 ^ r98
    r109 = (r109 >> 32) | (r109 << 32)
    r104 = u64.wrapping_add(u64.wrapping_add(r104, r109), u64.wrapping_mul((r104 & 0xFFFF_FFFF) << 1, r109 & 0xFFFF_FFFF))
    r103 = r103 ^ r104
    r103 = (r103 >> 24) | (r103 << 40)
    r98 = u64.wrapping_add(u64.wrapping_add(r98, r103), u64.wrapping_mul((r98 & 0xFFFF_FFFF) << 1, r103 & 0xFFFF_FFFF))
    r109 = r109 ^ r98
    r109 = (r109 >> 16) | (r109 << 48)
    r104 = u64.wrapping_add(u64.wrapping_add(r104, r109), u64.wrapping_mul((r104 & 0xFFFF_FFFF) << 1, r109 & 0xFFFF_FFFF))
    r103 = r103 ^ r104
    r103 = (r103 >> 63) | (r103 << 1)
    r99 = u64.wrapping_add(u64.wrapping_add(r99, r100), u64.wrapping_mul((r99 & 0xFFFF_FFFF) << 1, r100 & 0xFFFF_FFFF))
    r110 = r110 ^ r99
    r110 = (r110 >> 32) | (r110 << 32)
    r105 = u64.wrapping_add(u64.wrapping_add(r105, r110), u64.wrapping_mul((r105 & 0xFFFF_FFFF) << 1, r110 & 0xFFFF_FFFF))
    r100 = r100 ^ r105
    r100 = (r100 >> 24) | (r100 << 40)
    r99 = u64.wrapping_add(u64.wrapping_add(r99, r100), u64.wrapping_mul((r99 & 0xFFFF_FFFF) << 1, r100 & 0xFFFF_FFFF))
    r110 = r110 ^ r99
    r110 = (r110 >> 16) | (r110 << 48)
    r105 = u64.wrapping_add(u64.wrapping_add(r105, r110), u64.wrapping_mul((r105 & 0xFFFF_FFFF) << 1, r110 & 0xFFFF_FFFF))
    r100 = r100 ^ r105
    r100 = (r100 >> 63) | (r100 << 1)
    // Row 7.
    r112 = u64.wrapping_add(u64.wrapping_add(r112, r116), u64.wrapping_mul((r112 & 0xFFFF_FFFF) << 1, r116 & 0xFFFF_FFFF))
    r124 = r124 ^ r112
    r124 = (r124 >> 32) | (r124 << 32)
    r120 = u64.wrapping_add(u64.wrapping_add(r120, r124), u64.wrapping_mul((r120 & 0xFFFF_FFFF) << 1, r124 & 0xFFFF_FFFF))
    r116 = r116 ^ r120
    r116 = (r116 >> 24) | (r116 << 40)
    r112 = u64.wrapping_add(u64.wrapping_add(r112, r116), u64.wrapping_mul((r112 & 0xFFFF_FFFF) << 1, r116 & 0xFFFF_FFFF))
    r124 = r124 ^ r112
    r124 = (r124 >> 16) | (r124 << 48)
    r120 = u64.wrapping_add(u64.wrapping_add(r120, r124), u64.wrapping_mul((r120 & 0xFFFF_FFFF) << 1, r124 & 0xFFFF_FFFF))
    r116 = r116 ^ r120
    r116 = (r116 >> 63) | (r116 << 1)
    r113 = u64.wrapping_add(u64.wrapping_add(r113, r117), u64.wrapping_mul((r113 & 0xFFFF_FFFF) << 1, r117 & 0xFFFF_FFFF))
    r125 = r125 ^ r113
    r125 = (r125 >> 32) | (r125 << 32)
    r121 = u64.wrapping_add(u64.wrapping_add(r121, r125), u64.wrapping_mul((r121 & 0xFFFF_FFFF) << 1, r125 & 0xFFFF_FFFF))
    r117 = r117 ^ r121
    r117 = (r117 >> 24) | (r117 << 40)
    r113 = u64.wrapping_add(u64.wrapping_add(r113, r117), u64.wrapping_mul((r113 & 0xFFFF_FFFF) << 1, r117 & 0xFFFF_FFFF))
    r125 = r125 ^ r113
    r125 = (r125 >> 16) | (r125 << 48)
    r121 = u64.wrapping_add(u64.wrapping_add(r121, r125), u64.wrapping_mul((r121 & 0xFFFF_FFFF) << 1, r125 & 0xFFFF_FFFF))
    r117 = r117 ^ r121
    r117 = (r117 >> 63) | (r117 << 1)
    r114 = u64.wrapping_add(u64.wrapping_add(r114, r118), u64.wrapping_mul((r114 & 0xFFFF_FFFF) << 1, r118 & 0xFFFF_FFFF))
    r126 = r126 ^ r114
    r126 = (r126 >> 32) | (r126 << 32)
    r122 = u64.wrapping_add(u64.wrapping_add(r122, r126), u64.wrapping_mul((r122 & 0xFFFF_FFFF) << 1, r126 & 0xFFFF_FFFF))
    r118 = r118 ^ r122
    r118 = (r118 >> 24) | (r118 << 40)
    r114 = u64.wrapping_add(u64.wrapping_add(r114, r118), u64.wrapping_mul((r114 & 0xFFFF_FFFF) << 1, r118 & 0xFFFF_FFFF))
    r126 = r126 ^ r114
    r126 = (r126 >> 16) | (r126 << 48)
    r122 = u64.wrapping_add(u64.wrapping_add(r122, r126), u64.wrapping_mul((r122 & 0xFFFF_FFFF) << 1, r126 & 0xFFFF_FFFF))
    r118 = r118 ^ r122
    r118 = (r118 >> 63) | (r118 << 1)
    r115 = u64.wrapping_add(u64.wrapping_add(r115, r119), u64.wrapping_mul((r115 & 0xFFFF_FFFF) << 1, r119 & 0xFFFF_FFFF))
    r127 = r127 ^ r115
    r127 = (r127 >> 32) | (r127 << 32)
    r123 = u64.wrapping_add(u64.wrapping_add(r123, r127), u64.wrapping_mul((r123 & 0xFFFF_FFFF) << 1, r127 & 0xFFFF_FFFF))
    r119 = r119 ^ r123
    r119 = (r119 >> 24) | (r119 << 40)
    r115 = u64.wrapping_add(u64.wrapping_add(r115, r119), u64.wrapping_mul((r115 & 0xFFFF_FFFF) << 1, r119 & 0xFFFF_FFFF))
    r127 = r127 ^ r115
    r127 = (r127 >> 16) | (r127 << 48)
    r123 = u64.wrapping_add(u64.wrapping_add(r123, r127), u64.wrapping_mul((r123 & 0xFFFF_FFFF) << 1, r127 & 0xFFFF_FFFF))
    r119 = r119 ^ r123
    r119 = (r119 >> 63) | (r119 << 1)
    r112 = u64.wrapping_add(u64.wrapping_add(r112, r117), u64.wrapping_mul((r112 & 0xFFFF_FFFF) << 1, r117 & 0xFFFF_FFFF))
    r127 = r127 ^ r112
    r127 = (r127 >> 32) | (r127 << 32)
    r122 = u64.wrapping_add(u64.wrapping_add(r122, r127), u64.wrapping_mul((r122 & 0xFFFF_FFFF) << 1, r127 & 0xFFFF_FFFF))
    r117 = r117 ^ r122
    r117 = (r117 >> 24) | (r117 << 40)
    r112 = u64.wrapping_add(u64.wrapping_add(r112, r117), u64.wrapping_mul((r112 & 0xFFFF_FFFF) << 1, r117 & 0xFFFF_FFFF))
    r127 = r127 ^ r112
    r127 = (r127 >> 16) | (r127 << 48)
    r122 = u64.wrapping_add(u64.wrapping_add(r122, r127), u64.wrapping_mul((r122 & 0xFFFF_FFFF) << 1, r127 & 0xFFFF_FFFF))
    r117 = r117 ^ r122
    r117 = (r117 >> 63) | (r117 << 1)
    r113 = u64.wrapping_add(u64.wrapping_add(r113, r118), u64.wrapping_mul((r113 & 0xFFFF_FFFF) << 1, r118 & 0xFFFF_FFFF))
    r124 = r124 ^ r113
    r124 = (r124 >> 32) | (r124 << 32)
    r123 = u64.wrapping_add(u64.wrapping_add(r123, r124), u64.wrapping_mul((r123 & 0xFFFF_FFFF) << 1, r124 & 0xFFFF_FFFF))
    r118 = r118 ^ r123
    r118 = (r118 >> 24) | (r118 << 40)
    r113 = u64.wrapping_add(u64.wrapping_add(r113, r118), u64.wrapping_mul((r113 & 0xFFFF_FFFF) << 1, r118 & 0xFFFF_FFFF))
    r124 = r124 ^ r113
    r124 = (r124 >> 16) | (r124 << 48)
    r123 = u64.wrapping_add(u64.wrapping_add(r123, r124), u64.wrapping_mul((r123 & 0xFFFF_FFFF) << 1, r124 & 0xFFFF_FFFF))
    r118 = r118 ^ r123
    r118 = (r118 >> 63) | (r118 << 1)
    r114 = u64.wrapping_add(u64.wrapping_add(r114, r119), u64.wrapping_mul((r114 & 0xFFFF_FFFF) << 1, r119 & 0xFFFF_FFFF))
    r125 = r125 ^ r114
    r125 = (r125 >> 32) | (r125 << 32)
    r120 = u64.wrapping_add(u64.wrapping_add(r120, r125), u64.wrapping_mul((r120 & 0xFFFF_FFFF) << 1, r125 & 0xFFFF_FFFF))
    r119 = r119 ^ r120
    r119 = (r119 >> 24) | (r119 << 40)
    r114 = u64.wrapping_add(u64.wrapping_add(r114, r119), u64.wrapping_mul((r114 & 0xFFFF_FFFF) << 1, r119 & 0xFFFF_FFFF))
    r125 = r125 ^ r114
    r125 = (r125 >> 16) | (r125 << 48)
    r120 = u64.wrapping_add(u64.wrapping_add(r120, r125), u64.wrapping_mul((r120 & 0xFFFF_FFFF) << 1, r125 & 0xFFFF_FFFF))
    r119 = r119 ^ r120
    r119 = (r119 >> 63) | (r119 << 1)
    r115 = u64.wrapping_add(u64.wrapping_add(r115, r116), u64.wrapping_mul((r115 & 0xFFFF_FFFF) << 1, r116 & 0xFFFF_FFFF))
    r126 = r126 ^ r115
    r126 = (r126 >> 32) | (r126 << 32)
    r121 = u64.wrapping_add(u64.wrapping_add(r121, r126), u64.wrapping_mul((r121 & 0xFFFF_FFFF) << 1, r126 & 0xFFFF_FFFF))
    r116 = r116 ^ r121
    r116 = (r116 >> 24) | (r116 << 40)
    r115 = u64.wrapping_add(u64.wrapping_add(r115, r116), u64.wrapping_mul((r115 & 0xFFFF_FFFF) << 1, r116 & 0xFFFF_FFFF))
    r126 = r126 ^ r115
    r126 = (r126 >> 16) | (r126 << 48)
    r121 = u64.wrapping_add(u64.wrapping_add(r121, r126), u64.wrapping_mul((r121 & 0xFFFF_FFFF) << 1, r126 & 0xFFFF_FFFF))
    r116 = r116 ^ r121
    r116 = (r116 >> 63) | (r116 << 1)
    // Column 0.
    r0 = u64.wrapping_add(u64.wrapping_add(r0, r32), u64.wrapping_mul((r0 & 0xFFFF_FFFF) << 1, r32 & 0xFFFF_FFFF))
    r96 = r96 ^ r0
    r96 = (r96 >> 32) | (r96 << 32)
    r64 = u64.wrapping_add(u64.wrapping_add(r64, r96), u64.wrapping_mul((r64 & 0xFFFF_FFFF) << 1, r96 & 0xFFFF_FFFF))
    r32 = r32 ^ r64
    r32 = (r32 >> 24) | (r32 << 40)
    r0 = u64.wrapping_add(u64.wrapping_add(r0, r32), u64.wrapping_mul((r0 & 0xFFFF_FFFF) << 1, r32 & 0xFFFF_FFFF))
    r96 = r96 ^ r0
    r96 = (r96 >> 16) | (r96 << 48)
    r64 = u64.wrapping_add(u64.wrapping_add(r64, r96), u64.wrapping_mul((r64 & 0xFFFF_FFFF) << 1, r96 & 0xFFFF_FFFF))
    r32 = r32 ^ r64
    r32 = (r32 >> 63) | (r32 << 1)
    r1 = u64.wrapping_add(u64.wrapping_add(r1, r33), u64.wrapping_mul((r1 & 0xFFFF_FFFF) << 1, r33 & 0xFFFF_FFFF))
    r97 = r97 ^ r1
    r97 = (r97 >> 32) | (r97 << 32)
    r65 = u64.wrapping_add(u64.wrapping_add(r65, r97), u64.wrapping_mul((r65 & 0xFFFF_FFFF) << 1, r97 & 0xFFFF_FFFF))
    r33 = r33 ^ r65
    r33 = (r33 >> 24) | (r33 << 40)
    r1 = u64.wrapping_add(u64.wrapping_add(r1, r33), u64.wrapping_mul((r1 & 0xFFFF_FFFF) << 1, r33 & 0xFFFF_FFFF))
    r97 = r97 ^ r1
    r97 = (r97 >> 16) | (r97 << 48)
    r65 = u64.wrapping_add(u64.wrapping_add(r65, r97), u64.wrapping_mul((r65 & 0xFFFF_FFFF) << 1, r97 & 0xFFFF_FFFF))
    r33 = r33 ^ r65
    r33 = (r33 >> 63) | (r33 << 1)
    r16 = u64.wrapping_add(u64.wrapping_add(r16, r48), u64.wrapping_mul((r16 & 0xFFFF_FFFF) << 1, r48 & 0xFFFF_FFFF))
    r112 = r112 ^ r16
    r112 = (r112 >> 32) | (r112 << 32)
    r80 = u64.wrapping_add(u64.wrapping_add(r80, r112), u64.wrapping_mul((r80 & 0xFFFF_FFFF) << 1, r112 & 0xFFFF_FFFF))
    r48 = r48 ^ r80
    r48 = (r48 >> 24) | (r48 << 40)
    r16 = u64.wrapping_add(u64.wrapping_add(r16, r48), u64.wrapping_mul((r16 & 0xFFFF_FFFF) << 1, r48 & 0xFFFF_FFFF))
    r112 = r112 ^ r16
    r112 = (r112 >> 16) | (r112 << 48)
    r80 = u64.wrapping_add(u64.wrapping_add(r80, r112), u64.wrapping_mul((r80 & 0xFFFF_FFFF) << 1, r112 & 0xFFFF_FFFF))
    r48 = r48 ^ r80
    r48 = (r48 >> 63) | (r48 << 1)
    r17 = u64.wrapping_add(u64.wrapping_add(r17, r49), u64.wrapping_mul((r17 & 0xFFFF_FFFF) << 1, r49 & 0xFFFF_FFFF))
    r113 = r113 ^ r17
    r113 = (r113 >> 32) | (r113 << 32)
    r81 = u64.wrapping_add(u64.wrapping_add(r81, r113), u64.wrapping_mul((r81 & 0xFFFF_FFFF) << 1, r113 & 0xFFFF_FFFF))
    r49 = r49 ^ r81
    r49 = (r49 >> 24) | (r49 << 40)
    r17 = u64.wrapping_add(u64.wrapping_add(r17, r49), u64.wrapping_mul((r17 & 0xFFFF_FFFF) << 1, r49 & 0xFFFF_FFFF))
    r113 = r113 ^ r17
    r113 = (r113 >> 16) | (r113 << 48)
    r81 = u64.wrapping_add(u64.wrapping_add(r81, r113), u64.wrapping_mul((r81 & 0xFFFF_FFFF) << 1, r113 & 0xFFFF_FFFF))
    r49 = r49 ^ r81
    r49 = (r49 >> 63) | (r49 << 1)
    r0 = u64.wrapping_add(u64.wrapping_add(r0, r33), u64.wrapping_mul((r0 & 0xFFFF_FFFF) << 1, r33 & 0xFFFF_FFFF))
    r113 = r113 ^ r0
    r113 = (r113 >> 32) | (r113 << 32)
    r80 = u64.wrapping_add(u64.wrapping_add(r80, r113), u64.wrapping_mul((r80 & 0xFFFF_FFFF) << 1, r113 & 0xFFFF_FFFF))
    r33 = r33 ^ r80
    r33 = (r33 >> 24) | (r33 << 40)
    r0 = u64.wrapping_add(u64.wrapping_add(r0, r33), u64.wrapping_mul((r0 & 0xFFFF_FFFF) << 1, r33 & 0xFFFF_FFFF))
    r113 = r113 ^ r0
    r113 = (r113 >> 16) | (r113 << 48)
    r80 = u64.wrapping_add(u64.wrapping_add(r80, r113), u64.wrapping_mul((r80 & 0xFFFF_FFFF) << 1, r113 & 0xFFFF_FFFF))
    r33 = r33 ^ r80
    r33 = (r33 >> 63) | (r33 << 1)
    r1 = u64.wrapping_add(u64.wrapping_add(r1, r48), u64.wrapping_mul((r1 & 0xFFFF_FFFF) << 1, r48 & 0xFFFF_FFFF))
    r96 = r96 ^ r1
    r96 = (r96 >> 32) | (r96 << 32)
    r81 = u64.wrapping_add(u64.wrapping_add(r81, r96), u64.wrapping_mul((r81 & 0xFFFF_FFFF) << 1, r96 & 0xFFFF_FFFF))
    r48 = r48 ^ r81
    r48 = (r48 >> 24) | (r48 << 40)
    r1 = u64.wrapping_add(u64.wrapping_add(r1, r48), u64.wrapping_mul((r1 & 0xFFFF_FFFF) << 1, r48 & 0xFFFF_FFFF))
    r96 = r96 ^ r1
    r96 = (r96 >> 16) | (r96 << 48)
    r81 = u64.wrapping_add(u64.wrapping_add(r81, r96), u64.wrapping_mul((r81 & 0xFFFF_FFFF) << 1, r96 & 0xFFFF_FFFF))
    r48 = r48 ^ r81
    r48 = (r48 >> 63) | (r48 << 1)
    r16 = u64.wrapping_add(u64.wrapping_add(r16, r49), u64.wrapping_mul((r16 & 0xFFFF_FFFF) << 1, r49 & 0xFFFF_FFFF))
    r97 = r97 ^ r16
    r97 = (r97 >> 32) | (r97 << 32)
    r64 = u64.wrapping_add(u64.wrapping_add(r64, r97), u64.wrapping_mul((r64 & 0xFFFF_FFFF) << 1, r97 & 0xFFFF_FFFF))
    r49 = r49 ^ r64
    r49 = (r49 >> 24) | (r49 << 40)
    r16 = u64.wrapping_add(u64.wrapping_add(r16, r49), u64.wrapping_mul((r16 & 0xFFFF_FFFF) << 1, r49 & 0xFFFF_FFFF))
    r97 = r97 ^ r16
    r97 = (r97 >> 16) | (r97 << 48)
    r64 = u64.wrapping_add(u64.wrapping_add(r64, r97), u64.wrapping_mul((r64 & 0xFFFF_FFFF) << 1, r97 & 0xFFFF_FFFF))
    r49 = r49 ^ r64
    r49 = (r49 >> 63) | (r49 << 1)
    r17 = u64.wrapping_add(u64.wrapping_add(r17, r32), u64.wrapping_mul((r17 & 0xFFFF_FFFF) << 1, r32 & 0xFFFF_FFFF))
    r112 = r112 ^ r17
    r112 = (r112 >> 32) | (r112 << 32)
    r65 = u64.wrapping_add(u64.wrapping_add(r65, r112), u64.wrapping_mul((r65 & 0xFFFF_FFFF) << 1, r112 & 0xFFFF_FFFF))
    r32 = r32 ^ r65
    r32 = (r32 >> 24) | (r32 << 40)
    r17 = u64.wrapping_add(u64.wrapping_add(r17, r32), u64.wrapping_mul((r17 & 0xFFFF_FFFF) << 1, r32 & 0xFFFF_FFFF))
    r112 = r112 ^ r17
    r112 = (r112 >> 16) | (r112 << 48)
    r65 = u64.wrapping_add(u64.wrapping_add(r65, r112), u64.wrapping_mul((r65 & 0xFFFF_FFFF) << 1, r112 & 0xFFFF_FFFF))
    r32 = r32 ^ r65
    r32 = (r32 >> 63) | (r32 << 1)
    // Column 1.
    r2 = u64.wrapping_add(u64.wrapping_add(r2, r34), u64.wrapping_mul((r2 & 0xFFFF_FFFF) << 1, r34 & 0xFFFF_FFFF))
    r98 = r98 ^ r2
    r98 = (r98 >> 32) | (r98 << 32)
    r66 = u64.wrapping_add(u64.wrapping_add(r66, r98), u64.wrapping_mul((r66 & 0xFFFF_FFFF) << 1, r98 & 0xFFFF_FFFF))
    r34 = r34 ^ r66
    r34 = (r34 >> 24) | (r34 << 40)
    r2 = u64.wrapping_add(u64.wrapping_add(r2, r34), u64.wrapping_mul((r2 & 0xFFFF_FFFF) << 1, r34 & 0xFFFF_FFFF))
    r98 = r98 ^ r2
    r98 = (r98 >> 16) | (r98 << 48)
    r66 = u64.wrapping_add(u64.wrapping_add(r66, r98), u64.wrapping_mul((r66 & 0xFFFF_FFFF) << 1, r98 & 0xFFFF_FFFF))
    r34 = r34 ^ r66
    r34 = (r34 >> 63) | (r34 << 1)
    r3 = u64.wrapping_add(u64.wrapping_add(r3, r35), u64.wrapping_mul((r3 & 0xFFFF_FFFF) << 1, r35 & 0xFFFF_FFFF))
    r99 = r99 ^ r3
    r99 = (r99 >> 32) | (r99 << 32)
    r67 = u64.wrapping_add(u64.wrapping_add(r67, r99), u64.wrapping_mul((r67 & 0xFFFF_FFFF) << 1, r99 & 0xFFFF_FFFF))
    r35 = r35 ^ r67
    r35 = (r35 >> 24) | (r35 << 40)
    r3 = u64.wrapping_add(u64.wrapping_add(r3, r35), u64.wrapping_mul((r3 & 0xFFFF_FFFF) << 1, r35 & 0xFFFF_FFFF))
    r99 = r99 ^ r3
    r99 = (r99 >> 16) | (r99 << 48)
    r67 = u64.wrapping_add(u64.wrapping_add(r67, r99), u64.wrapping_mul((r67 & 0xFFFF_FFFF) << 1, r99 & 0xFFFF_FFFF))
    r35 = r35 ^ r67
    r35 = (r35 >> 63) | (r35 << 1)
    r18 = u64.wrapping_add(u64.wrapping_add(r18, r50), u64.wrapping_mul((r18 & 0xFFFF_FFFF) << 1, r50 & 0xFFFF_FFFF))
    r114 = r114 ^ r18
    r114 = (r114 >> 32) | (r114 << 32)
    r82 = u64.wrapping_add(u64.wrapping_add(r82, r114), u64.wrapping_mul((r82 & 0xFFFF_FFFF) << 1, r114 & 0xFFFF_FFFF))
    r50 = r50 ^ r82
    r50 = (r50 >> 24) | (r50 << 40)
    r18 = u64.wrapping_add(u64.wrapping_add(r18, r50), u64.wrapping_mul((r18 & 0xFFFF_FFFF) << 1, r50 & 0xFFFF_FFFF))
    r114 = r114 ^ r18
    r114 = (r114 >> 16) | (r114 << 48)
    r82 = u64.wrapping_add(u64.wrapping_add(r82, r114), u64.wrapping_mul((r82 & 0xFFFF_FFFF) << 1, r114 & 0xFFFF_FFFF))
    r50 = r50 ^ r82
    r50 = (r50 >> 63) | (r50 << 1)
    r19 = u64.wrapping_add(u64.wrapping_add(r19, r51), u64.wrapping_mul((r19 & 0xFFFF_FFFF) << 1, r51 & 0xFFFF_FFFF))
    r115 = r115 ^ r19
    r115 = (r115 >> 32) | (r115 << 32)
    r83 = u64.wrapping_add(u64.wrapping_add(r83, r115), u64.wrapping_mul((r83 & 0xFFFF_FFFF) << 1, r115 & 0xFFFF_FFFF))
    r51 = r51 ^ r83
    r51 = (r51 >> 24) | (r51 << 40)
    r19 = u64.wrapping_add(u64.wrapping_add(r19, r51), u64.wrapping_mul((r19 & 0xFFFF_FFFF) << 1, r51 & 0xFFFF_FFFF))
    r115 = r115 ^ r19
    r115 = (r115 >> 16) | (r115 << 48)
    r83 = u64.wrapping_add(u64.wrapping_add(r83, r115), u64.wrapping_mul((r83 & 0xFFFF_FFFF) << 1, r115 & 0xFFFF_FFFF))
    r51 = r51 ^ r83
    r51 = (r51 >> 63) | (r51 << 1)
    r2 = u64.wrapping_add(u64.wrapping_add(r2, r35), u64.wrapping_mul((r2 & 0xFFFF_FFFF) << 1, r35 & 0xFFFF_FFFF))
    r115 = r115 ^ r2
    r115 = (r115 >> 32) | (r115 << 32)
    r82 = u64.wrapping_add(u64.wrapping_add(r82, r115), u64.wrapping_mul((r82 & 0xFFFF_FFFF) << 1, r115 & 0xFFFF_FFFF))
    r35 = r35 ^ r82
    r35 = (r35 >> 24) | (r35 << 40)
    r2 = u64.wrapping_add(u64.wrapping_add(r2, r35), u64.wrapping_mul((r2 & 0xFFFF_FFFF) << 1, r35 & 0xFFFF_FFFF))
    r115 = r115 ^ r2
    r115 = (r115 >> 16) | (r115 << 48)
    r82 = u64.wrapping_add(u64.wrapping_add(r82, r115), u64.wrapping_mul((r82 & 0xFFFF_FFFF) << 1, r115 & 0xFFFF_FFFF))
    r35 = r35 ^ r82
    r35 = (r35 >> 63) | (r35 << 1)
    r3 = u64.wrapping_add(u64.wrapping_add(r3, r50), u64.wrapping_mul((r3 & 0xFFFF_FFFF) << 1, r50 & 0xFFFF_FFFF))
    r98 = r98 ^ r3
    r98 = (r98 >> 32) | (r98 << 32)
    r83 = u64.wrapping_add(u64.wrapping_add(r83, r98), u64.wrapping_mul((r83 & 0xFFFF_FFFF) << 1, r98 & 0xFFFF_FFFF))
    r50 = r50 ^ r83
    r50 = (r50 >> 24) | (r50 << 40)
    r3 = u64.wrapping_add(u64.wrapping_add(r3, r50), u64.wrapping_mul((r3 & 0xFFFF_FFFF) << 1, r50 & 0xFFFF_FFFF))
    r98 = r98 ^ r3
    r98 = (r98 >> 16) | (r98 << 48)
    r83 = u64.wrapping_add(u64.wrapping_add(r83, r98), u64.wrapping_mul((r83 & 0xFFFF_FFFF) << 1, r98 & 0xFFFF_FFFF))
    r50 = r50 ^ r83
    r50 = (r50 >> 63) | (r50 << 1)
    r18 = u64.wrapping_add(u64.wrapping_add(r18, r51), u64.wrapping_mul((r18 & 0xFFFF_FFFF) << 1, r51 & 0xFFFF_FFFF))
    r99 = r99 ^ r18
    r99 = (r99 >> 32) | (r99 << 32)
    r66 = u64.wrapping_add(u64.wrapping_add(r66, r99), u64.wrapping_mul((r66 & 0xFFFF_FFFF) << 1, r99 & 0xFFFF_FFFF))
    r51 = r51 ^ r66
    r51 = (r51 >> 24) | (r51 << 40)
    r18 = u64.wrapping_add(u64.wrapping_add(r18, r51), u64.wrapping_mul((r18 & 0xFFFF_FFFF) << 1, r51 & 0xFFFF_FFFF))
    r99 = r99 ^ r18
    r99 = (r99 >> 16) | (r99 << 48)
    r66 = u64.wrapping_add(u64.wrapping_add(r66, r99), u64.wrapping_mul((r66 & 0xFFFF_FFFF) << 1, r99 & 0xFFFF_FFFF))
    r51 = r51 ^ r66
    r51 = (r51 >> 63) | (r51 << 1)
    r19 = u64.wrapping_add(u64.wrapping_add(r19, r34), u64.wrapping_mul((r19 & 0xFFFF_FFFF) << 1, r34 & 0xFFFF_FFFF))
    r114 = r114 ^ r19
    r114 = (r114 >> 32) | (r114 << 32)
    r67 = u64.wrapping_add(u64.wrapping_add(r67, r114), u64.wrapping_mul((r67 & 0xFFFF_FFFF) << 1, r114 & 0xFFFF_FFFF))
    r34 = r34 ^ r67
    r34 = (r34 >> 24) | (r34 << 40)
    r19 = u64.wrapping_add(u64.wrapping_add(r19, r34), u64.wrapping_mul((r19 & 0xFFFF_FFFF) << 1, r34 & 0xFFFF_FFFF))
    r114 = r114 ^ r19
    r114 = (r114 >> 16) | (r114 << 48)
    r67 = u64.wrapping_add(u64.wrapping_add(r67, r114), u64.wrapping_mul((r67 & 0xFFFF_FFFF) << 1, r114 & 0xFFFF_FFFF))
    r34 = r34 ^ r67
    r34 = (r34 >> 63) | (r34 << 1)
    // Column 2.
    r4 = u64.wrapping_add(u64.wrapping_add(r4, r36), u64.wrapping_mul((r4 & 0xFFFF_FFFF) << 1, r36 & 0xFFFF_FFFF))
    r100 = r100 ^ r4
    r100 = (r100 >> 32) | (r100 << 32)
    r68 = u64.wrapping_add(u64.wrapping_add(r68, r100), u64.wrapping_mul((r68 & 0xFFFF_FFFF) << 1, r100 & 0xFFFF_FFFF))
    r36 = r36 ^ r68
    r36 = (r36 >> 24) | (r36 << 40)
    r4 = u64.wrapping_add(u64.wrapping_add(r4, r36), u64.wrapping_mul((r4 & 0xFFFF_FFFF) << 1, r36 & 0xFFFF_FFFF))
    r100 = r100 ^ r4
    r100 = (r100 >> 16) | (r100 << 48)
    r68 = u64.wrapping_add(u64.wrapping_add(r68, r100), u64.wrapping_mul((r68 & 0xFFFF_FFFF) << 1, r100 & 0xFFFF_FFFF))
    r36 = r36 ^ r68
    r36 = (r36 >> 63) | (r36 << 1)
    r5 = u64.wrapping_add(u64.wrapping_add(r5, r37), u64.wrapping_mul((r5 & 0xFFFF_FFFF) << 1, r37 & 0xFFFF_FFFF))
    r101 = r101 ^ r5
    r101 = (r101 >> 32) | (r101 << 32)
    r69 = u64.wrapping_add(u64.wrapping_add(r69, r101), u64.wrapping_mul((r69 & 0xFFFF_FFFF) << 1, r101 & 0xFFFF_FFFF))
    r37 = r37 ^ r69
    r37 = (r37 >> 24) | (r37 << 40)
    r5 = u64.wrapping_add(u64.wrapping_add(r5, r37), u64.wrapping_mul((r5 & 0xFFFF_FFFF) << 1, r37 & 0xFFFF_FFFF))
    r101 = r101 ^ r5
    r101 = (r101 >> 16) | (r101 << 48)
    r69 = u64.wrapping_add(u64.wrapping_add(r69, r101), u64.wrapping_mul((r69 & 0xFFFF_FFFF) << 1, r101 & 0xFFFF_FFFF))
    r37 = r37 ^ r69
    r37 = (r37 >> 63) | (r37 << 1)
    r20 = u64.wrapping_add(u64.wrapping_add(r20, r52), u64.wrapping_mul((r20 & 0xFFFF_FFFF) << 1, r52 & 0xFFFF_FFFF))
    r116 = r116 ^ r20
    r116 = (r116 >> 32) | (r116 << 32)
    r84 = u64.wrapping_add(u64.wrapping_add(r84, r116), u64.wrapping_mul((r84 & 0xFFFF_FFFF) << 1, r116 & 0xFFFF_FFFF))
    r52 = r52 ^ r84
    r52 = (r52 >> 24) | (r52 << 40)
    r20 = u64.wrapping_add(u64.wrapping_add(r20, r52), u64.wrapping_mul((r20 & 0xFFFF_FFFF) << 1, r52 & 0xFFFF_FFFF))
    r116 = r116 ^ r20
    r116 = (r116 >> 16) | (r116 << 48)
    r84 = u64.wrapping_add(u64.wrapping_add(r84, r116), u64.wrapping_mul((r84 & 0xFFFF_FFFF) << 1, r116 & 0xFFFF_FFFF))
    r52 = r52 ^ r84
    r52 = (r52 >> 63) | (r52 << 1)
    r21 = u64.wrapping_add(u64.wrapping_add(r21, r53), u64.wrapping_mul((r21 & 0xFFFF_FFFF) << 1, r53 & 0xFFFF_FFFF))
    r117 = r117 ^ r21
    r117 = (r117 >> 32) | (r117 << 32)
    r85 = u64.wrapping_add(u64.wrapping_add(r85, r117), u64.wrapping_mul((r85 & 0xFFFF_FFFF) << 1, r117 & 0xFFFF_FFFF))
    r53 = r53 ^ r85
    r53 = (r53 >> 24) | (r53 << 40)
    r21 = u64.wrapping_add(u64.wrapping_add(r21, r53), u64.wrapping_mul((r21 & 0xFFFF_FFFF) << 1, r53 & 0xFFFF_FFFF))
    r117 = r117 ^ r21
    r117 = (r117 >> 16) | (r117 << 48)
    r85 = u64.wrapping_add(u64.wrapping_add(r85, r117), u64.wrapping_mul((r85 & 0xFFFF_FFFF) << 1, r117 & 0xFFFF_FFFF))
    r53 = r53 ^ r85
    r53 = (r53 >> 63) | (r53 << 1)
    r4 = u64.wrapping_add(u64.wrapping_add(r4, r37), u64.wrapping_mul((r4 & 0xFFFF_FFFF) << 1, r37 & 0xFFFF_FFFF))
    r117 = r117 ^ r4
    r117 = (r117 >> 32) | (r117 << 32)
    r84 = u64.wrapping_add(u64.wrapping_add(r84, r117), u64.wrapping_mul((r84 & 0xFFFF_FFFF) << 1, r117 & 0xFFFF_FFFF))
    r37 = r37 ^ r84
    r37 = (r37 >> 24) | (r37 << 40)
    r4 = u64.wrapping_add(u64.wrapping_add(r4, r37), u64.wrapping_mul((r4 & 0xFFFF_FFFF) << 1, r37 & 0xFFFF_FFFF))
    r117 = r117 ^ r4
    r117 = (r117 >> 16) | (r117 << 48)
    r84 = u64.wrapping_add(u64.wrapping_add(r84, r117), u64.wrapping_mul((r84 & 0xFFFF_FFFF) << 1, r117 & 0xFFFF_FFFF))
    r37 = r37 ^ r84
    r37 = (r37 >> 63) | (r37 << 1)
    r5 = u64.wrapping_add(u64.wrapping_add(r5, r52), u64.wrapping_mul((r5 & 0xFFFF_FFFF) << 1, r52 & 0xFFFF_FFFF))
    r100 = r100 ^ r5
    r100 = (r100 >> 32) | (r100 << 32)
    r85 = u64.wrapping_add(u64.wrapping_add(r85, r100), u64.wrapping_mul((r85 & 0xFFFF_FFFF) << 1, r100 & 0xFFFF_FFFF))
    r52 = r52 ^ r85
    r52 = (r52 >> 24) | (r52 << 40)
    r5 = u64.wrapping_add(u64.wrapping_add(r5, r52), u64.wrapping_mul((r5 & 0xFFFF_FFFF) << 1, r52 & 0xFFFF_FFFF))
    r100 = r100 ^ r5
    r100 = (r100 >> 16) | (r100 << 48)
    r85 = u64.wrapping_add(u64.wrapping_add(r85, r100), u64.wrapping_mul((r85 & 0xFFFF_FFFF) << 1, r100 & 0xFFFF_FFFF))
    r52 = r52 ^ r85
    r52 = (r52 >> 63) | (r52 << 1)
    r20 = u64.wrapping_add(u64.wrapping_add(r20, r53), u64.wrapping_mul((r20 & 0xFFFF_FFFF) << 1, r53 & 0xFFFF_FFFF))
    r101 = r101 ^ r20
    r101 = (r101 >> 32) | (r101 << 32)
    r68 = u64.wrapping_add(u64.wrapping_add(r68, r101), u64.wrapping_mul((r68 & 0xFFFF_FFFF) << 1, r101 & 0xFFFF_FFFF))
    r53 = r53 ^ r68
    r53 = (r53 >> 24) | (r53 << 40)
    r20 = u64.wrapping_add(u64.wrapping_add(r20, r53), u64.wrapping_mul((r20 & 0xFFFF_FFFF) << 1, r53 & 0xFFFF_FFFF))
    r101 = r101 ^ r20
    r101 = (r101 >> 16) | (r101 << 48)
    r68 = u64.wrapping_add(u64.wrapping_add(r68, r101), u64.wrapping_mul((r68 & 0xFFFF_FFFF) << 1, r101 & 0xFFFF_FFFF))
    r53 = r53 ^ r68
    r53 = (r53 >> 63) | (r53 << 1)
    r21 = u64.wrapping_add(u64.wrapping_add(r21, r36), u64.wrapping_mul((r21 & 0xFFFF_FFFF) << 1, r36 & 0xFFFF_FFFF))
    r116 = r116 ^ r21
    r116 = (r116 >> 32) | (r116 << 32)
    r69 = u64.wrapping_add(u64.wrapping_add(r69, r116), u64.wrapping_mul((r69 & 0xFFFF_FFFF) << 1, r116 & 0xFFFF_FFFF))
    r36 = r36 ^ r69
    r36 = (r36 >> 24) | (r36 << 40)
    r21 = u64.wrapping_add(u64.wrapping_add(r21, r36), u64.wrapping_mul((r21 & 0xFFFF_FFFF) << 1, r36 & 0xFFFF_FFFF))
    r116 = r116 ^ r21
    r116 = (r116 >> 16) | (r116 << 48)
    r69 = u64.wrapping_add(u64.wrapping_add(r69, r116), u64.wrapping_mul((r69 & 0xFFFF_FFFF) << 1, r116 & 0xFFFF_FFFF))
    r36 = r36 ^ r69
    r36 = (r36 >> 63) | (r36 << 1)
    // Column 3.
    r6 = u64.wrapping_add(u64.wrapping_add(r6, r38), u64.wrapping_mul((r6 & 0xFFFF_FFFF) << 1, r38 & 0xFFFF_FFFF))
    r102 = r102 ^ r6
    r102 = (r102 >> 32) | (r102 << 32)
    r70 = u64.wrapping_add(u64.wrapping_add(r70, r102), u64.wrapping_mul((r70 & 0xFFFF_FFFF) << 1, r102 & 0xFFFF_FFFF))
    r38 = r38 ^ r70
    r38 = (r38 >> 24) | (r38 << 40)
    r6 = u64.wrapping_add(u64.wrapping_add(r6, r38), u64.wrapping_mul((r6 & 0xFFFF_FFFF) << 1, r38 & 0xFFFF_FFFF))
    r102 = r102 ^ r6
    r102 = (r102 >> 16) | (r102 << 48)
    r70 = u64.wrapping_add(u64.wrapping_add(r70, r102), u64.wrapping_mul((r70 & 0xFFFF_FFFF) << 1, r102 & 0xFFFF_FFFF))
    r38 = r38 ^ r70
    r38 = (r38 >> 63) | (r38 << 1)
    r7 = u64.wrapping_add(u64.wrapping_add(r7, r39), u64.wrapping_mul((r7 & 0xFFFF_FFFF) << 1, r39 & 0xFFFF_FFFF))
    r103 = r103 ^ r7
    r103 = (r103 >> 32) | (r103 << 32)
    r71 = u64.wrapping_add(u64.wrapping_add(r71, r103), u64.wrapping_mul((r71 & 0xFFFF_FFFF) << 1, r103 & 0xFFFF_FFFF))
    r39 = r39 ^ r71
    r39 = (r39 >> 24) | (r39 << 40)
    r7 = u64.wrapping_add(u64.wrapping_add(r7, r39), u64.wrapping_mul((r7 & 0xFFFF_FFFF) << 1, r39 & 0xFFFF_FFFF))
    r103 = r103 ^ r7
    r103 = (r103 >> 16) | (r103 << 48)
    r71 = u64.wrapping_add(u64.wrapping_add(r71, r103), u64.wrapping_mul((r71 & 0xFFFF_FFFF) << 1, r103 & 0xFFFF_FFFF))
    r39 = r39 ^ r71
    r39 = (r39 >> 63) | (r39 << 1)
    r22 = u64.wrapping_add(u64.wrapping_add(r22, r54), u64.wrapping_mul((r22 & 0xFFFF_FFFF) << 1, r54 & 0xFFFF_FFFF))
    r118 = r118 ^ r22
    r118 = (r118 >> 32) | (r118 << 32)
    r86 = u64.wrapping_add(u64.wrapping_add(r86, r118), u64.wrapping_mul((r86 & 0xFFFF_FFFF) << 1, r118 & 0xFFFF_FFFF))
    r54 = r54 ^ r86
    r54 = (r54 >> 24) | (r54 << 40)
    r22 = u64.wrapping_add(u64.wrapping_add(r22, r54), u64.wrapping_mul((r22 & 0xFFFF_FFFF) << 1, r54 & 0xFFFF_FFFF))
    r118 = r118 ^ r22
    r118 = (r118 >> 16) | (r118 << 48)
    r86 = u64.wrapping_add(u64.wrapping_add(r86, r118), u64.wrapping_mul((r86 & 0xFFFF_FFFF) << 1, r118 & 0xFFFF_FFFF))
    r54 = r54 ^ r86
    r54 = (r54 >> 63) | (r54 << 1)
    r23 = u64.wrapping_add(u64.wrapping_add(r23, r55), u64.wrapping_mul((r23 & 0xFFFF_FFFF) << 1, r55 & 0xFFFF_FFFF))
    r119 = r119 ^ r23
    r119 = (r119 >> 32) | (r119 << 32)
    r87 = u64.wrapping_add(u64.wrapping_add(r87, r119), u64.wrapping_mul((r87 & 0xFFFF_FFFF) << 1, r119 & 0xFFFF_FFFF))
    r55 = r55 ^ r87
    r55 = (r55 >> 24) | (r55 << 40)
    r23 = u64.wrapping_add(u64.wrapping_add(r23, r55), u64.wrapping_mul((r23 & 0xFFFF_FFFF) << 1, r55 & 0xFFFF_FFFF))
    r119 = r119 ^ r23
    r119 = (r119 >> 16) | (r119 << 48)
    r87 = u64.wrapping_add(u64.wrapping_add(r87, r119), u64.wrapping_mul((r87 & 0xFFFF_FFFF) << 1, r119 & 0xFFFF_FFFF))
    r55 = r55 ^ r87
    r55 = (r55 >> 63) | (r55 << 1)
    r6 = u64.wrapping_add(u64.wrapping_add(r6, r39), u64.wrapping_mul((r6 & 0xFFFF_FFFF) << 1, r39 & 0xFFFF_FFFF))
    r119 = r119 ^ r6
    r119 = (r119 >> 32) | (r119 << 32)
    r86 = u64.wrapping_add(u64.wrapping_add(r86, r119), u64.wrapping_mul((r86 & 0xFFFF_FFFF) << 1, r119 & 0xFFFF_FFFF))
    r39 = r39 ^ r86
    r39 = (r39 >> 24) | (r39 << 40)
    r6 = u64.wrapping_add(u64.wrapping_add(r6, r39), u64.wrapping_mul((r6 & 0xFFFF_FFFF) << 1, r39 & 0xFFFF_FFFF))
    r119 = r119 ^ r6
    r119 = (r119 >> 16) | (r119 << 48)
    r86 = u64.wrapping_add(u64.wrapping_add(r86, r119), u64.wrapping_mul((r86 & 0xFFFF_FFFF) << 1, r119 & 0xFFFF_FFFF))
    r39 = r39 ^ r86
    r39 = (r39 >> 63) | (r39 << 1)
    r7 = u64.wrapping_add(u64.wrapping_add(r7, r54), u64.wrapping_mul((r7 & 0xFFFF_FFFF) << 1, r54 & 0xFFFF_FFFF))
    r102 = r102 ^ r7
    r102 = (r102 >> 32) | (r102 << 32)
    r87 = u64.wrapping_add(u64.wrapping_add(r87, r102), u64.wrapping_mul((r87 & 0xFFFF_FFFF) << 1, r102 & 0xFFFF_FFFF))
    r54 = r54 ^ r87
    r54 = (r54 >> 24) | (r54 << 40)
    r7 = u64.wrapping_add(u64.wrapping_add(r7, r54), u64.wrapping_mul((r7 & 0xFFFF_FFFF) << 1, r54 & 0xFFFF_FFFF))
    r102 = r102 ^ r7
    r102 = (r102 >> 16) | (r102 << 48)
    r87 = u64.wrapping_add(u64.wrapping_add(r87, r102), u64.wrapping_mul((r87 & 0xFFFF_FFFF) << 1, r102 & 0xFFFF_FFFF))
    r54 = r54 ^ r87
    r54 = (r54 >> 63) | (r54 << 1)
    r22 = u64.wrapping_add(u64.wrapping_add(r22, r55), u64.wrapping_mul((r22 & 0xFFFF_FFFF) << 1, r55 & 0xFFFF_FFFF))
    r103 = r103 ^ r22
    r103 = (r103 >> 32) | (r103 << 32)
    r70 = u64.wrapping_add(u64.wrapping_add(r70, r103), u64.wrapping_mul((r70 & 0xFFFF_FFFF) << 1, r103 & 0xFFFF_FFFF))
    r55 = r55 ^ r70
    r55 = (r55 >> 24) | (r55 << 40)
    r22 = u64.wrapping_add(u64.wrapping_add(r22, r55), u64.wrapping_mul((r22 & 0xFFFF_FFFF) << 1, r55 & 0xFFFF_FFFF))
    r103 = r103 ^ r22
    r103 = (r103 >> 16) | (r103 << 48)
    r70 = u64.wrapping_add(u64.wrapping_add(r70, r103), u64.wrapping_mul((r70 & 0xFFFF_FFFF) << 1, r103 & 0xFFFF_FFFF))
    r55 = r55 ^ r70
    r55 = (r55 >> 63) | (r55 << 1)
    r23 = u64.wrapping_add(u64.wrapping_add(r23, r38), u64.wrapping_mul((r23 & 0xFFFF_FFFF) << 1, r38 & 0xFFFF_FFFF))
    r118 = r118 ^ r23
    r118 = (r118 >> 32) | (r118 << 32)
    r71 = u64.wrapping_add(u64.wrapping_add(r71, r118), u64.wrapping_mul((r71 & 0xFFFF_FFFF) << 1, r118 & 0xFFFF_FFFF))
    r38 = r38 ^ r71
    r38 = (r38 >> 24) | (r38 << 40)
    r23 = u64.wrapping_add(u64.wrapping_add(r23, r38), u64.wrapping_mul((r23 & 0xFFFF_FFFF) << 1, r38 & 0xFFFF_FFFF))
    r118 = r118 ^ r23
    r118 = (r118 >> 16) | (r118 << 48)
    r71 = u64.wrapping_add(u64.wrapping_add(r71, r118), u64.wrapping_mul((r71 & 0xFFFF_FFFF) << 1, r118 & 0xFFFF_FFFF))
    r38 = r38 ^ r71
    r38 = (r38 >> 63) | (r38 << 1)
    // Column 4.
    r8 = u64.wrapping_add(u64.wrapping_add(r8, r40), u64.wrapping_mul((r8 & 0xFFFF_FFFF) << 1, r40 & 0xFFFF_FFFF))
    r104 = r104 ^ r8
    r104 = (r104 >> 32) | (r104 << 32)
    r72 = u64.wrapping_add(u64.wrapping_add(r72, r104), u64.wrapping_mul((r72 & 0xFFFF_FFFF) << 1, r104 & 0xFFFF_FFFF))
    r40 = r40 ^ r72
    r40 = (r40 >> 24) | (r40 << 40)
    r8 = u64.wrapping_add(u64.wrapping_add(r8, r40), u64.wrapping_mul((r8 & 0xFFFF_FFFF) << 1, r40 & 0xFFFF_FFFF))
    r104 = r104 ^ r8
    r104 = (r104 >> 16) | (r104 << 48)
    r72 = u64.wrapping_add(u64.wrapping_add(r72, r104), u64.wrapping_mul((r72 & 0xFFFF_FFFF) << 1, r104 & 0xFFFF_FFFF))
    r40 = r40 ^ r72
    r40 = (r40 >> 63) | (r40 << 1)
    r9 = u64.wrapping_add(u64.wrapping_add(r9, r41), u64.wrapping_mul((r9 & 0xFFFF_FFFF) << 1, r41 & 0xFFFF_FFFF))
    r105 = r105 ^ r9
    r105 = (r105 >> 32) | (r105 << 32)
    r73 = u64.wrapping_add(u64.wrapping_add(r73, r105), u64.wrapping_mul((r73 & 0xFFFF_FFFF) << 1, r105 & 0xFFFF_FFFF))
    r41 = r41 ^ r73
    r41 = (r41 >> 24) | (r41 << 40)
    r9 = u64.wrapping_add(u64.wrapping_add(r9, r41), u64.wrapping_mul((r9 & 0xFFFF_FFFF) << 1, r41 & 0xFFFF_FFFF))
    r105 = r105 ^ r9
    r105 = (r105 >> 16) | (r105 << 48)
    r73 = u64.wrapping_add(u64.wrapping_add(r73, r105), u64.wrapping_mul((r73 & 0xFFFF_FFFF) << 1, r105 & 0xFFFF_FFFF))
    r41 = r41 ^ r73
    r41 = (r41 >> 63) | (r41 << 1)
    r24 = u64.wrapping_add(u64.wrapping_add(r24, r56), u64.wrapping_mul((r24 & 0xFFFF_FFFF) << 1, r56 & 0xFFFF_FFFF))
    r120 = r120 ^ r24
    r120 = (r120 >> 32) | (r120 << 32)
    r88 = u64.wrapping_add(u64.wrapping_add(r88, r120), u64.wrapping_mul((r88 & 0xFFFF_FFFF) << 1, r120 & 0xFFFF_FFFF))
    r56 = r56 ^ r88
    r56 = (r56 >> 24) | (r56 << 40)
    r24 = u64.wrapping_add(u64.wrapping_add(r24, r56), u64.wrapping_mul((r24 & 0xFFFF_FFFF) << 1, r56 & 0xFFFF_FFFF))
    r120 = r120 ^ r24
    r120 = (r120 >> 16) | (r120 << 48)
    r88 = u64.wrapping_add(u64.wrapping_add(r88, r120), u64.wrapping_mul((r88 & 0xFFFF_FFFF) << 1, r120 & 0xFFFF_FFFF))
    r56 = r56 ^ r88
    r56 = (r56 >> 63) | (r56 << 1)
    r25 = u64.wrapping_add(u64.wrapping_add(r25, r57), u64.wrapping_mul((r25 & 0xFFFF_FFFF) << 1, r57 & 0xFFFF_FFFF))
    r121 = r121 ^ r25
    r121 = (r121 >> 32) | (r121 << 32)
    r89 = u64.wrapping_add(u64.wrapping_add(r89, r121), u64.wrapping_mul((r89 & 0xFFFF_FFFF) << 1, r121 & 0xFFFF_FFFF))
    r57 = r57 ^ r89
    r57 = (r57 >> 24) | (r57 << 40)
    r25 = u64.wrapping_add(u64.wrapping_add(r25, r57), u64.wrapping_mul((r25 & 0xFFFF_FFFF) << 1, r57 & 0xFFFF_FFFF))
    r121 = r121 ^ r25
    r121 = (r121 >> 16) | (r121 << 48)
    r89 = u64.wrapping_add(u64.wrapping_add(r89, r121), u64.wrapping_mul((r89 & 0xFFFF_FFFF) << 1, r121 & 0xFFFF_FFFF))
    r57 = r57 ^ r89
    r57 = (r57 >> 63) | (r57 << 1)
    r8 = u64.wrapping_add(u64.wrapping_add(r8, r41), u64.wrapping_mul((r8 & 0xFFFF_FFFF) << 1, r41 & 0xFFFF_FFFF))
    r121 = r121 ^ r8
    r121 = (r121 >> 32) | (r121 << 32)
    r88 = u64.wrapping_add(u64.wrapping_add(r88, r121), u64.wrapping_mul((r88 & 0xFFFF_FFFF) << 1, r121 & 0xFFFF_FFFF))
    r41 = r41 ^ r88
    r41 = (r41 >> 24) | (r41 << 40)
    r8 = u64.wrapping_add(u64.wrapping_add(r8, r41), u64.wrapping_mul((r8 & 0xFFFF_FFFF) << 1, r41 & 0xFFFF_FFFF))
    r121 = r121 ^ r8
    r121 = (r121 >> 16) | (r121 << 48)
    r88 = u64.wrapping_add(u64.wrapping_add(r88, r121), u64.wrapping_mul((r88 & 0xFFFF_FFFF) << 1, r121 & 0xFFFF_FFFF))
    r41 = r41 ^ r88
    r41 = (r41 >> 63) | (r41 << 1)
    r9 = u64.wrapping_add(u64.wrapping_add(r9, r56), u64.wrapping_mul((r9 & 0xFFFF_FFFF) << 1, r56 & 0xFFFF_FFFF))
    r104 = r104 ^ r9
    r104 = (r104 >> 32) | (r104 << 32)
    r89 = u64.wrapping_add(u64.wrapping_add(r89, r104), u64.wrapping_mul((r89 & 0xFFFF_FFFF) << 1, r104 & 0xFFFF_FFFF))
    r56 = r56 ^ r89
    r56 = (r56 >> 24) | (r56 << 40)
    r9 = u64.wrapping_add(u64.wrapping_add(r9, r56), u64.wrapping_mul((r9 & 0xFFFF_FFFF) << 1, r56 & 0xFFFF_FFFF))
    r104 = r104 ^ r9
    r104 = (r104 >> 16) | (r104 << 48)
    r89 = u64.wrapping_add(u64.wrapping_add(r89, r104), u64.wrapping_mul((r89 & 0xFFFF_FFFF) << 1, r104 & 0xFFFF_FFFF))
    r56 = r56 ^ r89
    r56 = (r56 >> 63) | (r56 << 1)
    r24 = u64.wrapping_add(u64.wrapping_add(r24, r57), u64.wrapping_mul((r24 & 0xFFFF_FFFF) << 1, r57 & 0xFFFF_FFFF))
    r105 = r105 ^ r24
    r105 = (r105 >> 32) | (r105 << 32)
    r72 = u64.wrapping_add(u64.wrapping_add(r72, r105), u64.wrapping_mul((r72 & 0xFFFF_FFFF) << 1, r105 & 0xFFFF_FFFF))
    r57 = r57 ^ r72
    r57 = (r57 >> 24) | (r57 << 40)
    r24 = u64.wrapping_add(u64.wrapping_add(r24, r57), u64.wrapping_mul((r24 & 0xFFFF_FFFF) << 1, r57 & 0xFFFF_FFFF))
    r105 = r105 ^ r24
    r105 = (r105 >> 16) | (r105 << 48)
    r72 = u64.wrapping_add(u64.wrapping_add(r72, r105), u64.wrapping_mul((r72 & 0xFFFF_FFFF) << 1, r105 & 0xFFFF_FFFF))
    r57 = r57 ^ r72
    r57 = (r57 >> 63) | (r57 << 1)
    r25 = u64.wrapping_add(u64.wrapping_add(r25, r40), u64.wrapping_mul((r25 & 0xFFFF_FFFF) << 1, r40 & 0xFFFF_FFFF))
    r120 = r120 ^ r25
    r120 = (r120 >> 32) | (r120 << 32)
    r73 = u64.wrapping_add(u64.wrapping_add(r73, r120), u64.wrapping_mul((r73 & 0xFFFF_FFFF) << 1, r120 & 0xFFFF_FFFF))
    r40 = r40 ^ r73
    r40 = (r40 >> 24) | (r40 << 40)
    r25 = u64.wrapping_add(u64.wrapping_add(r25, r40), u64.wrapping_mul((r25 & 0xFFFF_FFFF) << 1, r40 & 0xFFFF_FFFF))
    r120 = r120 ^ r25
    r120 = (r120 >> 16) | (r120 << 48)
    r73 = u64.wrapping_add(u64.wrapping_add(r73, r120), u64.wrapping_mul((r73 & 0xFFFF_FFFF) << 1, r120 & 0xFFFF_FFFF))
    r40 = r40 ^ r73
    r40 = (r40 >> 63) | (r40 << 1)
    // Column 5.
    r10 = u64.wrapping_add(u64.wrapping_add(r10, r42), u64.wrapping_mul((r10 & 0xFFFF_FFFF) << 1, r42 & 0xFFFF_FFFF))
    r106 = r106 ^ r10
    r106 = (r106 >> 32) | (r106 << 32)
    r74 = u64.wrapping_add(u64.wrapping_add(r74, r106), u64.wrapping_mul((r74 & 0xFFFF_FFFF) << 1, r106 & 0xFFFF_FFFF))
    r42 = r42 ^ r74
    r42 = (r42 >> 24) | (r42 << 40)
    r10 = u64.wrapping_add(u64.wrapping_add(r10, r42), u64.wrapping_mul((r10 & 0xFFFF_FFFF) << 1, r42 & 0xFFFF_FFFF))
    r106 = r106 ^ r10
    r106 = (r106 >> 16) | (r106 << 48)
    r74 = u64.wrapping_add(u64.wrapping_add(r74, r106), u64.wrapping_mul((r74 & 0xFFFF_FFFF) << 1, r106 & 0xFFFF_FFFF))
    r42 = r42 ^ r74
    r42 = (r42 >> 63) | (r42 << 1)
    r11 = u64.wrapping_add(u64.wrapping_add(r11, r43), u64.wrapping_mul((r11 & 0xFFFF_FFFF) << 1, r43 & 0xFFFF_FFFF))
    r107 = r107 ^ r11
    r107 = (r107 >> 32) | (r107 << 32)
    r75 = u64.wrapping_add(u64.wrapping_add(r75, r107), u64.wrapping_mul((r75 & 0xFFFF_FFFF) << 1, r107 & 0xFFFF_FFFF))
    r43 = r43 ^ r75
    r43 = (r43 >> 24) | (r43 << 40)
    r11 = u64.wrapping_add(u64.wrapping_add(r11, r43), u64.wrapping_mul((r11 & 0xFFFF_FFFF) << 1, r43 & 0xFFFF_FFFF))
    r107 = r107 ^ r11
    r107 = (r107 >> 16) | (r107 << 48)
    r75 = u64.wrapping_add(u64.wrapping_add(r75, r107), u64.wrapping_mul((r75 & 0xFFFF_FFFF) << 1, r107 & 0xFFFF_FFFF))
    r43 = r43 ^ r75
    r43 = (r43 >> 63) | (r43 << 1)
    r26 = u64.wrapping_add(u64.wrapping_add(r26, r58), u64.wrapping_mul((r26 & 0xFFFF_FFFF) << 1, r58 & 0xFFFF_FFFF))
    r122 = r122 ^ r26
    r122 = (r122 >> 32) | (r122 << 32)
    r90 = u64.wrapping_add(u64.wrapping_add(r90, r122), u64.wrapping_mul((r90 & 0xFFFF_FFFF) << 1, r122 & 0xFFFF_FFFF))
    r58 = r58 ^ r90
    r58 = (r58 >> 24) | (r58 << 40)
    r26 = u64.wrapping_add(u64.wrapping_add(r26, r58), u64.wrapping_mul((r26 & 0xFFFF_FFFF) << 1, r58 & 0xFFFF_FFFF))
    r122 = r122 ^ r26
    r122 = (r122 >> 16) | (r122 << 48)
    r90 = u64.wrapping_add(u64.wrapping_add(r90, r122), u64.wrapping_mul((r90 & 0xFFFF_FFFF) << 1, r122 & 0xFFFF_FFFF))
    r58 = r58 ^ r90
    r58 = (r58 >> 63) | (r58 << 1)
    r27 = u64.wrapping_add(u64.wrapping_add(r27, r59), u64.wrapping_mul((r27 & 0xFFFF_FFFF) << 1, r59 & 0xFFFF_FFFF))
    r123 = r123 ^ r27
    r123 = (r123 >> 32) | (r123 << 32)
    r91 = u64.wrapping_add(u64.wrapping_add(r91, r123), u64.wrapping_mul((r91 & 0xFFFF_FFFF) << 1, r123 & 0xFFFF_FFFF))
    r59 = r59 ^ r91
    r59 = (r59 >> 24) | (r59 << 40)
    r27 = u64.wrapping_add(u64.wrapping_add(r27, r59), u64.wrapping_mul((r27 & 0xFFFF_FFFF) << 1, r59 & 0xFFFF_FFFF))
    r123 = r123 ^ r27
    r123 = (r123 >> 16) | (r123 << 48)
    r91 = u64.wrapping_add(u64.wrapping_add(r91, r123), u64.wrapping_mul((r91 & 0xFFFF_FFFF) << 1, r123 & 0xFFFF_FFFF))
    r59 = r59 ^ r91
    r59 = (r59 >> 63) | (r59 << 1)
    r10 = u64.wrapping_add(u64.wrapping_add(r10, r43), u64.wrapping_mul((r10 & 0xFFFF_FFFF) << 1, r43 & 0xFFFF_FFFF))
    r123 = r123 ^ r10
    r123 = (r123 >> 32) | (r123 << 32)
    r90 = u64.wrapping_add(u64.wrapping_add(r90, r123), u64.wrapping_mul((r90 & 0xFFFF_FFFF) << 1, r123 & 0xFFFF_FFFF))
    r43 = r43 ^ r90
    r43 = (r43 >> 24) | (r43 << 40)
    r10 = u64.wrapping_add(u64.wrapping_add(r10, r43), u64.wrapping_mul((r10 & 0xFFFF_FFFF) << 1, r43 & 0xFFFF_FFFF))
    r123 = r123 ^ r10
    r123 = (r123 >> 16) | (r123 << 48)
    r90 = u64.wrapping_add(u64.wrapping_add(r90, r123), u64.wrapping_mul((r90 & 0xFFFF_FFFF) << 1, r123 & 0xFFFF_FFFF))
    r43 = r43 ^ r90
    r43 = (r43 >> 63) | (r43 << 1)
    r11 = u64.wrapping_add(u64.wrapping_add(r11, r58), u64.wrapping_mul((r11 & 0xFFFF_FFFF) << 1, r58 & 0xFFFF_FFFF))
    r106 = r106 ^ r11
    r106 = (r106 >> 32) | (r106 << 32)
    r91 = u64.wrapping_add(u64.wrapping_add(r91, r106), u64.wrapping_mul((r91 & 0xFFFF_FFFF) << 1, r106 & 0xFFFF_FFFF))
    r58 = r58 ^ r91
    r58 = (r58 >> 24) | (r58 << 40)
    r11 = u64.wrapping_add(u64.wrapping_add(r11, r58), u64.wrapping_mul((r11 & 0xFFFF_FFFF) << 1, r58 & 0xFFFF_FFFF))
    r106 = r106 ^ r11
    r106 = (r106 >> 16) | (r106 << 48)
    r91 = u64.wrapping_add(u64.wrapping_add(r91, r106), u64.wrapping_mul((r91 & 0xFFFF_FFFF) << 1, r106 & 0xFFFF_FFFF))
    r58 = r58 ^ r91
    r58 = (r58 >> 63) | (r58 << 1)
    r26 = u64.wrapping_add(u64.wrapping_add(r26, r59), u64.wrapping_mul((r26 & 0xFFFF_FFFF) << 1, r59 & 0xFFFF_FFFF))
    r107 = r107 ^ r26
    r107 = (r107 >> 32) | (r107 << 32)
    r74 = u64.wrapping_add(u64.wrapping_add(r74, r107), u64.wrapping_mul((r74 & 0xFFFF_FFFF) << 1, r107 & 0xFFFF_FFFF))
    r59 = r59 ^ r74
    r59 = (r59 >> 24) | (r59 << 40)
    r26 = u64.wrapping_add(u64.wrapping_add(r26, r59), u64.wrapping_mul((r26 & 0xFFFF_FFFF) << 1, r59 & 0xFFFF_FFFF))
    r107 = r107 ^ r26
    r107 = (r107 >> 16) | (r107 << 48)
    r74 = u64.wrapping_add(u64.wrapping_add(r74, r107), u64.wrapping_mul((r74 & 0xFFFF_FFFF) << 1, r107 & 0xFFFF_FFFF))
    r59 = r59 ^ r74
    r59 = (r59 >> 63) | (r59 << 1)
    r27 = u64.wrapping_add(u64.wrapping_add(r27, r42), u64.wrapping_mul((r27 & 0xFFFF_FFFF) << 1, r42 & 0xFFFF_FFFF))
    r122 = r122 ^ r27
    r122 = (r122 >> 32) | (r122 << 32)
    r75 = u64.wrapping_add(u64.wrapping_add(r75, r122), u64.wrapping_mul((r75 & 0xFFFF_FFFF) << 1, r122 & 0xFFFF_FFFF))
    r42 = r42 ^ r75
    r42 = (r42 >> 24) | (r42 << 40)
    r27 = u64.wrapping_add(u64.wrapping_add(r27, r42), u64.wrapping_mul((r27 & 0xFFFF_FFFF) << 1, r42 & 0xFFFF_FFFF))
    r122 = r122 ^ r27
    r122 = (r122 >> 16) | (r122 << 48)
    r75 = u64.wrapping_add(u64.wrapping_add(r75, r122), u64.wrapping_mul((r75 & 0xFFFF_FFFF) << 1, r122 & 0xFFFF_FFFF))
    r42 = r42 ^ r75
    r42 = (r42 >> 63) | (r42 << 1)
    // Column 6.
    r12 = u64.wrapping_add(u64.wrapping_add(r12, r44), u64.wrapping_mul((r12 & 0xFFFF_FFFF) << 1, r44 & 0xFFFF_FFFF))
    r108 = r108 ^ r12
    r108 = (r108 >> 32) | (r108 << 32)
    r76 = u64.wrapping_add(u64.wrapping_add(r76, r108), u64.wrapping_mul((r76 & 0xFFFF_FFFF) << 1, r108 & 0xFFFF_FFFF))
    r44 = r44 ^ r76
    r44 = (r44 >> 24) | (r44 << 40)
    r12 = u64.wrapping_add(u64.wrapping_add(r12, r44), u64.wrapping_mul((r12 & 0xFFFF_FFFF) << 1, r44 & 0xFFFF_FFFF))
    r108 = r108 ^ r12
    r108 = (r108 >> 16) | (r108 << 48)
    r76 = u64.wrapping_add(u64.wrapping_add(r76, r108), u64.wrapping_mul((r76 & 0xFFFF_FFFF) << 1, r108 & 0xFFFF_FFFF))
    r44 = r44 ^ r76
    r44 = (r44 >> 63) | (r44 << 1)
    r13 = u64.wrapping_add(u64.wrapping_add(r13, r45), u64.wrapping_mul((r13 & 0xFFFF_FFFF) << 1, r45 & 0xFFFF_FFFF))
    r109 = r109 ^ r13
    r109 = (r109 >> 32) | (r109 << 32)
    r77 = u64.wrapping_add(u64.wrapping_add(r77, r109), u64.wrapping_mul((r77 & 0xFFFF_FFFF) << 1, r109 & 0xFFFF_FFFF))
    r45 = r45 ^ r77
    r45 = (r45 >> 24) | (r45 << 40)
    r13 = u64.wrapping_add(u64.wrapping_add(r13, r45), u64.wrapping_mul((r13 & 0xFFFF_FFFF) << 1, r45 & 0xFFFF_FFFF))
    r109 = r109 ^ r13
    r109 = (r109 >> 16) | (r109 << 48)
    r77 = u64.wrapping_add(u64.wrapping_add(r77, r109), u64.wrapping_mul((r77 & 0xFFFF_FFFF) << 1, r109 & 0xFFFF_FFFF))
    r45 = r45 ^ r77
    r45 = (r45 >> 63) | (r45 << 1)
    r28 = u64.wrapping_add(u64.wrapping_add(r28, r60), u64.wrapping_mul((r28 & 0xFFFF_FFFF) << 1, r60 & 0xFFFF_FFFF))
    r124 = r124 ^ r28
    r124 = (r124 >> 32) | (r124 << 32)
    r92 = u64.wrapping_add(u64.wrapping_add(r92, r124), u64.wrapping_mul((r92 & 0xFFFF_FFFF) << 1, r124 & 0xFFFF_FFFF))
    r60 = r60 ^ r92
    r60 = (r60 >> 24) | (r60 << 40)
    r28 = u64.wrapping_add(u64.wrapping_add(r28, r60), u64.wrapping_mul((r28 & 0xFFFF_FFFF) << 1, r60 & 0xFFFF_FFFF))
    r124 = r124 ^ r28
    r124 = (r124 >> 16) | (r124 << 48)
    r92 = u64.wrapping_add(u64.wrapping_add(r92, r124), u64.wrapping_mul((r92 & 0xFFFF_FFFF) << 1, r124 & 0xFFFF_FFFF))
    r60 = r60 ^ r92
    r60 = (r60 >> 63) | (r60 << 1)
    r29 = u64.wrapping_add(u64.wrapping_add(r29, r61), u64.wrapping_mul((r29 & 0xFFFF_FFFF) << 1, r61 & 0xFFFF_FFFF))
    r125 = r125 ^ r29
    r125 = (r125 >> 32) | (r125 << 32)
    r93 = u64.wrapping_add(u64.wrapping_add(r93, r125), u64.wrapping_mul((r93 & 0xFFFF_FFFF) << 1, r125 & 0xFFFF_FFFF))
    r61 = r61 ^ r93
    r61 = (r61 >> 24) | (r61 << 40)
    r29 = u64.wrapping_add(u64.wrapping_add(r29, r61), u64.wrapping_mul((r29 & 0xFFFF_FFFF) << 1, r61 & 0xFFFF_FFFF))
    r125 = r125 ^ r29
    r125 = (r125 >> 16) | (r125 << 48)
    r93 = u64.wrapping_add(u64.wrapping_add(r93, r125), u64.wrapping_mul((r93 & 0xFFFF_FFFF) << 1, r125 & 0xFFFF_FFFF))
    r61 = r61 ^ r93
    r61 = (r61 >> 63) | (r61 << 1)
    r12 = u64.wrapping_add(u64.wrapping_add(r12, r45), u64.wrapping_mul((r12 & 0xFFFF_FFFF) << 1, r45 & 0xFFFF_FFFF))
    r125 = r125 ^ r12
    r125 = (r125 >> 32) | (r125 << 32)
    r92 = u64.wrapping_add(u64.wrapping_add(r92, r125), u64.wrapping_mul((r92 & 0xFFFF_FFFF) << 1, r125 & 0xFFFF_FFFF))
    r45 = r45 ^ r92
    r45 = (r45 >> 24) | (r45 << 40)
    r12 = u64.wrapping_add(u64.wrapping_add(r12, r45), u64.wrapping_mul((r12 & 0xFFFF_FFFF) << 1, r45 & 0xFFFF_FFFF))
    r125 = r125 ^ r12
    r125 = (r125 >> 16) | (r125 << 48)
    r92 = u64.wrapping_add(u64.wrapping_add(r92, r125), u64.wrapping_mul((r92 & 0xFFFF_FFFF) << 1, r125 & 0xFFFF_FFFF))
    r45 = r45 ^ r92
    r45 = (r45 >> 63) | (r45 << 1)
    r13 = u64.wrapping_add(u64.wrapping_add(r13, r60), u64.wrapping_mul((r13 & 0xFFFF_FFFF) << 1, r60 & 0xFFFF_FFFF))
    r108 = r108 ^ r13
    r108 = (r108 >> 32) | (r108 << 32)
    r93 = u64.wrapping_add(u64.wrapping_add(r93, r108), u64.wrapping_mul((r93 & 0xFFFF_FFFF) << 1, r108 & 0xFFFF_FFFF))
    r60 = r60 ^ r93
    r60 = (r60 >> 24) | (r60 << 40)
    r13 = u64.wrapping_add(u64.wrapping_add(r13, r60), u64.wrapping_mul((r13 & 0xFFFF_FFFF) << 1, r60 & 0xFFFF_FFFF))
    r108 = r108 ^ r13
    r108 = (r108 >> 16) | (r108 << 48)
    r93 = u64.wrapping_add(u64.wrapping_add(r93, r108), u64.wrapping_mul((r93 & 0xFFFF_FFFF) << 1, r108 & 0xFFFF_FFFF))
    r60 = r60 ^ r93
    r60 = (r60 >> 63) | (r60 << 1)
    r28 = u64.wrapping_add(u64.wrapping_add(r28, r61), u64.wrapping_mul((r28 & 0xFFFF_FFFF) << 1, r61 & 0xFFFF_FFFF))
    r109 = r109 ^ r28
    r109 = (r109 >> 32) | (r109 << 32)
    r76 = u64.wrapping_add(u64.wrapping_add(r76, r109), u64.wrapping_mul((r76 & 0xFFFF_FFFF) << 1, r109 & 0xFFFF_FFFF))
    r61 = r61 ^ r76
    r61 = (r61 >> 24) | (r61 << 40)
    r28 = u64.wrapping_add(u64.wrapping_add(r28, r61), u64.wrapping_mul((r28 & 0xFFFF_FFFF) << 1, r61 & 0xFFFF_FFFF))
    r109 = r109 ^ r28
    r109 = (r109 >> 16) | (r109 << 48)
    r76 = u64.wrapping_add(u64.wrapping_add(r76, r109), u64.wrapping_mul((r76 & 0xFFFF_FFFF) << 1, r109 & 0xFFFF_FFFF))
    r61 = r61 ^ r76
    r61 = (r61 >> 63) | (r61 << 1)
    r29 = u64.wrapping_add(u64.wrapping_add(r29, r44), u64.wrapping_mul((r29 & 0xFFFF_FFFF) << 1, r44 & 0xFFFF_FFFF))
    r124 = r124 ^ r29
    r124 = (r124 >> 32) | (r124 << 32)
    r77 = u64.wrapping_add(u64.wrapping_add(r77, r124), u64.wrapping_mul((r77 & 0xFFFF_FFFF) << 1, r124 & 0xFFFF_FFFF))
    r44 = r44 ^ r77
    r44 = (r44 >> 24) | (r44 << 40)
    r29 = u64.wrapping_add(u64.wrapping_add(r29, r44), u64.wrapping_mul((r29 & 0xFFFF_FFFF) << 1, r44 & 0xFFFF_FFFF))
    r124 = r124 ^ r29
    r124 = (r124 >> 16) | (r124 << 48)
    r77 = u64.wrapping_add(u64.wrapping_add(r77, r124), u64.wrapping_mul((r77 & 0xFFFF_FFFF) << 1, r124 & 0xFFFF_FFFF))
    r44 = r44 ^ r77
    r44 = (r44 >> 63) | (r44 << 1)
    // Column 7.
    r14 = u64.wrapping_add(u64.wrapping_add(r14, r46), u64.wrapping_mul((r14 & 0xFFFF_FFFF) << 1, r46 & 0xFFFF_FFFF))
    r110 = r110 ^ r14
    r110 = (r110 >> 32) | (r110 << 32)
    r78 = u64.wrapping_add(u64.wrapping_add(r78, r110), u64.wrapping_mul((r78 & 0xFFFF_FFFF) << 1, r110 & 0xFFFF_FFFF))
    r46 = r46 ^ r78
    r46 = (r46 >> 24) | (r46 << 40)
    r14 = u64.wrapping_add(u64.wrapping_add(r14, r46), u64.wrapping_mul((r14 & 0xFFFF_FFFF) << 1, r46 & 0xFFFF_FFFF))
    r110 = r110 ^ r14
    r110 = (r110 >> 16) | (r110 << 48)
    r78 = u64.wrapping_add(u64.wrapping_add(r78, r110), u64.wrapping_mul((r78 & 0xFFFF_FFFF) << 1, r110 & 0xFFFF_FFFF))
    r46 = r46 ^ r78
    r46 = (r46 >> 63) | (r46 << 1)
    r15 = u64.wrapping_add(u64.wrapping_add(r15, r47), u64.wrapping_mul((r15 & 0xFFFF_FFFF) << 1, r47 & 0xFFFF_FFFF))
    r111 = r111 ^ r15
    r111 = (r111 >> 32) | (r111 << 32)
    r79 = u64.wrapping_add(u64.wrapping_add(r79, r111), u64.wrapping_mul((r79 & 0xFFFF_FFFF) << 1, r111 & 0xFFFF_FFFF))
    r47 = r47 ^ r79
    r47 = (r47 >> 24) | (r47 << 40)
    r15 = u64.wrapping_add(u64.wrapping_add(r15, r47), u64.wrapping_mul((r15 & 0xFFFF_FFFF) << 1, r47 & 0xFFFF_FFFF))
    r111 = r111 ^ r15
    r111 = (r111 >> 16) | (r111 << 48)
    r79 = u64.wrapping_add(u64.wrapping_add(r79, r111), u64.wrapping_mul((r79 & 0xFFFF_FFFF) << 1, r111 & 0xFFFF_FFFF))
    r47 = r47 ^ r79
    r47 = (r47 >> 63) | (r47 << 1)
    r30 = u64.wrapping_add(u64.wrapping_add(r30, r62), u64.wrapping_mul((r30 & 0xFFFF_FFFF) << 1, r62 & 0xFFFF_FFFF))
    r126 = r126 ^ r30
    r126 = (r126 >> 32) | (r126 << 32)
    r94 = u64.wrapping_add(u64.wrapping_add(r94, r126), u64.wrapping_mul((r94 & 0xFFFF_FFFF) << 1, r126 & 0xFFFF_FFFF))
    r62 = r62 ^ r94
    r62 = (r62 >> 24) | (r62 << 40)
    r30 = u64.wrapping_add(u64.wrapping_add(r30, r62), u64.wrapping_mul((r30 & 0xFFFF_FFFF) << 1, r62 & 0xFFFF_FFFF))
    r126 = r126 ^ r30
    r126 = (r126 >> 16) | (r126 << 48)
    r94 = u64.wrapping_add(u64.wrapping_add(r94, r126), u64.wrapping_mul((r94 & 0xFFFF_FFFF) << 1, r126 & 0xFFFF_FFFF))
    r62 = r62 ^ r94
    r62 = (r62 >> 63) | (r62 << 1)
    r31 = u64.wrapping_add(u64.wrapping_add(r31, r63), u64.wrapping_mul((r31 & 0xFFFF_FFFF) << 1, r63 & 0xFFFF_FFFF))
    r127 = r127 ^ r31
    r127 = (r127 >> 32) | (r127 << 32)
    r95 = u64.wrapping_add(u64.wrapping_add(r95, r127), u64.wrapping_mul((r95 & 0xFFFF_FFFF) << 1, r127 & 0xFFFF_FFFF))
    r63 = r63 ^ r95
    r63 = (r63 >> 24) | (r63 << 40)
    r31 = u64.wrapping_add(u64.wrapping_add(r31, r63), u64.wrapping_mul((r31 & 0xFFFF_FFFF) << 1, r63 & 0xFFFF_FFFF))
    r127 = r127 ^ r31
    r127 = (r127 >> 16) | (r127 << 48)
    r95 = u64.wrapping_add(u64.wrapping_add(r95, r127), u64.wrapping_mul((r95 & 0xFFFF_FFFF) << 1, r127 & 0xFFFF_FFFF))
    r63 = r63 ^ r95
    r63 = (r63 >> 63) | (r63 << 1)
    r14 = u64.wrapping_add(u64.wrapping_add(r14, r47), u64.wrapping_mul((r14 & 0xFFFF_FFFF) << 1, r47 & 0xFFFF_FFFF))
    r127 = r127 ^ r14
    r127 = (r127 >> 32) | (r127 << 32)
    r94 = u64.wrapping_add(u64.wrapping_add(r94, r127), u64.wrapping_mul((r94 & 0xFFFF_FFFF) << 1, r127 & 0xFFFF_FFFF))
    r47 = r47 ^ r94
    r47 = (r47 >> 24) | (r47 << 40)
    r14 = u64.wrapping_add(u64.wrapping_add(r14, r47), u64.wrapping_mul((r14 & 0xFFFF_FFFF) << 1, r47 & 0xFFFF_FFFF))
    r127 = r127 ^ r14
    r127 = (r127 >> 16) | (r127 << 48)
    r94 = u64.wrapping_add(u64.wrapping_add(r94, r127), u64.wrapping_mul((r94 & 0xFFFF_FFFF) << 1, r127 & 0xFFFF_FFFF))
    r47 = r47 ^ r94
    r47 = (r47 >> 63) | (r47 << 1)
    r15 = u64.wrapping_add(u64.wrapping_add(r15, r62), u64.wrapping_mul((r15 & 0xFFFF_FFFF) << 1, r62 & 0xFFFF_FFFF))
    r110 = r110 ^ r15
    r110 = (r110 >> 32) | (r110 << 32)
    r95 = u64.wrapping_add(u64.wrapping_add(r95, r110), u64.wrapping_mul((r95 & 0xFFFF_FFFF) << 1, r110 & 0xFFFF_FFFF))
    r62 = r62 ^ r95
    r62 = (r62 >> 24) | (r62 << 40)
    r15 = u64.wrapping_add(u64.wrapping_add(r15, r62), u64.wrapping_mul((r15 & 0xFFFF_FFFF) << 1, r62 & 0xFFFF_FFFF))
    r110 = r110 ^ r15
    r110 = (r110 >> 16) | (r110 << 48)
    r95 = u64.wrapping_add(u64.wrapping_add(r95, r110), u64.wrapping_mul((r95 & 0xFFFF_FFFF) << 1, r110 & 0xFFFF_FFFF))
    r62 = r62 ^ r95
    r62 = (r62 >> 63) | (r62 << 1)
    r30 = u64.wrapping_add(u64.wrapping_add(r30, r63), u64.wrapping_mul((r30 & 0xFFFF_FFFF) << 1, r63 & 0xFFFF_FFFF))
    r111 = r111 ^ r30
    r111 = (r111 >> 32) | (r111 << 32)
    r78 = u64.wrapping_add(u64.wrapping_add(r78, r111), u64.wrapping_mul((r78 & 0xFFFF_FFFF) << 1, r111 & 0xFFFF_FFFF))
    r63 = r63 ^ r78
    r63 = (r63 >> 24) | (r63 << 40)
    r30 = u64.wrapping_add(u64.wrapping_add(r30, r63), u64.wrapping_mul((r30 & 0xFFFF_FFFF) << 1, r63 & 0xFFFF_FFFF))
    r111 = r111 ^ r30
    r111 = (r111 >> 16) | (r111 << 48)
    r78 = u64.wrapping_add(u64.wrapping_add(r78, r111), u64.wrapping_mul((r78 & 0xFFFF_FFFF) << 1, r111 & 0xFFFF_FFFF))
    r63 = r63 ^ r78
    r63 = (r63 >> 63) | (r63 << 1)
    r31 = u64.wrapping_add(u64.wrapping_add(r31, r46), u64.wrapping_mul((r31 & 0xFFFF_FFFF) << 1, r46 & 0xFFFF_FFFF))
    r126 = r126 ^ r31
    r126 = (r126 >> 32) | (r126 << 32)
    r79 = u64.wrapping_add(u64.wrapping_add(r79, r126), u64.wrapping_mul((r79 & 0xFFFF_FFFF) << 1, r126 & 0xFFFF_FFFF))
    r46 = r46 ^ r79
    r46 = (r46 >> 24) | (r46 << 40)
    r31 = u64.wrapping_add(u64.wrapping_add(r31, r46), u64.wrapping_mul((r31 & 0xFFFF_FFFF) << 1, r46 & 0xFFFF_FFFF))
    r126 = r126 ^ r31
    r126 = (r126 >> 16) | (r126 << 48)
    r79 = u64.wrapping_add(u64.wrapping_add(r79, r126), u64.wrapping_mul((r79 & 0xFFFF_FFFF) << 1, r126 & 0xFFFF_FFFF))
    r46 = r46 ^ r79
    r46 = (r46 >> 63) | (r46 << 1)
    // end of generated
    // generated: store the words (scripts/hashgen/gen_blake2.py)
    b[0] = r0
    b[1] = r1
    b[2] = r2
    b[3] = r3
    b[4] = r4
    b[5] = r5
    b[6] = r6
    b[7] = r7
    b[8] = r8
    b[9] = r9
    b[10] = r10
    b[11] = r11
    b[12] = r12
    b[13] = r13
    b[14] = r14
    b[15] = r15
    b[16] = r16
    b[17] = r17
    b[18] = r18
    b[19] = r19
    b[20] = r20
    b[21] = r21
    b[22] = r22
    b[23] = r23
    b[24] = r24
    b[25] = r25
    b[26] = r26
    b[27] = r27
    b[28] = r28
    b[29] = r29
    b[30] = r30
    b[31] = r31
    b[32] = r32
    b[33] = r33
    b[34] = r34
    b[35] = r35
    b[36] = r36
    b[37] = r37
    b[38] = r38
    b[39] = r39
    b[40] = r40
    b[41] = r41
    b[42] = r42
    b[43] = r43
    b[44] = r44
    b[45] = r45
    b[46] = r46
    b[47] = r47
    b[48] = r48
    b[49] = r49
    b[50] = r50
    b[51] = r51
    b[52] = r52
    b[53] = r53
    b[54] = r54
    b[55] = r55
    b[56] = r56
    b[57] = r57
    b[58] = r58
    b[59] = r59
    b[60] = r60
    b[61] = r61
    b[62] = r62
    b[63] = r63
    b[64] = r64
    b[65] = r65
    b[66] = r66
    b[67] = r67
    b[68] = r68
    b[69] = r69
    b[70] = r70
    b[71] = r71
    b[72] = r72
    b[73] = r73
    b[74] = r74
    b[75] = r75
    b[76] = r76
    b[77] = r77
    b[78] = r78
    b[79] = r79
    b[80] = r80
    b[81] = r81
    b[82] = r82
    b[83] = r83
    b[84] = r84
    b[85] = r85
    b[86] = r86
    b[87] = r87
    b[88] = r88
    b[89] = r89
    b[90] = r90
    b[91] = r91
    b[92] = r92
    b[93] = r93
    b[94] = r94
    b[95] = r95
    b[96] = r96
    b[97] = r97
    b[98] = r98
    b[99] = r99
    b[100] = r100
    b[101] = r101
    b[102] = r102
    b[103] = r103
    b[104] = r104
    b[105] = r105
    b[106] = r106
    b[107] = r107
    b[108] = r108
    b[109] = r109
    b[110] = r110
    b[111] = r111
    b[112] = r112
    b[113] = r113
    b[114] = r114
    b[115] = r115
    b[116] = r116
    b[117] = r117
    b[118] = r118
    b[119] = r119
    b[120] = r120
    b[121] = r121
    b[122] = r122
    b[123] = r123
    b[124] = r124
    b[125] = r125
    b[126] = r126
    b[127] = r127
    // end of generated
}

// mix writes the block function of the blocks at prev and at other to
// the block at cur, all three offsets in words into m: G(X, Y) is
// P(X xor Y) xor X xor Y. From the second pass on the result is xored
// over what the block held, which is what version 1.3 added.
fn mix(m: inout List[u64], prev: size, other: size, cur: size, over: bool) {
    var r = [128]u64{}
    for k in 0..size(128) { r[k] = m[prev + k] ^ m[other + k] }
    permute(&r)
    if over {
        for k in 0..size(128) { m[cur + k] = m[cur + k] ^ r[k] ^ m[prev + k] ^ m[other + k] }
    } else {
        for k in 0..size(128) { m[cur + k] = r[k] ^ m[prev + k] ^ m[other + k] }
    }
    subtle.wipe(&r)
}

// next_addresses makes the next block of 128 addresses for the kinds
// that do not take them from the memory: the counter in input goes up
// by one and the block is G(0, G(0, input)).
fn next_addresses(input: inout [128]u64, addr: inout [128]u64) {
    input[6] += 1
    addr = input
    permute(&addr)
    for k in 0..size(128) { addr[k] = addr[k] ^ input[k] }
    var first = addr
    permute(&addr)
    for k in 0..size(128) { addr[k] = addr[k] ^ first[k] }
}

// The input of the address blocks of a segment, its counter at zero.
fn address_input(s: Shape, pass: size, lane: size, slice: size) -> [128]u64 {
    var input = [128]u64{}
    input[0] = u64(pass)
    input[1] = u64(lane)
    input[2] = u64(slice)
    input[3] = u64(s.blocks)
    input[4] = u64(s.passes)
    input[5] = u64(s.kind)
    return input
}

// Whether the addresses of a segment come from the counter and not
// from the memory: always for Argon2i, and for Argon2id in the first
// two slices of the first pass.
fn independent(s: Shape, pass: size, slice: size) -> bool {
    return s.kind == 1 || (s.kind == 2 && pass == 0 && slice < 2)
}

// The lane a block refers to, from the high half of its 64 bits of
// address: its own in the first slice of the first pass, when no
// other lane has anything yet.
fn reference_lane(s: Shape, pass: size, slice: size, lane: size, j: u64) -> size {
    if pass == 0 && slice == 0 { return lane }
    return size((j >> 32) % u64(s.lanes))
}

// The column of the block that block `idx` of a segment refers to,
// from the low half of its 64 bits of address. The blocks it may
// refer to are those written before it that are not being written
// now: in its own lane, everything up to the block before the
// previous one; in another lane, the slices that are complete. The
// low bits pick one of them, nearer blocks more often.
fn reference_column(s: Shape, pass: size, slice: size, idx: size, same: bool, j: u64) -> size {
    var area: size = 0
    if pass == 0 {
        if slice == 0 {
            area = idx - 1
        } else if same {
            area = slice * s.seg + idx - 1
        } else {
            area = slice * s.seg - (if idx == 0 { 1 } else { 0 })
        }
    } else if same {
        area = s.q - s.seg + idx - 1
    } else {
        area = s.q - s.seg - (if idx == 0 { 1 } else { 0 })
    }
    let j1 = j & 0xFFFF_FFFF
    let x = (j1 * j1) >> 32
    let y = (u64(area) * x) >> 32
    let rel = area - 1 - size(y)
    var start: size = 0
    if pass != 0 && slice != 3 { start = (slice + 1) * s.seg }
    return (start + rel) % s.q
}

// fill_segment computes one slice of one lane in the flat memory,
// where block (lane, column) is at word 128 * (lane * q + column).
fn fill_segment(m: inout List[u64], s: Shape, pass: size, slice: size, lane: size) {
    let counted = independent(s, pass, slice)
    var input = address_input(s, pass, lane, slice)
    var addr = [128]u64{}
    var start: size = 0
    if pass == 0 && slice == 0 {
        // The first two blocks of a lane come from the first hash.
        start = 2
        if counted { next_addresses(&input, &addr) }
    }
    for idx in start..s.seg {
        let column = slice * s.seg + idx
        let cur = lane * s.q + column
        let prev = if column == 0 { cur + s.q - 1 } else { cur - 1 }
        var j: u64 = 0
        if counted {
            if idx % 128 == 0 { next_addresses(&input, &addr) }
            j = addr[idx % 128]
        } else {
            j = m[128 * prev]
        }
        let other_lane = reference_lane(s, pass, slice, lane, j)
        let other = other_lane * s.q + reference_column(s, pass, slice, idx, other_lane == lane, j)
        mix(&m, 128 * prev, 128 * other, 128 * cur, pass != 0)
    }
    subtle.wipe(&addr)
}

// When tasks share the memory it is held in pieces, one per lane and
// slice, each behind a lock, and the pieces travel together.
struct Shared {
    pieces: List[sync.Mutex[List[u64]]]
    // One gate per piece, 1 while a task reads it. Reading a block is a
    // copy of a kilobyte, and a Mutex that two tasks want at once
    // parks the second and hands it the lock for when it runs again:
    // the piece then stays locked across a trip through the scheduler,
    // every other reader parks behind it, and the lanes run one at a
    // time and slower than in turn. So a task takes the gate first,
    // trying again at once while it is taken, and the Mutex, which is
    // still what makes the piece reachable, is never found held.
    gates: List[sync.AtomicInt]
}

// How often a task tries a gate before it sleeps a moment.
let turns: int = 4096

// fetch copies block `column` of a lane out of the piece that holds
// it, under the lock of that piece.
fn fetch(m: Shared, s: Shape, lane: size, column: size, out: inout [128]u64) {
    let at = 128 * (column % s.seg)
    let i = 4 * lane + column / s.seg
    // The gate is always taken before the lock, so the lock is never
    // found held and never parks.
    var tries = 0
    while !m.gates[i].compare_swap(0, 1) {
        tries += 1
        if tries == turns {
            // Whoever holds the gate has lost its thread: wait out of
            // its way.
            time.sleep(time.microseconds(50))
            tries = 0
        }
    }
    m.pieces[i].lock(fn(words) {
        for k in 0..size(128) { out[k] = words[at + k] }
    })
    m.gates[i].store(0)
}

// fill_piece is fill_segment as a task: it takes its own piece out of
// its lock for as long as it fills it, since no other lane may refer
// to a slice that is being written, and reads every other block it
// needs through `fetch`.
fn fill_piece(m: own Shared, s: Shape, pass: size, slice: size, lane: size, done: own sync.WaitGroup) {
    var mine = m.pieces[4 * lane + slice].swap(List[u64]())
    let counted = independent(s, pass, slice)
    var input = address_input(s, pass, lane, slice)
    var addr = [128]u64{}
    var prev = [128]u64{}
    var other = [128]u64{}
    var r = [128]u64{}
    var start: size = 0
    if pass == 0 && slice == 0 {
        start = 2
        if counted { next_addresses(&input, &addr) }
        for k in 0..size(128) { prev[k] = mine[128 + k] }
    } else {
        fetch(m, s, lane, (slice * s.seg + s.q - 1) % s.q, &prev)
    }
    for idx in start..s.seg {
        var j = prev[0]
        if counted {
            if idx % 128 == 0 { next_addresses(&input, &addr) }
            j = addr[idx % 128]
        }
        let other_lane = reference_lane(s, pass, slice, lane, j)
        let column = reference_column(s, pass, slice, idx, other_lane == lane, j)
        if other_lane == lane && column / s.seg == slice {
            let at = 128 * (column % s.seg)
            for k in 0..size(128) { other[k] = mine[at + k] }
        } else {
            fetch(m, s, other_lane, column, &other)
        }
        for k in 0..size(128) {
            prev[k] = prev[k] ^ other[k]
            r[k] = prev[k]
        }
        permute(&r)
        let at = 128 * idx
        if pass != 0 {
            for k in 0..size(128) { prev[k] = prev[k] ^ r[k] ^ mine[at + k] }
        } else {
            for k in 0..size(128) { prev[k] = prev[k] ^ r[k] }
        }
        for k in 0..size(128) { mine[at + k] = prev[k] }
    }
    subtle.wipe(&addr)
    subtle.wipe(&prev)
    subtle.wipe(&other)
    subtle.wipe(&r)
    discard m.pieces[4 * lane + slice].swap(mine)
    done.done()
}

// The first block or the second of a lane, as 128 words appended to
// words: H' of the first hash, the number of the block and the lane.
fn first_block(h0: inout [72]u8, which: size, lane: size, words: inout List[u64]) {
    let a = le32(which)
    let b = le32(lane)
    for k in 0..size(4) {
        h0[64 + k] = a[k]
        h0[68 + k] = b[k]
    }
    var bytes = List[u8]()
    long_hash(h0, 1024, &bytes)
    for w in 0..size(128) {
        var x: u64 = 0
        for k in 0..size(8) { x = x | (u64(bytes[8 * w + k]) << u64(8 * k)) }
        words.push(x)
    }
    subtle.wipe_list(&bytes)
}

// The tag: H' of the last blocks of the lanes xored together.
fn finish(last: inout [128]u64, n: size) -> string {
    var bytes = [1024]u8{}
    for w in 0..size(128) {
        for k in 0..size(8) { bytes[8 * w + k] = u8.truncate(last[w] >> u64(8 * k)) }
    }
    var tag = List[u8]()
    long_hash(bytes, n, &tag)
    var out = strbuf()
    for k in 0..n { out.push_byte(tag[k]) }
    subtle.wipe(&bytes)
    subtle.wipe(&last)
    subtle.wipe_list(&tag)
    return out.into_string()
}

// The lanes in turn, in one buffer.
fn run_flat(s: Shape, h0: inout [72]u8, n: size) -> string {
    var m = List[u64]()
    for lane in 0..s.lanes {
        first_block(&h0, 0, lane, &m)
        first_block(&h0, 1, lane, &m)
        for _ in 0..128 * (s.q - 2) { m.push(0) }
    }
    for pass in 0..s.passes {
        for slice in 0..size(4) {
            for lane in 0..s.lanes { fill_segment(&m, s, pass, slice, lane) }
        }
    }
    var last = [128]u64{}
    for lane in 0..s.lanes {
        let at = 128 * (lane * s.q + s.q - 1)
        for k in 0..size(128) { last[k] = last[k] ^ m[at + k] }
    }
    subtle.wipe_list(&m)
    return finish(&last, n)
}

// The lanes of each slice by as many tasks, the memory in one piece
// per lane and slice.
fn run_tasks(s: Shape, h0: inout [72]u8, n: size) -> string {
    var m = Shared{ pieces: List(), gates: List() }
    for lane in 0..s.lanes {
        for slice in 0..size(4) {
            var words = List[u64]()
            if slice == 0 {
                first_block(&h0, 0, lane, &words)
                first_block(&h0, 1, lane, &words)
            }
            while words.len() < 128 * s.seg { words.push(0) }
            m.pieces.push(sync.mutex(words))
            m.gates.push(sync.atomic(0))
        }
    }
    for pass in 0..s.passes {
        for slice in 0..size(4) {
            let done = sync.wait_group()
            done.add(int(s.lanes))
            for lane in 0..s.lanes { spawn fill_piece(m.copy(), s, pass, slice, lane, done.copy()) }
            done.wait()
        }
    }
    var last = [128]u64{}
    var block = [128]u64{}
    for lane in 0..s.lanes {
        fetch(m, s, lane, s.q - 1, &block)
        for k in 0..size(128) { last[k] = last[k] ^ block[k] }
    }
    subtle.wipe(&block)
    for piece in m.pieces { piece.lock(fn(words) { subtle.wipe_list(&words) }) }
    return finish(&last, n)
}

/// n bytes of Argon2 from password and salt under the parameters p:
/// the tag, as raw bytes. A parameter out of the ranges of the RFC is
/// an error, and nothing is computed. The call fills `p.memory_kib`
/// KiB of memory and wipes it before it returns.
pub fn derive(p: Params, password: string, salt: string, n: size) -> Result[string, Error] {
    check(p, n)?
    if password.len() > max32 { return Err(Error.InputTooLong(what: "password", got: password.len())) }
    if salt.len() > max32 { return Err(Error.InputTooLong(what: "salt", got: salt.len())) }
    let lanes = p.parallelism
    let seg = p.memory_kib / (4 * lanes)
    let s = Shape{ kind: size(p.kind), passes: p.time, lanes: lanes, q: 4 * seg, seg: seg, blocks: 4 * seg * lanes }
    // H0: BLAKE2b-512 of every parameter and every input, each input
    // behind its length.
    var h = blake2.hash_b512.copy()
    h.update_bytes(le32(lanes))
    h.update_bytes(le32(n))
    h.update_bytes(le32(p.memory_kib))
    h.update_bytes(le32(p.time))
    h.update_bytes(le32(version))
    h.update_bytes(le32(s.kind))
    h.update_bytes(le32(password.len()))
    h.update(password)
    h.update_bytes(le32(salt.len()))
    h.update(salt)
    h.update_bytes(le32(p.secret.len()))
    h.update(p.secret)
    h.update_bytes(le32(p.data.len()))
    h.update(p.data)
    var d = [64]u8{}
    h.sum_into(&d)
    subtle.wipe(&h)
    var h0 = [72]u8{}
    for k in 0..size(64) { h0[k] = d[k] }
    subtle.wipe(&d)
    let tag = if lanes > 1 && p.tasks { run_tasks(s, &h0, n) } else { run_flat(s, &h0, n) }
    subtle.wipe(&h0)
    return Ok(tag)
}
