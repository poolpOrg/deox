// Operations on secrets that take the same time whatever the secrets
// are: comparison, selection and xor of byte strings; and the erasing
// of a secret from memory.
//
//   if subtle.equal(tag, expected) { ... }
//   let key = subtle.choose(ok, real, dummy) or panic("the same length")
//   let masked = subtle.xor(block, pad) or panic("the same length")
//   subtle.wipe(&key)
//
// Comparing a MAC, a password hash or a token with `==` stops at the
// first byte that differs, and how long it took tells an attacker how
// many bytes of a guess were right. `equal` reads every byte whatever
// it finds. `choose` picks one of two strings without a branch on the
// choice, which is a 1 or a 0 as `eq_u64` computes one, and
// `choose_u64` one of two numbers; `xor` combines two strings byte by
// byte. The lengths of the strings are not hidden: a length is taken
// to be public, and a mismatch is reported at once.
//
// What this is not: a promise about the machine. The functions are
// written without a branch or an index that depends on a secret, and
// the code the compiler makes of them today has none either, but
// nothing in the language holds a compiler to that.
//
// `wipe` erases a secret a program is done with: it overwrites an
// array, a struct of numbers, the elements of a List or the bytes of a
// strbuf with zeros, through the runtime, which makes the store one no
// compiler may drop even when the buffer is never read again.
//
//   var key = [32]u8{}
//   derive(&key)
//   use(key)
//   subtle.wipe(&key)
//
// What cannot be wiped is a `string`: it is immutable and may be
// shared, so the bytes of a password that arrived as a string, or of a
// key returned as one, stay in memory until the allocator reuses them.
// Nor does wiping reach the copies the program made along the way: a
// value passed or returned by value, a register, a strbuf or List
// that grew and left its smaller buffer behind. It narrows the window
// in which a memory dump or a later bug shows the secret; it does not
// close it.

/// Whether a and b are the same bytes, in time that depends on their
/// length alone, so that a comparison cannot tell where they differ.
/// Strings of different lengths are unequal, and that answer is
/// immediate: the length is not secret.
pub fn equal(a: string, b: string) -> bool {
    if a.len() != b.len() { return false }
    var diff: u8 = 0
    for i in 0..a.len() { diff = diff | (a[i] ^ b[i]) }
    return diff == 0
}

/// equal, over arrays or slices of bytes.
pub fn equal_bytes(a: []u8, b: []u8) -> bool {
    if a.len() != b.len() { return false }
    var diff: u8 = 0
    for i in 0..a.len() { diff = diff | (a[i] ^ b[i]) }
    return diff == 0
}

// All ones when the low bit of pick is set and zero when it is not, by
// arithmetic and not by a branch.
fn mask(pick: u64) -> u64 {
    return u64.wrapping_sub(0, pick & 1)
}

/// 1 when a and b are equal and 0 when they are not, without a branch
/// on either: the form a condition takes when it must not show in the
/// timing, and what `choose` takes.
pub fn eq_u64(a: u64, b: u64) -> u64 {
    let x = a ^ b
    // x or its negation has the top bit set unless x is zero.
    return ((x | u64.wrapping_sub(0, x)) >> 63) ^ 1
}

/// a when pick is 1 and b when pick is 0, without a branch on pick.
/// Only the low bit of pick counts.
pub fn choose_u64(pick: u64, a: u64, b: u64) -> u64 {
    let m = mask(pick)
    return (a & m) | (b & ~m)
}

/// A copy of a when pick is 1 and of b when pick is 0, made the same
/// way in both cases: every byte of both is read, and there is no
/// branch on pick, of which only the low bit counts. None when the
/// two differ in length.
pub fn choose(pick: u64, a: string, b: string) -> Option[string] {
    if a.len() != b.len() { return None }
    let m = u8.truncate(mask(pick))
    var out = strbuf()
    for i in 0..a.len() { out.push_byte((a[i] & m) | (b[i] & ~m)) }
    return Some(out.into_string())
}

/// The bytes of a xored with those of b. None when the two differ in
/// length.
pub fn xor(a: string, b: string) -> Option[string] {
    if a.len() != b.len() { return None }
    var out = strbuf()
    for i in 0..a.len() { out.push_byte(a[i] ^ b[i]) }
    return Some(out.into_string())
}

/// Overwrites x with zeros, in a way the compiler may not drop even
/// when x is never read again: for a key, a hash state or a working
/// buffer that held a secret. x is any value without a pointer in it,
/// an array of numbers of any length (`subtle.wipe(&key)`) or a struct
/// of such, and is left holding zeros. A string cannot be wiped.
@builtin pub fn wipe[T: trivial](x: inout T)

/// Overwrites every element of xs with zeros, as wipe does; the
/// length is unchanged. An element that was popped or truncated away
/// is not reached, nor are the smaller buffers a List left behind as
/// it grew: wipe before shrinking, and fill a List that will hold a
/// secret to its full size before the secret goes in.
@builtin pub fn wipe_list[T: trivial](xs: inout List[T])

/// Overwrites the bytes buf views with zeros, as wipe does: part of an
/// array or of a List of bytes that the caller may change, passed as
/// `subtle.wipe_bytes(&key[..])` or `subtle.wipe_bytes(&block[16..32])`.
/// What lies outside the view is untouched.
@builtin pub fn wipe_bytes(buf: inout []u8)

/// Overwrites the bytes of buf with zeros, as wipe does; its length is
/// unchanged. A strbuf that grew has left smaller buffers behind, and
/// `into_string` copies: wipe before, and nothing of the string that
/// was taken is erased.
@builtin pub fn wipe_strbuf(buf: inout strbuf)
