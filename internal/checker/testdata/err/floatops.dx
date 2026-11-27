// The integer operators are refused on a float as an assignment too,
// and a format spec on a 128-bit integer, which the runtime would
// format from its low 64 bits.
fn main() {
    mut f = 7.5
    f %= 2.0  // ERROR "%= needs an integer target, not f64"
    f <<= 1   // ERROR "<<= needs an integer target, not f64"
    f &= 1    // ERROR "&= needs an integer target, not f64"
    f *= 2.0
    mut n = 7
    n %= 4
    n <<= 1
    n ^= 3
    let wide: u128 = 5
    print(f"{wide:08x}")  // ERROR "a format spec is not applied to a 128-bit integer"
    print(f"{wide} {u64(wide):08x} {f} {n}")
}
