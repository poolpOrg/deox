// BLAKE2 (RFC 7693): the hashes BLAKE2b, with a digest of up to 64
// bytes, and BLAKE2s, of up to 32, each with a keyed mode, a salt and
// a personalisation. A one-shot sum, and streaming hashers that are
// also io.Writers.
//
//   blake2.hex_sum_b("abc")                      // BLAKE2b-512
//   blake2.sum_b256(data)                        // BLAKE2b with 32 bytes of digest
//   blake2.sum_s(data)                           // BLAKE2s-256
//
//   var h = blake2.new_b(48)?                    // any length from 1 to 64
//   h.update(chunk)
//   let digest = h.sum()
//
//   let tag = blake2.keyed_b(key, msg, 32)?      // a MAC
//
//   var p = blake2.params(32)
//   p.person = "my app v1"
//   var h = blake2.new_b_with(p)?
//
// BLAKE2b is the one for 64-bit machines and BLAKE2s the one for small
// ones; they are different functions, not two lengths of one. The
// digest length is part of what is hashed: a 32-byte BLAKE2b digest is
// not the first half of the 64-byte one, and is as strong as a 32-byte
// digest can be.
//
// The keyed mode is a MAC under a secret key of up to 64 bytes (32 for
// BLAKE2s): it replaces HMAC and costs one pass. Compare tags with
// `hmac.equal` or `subtle.equal`, never with `==`. A salt (16 bytes,
// 8 for BLAKE2s) randomises the hash and a personalisation of the
// same size gives each use in an application a function of its own;
// a shorter one is padded with zeros, as Python's hashlib does.
//
// `hash_b512`, `hash_b384`, `hash_b256`, `hash_s256` and `hash_s224`
// describe the usual sizes to the packages that work over any hash:
// `hmac.sum(blake2.hash_b512, key, msg)`, `hkdf`, `pbkdf2`.
//
// It is not a password hash: it is fast on purpose, and a stored
// password goes through `password`, whose Argon2 is built on BLAKE2b.
// The extendable-output variant BLAKE2X is not here; for an output of
// any length use `sha3`'s SHAKE or `blake3`.
//
// This is portable scalar code with the rounds written out and the
// state held in locals; the libraries that use SIMD are faster. Its
// control flow and memory access depend on the lengths of the input
// and of the key and never on their bytes: the function is additions,
// rotations and xors of words, with no table indexed by data and no
// branch on data. The one-shot keyed functions wipe their hasher,
// which holds the key, before they return; a hasher a program keeps
// is its own to erase, with `subtle.wipe(&h)`, and the key string
// itself is never wiped.
import "hex"
import "io"
import "subtle"

/// The size in bytes of the blocks BLAKE2b works on.
pub let block_size_b: size = 128
/// The longest digest of BLAKE2b in bytes, and the size of `sum_b`'s.
pub let digest_size_b: size = 64
/// The longest key of BLAKE2b in bytes.
pub let key_size_b: size = 64
/// The longest salt, and the longest personalisation, of BLAKE2b.
pub let salt_size_b: size = 16
/// The size in bytes of the blocks BLAKE2s works on.
pub let block_size_s: size = 64
/// The longest digest of BLAKE2s in bytes, and the size of `sum_s`'s.
pub let digest_size_s: size = 32
/// The longest key of BLAKE2s in bytes.
pub let key_size_s: size = 32
/// The longest salt, and the longest personalisation, of BLAKE2s.
pub let salt_size_s: size = 8

/// What can be wrong with the parameters of a hash.
pub enum Error {
    /// A digest of `got` bytes, where the function gives 1 to `max`.
    DigestSize(got: size, max: size)
    /// A key of `got` bytes, where the function takes at most `max`.
    KeyLength(got: size, max: size)
    /// A salt of `got` bytes, where the function takes at most `max`.
    SaltLength(got: size, max: size)
    /// A personalisation of `got` bytes, where the function takes at
    /// most `max`.
    PersonLength(got: size, max: size)
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        DigestSize(got, max)   => f"blake2: a digest of {got} bytes, where 1 to {max} can be asked for"
        KeyLength(got, max)    => f"blake2: a key of {got} bytes, where at most {max} are taken"
        SaltLength(got, max)   => f"blake2: a salt of {got} bytes, where at most {max} are taken"
        PersonLength(got, max) => f"blake2: a personalisation of {got} bytes, where at most {max} are taken"
    }
}

/// Everything a BLAKE2 hash can be given besides its input. `params(n)`
/// makes one for a plain hash of n bytes; set the fields that are
/// wanted and pass it to `new_b_with` or `new_s_with`.
pub struct Params {
    /// The length of the digest in bytes: 1 to 64 for BLAKE2b, 1 to 32
    /// for BLAKE2s.
    pub size: size
    /// The key of the keyed mode, a MAC; empty for a plain hash.
    pub key: string
    /// A salt of up to 16 bytes (8 for BLAKE2s), padded with zeros;
    /// empty for none.
    pub salt: string
    /// A personalisation of up to 16 bytes (8 for BLAKE2s), padded with
    /// zeros; empty for none.
    pub person: string
}

/// The parameters of a plain hash with a digest of n bytes: no key, no
/// salt and no personalisation.
pub fn params(n: size) -> Params {
    return Params{ size: n, key: "", salt: "", person: "" }
}

fn check(p: Params, digest: size, key: size, salt: size) -> Result[(), Error] {
    if p.size == 0 || p.size > digest { return Err(Error.DigestSize(got: p.size, max: digest)) }
    if p.key.len() > key { return Err(Error.KeyLength(got: p.key.len(), max: key)) }
    if p.salt.len() > salt { return Err(Error.SaltLength(got: p.salt.len(), max: salt)) }
    if p.person.len() > salt { return Err(Error.PersonLength(got: p.person.len(), max: salt)) }
    return Ok(())
}

// ---------------------------------------------------------------- BLAKE2b

// The state BLAKE2b starts from, SHA-512's.
let iv_b: [8]u64 = [
    // generated: the starting state of BLAKE2b (scripts/hashgen/gen_blake2.py)
    0x6a09e667f3bcc908, 0xbb67ae8584caa73b, 0x3c6ef372fe94f82b, 0xa54ff53a5f1d36f1,
    0x510e527fade682d1, 0x9b05688c2b3e6c1f, 0x1f83d9abfb41bd6b, 0x5be0cd19137e2179,
    // end of generated
]

// compress_b folds one block, as sixteen little-endian words, into the
// state. t0 is the number of bytes hashed up to the end of this block,
// t1 the high half of that count, and last marks the final block. The
// sixteen working words live in locals and the twelve rounds are
// written out, each with its own order of the message words.
fn compress_b(h: inout [8]u64, m: [16]u64, t0: u64, t1: u64, last: bool) {
    // generated: the rounds of BLAKE2b (scripts/hashgen/gen_blake2.py)
    var v0 = h[0]
    var v1 = h[1]
    var v2 = h[2]
    var v3 = h[3]
    var v4 = h[4]
    var v5 = h[5]
    var v6 = h[6]
    var v7 = h[7]
    var v8: u64 = 0x6a09e667f3bcc908
    var v9: u64 = 0xbb67ae8584caa73b
    var v10: u64 = 0x3c6ef372fe94f82b
    var v11: u64 = 0xa54ff53a5f1d36f1
    var v12 = 0x510e527fade682d1 ^ t0
    var v13 = 0x9b05688c2b3e6c1f ^ t1
    var v14: u64 = 0x1f83d9abfb41bd6b
    if last { v14 = ~v14 }
    var v15: u64 = 0x5be0cd19137e2179
    let m0 = m[0]
    let m1 = m[1]
    let m2 = m[2]
    let m3 = m[3]
    let m4 = m[4]
    let m5 = m[5]
    let m6 = m[6]
    let m7 = m[7]
    let m8 = m[8]
    let m9 = m[9]
    let m10 = m[10]
    let m11 = m[11]
    let m12 = m[12]
    let m13 = m[13]
    let m14 = m[14]
    let m15 = m[15]
    // Round 1.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m0)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m1)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m2)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m3)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m4)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m5)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m6)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m7)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m8)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m9)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m10)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m11)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m12)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m13)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m14)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m15)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    // Round 2.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m14)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m10)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m4)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m8)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m9)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m15)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m13)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m6)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m1)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m12)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m0)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m2)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m11)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m7)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m5)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m3)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    // Round 3.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m11)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m8)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m12)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m0)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m5)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m2)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m15)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m13)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m10)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m14)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m3)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m6)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m7)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m1)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m9)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m4)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    // Round 4.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m7)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m9)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m3)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m1)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m13)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m12)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m11)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m14)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m2)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m6)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m5)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m10)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m4)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m0)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m15)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m8)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    // Round 5.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m9)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m0)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m5)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m7)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m2)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m4)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m10)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m15)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m14)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m1)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m11)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m12)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m6)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m8)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m3)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m13)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    // Round 6.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m2)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m12)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m6)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m10)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m0)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m11)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m8)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m3)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m4)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m13)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m7)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m5)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m15)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m14)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m1)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m9)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    // Round 7.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m12)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m5)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m1)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m15)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m14)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m13)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m4)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m10)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m0)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m7)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m6)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m3)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m9)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m2)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m8)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m11)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    // Round 8.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m13)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m11)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m7)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m14)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m12)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m1)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m3)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m9)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m5)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m0)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m15)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m4)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m8)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m6)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m2)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m10)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    // Round 9.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m6)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m15)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m14)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m9)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m11)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m3)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m0)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m8)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m12)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m2)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m13)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m7)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m1)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m4)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m10)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m5)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    // Round 10.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m10)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m2)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m8)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m4)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m7)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m6)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m1)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m5)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m15)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m11)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m9)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m14)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m3)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m12)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m13)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m0)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    // Round 11.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m0)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m1)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m2)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m3)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m4)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m5)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m6)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m7)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m8)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m9)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m10)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m11)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m12)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m13)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m14)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m15)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    // Round 12.
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m14)
    v12 = v12 ^ v0
    v12 = (v12 >> 32) | (v12 << 32)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 24) | (v4 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v4), m10)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 48)
    v8 = u64.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 63) | (v4 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m4)
    v13 = v13 ^ v1
    v13 = (v13 >> 32) | (v13 << 32)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 24) | (v5 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v5), m8)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 48)
    v9 = u64.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 63) | (v5 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m9)
    v14 = v14 ^ v2
    v14 = (v14 >> 32) | (v14 << 32)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 24) | (v6 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v6), m15)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 48)
    v10 = u64.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 63) | (v6 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m13)
    v15 = v15 ^ v3
    v15 = (v15 >> 32) | (v15 << 32)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 24) | (v7 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v7), m6)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 48)
    v11 = u64.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 63) | (v7 << 1)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m1)
    v15 = v15 ^ v0
    v15 = (v15 >> 32) | (v15 << 32)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 24) | (v5 << 40)
    v0 = u64.wrapping_add(u64.wrapping_add(v0, v5), m12)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 48)
    v10 = u64.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 63) | (v5 << 1)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m0)
    v12 = v12 ^ v1
    v12 = (v12 >> 32) | (v12 << 32)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 24) | (v6 << 40)
    v1 = u64.wrapping_add(u64.wrapping_add(v1, v6), m2)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 48)
    v11 = u64.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 63) | (v6 << 1)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m11)
    v13 = v13 ^ v2
    v13 = (v13 >> 32) | (v13 << 32)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 24) | (v7 << 40)
    v2 = u64.wrapping_add(u64.wrapping_add(v2, v7), m7)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 48)
    v8 = u64.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 63) | (v7 << 1)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m5)
    v14 = v14 ^ v3
    v14 = (v14 >> 32) | (v14 << 32)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 24) | (v4 << 40)
    v3 = u64.wrapping_add(u64.wrapping_add(v3, v4), m3)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 48)
    v9 = u64.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 63) | (v4 << 1)
    h[0] = h[0] ^ v0 ^ v8
    h[1] = h[1] ^ v1 ^ v9
    h[2] = h[2] ^ v2 ^ v10
    h[3] = h[3] ^ v3 ^ v11
    h[4] = h[4] ^ v4 ^ v12
    h[5] = h[5] ^ v5 ^ v13
    h[6] = h[6] ^ v6 ^ v14
    h[7] = h[7] ^ v7 ^ v15
    // end of generated
}

// The sixteen little-endian words of a buffered block.
fn words_b(b: [128]u8) -> [16]u64 {
    var m = [16]u64{}
    for i in 0..size(16) {
        let j = 8 * i
        m[i] = u64(b[j]) | (u64(b[j + 1]) << 8) | (u64(b[j + 2]) << 16) | (u64(b[j + 3]) << 24) | (u64(b[j + 4]) << 32) |
            (u64(b[j + 5]) << 40) |
            (u64(b[j + 6]) << 48) |
            (u64(b[j + 7]) << 56)
    }
    return m
}

/// A BLAKE2b hash in progress. It holds no pointers: a copy is an
/// independent hash from the same point. One made with a key holds
/// the key.
pub struct Blake2b {
    h: [8]u64
    // The bytes not yet compressed. The last block of the input stays
    // here, full or not, because it is compressed with a flag once it
    // is known to be the last.
    buf: [128]u8
    held: size
    // The number of bytes compressed so far.
    total: u64
    // The length of the digest.
    out: size
}

// A hasher from parameters that have been checked.
fn start_b(n: size, key: string, salt: string, person: string) -> Blake2b {
    // The parameter block, xored into the starting state: the digest
    // and key lengths, a fanout and a depth of 1 for a hash that is
    // not a tree, the salt and the personalisation.
    var p = [64]u8{}
    p[0] = u8.truncate(n)
    p[1] = u8.truncate(key.len())
    p[2] = 1
    p[3] = 1
    for i in 0..salt.len() { p[32 + i] = salt[i] }
    for i in 0..person.len() { p[48 + i] = person[i] }
    var h = iv_b
    for i in 0..size(8) {
        var w: u64 = 0
        for k in 0..size(8) { w = w | (u64(p[8 * i + k]) << u64(8 * k)) }
        h[i] = h[i] ^ w
    }
    var b = Blake2b{ h: h, buf: [128]u8{}, held: 0, total: 0, out: n }
    // A key is hashed first, as a block of its own padded with zeros.
    if key.len() > 0 {
        for i in 0..key.len() { b.buf[i] = key[i] }
        b.held = 128
    }
    return b
}

/// A fresh BLAKE2b hasher with a digest of n bytes, 1 to 64.
pub fn new_b(n: size) -> Result[Blake2b, Error] {
    return new_b_with(params(n))
}

/// A fresh BLAKE2b hasher in the keyed mode, a MAC with a tag of n
/// bytes under a key of 1 to 64 bytes. An empty key gives the plain
/// hash.
pub fn new_b_keyed(key: string, n: size) -> Result[Blake2b, Error] {
    return new_b_with(Params{ size: n, key: key.copy(), salt: "", person: "" })
}

/// A fresh BLAKE2b hasher from all of its parameters; one out of
/// range is an error.
pub fn new_b_with(p: Params) -> Result[Blake2b, Error] {
    check(p, digest_size_b, key_size_b, salt_size_b)?
    return Ok(start_b(p.size, p.key, p.salt, p.person))
}

/// BLAKE2b-512 as a value, for the functions that take any hash:
/// `hmac.sum(blake2.hash_b512, key, msg)`. It is a fresh hasher, which
/// they copy and never change.
pub let hash_b512: Blake2b = start_b(64, "", "", "")

/// BLAKE2b with a digest of 48 bytes as a value, for the functions
/// that take any hash.
pub let hash_b384: Blake2b = start_b(48, "", "", "")

/// BLAKE2b with a digest of 32 bytes as a value, for the functions
/// that take any hash.
pub let hash_b256: Blake2b = start_b(32, "", "", "")

/// The BLAKE2b-512 digest of data, as 64 raw bytes.
pub fn sum_b(data: string) -> string {
    var h = start_b(64, "", "", "")
    h.update(data)
    return h.sum()
}

/// The BLAKE2b-512 digest of data in lowercase hex.
pub fn hex_sum_b(data: string) -> string {
    return hex.encode(sum_b(data))
}

/// The BLAKE2b digest of data with a length of 32 bytes: BLAKE2b-256,
/// which is not the first half of `sum_b`.
pub fn sum_b256(data: string) -> string {
    var h = start_b(32, "", "", "")
    h.update(data)
    return h.sum()
}

/// sum_b256 in lowercase hex.
pub fn hex_sum_b256(data: string) -> string {
    return hex.encode(sum_b256(data))
}

/// The BLAKE2b digest of data with a length of n bytes, 1 to 64.
pub fn sum_b_len(data: string, n: size) -> Result[string, Error] {
    var h = new_b(n)?
    h.update(data)
    return Ok(h.sum())
}

/// The keyed BLAKE2b hash of data under key, as n raw bytes: a MAC.
/// The key is 1 to 64 bytes, n is 1 to 64. Compare tags with
/// `subtle.equal`. The hasher, which holds the key, is wiped before
/// the function returns.
pub fn keyed_b(key: string, data: string, n: size) -> Result[string, Error] {
    var h = new_b_keyed(key, n)?
    h.update(data)
    let tag = h.sum()
    subtle.wipe(&h)
    return Ok(tag)
}

/// Feeds data to the hash.
pub fn (h: inout Blake2b) update(data: string) {
    let n = data.len()
    if n == 0 { return }
    var at: size = 0
    // The buffer is compressed only when a byte follows it.
    if h.held > 0 {
        while h.held < 128 && at < n {
            h.buf[h.held] = data[at]
            h.held += 1
            at += 1
        }
        if at == n { return }
        h.total = u64.wrapping_add(h.total, 128)
        compress_b(&h.h, words_b(h.buf), h.total, 0, false)
        h.held = 0
    }
    // Whole blocks that are not the last are compressed straight from
    // data.
    while n - at > 128 {
        let p = data[at..at + 128]
        h.total = u64.wrapping_add(h.total, 128)
        compress_b(&h.h, [
            // generated: sixteen words of BLAKE2b (scripts/hashgen/gen_blake2.py)
            u64(p[0]) | (u64(p[1]) << 8) | (u64(p[2]) << 16) | (u64(p[3]) << 24) | (u64(p[4]) << 32) | (u64(p[5]) << 40) | (u64(p[6]) << 48) | (u64(p[7]) << 56),
            u64(p[8]) | (u64(p[9]) << 8) | (u64(p[10]) << 16) | (u64(p[11]) << 24) | (u64(p[12]) << 32) | (u64(p[13]) << 40) | (u64(p[14]) << 48) | (u64(p[15]) << 56),
            u64(p[16]) | (u64(p[17]) << 8) | (u64(p[18]) << 16) | (u64(p[19]) << 24) | (u64(p[20]) << 32) | (u64(p[21]) << 40) | (u64(p[22]) << 48) | (u64(p[23]) << 56),
            u64(p[24]) | (u64(p[25]) << 8) | (u64(p[26]) << 16) | (u64(p[27]) << 24) | (u64(p[28]) << 32) | (u64(p[29]) << 40) | (u64(p[30]) << 48) | (u64(p[31]) << 56),
            u64(p[32]) | (u64(p[33]) << 8) | (u64(p[34]) << 16) | (u64(p[35]) << 24) | (u64(p[36]) << 32) | (u64(p[37]) << 40) | (u64(p[38]) << 48) | (u64(p[39]) << 56),
            u64(p[40]) | (u64(p[41]) << 8) | (u64(p[42]) << 16) | (u64(p[43]) << 24) | (u64(p[44]) << 32) | (u64(p[45]) << 40) | (u64(p[46]) << 48) | (u64(p[47]) << 56),
            u64(p[48]) | (u64(p[49]) << 8) | (u64(p[50]) << 16) | (u64(p[51]) << 24) | (u64(p[52]) << 32) | (u64(p[53]) << 40) | (u64(p[54]) << 48) | (u64(p[55]) << 56),
            u64(p[56]) | (u64(p[57]) << 8) | (u64(p[58]) << 16) | (u64(p[59]) << 24) | (u64(p[60]) << 32) | (u64(p[61]) << 40) | (u64(p[62]) << 48) | (u64(p[63]) << 56),
            u64(p[64]) | (u64(p[65]) << 8) | (u64(p[66]) << 16) | (u64(p[67]) << 24) | (u64(p[68]) << 32) | (u64(p[69]) << 40) | (u64(p[70]) << 48) | (u64(p[71]) << 56),
            u64(p[72]) | (u64(p[73]) << 8) | (u64(p[74]) << 16) | (u64(p[75]) << 24) | (u64(p[76]) << 32) | (u64(p[77]) << 40) | (u64(p[78]) << 48) | (u64(p[79]) << 56),
            u64(p[80]) | (u64(p[81]) << 8) | (u64(p[82]) << 16) | (u64(p[83]) << 24) | (u64(p[84]) << 32) | (u64(p[85]) << 40) | (u64(p[86]) << 48) | (u64(p[87]) << 56),
            u64(p[88]) | (u64(p[89]) << 8) | (u64(p[90]) << 16) | (u64(p[91]) << 24) | (u64(p[92]) << 32) | (u64(p[93]) << 40) | (u64(p[94]) << 48) | (u64(p[95]) << 56),
            u64(p[96]) | (u64(p[97]) << 8) | (u64(p[98]) << 16) | (u64(p[99]) << 24) | (u64(p[100]) << 32) | (u64(p[101]) << 40) | (u64(p[102]) << 48) | (u64(p[103]) << 56),
            u64(p[104]) | (u64(p[105]) << 8) | (u64(p[106]) << 16) | (u64(p[107]) << 24) | (u64(p[108]) << 32) | (u64(p[109]) << 40) | (u64(p[110]) << 48) | (u64(p[111]) << 56),
            u64(p[112]) | (u64(p[113]) << 8) | (u64(p[114]) << 16) | (u64(p[115]) << 24) | (u64(p[116]) << 32) | (u64(p[117]) << 40) | (u64(p[118]) << 48) | (u64(p[119]) << 56),
            u64(p[120]) | (u64(p[121]) << 8) | (u64(p[122]) << 16) | (u64(p[123]) << 24) | (u64(p[124]) << 32) | (u64(p[125]) << 40) | (u64(p[126]) << 48) | (u64(p[127]) << 56),
            // end of generated
        ], h.total, 0, false)
        at += 128
    }
    while at < n {
        h.buf[h.held] = data[at]
        h.held += 1
        at += 1
    }
}

/// Feeds the bytes of an array or of a slice to the hash, as update
/// feeds those of a string.
pub fn (h: inout Blake2b) update_bytes(data: []u8) {
    for i in 0..data.len() {
        if h.held == 128 {
            h.total = u64.wrapping_add(h.total, 128)
            compress_b(&h.h, words_b(h.buf), h.total, 0, false)
            h.held = 0
        }
        h.buf[h.held] = data[i]
        h.held += 1
    }
}

/// update, as the io.Writer interface spells it.
pub fn (h: inout Blake2b) write(data: string) -> Result[(), io.Error] {
    h.update(data)
    return Ok(())
}

/// The digest of everything fed so far, as raw bytes of the length the
/// hasher was made with. The hasher is unchanged and can take more.
pub fn (h: Blake2b) sum() -> string {
    var d = [64]u8{}
    h.sum_into(&d)
    var out = strbuf()
    for i in 0..h.out { out.push_byte(d[i]) }
    return out.into_string()
}

/// Writes the digest of everything fed so far to the front of out and
/// leaves the rest of out as it was, allocating nothing. The hasher is
/// unchanged.
pub fn (h: Blake2b) sum_into(out: inout [64]u8) {
    // The last block is padded with zeros and counted at its true
    // length.
    var st = h.h
    var block = h.buf
    for i in h.held..size(128) { block[i] = 0 }
    compress_b(&st, words_b(block), u64.wrapping_add(h.total, u64(h.held)), 0, true)
    for i in 0..h.out { out[i] = u8.truncate(st[i / 8] >> u64(8 * (i % 8))) }
    subtle.wipe(&block)
    subtle.wipe(&st)
}

/// sum in lowercase hex.
pub fn (h: Blake2b) hex_sum() -> string {
    return hex.encode(h.sum())
}

/// The size in bytes of the blocks this hash works on: 128.
pub fn (h: Blake2b) block_size() -> size {
    return block_size_b
}

/// The size in bytes of the digest `sum` returns.
pub fn (h: Blake2b) digest_size() -> size {
    return h.out
}

// ---------------------------------------------------------------- BLAKE2s

// The state BLAKE2s starts from, SHA-256's.
let iv_s: [8]u32 = [
    // generated: the starting state of BLAKE2s (scripts/hashgen/gen_blake2.py)
    0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a,
    0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19,
    // end of generated
]

// compress_s is compress_b over 32-bit words, with ten rounds and its
// own rotations; t0 and t1 are the two halves of the 64-bit count of
// bytes.
fn compress_s(h: inout [8]u32, m: [16]u32, t0: u32, t1: u32, last: bool) {
    // generated: the rounds of BLAKE2s (scripts/hashgen/gen_blake2.py)
    var v0 = h[0]
    var v1 = h[1]
    var v2 = h[2]
    var v3 = h[3]
    var v4 = h[4]
    var v5 = h[5]
    var v6 = h[6]
    var v7 = h[7]
    var v8: u32 = 0x6a09e667
    var v9: u32 = 0xbb67ae85
    var v10: u32 = 0x3c6ef372
    var v11: u32 = 0xa54ff53a
    var v12 = 0x510e527f ^ t0
    var v13 = 0x9b05688c ^ t1
    var v14: u32 = 0x1f83d9ab
    if last { v14 = ~v14 }
    var v15: u32 = 0x5be0cd19
    let m0 = m[0]
    let m1 = m[1]
    let m2 = m[2]
    let m3 = m[3]
    let m4 = m[4]
    let m5 = m[5]
    let m6 = m[6]
    let m7 = m[7]
    let m8 = m[8]
    let m9 = m[9]
    let m10 = m[10]
    let m11 = m[11]
    let m12 = m[12]
    let m13 = m[13]
    let m14 = m[14]
    let m15 = m[15]
    // Round 1.
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m0)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 16)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 12) | (v4 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m1)
    v12 = v12 ^ v0
    v12 = (v12 >> 8) | (v12 << 24)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 7) | (v4 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m2)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 16)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 12) | (v5 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m3)
    v13 = v13 ^ v1
    v13 = (v13 >> 8) | (v13 << 24)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 7) | (v5 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m4)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 16)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 12) | (v6 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m5)
    v14 = v14 ^ v2
    v14 = (v14 >> 8) | (v14 << 24)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 7) | (v6 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m6)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 16)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 12) | (v7 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m7)
    v15 = v15 ^ v3
    v15 = (v15 >> 8) | (v15 << 24)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 7) | (v7 << 25)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m8)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 16)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 12) | (v5 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m9)
    v15 = v15 ^ v0
    v15 = (v15 >> 8) | (v15 << 24)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 7) | (v5 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m10)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 16)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 12) | (v6 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m11)
    v12 = v12 ^ v1
    v12 = (v12 >> 8) | (v12 << 24)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 7) | (v6 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m12)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 16)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 12) | (v7 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m13)
    v13 = v13 ^ v2
    v13 = (v13 >> 8) | (v13 << 24)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 7) | (v7 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m14)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 16)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 12) | (v4 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m15)
    v14 = v14 ^ v3
    v14 = (v14 >> 8) | (v14 << 24)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 7) | (v4 << 25)
    // Round 2.
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m14)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 16)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 12) | (v4 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m10)
    v12 = v12 ^ v0
    v12 = (v12 >> 8) | (v12 << 24)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 7) | (v4 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m4)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 16)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 12) | (v5 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m8)
    v13 = v13 ^ v1
    v13 = (v13 >> 8) | (v13 << 24)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 7) | (v5 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m9)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 16)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 12) | (v6 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m15)
    v14 = v14 ^ v2
    v14 = (v14 >> 8) | (v14 << 24)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 7) | (v6 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m13)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 16)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 12) | (v7 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m6)
    v15 = v15 ^ v3
    v15 = (v15 >> 8) | (v15 << 24)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 7) | (v7 << 25)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m1)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 16)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 12) | (v5 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m12)
    v15 = v15 ^ v0
    v15 = (v15 >> 8) | (v15 << 24)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 7) | (v5 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m0)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 16)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 12) | (v6 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m2)
    v12 = v12 ^ v1
    v12 = (v12 >> 8) | (v12 << 24)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 7) | (v6 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m11)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 16)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 12) | (v7 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m7)
    v13 = v13 ^ v2
    v13 = (v13 >> 8) | (v13 << 24)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 7) | (v7 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m5)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 16)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 12) | (v4 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m3)
    v14 = v14 ^ v3
    v14 = (v14 >> 8) | (v14 << 24)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 7) | (v4 << 25)
    // Round 3.
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m11)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 16)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 12) | (v4 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m8)
    v12 = v12 ^ v0
    v12 = (v12 >> 8) | (v12 << 24)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 7) | (v4 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m12)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 16)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 12) | (v5 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m0)
    v13 = v13 ^ v1
    v13 = (v13 >> 8) | (v13 << 24)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 7) | (v5 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m5)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 16)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 12) | (v6 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m2)
    v14 = v14 ^ v2
    v14 = (v14 >> 8) | (v14 << 24)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 7) | (v6 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m15)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 16)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 12) | (v7 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m13)
    v15 = v15 ^ v3
    v15 = (v15 >> 8) | (v15 << 24)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 7) | (v7 << 25)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m10)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 16)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 12) | (v5 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m14)
    v15 = v15 ^ v0
    v15 = (v15 >> 8) | (v15 << 24)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 7) | (v5 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m3)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 16)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 12) | (v6 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m6)
    v12 = v12 ^ v1
    v12 = (v12 >> 8) | (v12 << 24)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 7) | (v6 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m7)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 16)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 12) | (v7 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m1)
    v13 = v13 ^ v2
    v13 = (v13 >> 8) | (v13 << 24)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 7) | (v7 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m9)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 16)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 12) | (v4 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m4)
    v14 = v14 ^ v3
    v14 = (v14 >> 8) | (v14 << 24)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 7) | (v4 << 25)
    // Round 4.
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m7)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 16)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 12) | (v4 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m9)
    v12 = v12 ^ v0
    v12 = (v12 >> 8) | (v12 << 24)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 7) | (v4 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m3)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 16)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 12) | (v5 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m1)
    v13 = v13 ^ v1
    v13 = (v13 >> 8) | (v13 << 24)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 7) | (v5 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m13)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 16)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 12) | (v6 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m12)
    v14 = v14 ^ v2
    v14 = (v14 >> 8) | (v14 << 24)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 7) | (v6 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m11)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 16)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 12) | (v7 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m14)
    v15 = v15 ^ v3
    v15 = (v15 >> 8) | (v15 << 24)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 7) | (v7 << 25)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m2)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 16)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 12) | (v5 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m6)
    v15 = v15 ^ v0
    v15 = (v15 >> 8) | (v15 << 24)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 7) | (v5 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m5)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 16)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 12) | (v6 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m10)
    v12 = v12 ^ v1
    v12 = (v12 >> 8) | (v12 << 24)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 7) | (v6 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m4)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 16)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 12) | (v7 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m0)
    v13 = v13 ^ v2
    v13 = (v13 >> 8) | (v13 << 24)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 7) | (v7 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m15)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 16)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 12) | (v4 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m8)
    v14 = v14 ^ v3
    v14 = (v14 >> 8) | (v14 << 24)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 7) | (v4 << 25)
    // Round 5.
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m9)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 16)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 12) | (v4 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m0)
    v12 = v12 ^ v0
    v12 = (v12 >> 8) | (v12 << 24)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 7) | (v4 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m5)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 16)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 12) | (v5 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m7)
    v13 = v13 ^ v1
    v13 = (v13 >> 8) | (v13 << 24)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 7) | (v5 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m2)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 16)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 12) | (v6 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m4)
    v14 = v14 ^ v2
    v14 = (v14 >> 8) | (v14 << 24)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 7) | (v6 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m10)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 16)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 12) | (v7 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m15)
    v15 = v15 ^ v3
    v15 = (v15 >> 8) | (v15 << 24)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 7) | (v7 << 25)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m14)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 16)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 12) | (v5 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m1)
    v15 = v15 ^ v0
    v15 = (v15 >> 8) | (v15 << 24)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 7) | (v5 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m11)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 16)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 12) | (v6 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m12)
    v12 = v12 ^ v1
    v12 = (v12 >> 8) | (v12 << 24)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 7) | (v6 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m6)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 16)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 12) | (v7 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m8)
    v13 = v13 ^ v2
    v13 = (v13 >> 8) | (v13 << 24)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 7) | (v7 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m3)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 16)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 12) | (v4 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m13)
    v14 = v14 ^ v3
    v14 = (v14 >> 8) | (v14 << 24)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 7) | (v4 << 25)
    // Round 6.
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m2)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 16)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 12) | (v4 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m12)
    v12 = v12 ^ v0
    v12 = (v12 >> 8) | (v12 << 24)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 7) | (v4 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m6)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 16)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 12) | (v5 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m10)
    v13 = v13 ^ v1
    v13 = (v13 >> 8) | (v13 << 24)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 7) | (v5 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m0)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 16)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 12) | (v6 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m11)
    v14 = v14 ^ v2
    v14 = (v14 >> 8) | (v14 << 24)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 7) | (v6 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m8)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 16)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 12) | (v7 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m3)
    v15 = v15 ^ v3
    v15 = (v15 >> 8) | (v15 << 24)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 7) | (v7 << 25)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m4)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 16)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 12) | (v5 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m13)
    v15 = v15 ^ v0
    v15 = (v15 >> 8) | (v15 << 24)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 7) | (v5 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m7)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 16)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 12) | (v6 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m5)
    v12 = v12 ^ v1
    v12 = (v12 >> 8) | (v12 << 24)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 7) | (v6 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m15)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 16)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 12) | (v7 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m14)
    v13 = v13 ^ v2
    v13 = (v13 >> 8) | (v13 << 24)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 7) | (v7 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m1)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 16)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 12) | (v4 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m9)
    v14 = v14 ^ v3
    v14 = (v14 >> 8) | (v14 << 24)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 7) | (v4 << 25)
    // Round 7.
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m12)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 16)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 12) | (v4 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m5)
    v12 = v12 ^ v0
    v12 = (v12 >> 8) | (v12 << 24)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 7) | (v4 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m1)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 16)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 12) | (v5 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m15)
    v13 = v13 ^ v1
    v13 = (v13 >> 8) | (v13 << 24)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 7) | (v5 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m14)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 16)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 12) | (v6 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m13)
    v14 = v14 ^ v2
    v14 = (v14 >> 8) | (v14 << 24)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 7) | (v6 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m4)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 16)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 12) | (v7 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m10)
    v15 = v15 ^ v3
    v15 = (v15 >> 8) | (v15 << 24)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 7) | (v7 << 25)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m0)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 16)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 12) | (v5 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m7)
    v15 = v15 ^ v0
    v15 = (v15 >> 8) | (v15 << 24)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 7) | (v5 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m6)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 16)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 12) | (v6 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m3)
    v12 = v12 ^ v1
    v12 = (v12 >> 8) | (v12 << 24)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 7) | (v6 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m9)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 16)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 12) | (v7 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m2)
    v13 = v13 ^ v2
    v13 = (v13 >> 8) | (v13 << 24)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 7) | (v7 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m8)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 16)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 12) | (v4 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m11)
    v14 = v14 ^ v3
    v14 = (v14 >> 8) | (v14 << 24)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 7) | (v4 << 25)
    // Round 8.
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m13)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 16)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 12) | (v4 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m11)
    v12 = v12 ^ v0
    v12 = (v12 >> 8) | (v12 << 24)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 7) | (v4 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m7)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 16)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 12) | (v5 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m14)
    v13 = v13 ^ v1
    v13 = (v13 >> 8) | (v13 << 24)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 7) | (v5 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m12)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 16)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 12) | (v6 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m1)
    v14 = v14 ^ v2
    v14 = (v14 >> 8) | (v14 << 24)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 7) | (v6 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m3)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 16)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 12) | (v7 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m9)
    v15 = v15 ^ v3
    v15 = (v15 >> 8) | (v15 << 24)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 7) | (v7 << 25)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m5)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 16)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 12) | (v5 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m0)
    v15 = v15 ^ v0
    v15 = (v15 >> 8) | (v15 << 24)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 7) | (v5 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m15)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 16)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 12) | (v6 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m4)
    v12 = v12 ^ v1
    v12 = (v12 >> 8) | (v12 << 24)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 7) | (v6 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m8)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 16)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 12) | (v7 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m6)
    v13 = v13 ^ v2
    v13 = (v13 >> 8) | (v13 << 24)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 7) | (v7 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m2)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 16)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 12) | (v4 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m10)
    v14 = v14 ^ v3
    v14 = (v14 >> 8) | (v14 << 24)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 7) | (v4 << 25)
    // Round 9.
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m6)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 16)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 12) | (v4 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m15)
    v12 = v12 ^ v0
    v12 = (v12 >> 8) | (v12 << 24)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 7) | (v4 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m14)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 16)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 12) | (v5 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m9)
    v13 = v13 ^ v1
    v13 = (v13 >> 8) | (v13 << 24)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 7) | (v5 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m11)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 16)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 12) | (v6 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m3)
    v14 = v14 ^ v2
    v14 = (v14 >> 8) | (v14 << 24)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 7) | (v6 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m0)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 16)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 12) | (v7 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m8)
    v15 = v15 ^ v3
    v15 = (v15 >> 8) | (v15 << 24)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 7) | (v7 << 25)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m12)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 16)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 12) | (v5 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m2)
    v15 = v15 ^ v0
    v15 = (v15 >> 8) | (v15 << 24)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 7) | (v5 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m13)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 16)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 12) | (v6 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m7)
    v12 = v12 ^ v1
    v12 = (v12 >> 8) | (v12 << 24)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 7) | (v6 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m1)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 16)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 12) | (v7 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m4)
    v13 = v13 ^ v2
    v13 = (v13 >> 8) | (v13 << 24)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 7) | (v7 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m10)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 16)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 12) | (v4 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m5)
    v14 = v14 ^ v3
    v14 = (v14 >> 8) | (v14 << 24)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 7) | (v4 << 25)
    // Round 10.
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m10)
    v12 = v12 ^ v0
    v12 = (v12 >> 16) | (v12 << 16)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 12) | (v4 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v4), m2)
    v12 = v12 ^ v0
    v12 = (v12 >> 8) | (v12 << 24)
    v8 = u32.wrapping_add(v8, v12)
    v4 = v4 ^ v8
    v4 = (v4 >> 7) | (v4 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m8)
    v13 = v13 ^ v1
    v13 = (v13 >> 16) | (v13 << 16)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 12) | (v5 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v5), m4)
    v13 = v13 ^ v1
    v13 = (v13 >> 8) | (v13 << 24)
    v9 = u32.wrapping_add(v9, v13)
    v5 = v5 ^ v9
    v5 = (v5 >> 7) | (v5 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m7)
    v14 = v14 ^ v2
    v14 = (v14 >> 16) | (v14 << 16)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 12) | (v6 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v6), m6)
    v14 = v14 ^ v2
    v14 = (v14 >> 8) | (v14 << 24)
    v10 = u32.wrapping_add(v10, v14)
    v6 = v6 ^ v10
    v6 = (v6 >> 7) | (v6 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m1)
    v15 = v15 ^ v3
    v15 = (v15 >> 16) | (v15 << 16)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 12) | (v7 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v7), m5)
    v15 = v15 ^ v3
    v15 = (v15 >> 8) | (v15 << 24)
    v11 = u32.wrapping_add(v11, v15)
    v7 = v7 ^ v11
    v7 = (v7 >> 7) | (v7 << 25)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m15)
    v15 = v15 ^ v0
    v15 = (v15 >> 16) | (v15 << 16)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 12) | (v5 << 20)
    v0 = u32.wrapping_add(u32.wrapping_add(v0, v5), m11)
    v15 = v15 ^ v0
    v15 = (v15 >> 8) | (v15 << 24)
    v10 = u32.wrapping_add(v10, v15)
    v5 = v5 ^ v10
    v5 = (v5 >> 7) | (v5 << 25)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m9)
    v12 = v12 ^ v1
    v12 = (v12 >> 16) | (v12 << 16)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 12) | (v6 << 20)
    v1 = u32.wrapping_add(u32.wrapping_add(v1, v6), m14)
    v12 = v12 ^ v1
    v12 = (v12 >> 8) | (v12 << 24)
    v11 = u32.wrapping_add(v11, v12)
    v6 = v6 ^ v11
    v6 = (v6 >> 7) | (v6 << 25)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m3)
    v13 = v13 ^ v2
    v13 = (v13 >> 16) | (v13 << 16)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 12) | (v7 << 20)
    v2 = u32.wrapping_add(u32.wrapping_add(v2, v7), m12)
    v13 = v13 ^ v2
    v13 = (v13 >> 8) | (v13 << 24)
    v8 = u32.wrapping_add(v8, v13)
    v7 = v7 ^ v8
    v7 = (v7 >> 7) | (v7 << 25)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m13)
    v14 = v14 ^ v3
    v14 = (v14 >> 16) | (v14 << 16)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 12) | (v4 << 20)
    v3 = u32.wrapping_add(u32.wrapping_add(v3, v4), m0)
    v14 = v14 ^ v3
    v14 = (v14 >> 8) | (v14 << 24)
    v9 = u32.wrapping_add(v9, v14)
    v4 = v4 ^ v9
    v4 = (v4 >> 7) | (v4 << 25)
    h[0] = h[0] ^ v0 ^ v8
    h[1] = h[1] ^ v1 ^ v9
    h[2] = h[2] ^ v2 ^ v10
    h[3] = h[3] ^ v3 ^ v11
    h[4] = h[4] ^ v4 ^ v12
    h[5] = h[5] ^ v5 ^ v13
    h[6] = h[6] ^ v6 ^ v14
    h[7] = h[7] ^ v7 ^ v15
    // end of generated
}

// The sixteen little-endian words of a buffered block.
fn words_s(b: [64]u8) -> [16]u32 {
    var m = [16]u32{}
    for i in 0..size(16) {
        let j = 4 * i
        m[i] = u32(b[j]) | (u32(b[j + 1]) << 8) | (u32(b[j + 2]) << 16) | (u32(b[j + 3]) << 24)
    }
    return m
}

/// A BLAKE2s hash in progress. It holds no pointers: a copy is an
/// independent hash from the same point. One made with a key holds
/// the key.
pub struct Blake2s {
    h: [8]u32
    // The bytes not yet compressed; the last block stays here.
    buf: [64]u8
    held: size
    // The number of bytes compressed so far.
    total: u64
    // The length of the digest.
    out: size
}

// A hasher from parameters that have been checked.
fn start_s(n: size, key: string, salt: string, person: string) -> Blake2s {
    var p = [32]u8{}
    p[0] = u8.truncate(n)
    p[1] = u8.truncate(key.len())
    p[2] = 1
    p[3] = 1
    for i in 0..salt.len() { p[16 + i] = salt[i] }
    for i in 0..person.len() { p[24 + i] = person[i] }
    var h = iv_s
    for i in 0..size(8) {
        var w: u32 = 0
        for k in 0..size(4) { w = w | (u32(p[4 * i + k]) << u32(8 * k)) }
        h[i] = h[i] ^ w
    }
    var s = Blake2s{ h: h, buf: [64]u8{}, held: 0, total: 0, out: n }
    if key.len() > 0 {
        for i in 0..key.len() { s.buf[i] = key[i] }
        s.held = 64
    }
    return s
}

/// A fresh BLAKE2s hasher with a digest of n bytes, 1 to 32.
pub fn new_s(n: size) -> Result[Blake2s, Error] {
    return new_s_with(params(n))
}

/// A fresh BLAKE2s hasher in the keyed mode, a MAC with a tag of n
/// bytes under a key of 1 to 32 bytes. An empty key gives the plain
/// hash.
pub fn new_s_keyed(key: string, n: size) -> Result[Blake2s, Error] {
    return new_s_with(Params{ size: n, key: key.copy(), salt: "", person: "" })
}

/// A fresh BLAKE2s hasher from all of its parameters; one out of
/// range is an error.
pub fn new_s_with(p: Params) -> Result[Blake2s, Error] {
    check(p, digest_size_s, key_size_s, salt_size_s)?
    return Ok(start_s(p.size, p.key, p.salt, p.person))
}

/// BLAKE2s-256 as a value, for the functions that take any hash.
pub let hash_s256: Blake2s = start_s(32, "", "", "")

/// BLAKE2s with a digest of 28 bytes as a value, for the functions
/// that take any hash.
pub let hash_s224: Blake2s = start_s(28, "", "", "")

/// The BLAKE2s-256 digest of data, as 32 raw bytes.
pub fn sum_s(data: string) -> string {
    var h = start_s(32, "", "", "")
    h.update(data)
    return h.sum()
}

/// The BLAKE2s-256 digest of data in lowercase hex.
pub fn hex_sum_s(data: string) -> string {
    return hex.encode(sum_s(data))
}

/// The BLAKE2s digest of data with a length of n bytes, 1 to 32.
pub fn sum_s_len(data: string, n: size) -> Result[string, Error] {
    var h = new_s(n)?
    h.update(data)
    return Ok(h.sum())
}

/// The keyed BLAKE2s hash of data under key, as n raw bytes: a MAC.
/// The key is 1 to 32 bytes, n is 1 to 32. The hasher, which holds the
/// key, is wiped before the function returns.
pub fn keyed_s(key: string, data: string, n: size) -> Result[string, Error] {
    var h = new_s_keyed(key, n)?
    h.update(data)
    let tag = h.sum()
    subtle.wipe(&h)
    return Ok(tag)
}

/// Feeds data to the hash.
pub fn (h: inout Blake2s) update(data: string) {
    let n = data.len()
    if n == 0 { return }
    var at: size = 0
    if h.held > 0 {
        while h.held < 64 && at < n {
            h.buf[h.held] = data[at]
            h.held += 1
            at += 1
        }
        if at == n { return }
        h.total = u64.wrapping_add(h.total, 64)
        compress_s(&h.h, words_s(h.buf), u32.truncate(h.total), u32.truncate(h.total >> 32), false)
        h.held = 0
    }
    while n - at > 64 {
        let p = data[at..at + 64]
        h.total = u64.wrapping_add(h.total, 64)
        compress_s(&h.h, [
            // generated: sixteen words of BLAKE2s (scripts/hashgen/gen_blake2.py)
            u32(p[0]) | (u32(p[1]) << 8) | (u32(p[2]) << 16) | (u32(p[3]) << 24),
            u32(p[4]) | (u32(p[5]) << 8) | (u32(p[6]) << 16) | (u32(p[7]) << 24),
            u32(p[8]) | (u32(p[9]) << 8) | (u32(p[10]) << 16) | (u32(p[11]) << 24),
            u32(p[12]) | (u32(p[13]) << 8) | (u32(p[14]) << 16) | (u32(p[15]) << 24),
            u32(p[16]) | (u32(p[17]) << 8) | (u32(p[18]) << 16) | (u32(p[19]) << 24),
            u32(p[20]) | (u32(p[21]) << 8) | (u32(p[22]) << 16) | (u32(p[23]) << 24),
            u32(p[24]) | (u32(p[25]) << 8) | (u32(p[26]) << 16) | (u32(p[27]) << 24),
            u32(p[28]) | (u32(p[29]) << 8) | (u32(p[30]) << 16) | (u32(p[31]) << 24),
            u32(p[32]) | (u32(p[33]) << 8) | (u32(p[34]) << 16) | (u32(p[35]) << 24),
            u32(p[36]) | (u32(p[37]) << 8) | (u32(p[38]) << 16) | (u32(p[39]) << 24),
            u32(p[40]) | (u32(p[41]) << 8) | (u32(p[42]) << 16) | (u32(p[43]) << 24),
            u32(p[44]) | (u32(p[45]) << 8) | (u32(p[46]) << 16) | (u32(p[47]) << 24),
            u32(p[48]) | (u32(p[49]) << 8) | (u32(p[50]) << 16) | (u32(p[51]) << 24),
            u32(p[52]) | (u32(p[53]) << 8) | (u32(p[54]) << 16) | (u32(p[55]) << 24),
            u32(p[56]) | (u32(p[57]) << 8) | (u32(p[58]) << 16) | (u32(p[59]) << 24),
            u32(p[60]) | (u32(p[61]) << 8) | (u32(p[62]) << 16) | (u32(p[63]) << 24),
            // end of generated
        ], u32.truncate(h.total), u32.truncate(h.total >> 32), false)
        at += 64
    }
    while at < n {
        h.buf[h.held] = data[at]
        h.held += 1
        at += 1
    }
}

/// Feeds the bytes of an array or of a slice to the hash, as update
/// feeds those of a string.
pub fn (h: inout Blake2s) update_bytes(data: []u8) {
    for i in 0..data.len() {
        if h.held == 64 {
            h.total = u64.wrapping_add(h.total, 64)
            compress_s(&h.h, words_s(h.buf), u32.truncate(h.total), u32.truncate(h.total >> 32), false)
            h.held = 0
        }
        h.buf[h.held] = data[i]
        h.held += 1
    }
}

/// update, as the io.Writer interface spells it.
pub fn (h: inout Blake2s) write(data: string) -> Result[(), io.Error] {
    h.update(data)
    return Ok(())
}

/// The digest of everything fed so far, as raw bytes of the length the
/// hasher was made with. The hasher is unchanged and can take more.
pub fn (h: Blake2s) sum() -> string {
    var d = [64]u8{}
    h.sum_into(&d)
    var out = strbuf()
    for i in 0..h.out { out.push_byte(d[i]) }
    return out.into_string()
}

/// Writes the digest of everything fed so far to the front of out and
/// leaves the rest of out as it was, allocating nothing. The hasher is
/// unchanged.
pub fn (h: Blake2s) sum_into(out: inout [64]u8) {
    var st = h.h
    var block = h.buf
    for i in h.held..size(64) { block[i] = 0 }
    let total = u64.wrapping_add(h.total, u64(h.held))
    compress_s(&st, words_s(block), u32.truncate(total), u32.truncate(total >> 32), true)
    for i in 0..h.out { out[i] = u8.truncate(st[i / 4] >> u32(8 * (i % 4))) }
    subtle.wipe(&block)
    subtle.wipe(&st)
}

/// sum in lowercase hex.
pub fn (h: Blake2s) hex_sum() -> string {
    return hex.encode(h.sum())
}

/// The size in bytes of the blocks this hash works on: 64.
pub fn (h: Blake2s) block_size() -> size {
    return block_size_s
}

/// The size in bytes of the digest `sum` returns.
pub fn (h: Blake2s) digest_size() -> size {
    return h.out
}
