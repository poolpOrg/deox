// The non-trapping narrowing conversions (SPEC §4.4): T.truncate(x) keeps
// the low bits, T.saturate(x) clamps to T's range, and for a float
// source maps NaN to zero and the infinities to the bounds.
fn main() {
    let big = 300
    let neg = -200
    let wide: u64 = 4294967297
    let two: i64 = -2
    let huge: u64 = 18446744073709551615
    let zero = 0.0
    let nan = zero / zero
    let inf = 1.0 / zero
    let far = 1e10
    let lots: i128 = i128(huge) * 4
    print(f"{u8.truncate(big)} {i8.truncate(big)} {u8.truncate(-1)} {i32.truncate(wide)} {u16.truncate(two)} {u8.truncate(neg)}")
    print(f"{u8.saturate(big)} {u8.saturate(-5)} {i8.saturate(neg)} {i8.saturate(big)} {u8.saturate(42)}")
    print(f"{i32.saturate(far)} {i32.saturate(-far)} {u8.saturate(nan)} {u64.saturate(1e30)} {i16.saturate(inf)} {i16.saturate(-inf)} {i8.saturate(2.9)} {u8.saturate(-0.5)}")
    print(f"{i64.saturate(huge)} {u32.saturate(two)} {u128.saturate(two)} {i16.saturate(lots)} {u64.saturate(lots)} {i128.saturate(huge)} {u64.saturate(i128(-7))} {i64.saturate(lots)}")
}
