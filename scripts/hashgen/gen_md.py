#!/usr/bin/env python3
"""Writes std/crypto/sha1/sha1.dx and std/crypto/md5/md5.dx: the rounds are generated.

  gen_md.py sha1|md5 OUT
"""
import math
import sys


def add(*xs):
    e = xs[0]
    for x in xs[1:]:
        e = f"u32.wrapping_add({e}, {x})"
    return e


def rl(x, n):
    return f"(({x} << {n}) | ({x} >> {32 - n}))"


def sha1_rounds():
    out = []
    x = ["x0", "x1", "x2", "x3", "x4"]
    for t in range(80):
        a, b, c, d, e = [x[(i - t) % 5] for i in range(5)]
        w = f"w{t % 16}"
        if t >= 16:
            mix = f"w{(t - 3) % 16} ^ w{(t - 8) % 16} ^ w{(t - 14) % 16} ^ {w}"
            out.append(f"{w} = {mix}")
            out.append(f"{w} = {rl(w, 1)}")
        if t < 20:
            f, k = f"{d} ^ ({b} & ({c} ^ {d}))", 0x5A827999
        elif t < 40:
            f, k = f"{b} ^ {c} ^ {d}", 0x6ED9EBA1
        elif t < 60:
            f, k = f"({b} & {c}) | ({d} & ({b} | {c}))", 0x8F1BBCDC
        else:
            f, k = f"{b} ^ {c} ^ {d}", 0xCA62C1D6
        out.append(f"{e} = {add(e, rl(a, 5), f, '0x%08x' % k, w)}")
        out.append(f"{b} = {rl(b, 30)}")
    return "\n".join("    " + l for l in out)


def md5_rounds():
    out = []
    x = ["x0", "x1", "x2", "x3"]
    shifts = [[7, 12, 17, 22], [5, 9, 14, 20], [4, 11, 16, 23], [6, 10, 15, 21]]
    for i in range(64):
        a, b, c, d = [x[(j - i) % 4] for j in range(4)]
        r = i // 16
        if r == 0:
            f, g = f"{d} ^ ({b} & ({c} ^ {d}))", i
        elif r == 1:
            f, g = f"{c} ^ ({d} & ({b} ^ {c}))", (5 * i + 1) % 16
        elif r == 2:
            f, g = f"{b} ^ {c} ^ {d}", (3 * i + 5) % 16
        else:
            f, g = f"{c} ^ ({b} | ~{d})", (7 * i) % 16
        # RFC 1321: the constant of step i is the integer part of 2^32 |sin(i + 1)|.
        k = int(abs(math.sin(i + 1)) * 4294967296)
        s = shifts[r][i % 4]
        out.append(f"{a} = {add(a, f, f'w{g}', '0x%08x' % k)}")
        out.append(f"{a} = {add(b, rl(a, s))}")
    return "\n".join("    " + l for l in out)


def be(p, i):
    return f"(u32({p}[{i}]) << 24) | (u32({p}[{i + 1}]) << 16) | (u32({p}[{i + 2}]) << 8) | u32({p}[{i + 3}])"


def le(p, i):
    return f"u32({p}[{i}]) | (u32({p}[{i + 1}]) << 8) | (u32({p}[{i + 2}]) << 16) | (u32({p}[{i + 3}]) << 24)"


SHA1 = dict(
    overview='''// SHA-1 (FIPS 180-4), for the protocols that still need it: a one-shot
// sum and a streaming Hasher that is also an io.Writer.
//
//   sha1.hex_sum("abc")
//   var h = sha1.new()
//   h.update(chunk)
//   let digest = h.sum()
//
// SHA-1 is broken for collision resistance: two different inputs with
// the same digest can be made, and have been, so it must not be used
// where someone who gains by a collision chooses the input:
// signatures, certificates, content addresses of files from others.
// It is here for interoperability only: Git object names, the
// WebSocket handshake, HOTP and TOTP, old TLS and SSH peers. HMAC-SHA1
// is not affected by the collisions and remains in those protocols;
// new designs use sha256. `hash` describes it to the packages that
// work over any hash (hmac, hkdf, pbkdf2).
//
// This is portable scalar code with the 80 rounds written out and the
// state held in locals. Its control flow and memory access depend on
// the length of the input and never on its bytes: the function is
// additions, rotations and bitwise logic on 32-bit words, with no
// table indexed by data and no branch on data. The state is not wiped
// from memory.''',
    name="SHA-1", n=5, dsize=20, rounds=sha1_rounds, load=be,
    iv="0x67452301, 0xEFCDAB89, 0x98BADCFE, 0x10325476, 0xC3D2E1F0",
    compress_doc='''// compress folds one block, as sixteen big-endian words, into the
// state. The five working variables and the sixteen words of the
// message schedule live in locals, and the 80 rounds are written out:
// each adds to the variable that plays e and rotates the one that
// plays b, and the roles turn by one, so nothing is moved between
// rounds. The schedule is extended in place, word t over word t - 16.''',
    words_expr="(u32(b[j]) << 24) | (u32(b[j + 1]) << 16) | (u32(b[j + 2]) << 8) | u32(b[j + 3])",
    words_doc="// The sixteen big-endian words of a buffered block.",
    length="    for i in 0..size(8) { block[56 + i] = u8.truncate(bits >> u64(56 - 8 * i)) }",
    out="    for i in 0..size(20) { out[i] = u8.truncate(st[i / 4] >> u32(24 - 8 * (i % 4))) }",
    hexlen=40,
)

MD5 = dict(
    overview='''// MD5 (RFC 1321), for the formats and protocols that still carry it:
// a one-shot sum and a streaming Hasher that is also an io.Writer.
//
//   md5.hex_sum("abc")
//   var h = md5.new()
//   h.update(chunk)
//   let digest = h.sum()
//
// MD5 is broken for collision resistance, and cheaply: two different
// inputs with the same digest are made in seconds, so it must never be
// used where someone who gains by a collision chooses the input, and
// never for signatures, certificates or passwords. It is here for
// interoperability only: Content-MD5 and ETag headers, checksums that
// old tools publish, HTTP digest authentication, legacy file formats.
// As a checksum against accidental corruption it still works; so does
// `hash.crc32`, faster. New designs use sha256. `hash` describes it to
// the packages that work over any hash, for the old protocols that
// name HMAC-MD5.
//
// This is portable scalar code with the 64 steps written out and the
// state held in locals. Its control flow and memory access depend on
// the length of the input and never on its bytes: the function is
// additions, rotations and bitwise logic on 32-bit words, with no
// table indexed by data and no branch on data. The state is not wiped
// from memory.''',
    name="MD5", n=4, dsize=16, rounds=md5_rounds, load=le,
    iv="0x67452301, 0xefcdab89, 0x98badcfe, 0x10325476",
    compress_doc='''// compress folds one block, as sixteen little-endian words, into the
// state. The four working variables live in locals and the 64 steps
// are written out, each with its constant, its message word and its
// rotation: a step rewrites the variable that plays a, and the roles
// turn by one, so nothing is moved between steps.''',
    words_expr="u32(b[j]) | (u32(b[j + 1]) << 8) | (u32(b[j + 2]) << 16) | (u32(b[j + 3]) << 24)",
    words_doc="// The sixteen little-endian words of a buffered block.",
    length="    for i in 0..size(8) { block[56 + i] = u8.truncate(bits >> u64(8 * i)) }",
    out="    for i in 0..size(16) { out[i] = u8.truncate(st[i / 4] >> u32(8 * (i % 4))) }",
    hexlen=32,
)

TEMPLATE = '''@@OVERVIEW@@
import "encoding/hex"
import "io"

/// The size of a digest in bytes.
pub let digest_size: size = @@DSIZE@@
/// The size in bytes of the blocks the hash works on, which HMAC needs.
pub let block_size: size = 64

/// A hash in progress. It holds no pointers: a copy is an independent
/// hash from the same point.
pub struct Hasher {
    h: [@@N@@]u32
    // The bytes not yet compressed: fewer than a block.
    buf: [64]u8
    held: size
    // The length of everything fed, in bytes.
    total: u64
}

/// A fresh hasher, with nothing fed to it.
pub fn new() -> Hasher {
    return Hasher{ h: [@@IV@@], buf: [64]u8{}, held: 0, total: 0 }
}

/// @@NAME@@ as a value, for the functions that take any hash, where an
/// old protocol asks for it. It is a fresh hasher, which they copy and
/// never change.
pub let hash: Hasher = new()

/// The digest of s, as @@DSIZE@@ raw bytes.
pub fn sum(s: string) -> string {
    var h = new()
    h.update(s)
    return h.sum()
}

/// The digest of s in lowercase hex.
pub fn hex_sum(s: string) -> string {
    return hex.encode(sum(s))
}

@@COMPRESS_DOC@@
fn compress(st: mut [@@N@@]u32, m: [16]u32) {
@@LOADX@@
@@LOADW@@
@@ROUNDS@@
@@STOREX@@
}

@@WORDS_DOC@@
fn words(b: [64]u8) -> [16]u32 {
    var m = [16]u32{}
    for i in 0..size(16) {
        let j = 4 * i
        m[i] = @@WORDS_EXPR@@
    }
    return m
}

/// Feeds data to the hash.
pub fn (h: mut Hasher) update(data: string) {
    let n = data.len()
    h.total = u64.wrapping_add(h.total, u64(n))
    var at: size = 0
    if h.held > 0 {
        while h.held < 64 && at < n {
            h.buf[h.held] = data[at]
            h.held += 1
            at += 1
        }
        if h.held < 64 { return }
        compress(&h.h, words(h.buf))
        h.held = 0
    }
    // Whole blocks are compressed straight from data.
    while n - at >= 64 {
        let p = data[at..at + 64]
        compress(&h.h, [
@@WORDS_P@@
        ])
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
pub fn (h: mut Hasher) update_bytes(data: []u8) {
    h.total = u64.wrapping_add(h.total, u64(data.len()))
    for i in 0..data.len() {
        h.buf[h.held] = data[i]
        h.held += 1
        if h.held == 64 {
            compress(&h.h, words(h.buf))
            h.held = 0
        }
    }
}

/// update, as the io.Writer interface spells it.
pub fn (h: mut Hasher) write(data: string) -> Result[(), io.Error] {
    h.update(data)
    return Ok(())
}

/// The digest of everything fed so far, as @@DSIZE@@ raw bytes. The hasher
/// is unchanged and can take more.
pub fn (h: Hasher) sum() -> string {
    var d = [64]u8{}
    h.sum_into(&d)
    var out = strbuf()
    for i in 0..digest_size { out.push_byte(d[i]) }
    return out.into_string()
}

/// Writes the digest of everything fed so far to the front of out and
/// leaves the rest of out as it was, allocating nothing: what a loop
/// that hashes digests wants. The hasher is unchanged.
pub fn (h: Hasher) sum_into(out: mut [64]u8) {
    // The padding: a 1 bit, zeros, and the length in bits as 64 bits
    // at the end of a block, which is the next block when fewer than
    // eight bytes are left in this one.
    var st = h.h
    var block = h.buf
    block[h.held] = 0x80
    for i in h.held + 1..size(64) { block[i] = 0 }
    if h.held >= 56 {
        compress(&st, words(block))
        for i in 0..size(56) { block[i] = 0 }
    }
    let bits = h.total << 3
@@LENGTH@@
    compress(&st, words(block))
@@OUT@@
}

/// sum in lowercase hex: @@HEXLEN@@ characters.
pub fn (h: Hasher) hex_sum() -> string {
    return hex.encode(h.sum())
}

/// The size in bytes of the blocks this hash works on: 64.
pub fn (h: Hasher) block_size() -> size {
    return block_size
}

/// The size in bytes of the digest `sum` returns: @@DSIZE@@.
pub fn (h: Hasher) digest_size() -> size {
    return digest_size
}
'''

cfg = SHA1 if sys.argv[1] == "sha1" else MD5
n = cfg["n"]
body = TEMPLATE
body = body.replace("@@OVERVIEW@@", cfg["overview"])
body = body.replace("@@NAME@@", cfg["name"]).replace("@@N@@", str(n)).replace("@@DSIZE@@", str(cfg["dsize"]))
body = body.replace("@@IV@@", cfg["iv"]).replace("@@COMPRESS_DOC@@", cfg["compress_doc"])
body = body.replace("@@WORDS_DOC@@", cfg["words_doc"]).replace("@@WORDS_EXPR@@", cfg["words_expr"])
body = body.replace("@@LENGTH@@", cfg["length"]).replace("@@OUT@@", cfg["out"]).replace("@@HEXLEN@@", str(cfg["hexlen"]))
body = body.replace("@@ROUNDS@@", cfg["rounds"]())
body = body.replace("@@LOADW@@", "\n".join(f"    var w{i} = m[{i}]" for i in range(16)))
body = body.replace("@@LOADX@@", "\n".join(f"    var x{i} = st[{i}]" for i in range(n)))
body = body.replace("@@STOREX@@", "\n".join(f"    st[{i}] = u32.wrapping_add(st[{i}], x{i})" for i in range(n)))
body = body.replace("@@WORDS_P@@", "\n".join(f"            {cfg['load']('p', 4 * i)}," for i in range(16)))
open(sys.argv[2], "w").write(body)
