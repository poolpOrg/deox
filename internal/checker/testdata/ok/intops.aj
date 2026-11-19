// The arithmetic that does not trap (SPEC §4.3): wrapping keeps the low
// bits, saturating clamps, checked answers None.
fn show(o: Option[i32]) -> string {
    return match o {
        Some(v) => f"{v}"
        None    => "none"
    }
}

// lcg is the generator a wrapping multiply is for.
fn lcg(state: u64) -> u64 {
    return u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
}

fn main() {
    let big: u8 = 250
    let low: i8 = -100
    print(f"{u8.wrapping_add(big, 10)} {u8.wrapping_sub(3, 5)} {u8.wrapping_mul(big, big)} {i8.wrapping_add(low, low)} {i8.wrapping_mul(low, 3)}")
    print(f"{u16.wrapping_mul(65535, 65535)} {i32.wrapping_sub(-2147483648, 1)} {u64.wrapping_mul(1 << 63, 2)} {i64.wrapping_add(9223372036854775807, 1)}")
    print(f"{u8.saturating_add(big, 10)} {u8.saturating_sub(3, 5)} {u8.saturating_mul(big, 2)} {u8.saturating_add(1, 2)}")
    print(f"{i8.saturating_add(low, low)} {i8.saturating_add(100, 100)} {i8.saturating_sub(low, 100)} {i8.saturating_sub(100, low)} {i8.saturating_mul(low, 2)} {i8.saturating_mul(low, -2)} {i8.saturating_mul(-3, 4)}")
    print(f"{int.saturating_mul(9223372036854775807, 2)} {int.saturating_sub(-9223372036854775807, 9)} {size.saturating_sub(0, 1)}")
    print(f"{show(i32.checked_add(2147483647, 1))} {show(i32.checked_add(40, 2))} {show(i32.checked_sub(-2147483648, 1))} {show(i32.checked_mul(65536, 65536))} {show(i32.checked_mul(-4, 5))}")
    let total = u64.checked_add(18446744073709551615, 1) or 7
    print(f"{total} {lcg(1)} {lcg(lcg(1))}")
    let wide: i128 = 170141183460469231731687303715884105727
    print(f"{i128.saturating_add(wide, 1) == wide} {i128.wrapping_add(wide, 1) < 0} {u128.wrapping_sub(0, 1) > 0}")
    var n: size = 3
    while let Some(next) = size.checked_sub(n, 1) {
        n = next
    }
    print(f"{n}")
}
