/// C's `long`: 64 bits here, as on every system but Windows.
pub type c_long = i64
/// C's `unsigned long`: 64 bits here, as on every system but Windows.
pub type c_ulong = u64
/// C's `suseconds_t`, whose width differs between systems: 64 bits here.
pub type c_suseconds_t = i64
