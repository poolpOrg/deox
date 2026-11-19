// Slices of bytes: to and from strings, comparison and search. Every
// function takes a slice, so an array, a List[u8] or a view of one
// passes as it is, and each checks its bounds once and then works on
// memory, a word at a time where that helps.
//
//   var block: [64]u8 = [64]u8{}
//   bytes.from_string(&block[0..5], "hello")
//   let s = bytes.to_string(block[0..5])
//   let n = bytes.common_prefix(block[0..32], block[32..64])

/// A new string holding the bytes of xs.
@builtin pub fn to_string(xs: []u8) -> string
/// Copies the bytes of s to the start of dst. A dst shorter than s
/// panics, as an index out of range does, and nothing is written.
@builtin pub fn from_string(dst: inout []u8, s: string)
/// Whether a and b hold the same bytes.
@builtin pub fn equal(a: []u8, b: []u8) -> bool
/// The offset of the first occurrence of needle in hay; an empty
/// needle is found at 0.
@builtin pub fn index_of(hay: []u8, needle: []u8) -> Option[size]
/// How many bytes a and b have in common from their start: the length
/// of a match, for a compressor. Never more than the shorter of the
/// two, and no byte past either is read.
@builtin pub fn common_prefix(a: []u8, b: []u8) -> size
