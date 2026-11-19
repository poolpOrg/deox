// AES (FIPS 197) with keys of 128, 192 and 256 bits, in constant
// time, and the two unauthenticated modes that existing formats still
// ask for: CTR and CBC.
//
// Most programs do not want this package. A block cipher and a mode
// keep data secret and do nothing to keep it intact, and data that is
// encrypted but not authenticated can be changed by whoever carries
// it. To encrypt messages or files, use an AEAD: `aesgcm` when the
// format says AES-GCM, `chacha20poly1305` otherwise. This package is
// what `aesgcm` is built from, and is here to read and write the
// formats that are specified over AES itself.
//
//   let c = aes.new(key)?                      // 16, 24 or 32 bytes
//   let ct = c.ctr(iv, plaintext)?             // and back with the same call
//   let ct = c.cbc_encrypt(iv, plaintext)?     // PKCS#7 padding
//   let pt = c.cbc_decrypt(iv, ct)?
//   let b = c.encrypt_block(block)?            // one block of 16 bytes
//
// CTR turns the cipher into a keystream: the 16-byte `iv` is the first
// counter block, a big-endian number that is incremented for each
// block of 16 bytes, as NIST SP 800-38A and OpenSSL's aes-*-ctr have
// it. It is unauthenticated, and a counter block must never be used
// twice under one key: two messages whose counters overlap are XORed
// with the same keystream, which gives away the XOR of the
// plaintexts.
//
// CBC with PKCS#7 padding is here to read existing formats only. It is
// unauthenticated, and it is prone to the padding oracle: a party that
// decrypts ciphertexts it was handed and lets the sender see whether
// the padding was right, by an error or by its timing, decrypts for
// the sender. Never report that outcome to whoever supplied the
// ciphertext, and authenticate the ciphertext before decrypting where
// the format allows. An IV must be unpredictable and used once. Every
// way the padding can be wrong is the one error `Padding`.
//
// There is no ECB mode: encrypting data block by block shows which
// blocks are equal. `encrypt_block` and `decrypt_block` are the cipher
// on one block, for constructions that are built from it.
//
// What is promised about timing: the cipher is bitsliced. The state
// of four blocks is held as eight 64-bit words, one per bit position,
// and the S-box is a fixed circuit of XOR and AND over those words,
// so there is no table indexed by a secret and no branch on one, in
// the key schedule, in encryption and in decryption alike; the classic
// table implementation, which leaks the key through the cache, is not
// used. Control flow and memory access depend on the lengths of the
// key and the data and on nothing else. The removal of CBC padding
// checks every padding byte in the same time whatever is wrong, but
// its outcome, and the length of the plaintext, are visible. What is
// not promised: the key, the round keys and the plaintext are not
// wiped from memory, and nothing is done against an attacker who
// measures power or can induce faults. Being portable and constant
// time costs speed: this runs at tens of megabytes a second where a
// processor's AES instructions reach gigabytes, and CBC encryption,
// which cannot use the four blocks at once, is slower still.
//
// The design is that of BearSSL's aes_ct64 by Thomas Pornin, and the
// S-box circuit is Boyar and Peralta's.

import "binary"

/// The size of a block in bytes, which is also the size of an IV.
pub let block_size: size = 16

/// What can be wrong with a call.
pub enum Error {
    /// The key is not 16, 24 or 32 bytes long; `got` is its length.
    KeyLength(got: size)
    /// The IV or the counter block is not 16 bytes long; `got` is its
    /// length.
    IvLength(got: size)
    /// The input is not one block, or for CBC decryption not a whole
    /// number of blocks and at least one; `got` is its length.
    BlockLength(got: size)
    /// The plaintext that CBC decryption found does not end in PKCS#7
    /// padding: the key, the IV or the ciphertext is wrong. Which byte
    /// was wrong is deliberately not said.
    Padding
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        KeyLength(got)   => f"an AES key is 16, 24 or 32 bytes, not {got}"
        IvLength(got)    => f"an AES IV is {block_size} bytes, not {got}"
        BlockLength(got) => f"{got} bytes is not an AES block, or not a whole number of them"
        Padding          => "the padding of the decrypted data is wrong"
    }
}

// This file follows the design of BearSSL's aes_ct64 implementation
// (src/symcipher/aes_ct64*.c), which carries this notice:
//
//   Copyright (c) 2016 Thomas Pornin <pornin@bolet.org>
//
//   Permission is hereby granted, free of charge, to any person
//   obtaining a copy of this software and associated documentation
//   files (the "Software"), to deal in the Software without
//   restriction, including without limitation the rights to use, copy,
//   modify, merge, publish, distribute, sublicense, and/or sell copies
//   of the Software, and to permit persons to whom the Software is
//   furnished to do so, subject to the following conditions:
//
//   The above copyright notice and this permission notice shall be
//   included in all copies or substantial portions of the Software.
//
//   THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
//   EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
//   MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
//   NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS
//   BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN
//   ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
//   CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
//   SOFTWARE.

// The bitsliced state. Four blocks are sixteen 32-bit words, the bytes
// of each block read as four little-endian words. In the state q,
// word q[i] holds bit i of every one of the 64 bytes: bit 4*p + b of
// q[i] belongs to byte p of block b. An operation on q[i] is then the
// same operation on that bit of all 64 bytes at once, and none of it
// can depend on what the bytes are.

// sbox applies the S-box to all 64 bytes: the circuit of Boyar and
// Peralta, "A new combinational logic minimization technique with
// applications to cryptology" (2009). Its inputs and
// outputs are numbered from the high bit, so x0 is q[7].
fn sbox(q: inout [8]u64) {
    let x0 = q[7]
    let x1 = q[6]
    let x2 = q[5]
    let x3 = q[4]
    let x4 = q[3]
    let x5 = q[2]
    let x6 = q[1]
    let x7 = q[0]
    let y14 = x3 ^ x5
    let y13 = x0 ^ x6
    let y9 = x0 ^ x3
    let y8 = x0 ^ x5
    let t0 = x1 ^ x2
    let y1 = t0 ^ x7
    let y4 = y1 ^ x3
    let y12 = y13 ^ y14
    let y2 = y1 ^ x0
    let y5 = y1 ^ x6
    let y3 = y5 ^ y8
    let t1 = x4 ^ y12
    let y15 = t1 ^ x5
    let y20 = t1 ^ x1
    let y6 = y15 ^ x7
    let y10 = y15 ^ t0
    let y11 = y20 ^ y9
    let y7 = x7 ^ y11
    let y17 = y10 ^ y11
    let y19 = y10 ^ y8
    let y16 = t0 ^ y11
    let y21 = y13 ^ y16
    let y18 = x0 ^ y16
    let t2 = y12 & y15
    let t3 = y3 & y6
    let t4 = t3 ^ t2
    let t5 = y4 & x7
    let t6 = t5 ^ t2
    let t7 = y13 & y16
    let t8 = y5 & y1
    let t9 = t8 ^ t7
    let t10 = y2 & y7
    let t11 = t10 ^ t7
    let t12 = y9 & y11
    let t13 = y14 & y17
    let t14 = t13 ^ t12
    let t15 = y8 & y10
    let t16 = t15 ^ t12
    let t17 = t4 ^ t14
    let t18 = t6 ^ t16
    let t19 = t9 ^ t14
    let t20 = t11 ^ t16
    let t21 = t17 ^ y20
    let t22 = t18 ^ y19
    let t23 = t19 ^ y21
    let t24 = t20 ^ y18
    let t25 = t21 ^ t22
    let t26 = t21 & t23
    let t27 = t24 ^ t26
    let t28 = t25 & t27
    let t29 = t28 ^ t22
    let t30 = t23 ^ t24
    let t31 = t22 ^ t26
    let t32 = t31 & t30
    let t33 = t32 ^ t24
    let t34 = t23 ^ t33
    let t35 = t27 ^ t33
    let t36 = t24 & t35
    let t37 = t36 ^ t34
    let t38 = t27 ^ t36
    let t39 = t29 & t38
    let t40 = t25 ^ t39
    let t41 = t40 ^ t37
    let t42 = t29 ^ t33
    let t43 = t29 ^ t40
    let t44 = t33 ^ t37
    let t45 = t42 ^ t41
    let z0 = t44 & y15
    let z1 = t37 & y6
    let z2 = t33 & x7
    let z3 = t43 & y16
    let z4 = t40 & y1
    let z5 = t29 & y7
    let z6 = t42 & y11
    let z7 = t45 & y17
    let z8 = t41 & y10
    let z9 = t44 & y12
    let z10 = t37 & y3
    let z11 = t33 & y4
    let z12 = t43 & y13
    let z13 = t40 & y5
    let z14 = t29 & y2
    let z15 = t42 & y9
    let z16 = t45 & y14
    let z17 = t41 & y8
    let t46 = z15 ^ z16
    let t47 = z10 ^ z11
    let t48 = z5 ^ z13
    let t49 = z9 ^ z10
    let t50 = z2 ^ z12
    let t51 = z2 ^ z5
    let t52 = z7 ^ z8
    let t53 = z0 ^ z3
    let t54 = z6 ^ z7
    let t55 = z16 ^ z17
    let t56 = z12 ^ t48
    let t57 = t50 ^ t53
    let t58 = z4 ^ t46
    let t59 = z3 ^ t54
    let t60 = t46 ^ t57
    let t61 = z14 ^ t57
    let t62 = t52 ^ t58
    let t63 = t49 ^ t58
    let t64 = z4 ^ t59
    let t65 = t61 ^ t62
    let t66 = z1 ^ t63
    let s0 = t59 ^ t63
    let s6 = t56 ^ ~t62
    let s7 = t48 ^ ~t60
    let t67 = t64 ^ t65
    let s3 = t53 ^ t66
    let s4 = t51 ^ t66
    let s5 = t47 ^ t65
    let s1 = t64 ^ ~s3
    let s2 = t55 ^ ~t67
    q[7] = s0
    q[6] = s1
    q[5] = s2
    q[4] = s3
    q[3] = s4
    q[2] = s5
    q[1] = s6
    q[0] = s7
}

// The linear map that turns the S-box into its inverse when it is
// applied before and after it: the inverse of the S-box's affine step.
fn inv_affine(q: inout [8]u64) {
    let q0 = ~q[0]
    let q1 = ~q[1]
    let q2 = q[2]
    let q3 = q[3]
    let q4 = q[4]
    let q5 = ~q[5]
    let q6 = ~q[6]
    let q7 = q[7]
    q[7] = q1 ^ q4 ^ q6
    q[6] = q0 ^ q3 ^ q5
    q[5] = q7 ^ q2 ^ q4
    q[4] = q6 ^ q1 ^ q3
    q[3] = q5 ^ q0 ^ q2
    q[2] = q4 ^ q7 ^ q1
    q[1] = q3 ^ q6 ^ q0
    q[0] = q2 ^ q5 ^ q7
}

fn inv_sbox(q: inout [8]u64) {
    inv_affine(&q)
    sbox(&q)
    inv_affine(&q)
}

// One step of the transposition: the bits of x under `high` trade
// places with the bits of y under `low`, s positions apart.
fn swap(q: inout [8]u64, i: size, j: size, low: u64, high: u64, s: u64) {
    let a = q[i]
    let b = q[j]
    q[i] = (a & low) | ((b & low) << s)
    q[j] = ((a & high) >> s) | (b & high)
}

// ortho transposes between eight words that each hold a byte of every
// column and the bitsliced state. It is its own inverse.
fn ortho(q: inout [8]u64) {
    swap(&q, 0, 1, 0x5555_5555_5555_5555, 0xAAAA_AAAA_AAAA_AAAA, 1)
    swap(&q, 2, 3, 0x5555_5555_5555_5555, 0xAAAA_AAAA_AAAA_AAAA, 1)
    swap(&q, 4, 5, 0x5555_5555_5555_5555, 0xAAAA_AAAA_AAAA_AAAA, 1)
    swap(&q, 6, 7, 0x5555_5555_5555_5555, 0xAAAA_AAAA_AAAA_AAAA, 1)
    swap(&q, 0, 2, 0x3333_3333_3333_3333, 0xCCCC_CCCC_CCCC_CCCC, 2)
    swap(&q, 1, 3, 0x3333_3333_3333_3333, 0xCCCC_CCCC_CCCC_CCCC, 2)
    swap(&q, 4, 6, 0x3333_3333_3333_3333, 0xCCCC_CCCC_CCCC_CCCC, 2)
    swap(&q, 5, 7, 0x3333_3333_3333_3333, 0xCCCC_CCCC_CCCC_CCCC, 2)
    swap(&q, 0, 4, 0x0F0F_0F0F_0F0F_0F0F, 0xF0F0_F0F0_F0F0_F0F0, 4)
    swap(&q, 1, 5, 0x0F0F_0F0F_0F0F_0F0F, 0xF0F0_F0F0_F0F0_F0F0, 4)
    swap(&q, 2, 6, 0x0F0F_0F0F_0F0F_0F0F, 0xF0F0_F0F0_F0F0_F0F0, 4)
    swap(&q, 3, 7, 0x0F0F_0F0F_0F0F_0F0F, 0xF0F0_F0F0_F0F0_F0F0, 4)
}

// The 32 bits of a word spread over the even bytes of a 64-bit one.
fn spread(w: u32) -> u64 {
    var x = u64(w)
    x = (x | (x << 16)) & 0x0000_FFFF_0000_FFFF
    x = (x | (x << 8)) & 0x00FF_00FF_00FF_00FF
    return x
}

// The inverse of spread, of the even bytes of x.
fn gather(x: u64) -> u32 {
    var y = x & 0x00FF_00FF_00FF_00FF
    y = (y | (y >> 8)) & 0x0000_FFFF_0000_FFFF
    return u32.truncate(y | (y >> 16))
}

// load makes the bitsliced state of four blocks given as sixteen
// little-endian words.
fn load(q: inout [8]u64, w: [16]u32) {
    for i in 0..size(4) {
        q[i] = spread(w[4 * i]) | (spread(w[4 * i + 2]) << 8)
        q[i + 4] = spread(w[4 * i + 1]) | (spread(w[4 * i + 3]) << 8)
    }
    ortho(&q)
}

// store is the inverse of load. It leaves q transposed.
fn store(q: inout [8]u64, w: inout [16]u32) {
    ortho(&q)
    for i in 0..size(4) {
        w[4 * i] = gather(q[i])
        w[4 * i + 1] = gather(q[i + 4])
        w[4 * i + 2] = gather(q[i] >> 8)
        w[4 * i + 3] = gather(q[i + 4] >> 8)
    }
}

fn shift_rows(q: inout [8]u64) {
    for i in 0..size(8) {
        let x = q[i]
        q[i] = (x & 0x0000_0000_0000_FFFF) | ((x & 0x0000_0000_FFF0_0000) >> 4) |
            ((x & 0x0000_0000_000F_0000) << 12) | ((x & 0x0000_FF00_0000_0000) >> 8) |
            ((x & 0x0000_00FF_0000_0000) << 8) | ((x & 0xF000_0000_0000_0000) >> 12) |
            ((x & 0x0FFF_0000_0000_0000) << 4)
    }
}

fn inv_shift_rows(q: inout [8]u64) {
    for i in 0..size(8) {
        let x = q[i]
        q[i] = (x & 0x0000_0000_0000_FFFF) | ((x & 0x0000_0000_0FFF_0000) << 4) |
            ((x & 0x0000_0000_F000_0000) >> 12) | ((x & 0x0000_00FF_0000_0000) << 8) |
            ((x & 0x0000_FF00_0000_0000) >> 8) | ((x & 0x000F_0000_0000_0000) << 12) |
            ((x & 0xFFF0_0000_0000_0000) >> 4)
    }
}

// A rotation by one row within every column, and by two.
fn rot16(x: u64) -> u64 {
    return (x >> 16) | (x << 48)
}

fn rot32(x: u64) -> u64 {
    return (x << 32) | (x >> 32)
}

fn mix_columns(q: inout [8]u64) {
    let q0 = q[0]
    let q1 = q[1]
    let q2 = q[2]
    let q3 = q[3]
    let q4 = q[4]
    let q5 = q[5]
    let q6 = q[6]
    let q7 = q[7]
    let r0 = rot16(q0)
    let r1 = rot16(q1)
    let r2 = rot16(q2)
    let r3 = rot16(q3)
    let r4 = rot16(q4)
    let r5 = rot16(q5)
    let r6 = rot16(q6)
    let r7 = rot16(q7)
    q[0] = q7 ^ r7 ^ r0 ^ rot32(q0 ^ r0)
    q[1] = q0 ^ r0 ^ q7 ^ r7 ^ r1 ^ rot32(q1 ^ r1)
    q[2] = q1 ^ r1 ^ r2 ^ rot32(q2 ^ r2)
    q[3] = q2 ^ r2 ^ q7 ^ r7 ^ r3 ^ rot32(q3 ^ r3)
    q[4] = q3 ^ r3 ^ q7 ^ r7 ^ r4 ^ rot32(q4 ^ r4)
    q[5] = q4 ^ r4 ^ r5 ^ rot32(q5 ^ r5)
    q[6] = q5 ^ r5 ^ r6 ^ rot32(q6 ^ r6)
    q[7] = q6 ^ r6 ^ r7 ^ rot32(q7 ^ r7)
}

fn inv_mix_columns(q: inout [8]u64) {
    let q0 = q[0]
    let q1 = q[1]
    let q2 = q[2]
    let q3 = q[3]
    let q4 = q[4]
    let q5 = q[5]
    let q6 = q[6]
    let q7 = q[7]
    let r0 = rot16(q0)
    let r1 = rot16(q1)
    let r2 = rot16(q2)
    let r3 = rot16(q3)
    let r4 = rot16(q4)
    let r5 = rot16(q5)
    let r6 = rot16(q6)
    let r7 = rot16(q7)
    q[0] = q5 ^ q6 ^ q7 ^ r0 ^ r5 ^ r7 ^ rot32(q0 ^ q5 ^ q6 ^ r0 ^ r5)
    q[1] = q0 ^ q5 ^ r0 ^ r1 ^ r5 ^ r6 ^ r7 ^ rot32(q1 ^ q5 ^ q7 ^ r1 ^ r5 ^ r6)
    q[2] = q0 ^ q1 ^ q6 ^ r1 ^ r2 ^ r6 ^ r7 ^ rot32(q0 ^ q2 ^ q6 ^ r2 ^ r6 ^ r7)
    q[3] = q0 ^ q1 ^ q2 ^ q5 ^ q6 ^ r0 ^ r2 ^ r3 ^ r5 ^
        rot32(q0 ^ q1 ^ q3 ^ q5 ^ q6 ^ q7 ^ r0 ^ r3 ^ r5 ^ r7)
    q[4] = q1 ^ q2 ^ q3 ^ q5 ^ r1 ^ r3 ^ r4 ^ r5 ^ r6 ^ r7 ^
        rot32(q1 ^ q2 ^ q4 ^ q5 ^ q7 ^ r1 ^ r4 ^ r5 ^ r6)
    q[5] = q2 ^ q3 ^ q4 ^ q6 ^ r2 ^ r4 ^ r5 ^ r6 ^ r7 ^ rot32(q2 ^ q3 ^ q5 ^ q6 ^ r2 ^ r5 ^ r6 ^ r7)
    q[6] = q3 ^ q4 ^ q5 ^ q7 ^ r3 ^ r5 ^ r6 ^ r7 ^ rot32(q3 ^ q4 ^ q6 ^ q7 ^ r3 ^ r6 ^ r7)
    q[7] = q4 ^ q5 ^ q6 ^ r4 ^ r6 ^ r7 ^ rot32(q4 ^ q5 ^ q7 ^ r4 ^ r7)
}

// The four bytes of s at `at` as a little-endian word.
fn word(s: string, at: size) -> u32 {
    return binary.u32_le(s, at)
}

fn push_word(out: inout strbuf, w: u32) {
    binary.push_u32_le(&out, w)
}

// A word with its four bytes in the opposite order.
fn swap32(x: u32) -> u32 {
    return (x >> 24) | ((x >> 8) & 0xFF00) | ((x << 8) & 0xFF_0000) | (x << 24)
}

// The S-box on the four bytes of a word, for the key schedule, through
// the same circuit as the cipher.
fn sub_word(x: u32) -> u32 {
    var q = [8]u64{}
    q[0] = u64(x)
    ortho(&q)
    sbox(&q)
    ortho(&q)
    return u32.truncate(q[0])
}

let rcon: [10]u32 = [0x01, 0x02, 0x04, 0x08, 0x10, 0x20, 0x40, 0x80, 0x1B, 0x36]

/// AES under one key, ready to encrypt and decrypt: what `new`
/// returns. Making one runs the key schedule, so a program that
/// handles many messages under a key keeps it.
pub struct Cipher {
    // 10, 12 or 14.
    rounds: size
    // The round keys in bitsliced form, eight words each, every key
    // bit repeated for the four blocks of a state.
    sk: [120]u64
}

/// The cipher under a key of 16, 24 or 32 bytes, for AES-128, AES-192
/// or AES-256.
pub fn new(key: string) -> Result[Cipher, Error] {
    let nk = key.len() / 4
    let rounds: size = match key.len() {
        16 => 10
        24 => 12
        32 => 14
        _  => return Err(Error.KeyLength(got: key.len()))
    }
    // The key expansion of FIPS 197 §5.2 over little-endian words.
    var w = [60]u32{}
    for i in 0..nk { w[i] = word(key, 4 * i) }
    var tmp = w[nk - 1]
    var j: size = 0
    var k: size = 0
    for i in nk..4 * (rounds + 1) {
        if j == 0 {
            tmp = (tmp << 24) | (tmp >> 8)
            tmp = sub_word(tmp) ^ rcon[k]
        } else if nk > 6 && j == 4 {
            tmp = sub_word(tmp)
        }
        tmp = tmp ^ w[i - nk]
        w[i] = tmp
        j += 1
        if j == nk {
            j = 0
            k += 1
        }
    }
    // Each round key, as a state of four equal blocks.
    var sk = [120]u64{}
    for r in 0..rounds + 1 {
        var q = [8]u64{}
        var four = [16]u32{}
        for i in 0..size(16) { four[i] = w[4 * r + i % 4] }
        load(&q, four)
        for i in 0..size(8) { sk[8 * r + i] = q[i] }
    }
    return Ok(Cipher{ rounds: rounds, sk: sk })
}

// Encrypts the four blocks of a bitsliced state.
fn (c: Cipher) encrypt_state(q: inout [8]u64) {
    for i in 0..size(8) { q[i] = q[i] ^ c.sk[i] }
    for u in 1..c.rounds {
        sbox(&q)
        shift_rows(&q)
        mix_columns(&q)
        for i in 0..size(8) { q[i] = q[i] ^ c.sk[8 * u + i] }
    }
    sbox(&q)
    shift_rows(&q)
    for i in 0..size(8) { q[i] = q[i] ^ c.sk[8 * c.rounds + i] }
}

// Decrypts the four blocks of a bitsliced state.
fn (c: Cipher) decrypt_state(q: inout [8]u64) {
    for i in 0..size(8) { q[i] = q[i] ^ c.sk[8 * c.rounds + i] }
    var u = c.rounds - 1
    while u > 0 {
        inv_shift_rows(&q)
        inv_sbox(&q)
        for i in 0..size(8) { q[i] = q[i] ^ c.sk[8 * u + i] }
        inv_mix_columns(&q)
        u -= 1
    }
    inv_shift_rows(&q)
    inv_sbox(&q)
    for i in 0..size(8) { q[i] = q[i] ^ c.sk[i] }
}

// Encrypts four blocks in place, given as little-endian words.
fn (c: Cipher) encrypt_words(w: inout [16]u32) {
    var q = [8]u64{}
    load(&q, w)
    c.encrypt_state(&q)
    store(&q, &w)
}

fn (c: Cipher) decrypt_words(w: inout [16]u32) {
    var q = [8]u64{}
    load(&q, w)
    c.decrypt_state(&q)
    store(&q, &w)
}

/// One block of 16 bytes, encrypted. This is the bare cipher, for
/// constructions built from it; it is not a way to encrypt data, for
/// which see the overview.
pub fn (c: Cipher) encrypt_block(block: string) -> Result[string, Error] {
    if block.len() != block_size { return Err(Error.BlockLength(got: block.len())) }
    var w = [16]u32{}
    for i in 0..size(4) { w[i] = word(block, 4 * i) }
    c.encrypt_words(&w)
    var out = strbuf()
    for i in 0..size(4) { push_word(&out, w[i]) }
    return Ok(out.into_string())
}

/// One block of 16 bytes, decrypted: the inverse of `encrypt_block`.
pub fn (c: Cipher) decrypt_block(block: string) -> Result[string, Error] {
    if block.len() != block_size { return Err(Error.BlockLength(got: block.len())) }
    var w = [16]u32{}
    for i in 0..size(4) { w[i] = word(block, 4 * i) }
    c.decrypt_words(&w)
    var out = strbuf()
    for i in 0..size(4) { push_word(&out, w[i]) }
    return Ok(out.into_string())
}

/// CTR mode: data XORed with the keystream that starts at the counter
/// block `iv`, 16 bytes read as a big-endian number that goes up by
/// one for each block and wraps to zero after the last value. The
/// result is as long as data, and the same call decrypts.
///
/// Unauthenticated: use `aesgcm` unless a format asks for this. No
/// counter block may be used twice under one key, so a message of n
/// blocks uses up the n values from `iv` on.
pub fn (c: Cipher) ctr(iv: string, data: string) -> Result[string, Error] {
    if iv.len() != block_size { return Err(Error.IvLength(got: iv.len())) }
    var hi = (u64(swap32(word(iv, 0))) << 32) | u64(swap32(word(iv, 4)))
    var lo = (u64(swap32(word(iv, 8))) << 32) | u64(swap32(word(iv, 12)))
    let n = data.len()
    var out = strbuf()
    var at: size = 0
    var w = [16]u32{}
    // Four blocks of output are put together as sixteen word stores
    // and appended in one piece.
    var blk = [64]u8{}
    out.reserve(n)
    while at < n {
        // The next four counter blocks. The counter is public, so
        // carrying with a comparison is fine.
        for i in 0..size(4) {
            w[4 * i] = swap32(u32.truncate(hi >> 32))
            w[4 * i + 1] = swap32(u32.truncate(hi))
            w[4 * i + 2] = swap32(u32.truncate(lo >> 32))
            w[4 * i + 3] = swap32(u32.truncate(lo))
            lo = u64.wrapping_add(lo, 1)
            if lo == 0 { hi = u64.wrapping_add(hi, 1) }
        }
        c.encrypt_words(&w)
        if n - at >= 64 {
            let b = data[at..at + 64]
            for i in 0..size(16) { binary.put_u32_le(&blk[..], 4 * i, w[i] ^ binary.u32_le(b, 4 * i)) }
            out.push_bytes(blk)
            at += 64
        } else {
            var i: size = 0
            while at < n {
                out.push_byte(data[at] ^ u8.truncate(w[i / 4] >> u32(8 * (i % 4))))
                i += 1
                at += 1
            }
        }
    }
    return Ok(out.into_string())
}

/// `ctr` under a key of 16, 24 or 32 bytes, for a single call.
pub fn ctr(key: string, iv: string, data: string) -> Result[string, Error] {
    let c = new(key)?
    return c.ctr(iv, data)
}

/// CBC mode: plaintext padded as PKCS#7 has it, to a whole number of
/// blocks with one to sixteen bytes that each hold their count, and
/// encrypted under a 16-byte IV. The result is longer than the
/// plaintext by the padding and does not include the IV.
///
/// For existing formats only: CBC is unauthenticated and prone to the
/// padding oracle that the overview describes. The IV must be
/// unpredictable and used once.
pub fn (c: Cipher) cbc_encrypt(iv: string, plaintext: string) -> Result[string, Error] {
    if iv.len() != block_size { return Err(Error.IvLength(got: iv.len())) }
    let n = plaintext.len()
    let pad = block_size - n % block_size
    var padded = strbuf()
    padded.push(plaintext)
    for _ in 0..pad { padded.push_byte(u8.truncate(pad)) }
    let data = padded.into_string()
    var prev: [4]u32 = [word(iv, 0), word(iv, 4), word(iv, 8), word(iv, 12)]
    var out = strbuf()
    var at: size = 0
    // Each block needs the one before it encrypted, so the four slots
    // of the state go unused: one block at a time.
    while at < data.len() {
        var w = [16]u32{}
        for i in 0..size(4) { w[i] = word(data, at + 4 * i) ^ prev[i] }
        c.encrypt_words(&w)
        for i in 0..size(4) {
            prev[i] = w[i]
            push_word(&out, w[i])
        }
        at += block_size
    }
    return Ok(out.into_string())
}

/// The inverse of `cbc_encrypt`: the plaintext of a ciphertext under a
/// 16-byte IV, with its padding removed. A ciphertext that is empty or
/// not a whole number of blocks is `BlockLength`; any padding that is
/// not right is `Padding`, which is also what a wrong key or a
/// modified ciphertext usually shows as, though not always: CBC does
/// not authenticate, and a modified ciphertext can decrypt to a wrong
/// plaintext without an error.
///
/// Do not let whoever supplied the ciphertext learn whether the result
/// was `Padding`: see the overview.
pub fn (c: Cipher) cbc_decrypt(iv: string, ciphertext: string) -> Result[string, Error] {
    if iv.len() != block_size { return Err(Error.IvLength(got: iv.len())) }
    let n = ciphertext.len()
    if n == 0 || n % block_size != 0 { return Err(Error.BlockLength(got: n)) }
    var prev: [4]u32 = [word(iv, 0), word(iv, 4), word(iv, 8), word(iv, 12)]
    var out = strbuf()
    var at: size = 0
    while at < n {
        // Up to four blocks at once: decryption does not chain.
        let count = if n - at >= 64 { size(4) } else { (n - at) / block_size }
        var w = [16]u32{}
        var ct = [16]u32{}
        for i in 0..4 * count {
            ct[i] = word(ciphertext, at + 4 * i)
            w[i] = ct[i]
        }
        c.decrypt_words(&w)
        for i in 0..4 * count {
            let before = if i < 4 { prev[i] } else { ct[i - 4] }
            push_word(&out, w[i] ^ before)
        }
        for i in 0..size(4) { prev[i] = ct[4 * (count - 1) + i] }
        at += block_size * count
    }
    let padded = out.into_string()
    // The padding: the last byte is its length p, 1 to 16, and the
    // last p bytes all hold p. All sixteen last bytes are looked at,
    // whatever p is, and what is wrong is gathered in one word without
    // a branch, so that the time taken does not say which byte was
    // wrong. Every quantity here is below 2^8, and a wrapping
    // subtraction that goes negative sets the top bit.
    let p = u32(padded[n - 1])
    var bad = u32.wrapping_sub(p, 1) >> 31
    bad = bad | (u32.wrapping_sub(16, p) >> 31)
    for i in 0..u32(16) {
        // All ones when byte i from the end is inside the padding.
        let inside = u32.wrapping_sub(0, u32.wrapping_sub(i, p) >> 31)
        bad = bad | (inside & (u32(padded[n - 1 - size(i)]) ^ p))
    }
    if bad != 0 { return Err(Error.Padding) }
    return Ok(padded[..n - size(p)].copy())
}

/// `cbc_encrypt` under a key of 16, 24 or 32 bytes, for a single call.
pub fn cbc_encrypt(key: string, iv: string, plaintext: string) -> Result[string, Error] {
    let c = new(key)?
    return c.cbc_encrypt(iv, plaintext)
}

/// `cbc_decrypt` under a key of 16, 24 or 32 bytes, for a single call.
pub fn cbc_decrypt(key: string, iv: string, ciphertext: string) -> Result[string, Error] {
    let c = new(key)?
    return c.cbc_decrypt(iv, ciphertext)
}
