// Narrowing conversions trap when the value does not fit (SPEC §4.4);
// the ones here fit.
fn main() {
    let big = 300
    let small: int = 100
    let a = u8(small)
    let b = i8(-100)
    let c = u16(big)
    let d = size(big)
    let e = int(size(5))
    let f = u64(18446744073709551615)
    let g = i32(f64(-2147483648.0))
    let fl = 255.9
    let h = u8(fl)
    let i = f64(big)
    let j = i64(u64(9223372036854775807))
    print(f"{a} {b} {c} {d} {e} {f} {g} {h} {i} {j}")
}
