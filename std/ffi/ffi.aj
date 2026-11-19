// C's own types under C's names, and C strings, for declarations of
// `extern "c"` functions (SPEC §4.1, §9). Each type is distinct: an int
// does not silently become a c_int; convert with c_int(x). All three
// targets are LP64, so long is 64 bits.
//
//   extern "c" fn strlen(s: *ffi.c_char) -> ffi.c_size_t
//   let c = ffi.to_cstring("hello")
//   unsafe { print(f"{strlen(c.ptr())}") }

/// C's `char`, taken as signed: 8 bits.
pub type c_char = i8
/// C's `unsigned char`: 8 bits.
pub type c_uchar = u8
/// C's `short`: 16 bits.
pub type c_short = i16
/// C's `unsigned short`: 16 bits.
pub type c_ushort = u16
/// C's `int`: 32 bits.
pub type c_int = i32
/// C's `unsigned int`: 32 bits.
pub type c_uint = u32
/// C's `long`: 64 bits on every supported target.
pub type c_long = i64
/// C's `unsigned long`: 64 bits on every supported target.
pub type c_ulong = u64
/// C's `long long`: 64 bits.
pub type c_longlong = i64
/// C's `unsigned long long`: 64 bits.
pub type c_ulonglong = u64
/// C's `float`.
pub type c_float = f32
/// C's `double`.
pub type c_double = f64
/// C's `size_t`.
pub type c_size_t = size
/// C's `ssize_t`.
pub type c_ssize_t = offset

/// The pointee of a C void pointer: *c_void is void * in C.
@builtin pub struct c_void { }

/// A NUL-terminated C string, owned; freed when dropped.
@builtin @copyable
pub struct cstring { }

/// A copy of the bytes of s with a NUL appended. A NUL inside s is
/// copied as it is, so C sees the string end there.
@builtin pub fn to_cstring(s: string) -> cstring
/// A new string holding the bytes at p up to, not including, the first
/// NUL. p must point at a NUL-terminated string: nothing bounds the
/// scan.
@builtin pub fn from_cstring(p: *c_char) -> string
/// A new string holding the n bytes at p, NULs included: what a C
/// function wrote into a buffer. p must point at n readable bytes.
@builtin pub fn string_from(p: *c_void, n: size) -> string
/// The bytes of s as C reads them, without a copy and without a NUL
/// after them: pass s.len() along. Valid while s lives; C must not
/// write through it.
@builtin pub fn string_data(s: string) -> *c_void
/// The pointer to pass to C; valid while the cstring lives.
@builtin pub fn (c: cstring) ptr() -> *c_char

/// A `*c_void` as a typed pointer, the address unchanged. Unsafe: the
/// caller vouches for what the pointer really points at.
@builtin pub fn as_ptr[T](p: *c_void) -> *mut T
/// A typed pointer as C's untyped one, the address unchanged.
@builtin pub fn as_void[T](p: *T) -> *c_void
