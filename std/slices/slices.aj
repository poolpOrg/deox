// Whole-slice operations on elements that are plain bytes (`trivial`:
// numbers, bools, and structs and arrays of them), done as one memory
// operation instead of a loop of checked stores.
//
//   var table: [1024]u32 = [1024]u32{}
//   slices.fill(&table[..], 0xFFFF_FFFF)
//   slices.copy(&table[0..16], table[512..528])

/// Sets every element of xs to v.
@builtin pub fn fill[T: trivial](xs: inout []T, v: T)
/// Copies the elements of src to the start of dst, which may be views
/// of the same array and overlap: the result is as if src had been
/// read whole first. A dst shorter than src panics, as an index out
/// of range does, and nothing is written.
@builtin pub fn copy[T: trivial](dst: inout []T, src: []T)
