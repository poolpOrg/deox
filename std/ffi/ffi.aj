/// C's own types, under C's names (SPEC §4.1, §9). Each is a distinct
/// type: an int does not silently become a c_int; convert with c_int(x).
/// All three targets are LP64, so long is 64 bits.
pub type c_char = i8
pub type c_uchar = u8
pub type c_short = i16
pub type c_ushort = u16
pub type c_int = i32
pub type c_uint = u32
pub type c_long = i64
pub type c_ulong = u64
pub type c_longlong = i64
pub type c_ulonglong = u64
pub type c_float = f32
pub type c_double = f64
pub type c_size_t = size
pub type c_ssize_t = offset

/// The pointee of a C void pointer: *c_void is void * in C.
@builtin pub struct c_void { }

/// A NUL-terminated C string, owned; freed when dropped.
@builtin @copyable
pub struct cstring { }

/// Copies s and appends the NUL.
@builtin pub fn to_cstring(s: string) -> cstring
/// Copies up to the NUL into a new string.
@builtin pub fn from_cstring(p: *c_char) -> string
/// The pointer to pass to C; valid while the cstring lives.
@builtin pub fn (c: cstring) ptr() -> *c_char

/// Casts between C's untyped pointer and a typed one. Unsafe: the caller
/// vouches for what the pointer really points at.
@builtin pub fn as_ptr[T](p: *c_void) -> *mut T
@builtin pub fn as_void[T](p: *T) -> *c_void
